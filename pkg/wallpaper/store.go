package wallpaper

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/dixieflatline76/Spice/v3/util/log"
)

// ImageStore is a thread-safe storage for wallpaper images.
type ImageStore struct {
	mu       sync.RWMutex
	images   []provider.Image
	idSet    map[string]bool
	idIndex  map[string]int // imageID -> index in s.images for O(1) GetByID and query filtering
	pathSet  map[string]int // filePath -> index for O(1) MarkSeen
	avoidSet map[string]bool

	seenCount int // Pre-calculated O(1) SeenCount

	cachePath string
	fm        *FileManager
	asyncSave bool

	saveTimer  *time.Timer
	saveMu     sync.Mutex
	diskSaveMu sync.Mutex // Serializes atomic cache file writes across debounce & sync callers

	// Testing hook
	saveFunc func()

	// Update Notification
	updateCh chan struct{}

	// Resolution Buckets (Performance optimization)
	// Map "WidthxHeight" -> List of Image IDs compatible with that resolution
	resolutionBuckets map[string][]string

	debounceDuration time.Duration
	os               OS

	// QueryActiveFunc checks if a given source query ID is still active in the configuration.
	QueryActiveFunc func(string) bool

	// DerivativeCompatibleFunc optionally validates whether a cached "WxH" derivative remains
	// geometrically compatible with the active engine configuration during Store.Sync.
	DerivativeCompatibleFunc func(img provider.Image, resW, resH int) bool

	balanceModeFunc func() RotationBalanceMode
	onScreenIDFunc  func(id string) bool

	wipeEpoch atomic.Uint64
}

func NewImageStore() *ImageStore {
	store := &ImageStore{
		images:            make([]provider.Image, 0),
		idSet:             make(map[string]bool),
		idIndex:           make(map[string]int),
		pathSet:           make(map[string]int),
		avoidSet:          make(map[string]bool),
		asyncSave:         true,
		debounceDuration:  2 * time.Second,
		updateCh:          make(chan struct{}),
		resolutionBuckets: make(map[string][]string),
	}
	return store
}

func (s *ImageStore) SetDebounceDuration(d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.debounceDuration = d
}

// SetQueryActiveFunc sets the callback used to check if an image's source query is still active
func (s *ImageStore) SetQueryActiveFunc(fn func(string) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.QueryActiveFunc = fn
}

// SetDerivativeCompatibleFunc registers an optional validator used during Store.Sync to self-heal
// stale per-resolution derivatives that no longer satisfy active fit/framing compatibility rules.
func (s *ImageStore) SetDerivativeCompatibleFunc(fn func(img provider.Image, resW, resH int) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.DerivativeCompatibleFunc = fn
}

// SetRotationBalanceModeFunc registers an optional getter for the active RotationBalanceMode used during Sync eviction.
func (s *ImageStore) SetRotationBalanceModeFunc(fn func() RotationBalanceMode) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.balanceModeFunc = fn
}

// SetOnScreenIDFunc registers an optional callback reporting whether an image ID is currently
// displayed on any monitor, protecting ephemeral one-shot MCP wallpapers from Sync eviction while shown.
func (s *ImageStore) SetOnScreenIDFunc(fn func(id string) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onScreenIDFunc = fn
}

// SetOS sets the OS interface for filesystem operations.
func (s *ImageStore) SetOS(os OS) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.os = os
}

func (s *ImageStore) getStatFunc() func(string) (os.FileInfo, error) {
	if s.os != nil {
		return s.os.Stat
	}
	return os.Stat
}

func (s *ImageStore) SetAsyncSave(enabled bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.asyncSave = enabled
}

func (s *ImageStore) SetFileManager(fm *FileManager, cacheFile string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fm = fm
	s.cachePath = cacheFile
}

func cloneImage(img provider.Image) provider.Image {
	out := img
	if img.ProcessingFlags != nil {
		flags := make(map[string]bool, len(img.ProcessingFlags))
		for k, v := range img.ProcessingFlags {
			flags[k] = v
		}
		out.ProcessingFlags = flags
	}
	if img.DerivativePaths != nil {
		paths := make(map[string]string, len(img.DerivativePaths))
		for k, v := range img.DerivativePaths {
			paths[k] = v
		}
		out.DerivativePaths = paths
	}
	if img.Tuning != nil {
		tuning := make(map[string]provider.TuningOptions, len(img.Tuning))
		for k, v := range img.Tuning {
			tuning[k] = v
		}
		out.Tuning = tuning
	}
	if img.Tags != nil {
		out.Tags = append([]string(nil), img.Tags...)
	}
	return out
}

func cloneImages(src []provider.Image) []provider.Image {
	dst := make([]provider.Image, len(src))
	for i, img := range src {
		dst[i] = cloneImage(img)
	}
	return dst
}

func (s *ImageStore) lookupIndexLocked(id string) int {
	if idx, ok := s.idIndex[id]; ok && idx >= 0 && idx < len(s.images) && s.images[idx].ID == id {
		return idx
	}
	for i, existing := range s.images {
		if existing.ID == id {
			if s.idIndex == nil {
				s.idIndex = make(map[string]int, len(s.images))
			}
			s.idIndex[id] = i
			return i
		}
	}
	return -1
}

// replace performs a full struct replacement for an existing image.
// This is unexported because full replacement is dangerous — callers who only
// need to change one field should use SetFavorited, SetTuningOptions, or ClearDerivatives.
// The only legitimate caller is stateManagerLoop (pipeline), which always has
// a fully-populated Image from ProcessImageJob.
func (s *ImageStore) replace(img provider.Image) bool {
	img = cloneImage(img)
	s.mu.Lock()
	defer s.mu.Unlock()

	i := s.lookupIndexLocked(img.ID)
	if i < 0 {
		return false
	}
	existing := s.images[i]
	// Diagnostic: Log when DerivativePaths are being cleared.
	// This is legitimate when files are missing (applyImage stale detection),
	// but suspicious if it happens during pipeline processing.
	if len(img.DerivativePaths) == 0 && len(existing.DerivativePaths) > 0 {
		log.Debugf("[Store] WARNING: replace() clearing DerivativePaths for %s (had %d paths)", img.ID, len(existing.DerivativePaths))
	}
	// Preserve user-set Tuning - the store is authoritative for user metadata.
	// The pipeline never writes Tuning, so existing store values always win.
	// The else branch ensures that if the user removed all tuning
	// while the pipeline was in-flight, stale tuning from MergeExistingMetadata
	// are not resurrected.
	if len(existing.Tuning) > 0 {
		img.Tuning = make(map[string]provider.TuningOptions, len(existing.Tuning))
		for k, v := range existing.Tuning {
			img.Tuning[k] = v
		}
	} else {
		img.Tuning = nil
	}
	// Preserve VirtualFramed:<WxH> metadata when an overlapping pipeline job reused an
	// already-rendered derivative file on disk without re-running generateMissingDerivatives.
	for resKey, newPath := range img.DerivativePaths {
		if resKey == "primary" || resKey == "thumbnail" || newPath == "" {
			continue
		}
		if existing.DerivativePaths[resKey] == newPath {
			if existing.ProcessingFlags["VirtualFramed:"+resKey] {
				if img.ProcessingFlags == nil {
					img.ProcessingFlags = make(map[string]bool)
				}
				img.ProcessingFlags["VirtualFramed:"+resKey] = true
			}
			if existing.ProcessingFlags["VirtualMatted:"+resKey] {
				if img.ProcessingFlags == nil {
					img.ProcessingFlags = make(map[string]bool)
				}
				img.ProcessingFlags["VirtualMatted:"+resKey] = true
			}
		}
	}
	// Incremental path & bucket update: remove old entries, add new ones
	s.unindexImagePathsLocked(existing)
	s.removeFromBucketsLocked(existing.ID, existing.DerivativePaths)
	s.images[i] = img
	s.indexImagePathsLocked(i, img)
	if img.SourceQueryID != EphemeralMCPQueryID {
		s.addToBucketsLocked(img.ID, img.DerivativePaths)
	}
	s.scheduleSaveLocked()
	if len(img.DerivativePaths) > 0 || len(existing.DerivativePaths) > 0 {
		s.notifyUpdateLocked()
	}
	return true
}

// SetFavorited updates only the IsFavorited flag for an image.
func (s *ImageStore) SetFavorited(id string, favorited bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.images {
		if s.images[i].ID == id {
			s.images[i].IsFavorited = favorited
			s.scheduleSaveLocked()
			return true
		}
	}
	return false
}

// SetTuningOptions updates the tuning options for a specific resolution on an image
// and any canonical Favorites/source sibling sharing canonicalWallpaperID(id).
// Pass an empty/default TuningOptions struct to clear the overrides.
func (s *ImageStore) SetTuningOptions(id string, resKey string, opts provider.TuningOptions) bool {
	canonTarget := canonicalWallpaperID(id)
	if canonTarget == "" {
		return false
	}
	normOpts := normalizeTuningOptions(opts)
	isDefault := isDefaultTuningOptions(normOpts)

	s.mu.Lock()
	defer s.mu.Unlock()
	updated := false
	for i := range s.images {
		if s.images[i].ID == id || canonicalWallpaperID(s.images[i].ID) == canonTarget {
			if isDefault {
				if s.images[i].Tuning != nil {
					delete(s.images[i].Tuning, resKey)
					if len(s.images[i].Tuning) == 0 {
						s.images[i].Tuning = nil
					}
				}
			} else {
				if s.images[i].Tuning == nil {
					s.images[i].Tuning = make(map[string]provider.TuningOptions)
				}
				s.images[i].Tuning[resKey] = normOpts
			}
			updated = true
		}
	}
	if updated {
		s.scheduleSaveLocked()
	}
	return updated
}

// SetVirtualFramingFlags persists the per-resolution VirtualFramed and VirtualMatted metadata flags
// across id and any canonical Favorites/source sibling in the store.
func (s *ImageStore) SetVirtualFramingFlags(id string, resKey string, framed, matted bool) bool {
	canonTarget := canonicalWallpaperID(id)
	if canonTarget == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	updated := false
	for idx := range s.images {
		if s.images[idx].ID != id && canonicalWallpaperID(s.images[idx].ID) != canonTarget {
			continue
		}
		if s.images[idx].ProcessingFlags == nil {
			s.images[idx].ProcessingFlags = make(map[string]bool)
		}
		if framed {
			s.images[idx].ProcessingFlags["VirtualFramed:"+resKey] = true
			if matted {
				s.images[idx].ProcessingFlags["VirtualMatted:"+resKey] = true
			} else {
				delete(s.images[idx].ProcessingFlags, "VirtualMatted:"+resKey)
			}
		} else {
			delete(s.images[idx].ProcessingFlags, "VirtualFramed:"+resKey)
			delete(s.images[idx].ProcessingFlags, "VirtualMatted:"+resKey)
		}
		updated = true
	}
	if updated {
		s.scheduleSaveLocked()
	}
	return updated
}

// GetCanonicalTuning returns merged non-default per-resolution TuningOptions across all
// store entries sharing canonicalWallpaperID(id) (e.g. a Wallhaven image and its Favorites copy).
func (s *ImageStore) GetCanonicalTuning(id string) map[string]provider.TuningOptions {
	canonTarget := canonicalWallpaperID(id)
	if canonTarget == "" {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out map[string]provider.TuningOptions
	for i := range s.images {
		if s.images[i].ID != id && canonicalWallpaperID(s.images[i].ID) != canonTarget {
			continue
		}
		for resKey, opts := range s.images[i].Tuning {
			if isDefaultTuningOptions(opts) {
				continue
			}
			if out == nil {
				out = make(map[string]provider.TuningOptions)
			}
			out[resKey] = normalizeTuningOptions(opts)
		}
	}
	return out
}

// GetCanonicalSiblingDerivativePaths returns existing on-disk derivative paths for resKey
// belonging to canonical siblings of id (excluding id itself and primaryPath) so reprocessWithTuning
// can keep Favorites and source derivatives pixel-identical from a single FitImage render.
func (s *ImageStore) GetCanonicalSiblingDerivativePaths(id, resKey, excludePath string) []string {
	canonTarget := canonicalWallpaperID(id)
	if canonTarget == "" || resKey == "" {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	var paths []string
	for i := range s.images {
		if s.images[i].ID == id || canonicalWallpaperID(s.images[i].ID) != canonTarget {
			continue
		}
		if p := s.images[i].DerivativePaths[resKey]; p != "" && p != excludePath {
			paths = append(paths, p)
		}
	}
	return paths
}

// SetDerivativePath updates the derivative path for a specific resolution.
func (s *ImageStore) SetDerivativePath(id string, resKey string, path string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.images {
		if s.images[i].ID == id {
			if s.images[i].DerivativePaths == nil {
				s.images[i].DerivativePaths = make(map[string]string)
			}
			if oldPath := s.images[i].DerivativePaths[resKey]; oldPath != "" && oldPath != path {
				delete(s.pathSet, oldPath)
			}
			s.images[i].DerivativePaths[resKey] = path
			s.indexImagePathsLocked(i, s.images[i])
			if s.images[i].SourceQueryID != EphemeralMCPQueryID {
				s.addToBucketsLocked(id, map[string]string{resKey: path})
			}
			s.scheduleSaveLocked()
			return true
		}
	}
	return false
}

// ClearDerivatives resets an image's DerivativePaths and ProcessingFlags.
// Used by monitor_controller when a derivative file is missing from disk.
func (s *ImageStore) ClearDerivatives(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.images {
		if s.images[i].ID == id {
			// Incremental path & bucket update: remove this image's entries
			s.unindexImagePathsLocked(s.images[i])
			s.removeFromBucketsLocked(id, s.images[i].DerivativePaths)
			s.images[i].DerivativePaths = make(map[string]string)
			s.images[i].ProcessingFlags = make(map[string]bool)
			s.indexImagePathsLocked(i, s.images[i])
			s.scheduleSaveLocked()
			return true
		}
	}
	return false
}

// rebuildBucketsLocked re-scans ALL images and rebuilds resolution buckets from scratch.
// Use only for batch operations (e.g. RemoveByQueryID, Sync). For single-image
// mutations, prefer addToBucketsLocked/removeFromBucketsLocked.
// CALLER MUST HOLD s.mu.Lock().
func (s *ImageStore) rebuildBucketsLocked() {
	s.resolutionBuckets = make(map[string][]string)
	for _, img := range s.images {
		if img.SourceQueryID == EphemeralMCPQueryID {
			continue
		}
		for res := range img.DerivativePaths {
			s.resolutionBuckets[res] = append(s.resolutionBuckets[res], img.ID)
		}
	}
}

// addToBucketsLocked adds a single image's derivative paths to the resolution buckets.
// CALLER MUST HOLD s.mu.Lock().
func (s *ImageStore) addToBucketsLocked(id string, derivativePaths map[string]string) {
	for res := range derivativePaths {
		s.resolutionBuckets[res] = append(s.resolutionBuckets[res], id)
	}
}

// removeFromBucketsLocked removes a single image's entries from the resolution buckets.
// CALLER MUST HOLD s.mu.Lock().
func (s *ImageStore) removeFromBucketsLocked(id string, derivativePaths map[string]string) {
	for res := range derivativePaths {
		ids := s.resolutionBuckets[res]
		for j, bucketID := range ids {
			if bucketID == id {
				s.resolutionBuckets[res] = append(ids[:j], ids[j+1:]...)
				break
			}
		}
		// Clean up empty bucket entries
		if len(s.resolutionBuckets[res]) == 0 {
			delete(s.resolutionBuckets, res)
		}
	}
}

// scheduleSaveLocked handles persistence.
// CALLER MUST HOLD s.mu.Lock()
func (s *ImageStore) scheduleSaveLocked() {
	if !s.asyncSave {
		// Sync mode: snapshot while locked and save immediately.
		snapshot := cloneImages(s.images)
		s.saveCacheInternal(snapshot)
		return
	}

	s.saveMu.Lock()
	defer s.saveMu.Unlock()

	if s.saveTimer != nil {
		s.saveTimer.Stop()
	}
	s.saveTimer = time.AfterFunc(s.debounceDuration, func() {
		s.SaveCache()
	})
}

// Add adds a new image to the store. Returns true if added, false if it was already present or blocked.
func (s *ImageStore) Add(img provider.Image) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, exists := s.idSet[img.ID]; exists {
		// Favorites Upsert: selectively update only the fields the Favorites
		// provider can authoritatively set, preserving all store-managed metadata
		// (DerivativePaths, ProcessingFlags, Tuning, Width, Height, etc.).
		//
		// Uses non-empty-wins for Attribution/ViewURL because AddFavorite is
		// async (queues a job), but RequestFetch fires immediately after — the
		// fetch can race with the metadata.json write, arriving with empty fields.
		if img.SourceQueryID == FavoritesQueryID {
			img = cloneImage(img)
			if i := s.lookupIndexLocked(img.ID); i >= 0 {
				existing := s.images[i]
				// Provider-authoritative fields: always update
				s.images[i].Provider = img.Provider
				s.images[i].SourceQueryID = img.SourceQueryID
				s.images[i].IsFavorited = true

				// Download URL: always update (Favorites provider serves via local API)
				if img.Path != "" {
					s.images[i].Path = img.Path
				}

				// Non-empty-wins: preserve existing if incoming is empty (race protection)
				if img.Attribution != "" {
					s.images[i].Attribution = img.Attribution
				}
				if img.ViewURL != "" {
					s.images[i].ViewURL = img.ViewURL
				}
				if img.Title != "" {
					s.images[i].Title = img.Title
				}
				if img.Artist != "" {
					s.images[i].Artist = img.Artist
				}
				if img.Year != "" {
					s.images[i].Year = img.Year
				}
				if img.Description != "" {
					s.images[i].Description = img.Description
				}
				if img.SourceProvider != "" {
					s.images[i].SourceProvider = img.SourceProvider
				}
				if img.SourceID != "" {
					s.images[i].SourceID = img.SourceID
				}

				// Seen: preserve if already seen
				if existing.Seen && !img.Seen {
					s.images[i].Seen = true
				}

				s.unindexImagePathsLocked(existing)
				if img.FilePath != "" {
					s.images[i].FilePath = img.FilePath
				}

				// Non-empty-wins for pipeline-generated fields so healed Favorites entries
				// persist regenerated DerivativePaths/ProcessingFlags while raw provider
				// upserts (which omit these fields) still preserve existing store metadata.
				if img.Width > 0 && img.Height > 0 {
					s.images[i].Width = img.Width
					s.images[i].Height = img.Height
				}
				if len(img.ProcessingFlags) > 0 {
					s.images[i].ProcessingFlags = img.ProcessingFlags
				}
				if len(img.Tuning) > 0 {
					s.images[i].Tuning = img.Tuning
				}
				derivativesUpdated := false
				if len(img.DerivativePaths) > 0 {
					s.removeFromBucketsLocked(img.ID, existing.DerivativePaths)
					s.images[i].DerivativePaths = img.DerivativePaths
					s.addToBucketsLocked(img.ID, img.DerivativePaths)
					derivativesUpdated = true
				}
				s.indexImagePathsLocked(i, s.images[i])

				s.scheduleSaveLocked()
				if derivativesUpdated {
					s.notifyUpdateLocked()
				}
				return true
			}
		}
		return false
	}

	img = cloneImage(img)

	// Active Query Check: Reject images from queries disabled mid-download
	// (ephemeral one-shot MCP images are exempt while being shown directly).
	if s.QueryActiveFunc != nil && img.SourceQueryID != "" && img.SourceQueryID != EphemeralMCPQueryID {
		if !s.QueryActiveFunc(img.SourceQueryID) {
			log.Debugf("Store: Rejecting new image %s from inactive query %s", img.ID, img.SourceQueryID)
			return false
		}
	}

	if s.avoidSet[img.ID] || (!isProtectedImage(img) && img.SourceID != "" && s.avoidSet[img.SourceID]) {
		return false
	}

	s.images = append(s.images, img)
	s.idSet[img.ID] = true
	s.indexImagePathsLocked(len(s.images)-1, img)
	if img.Seen {
		s.seenCount++
	}

	// Add to buckets (ephemeral one-shot MCP images never enter random shuffle rotation)
	if img.SourceQueryID != EphemeralMCPQueryID {
		for res := range img.DerivativePaths {
			s.resolutionBuckets[res] = append(s.resolutionBuckets[res], img.ID)
		}
	}

	s.scheduleSaveLocked()
	s.notifyUpdateLocked()
	return true
}

// Get returns the image at the given index from the global list. Returns false if index is out of bounds.
func (s *ImageStore) Get(index int) (provider.Image, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if index >= 0 && index < len(s.images) {
		return cloneImage(s.images[index]), true
	}
	return provider.Image{}, false
}

// GetByID returns the image with the given ID. Returns false if not found.
func (s *ImageStore) GetByID(id string) (provider.Image, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if idx, ok := s.idIndex[id]; ok && idx >= 0 && idx < len(s.images) && s.images[idx].ID == id {
		return cloneImage(s.images[idx]), true
	}
	for _, img := range s.images {
		if img.ID == id {
			return cloneImage(img), true
		}
	}
	return provider.Image{}, false
}

// Exists checks if an image ID is already in the store.
func (s *ImageStore) Exists(id string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.idSet[id]
}

func (s *ImageStore) Contains(id string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.idSet[id]
}

// Count returns the total number of images in the store.
func (s *ImageStore) Count() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.images)
}

// hasDisplayableDerivative returns true if img has at least one local wallpaper file path
// (ignoring remote catalog "thumbnail" entries pre-populated by providers like MetMuseum).
func hasDisplayableDerivative(img provider.Image) bool {
	if img.FilePath != "" {
		return true
	}
	for k, v := range img.DerivativePaths {
		if k != "thumbnail" && v != "" {
			return true
		}
	}
	return false
}

// UsableCount returns the number of cached images that have at least one displayable file path
// (excluding 0-file incompatible:* tombstones and unhealed placeholders).
func (s *ImageStore) UsableCount() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	count := 0
	for _, img := range s.images {
		if hasDisplayableDerivative(img) {
			count++
		}
	}
	return count
}

func (s *ImageStore) indexImagePathsLocked(idx int, img provider.Image) {
	if s.idIndex == nil {
		s.idIndex = make(map[string]int)
	}
	if img.ID != "" {
		s.idIndex[img.ID] = idx
	}
	if img.FilePath != "" {
		s.pathSet[img.FilePath] = idx
	}
	for _, p := range img.DerivativePaths {
		if p != "" {
			s.pathSet[p] = idx
		}
	}
}

func (s *ImageStore) unindexImagePathsLocked(img provider.Image) {
	if img.FilePath != "" {
		delete(s.pathSet, img.FilePath)
	}
	for _, p := range img.DerivativePaths {
		if p != "" {
			delete(s.pathSet, p)
		}
	}
}

func imageMatchesPath(img provider.Image, filePath string) bool {
	if img.FilePath == filePath {
		return true
	}
	for _, p := range img.DerivativePaths {
		if p == filePath {
			return true
		}
	}
	return false
}

func (s *ImageStore) MarkSeen(filePath string) {
	if filePath == "" {
		return
	}

	// Fast-path under shared RLock: steady-state deck cycles through already-seen wallpapers,
	// avoiding exclusive write-lock contention against background healing workers.
	s.mu.RLock()
	if idx, exists := s.pathSet[filePath]; exists && idx >= 0 && idx < len(s.images) && s.images[idx].Seen {
		s.mu.RUnlock()
		return
	}
	s.mu.RUnlock()

	s.mu.Lock()
	defer s.mu.Unlock()

	idx, exists := s.pathSet[filePath]
	if !exists || idx < 0 || idx >= len(s.images) {
		// Fallback: This might happen if paths changed or weren't indexed yet.
		for i, img := range s.images {
			if imageMatchesPath(img, filePath) {
				s.pathSet[filePath] = i
				if !s.images[i].Seen {
					s.images[i].Seen = true
					s.seenCount++
					s.scheduleSaveLocked()
				}
				return
			}
		}
		return
	}

	if !s.images[idx].Seen {
		s.images[idx].Seen = true
		s.seenCount++
		s.scheduleSaveLocked()
	}
}

// Remove deletes an image from the store by its ID. It also deletes physical files asynchronously.
func (s *ImageStore) Remove(id string) (provider.Image, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	idx := -1
	for i, item := range s.images {
		if item.ID == id {
			idx = i
			break
		}
	}

	if idx == -1 {
		return provider.Image{}, false
	}

	img := s.images[idx]
	if img.Seen {
		s.seenCount--
	}

	// Remove from slice
	s.images = append(s.images[:idx], s.images[idx+1:]...)
	delete(s.idSet, id)
	delete(s.idIndex, id)
	s.unindexImagePathsLocked(img)

	// Rebuild pathSet indices for remaining (O(N) but Remove is rare)
	for i := idx; i < len(s.images); i++ {
		s.indexImagePathsLocked(i, s.images[i])
	}

	s.removeFromBucketsLocked(id, img.DerivativePaths) // Incremental bucket removal
	s.avoidSet[id] = true
	if srcID := img.EffectiveSourceID(); srcID != "" && srcID != id {
		s.avoidSet[srcID] = true
	}
	s.scheduleSaveLocked()

	if s.fm != nil {
		s.fm.AsyncDeepDelete(id)
	}

	return img, true
}

// SeenCount returns the number of images that have been marked as seen.
func (s *ImageStore) SeenCount() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.seenCount
}

// Clear resets the store to an empty state, but preserves the avoid set (blocklist).
func (s *ImageStore) Clear() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.wipeEpoch.Add(1)
	s.images = make([]provider.Image, 0)
	s.idSet = make(map[string]bool)
	s.idIndex = make(map[string]int)
	s.pathSet = make(map[string]int)
	s.resolutionBuckets = make(map[string][]string)
	s.seenCount = 0
	s.scheduleSaveLocked()
}

// ResetFavorites clears the IsFavorited flag on all images in the store.
func (s *ImageStore) ResetFavorites() {
	s.mu.Lock()
	defer s.mu.Unlock()

	for i := range s.images {
		s.images[i].IsFavorited = false
	}
	s.scheduleSaveLocked()
}

func (s *ImageStore) Wipe() {
	s.Clear()
	s.mu.Lock()
	s.avoidSet = make(map[string]bool)
	s.mu.Unlock()
	if s.fm != nil {
		s.fm.AsyncCleanupOrphansLive(time.Time{}, s.Exists)
	}
}

// WipeEpoch returns a monotonically increasing counter bumped whenever Clear or Wipe resets the store.
func (s *ImageStore) WipeEpoch() uint64 {
	return s.wipeEpoch.Load()
}

func (s *ImageStore) GetKnownIDs() map[string]bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	known := make(map[string]bool, len(s.idSet))
	for k, v := range s.idSet {
		known[k] = v
	}
	return known
}

// RemoveByQueryID removes all images associated with a specific provider query ID.
func (s *ImageStore) RemoveByQueryID(queryID string) {
	s.mu.Lock()
	var remaining []provider.Image
	var toDelete []provider.Image
	newSeenCount := 0
	for _, img := range s.images {
		if img.SourceQueryID == queryID {
			toDelete = append(toDelete, img)
			delete(s.idSet, img.ID)
			log.Debugf("[RemoveByQueryID] Matched %s (Source: %s). Queueing for deletion.", img.ID, img.SourceQueryID)
			if img.FilePath != "" {
				delete(s.pathSet, img.FilePath)
			}
		} else {
			remaining = append(remaining, img)
			if img.Seen {
				newSeenCount++
			}
		}
	}
	s.images = remaining
	s.seenCount = newSeenCount

	// Re-index pathSet and idIndex
	s.idIndex = make(map[string]int, len(s.images))
	s.pathSet = make(map[string]int)
	for i, img := range s.images {
		s.indexImagePathsLocked(i, img)
	}
	s.rebuildBucketsLocked() // Ensure buckets are updated after batch removal

	s.scheduleSaveLocked()
	s.mu.Unlock()

	if s.fm != nil {
		ids := make([]string, len(toDelete))
		for i, img := range toDelete {
			ids[i] = img.ID
		}
		s.fm.AsyncDeepDeleteBatch(ids)
	}
}

func (s *ImageStore) List() []provider.Image {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneImages(s.images)
}

func (s *ImageStore) LoadAvoidSet(avoidSet map[string]bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.avoidSet = make(map[string]bool)
	for k, v := range avoidSet {
		s.avoidSet[k] = v
	}
}

func (s *ImageStore) LoadCache() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.cachePath == "" {
		return nil
	}

	file, err := os.Open(s.cachePath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	var decoded []provider.Image
	decodeErr := json.NewDecoder(file).Decode(&decoded)
	file.Close()
	if decodeErr != nil {
		return decodeErr
	}
	s.images = decoded

	// Namespacing Migration: Upgrade legacy IDs to namespaced format & collapse any colliding records
	migrationOccurred := s.migrateLegacyIDsLocked()
	if s.deduplicateImagesByIDLocked() {
		migrationOccurred = true
	}

	if migrationOccurred {
		log.Printf("Migration: Namespacing upgrade complete. Saving updated cache.")
		// No lock needed as we're inside LoadCache which holds mu.Lock()
		s.scheduleSaveLocked()
	}

	s.rebuildInternalStateLocked()
	return nil
}

func (s *ImageStore) SaveCache() {
	s.mu.RLock()
	snapshot := cloneImages(s.images)
	s.mu.RUnlock()

	s.saveCacheInternal(snapshot)
}

type namedWriteCloser interface {
	io.WriteCloser
	Name() string
}

func createCacheTempFile(dir, pattern string) (namedWriteCloser, error) {
	return os.CreateTemp(dir, pattern)
}

func (s *ImageStore) saveCacheInternal(images []provider.Image) {
	if s.saveFunc != nil {
		s.saveFunc()
	}

	if s.cachePath == "" {
		return
	}

	s.diskSaveMu.Lock()
	defer s.diskSaveMu.Unlock()

	writeCacheAtomically(s.cachePath, images, createCacheTempFile, os.Rename)
}

func writeCacheAtomically(
	cachePath string,
	images []provider.Image,
	createTemp func(dir, pattern string) (namedWriteCloser, error),
	renameFn func(string, string) error,
) {
	file, err := createTemp(filepath.Dir(cachePath), filepath.Base(cachePath)+".*.tmp")
	if err != nil {
		log.Printf("Store: Failed to save cache: %v", err)
		return
	}
	tmp := file.Name()

	if err := encodeAndCloseJSON(file, images); err != nil {
		_ = os.Remove(tmp)
		log.Printf("Store: Failed to encode cache: %v", err)
		return
	}

	if err := renameCacheWithRetry(tmp, cachePath, renameFn); err != nil {
		_ = os.Remove(tmp)
		log.Printf("Store: Failed to rename cache: %v", err)
	}
}

func encodeAndCloseJSON(w io.WriteCloser, v any) error {
	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	err := encoder.Encode(v)
	if closeErr := w.Close(); err == nil {
		err = closeErr
	}
	return err
}

func renameCacheWithRetry(src, dst string, renameFn func(string, string) error) error {
	var lastErr error
	for attempt := 0; attempt < 4; attempt++ {
		if attempt > 0 {
			time.Sleep(time.Duration(attempt*15) * time.Millisecond)
		}
		if err := renameFn(src, dst); err == nil {
			return nil
		} else {
			lastErr = err
		}
	}
	return lastErr
}

// GetIDsForResolution returns a list of IDs compatible with the given resolution.
func (s *ImageStore) GetIDsForResolution(resolution string) []string {
	s.mu.RLock()
	defer s.mu.RUnlock()

	ids, exists := s.resolutionBuckets[resolution]
	if !exists {
		return nil
	}

	res := make([]string, len(ids))
	copy(res, ids)
	return res
}

// FilterIDsExcludingQueries returns the subset of ids whose SourceQueryID is not in disallowed,
// performing O(1) index lookups under a single read lock with zero full-store map allocations.
func (s *ImageStore) FilterIDsExcludingQueries(ids []string, disallowed map[string]bool) []string {
	if len(ids) == 0 || len(disallowed) == 0 {
		return ids
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if idx, ok := s.idIndex[id]; ok && idx >= 0 && idx < len(s.images) && s.images[idx].ID == id {
			if disallowed[s.images[idx].SourceQueryID] {
				continue
			}
		}
		out = append(out, id)
	}
	return out
}

// FilterIDsByQuery filters candidate image IDs using their SourceQueryID under a single
// read lock without cloning full image maps, releasing store.mu before invoking allow.
func (s *ImageStore) FilterIDsByQuery(ids []string, allow func(queryID string) bool) []string {
	if len(ids) == 0 || allow == nil {
		return ids
	}
	s.mu.RLock()
	queryByID := make(map[string]string, len(s.images))
	for _, img := range s.images {
		queryByID[img.ID] = img.SourceQueryID
	}
	s.mu.RUnlock()

	out := make([]string, 0, len(ids))
	for _, id := range ids {
		qid, exists := queryByID[id]
		if !exists || allow(qid) {
			out = append(out, id)
		}
	}
	return out
}

// GetBucketSize returns the number of images available for a specific resolution.
func inferProviderFromID(id string) string {
	if idx := strings.IndexByte(id, '_'); idx > 0 {
		return id[:idx]
	}
	return ""
}

func effectiveImageProviderKey(img provider.Image) string {
	if p := strings.TrimSpace(img.Provider); p != "" {
		return p
	}
	return inferProviderFromID(img.ID)
}

func effectiveImageRotationGroupKey(img provider.Image, mode RotationBalanceMode) string {
	switch mode {
	case RotationBalanceUnweighted:
		return ""
	case RotationBalanceQuery:
		if q := strings.TrimSpace(img.SourceQueryID); q != "" {
			return q
		}
		return effectiveImageProviderKey(img)
	default:
		return effectiveImageProviderKey(img)
	}
}

// RotationGroupsForIDs resolves the rotation balance group key for each requested image ID
// under a single read lock according to mode.
func (s *ImageStore) RotationGroupsForIDs(ids []string, mode RotationBalanceMode) map[string]string {
	if len(ids) == 0 || mode == RotationBalanceUnweighted {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make(map[string]string, len(ids))
	for _, id := range ids {
		if idx, ok := s.idIndex[id]; ok && idx >= 0 && idx < len(s.images) && s.images[idx].ID == id {
			out[id] = effectiveImageRotationGroupKey(s.images[idx], mode)
		} else {
			out[id] = inferProviderFromID(id)
		}
	}
	return out
}

// ProvidersForIDs resolves the provider key for each requested image ID under a single read lock.
func (s *ImageStore) ProvidersForIDs(ids []string) map[string]string {
	return s.RotationGroupsForIDs(ids, RotationBalanceSource)
}

func selectFairEvictionVictims(finalImages []provider.Image, isTombstone func(provider.Image) bool, excessUsable int, mode RotationBalanceMode) map[int]bool {
	if excessUsable <= 0 {
		return nil
	}
	groups := make(map[string][]int)
	for i, img := range finalImages {
		if isTombstone(img) || isProtectedImage(img) {
			continue
		}
		key := effectiveImageRotationGroupKey(img, mode)
		groups[key] = append(groups[key], i)
	}

	victims := make(map[int]bool, excessUsable)
	for excessUsable > 0 && len(groups) > 0 {
		victimProv := ""
		maxCount := -1
		oldestFront := len(finalImages)
		for prov, idxs := range groups {
			if len(idxs) > maxCount || (len(idxs) == maxCount && idxs[0] < oldestFront) {
				victimProv = prov
				maxCount = len(idxs)
				oldestFront = idxs[0]
			}
		}
		idxs := groups[victimProv]
		victims[idxs[0]] = true
		if len(idxs) == 1 {
			delete(groups, victimProv)
		} else {
			groups[victimProv] = idxs[1:]
		}
		excessUsable--
	}
	return victims
}

func (s *ImageStore) GetBucketSize(resolution string) int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.resolutionBuckets[resolution])
}

// ImageSyncAction defines the cleanup action required for an image.
type ImageSyncAction int

const (
	ImageActionKeep        ImageSyncAction = iota
	ImageActionDelete                      // Prune: Delete everything (Master + Derivatives)
	ImageActionInvalidate                  // Refresh: Delete only derivatives (Keep Master)
	ImageActionUpdateFlags                 // Fast-sync: Preserve unaffected derivatives, update framing flags in-place
)

func (s *ImageStore) Sync(limit int, targetFlags map[string]bool, activeQueryIDs map[string]bool) {
	if s.fm == nil {
		return
	}

	if limit <= 0 {
		limit = 50
	}

	s.mu.RLock()
	candidates := cloneImages(s.images)
	balanceFn := s.balanceModeFunc
	onScreenFn := s.onScreenIDFunc
	s.mu.RUnlock()

	balanceMode := RotationBalanceSource
	if balanceFn != nil {
		balanceMode = balanceFn()
	}

	badIDs := make(map[string]ImageSyncAction)

	// 1. Determine actions for all candidates
	for _, img := range candidates {
		action := s.determineSyncActionWithOnScreen(img, activeQueryIDs, targetFlags, onScreenFn)
		if action != ImageActionKeep {
			badIDs[img.ID] = action
		}
	}

	s.mu.Lock()
	var finalImages []provider.Image
	var idsToDelete []string
	var idsToInvalidate []string

	// 2. Apply Actions (Delete/Invalidate)
	for _, img := range s.images {
		action, exists := badIDs[img.ID]
		if !exists || action == ImageActionKeep {
			finalImages = append(finalImages, img)
			continue
		}

		if action == ImageActionUpdateFlags {
			effProv := framingProviderForImage(img)
			updatedFlags := make(map[string]bool, len(targetFlags)+4)
			for k, v := range img.ProcessingFlags {
				if isProcessingMetadataFlag(k) && v {
					updatedFlags[k] = true
				}
			}
			for k, v := range targetFlags {
				if isOtherProviderMuseumFlag(k, effProv) {
					continue
				}
				updatedFlags[k] = v
			}
			img.ProcessingFlags = updatedFlags
			finalImages = append(finalImages, img)
			continue
		}

		if action == ImageActionInvalidate {
			// Invalidate: Keep Master, Reset Flags/Paths
			effProv := framingProviderForImage(img)
			img.FilePath = ""
			img.DerivativePaths = make(map[string]string)
			img.ProcessingFlags = make(map[string]bool)
			for k, v := range targetFlags {
				if isOtherProviderMuseumFlag(k, effProv) {
					continue
				}
				img.ProcessingFlags[k] = v
			}
			finalImages = append(finalImages, img)
			idsToInvalidate = append(idsToInvalidate, img.ID)
		} else {
			// ActionDelete
			idsToDelete = append(idsToDelete, img.ID)
			delete(s.idSet, img.ID)
		}
	}

	// 3. Prune Limit (apply CacheSize strictly to non-tombstone entries; cap 0-file tombstones separately)
	usableEntries := 0
	tombstoneEntries := 0
	for _, img := range finalImages {
		if s.isIncompatibleTombstone(img) {
			tombstoneEntries++
		} else {
			usableEntries++
		}
	}

	excessUsable := 0
	if usableEntries > limit {
		excessUsable = usableEntries - limit
	}
	excessTombstones := 0
	if tombstoneEntries > MaxIncompatibleTombstones {
		excessTombstones = tombstoneEntries - MaxIncompatibleTombstones
	}

	if excessUsable > 0 || excessTombstones > 0 {
		evictIndices := selectFairEvictionVictims(finalImages, s.isIncompatibleTombstone, excessUsable, balanceMode)
		groomed := make([]provider.Image, 0, len(finalImages))
		for i, img := range finalImages {
			if s.isIncompatibleTombstone(img) {
				if excessTombstones > 0 {
					excessTombstones--
					delete(s.idSet, img.ID)
					continue
				}
				groomed = append(groomed, img)
				continue
			}
			if evictIndices[i] {
				idsToDelete = append(idsToDelete, img.ID)
				delete(s.idSet, img.ID)
				continue
			}
			groomed = append(groomed, img)
		}
		finalImages = groomed
	}

	// 4. Update State
	s.images = finalImages
	s.rebuildInternalStateLocked()
	s.scheduleSaveLocked()
	s.mu.Unlock()

	// 5. Async Cleanup
	log.Debugf("[Sync] Completed. Final Count: %d. Deleting: %d. Invalidating: %d.", len(finalImages), len(idsToDelete), len(idsToInvalidate))
	if len(idsToDelete) > 0 {
		log.Debugf("[Sync] Deleting IDs: %v", idsToDelete)
	}
	s.performAsyncCleanup(idsToDelete, idsToInvalidate)
}

func isProtectedImage(img provider.Image) bool {
	return img.IsFavorited || img.Provider == "Favorites" || strings.Contains(img.ID, "_favorite_images_")
}

func (s *ImageStore) isIncompatibleTombstone(img provider.Image) bool {
	return !hasDisplayableDerivative(img) && s.hasIncompatibleFlags(img)
}

// determineSyncAction decides what to do with an image during sync.
func (s *ImageStore) determineSyncAction(img provider.Image, activeQueryIDs map[string]bool, targetFlags map[string]bool) ImageSyncAction {
	s.mu.RLock()
	onScreenFn := s.onScreenIDFunc
	s.mu.RUnlock()
	return s.determineSyncActionWithOnScreen(img, activeQueryIDs, targetFlags, onScreenFn)
}

func (s *ImageStore) determineSyncActionWithOnScreen(img provider.Image, activeQueryIDs map[string]bool, targetFlags map[string]bool, onScreenFn func(string) bool) ImageSyncAction {
	isProtected := isProtectedImage(img)
	isEphemeralOnScreen := img.SourceQueryID == EphemeralMCPQueryID && onScreenFn != nil && onScreenFn(img.ID)

	// Strict Mode Check
	if activeQueryIDs != nil && !isProtected && !isEphemeralOnScreen {
		isActive := img.SourceQueryID != "" && activeQueryIDs[img.SourceQueryID]
		isOrphan := img.SourceQueryID == ""
		if isOrphan || !isActive {
			log.Debugf("[Sync] Marking %s for deletion. Orphan: %v, ActiveSource: %v (SourceID: '%s')", img.ID, isOrphan, isActive, img.SourceQueryID)
			return ImageActionDelete
		}
	}

	// AvoidSet Check
	if (s.avoidSet[img.ID] || (img.SourceID != "" && s.avoidSet[img.SourceID])) && !isProtected {
		return ImageActionDelete
	}

	// Master File Check
	if !s.masterFileExists(img.ID) {
		// Keep 0-file incompatible:* tombstones ONLY while their stamped processing-mode flags
		// match the active configuration AND none of the rejected resolutions have become compatible
		// under updated geometric rules (e.g. after loosening compiled crop-loss defaults on upgrade).
		if s.hasIncompatibleFlags(img) &&
			(len(targetFlags) == 0 || s.flagsMatch(img, targetFlags)) &&
			!s.hasNowCompatibleRejectionTag(img) {
			return ImageActionKeep
		}
		return ImageActionDelete
	}

	// Never-Upscale Self-Healing Check: evict stale derivatives whose target resolution
	// exceeds the recorded master dimensions when SmartFit is active.
	if img.ProcessingFlags["SmartFit"] && hasUpscaledDerivative(img) {
		log.Debugf("[Sync] Invalidating stale upscaled derivative(s) for %s (%dx%d).", img.ID, img.Width, img.Height)
		return ImageActionInvalidate
	}

	// Geometric Compatibility Self-Healing Check: evict stale derivatives that no longer satisfy
	// active SmartFit / VirtualFraming shapeFit rules, or clear stale incompatible:* tags on cached
	// masters when a previously rejected display is now eligible.
	if s.hasIncompatibleDerivative(img) || s.hasNowCompatibleRejectionTag(img) {
		log.Debugf("[Sync] Invalidating stale geometrically incompatible derivative(s)/tag(s) for %s (%dx%d).", img.ID, img.Width, img.Height)
		return ImageActionInvalidate
	}

	// Flag Mismatch Check
	if len(targetFlags) > 0 {
		if !s.flagsMatch(img, targetFlags) {
			if s.canSyncFramingFlagsInPlace(img, targetFlags) {
				return ImageActionUpdateFlags
			}
			return ImageActionInvalidate
		}
	}

	return ImageActionKeep
}

func (s *ImageStore) hasNowCompatibleRejectionTag(img provider.Image) bool {
	return anyRejectedResolutionCompatible(img, s.DerivativeCompatibleFunc)
}

func anyRejectedResolutionCompatible(img provider.Image, isCompatible func(provider.Image, int, int) bool) bool {
	if isCompatible == nil || img.Width <= 0 || img.Height <= 0 || len(img.ProcessingFlags) == 0 {
		return false
	}
	for k, v := range img.ProcessingFlags {
		if !v || !strings.HasPrefix(k, "incompatible:") {
			continue
		}
		resKey := strings.TrimPrefix(k, "incompatible:")
		wStr, hStr, ok := strings.Cut(resKey, "x")
		if !ok {
			continue
		}
		resW, errW := strconv.Atoi(wStr)
		resH, errH := strconv.Atoi(hStr)
		if errW == nil && errH == nil && resW > 0 && resH > 0 {
			if isCompatible(img, resW, resH) {
				return true
			}
		}
	}
	return false
}

func (s *ImageStore) hasIncompatibleDerivative(img provider.Image) bool {
	if s.DerivativeCompatibleFunc == nil || img.Width <= 0 || img.Height <= 0 || len(img.DerivativePaths) == 0 {
		return false
	}
	for resKey := range img.DerivativePaths {
		wStr, hStr, ok := strings.Cut(resKey, "x")
		if !ok {
			continue
		}
		resW, errW := strconv.Atoi(wStr)
		resH, errH := strconv.Atoi(hStr)
		if errW == nil && errH == nil && resW > 0 && resH > 0 {
			if !s.DerivativeCompatibleFunc(img, resW, resH) {
				return true
			}
		}
	}
	return false
}

func parsePositiveResolutionKey(resKey string) (int, int, bool) {
	wStr, hStr, ok := strings.Cut(resKey, "x")
	if !ok {
		return 0, 0, false
	}
	resW, errW := strconv.Atoi(wStr)
	resH, errH := strconv.Atoi(hStr)
	if errW != nil || errH != nil || resW <= 0 || resH <= 0 {
		return 0, 0, false
	}
	return resW, resH, true
}

func hasUpscaledDerivative(img provider.Image) bool {
	if img.Width <= 0 || img.Height <= 0 || len(img.DerivativePaths) == 0 {
		return false
	}
	for resKey := range img.DerivativePaths {
		if resW, resH, ok := parsePositiveResolutionKey(resKey); ok {
			if img.Width < resW || img.Height < resH {
				return true
			}
		}
	}
	return false
}

func (s *ImageStore) hasIncompatibleFlags(img provider.Image) bool {
	for k, v := range img.ProcessingFlags {
		if v && strings.HasPrefix(k, "incompatible:") {
			return true
		}
	}
	return false
}

func (s *ImageStore) masterFileExists(id string) bool {
	if s.fm == nil {
		return false
	}
	_, err := s.fm.ResolveMasterPath(id, s.getStatFunc())
	return err == nil
}

func isProcessingMetadataFlag(key string) bool {
	return strings.HasPrefix(key, "incompatible:") ||
		strings.HasPrefix(key, "VirtualFramed:") ||
		strings.HasPrefix(key, "VirtualMatted:")
}

func isOtherProviderMuseumFlag(key, imgProvider string) bool {
	return strings.HasPrefix(key, "MuseumFraming:") && key != "MuseumFraming:"+imgProvider
}

func isFrameAppearanceFlag(key string) bool {
	return key == "WallNeutral" ||
		key == "Matting" ||
		key == "PaperMatting" ||
		key == "FrameMiter3D" ||
		key == "FrameArchetypesV1" ||
		strings.HasPrefix(key, "FrameSize_")
}

func isFrameEligibilityFlag(key string) bool {
	return key == "FrameFallback" ||
		key == "FrameBalanced" ||
		key == "FrameAggressive" ||
		strings.HasPrefix(key, "TuningFrame_")
}

func hasVirtualFramedDerivative(img provider.Image) bool {
	for k, v := range img.ProcessingFlags {
		if v && strings.HasPrefix(k, "VirtualFramed:") {
			return true
		}
	}
	for _, opts := range img.Tuning {
		if opts.FrameOverride == provider.FrameOverrideForceOn {
			return true
		}
	}
	return false
}

// canSyncFramingFlagsInPlace returns true when an image has probed ground-truth dimensions,
// already passed live geometric compatibility checks (no evicted or newly rescued displays),
// and ONLY virtual-framing flags changed in ways that cannot alter its existing derivative pixels
// (e.g., full-bleed unframed crops when any framing setting changes, or already-framed works
// when only Balanced <-> Aggressive eligibility changed without altering frame appearance).
func (s *ImageStore) canSyncFramingFlagsInPlace(img provider.Image, target map[string]bool) bool {
	if s.DerivativeCompatibleFunc == nil || img.Width <= 0 || img.Height <= 0 || !hasDisplayableDerivative(img) {
		return false
	}

	effProv := framingProviderForImage(img)
	appearanceDiffers := false
	for k, v := range target {
		if isOtherProviderMuseumFlag(k, effProv) {
			continue
		}
		if img.ProcessingFlags[k] != v {
			if isFrameAppearanceFlag(k) {
				appearanceDiffers = true
				continue
			}
			if isFrameEligibilityFlag(k) {
				continue
			}
			return false
		}
	}
	for k, v := range img.ProcessingFlags {
		if isProcessingMetadataFlag(k) || isOtherProviderMuseumFlag(k, effProv) {
			continue
		}
		if target[k] != v {
			if isFrameAppearanceFlag(k) {
				appearanceDiffers = true
				continue
			}
			if isFrameEligibilityFlag(k) {
				continue
			}
			return false
		}
	}

	if appearanceDiffers && hasVirtualFramedDerivative(img) {
		return false
	}
	return true
}

func (s *ImageStore) flagsMatch(img provider.Image, target map[string]bool) bool {
	return processingFlagsMatch(img, target)
}

func processingFlagsMatch(img provider.Image, target map[string]bool) bool {
	// Compare only the processing-mode keys from `target` that apply to this image.
	// img.ProcessingFlags may also contain per-resolution metadata tags
	// ("incompatible:<WxH>", "VirtualFramed:<WxH>"), and `target` may contain
	// "MuseumFraming:<providerID>" flags for other museum providers.
	effProv := framingProviderForImage(img)
	for k, v := range target {
		if isOtherProviderMuseumFlag(k, effProv) {
			continue
		}
		if img.ProcessingFlags[k] != v {
			return false
		}
	}
	// Reverse check: ensure the image doesn't have processing-mode keys
	// that aren't in target (e.g. a previous FrameSize_X.XX or disabled MuseumFraming:<ID>).
	for k, v := range img.ProcessingFlags {
		if isProcessingMetadataFlag(k) || isOtherProviderMuseumFlag(k, effProv) {
			continue
		}
		if target[k] != v {
			return false
		}
	}
	return true
}

func (s *ImageStore) rebuildInternalStateLocked() {
	s.idSet = make(map[string]bool, len(s.images))
	s.idIndex = make(map[string]int, len(s.images))
	s.pathSet = make(map[string]int)
	s.resolutionBuckets = make(map[string][]string)
	s.seenCount = 0
	for i, img := range s.images {
		s.idSet[img.ID] = true
		s.indexImagePathsLocked(i, img)
		if img.Seen {
			s.seenCount++
		}
		if img.SourceQueryID == EphemeralMCPQueryID {
			continue
		}
		for res := range img.DerivativePaths {
			s.resolutionBuckets[res] = append(s.resolutionBuckets[res], img.ID)
		}
	}
}

func (s *ImageStore) performAsyncCleanup(idsToDelete, idsToInvalidate []string) {
	if s.fm == nil {
		return
	}
	if len(idsToDelete) > 0 {
		s.fm.AsyncDeepDeleteBatch(idsToDelete)
	}
	if len(idsToInvalidate) > 0 {
		s.fm.AsyncDeleteDerivativesBatch(idsToInvalidate)
	}
}

// WaitTimeout waits for in-flight store file operations to drain up to timeout.
func (s *ImageStore) WaitTimeout(timeout time.Duration) bool {
	if s.fm != nil {
		return s.fm.WaitTimeout(timeout)
	}
	return true
}

// Close closes the underlying FileManager if present.
func (s *ImageStore) Close() {
	if s.fm != nil {
		s.fm.Close()
	}
}

// migrateLegacyIDsLocked upgrades legacy image IDs to the namespaced format (Provider_ID).
// CALLER MUST HOLD s.mu.Lock()
func (s *ImageStore) migrateLegacyIDsLocked() bool {
	migrationOccurred := false
	for i, img := range s.images {
		// Rule: Only online providers had raw numeric/string IDs.
		// Skip Favorites (already namespaced via filenames) and already-namespaced IDs.
		if img.Provider != "" && img.Provider != "Favorites" {
			prefix := img.Provider + "_"
			if !strings.HasPrefix(img.ID, prefix) {
				oldID := img.ID
				newID := prefix + oldID
				log.Printf("Migration: Upgrading legacy image ID %s -> %s for provider %s", oldID, newID, img.Provider)

				// 1. Rename files on disk (Master and Derivatives)
				if s.fm != nil {
					if err := s.fm.RenameAllAssets(oldID, newID); err != nil {
						log.Printf("Migration: Failed to rename assets for %s: %v", oldID, err)
					}
				}

				// 2. Update Image Metadata
				s.images[i].ID = newID

				// 3. Update Derivative Paths
				if img.DerivativePaths != nil {
					newPaths := make(map[string]string)
					for res, oldPath := range img.DerivativePaths {
						// Derivative paths include the ID in the filename
						newPath := strings.Replace(oldPath, oldID, newID, 1)
						newPaths[res] = newPath
					}
					s.images[i].DerivativePaths = newPaths
				}

				// 4. Update FilePath
				if img.FilePath != "" {
					s.images[i].FilePath = strings.Replace(img.FilePath, oldID, newID, 1)
				}

				migrationOccurred = true
			}
		}
	}
	return migrationOccurred
}

// deduplicateImagesByIDLocked collapses duplicate ID entries in s.images (such as legacy unprefixed
// GooglePhotos LocalFolder_* entries that collided with already-migrated GooglePhotos_LocalFolder_*
// entries across restarts), preserving active DerivativePaths and user flags.
// CALLER MUST HOLD s.mu.Lock()
func (s *ImageStore) deduplicateImagesByIDLocked() bool {
	if len(s.images) <= 1 {
		return false
	}
	seenIdx := make(map[string]int, len(s.images))
	deduped := make([]provider.Image, 0, len(s.images))
	changed := false

	for _, img := range s.images {
		if idx, exists := seenIdx[img.ID]; exists {
			deduped[idx] = mergeDuplicateImages(deduped[idx], img)
			changed = true
			continue
		}
		seenIdx[img.ID] = len(deduped)
		deduped = append(deduped, img)
	}

	if changed {
		s.images = deduped
		log.Printf("Migration: Deduplicated colliding image cache records down to %d unique entries.", len(s.images))
	}
	return changed
}

func mergeDuplicateImages(a, b provider.Image) provider.Image {
	primary, secondary := a, b
	if countDisplayableDerivatives(b) > countDisplayableDerivatives(a) {
		primary, secondary = b, a
	}

	primary.IsFavorited = a.IsFavorited || b.IsFavorited
	primary.Seen = a.Seen || b.Seen
	if primary.Width <= 0 && secondary.Width > 0 {
		primary.Width = secondary.Width
		primary.Height = secondary.Height
	}
	if primary.SourceQueryID == "" && secondary.SourceQueryID != "" {
		primary.SourceQueryID = secondary.SourceQueryID
	}
	if len(secondary.Tuning) > 0 {
		if primary.Tuning == nil {
			primary.Tuning = make(map[string]provider.TuningOptions, len(secondary.Tuning))
		}
		for k, v := range secondary.Tuning {
			if _, exists := primary.Tuning[k]; !exists {
				primary.Tuning[k] = v
			}
		}
	}
	if len(primary.ProcessingFlags) == 0 && len(secondary.ProcessingFlags) > 0 {
		primary.ProcessingFlags = make(map[string]bool, len(secondary.ProcessingFlags))
		for k, v := range secondary.ProcessingFlags {
			primary.ProcessingFlags[k] = v
		}
	}
	return primary
}

func countDisplayableDerivatives(img provider.Image) int {
	cnt := 0
	for k, p := range img.DerivativePaths {
		if k != "thumbnail" && p != "" {
			cnt++
		}
	}
	if cnt == 0 && img.FilePath != "" {
		cnt = 1
	}
	return cnt
}

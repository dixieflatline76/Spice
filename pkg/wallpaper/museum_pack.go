package wallpaper

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/dixieflatline76/Spice/v3/config"
	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/dixieflatline76/Spice/v3/util"
	"github.com/dixieflatline76/Spice/v3/util/log"
)

// AICollectionsDirName is the managed subdirectory inside config.GetAppDir() where
// Spice materializes curated multi-museum local folders.
const (
	AICollectionsDirName    = "ai_collections"
	maxAICollectionArtworks = 16
	maxFirstSyncAttempts    = 6
)

var (
	aiCollectionsRootMu       sync.RWMutex
	aiCollectionsRootOverride string
	aiCollectionNonceSeq      atomic.Uint64
	errNoMuseumArtMatches     = errors.New("no compatible museum artworks found")
)

type aiPackWorker struct {
	cancel context.CancelFunc
	done   chan struct{}
}

// ArtPackRequest describes a transport-agnostic curated museum collection request.
// MCP passes BadgeSuffix="(AI Added)"; future Tray/Quick Bar search can reuse it directly.
type ArtPackRequest struct {
	Provider          string // Optional explicit museum alias (empty/"auto" blends all ready museum catalogs)
	Query             string // Concise keywords or direct museum artwork URL
	Description       string // Human-friendly collection title (e.g. "Renoir Paintings")
	BadgeSuffix       string // Optional provenance badge appended to title (e.g. "(AI Added)")
	TargetMonitorKeys []string
	TargetMonitorsSet bool // True when caller explicitly supplied display targets (including All Displays)
	WantActive        bool
	ShowWhenReady     bool
}

type artPackCandidate struct {
	sp  provider.CatalogSearchProvider
	img provider.Image
}

// AICollectionsRootDir returns the absolute root directory for Spice-managed AI collections.
func AICollectionsRootDir() string {
	aiCollectionsRootMu.RLock()
	override := aiCollectionsRootOverride
	aiCollectionsRootMu.RUnlock()
	if strings.TrimSpace(override) != "" {
		return filepath.Clean(override)
	}
	return filepath.Join(config.GetAppDir(), AICollectionsDirName)
}

// SetAICollectionsRootDirForTest redirects AICollectionsRootDir to dir for hermetic tests
// and returns a restore function.
func SetAICollectionsRootDirForTest(dir string) func() {
	aiCollectionsRootMu.Lock()
	prev := aiCollectionsRootOverride
	aiCollectionsRootOverride = dir
	aiCollectionsRootMu.Unlock()
	return func() {
		aiCollectionsRootMu.Lock()
		aiCollectionsRootOverride = prev
		aiCollectionsRootMu.Unlock()
	}
}

// IsManagedAICollectionPath reports whether targetPath is a direct child directory strictly
// contained inside AICollectionsRootDir(). It returns false for the root itself, parent
// traversals, sibling directories, nested grandchildren, or unrelated user folders.
func IsManagedAICollectionPath(targetPath string) bool {
	trimmed := strings.TrimSpace(targetPath)
	if trimmed == "" {
		return false
	}
	root := filepath.Clean(AICollectionsRootDir())
	if absRoot, err := filepath.Abs(root); err == nil {
		root = absRoot
	}
	target := filepath.Clean(trimmed)
	if absTarget, err := filepath.Abs(target); err == nil {
		target = absTarget
	}
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	rel = filepath.Clean(rel)
	if rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return false
	}
	// Require a single direct child folder name (no nested subdirectories or volume/path separators)
	return !strings.ContainsAny(rel, `/\`)
}

// FormatCollectionTitleWithBadge normalizes desc (or title-cases fallbackQuery when desc is empty)
// and idempotently appends badge (e.g. "(AI Added)") if non-empty.
func FormatCollectionTitleWithBadge(desc, fallbackQuery, badge string) string {
	base := strings.Join(strings.Fields(strings.TrimSpace(desc)), " ")
	if base == "" {
		base = titleCaseCollectionWords(fallbackQuery)
	}
	if base == "" {
		base = "Art Collection"
	}
	b := strings.TrimSpace(badge)
	if b == "" {
		return base
	}
	if strings.HasSuffix(strings.ToLower(base), strings.ToLower(b)) {
		prefix := strings.TrimSpace(base[:len(base)-len(b)])
		if prefix == "" {
			return b
		}
		return prefix + " " + b
	}
	return base + " " + b
}

func titleCaseCollectionWords(raw string) string {
	words := strings.Fields(strings.TrimSpace(raw))
	if len(words) == 0 {
		return ""
	}
	for i, w := range words {
		runes := []rune(w)
		for j, r := range runes {
			if unicode.IsLetter(r) {
				runes[j] = unicode.ToUpper(r)
				break
			}
		}
		words[i] = string(runes)
	}
	return strings.Join(words, " ")
}

func buildAICollectionSlug(rawProvider, rawQuery string) string {
	normProv := strings.ToLower(strings.TrimSpace(rawProvider))
	if normProv == "auto" {
		normProv = ""
	}
	normQuery := strings.ToLower(strings.Join(strings.Fields(strings.TrimSpace(rawQuery)), " "))
	sum := sha256.Sum256([]byte(normProv + ":" + normQuery))
	hashPart := hex.EncodeToString(sum[:4])

	var sb strings.Builder
	lastUnderscore := false
	for _, r := range normQuery {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			sb.WriteRune(r)
			lastUnderscore = false
		} else if !lastUnderscore && sb.Len() > 0 {
			sb.WriteByte('_')
			lastUnderscore = true
		}
		if sb.Len() >= 28 {
			break
		}
	}
	prefix := strings.Trim(sb.String(), "_")
	if prefix == "" {
		prefix = "collection"
	}
	return prefix + "_" + hashPart
}

func newUniqueAICollectionDirName(packKey string) string {
	return fmt.Sprintf("%s-%08x%x", packKey, time.Now().UnixNano()&0xffffffff, aiCollectionNonceSeq.Add(1))
}

func matchesAICollectionPackKey(dirPath, packKey string) bool {
	if !IsManagedAICollectionPath(dirPath) {
		return false
	}
	base := strings.ToLower(filepath.Base(filepath.Clean(dirPath)))
	if idx := strings.IndexByte(base, '-'); idx > 0 {
		base = base[:idx]
	}
	return base == strings.ToLower(packKey)
}

func (wp *Plugin) findExistingAICollection(packKey string) (ImageQuery, bool) {
	if wp == nil || wp.cfg == nil {
		return ImageQuery{}, false
	}
	for _, q := range wp.cfg.GetLocalFolderQueries() {
		if matchesAICollectionPackKey(q.URL, packKey) {
			return q, true
		}
	}
	return ImageQuery{}, false
}

func sanitizeArtworkFilename(providerID, artID, ext string) string {
	trimmed := strings.TrimSpace(artID)
	if pfx := strings.TrimSpace(providerID) + "_"; len(pfx) > 1 && strings.HasPrefix(strings.ToLower(trimmed), strings.ToLower(pfx)) {
		trimmed = trimmed[len(pfx):]
	}
	cleanID := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			return r
		}
		return '_'
	}, trimmed)
	cleanID = strings.Trim(cleanID, "._")
	if cleanID == "" {
		cleanID = "artwork"
	}
	return fmt.Sprintf("%s_%s%s", providerID, cleanID, ext)
}

func decodedFormatToExt(format string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "jpeg":
		return ".jpg", true
	case "png":
		return ".png", true
	case "webp":
		return ".webp", true
	default:
		return "", false
	}
}

func probeDecodedFormatAndDims(path string) (int, int, string, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, 0, "", err
	}
	cfg, format, decodeErr := image.DecodeConfig(f)
	_ = f.Close()
	if decodeErr != nil {
		return 0, 0, "", decodeErr
	}
	ext, ok := decodedFormatToExt(format)
	if !ok {
		return 0, 0, "", fmt.Errorf("unsupported image format %q", format)
	}
	return cfg.Width, cfg.Height, ext, nil
}

func writeLocalFolderMetadataAtomic(dir, collectionDesc string, filesMeta map[string]map[string]string) error {
	payload := struct {
		Description string                       `json:"description"`
		Files       map[string]map[string]string `json:"files"`
	}{
		Description: collectionDesc,
		Files:       filesMeta,
	}
	data, _ := json.MarshalIndent(payload, "", "  ")
	tmpPath := filepath.Join(dir, fmt.Sprintf("metadata.%d.spice_tmp", time.Now().UnixNano()))
	if err := os.WriteFile(tmpPath, data, 0600); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, filepath.Join(dir, "metadata.json")); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

func canonicalUpstreamArtworkID(providerID, artID string) string {
	prov := strings.TrimSpace(providerID)
	raw := strings.TrimSpace(artID)
	if raw == "" {
		return ""
	}
	if prov == "" {
		return raw
	}
	pfx := prov + "_"
	if strings.HasPrefix(strings.ToLower(raw), strings.ToLower(pfx)) {
		return prov + "_" + raw[len(pfx):]
	}
	return pfx + raw
}

func buildLocalMetadataEntry(providerID string, img provider.Image) map[string]string {
	entry := map[string]string{
		"attribution": img.Attribution,
		"product_url": img.ViewURL,
	}
	if strings.TrimSpace(providerID) != "" {
		entry["source_provider"] = providerID
	}
	if srcID := canonicalUpstreamArtworkID(providerID, img.ID); srcID != "" {
		entry["source_id"] = srcID
	}
	if strings.TrimSpace(img.Title) != "" {
		entry["title"] = img.Title
	}
	if strings.TrimSpace(img.Artist) != "" {
		entry["artist"] = img.Artist
	}
	if strings.TrimSpace(img.Year) != "" {
		entry["year"] = img.Year
	}
	if strings.TrimSpace(img.Description) != "" {
		entry["description"] = img.Description
	}
	return entry
}

func (wp *Plugin) registeredCatalogOnlySearchProviders() []provider.CatalogSearchProvider {
	all := wp.registeredCatalogSearchProviders()
	out := make([]provider.CatalogSearchProvider, 0, len(all))
	for _, sp := range all {
		if _, isPersisted := sp.(provider.SearchQueryProvider); !isPersisted {
			out = append(out, sp)
		}
	}
	return out
}

func interleaveArtPackCandidates(perProvider [][]artPackCandidate) []artPackCandidate {
	var out []artPackCandidate
	seen := make(map[string]bool)
	maxLen := 0
	for _, list := range perProvider {
		if len(list) > maxLen {
			maxLen = len(list)
		}
	}
	for idx := 0; idx < maxLen; idx++ {
		for _, list := range perProvider {
			if idx >= len(list) {
				continue
			}
			cand := list[idx]
			key := cand.sp.ID() + ":" + cand.img.ID
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, cand)
		}
	}
	return out
}

func (wp *Plugin) isArtPackDimsCompatible(providerID string, width, height int, targetMonitors []Monitor) bool {
	if wp.imgProcessor == nil {
		return true
	}
	resolutions := GetUniqueResolutions(targetMonitors)
	if len(resolutions) == 0 {
		return true
	}
	for _, res := range resolutions {
		if err := wp.isCompatibleWithMonitor(providerID, width, height, res.Width, res.Height); err == nil {
			return true
		}
	}
	return false
}

func (wp *Plugin) downloadArtPackItem(ctx context.Context, folderDir string, cand artPackCandidate, targetMonitors []Monitor) (string, map[string]string, error) {
	if strings.TrimSpace(cand.img.Path) == "" {
		return "", nil, fmt.Errorf("empty download URL for %s", cand.img.ID)
	}
	client := wp.httpClient
	if cp, ok := cand.sp.(provider.CustomClientProvider); ok && cp.GetClient() != nil {
		client = cp.GetClient()
	}
	if client == nil {
		client = http.DefaultClient
	}

	tmpPath := filepath.Join(folderDir, fmt.Sprintf("%s_%d.download_tmp", sanitizeArtworkFilename(cand.sp.ID(), cand.img.ID, ""), time.Now().UnixNano()))
	if _, err := wp.downloadMasterFile(ctx, client, cand.img.Path, tmpPath, cand.sp); err != nil {
		_ = os.Remove(tmpPath)
		return "", nil, err
	}

	w, h, ext, err := probeDecodedFormatAndDims(tmpPath)
	if err != nil {
		_ = os.Remove(tmpPath)
		return "", nil, err
	}
	if !wp.isArtPackDimsCompatible(cand.sp.ID(), w, h, targetMonitors) {
		_ = os.Remove(tmpPath)
		return "", nil, fmt.Errorf("downloaded artwork %s (%dx%d) is incompatible with targeted displays", cand.img.ID, w, h)
	}

	finalName := sanitizeArtworkFilename(cand.sp.ID(), cand.img.ID, ext)
	finalPath := filepath.Join(folderDir, finalName)
	if err := os.Rename(tmpPath, finalPath); err != nil {
		_ = os.Remove(tmpPath)
		return "", nil, err
	}
	return finalName, buildLocalMetadataEntry(cand.sp.ID(), cand.img), nil
}

func (wp *Plugin) resetQueryPage(queryID string) {
	wp.downloadMutex.Lock()
	if wp.queryPages == nil {
		wp.queryPages = make(map[string]*util.SafeCounter)
	}
	if pg, ok := wp.queryPages[queryID]; ok && pg != nil {
		pg.Set(1)
	} else {
		wp.queryPages[queryID] = util.NewSafeIntWithValue(1)
	}
	wp.downloadMutex.Unlock()
}

func (wp *Plugin) waitInFlightQueryDrain(ctx context.Context, queryID string) {
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		if _, busy := wp.inFlightQueries.Load(queryID); !busy {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (wp *Plugin) clearAIPackWorker(queryID string, w *aiPackWorker) {
	if cur, ok := wp.aiPackWorkers.Load(queryID); ok && cur == w {
		wp.aiPackWorkers.Delete(queryID)
	}
}

func (wp *Plugin) stopAIPackWorker(queryID string) {
	if raw, ok := wp.aiPackWorkers.LoadAndDelete(queryID); ok {
		if w, ok2 := raw.(*aiPackWorker); ok2 && w != nil {
			w.cancel()
			<-w.done
		}
	}
}

func (wp *Plugin) stopAllAIPackWorkers() {
	wp.aiPackWorkers.Range(func(key, value any) bool {
		if w, ok := value.(*aiPackWorker); ok && w != nil {
			w.cancel()
			<-w.done
		}
		wp.aiPackWorkers.Delete(key)
		return true
	})
}

func (wp *Plugin) onAICollectionRemoved(queryID, dirPath string) {
	wp.stopAIPackWorker(queryID)
	if IsManagedAICollectionPath(dirPath) {
		if err := os.RemoveAll(dirPath); err != nil {
			log.Printf("[WARN] Failed to remove AI collection directory %s: %v", dirPath, err)
		}
	}
}

// CurateArtCollection searches museum CatalogSearchProvider(s), materializes display-compatible
// raw Master artworks + metadata.json into <AppDir>/ai_collections/<slug>-<nonce>/, registers a
// LocalFolder query, and hydrates remaining artworks asynchronously.
func (wp *Plugin) CurateArtCollection(req ArtPackRequest) (ImageQuery, bool, error) {
	if strings.TrimSpace(req.Query) == "" {
		return ImageQuery{}, false, fmt.Errorf("query cannot be empty")
	}
	route, err := wp.routeCatalogSearch(
		"curate_art_collection",
		req.Provider,
		provider.QueryBuildRequest{
			Query:       req.Query,
			Style:       provider.QueryStyleClassicArt,
			Description: req.Description,
		},
		nil,
		wp.registeredCatalogOnlySearchProviders(),
	)
	if err != nil {
		return ImageQuery{}, false, err
	}
	return wp.curateArtCollectionWithProviders(req, route.ranked, route.isExplicitOrURL)
}

func (wp *Plugin) curateArtCollectionWithProviders(req ArtPackRequest, candidateProviders []provider.CatalogSearchProvider, isExplicit bool) (ImageQuery, bool, error) {
	providers := make([]provider.CatalogSearchProvider, 0, len(candidateProviders))
	var throttledExplicit provider.CatalogSearchProvider
	for _, sp := range candidateProviders {
		if wp.isProviderThrottled(sp) {
			if isExplicit && throttledExplicit == nil {
				throttledExplicit = sp
			}
			continue
		}
		providers = append(providers, sp)
	}
	if len(providers) == 0 {
		if isExplicit && throttledExplicit != nil {
			return ImageQuery{}, false, fmt.Errorf("%s is currently rate-limited or cooling down; collection was not saved — try again shortly", wp.GetProviderTitle(throttledExplicit.ID()))
		}
		return ImageQuery{}, false, errNoMuseumArtMatches
	}

	packKey := buildAICollectionSlug(req.Provider, req.Query)
	if existing, exists := wp.findExistingAICollection(packKey); exists {
		if req.TargetMonitorsSet {
			if err := wp.cfg.SetQueryTargetMonitors(existing.ID, req.TargetMonitorKeys); err != nil {
				return ImageQuery{}, false, err
			}
		}
		if req.WantActive {
			if !existing.Active {
				if err := wp.cfg.EnableImageQuery(existing.ID); err != nil {
					return ImageQuery{}, false, err
				}
			} else {
				wp.starvationReset.Store(true)
				go wp.FetchQueryByID(existing.ID)
			}
		}
		if req.ShowWhenReady && req.WantActive && !wp.IsFocusModeActive() {
			wp.requestShowQueryWhenReady(existing.ID, wp.cfg.GetQueryTargetMonitors(existing.ID))
		}
		wp.refreshActivePrefsUI()
		updated, _ := wp.cfg.GetQuery(existing.ID)
		return updated, true, nil
	}

	folderDir := filepath.Join(AICollectionsRootDir(), newUniqueAICollectionDirName(packKey))
	cleanPath := filepath.Clean(folderDir)
	if abs, absErr := filepath.Abs(cleanPath); absErr == nil {
		cleanPath = abs
	}

	targetedMonitors := wp.targetedMonitorsForKeys(req.TargetMonitorKeys)
	probeCtx, cancelProbe := context.WithTimeout(context.Background(), mcpPreflightTimeout)
	defer cancelProbe()

	perProvider := make([][]artPackCandidate, 0, len(providers))
	var firstProbeErr error
	for _, sp := range providers {
		parsedQuery, _, buildErr := sp.BuildSearchQuery(provider.QueryBuildRequest{
			Query:       req.Query,
			Style:       provider.QueryStyleClassicArt,
			Description: req.Description,
		})
		if buildErr != nil {
			if firstProbeErr == nil {
				firstProbeErr = buildErr
			}
			continue
		}
		if limiter := wp.getAPILimiter(sp); limiter != nil {
			if waitErr := limiter.Wait(probeCtx); waitErr != nil {
				if firstProbeErr == nil {
					firstProbeErr = waitErr
				}
				continue
			}
		}
		imgs, fetchErr := sp.FetchImages(probeCtx, parsedQuery, 1)
		if fetchErr != nil {
			wp.recordProviderError(sp, probeCtx, fetchErr)
			if firstProbeErr == nil {
				firstProbeErr = fetchErr
			}
			continue
		}
		wp.recordProviderSuccess(sp)
		var list []artPackCandidate
		for _, img := range imgs {
			if strings.TrimSpace(img.ID) == "" || strings.TrimSpace(img.Path) == "" {
				continue
			}
			namespacedID := sp.ID() + "_" + img.ID
			if wp.cfg != nil && (wp.cfg.InAvoidSet(img.ID) || wp.cfg.InAvoidSet(namespacedID)) {
				continue
			}
			if img.Width > 0 && img.Height > 0 && !wp.isArtPackDimsCompatible(sp.ID(), img.Width, img.Height, targetedMonitors) {
				continue
			}
			list = append(list, artPackCandidate{sp: sp, img: img})
		}
		if len(list) > 0 {
			perProvider = append(perProvider, list)
		}
	}

	candidates := interleaveArtPackCandidates(perProvider)
	if len(candidates) == 0 {
		if isExplicit {
			if firstProbeErr != nil {
				return ImageQuery{}, false, fmt.Errorf("%s search failed (%v); collection was not saved", wp.GetProviderTitle(providers[0].ID()), firstProbeErr)
			}
			return ImageQuery{}, false, fmt.Errorf("%s returned 0 compatible artworks for %q; collection was not saved", wp.GetProviderTitle(providers[0].ID()), req.Query)
		}
		return ImageQuery{}, false, errNoMuseumArtMatches
	}

	if err := os.MkdirAll(cleanPath, 0755); err != nil {
		return ImageQuery{}, false, fmt.Errorf("failed to create collection directory: %w", err)
	}

	title := FormatCollectionTitleWithBadge(req.Description, req.Query, req.BadgeSuffix)
	filesMeta := make(map[string]map[string]string)

	// Download & ground-truth verify the first compatible raw Master synchronously
	// so the folder is guaranteed non-empty and ShowWhenReady displays immediately.
	firstIdx := -1
	var firstErr error
	attempts := 0
	for i, cand := range candidates {
		if attempts >= maxFirstSyncAttempts {
			break
		}
		attempts++
		name, entry, dlErr := wp.downloadArtPackItem(probeCtx, cleanPath, cand, targetedMonitors)
		if dlErr != nil {
			if firstErr == nil {
				firstErr = dlErr
			}
			continue
		}
		filesMeta[name] = entry
		firstIdx = i
		break
	}
	if firstIdx < 0 {
		_ = os.RemoveAll(cleanPath)
		if !isExplicit {
			return ImageQuery{}, false, errNoMuseumArtMatches
		}
		return ImageQuery{}, false, fmt.Errorf("failed to download a compatible artwork from %s: %w", wp.GetProviderTitle(providers[0].ID()), firstErr)
	}

	if err := writeLocalFolderMetadataAtomic(cleanPath, title, filesMeta); err != nil {
		_ = os.RemoveAll(cleanPath)
		return ImageQuery{}, false, fmt.Errorf("failed to write collection metadata: %w", err)
	}

	id, err := wp.cfg.AddLocalFolderQuery(title, cleanPath, req.WantActive && len(req.TargetMonitorKeys) == 0)
	if err != nil {
		_ = os.RemoveAll(cleanPath)
		return ImageQuery{}, false, err
	}
	if len(req.TargetMonitorKeys) > 0 {
		if err := wp.cfg.SetQueryTargetMonitors(id, req.TargetMonitorKeys); err != nil {
			return ImageQuery{}, false, errors.Join(err, wp.cfg.RemoveLocalFolderQuery(id))
		}
		if req.WantActive {
			if err := wp.cfg.EnableImageQuery(id); err != nil {
				return ImageQuery{}, false, errors.Join(err, wp.cfg.RemoveLocalFolderQuery(id))
			}
		}
	}

	if req.ShowWhenReady && req.WantActive && !wp.IsFocusModeActive() {
		wp.requestShowQueryWhenReady(id, req.TargetMonitorKeys)
	}

	remaining := candidates[firstIdx+1:]
	if len(remaining) > 0 && req.WantActive {
		wp.startArtPackHydration(id, cleanPath, title, filesMeta, remaining, targetedMonitors)
	}

	wp.refreshActivePrefsUI()
	q, _ := wp.cfg.GetQuery(id)
	return q, false, nil
}

func (wp *Plugin) startArtPackHydration(queryID, folderDir, title string, initialMeta map[string]map[string]string, remaining []artPackCandidate, targetMonitors []Monitor) {
	wp.stopAIPackWorker(queryID)

	parentCtx := wp.ctx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	packCtx, cancel := context.WithCancel(parentCtx)
	worker := &aiPackWorker{
		cancel: cancel,
		done:   make(chan struct{}),
	}
	wp.aiPackWorkers.Store(queryID, worker)

	metaCopy := make(map[string]map[string]string, len(initialMeta))
	for k, v := range initialMeta {
		metaCopy[k] = v
	}

	go func() {
		defer close(worker.done)
		defer wp.clearAIPackWorker(queryID, worker)

		savedCount := len(metaCopy)
		added := 0
		for _, cand := range remaining {
			if savedCount >= maxAICollectionArtworks || packCtx.Err() != nil {
				break
			}
			if limiter := wp.getProcessLimiter(cand.sp); limiter != nil {
				if err := limiter.Wait(packCtx); err != nil {
					break
				}
			}
			name, entry, err := wp.downloadArtPackItem(packCtx, folderDir, cand, targetMonitors)
			if err != nil {
				continue
			}
			metaCopy[name] = entry
			savedCount++
			added++
			_ = writeLocalFolderMetadataAtomic(folderDir, title, metaCopy)
		}

		if added > 0 && packCtx.Err() == nil {
			// Guardrail 1: Wait for any initial Page-1 fetch to finish, reset page counter back
			// to Page 1 (LocalListingHandler serves 24/page > 16 pack cap), then re-fetch!
			wp.waitInFlightQueryDrain(packCtx, queryID)
			if packCtx.Err() == nil {
				wp.resetQueryPage(queryID)
				wp.FetchQueryByID(queryID)
			}
		}
	}()
}

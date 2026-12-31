package wallpaper

import (
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dixieflatline76/Spice/v3/util/log"
)

// FileManager handles all file system operations for wallpaper images.
// It enforces the directory structure for Source + Derivative architecture.
type FileManager struct {
	rootDir string
	wg      sync.WaitGroup
	closing atomic.Bool
}

// NewFileManager creates a new FileManager with the given root directory.
// The rootDir is typically ".../wallpaper_downloads".
func NewFileManager(rootDir string) *FileManager {
	return &FileManager{
		rootDir: rootDir,
	}
}

// GetDownloadDir returns the root directory where images are downloaded.
func (fm *FileManager) GetDownloadDir() string {
	return fm.rootDir
}

// EnsureDirs creates necessary subdirectories for derivatives.
func (fm *FileManager) EnsureDirs() error {
	// Root dirs
	if err := os.MkdirAll(fm.rootDir, 0755); err != nil {
		return fmt.Errorf("failed to create root directory %s: %w", fm.rootDir, err)
	}

	fittedRoot := filepath.Join(fm.rootDir, FittedRootDir)

	// Create structure: fitted/{quality,flexibility}/{standard,faceboost,facecrop}
	modes := []string{QualityDir, FlexibilityDir}
	types := []string{StandardDir, FaceBoostDir, FaceCropDir}

	for _, mode := range modes {
		for _, t := range types {
			dir := filepath.Join(fittedRoot, mode, t)
			if err := os.MkdirAll(dir, 0755); err != nil {
				return fmt.Errorf("failed to create directory %s: %w", dir, err)
			}
		}
	}

	// Sweep orphaned .spice_tmp files/hardlinks left behind by previous runs or interrupted writes
	sweepPatterns := []string{
		filepath.Join(fm.rootDir, "*.spice_tmp"),
		filepath.Join(fittedRoot, "*", "*", "*.spice_tmp"),
		filepath.Join(fittedRoot, "*", "*", "*", "*.spice_tmp"),
	}
	for _, pattern := range sweepPatterns {
		if tmps, err := filepath.Glob(pattern); err == nil {
			for _, f := range tmps {
				_ = os.Remove(f)
			}
		}
	}

	return nil
}

// validateID ensures the ID does not contain path traversal characters.
func (fm *FileManager) validateID(id string) error {
	if strings.Contains(id, "..") || strings.Contains(id, string(filepath.Separator)) {
		return fmt.Errorf("invalid id: contains illegal characters")
	}
	return nil
}

var masterProbeExts = []string{".jpg", ".jpeg", ".png", ".webp"}

// GetMasterPath returns the absolute path for the Master (Raw) image.
// Master images are stored directly in the root directory.
func (fm *FileManager) GetMasterPath(id string, ext string) (string, error) {
	if err := fm.validateID(id); err != nil {
		return "", err
	}
	if strings.Contains(ext, "..") || strings.Contains(ext, string(filepath.Separator)) {
		return "", fmt.Errorf("invalid extension")
	}
	return filepath.Join(fm.rootDir, id+ext), nil
}

// ResolveMasterPath locates an existing raw Master image file in rootDir for id
// across known upstream formats (.jpg, .jpeg, .png, .webp). Never infer a Master's
// extension from img.FilePath or DerivativePaths, which point to .png derivatives.
func (fm *FileManager) ResolveMasterPath(id string, statFn ...func(string) (os.FileInfo, error)) (string, error) {
	if err := fm.validateID(id); err != nil {
		return "", err
	}
	stat := os.Stat
	if len(statFn) > 0 && statFn[0] != nil {
		stat = statFn[0]
	}
	for _, ext := range masterProbeExts {
		candidate := filepath.Join(fm.rootDir, id+ext)
		if info, err := stat(candidate); err == nil && (info == nil || !info.IsDir()) {
			return candidate, nil
		}
	}
	return "", os.ErrNotExist
}

// GetDerivativePath returns the path for a processed image based on the type.
// derivativeType is now a relative path segment (e.g., "fitted/quality/standard")
func (fm *FileManager) GetDerivativePath(id string, ext string, derivativeType string) (string, error) {
	if err := fm.validateID(id); err != nil {
		return "", err
	}
	// Basic sanitation for derivative path segments
	if strings.Contains(derivativeType, "..") {
		return "", fmt.Errorf("invalid derivative type")
	}
	return filepath.Join(fm.rootDir, derivativeType, id+ext), nil
}

// DerivativeExists checks if a specific derivative exists on disk.
// derivativeDir should be the resolution folder name (e.g. "1920x1080")
func (fm *FileManager) DerivativeExists(id string, ext string, derivativeDir string) bool {
	path, err := fm.GetDerivativePath(id, ext, derivativeDir)
	if err != nil {
		return false
	}
	_, err = os.Stat(path)
	return err == nil
}

// DeepDeleteBatch removes all physical files (Master and Derivatives) associated with a list of IDs.
// It is significantly more efficient than calling DeepDelete in a loop for multiple IDs.
// stripSpiceTmpSuffix normalizes both "<id>.<ext>.spice_tmp" and
// os.CreateTemp "<id>.<ext>.<rand>.spice_tmp" filenames back to "<id>.<ext>".
func stripSpiceTmpSuffix(name string) string {
	if !strings.HasSuffix(name, ".spice_tmp") {
		return name
	}
	trimmed := strings.TrimSuffix(name, ".spice_tmp")
	if dot := strings.LastIndexByte(trimmed, '.'); dot > 0 {
		allDigits := dot+1 < len(trimmed)
		for i := dot + 1; i < len(trimmed); i++ {
			if trimmed[i] < '0' || trimmed[i] > '9' {
				allDigits = false
				break
			}
		}
		if allDigits {
			return trimmed[:dot]
		}
	}
	return trimmed
}

func logDeepDeleteWalkError(path string, err error) {
	if err != nil && !os.IsNotExist(err) {
		log.Printf("DeepDeleteBatch: Error accessing path %s: %v", path, err)
	}
}

func (fm *FileManager) DeepDeleteBatch(ids []string) error {
	if len(ids) == 0 {
		return nil
	}

	idMap := make(map[string]bool)
	for _, id := range ids {
		idMap[id] = true
	}

	filesToDelete := []string{}

	// 1. Scan Master (Root)
	entries, err := os.ReadDir(fm.rootDir)
	if err == nil {
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			name := e.Name()
			ext := filepath.Ext(name)
			fileID := strings.TrimSuffix(name, ext)
			if idMap[fileID] {
				filesToDelete = append(filesToDelete, filepath.Join(fm.rootDir, name))
				log.Debugf("DeepDeleteBatch: Found Master file %s", name)
			}
		}
	} else {
		log.Printf("DeepDeleteBatch: Failed to read root dir: %v", err)
	}

	// 2. Scan Derivatives (Recursive in FittedRoot)
	fittedRoot := filepath.Join(fm.rootDir, FittedRootDir)
	log.Debugf("DeepDeleteBatch: Scanning fitted root %s for %d IDs", fittedRoot, len(ids))

	err = filepath.Walk(fittedRoot, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			logDeepDeleteWalkError(path, err)
			return nil // Skip access errors or concurrently renamed .spice_tmp files
		}
		if !info.IsDir() {
			name := info.Name()
			trimmed := stripSpiceTmpSuffix(name)
			ext := filepath.Ext(trimmed)
			fileID := strings.TrimSuffix(trimmed, ext)
			if idMap[fileID] {
				filesToDelete = append(filesToDelete, path)
				log.Debugf("DeepDeleteBatch: Found Derivative file %s", path)
			}
		}
		return nil
	})
	if err != nil && !os.IsNotExist(err) {
		log.Printf("DeepDeleteBatch: Error walking fitted dir: %v", err)
	}

	log.Debugf("DeepDeleteBatch: Total files to delete: %d", len(filesToDelete))

	for _, f := range filesToDelete {
		if fm.closing.Load() {
			log.Debug("DeepDeleteBatch: Aborted remaining deletions due to shutdown.")
			return nil
		}
		if err := os.Remove(f); err != nil {
			if !os.IsNotExist(err) {
				log.Printf("DeepDeleteBatch: Failed to delete %s: %v", f, err)
			}
		} else {
			log.Debugf("DeepDeleteBatch: Successfully deleted %s", f)
		}
	}

	return nil
}

// DeepDelete removes the Master image and ALL its derivatives.
// It searches for files with the given ID in all known directories.
func (fm *FileManager) DeepDelete(id string) error {
	log.Printf("[DeepDelete] Requested for ID: %s", id)
	return fm.DeepDeleteBatch([]string{id})
}

// OrphanInFlightGrace is the safety margin subtracted from live orphan-sweep cutoffs
// so Masters that finished downloading seconds before a sweep and are mid-FitImage
// (not yet committed to ImageStore.Add) are never deleted in flight.
const OrphanInFlightGrace = 5 * time.Minute

func isManagedWallpaperAssetExt(lowerExt string) bool {
	return lowerExt == ".jpg" || lowerExt == ".jpeg" || lowerExt == ".png" || lowerExt == ".webp"
}

func shouldSkipOrphanDelete(info os.FileInfo, id string, cutoff time.Time, isKnown func(string) bool) bool {
	if !cutoff.IsZero() && info != nil && !info.ModTime().Before(cutoff) {
		return true
	}
	return isKnown != nil && isKnown(id)
}

// CleanupOrphans removes files from the root directory and subdirectories
// that are NOT present in the knownIDs map.
func (fm *FileManager) CleanupOrphans(knownIDs map[string]bool) {
	fm.CleanupOrphansLive(time.Time{}, func(id string) bool {
		return knownIDs[id]
	})
}

// CleanupOrphansLive removes orphaned Master and Derivative files while querying live store
// membership (isKnown) and preserving any files created/modified at or after cutoff so concurrent
// background downloads are never deleted mid-flight.
func (fm *FileManager) CleanupOrphansLive(cutoff time.Time, isKnown func(id string) bool) {
	log.Print("FileManager: Starting orphan cleanup...")
	deletedCount := 0

	// 1. Clean Root (Masters)
	entries, err := os.ReadDir(fm.rootDir)
	if err == nil {
		for _, entry := range entries {
			if fm.closing.Load() {
				log.Debug("CleanupOrphans: Aborted orphan cleanup due to shutdown.")
				return
			}
			if entry.IsDir() {
				continue
			}
			name := entry.Name()
			ext := filepath.Ext(name)
			if !isManagedWallpaperAssetExt(strings.ToLower(ext)) {
				continue
			}

			id := strings.TrimSuffix(name, ext)
			info, _ := entry.Info()
			if shouldSkipOrphanDelete(info, id, cutoff, isKnown) {
				continue
			}

			fullPath := filepath.Join(fm.rootDir, name)
			if err := os.Remove(fullPath); err == nil {
				deletedCount++
				if deletedCount%32 == 0 {
					runtime.Gosched()
				}
			}
		}
	}

	// 2. Clean Derivatives (Recursive in FittedRoot, confined to fittedRoot via os.Root)
	fittedRoot := filepath.Join(fm.rootDir, FittedRootDir)
	if root, rootErr := os.OpenRoot(fittedRoot); rootErr == nil {
		defer func() { _ = root.Close() }()
		err = fs.WalkDir(root.FS(), ".", func(relPath string, d fs.DirEntry, walkErr error) error {
			if fm.closing.Load() {
				return fs.SkipAll
			}
			if walkErr != nil || d.IsDir() {
				return nil
			}
			trimmed := stripSpiceTmpSuffix(d.Name())
			ext := filepath.Ext(trimmed)
			if !isManagedWallpaperAssetExt(strings.ToLower(ext)) {
				return nil
			}

			id := strings.TrimSuffix(trimmed, ext)
			info, infoErr := d.Info()
			if infoErr != nil || shouldSkipOrphanDelete(info, id, cutoff, isKnown) {
				return nil
			}

			if rmErr := root.Remove(filepath.FromSlash(relPath)); rmErr == nil {
				deletedCount++
				if deletedCount%32 == 0 {
					runtime.Gosched()
				}
			}
			return nil
		})
	} else {
		err = rootErr
	}

	if err != nil && !os.IsNotExist(err) {
		log.Printf("FileManager: Error walking fitted dir during cleanup: %v", err)
	}

	log.Printf("FileManager: Orphan cleanup finished. Removed %d files.", deletedCount)
}

// DeleteDerivatives removes ONLY the processed versions of an image, keeping the Master.
// This is used when invalidating cache due to settings changes (Smart Fit, etc.).
func (fm *FileManager) DeleteDerivatives(id string) error {
	return fm.DeleteDerivativesBatch([]string{id})
}

// DeleteDerivativesBatch removes ONLY the processed derivatives for a batch of image IDs
// in a single directory walk, keeping Master files intact.
func (fm *FileManager) DeleteDerivativesBatch(ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	idSet := make(map[string]bool, len(ids))
	for _, id := range ids {
		idSet[id] = true
	}

	filesToDelete := []string{}

	// Single recursive walk in fitted directory
	fittedRoot := filepath.Join(fm.rootDir, FittedRootDir)
	err := filepath.Walk(fittedRoot, func(path string, info os.FileInfo, err error) error {
		if fm.closing.Load() {
			return filepath.SkipAll
		}
		if err != nil {
			return nil // Skip access errors
		}
		if !info.IsDir() {
			name := info.Name()
			trimmed := stripSpiceTmpSuffix(name)
			ext := filepath.Ext(trimmed)
			fileID := strings.TrimSuffix(trimmed, ext)
			if idSet[fileID] {
				filesToDelete = append(filesToDelete, path)
			}
		}
		return nil
	})
	if err != nil && !os.IsNotExist(err) {
		log.Printf("DeleteDerivativesBatch: Error walking fitted dir: %v", err)
	}

	for _, f := range filesToDelete {
		if fm.closing.Load() {
			return nil
		}
		if err := os.Remove(f); err != nil {
			// Suppress benign errors
			if strings.Contains(err.Error(), "used by another process") || strings.Contains(err.Error(), "access is denied") {
				log.Debugf("DeleteDerivativesBatch: Skipped locked file %s: %v", f, err)
			} else {
				log.Printf("DeleteDerivativesBatch: Failed to delete %s: %v", f, err)
			}
		}
	}

	return nil
}

// AsyncDeepDelete launches DeepDelete in a tracked background goroutine.
func (fm *FileManager) AsyncDeepDelete(id string) {
	if fm.closing.Load() {
		return
	}
	fm.wg.Add(1)
	go func() {
		defer fm.wg.Done()
		_ = fm.DeepDelete(id)
	}()
}

// AsyncDeepDeleteBatch launches DeepDeleteBatch in a tracked background goroutine.
func (fm *FileManager) AsyncDeepDeleteBatch(ids []string) {
	if fm.closing.Load() || len(ids) == 0 {
		return
	}
	fm.wg.Add(1)
	go func() {
		defer fm.wg.Done()
		_ = fm.DeepDeleteBatch(ids)
	}()
}

// AsyncCleanupOrphans launches CleanupOrphans in a tracked background goroutine.
func (fm *FileManager) AsyncCleanupOrphans(knownIDs map[string]bool) {
	fm.AsyncCleanupOrphansLive(time.Time{}, func(id string) bool {
		return knownIDs[id]
	})
}

// AsyncCleanupOrphansLive launches CleanupOrphansLive in a tracked background goroutine.
func (fm *FileManager) AsyncCleanupOrphansLive(cutoff time.Time, isKnown func(id string) bool) {
	if fm.closing.Load() {
		return
	}
	fm.wg.Add(1)
	go func() {
		defer fm.wg.Done()
		fm.CleanupOrphansLive(cutoff, isKnown)
	}()
}

// AsyncDeleteDerivatives launches DeleteDerivatives in a tracked background goroutine.
func (fm *FileManager) AsyncDeleteDerivatives(id string) {
	if fm.closing.Load() {
		return
	}
	fm.wg.Add(1)
	go func() {
		defer fm.wg.Done()
		_ = fm.DeleteDerivatives(id)
	}()
}

// AsyncDeleteDerivativesBatch launches DeleteDerivativesBatch for a slice of IDs.
func (fm *FileManager) AsyncDeleteDerivativesBatch(ids []string) {
	if fm.closing.Load() || len(ids) == 0 {
		return
	}
	fm.wg.Add(1)
	go func() {
		defer fm.wg.Done()
		_ = fm.DeleteDerivativesBatch(ids)
	}()
}

// WaitTimeout waits for all in-flight asynchronous operations to finish up to timeout.
// Returns true if all finished cleanly, false if timed out.
func (fm *FileManager) WaitTimeout(timeout time.Duration) bool {
	done := make(chan struct{})
	go func() {
		fm.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return true
	case <-time.After(timeout):
		log.Printf("FileManager: in-flight operations timed out after %v during shutdown", timeout)
		return false
	}
}

// Close marks the FileManager as closing and drains in-flight operations with a bounded timeout.
func (fm *FileManager) Close() {
	fm.closing.Store(true)
	fm.WaitTimeout(500 * time.Millisecond)
}

// RenameAllAssets renames the Master image and ALL its derivatives to a new ID.
// This is used for namespacing migrations.
func (fm *FileManager) RenameAllAssets(oldID, newID string) error {
	log.Printf("[FileManager] Renaming assets: %s -> %s", oldID, newID)

	// 1. Rename Master (Root)
	entries, err := os.ReadDir(fm.rootDir)
	if err == nil {
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			name := e.Name()
			ext := filepath.Ext(name)
			fileID := strings.TrimSuffix(name, ext)
			if fileID == oldID {
				oldPath := filepath.Join(fm.rootDir, name)
				newPath := filepath.Join(fm.rootDir, newID+ext)
				log.Debugf("FileManager: Renaming Master %s -> %s", oldPath, newPath)
				if err := os.Rename(oldPath, newPath); err != nil {
					log.Printf("FileManager: Failed to rename Master %s: %v", oldPath, err)
				}
			}
		}
	}

	// 2. Rename Derivatives (Recursive in FittedRoot, confined to fittedRoot via os.Root)
	fittedRoot := filepath.Join(fm.rootDir, FittedRootDir)
	if root, rootErr := os.OpenRoot(fittedRoot); rootErr == nil {
		defer func() { _ = root.Close() }()
		err = fs.WalkDir(root.FS(), ".", func(relPath string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil || d.IsDir() {
				return nil
			}
			name := d.Name()
			ext := filepath.Ext(name)
			fileID := strings.TrimSuffix(name, ext)
			if fileID == oldID {
				oldRel := filepath.FromSlash(relPath)
				newRel := filepath.Join(filepath.Dir(oldRel), newID+ext)
				log.Debugf("FileManager: Renaming Derivative %s -> %s", oldRel, newRel)
				if rnErr := root.Rename(oldRel, newRel); rnErr != nil {
					log.Printf("FileManager: Failed to rename Derivative %s: %v", oldRel, rnErr)
				}
			}
			return nil
		})
	} else {
		err = rootErr
	}
	if err != nil && !os.IsNotExist(err) {
		log.Printf("FileManager: Error walking fitted dir during rename: %v", err)
	}

	return nil
}

// GetDimensions returns the width and height of an image file on disk.
func (fm *FileManager) GetDimensions(path string) (int, int, error) {
	file, err := os.Open(path)
	if err != nil {
		return 0, 0, err
	}
	defer file.Close()

	img, _, err := image.DecodeConfig(file)
	if err != nil {
		return 0, 0, err
	}
	return img.Width, img.Height, nil
}

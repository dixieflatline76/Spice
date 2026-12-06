package wallpaper

import (
	"context"
	"errors"
	"fmt"
	"image"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/disintegration/imaging"
	"github.com/dixieflatline76/Spice/v2/pkg/provider"
	"github.com/dixieflatline76/Spice/v2/util/log"
)

// ProcessImageJob processes a single image download job.
// It implements the Source + Derivative architecture:
// 1. Ensure Master (Raw) exists.
// 2. Ensure Derivative (Processed) exists (generating from Master if needed).
func (wp *Plugin) ProcessImageJob(ctx context.Context, job DownloadJob) (resultImg provider.Image, finalErr error) {
	img := cloneImage(job.Image)
	downloadProvider := job.Provider

	releaseSlot, err := wp.acquireImageJobSlot(ctx, img.ID)
	if err != nil {
		return provider.Image{}, err
	}
	defer releaseSlot()

	hadExistingMaster := wp.hasCachedMaster(img.ID)

	// Scrub permanently rejected or corrupt artifacts, while NEVER wiping valid cached masters
	// or pre-existing monitor derivatives when a job is merely cancelled or hits a transient save error.
	defer func() {
		if wp.fm != nil && shouldDeepDeleteOnFailure(finalErr, hadExistingMaster) {
			log.Debugf("Job permanently failed for %s (Err: %v), cleaning up artifacts...", img.ID, finalErr)
			_ = wp.fm.DeepDelete(img.ID)
		}
	}()

	if wp.cfg.InAvoidSet(img.ID) {
		return provider.Image{}, fmt.Errorf("image %s is in avoid set", img.ID)
	}

	// 0. Early Filtering (Optimization)
	if err := wp.checkImageCompatibility(&img); err != nil {
		return img, err
	}

	// 1. Lazy Enrichment (Soft Fail)
	// (API pacing is automatically handled upstream by the Fair Scheduler Dispatcher)
	if downloadProvider != nil {
		log.Debugf("Enriching image %s...", img.ID)
	}
	img = wp.enrichImage(ctx, img, downloadProvider)

	// 2. Ensure Master (Raw Image)
	// (Download pacing is automatically handled upstream by the Fair Scheduler Dispatcher)
	if downloadProvider != nil {
		log.Debugf("Downloading/Ensuring raw master image %s...", img.ID)
	}
	masterPath, err := wp.ensureMaster(ctx, img, downloadProvider)
	if err != nil {
		providerName := "Unknown"
		if downloadProvider != nil {
			providerName = downloadProvider.ID()
		}
		return provider.Image{}, fmt.Errorf("failed to ensure master (%s): %w", providerName, err)
	}

	// 2.5 Resolution Probing & Persistence (Fixes "Ghost Dimensions")
	if img.Width == 0 || img.Height == 0 {
		w, h, err := wp.probeDimensions(masterPath)
		if err == nil {
			img.Width = w
			img.Height = h
			log.Debugf("Probed dimensions for %s: %dx%d.", img.ID, w, h)
		} else {
			log.Printf("Warning: Failed to probe dimensions for %s: %v", img.ID, err)
		}
	}

	// 2.7 Multi-Monitor Compatibility & Rejection Tagging
	// We check again now that we have REAL dimensions (either from API or Probing)
	resolutions := wp.getResolutionsForDerivatives()
	incompatibleCount := 0
	for _, res := range resolutions {
		resKey := fmt.Sprintf("%dx%d", res.Width, res.Height)
		tagKey := "incompatible:" + resKey

		// Check if it was already tagged as incompatible.
		if img.ProcessingFlags[tagKey] {
			incompatibleCount++
			continue
		}

		// Perform actual check (accounting for per-provider MuseumFraming eligibility)
		if err := wp.isCompatibleWithMonitor(img.Provider, img.Width, img.Height, res.Width, res.Height); err != nil {
			log.Debugf("Image %s is incompatible with %s: %v. Tagging.", img.ID, resKey, err)
			if img.ProcessingFlags == nil {
				img.ProcessingFlags = make(map[string]bool)
			}
			img.ProcessingFlags[tagKey] = true
			incompatibleCount++
		}
	}

	// Note: Rejection tags are persisted when the fully-processed image
	// lands in the store via stateManagerLoop (Add or Update fallback).

	if incompatibleCount == len(resolutions) && len(resolutions) > 0 {
		return img, fmt.Errorf("incompatible image skipped (fits zero monitors)")
	}

	// 3. Ensure Derivative (Processed Image)
	if img.ProcessingFlags == nil {
		img.ProcessingFlags = make(map[string]bool)
	}

	// Refresh processing-mode flags from Config while preserving per-resolution metadata tags.
	for k := range img.ProcessingFlags {
		if !isProcessingMetadataFlag(k) {
			delete(img.ProcessingFlags, k)
		}
	}
	for k, v := range wp.cfg.BuildProcessingFlags() {
		if isOtherProviderMuseumFlag(k, img.Provider) {
			continue
		}
		img.ProcessingFlags[k] = v
	}

	derivativePaths, err := wp.ensureDerivative(ctx, img, masterPath)
	if err != nil {
		return img, fmt.Errorf("failed to ensure derivative: %w", err)
	}

	// Return updated image pointing to the derivative (for display)
	// but flagged with how it was processed.
	img.DerivativePaths = derivativePaths

	// Set a default FilePath for legacy compatibility (Monitor 0)
	if path, ok := derivativePaths["primary"]; ok {
		img.FilePath = path
	} else {
		// Fallback to first available
		for _, path := range derivativePaths {
			img.FilePath = path
			break
		}
	}

	if wp.favoriter != nil && wp.favoriter.IsFavorited(img) {
		img.IsFavorited = true
	}

	return img, nil
}

func (wp *Plugin) acquireImageJobSlot(ctx context.Context, imgID string) (func(), error) {
	if imgID == "" {
		return func() {}, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ch := make(chan struct{}, 1)
	ch <- struct{}{}
	actual, _ := wp.inFlightJobs.LoadOrStore(imgID, ch)
	slot := actual.(chan struct{})
	select {
	case <-slot:
		return func() { slot <- struct{}{} }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (wp *Plugin) hasCachedMaster(imgID string) bool {
	if wp.fm == nil || imgID == "" {
		return false
	}
	for _, ext := range []string{".jpg", ".jpeg", ".png"} {
		if p, err := wp.fm.GetMasterPath(imgID, ext); err == nil {
			if info, statErr := os.Stat(p); statErr == nil && !info.IsDir() {
				return true
			}
		}
	}
	return false
}

func shouldDeepDeleteOnFailure(err error, hadExistingMaster bool) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	if !hadExistingMaster {
		return true
	}
	msg := err.Error()
	return strings.Contains(msg, "in avoid set") ||
		strings.Contains(msg, "incompatible") ||
		strings.Contains(msg, "failed to open master")
}

func (wp *Plugin) isCompatibleWithMonitor(providerID string, imgWidth, imgHeight, targetWidth, targetHeight int) error {
	err := wp.imgProcessor.CheckCompatibility(imgWidth, imgHeight, targetWidth, targetHeight)
	if errors.Is(err, ErrRequiresVirtualFraming) {
		// VirtualFramer.CheckCompatibility has no providerID parameter and returns
		// ErrRequiresVirtualFraming whenever ANY museum has MuseumFraming enabled.
		// Verify this specific image is eligible either via per-museum framing or VirtualFramingMode.
		if wp.cfg != nil {
			hasProviderFraming := providerID != "" && wp.cfg.GetMuseumFraming(providerID)
			if !hasProviderFraming && !canRescueWithFraming(wp.cfg.GetVirtualFramingMode(), imgWidth, imgHeight, targetWidth, targetHeight) {
				return fmt.Errorf("incompatible aspect ratio (virtual framing mode %v rejected %dx%d for %dx%d, provider=%s)",
					wp.cfg.GetVirtualFramingMode(), imgWidth, imgHeight, targetWidth, targetHeight, providerID)
			}
		}
		return nil
	}
	return err
}

func (wp *Plugin) checkImageCompatibility(img *provider.Image) error {
	if img.Width <= 0 || img.Height <= 0 {
		return nil // Cannot check without dimensions
	}

	var resolutions []Resolution
	monitors, err := wp.os.GetMonitors()
	if err == nil && len(monitors) > 0 {
		resolutions = GetUniqueResolutions(monitors)
	}

	// Fallback to primary if Sync is OFF or GetMonitors failed
	if len(resolutions) == 0 {
		w, h, err := wp.os.GetDesktopDimension()
		if err == nil {
			resolutions = append(resolutions, Resolution{Width: w, Height: h})
		}
	}

	// Check all candidate resolutions.
	incompatibleCount := 0
	for _, res := range resolutions {
		resKey := fmt.Sprintf("%dx%d", res.Width, res.Height)
		tagKey := "incompatible:" + resKey

		// Check rejection tag first
		if img.ProcessingFlags[tagKey] {
			incompatibleCount++
			continue
		}

		if err := wp.isCompatibleWithMonitor(img.Provider, img.Width, img.Height, res.Width, res.Height); err != nil {
			if img.ProcessingFlags == nil {
				img.ProcessingFlags = make(map[string]bool)
			}
			img.ProcessingFlags[tagKey] = true
			incompatibleCount++
		}
	}

	if incompatibleCount == len(resolutions) && len(resolutions) > 0 {
		return fmt.Errorf("incompatible image skipped (fits zero monitors)")
	}
	return nil
}

// probeDimensions uses DecodeConfig to get image dimensions without loading the whole file.
func (wp *Plugin) probeDimensions(path string) (int, int, error) {
	file, err := os.Open(path)
	if err != nil {
		return 0, 0, err
	}
	defer file.Close()

	cfg, _, err := image.DecodeConfig(file)
	if err != nil {
		return 0, 0, err
	}

	return cfg.Width, cfg.Height, nil
}

func (wp *Plugin) enrichImage(ctx context.Context, img provider.Image, p provider.ImageProvider) provider.Image {
	if p == nil {
		return img
	}

	// *** NAMESPACING Middleware ***
	// Strip prefix so provider sees raw ID
	originalID := img.ID
	namespaced := false
	if p.Type() != provider.TypePersonal {
		prefix := p.ID() + "_"
		if strings.HasPrefix(img.ID, prefix) {
			img.ID = strings.TrimPrefix(img.ID, prefix)
			namespaced = true
		}
	}

	enrichedImg, err := p.EnrichImage(ctx, img)
	if err != nil {
		// SOFT FAIL: Log warning but proceed.
		log.Debugf("Lazy enrichment failed for %s (will try later): %v", originalID, err)
		// Restore ID if we stripped it, just in case
		if namespaced {
			img.ID = originalID
		}
		return img
	}

	// Restore Namespaced ID
	if namespaced {
		enrichedImg.ID = originalID
	}

	return enrichedImg
}

// ensureMaster ensures the raw image is on disk.
// Returns absolute path.
func (wp *Plugin) ensureMaster(ctx context.Context, img provider.Image, imgProvider provider.ImageProvider) (string, error) {
	// Determine extension. We prefer what's in URL or Content-Type.
	ext := filepath.Ext(extractFilenameFromURL(img.Path))
	if ext == "" {
		if img.FileType == "image/png" {
			ext = ".png"
		} else {
			ext = ".jpg" // Default
		}
	}

	masterPath, err := wp.fm.GetMasterPath(img.ID, ext)
	if err != nil {
		return "", fmt.Errorf("security check failed for master path: %w", err)
	}

	// Check existence (including alternate extensions for cached local masters)
	if _, err := os.Stat(masterPath); !os.IsNotExist(err) {
		return masterPath, nil
	}
	for _, altExt := range []string{".jpg", ".jpeg", ".png"} {
		if altExt == ext {
			continue
		}
		if altPath, err := wp.fm.GetMasterPath(img.ID, altExt); err == nil {
			if _, statErr := os.Stat(altPath); !os.IsNotExist(statErr) {
				return altPath, nil
			}
		}
	}

	if imgProvider == nil && img.Path == "" {
		return "", fmt.Errorf("master file missing for local reprocess of %s", img.ID)
	}

	// Download Remote URL
	client := wp.httpClient
	if cp, ok := imgProvider.(provider.CustomClientProvider); ok {
		client = cp.GetClient()
	}

	reqUrl := img.Path
	if rap, ok := imgProvider.(provider.ResolutionAwareProvider); ok {
		// Attempt to get screen resolution to request a perfectly sized image
		prefs := wp.manager.GetPreferences()
		w, h := prefs.Int("screen_width"), prefs.Int("screen_height")
		if w > 0 && h > 0 {
			reqUrl = rap.WithResolution(reqUrl, w, h)
		}
	}

	return wp.downloadMasterFile(ctx, client, reqUrl, masterPath, imgProvider)
}

func (wp *Plugin) downloadMasterFile(ctx context.Context, client *http.Client, reqUrl, masterPath string, imgProvider provider.ImageProvider) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqUrl, nil)
	if err != nil {
		return "", fmt.Errorf("failed to create request: %w", err)
	}

	// Standard User-Agent to prevent 403 Forbidden from providers like Pexels
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36")

	if hp, ok := imgProvider.(provider.HeaderProvider); ok {
		headers := hp.GetDownloadHeaders()
		for k, v := range headers {
			req.Header.Set(k, v)
		}
	}

	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		providerName := "Unknown"
		if imgProvider != nil {
			providerName = imgProvider.ID()
		}
		return "", fmt.Errorf("failed to ensure master (%s): status %d", providerName, resp.StatusCode)
	}

	file, err := os.CreateTemp(filepath.Dir(masterPath), filepath.Base(masterPath)+".*.spice_tmp")
	if err != nil {
		return "", err
	}
	tmpPath := file.Name()

	_, copyErr := io.Copy(file, resp.Body)
	closeErr := file.Close()
	if copyErr != nil {
		_ = os.Remove(tmpPath)
		return "", copyErr
	}
	if closeErr != nil {
		_ = os.Remove(tmpPath)
		return "", closeErr
	}
	if err := ctx.Err(); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}

	if err := os.Rename(tmpPath, masterPath); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}

	return masterPath, nil
}

// getBaseDerivativeDir returns the relative path segment for derivatives based on current settings.
// Format: fitted / [quality|flexibility] / [standard|faceboost|facecrop]
func (wp *Plugin) getBaseDerivativeDir() string {
	mode := wp.cfg.GetSmartFitMode()
	if mode == SmartFitOff {
		return ""
	}

	// 1. Determine Mode Segment
	var modeDir string
	if mode == SmartFitAggressive {
		modeDir = FlexibilityDir
	} else {
		modeDir = QualityDir
	}

	// 2. Determine Type Segment
	var typeDir string
	if wp.cfg.GetFaceCropEnabled() {
		typeDir = FaceCropDir
	} else if wp.cfg.GetFaceBoostEnabled() {
		typeDir = FaceBoostDir
	} else {
		typeDir = StandardDir
	}

	return filepath.Join(FittedRootDir, modeDir, typeDir)
}

// ensureDerivative ensures the processed image exists for all detected monitor resolutions.
// Returns a map of resolution "WxH" -> absolute path.
func (wp *Plugin) ensureDerivative(ctx context.Context, img provider.Image, masterPath string) (map[string]string, error) {
	derivativeDir := wp.getBaseDerivativeDir()
	if derivativeDir == "" {
		return map[string]string{"primary": masterPath}, nil
	}

	ext := filepath.Ext(masterPath)
	resolutions := wp.getResolutionsForDerivatives()

	// 1. Check if all exist
	paths, allExist := wp.checkExistingDerivatives(img.ID, ext, derivativeDir, resolutions)
	if allExist && len(paths) > 0 {
		return wp.ensurePrimaryPath(paths), nil
	}

	// 2. Generate Missing
	if err := wp.generateMissingDerivatives(ctx, img, masterPath, derivativeDir, ext, resolutions, paths); err != nil {
		return nil, err
	}

	if len(paths) == 0 {
		return nil, fmt.Errorf("incompatible: failed to generate any derivatives")
	}

	return wp.ensurePrimaryPath(paths), nil
}

func (wp *Plugin) getResolutionsForDerivatives() []Resolution {
	monitors, err := wp.os.GetMonitors()
	if err != nil || len(monitors) == 0 {
		log.Printf("Warning: No monitors found (or error: %v). Using Safe Fallback (1920x1080).", err)
		monitors = []Monitor{{ID: 0, Name: "Fallback", Rect: image.Rect(0, 0, 1920, 1080)}}
	}
	return GetUniqueResolutions(monitors)
}

func (wp *Plugin) checkExistingDerivatives(imgID, ext, derivativeDir string, resolutions []Resolution) (map[string]string, bool) {
	paths := make(map[string]string)
	allExist := true

	for _, res := range resolutions {
		resDir := fmt.Sprintf("%dx%d", res.Width, res.Height)
		fullDir := filepath.Join(derivativeDir, resDir)
		targetPath, _ := wp.fm.GetDerivativePath(imgID, ext, fullDir)

		if _, err := os.Stat(targetPath); os.IsNotExist(err) {
			allExist = false
			// We continue to populate paths for those that DO exist, or just break?
			// The original logic broke on first missing, but we need to know WHICH exist if we want to be partial.
			// However, original logic restarted generation for ALL if one was missing (inefficient but simple).
			// Let's stick to "if any missing, we proceed to generation phase".
			// But wait, the generation phase might re-check existence.
		} else {
			paths[resDir] = targetPath
			// Mark primary
			for _, mid := range res.Monitors {
				if mid == 0 {
					paths["primary"] = targetPath
				}
			}
		}
	}
	return paths, allExist
}

func (wp *Plugin) generateMissingDerivatives(ctx context.Context, img provider.Image, masterPath, derivativeDir, ext string, resolutions []Resolution, paths map[string]string) error {
	srcImg, err := imaging.Open(masterPath)
	if err != nil {
		return fmt.Errorf("failed to open master %s: %w", masterPath, err)
	}

	var lastSaveErr error
	for _, res := range resolutions {
		if err := ctx.Err(); err != nil {
			return err
		}
		resDir := fmt.Sprintf("%dx%d", res.Width, res.Height)

		// Skip if we already found it in the check phase?
		// The check phase populated 'paths' even if allExist was false.
		if _, ok := paths[resDir]; ok {
			continue
		}

		fullDir := filepath.Join(derivativeDir, resDir)
		targetPath, err := wp.fm.GetDerivativePath(img.ID, ext, fullDir)
		if err != nil {
			log.Printf("Error getting derivative path for %s: %v", resDir, err)
			continue
		}

		// Double check existence (persistence race or just safety)
		if _, err := os.Stat(targetPath); !os.IsNotExist(err) {
			paths[resDir] = targetPath
			continue
		}

		// Compatibility check (accounting for per-provider MuseumFraming eligibility)
		if err := wp.isCompatibleWithMonitor(img.Provider, srcImg.Bounds().Dx(), srcImg.Bounds().Dy(), res.Width, res.Height); err != nil {
			log.Debugf("Skipping derivative for %s: incompatible: %v", resDir, err)
			if img.ProcessingFlags == nil {
				img.ProcessingFlags = make(map[string]bool)
			}
			img.ProcessingFlags["incompatible:"+resDir] = true
			continue
		}

		// Generate
		var framed bool
		fitCtx := context.WithValue(ctx, provider.VirtualFramedKey, &framed)
		fitCtx = context.WithValue(fitCtx, provider.ProviderIDKey, img.Provider)
		processedImg, err := wp.imgProcessor.FitImage(fitCtx, srcImg, res.Width, res.Height, img.GetTuning(resDir))

		if err == nil {
			if framed {
				if img.ProcessingFlags == nil {
					img.ProcessingFlags = make(map[string]bool)
				}
				img.ProcessingFlags["VirtualFramed:"+resDir] = true
			} else if img.ProcessingFlags != nil {
				delete(img.ProcessingFlags, "VirtualFramed:"+resDir)
			}
		}
		if err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return err
			}
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
			log.Printf("Error fitting image for %s: %v", resDir, err)
			if strings.Contains(err.Error(), "rejected:") || strings.Contains(err.Error(), "incompatible") {
				if img.ProcessingFlags == nil {
					img.ProcessingFlags = make(map[string]bool)
				}
				img.ProcessingFlags["incompatible:"+resDir] = true
			}
			continue
		}

		if err := os.MkdirAll(filepath.Dir(targetPath), 0755); err != nil {
			log.Printf("Error creating directory for %s: %v", targetPath, err)
			lastSaveErr = err
			continue
		}

		if err := saveImageAtomic(ctx, processedImg, targetPath); err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return err
			}
			log.Printf("Error saving derivative %s: %v", targetPath, err)
			lastSaveErr = err
			continue
		}

		paths[resDir] = targetPath
		wp.updatePrimaryPath(paths, res, targetPath)
	}
	if len(paths) == 0 && lastSaveErr != nil {
		return fmt.Errorf("failed to save derivative: %w", lastSaveErr)
	}
	return nil
}

func saveImageAtomic(ctx context.Context, img image.Image, targetPath string) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	format, err := imaging.FormatFromFilename(targetPath)
	if err != nil {
		format = imaging.JPEG
	}

	f, err := os.CreateTemp(filepath.Dir(targetPath), filepath.Base(targetPath)+".*.spice_tmp")
	if err != nil {
		return err
	}
	tmpPath := f.Name()

	var encodeOpts []imaging.EncodeOption
	if format == imaging.JPEG {
		encodeOpts = append(encodeOpts, imaging.JPEGQuality(95))
	}

	encodeErr := imaging.Encode(f, img, format, encodeOpts...)
	closeErr := f.Close()
	if encodeErr != nil {
		_ = os.Remove(tmpPath)
		return encodeErr
	}
	if closeErr != nil {
		_ = os.Remove(tmpPath)
		return closeErr
	}
	if err := ctx.Err(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, targetPath); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

func (wp *Plugin) updatePrimaryPath(paths map[string]string, res Resolution, targetPath string) {
	for _, mid := range res.Monitors {
		if mid == 0 {
			paths["primary"] = targetPath
		}
	}
}

func (wp *Plugin) ensurePrimaryPath(paths map[string]string) map[string]string {
	if _, ok := paths["primary"]; !ok {
		for _, p := range paths {
			paths["primary"] = p
			break
		}
	}
	return paths
}

package wallpaper

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/disintegration/imaging"
	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/dixieflatline76/Spice/v3/util/log"
)

var errTargetMonitorOffline = errors.New("target monitor disconnected")

// ProcessImageJob processes a single image download job.
// It implements the Source + Derivative architecture:
// 1. Ensure Master (Raw) exists.
// 2. Ensure Derivative (Processed) exists (generating from Master if needed).
func (wp *Plugin) ProcessImageJob(ctx context.Context, job DownloadJob) (resultImg provider.Image, finalErr error) {
	img := cloneImage(job.Image)
	downloadProvider := job.Provider

	inFlightDims, releaseSlot, err := wp.acquireImageJobSlotWithDims(ctx, img.ID)
	if err != nil {
		return provider.Image{}, err
	}
	var probedW, probedH int
	defer func() {
		releaseSlot(probedW, probedH)
	}()

	hadExistingMaster := wp.hasCachedMaster(img.ID)
	var touchedDisk bool

	// Scrub permanently rejected or corrupt artifacts, while NEVER wiping valid cached masters
	// or pre-existing monitor derivatives when a job is merely cancelled or hits a transient save error,
	// and skipping no-op fitted/ walks on pre-download Gate 0 rejections with no cached master.
	defer func() {
		if wp.fm != nil && (hadExistingMaster || touchedDisk) && shouldDeepDeleteOnFailure(finalErr, hadExistingMaster) {
			log.Debugf("Job permanently failed for %s (Err: %v), cleaning up artifacts...", img.ID, finalErr)
			_ = wp.fm.DeepDelete(img.ID)
		}
	}()

	if wp.cfg.InAvoidSet(img.ID) {
		return provider.Image{}, fmt.Errorf("image %s is in avoid set", img.ID)
	}

	// Refresh ground-truth probed dimensions, user tuning, and still-valid rejection tags from
	// Store or a concurrent in-flight worker before Gate 0 contacts external museum/API endpoints.
	wp.refreshJobMetadataFromStore(&img, inFlightDims)

	// 0. Early Filtering (Optimization)
	if err := wp.checkImageCompatibility(&img); err != nil {
		if !errors.Is(err, errTargetMonitorOffline) {
			wp.stampProcessingModeFlags(&img)
			img.DerivativePaths = nil
			img.FilePath = ""
		}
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
	touchedDisk = true
	masterPath, err := wp.ensureMaster(ctx, img, downloadProvider)
	if err != nil {
		providerName := "Unknown"
		if downloadProvider != nil {
			providerName = downloadProvider.ID()
		}
		return provider.Image{}, fmt.Errorf("failed to ensure master (%s): %w", providerName, err)
	}

	// 2.5 Ground-Truth Resolution Probing & Persistence:
	// Always decode the 32-byte local image header so img.Width/img.Height reflect the actual
	// file on disk rather than untrusted remote API metadata hints.
	prevW, prevH := img.Width, img.Height
	if w, h, probeErr := wp.probeDimensions(masterPath); probeErr == nil {
		probedW, probedH = w, h
		if prevW > 0 && prevH > 0 && (w != prevW || h != prevH) {
			log.Debugf("Ground-truth dimensions for %s (%dx%d) differ from API metadata (%dx%d); re-evaluating compatibility.", img.ID, w, h, prevW, prevH)
			for k := range img.ProcessingFlags {
				if strings.HasPrefix(k, "incompatible:") {
					delete(img.ProcessingFlags, k)
				}
			}
		}
		img.Width = w
		img.Height = h
		log.Debugf("Probed dimensions for %s: %dx%d.", img.ID, w, h)
	} else if img.Width == 0 || img.Height == 0 {
		log.Printf("Warning: Failed to probe dimensions for %s: %v", img.ID, probeErr)
	}

	// 2.7 Multi-Monitor Compatibility & Rejection Tagging
	// We check again now that we have REAL dimensions (either from API or Probing)
	resolutions, hasTargetFilter := wp.getResolutionsForQuery(img.SourceQueryID)
	if hasTargetFilter && len(resolutions) == 0 {
		return img, errTargetMonitorOffline
	}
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
		if err := wp.isCompatibleWithMonitor(effectiveFramingProviderID(img.EffectiveProvider(), img.ID), img.Width, img.Height, res.Width, res.Height); err != nil {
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
		wp.stampProcessingModeFlags(&img)
		img.DerivativePaths = nil
		img.FilePath = ""
		return img, fmt.Errorf("incompatible image skipped (fits zero monitors)")
	}

	// 3. Ensure Derivative (Processed Image)
	wp.stampProcessingModeFlags(&img)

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

const maxRecentProbedDims = 2048

type probedDims struct {
	width  int
	height int
}

type imageJobSlot struct {
	ch      chan struct{}
	refs    int
	probedW int
	probedH int
}

func (wp *Plugin) currentStoreWipeEpoch() uint64 {
	if epochReader, ok := wp.store.(interface{ WipeEpoch() uint64 }); ok && epochReader != nil {
		return epochReader.WipeEpoch()
	}
	return 0
}

func (wp *Plugin) syncRecentProbedEpochLocked(epoch uint64) {
	if epoch != wp.lastWipeEpoch {
		wp.lastWipeEpoch = epoch
		wp.recentProbedDims = nil
	}
}

func (wp *Plugin) recordRecentProbedDimsLocked(imgID string, w, h int, capLimit int) {
	if imgID == "" || w <= 0 || h <= 0 {
		return
	}
	if wp.recentProbedDims == nil {
		wp.recentProbedDims = make(map[string]probedDims)
	}
	if capLimit > 0 && len(wp.recentProbedDims) >= capLimit {
		if _, exists := wp.recentProbedDims[imgID]; !exists {
			wp.recentProbedDims = make(map[string]probedDims)
		}
	}
	wp.recentProbedDims[imgID] = probedDims{width: w, height: h}
}

func (wp *Plugin) acquireImageJobSlot(ctx context.Context, imgID string) (func(), error) {
	_, rel, err := wp.acquireImageJobSlotWithDims(ctx, imgID)
	if err != nil {
		return nil, err
	}
	return func() { rel(0, 0) }, nil
}

func (wp *Plugin) acquireImageJobSlotWithDims(ctx context.Context, imgID string) (probedDims, func(int, int), error) {
	if imgID == "" {
		return probedDims{}, func(int, int) {}, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}

	epoch := wp.currentStoreWipeEpoch()
	wp.inFlightMu.Lock()
	wp.syncRecentProbedEpochLocked(epoch)
	if wp.inFlightSlots == nil {
		wp.inFlightSlots = make(map[string]*imageJobSlot)
	}
	slot := wp.inFlightSlots[imgID]
	if slot == nil {
		slot = &imageJobSlot{ch: make(chan struct{}, 1)}
		slot.ch <- struct{}{}
		wp.inFlightSlots[imgID] = slot
	}
	slot.refs++
	wp.inFlightMu.Unlock()

	select {
	case <-slot.ch:
		epoch = wp.currentStoreWipeEpoch()
		wp.inFlightMu.Lock()
		wp.syncRecentProbedEpochLocked(epoch)
		dims := wp.recentProbedDims[imgID]
		if dims.width <= 0 || dims.height <= 0 {
			dims = probedDims{width: slot.probedW, height: slot.probedH}
		}
		wp.inFlightMu.Unlock()

		release := func(w, h int) {
			relEpoch := wp.currentStoreWipeEpoch()
			wp.inFlightMu.Lock()
			wp.syncRecentProbedEpochLocked(relEpoch)
			if w > 0 && h > 0 {
				slot.probedW = w
				slot.probedH = h
				wp.recordRecentProbedDimsLocked(imgID, w, h, maxRecentProbedDims)
			}
			slot.refs--
			if slot.refs == 0 {
				delete(wp.inFlightSlots, imgID)
			}
			wp.inFlightMu.Unlock()
			slot.ch <- struct{}{}
		}
		return dims, release, nil
	case <-ctx.Done():
		wp.inFlightMu.Lock()
		slot.refs--
		if slot.refs == 0 {
			delete(wp.inFlightSlots, imgID)
		}
		wp.inFlightMu.Unlock()
		return probedDims{}, nil, ctx.Err()
	}
}

func (wp *Plugin) inFlightSlotCount() int {
	wp.inFlightMu.Lock()
	defer wp.inFlightMu.Unlock()
	return len(wp.inFlightSlots)
}

func (wp *Plugin) refreshJobMetadataFromStore(img *provider.Image, inFlight probedDims) {
	if wp.store != nil && img.ID != "" {
		if existing, ok := wp.store.GetByID(img.ID); ok {
			preExistingIncompat := make(map[string]bool)
			for k, v := range img.ProcessingFlags {
				if v && strings.HasPrefix(k, "incompatible:") {
					preExistingIncompat[k] = true
				}
			}
			img.MergeExistingMetadata(existing)
			if !wp.cachedRejectionTagsStillValid(existing) {
				for k := range img.ProcessingFlags {
					if strings.HasPrefix(k, "incompatible:") && !preExistingIncompat[k] {
						delete(img.ProcessingFlags, k)
					}
				}
			}
		}
		if canonStore, ok := wp.store.(interface {
			GetCanonicalTuning(id string) map[string]provider.TuningOptions
		}); ok {
			mergeMissingTuningMap(img, canonStore.GetCanonicalTuning(img.ID))
		}
	}
	if wp.cfg != nil && img.ID != "" {
		mergeMissingTuningMap(img, wp.cfg.GetImageTuning(img.ID))
	}

	if inFlight.width > 0 && inFlight.height > 0 {
		if img.Width > 0 && img.Height > 0 && (img.Width != inFlight.width || img.Height != inFlight.height) {
			for k := range img.ProcessingFlags {
				if strings.HasPrefix(k, "incompatible:") {
					delete(img.ProcessingFlags, k)
				}
			}
		}
		img.Width = inFlight.width
		img.Height = inFlight.height
	}
}

func (wp *Plugin) cachedRejectionTagsStillValid(existing provider.Image) bool {
	if wp.cfg == nil || !processingFlagsMatch(existing, wp.cfg.BuildProcessingFlags()) {
		return false
	}
	return !anyRejectedResolutionCompatible(existing, func(img provider.Image, resW, resH int) bool {
		resKey := fmt.Sprintf("%dx%d", resW, resH)
		return img.GetTuning(resKey).FrameOverride != provider.FrameOverrideInherit ||
			wp.isCompatibleWithMonitor(effectiveFramingProviderID(img.EffectiveProvider(), img.ID), img.Width, img.Height, resW, resH) == nil
	})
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
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, errTargetMonitorOffline) {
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
			if !hasProviderFraming && !canRescueWithFraming(wp.cfg.GetVirtualFramingMode(), wp.cfg.GetTuning(), imgWidth, imgHeight, targetWidth, targetHeight) {
				return fmt.Errorf("incompatible aspect ratio (virtual framing mode %v rejected %dx%d for %dx%d, provider=%s)",
					wp.cfg.GetVirtualFramingMode(), imgWidth, imgHeight, targetWidth, targetHeight, providerID)
			}
		}
		return nil
	}
	return err
}

func (wp *Plugin) checkImageCompatibility(img *provider.Image) error {
	resolutions, hasTargetFilter := wp.getResolutionsForQuery(img.SourceQueryID)
	if hasTargetFilter && len(resolutions) == 0 {
		return errTargetMonitorOffline
	}
	if img.Width <= 0 || img.Height <= 0 {
		return nil // Cannot check without dimensions
	}

	// Fallback to primary desktop dimensions if unscoped and GetMonitors returned nothing
	if len(resolutions) == 0 && wp.os != nil {
		w, h, err := wp.os.GetDesktopDimension()
		if err == nil && w > 0 && h > 0 {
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

		if err := wp.isCompatibleWithMonitor(effectiveFramingProviderID(img.EffectiveProvider(), img.ID), img.Width, img.Height, res.Width, res.Height); err != nil {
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
	if cp, ok := imgProvider.(provider.CustomClientProvider); ok && cp.GetClient() != nil {
		client = cp.GetClient()
	}

	return wp.downloadMasterFile(ctx, client, img.Path, masterPath, imgProvider)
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
		wp.recordProviderError(imgProvider, ctx, err)
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		wp.recordProviderHTTPStatus(imgProvider, resp.StatusCode, resp.Header.Get("Retry-After"))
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
		wp.recordProviderError(imgProvider, ctx, copyErr)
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

	wp.recordProviderSuccess(imgProvider)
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

// stampProcessingModeFlags refreshes processing-mode flags from Config on img while preserving
// per-resolution metadata tags ("incompatible:<WxH>", "VirtualFramed:<WxH>"). Stamping rejected
// 0-monitor tombstones as well as valid derivatives ensures Store.Sync evicts stale tombstones
// whenever fit, framing, or tuning.json settings change.
func (wp *Plugin) stampProcessingModeFlags(img *provider.Image) {
	if img.ProcessingFlags == nil {
		img.ProcessingFlags = make(map[string]bool)
	}
	for k := range img.ProcessingFlags {
		if !isProcessingMetadataFlag(k) {
			delete(img.ProcessingFlags, k)
		}
	}
	if wp.cfg == nil {
		return
	}
	for k, v := range wp.cfg.BuildProcessingFlags() {
		if isOtherProviderMuseumFlag(k, img.Provider) {
			continue
		}
		img.ProcessingFlags[k] = v
	}
}

// ensureDerivative ensures the processed image exists for all detected monitor resolutions.
// Returns a map of resolution "WxH" -> absolute path.
func (wp *Plugin) ensureDerivative(ctx context.Context, img provider.Image, masterPath string) (map[string]string, error) {
	derivativeDir := wp.getBaseDerivativeDir()
	if derivativeDir == "" {
		return map[string]string{"primary": masterPath}, nil
	}

	ext := strings.ToLower(filepath.Ext(masterPath))
	if ext == "" {
		ext = DerivativeExt
	}
	resolutions, hasTargetFilter := wp.getResolutionsForQuery(img.SourceQueryID)
	if hasTargetFilter && len(resolutions) == 0 {
		return nil, errTargetMonitorOffline
	}

	// 1. Check if all exist
	paths, allExist := wp.checkExistingDerivatives(img.ID, ext, derivativeDir, resolutions)
	wp.preserveReusedDerivativeFlags(&img, paths)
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

func (wp *Plugin) preserveReusedDerivativeFlags(img *provider.Image, reusedPaths map[string]string) {
	if wp.store == nil || len(reusedPaths) == 0 {
		return
	}
	existing, ok := wp.store.GetByID(img.ID)
	if !ok || len(existing.ProcessingFlags) == 0 {
		return
	}
	if img.ProcessingFlags == nil {
		img.ProcessingFlags = make(map[string]bool)
	}
	for resKey, path := range reusedPaths {
		if resKey == "primary" || path == "" {
			continue
		}
		if existing.DerivativePaths[resKey] == path {
			if existing.ProcessingFlags["VirtualFramed:"+resKey] {
				img.ProcessingFlags["VirtualFramed:"+resKey] = true
			}
			if existing.ProcessingFlags["VirtualMatted:"+resKey] {
				img.ProcessingFlags["VirtualMatted:"+resKey] = true
			}
		}
	}
}

func (wp *Plugin) getResolutionsForDerivatives() []Resolution {
	monitors := wp.getConnectedMonitorsSnapshot()
	if len(monitors) == 0 {
		log.Printf("Warning: No monitors found. Using Safe Fallback (1920x1080).")
		monitors = []Monitor{{ID: 0, Name: "Fallback", Rect: image.Rect(0, 0, 1920, 1080)}}
	}
	return GetUniqueResolutions(monitors)
}

// getResolutionsForQuery returns the unique target resolutions for queryID and whether
// queryID carries an explicit TargetMonitors filter. When hasFilter is true and no
// targeted monitor is currently connected, it returns (nil, true) so callers keep
// the query dormant without falling back to untargeted screens.
func (wp *Plugin) getResolutionsForQuery(queryID string) (resolutions []Resolution, hasFilter bool) {
	if wp.cfg == nil || queryID == "" {
		return wp.getResolutionsForDerivatives(), false
	}
	targets := wp.cfg.GetQueryTargetMonitors(queryID)
	if len(targets) == 0 {
		return wp.getResolutionsForDerivatives(), false
	}
	connected := wp.getConnectedMonitorsSnapshot()
	if len(connected) == 0 {
		return nil, true
	}
	targetSet := make(map[string]bool, len(targets))
	for _, t := range targets {
		if s := strings.TrimSpace(t); s != "" {
			targetSet[s] = true
		}
	}
	var matched []Monitor
	for _, m := range connected {
		if targetSet[m.DeviceKey()] {
			matched = append(matched, m)
		}
	}
	if len(matched) == 0 {
		return nil, true
	}
	return GetUniqueResolutions(matched), true
}

// queryResolutionFloor returns the component-wise minimum (width, height) across all connected
// displays targeted by queryID. For mixed-orientation setups (e.g., 3440x1440 + 1600x2560),
// returning (1600, 1440) filters out universally undersized candidates at the search API without
// starving portrait displays of 2160x3840 wallpapers, while Gate 0 enforces exact per-display
// (imgW >= monW && imgH >= monH) pairs prior to downloading.
func (wp *Plugin) queryResolutionFloor(queryID string) (int, int) {
	resolutions, hasFilter := wp.getResolutionsForQuery(queryID)
	if hasFilter && len(resolutions) == 0 {
		return 0, 0
	}
	if len(resolutions) == 0 && wp.os != nil {
		if w, h, err := wp.os.GetDesktopDimension(); err == nil && w > 0 && h > 0 {
			return w, h
		}
	}
	if len(resolutions) == 0 {
		return 0, 0
	}
	minW, minH := resolutions[0].Width, resolutions[0].Height
	for _, r := range resolutions[1:] {
		if r.Width > 0 && r.Width < minW {
			minW = r.Width
		}
		if r.Height > 0 && r.Height < minH {
			minH = r.Height
		}
	}
	return minW, minH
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
		if err := wp.isCompatibleWithMonitor(effectiveFramingProviderID(img.EffectiveProvider(), img.ID), srcImg.Bounds().Dx(), srcImg.Bounds().Dy(), res.Width, res.Height); err != nil {
			log.Debugf("Skipping derivative for %s: incompatible: %v", resDir, err)
			if img.ProcessingFlags == nil {
				img.ProcessingFlags = make(map[string]bool)
			}
			img.ProcessingFlags["incompatible:"+resDir] = true
			continue
		}

		// Generate
		var framed, matted bool
		fitCtx := context.WithValue(ctx, provider.VirtualFramedKey, &framed)
		fitCtx = context.WithValue(fitCtx, provider.VirtualMattedKey, &matted)
		fitCtx = context.WithValue(fitCtx, provider.ProviderIDKey, effectiveFramingProviderID(img.EffectiveProvider(), img.ID))
		processedImg, err := wp.imgProcessor.FitImage(fitCtx, srcImg, res.Width, res.Height, img.GetTuning(resDir))

		if err == nil {
			if framed {
				if img.ProcessingFlags == nil {
					img.ProcessingFlags = make(map[string]bool)
				}
				img.ProcessingFlags["VirtualFramed:"+resDir] = true
				if matted {
					img.ProcessingFlags["VirtualMatted:"+resDir] = true
				} else {
					delete(img.ProcessingFlags, "VirtualMatted:"+resDir)
				}
			} else if img.ProcessingFlags != nil {
				delete(img.ProcessingFlags, "VirtualFramed:"+resDir)
				delete(img.ProcessingFlags, "VirtualMatted:"+resDir)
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
		format = imaging.PNG
	}

	f, err := os.CreateTemp(filepath.Dir(targetPath), filepath.Base(targetPath)+".*.spice_tmp")
	if err != nil {
		return err
	}
	tmpPath := f.Name()

	var encodeOpts []imaging.EncodeOption
	switch format {
	case imaging.PNG:
		encodeOpts = append(encodeOpts, imaging.PNGCompressionLevel(png.BestSpeed))
	case imaging.JPEG:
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

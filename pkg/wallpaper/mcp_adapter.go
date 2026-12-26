package wallpaper

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/disintegration/imaging"
	"github.com/dixieflatline76/Spice/v3/pkg/api"
	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	_ "golang.org/x/image/webp"
)

const (
	mcpPreviewMaxLongEdge = 640
	mcpPreviewJPEGQuality = 70
	mcpMaxDecodePixels    = 100_000_000 // 100 MP ceiling against decompression bombs
	mcpVisionNotice       = "JPEG pixels are attached in the accompanying MCP ImageContent block. If no visual attachment is visible in your multimodal vision context (e.g. text-only model or mmproj not loaded), tell the user vision input is unavailable rather than guessing what the image looks like."
)

// IsMCPAllowed reports whether the built-in MCP server is enabled in this edition.
func (wp *Plugin) IsMCPAllowed() bool {
	return wp.editionPolicy().IsMCPAllowed()
}

// GetMCPAccessMode returns the configured MCP access mode, clamped to Disabled in Spice Lite.
func (wp *Plugin) GetMCPAccessMode() api.MCPAccessMode {
	if wp == nil || !wp.IsMCPAllowed() || wp.cfg == nil {
		return api.MCPAccessDisabled
	}
	return wp.cfg.GetMCPAccessMode()
}

// SetMCPAccessMode persists the configured MCP access mode when permitted by the active edition.
func (wp *Plugin) SetMCPAccessMode(mode api.MCPAccessMode) {
	if wp == nil || !wp.IsMCPAllowed() || wp.cfg == nil {
		return
	}
	wp.cfg.SetMCPAccessMode(mode)
}

// GetMCPPort returns the configured dedicated MCP TCP port (default 49453).
func (wp *Plugin) GetMCPPort() int {
	if wp == nil || wp.cfg == nil {
		return api.DefaultMCPPort
	}
	return wp.cfg.GetMCPPort()
}

// SetMCPPort persists the configured dedicated MCP TCP port when permitted by the active edition.
func (wp *Plugin) SetMCPPort(port int) {
	if wp == nil || !wp.IsMCPAllowed() || wp.cfg == nil {
		return
	}
	wp.cfg.SetMCPPort(port)
}

func smartFitModeLabel(mode SmartFitMode) string {
	switch mode {
	case SmartFitOff:
		return "Disabled"
	case SmartFitAggressive:
		return "Flexibility"
	default:
		return "Quality"
	}
}

func parseMCPCropAnchor(raw string) (provider.CropAnchor, error) {
	norm := strings.ToLower(strings.TrimSpace(raw))
	norm = strings.NewReplacer("-", "_", " ", "_").Replace(norm)
	switch norm {
	case "auto", "default":
		return provider.AnchorAuto, nil
	case "center", "middle", "middle_center":
		return provider.AnchorMiddleCenter, nil
	case "top", "up", "top_center":
		return provider.AnchorTopCenter, nil
	case "bottom", "down", "bottom_center":
		return provider.AnchorBottomCenter, nil
	case "left", "middle_left":
		return provider.AnchorMiddleLeft, nil
	case "right", "middle_right":
		return provider.AnchorMiddleRight, nil
	case "top_left", "topleft":
		return provider.AnchorTopLeft, nil
	case "top_right", "topright":
		return provider.AnchorTopRight, nil
	case "bottom_left", "bottomleft":
		return provider.AnchorBottomLeft, nil
	case "bottom_right", "bottomright":
		return provider.AnchorBottomRight, nil
	default:
		return provider.AnchorAuto, fmt.Errorf("unknown crop anchor %q (valid: auto, center, top, bottom, left, right, top_left, top_right, bottom_left, bottom_right)", raw)
	}
}

// GetMCPState snapshots the live wallpaper engine state across all connected displays
// adhering strictly to the wp.monMu -> mc.mu lock hierarchy.
func (wp *Plugin) GetMCPState() api.MCPStateSnapshot {
	if wp == nil || !wp.IsMCPAllowed() {
		return api.MCPStateSnapshot{}
	}

	freqMins := 0
	fitLabel := "Quality"
	if wp.cfg != nil {
		freqMins = int(wp.cfg.GetWallpaperChangeFrequency())
		fitLabel = smartFitModeLabel(wp.cfg.GetSmartFitMode())
	}

	wp.monMu.RLock()
	displays := make([]api.MCPMonitorStatus, 0, len(wp.Monitors))
	for id, mc := range wp.Monitors {
		mc.mu.RLock()
		mon := mc.Monitor
		curImg := mc.State.CurrentImage
		imgID := curImg.ID
		imgProvider := curImg.Provider
		imgTitle := curImg.Title
		imgArtist := curImg.Artist
		imgYear := curImg.Year
		imgDesc := curImg.Description
		imgAttr := curImg.Attribution
		imgViewURL := curImg.ViewURL
		imgFav := curImg.IsFavorited
		var tagsCopy []string
		if len(curImg.Tags) > 0 {
			tagsCopy = append([]string(nil), curImg.Tags...)
		}
		resKey := fmt.Sprintf("%dx%d", mon.Rect.Dx(), mon.Rect.Dy())
		opts := curImg.GetTuning(resKey)
		autoFramed := curImg.ProcessingFlags["VirtualFramed:"+resKey]
		paused := mc.State.Paused
		focus := mc.State.FocusMode
		mc.mu.RUnlock()

		framed := opts.FrameOverride == provider.FrameOverrideForceOn ||
			(opts.FrameOverride == provider.FrameOverrideInherit && autoFramed)

		provTitle := imgProvider
		if imgProvider != "" {
			provTitle = wp.GetProviderTitle(imgProvider)
		}

		anchorStr := ""
		if imgID != "" {
			anchorStr = opts.Anchor.String()
		}

		displays = append(displays, api.MCPMonitorStatus{
			DisplayNumber: id + 1,
			MonitorID:     id,
			Name:          mon.Name,
			Width:         mon.Rect.Dx(),
			Height:        mon.Rect.Dy(),
			Primary:       mon.Primary,
			Paused:        paused,
			FocusMode:     focus,
			WallpaperID:   imgID,
			Provider:      provTitle,
			Title:         imgTitle,
			Artist:        imgArtist,
			Year:          imgYear,
			Description:   imgDesc,
			Tags:          tagsCopy,
			Attribution:   imgAttr,
			ViewURL:       imgViewURL,
			Favorited:     imgFav || imgProvider == "Favorites",
			VirtualFramed: framed,
			CropAnchor:    anchorStr,
		})
	}
	wp.monMu.RUnlock()

	for i := range displays {
		backfillMCPMonitorMetadata(&displays[i], wp.store)
	}

	sort.Slice(displays, func(i, j int) bool {
		return displays[i].MonitorID < displays[j].MonitorID
	})

	return api.MCPStateSnapshot{
		FocusModeActive:    wp.IsFocusModeActive(),
		ActivitySuppressed: wp.IsGateSuppressed(),
		FrequencyMinutes:   freqMins,
		SmartFitMode:       fitLabel,
		Displays:           displays,
	}
}

func backfillMCPMonitorMetadata(d *api.MCPMonitorStatus, store StoreInterface) {
	if store != nil && d.WallpaperID != "" {
		origID := strings.TrimPrefix(strings.TrimPrefix(d.WallpaperID, "LocalFolder_favorite_images_"), "Favorites_")
		if origID != "" && origID != d.WallpaperID {
			if orig, ok := store.GetByID(origID); ok {
				if d.Title == "" {
					d.Title = orig.Title
				}
				if d.Artist == "" {
					d.Artist = orig.Artist
				}
				if d.Year == "" {
					d.Year = orig.Year
				}
				if d.Description == "" {
					d.Description = orig.Description
				}
				if len(d.Tags) == 0 && len(orig.Tags) > 0 {
					d.Tags = append([]string(nil), orig.Tags...)
				}
			}
		}
	}
	if d.Title == "" && d.ViewURL != "" {
		d.Title = derivePexelsSlugTitle(d.ViewURL)
	}
}

func derivePexelsSlugTitle(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || !strings.Contains(strings.ToLower(u.Host), "pexels.com") {
		return ""
	}
	lowerPath := strings.ToLower(u.Path)
	idx := strings.Index(lowerPath, "/photo/")
	prefixLen := len("/photo/")
	if idx < 0 {
		idx = strings.Index(lowerPath, "/foto/")
		prefixLen = len("/foto/")
	}
	if idx < 0 {
		return ""
	}
	slug := strings.Trim(u.Path[idx+prefixLen:], "/")
	if slug == "" || isAllASCIIDigits(slug) {
		return ""
	}
	if lastDash := strings.LastIndex(slug, "-"); lastDash > 0 && isAllASCIIDigits(slug[lastDash+1:]) {
		slug = slug[:lastDash]
	}
	slug = strings.Join(strings.Fields(strings.ReplaceAll(slug, "-", " ")), " ")
	if slug == "" {
		return ""
	}
	runes := []rune(slug)
	runes[0] = unicode.ToUpper(runes[0])
	return string(runes)
}

func isAllASCIIDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func (wp *Plugin) validateMCPMonitorTarget(monitorID int, allowAll bool) (*MonitorController, error) {
	if !wp.IsMCPAllowed() {
		return nil, ErrEditionLimit
	}

	wp.monMu.RLock()
	total := len(wp.Monitors)
	if monitorID == -1 && allowAll {
		wp.monMu.RUnlock()
		if total == 0 {
			return nil, fmt.Errorf("no displays connected")
		}
		return nil, nil
	}
	mc, ok := wp.Monitors[monitorID]
	wp.monMu.RUnlock()
	if !ok || mc == nil {
		return nil, fmt.Errorf("display %d not found (%d connected)", monitorID+1, total)
	}
	return mc, nil
}

// NextWallpaper advances the wallpaper on monitorID (-1 for all displays) via the actor command channel.
func (wp *Plugin) NextWallpaper(monitorID int) error {
	if _, err := wp.validateMCPMonitorTarget(monitorID, true); err != nil {
		return err
	}
	if wp.IsFocusModeActive() {
		return fmt.Errorf("Focus Mode is active; exit Focus Mode before changing wallpapers")
	}
	wp.SetNextWallpaper(monitorID, true)
	return nil
}

// PreviousWallpaper steps back to the previous wallpaper on monitorID (-1 for all displays).
func (wp *Plugin) PreviousWallpaper(monitorID int) error {
	if _, err := wp.validateMCPMonitorTarget(monitorID, true); err != nil {
		return err
	}
	if wp.IsFocusModeActive() {
		return fmt.Errorf("Focus Mode is active; exit Focus Mode before changing wallpapers")
	}
	wp.SetPreviousWallpaper(monitorID, true)
	return nil
}

// ShuffleWallpapers reshuffles the rotation deck on monitorID (-1 for all displays).
func (wp *Plugin) ShuffleWallpapers(monitorID int) error {
	if _, err := wp.validateMCPMonitorTarget(monitorID, true); err != nil {
		return err
	}
	if wp.IsFocusModeActive() {
		return fmt.Errorf("Focus Mode is active; exit Focus Mode before shuffling wallpapers")
	}
	wp.TriggerShuffle(monitorID)
	return nil
}

// SetRotationPaused explicitly pauses or resumes automatic wallpaper rotation on monitorID (-1 for all displays).
func (wp *Plugin) SetRotationPaused(monitorID int, paused bool) error {
	if _, err := wp.validateMCPMonitorTarget(monitorID, true); err != nil {
		return err
	}
	if !paused && wp.gate != nil && wp.gate.IsEngaged() {
		wp.gate.NotifyUserUnpaused()
	}
	cmd := CmdPauseOff
	if paused {
		cmd = CmdPauseOn
	}
	wp.dispatch(monitorID, cmd)
	return nil
}

// SetFavoriteWallpaper adds, removes, or toggles the current wallpaper on monitorID in Local Favorites.
func (wp *Plugin) SetFavoriteWallpaper(monitorID int, favorited *bool) (bool, string, error) {
	mc, err := wp.validateMCPMonitorTarget(monitorID, false)
	if err != nil {
		return false, "", err
	}
	if wp.IsFocusModeActive() {
		return false, "", fmt.Errorf("Focus Mode is active; exit Focus Mode before modifying Favorites")
	}
	if wp.favoriter == nil {
		return false, "", fmt.Errorf("Favorites provider is not initialized")
	}

	mc.mu.RLock()
	img := mc.State.CurrentImage
	mc.mu.RUnlock()

	if img.ID == "" {
		return false, "", fmt.Errorf("Display %d has no active wallpaper", monitorID+1)
	}

	currentlyFav := img.IsFavorited || img.Provider == "Favorites"
	targetFav := !currentlyFav
	if favorited != nil {
		targetFav = *favorited
	}
	if targetFav == currentlyFav {
		return currentlyFav, img.ID, nil
	}

	wp.ToggleFavorite(img)
	return targetFav, img.ID, nil
}

// BlockCurrentWallpaper deletes the current wallpaper on monitorID, adds it to AvoidSet, and advances.
func (wp *Plugin) BlockCurrentWallpaper(monitorID int) (string, error) {
	mc, err := wp.validateMCPMonitorTarget(monitorID, false)
	if err != nil {
		return "", err
	}
	if wp.IsFocusModeActive() {
		return "", fmt.Errorf("Focus Mode is active; exit Focus Mode before blocking wallpapers")
	}

	mc.mu.RLock()
	imgID := mc.State.CurrentImage.ID
	mc.mu.RUnlock()

	if imgID == "" {
		return "", fmt.Errorf("Display %d has no active wallpaper", monitorID+1)
	}

	wp.DeleteCurrentImage(monitorID)
	return imgID, nil
}

// TuneCurrentWallpaper updates Virtual Museum Framing and/or crop anchor on monitorID's active wallpaper.
func (wp *Plugin) TuneCurrentWallpaper(monitorID int, virtualFrame *bool, anchor string) (string, error) {
	mc, err := wp.validateMCPMonitorTarget(monitorID, false)
	if err != nil {
		return "", err
	}
	if wp.IsFocusModeActive() {
		return "", fmt.Errorf("Focus Mode is active; exit Focus Mode before tuning wallpapers")
	}
	trimmedAnchor := strings.TrimSpace(anchor)
	if virtualFrame == nil && trimmedAnchor == "" {
		return "", fmt.Errorf("specify at least one of virtual_frame or anchor")
	}
	if wp.cfg != nil && wp.cfg.GetSmartFitMode() == SmartFitOff {
		return "", fmt.Errorf("Smart Fit is disabled; enable Quality or Flexibility mode to tune wallpapers")
	}

	var parsedAnchor provider.CropAnchor
	if trimmedAnchor != "" {
		parsedAnchor, err = parseMCPCropAnchor(trimmedAnchor)
		if err != nil {
			return "", err
		}
	}

	mc.mu.RLock()
	monW, monH := mc.Monitor.Rect.Dx(), mc.Monitor.Rect.Dy()
	imgID := mc.State.CurrentImage.ID
	imgW, imgH := mc.State.CurrentImage.Width, mc.State.CurrentImage.Height
	resKey := fmt.Sprintf("%dx%d", monW, monH)
	opts := mc.State.CurrentImage.GetTuning(resKey)
	mc.mu.RUnlock()

	if imgID == "" || monW <= 0 || monH <= 0 {
		return "", fmt.Errorf("Display %d has no active wallpaper", monitorID+1)
	}

	var parts []string
	if virtualFrame != nil {
		if !*virtualFrame {
			if wp.imgProcessor != nil {
				if compatErr := wp.imgProcessor.CheckCompatibility(imgW, imgH, monW, monH); compatErr != nil {
					return "", fmt.Errorf("Display %d: virtual frame is required for this image's aspect ratio in current Smart Fit mode", monitorID+1)
				}
			}
			opts.FrameOverride = provider.FrameOverrideForceOff
			parts = append(parts, "Virtual Frame Off")
		} else {
			opts.FrameOverride = provider.FrameOverrideForceOn
			parts = append(parts, "Virtual Frame On")
		}
	}

	if trimmedAnchor != "" {
		opts.Anchor = parsedAnchor
		parts = append(parts, "Anchor "+parsedAnchor.String())
	}

	wp.SetTuningOptions(monitorID, opts)
	return fmt.Sprintf("Display %d: %s", monitorID+1, strings.Join(parts, ", ")), nil
}

// GetWallpaperImage returns a compact <=1024px JPEG preview of the active wallpaper on monitorID
// (either the on-screen fitted/framed derivative or the uncropped original master when original=true).
func (wp *Plugin) GetWallpaperImage(monitorID int, original bool) (api.MCPWallpaperImage, error) {
	mc, err := wp.validateMCPMonitorTarget(monitorID, false)
	if err != nil {
		return api.MCPWallpaperImage{}, err
	}
	if wp.IsFocusModeActive() {
		return api.MCPWallpaperImage{}, fmt.Errorf("Focus Mode is active; exit Focus Mode before inspecting wallpaper images")
	}

	mc.mu.RLock()
	monName := mc.Monitor.Name
	monW, monH := mc.Monitor.Rect.Dx(), mc.Monitor.Rect.Dy()
	resKey := fmt.Sprintf("%dx%d", monW, monH)
	imgID := mc.State.CurrentImage.ID
	filePath := mc.State.CurrentImage.FilePath
	derivPath := mc.State.CurrentImage.DerivativePaths[resKey]
	if derivPath == "" {
		derivPath = mc.State.CurrentImage.DerivativePaths["primary"]
	}
	opts := mc.State.CurrentImage.GetTuning(resKey)
	autoFramed := mc.State.CurrentImage.ProcessingFlags["VirtualFramed:"+resKey]
	mc.mu.RUnlock()

	if imgID == "" {
		return api.MCPWallpaperImage{}, fmt.Errorf("Display %d has no active wallpaper", monitorID+1)
	}

	resolvedPath, variant, err := wp.resolveMCPImagePath(monitorID, imgID, filePath, derivPath, original)
	if err != nil {
		return api.MCPWallpaperImage{}, err
	}

	jpegBytes, srcW, srcH, prevW, prevH, err := encodeMCPPreviewJPEG(resolvedPath, mcpPreviewMaxLongEdge, mcpPreviewJPEGQuality)
	if err != nil {
		return api.MCPWallpaperImage{}, err
	}

	framed := opts.FrameOverride == provider.FrameOverrideForceOn ||
		(opts.FrameOverride == provider.FrameOverrideInherit && autoFramed)

	return api.MCPWallpaperImage{
		DisplayNumber: monitorID + 1,
		DisplayName:   monName,
		WallpaperID:   imgID,
		Variant:       variant,
		SourceWidth:   srcW,
		SourceHeight:  srcH,
		PreviewWidth:  prevW,
		PreviewHeight: prevH,
		MIMEType:      "image/jpeg",
		VirtualFramed: framed,
		CropAnchor:    opts.Anchor.String(),
		VisionNote:    mcpVisionNotice,
		JPEGBytes:     jpegBytes,
	}, nil
}

func fileExistsRegular(p string) bool {
	if p == "" {
		return false
	}
	info, err := os.Stat(p)
	return err == nil && !info.IsDir()
}

func isPathUnderFittedRoot(p string) bool {
	if p == "" {
		return false
	}
	return strings.Contains(filepath.ToSlash(p), "/"+FittedRootDir+"/")
}

func (wp *Plugin) findExistingMasterPath(imgID, filePath, derivPath string) string {
	if wp.fm != nil {
		if candidate, err := wp.fm.ResolveMasterPath(imgID); err == nil {
			return candidate
		}
	}
	if filePath != "" && filePath != derivPath && !isPathUnderFittedRoot(filePath) && fileExistsRegular(filePath) {
		return filePath
	}
	return ""
}

func (wp *Plugin) resolveMCPImagePath(monitorID int, imgID, filePath, derivPath string, original bool) (string, string, error) {
	if original {
		if master := wp.findExistingMasterPath(imgID, filePath, derivPath); master != "" {
			return master, "original", nil
		}
		if fileExistsRegular(derivPath) {
			return derivPath, "fitted", nil
		}
	} else {
		if fileExistsRegular(derivPath) {
			return derivPath, "fitted", nil
		}
		if master := wp.findExistingMasterPath(imgID, filePath, derivPath); master != "" {
			return master, "fitted", nil
		}
	}
	return "", "", fmt.Errorf("Display %d: wallpaper image file not found on disk for %s", monitorID+1, imgID)
}

func encodeMCPPreviewJPEG(path string, maxLongEdge, quality int) ([]byte, int, int, int, int, error) {
	cleanPath := filepath.Clean(path)
	f, err := os.Open(cleanPath) // #nosec G304 -- resolved from internal ImageStore/FileManager wallpaper paths
	if err != nil {
		return nil, 0, 0, 0, 0, fmt.Errorf("failed to open wallpaper image: %w", err)
	}
	cfg, _, cfgErr := image.DecodeConfig(f)
	_ = f.Close()
	if cfgErr != nil {
		return nil, 0, 0, 0, 0, fmt.Errorf("failed to probe wallpaper image dimensions: %w", cfgErr)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > mcpMaxDecodePixels {
		return nil, 0, 0, 0, 0, fmt.Errorf("wallpaper image dimensions %dx%d exceed safe preview limit", cfg.Width, cfg.Height)
	}

	src, err := imaging.Open(cleanPath, imaging.AutoOrientation(true))
	if err != nil {
		return nil, 0, 0, 0, 0, fmt.Errorf("failed to decode wallpaper image: %w", err)
	}

	b := src.Bounds()
	srcW, srcH := b.Dx(), b.Dy()
	dst := src
	if maxLongEdge > 0 && (srcW > maxLongEdge || srcH > maxLongEdge) {
		if srcW >= srcH {
			dst = imaging.Resize(src, maxLongEdge, 0, imaging.Lanczos)
		} else {
			dst = imaging.Resize(src, 0, maxLongEdge, imaging.Lanczos)
		}
	}

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: quality}); err != nil {
		return nil, 0, 0, 0, 0, fmt.Errorf("failed to encode preview JPEG: %w", err)
	}
	outB := dst.Bounds()
	return buf.Bytes(), srcW, srcH, outB.Dx(), outB.Dy(), nil
}

// InferMCPTargetOrientation returns "landscape", "portrait", or "square" when every
// valid monitor in monitors shares that orientation, or "" when empty or mixed.
func InferMCPTargetOrientation(monitors []Monitor) string {
	orient := ""
	for _, m := range monitors {
		w, h := m.Rect.Dx(), m.Rect.Dy()
		if w <= 0 || h <= 0 {
			continue
		}
		cur := "square"
		if w > h {
			cur = "landscape"
		} else if h > w {
			cur = "portrait"
		}
		if orient == "" {
			orient = cur
		} else if orient != cur {
			return ""
		}
	}
	return orient
}

func normalizeMCPExclusions(raw []string) []string {
	if len(raw) == 0 {
		return nil
	}
	out := make([]string, 0, len(raw))
	seen := make(map[string]bool, len(raw))
	for _, item := range raw {
		trimmed := strings.TrimSpace(item)
		if trimmed == "" {
			continue
		}
		key := strings.ToLower(trimmed)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, trimmed)
	}
	return out
}

func catalogProviderPrimarySlug(sp provider.CatalogSearchProvider) string {
	if aliases := sp.QueryAliases(); len(aliases) > 0 && strings.TrimSpace(aliases[0]) != "" {
		return strings.ToLower(strings.TrimSpace(aliases[0]))
	}
	return strings.ToLower(strings.TrimSpace(sp.ID()))
}

func matchesCatalogProviderAlias(sp provider.CatalogSearchProvider, raw string) bool {
	target := strings.ToLower(strings.TrimSpace(raw))
	if target == "" {
		return false
	}
	if strings.EqualFold(sp.ID(), target) {
		return true
	}
	for _, alias := range sp.QueryAliases() {
		if strings.EqualFold(strings.TrimSpace(alias), target) {
			return true
		}
	}
	return false
}

func (wp *Plugin) registeredCatalogSearchProviders() []provider.CatalogSearchProvider {
	if wp == nil || len(wp.providers) == 0 {
		return nil
	}
	out := make([]provider.CatalogSearchProvider, 0, len(wp.providers))
	for _, p := range wp.providers {
		if sp, ok := p.(provider.CatalogSearchProvider); ok && sp != nil {
			out = append(out, sp)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].ID()) < strings.ToLower(out[j].ID())
	})
	return out
}

func (wp *Plugin) registeredSearchProviders() []provider.SearchQueryProvider {
	if wp == nil || len(wp.providers) == 0 {
		return nil
	}
	out := make([]provider.SearchQueryProvider, 0, len(wp.providers))
	for _, p := range wp.providers {
		if sp, ok := p.(provider.SearchQueryProvider); ok && sp != nil {
			out = append(out, sp)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].ID()) < strings.ToLower(out[j].ID())
	})
	return out
}

func (wp *Plugin) registeredSearchCatalogPool() []provider.CatalogSearchProvider {
	persisted := wp.registeredSearchProviders()
	pool := make([]provider.CatalogSearchProvider, 0, len(persisted))
	for _, p := range persisted {
		pool = append(pool, p)
	}
	return pool
}

func (wp *Plugin) resolveProviderFilterAlias(raw string) string {
	norm := strings.ToLower(strings.TrimSpace(raw))
	if norm == "" {
		return ""
	}
	switch norm {
	case "local_folder", "local_folders", "local folder", "local folders":
		return strings.ToLower(LocalFolderProviderID)
	}
	for _, sp := range wp.registeredCatalogSearchProviders() {
		if matchesCatalogProviderAlias(sp, norm) {
			return strings.ToLower(sp.ID())
		}
	}
	return norm
}

const (
	autoSearchAffinityTierBand = 25
	maxAutoSearchProbes        = 3
)

type catalogRouteResult struct {
	ranked          []provider.CatalogSearchProvider
	isExplicitOrURL bool
}

func (wp *Plugin) routeCatalogSearch(
	toolName string,
	rawProvider string,
	buildReq provider.QueryBuildRequest,
	exclude []string,
	pool []provider.CatalogSearchProvider,
) (catalogRouteResult, error) {
	if len(pool) == 0 {
		return catalogRouteResult{}, fmt.Errorf("no search providers are initialized")
	}

	rawProv := strings.TrimSpace(rawProvider)
	if rawProv != "" && !strings.EqualFold(rawProv, "auto") {
		var matched provider.CatalogSearchProvider
		for _, sp := range pool {
			if matchesCatalogProviderAlias(sp, rawProv) {
				matched = sp
				break
			}
		}
		if matched == nil {
			slugs := make([]string, 0, len(pool))
			for _, sp := range pool {
				slugs = append(slugs, catalogProviderPrimarySlug(sp))
			}
			sort.Strings(slugs)
			return catalogRouteResult{}, fmt.Errorf("%s supports auto or %s (got %q); use manage_wallpaper_query to enable/disable or pin existing museum, Google Photos, or Local Folder collections", toolName, strings.Join(slugs, ", "), rawProv)
		}
		if len(exclude) > 0 {
			if _, ok := matched.(provider.ExclusionQueryProvider); !ok {
				return catalogRouteResult{}, fmt.Errorf("%s does not support negative exclusion filters (exclude); omit provider (auto) to route automatically to an exclusion-capable source", wp.GetProviderTitle(matched.ID()))
			}
		}
		if ready, reason := matched.IsSearchReady(); !ready {
			return catalogRouteResult{}, errors.New(reason)
		}
		return catalogRouteResult{
			ranked:          []provider.CatalogSearchProvider{matched},
			isExplicitOrURL: true,
		}, nil
	}

	q := strings.TrimSpace(buildReq.Query)
	lowerQ := strings.ToLower(q)
	if strings.HasPrefix(lowerQ, "http://") || strings.HasPrefix(lowerQ, "https://") {
		u, err := url.Parse(q)
		if err != nil || strings.TrimSpace(u.Host) == "" {
			return catalogRouteResult{}, fmt.Errorf("invalid URL %q", q)
		}
		var matched provider.CatalogSearchProvider
		for _, sp := range pool {
			if sp.MatchesQueryURL(q) {
				matched = sp
				break
			}
		}
		if matched == nil {
			slugs := make([]string, 0, len(pool))
			for _, sp := range pool {
				slugs = append(slugs, catalogProviderPrimarySlug(sp))
			}
			sort.Strings(slugs)
			return catalogRouteResult{}, fmt.Errorf("unsupported URL host %q (supported search providers: %s)", u.Host, strings.Join(slugs, ", "))
		}
		if len(exclude) > 0 {
			if _, ok := matched.(provider.ExclusionQueryProvider); !ok {
				return catalogRouteResult{}, fmt.Errorf("%s does not support negative exclusion filters (exclude); omit the URL or use an exclusion-capable source", wp.GetProviderTitle(matched.ID()))
			}
		}
		if ready, reason := matched.IsSearchReady(); !ready {
			return catalogRouteResult{}, errors.New(reason)
		}
		return catalogRouteResult{
			ranked:          []provider.CatalogSearchProvider{matched},
			isExplicitOrURL: true,
		}, nil
	}

	candidates := make([]provider.CatalogSearchProvider, 0, len(pool))
	for _, sp := range pool {
		if len(exclude) > 0 {
			if _, ok := sp.(provider.ExclusionQueryProvider); !ok {
				continue
			}
		}
		if ready, _ := sp.IsSearchReady(); !ready {
			continue
		}
		candidates = append(candidates, sp)
	}
	if len(candidates) == 0 {
		if len(exclude) > 0 {
			return catalogRouteResult{}, fmt.Errorf("no ready search provider supports exclusion filters")
		}
		return catalogRouteResult{}, fmt.Errorf("no search providers are ready")
	}

	if buildReq.Style == provider.QueryStyleAuto {
		var nativeBest provider.CatalogSearchProvider
		bestScore := -1
		for _, sp := range candidates {
			if !sp.MatchesNativeSyntax(buildReq) {
				continue
			}
			score := sp.SupportsQueryStyle(buildReq.Style)
			if nativeBest == nil || score > bestScore {
				nativeBest = sp
				bestScore = score
			}
		}
		if nativeBest != nil {
			return catalogRouteResult{ranked: []provider.CatalogSearchProvider{nativeBest}}, nil
		}
	}

	scored := make([]provider.CatalogSearchProvider, 0, len(candidates))
	topScore := 0
	for _, sp := range candidates {
		score := sp.SupportsQueryStyle(buildReq.Style)
		if score > 0 {
			scored = append(scored, sp)
			if score > topScore {
				topScore = score
			}
		}
	}
	if len(scored) == 0 {
		return catalogRouteResult{}, fmt.Errorf("no ready search provider supports style %q", buildReq.Style)
	}

	sort.Slice(scored, func(i, j int) bool {
		si := scored[i].SupportsQueryStyle(buildReq.Style)
		sj := scored[j].SupportsQueryStyle(buildReq.Style)
		if si != sj {
			return si > sj
		}
		return strings.ToLower(scored[i].ID()) < strings.ToLower(scored[j].ID())
	})

	minScore := topScore - autoSearchAffinityTierBand
	tier := make([]provider.CatalogSearchProvider, 0, len(scored))
	for _, sp := range scored {
		if sp.SupportsQueryStyle(buildReq.Style) >= minScore {
			tier = append(tier, sp)
		}
	}
	return catalogRouteResult{ranked: tier}, nil
}

func (wp *Plugin) resolveMCPDisplayTargets(displays []int) ([]string, error) {
	if len(displays) == 0 {
		return nil, nil
	}
	connected := wp.getConnectedMonitorsSnapshot()
	byNum := make(map[int]string, len(connected))
	for _, m := range connected {
		byNum[m.ID+1] = m.DeviceKey()
	}

	keys := make([]string, 0, len(displays))
	seen := make(map[string]bool, len(displays))
	hasAllZero := false
	for _, d := range displays {
		if d < 0 {
			return nil, fmt.Errorf("display must be >= 0 (got %d)", d)
		}
		if d == 0 {
			hasAllZero = true
			continue
		}
		key, ok := byNum[d]
		if !ok {
			return nil, fmt.Errorf("display %d not found (%d connected)", d, len(connected))
		}
		if !seen[key] {
			seen[key] = true
			keys = append(keys, key)
		}
	}
	if hasAllZero {
		return nil, nil
	}
	return keys, nil
}

func (wp *Plugin) connectedDisplayKeyMap() map[string]int {
	connected := wp.getConnectedMonitorsSnapshot()
	keyToDisplay := make(map[string]int, len(connected))
	for _, m := range connected {
		keyToDisplay[m.DeviceKey()] = m.ID + 1
	}
	return keyToDisplay
}

func (wp *Plugin) buildMCPQueryInfo(q ImageQuery, keyToDisplay map[string]int) api.MCPQueryInfo {
	prov := wp.providers[q.Provider]
	removable := !q.Managed && prov != nil && prov.SupportsUserQueries()

	var targetDisplays []int
	hasDisconnected := false
	for _, key := range q.TargetMonitors {
		if num, ok := keyToDisplay[key]; ok {
			targetDisplays = append(targetDisplays, num)
		} else {
			hasDisconnected = true
		}
	}
	sort.Ints(targetDisplays)

	return api.MCPQueryInfo{
		ID:                     q.ID,
		Provider:               q.Provider,
		ProviderTitle:          wp.GetProviderTitle(q.Provider),
		Description:            q.Description,
		URL:                    q.URL,
		Active:                 q.Active,
		Managed:                q.Managed,
		Removable:              removable,
		TargetDisplays:         targetDisplays,
		HasDisconnectedTargets: hasDisconnected,
	}
}

func (wp *Plugin) availableMCPSearchProviders() []string {
	searchProvs := wp.registeredCatalogSearchProviders()
	out := make([]string, 0, len(searchProvs))
	for _, sp := range searchProvs {
		if ready, _ := sp.IsSearchReady(); ready {
			out = append(out, catalogProviderPrimarySlug(sp))
		}
	}
	sort.Strings(out)
	return out
}

func (wp *Plugin) targetedMonitorsForKeys(targetKeys []string) []Monitor {
	connected := wp.getConnectedMonitorsSnapshot()
	if len(targetKeys) == 0 {
		return connected
	}
	want := make(map[string]bool, len(targetKeys))
	for _, k := range targetKeys {
		want[k] = true
	}
	out := make([]Monitor, 0, len(targetKeys))
	for _, m := range connected {
		if want[m.DeviceKey()] {
			out = append(out, m)
		}
	}
	return out
}

func (wp *Plugin) requestShowQueryWhenReady(queryID string, targetKeys []string) {
	var want map[string]bool
	if len(targetKeys) > 0 {
		want = make(map[string]bool, len(targetKeys))
		for _, k := range targetKeys {
			want[k] = true
		}
	}

	wp.monMu.RLock()
	targets := make([]*MonitorController, 0, len(wp.Monitors))
	for _, mc := range wp.Monitors {
		if mc == nil {
			continue
		}
		if want != nil && !want[mc.Monitor.DeviceKey()] {
			continue
		}
		targets = append(targets, mc)
	}
	wp.monMu.RUnlock()

	for _, mc := range targets {
		mc.RequestShowQueryWhenReady(queryID)
	}
}

func mcpQueryStatusNote(wantActive, armedShowWhenReady, alreadyExisted bool) string {
	if !wantActive {
		return "Saved as inactive in Spice Preferences."
	}
	if armedShowWhenReady {
		return "Fetching wallpapers in the background; targeted display(s) will update automatically as soon as the first compatible image is ready (do not call control_rotation next right now)."
	}
	if alreadyExisted {
		return "Query already existed; updated and active in rotation."
	}
	return "Added to active rotation and fetching wallpapers in the background."
}

// ListWallpaperQueries returns all configured wallpaper queries matching optional provider and active filters.
func (wp *Plugin) ListWallpaperQueries(providerFilter string, activeOnly bool) (api.MCPQueryListSnapshot, error) {
	if !wp.IsMCPAllowed() {
		return api.MCPQueryListSnapshot{}, ErrEditionLimit
	}
	filterNorm := wp.resolveProviderFilterAlias(providerFilter)

	keyToDisplay := wp.connectedDisplayKeyMap()
	all := wp.cfg.GetQueries()
	out := make([]api.MCPQueryInfo, 0, len(all))
	for _, q := range all {
		if activeOnly && !q.Active {
			continue
		}
		if filterNorm != "" && strings.ToLower(q.Provider) != filterNorm {
			continue
		}
		out = append(out, wp.buildMCPQueryInfo(q, keyToDisplay))
	}
	return api.MCPQueryListSnapshot{
		Count:                    len(out),
		AvailableSearchProviders: wp.availableMCPSearchProviders(),
		Queries:                  out,
	}, nil
}

func (wp *Plugin) upsertExistingMCPQuery(existing ImageQuery, normalized api.MCPAddQueryRequest, targetKeys []string, wantActive bool) (api.MCPQueryInfo, error) {
	if normalized.Displays != nil {
		if err := wp.cfg.SetQueryTargetMonitors(existing.ID, targetKeys); err != nil {
			return api.MCPQueryInfo{}, err
		}
	}
	if wantActive {
		if !existing.Active {
			if err := wp.cfg.EnableImageQuery(existing.ID); err != nil {
				return api.MCPQueryInfo{}, err
			}
		} else {
			wp.starvationReset.Store(true)
			go wp.FetchQueryByID(existing.ID)
		}
	}
	effTargets := wp.cfg.GetQueryTargetMonitors(existing.ID)
	armedShow := false
	if normalized.ShowWhenReady && wantActive && !wp.IsFocusModeActive() {
		wp.requestShowQueryWhenReady(existing.ID, effTargets)
		armedShow = true
	}
	wp.refreshActivePrefsUI()
	q, _ := wp.cfg.GetQuery(existing.ID)
	info := wp.buildMCPQueryInfo(q, wp.connectedDisplayKeyMap())
	info.AlreadyExisted = true
	info.ShowWhenReady = armedShow
	info.StatusNote = mcpQueryStatusNote(wantActive, armedShow, true)
	return info, nil
}

var mcpPreflightTimeout = 10 * time.Second

func resolutionFloorForMonitors(monitors []Monitor) (int, int) {
	resolutions := GetUniqueResolutions(monitors)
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

func namespaceCatalogImages(sp provider.CatalogSearchProvider, images []provider.Image) []provider.Image {
	if sp == nil || sp.Type() == provider.TypePersonal || len(images) == 0 {
		return images
	}
	prefix := sp.ID() + "_"
	for i := range images {
		if strings.TrimSpace(images[i].ID) != "" && !strings.HasPrefix(images[i].ID, prefix) {
			images[i].ID = prefix + images[i].ID
		}
	}
	return images
}

func (wp *Plugin) hasCompatiblePreflightCandidate(providerID string, images []provider.Image, targetMonitors []Monitor) bool {
	if len(images) == 0 {
		return false
	}
	if wp.imgProcessor == nil {
		return true
	}
	resolutions := GetUniqueResolutions(targetMonitors)
	if len(resolutions) == 0 {
		return true
	}
	for _, img := range images {
		if img.Width <= 0 || img.Height <= 0 {
			return true
		}
		for _, res := range resolutions {
			if err := wp.isCompatibleWithMonitor(providerID, img.Width, img.Height, res.Width, res.Height); err == nil {
				return true
			}
		}
	}
	return false
}

func (wp *Plugin) preflightMCPSearchQuery(sp provider.CatalogSearchProvider, parsedURL string, targetMonitors []Monitor) error {
	if wp.isProviderThrottled(sp) {
		return fmt.Errorf("%s is currently rate-limited or cooling down; query was not saved — try again shortly", wp.GetProviderTitle(sp.ID()))
	}

	probeURL := parsedURL
	minW, minH := resolutionFloorForMonitors(targetMonitors)
	if minW > 0 && minH > 0 {
		if rap, ok := sp.(provider.ResolutionAwareProvider); ok {
			probeURL = rap.WithResolution(probeURL, minW, minH)
		}
	}

	probeCtx, cancel := context.WithTimeout(context.Background(), mcpPreflightTimeout)
	defer cancel()

	if limiter := wp.getAPILimiter(sp); limiter != nil {
		if err := limiter.Wait(probeCtx); err != nil {
			return fmt.Errorf("failed to verify query on %s: %w (query was not saved)", wp.GetProviderTitle(sp.ID()), err)
		}
	}

	images, err := sp.FetchImages(probeCtx, probeURL, 1)
	if err != nil {
		wp.recordProviderError(sp, probeCtx, err)
		return fmt.Errorf("%s search check failed (%v); query was not saved", wp.GetProviderTitle(sp.ID()), err)
	}
	wp.recordProviderSuccess(sp)
	images = namespaceCatalogImages(sp, images)

	if len(images) == 0 {
		if minW > 0 && minH > 0 {
			return fmt.Errorf("%s returned 0 matching wallpapers at >= %dx%d; query was not saved — try 1-2 broader keywords or fewer exclusions", wp.GetProviderTitle(sp.ID()), minW, minH)
		}
		return fmt.Errorf("%s returned 0 matching wallpapers; query was not saved — try 1-2 broader keywords or fewer exclusions", wp.GetProviderTitle(sp.ID()))
	}

	if !wp.hasCompatiblePreflightCandidate(sp.ID(), images, targetMonitors) {
		return fmt.Errorf("%s returned %d results, but none fit your targeted display resolution/orientation; query was not saved — try broader keywords or a different style", wp.GetProviderTitle(sp.ID()), len(images))
	}

	return nil
}

const (
	maxOneShotProcessAttempts = 4
	mcpOneShotTimeout         = 30 * time.Second
)

func mergeMCPDisplays(single int, list []int) ([]int, error) {
	if single < 0 {
		return nil, fmt.Errorf("display must be >= 0 (got %d)", single)
	}
	if single == 0 {
		return list, nil
	}
	out := make([]int, 0, len(list)+1)
	out = append(out, single)
	out = append(out, list...)
	return out, nil
}

func groupMonitorsByOrientation(monitors []Monitor, explicitOrientation string) [][]Monitor {
	if len(monitors) <= 1 || strings.TrimSpace(explicitOrientation) != "" || InferMCPTargetOrientation(monitors) != "" {
		return [][]Monitor{monitors}
	}
	var wide, tall []Monitor
	for _, m := range monitors {
		if m.Rect.Dy() > m.Rect.Dx() {
			tall = append(tall, m)
		} else {
			wide = append(wide, m)
		}
	}
	var groups [][]Monitor
	if len(wide) > 0 {
		groups = append(groups, wide)
	}
	if len(tall) > 0 {
		groups = append(groups, tall)
	}
	return groups
}

func compileMCPSearchQuery(sp provider.CatalogSearchProvider, buildReq provider.QueryBuildRequest, exclude []string) (string, string, error) {
	if len(exclude) > 0 {
		ep := sp.(provider.ExclusionQueryProvider)
		return ep.BuildSearchQueryWithExclusions(buildReq, exclude)
	}
	return sp.BuildSearchQuery(buildReq)
}

func hasDerivativeForMonitor(processed provider.Image, m Monitor, smartFitOff bool) bool {
	if smartFitOff {
		return processed.DerivativePaths["primary"] != "" || processed.FilePath != ""
	}
	resKey := fmt.Sprintf("%dx%d", m.Rect.Dx(), m.Rect.Dy())
	return processed.DerivativePaths[resKey] != ""
}

func (wp *Plugin) fetchOneShotCandidates(ctx context.Context, sp provider.CatalogSearchProvider, parsedURL string, targetMonitors []Monitor) ([]provider.Image, error) {
	if wp.isProviderThrottled(sp) {
		return nil, fmt.Errorf("%s is currently rate-limited or cooling down — try again shortly", wp.GetProviderTitle(sp.ID()))
	}
	probeURL := parsedURL
	minW, minH := resolutionFloorForMonitors(targetMonitors)
	if minW > 0 && minH > 0 {
		if rap, ok := sp.(provider.ResolutionAwareProvider); ok {
			probeURL = rap.WithResolution(probeURL, minW, minH)
		}
	}
	if limiter := wp.getAPILimiter(sp); limiter != nil {
		if err := limiter.Wait(ctx); err != nil {
			return nil, fmt.Errorf("failed to search %s: %w", wp.GetProviderTitle(sp.ID()), err)
		}
	}
	images, err := sp.FetchImages(ctx, probeURL, 1)
	if err != nil {
		wp.recordProviderError(sp, ctx, err)
		return nil, fmt.Errorf("%s search failed (%v)", wp.GetProviderTitle(sp.ID()), err)
	}
	wp.recordProviderSuccess(sp)
	if len(images) == 0 {
		if minW > 0 && minH > 0 {
			return nil, fmt.Errorf("%s returned 0 matching wallpapers at >= %dx%d — try 1-2 broader keywords or fewer exclusions", wp.GetProviderTitle(sp.ID()), minW, minH)
		}
		return nil, fmt.Errorf("%s returned 0 matching wallpapers — try 1-2 broader keywords or fewer exclusions", wp.GetProviderTitle(sp.ID()))
	}
	return namespaceCatalogImages(sp, images), nil
}

func (wp *Plugin) persistOneShotImage(candID string, processed provider.Image) {
	if wp.store == nil {
		return
	}
	if existing, exists := wp.store.GetByID(candID); exists {
		if existing.SourceQueryID != "" && existing.SourceQueryID != EphemeralMCPQueryID {
			processed.SourceQueryID = existing.SourceQueryID
		}
		if existing.IsFavorited {
			processed.IsFavorited = true
		}
		if existing.Seen {
			processed.Seen = true
		}
		if rep, ok := wp.store.(interface{ replace(provider.Image) bool }); ok {
			rep.replace(processed)
			return
		}
	}
	wp.store.Add(processed)
}

func (wp *Plugin) applyOneShotCandidateToMonitor(ctx context.Context, sp provider.CatalogSearchProvider, m Monitor, images []provider.Image, usedIDs map[string]bool, smartFitOff bool) (bool, error) {
	var preferred, fallback []provider.Image
	for _, cand := range images {
		if cand.ID == "" {
			continue
		}
		if wp.cfg != nil && wp.cfg.InAvoidSet(cand.ID) {
			continue
		}
		if usedIDs[cand.ID] {
			continue
		}
		if wp.imgProcessor != nil && cand.Width > 0 && cand.Height > 0 {
			if err := wp.isCompatibleWithMonitor(sp.ID(), cand.Width, cand.Height, m.Rect.Dx(), m.Rect.Dy()); err != nil {
				continue
			}
		}
		if wp.isImageShownOnAnyMonitor(cand.ID) {
			fallback = append(fallback, cand)
		} else {
			preferred = append(preferred, cand)
		}
	}
	ordered := append(preferred, fallback...)
	if len(ordered) == 0 {
		return false, fmt.Errorf("%s returned %d results, but none fit Display %d (%dx%d)", wp.GetProviderTitle(sp.ID()), len(images), m.ID+1, m.Rect.Dx(), m.Rect.Dy())
	}

	wp.monMu.RLock()
	mc := wp.Monitors[m.ID]
	wp.monMu.RUnlock()
	if mc == nil {
		return false, fmt.Errorf("display %d controller unavailable", m.ID+1)
	}

	attempts := 0
	var lastErr error
	for _, cand := range ordered {
		if attempts >= maxOneShotProcessAttempts {
			break
		}
		attempts++
		if limiter := wp.getProcessLimiter(sp); limiter != nil {
			if err := limiter.Wait(ctx); err != nil {
				return false, err
			}
		}
		cand.Provider = sp.ID()
		cand.SourceQueryID = EphemeralMCPQueryID
		processed, err := wp.ProcessImageJob(ctx, DownloadJob{
			Ctx:      ctx,
			Image:    cand,
			Provider: sp,
		})
		if err != nil {
			lastErr = err
			continue
		}
		if !hasDerivativeForMonitor(processed, m, smartFitOff) {
			lastErr = fmt.Errorf("candidate %s is incompatible with Display %d (%dx%d)", cand.ID, m.ID+1, m.Rect.Dx(), m.Rect.Dy())
			continue
		}
		processed.Provider = sp.ID()
		if processed.SourceQueryID == "" {
			processed.SourceQueryID = EphemeralMCPQueryID
		}
		wp.persistOneShotImage(processed.ID, processed)
		if mc.RequestShowImageNow(ctx, processed.ID) {
			usedIDs[processed.ID] = true
			return true, nil
		}
		lastErr = fmt.Errorf("display %d failed to apply %s", m.ID+1, processed.ID)
	}
	if lastErr != nil {
		return false, fmt.Errorf("failed to display a matching wallpaper on Display %d: %w", m.ID+1, lastErr)
	}
	return false, fmt.Errorf("no matching wallpaper could be applied on Display %d", m.ID+1)
}

// ShowWallpaperNow fetches and immediately displays one matching wallpaper on the targeted
// display(s) via MonitorController.ShowImageChan without modifying Config.Queries.
func (wp *Plugin) ShowWallpaperNow(ctx context.Context, in api.MCPShowWallpaperRequest) (api.MCPShowWallpaperResult, error) {
	if !wp.IsMCPAllowed() {
		return api.MCPShowWallpaperResult{}, ErrEditionLimit
	}
	if wp.IsFocusModeActive() {
		return api.MCPShowWallpaperResult{}, fmt.Errorf("Focus Mode is active; exit Focus Mode before changing wallpapers")
	}

	exclude := normalizeMCPExclusions(in.Exclude)
	style, err := provider.NormalizeQueryStyle(in.Style)
	if err != nil {
		return api.MCPShowWallpaperResult{}, err
	}
	buildReq := provider.QueryBuildRequest{
		Query:         in.Query,
		Style:         style,
		Orientation:   in.Orientation,
		Sorting:       in.Sorting,
		TopRange:      in.TopRange,
		IncludeAnime:  in.IncludeAnime,
		AllowAIArt:    in.AllowAIArt,
		WikimediaMode: in.WikimediaMode,
	}

	route, err := wp.routeCatalogSearch("show_wallpaper_now", in.Provider, buildReq, exclude, wp.registeredCatalogSearchProviders())
	if err != nil {
		return api.MCPShowWallpaperResult{}, err
	}
	candidates := route.ranked

	mergedDisplays, err := mergeMCPDisplays(in.Display, in.Displays)
	if err != nil {
		return api.MCPShowWallpaperResult{}, err
	}
	targetKeys, err := wp.resolveMCPDisplayTargets(mergedDisplays)
	if err != nil {
		return api.MCPShowWallpaperResult{}, err
	}
	targetedMonitors := wp.targetedMonitorsForKeys(targetKeys)
	if len(targetedMonitors) == 0 {
		return api.MCPShowWallpaperResult{}, fmt.Errorf("no displays connected")
	}

	if ctx == nil {
		ctx = context.Background()
	}
	runCtx, cancel := context.WithTimeout(ctx, mcpOneShotTimeout)
	defer cancel()

	lowerQ := strings.ToLower(strings.TrimSpace(buildReq.Query))
	isHTTP := strings.HasPrefix(lowerQ, "http://") || strings.HasPrefix(lowerQ, "https://")
	smartFitOff := wp.cfg != nil && wp.cfg.GetSmartFitMode() == SmartFitOff
	groups := groupMonitorsByOrientation(targetedMonitors, buildReq.Orientation)

	tryProvider := func(sp provider.CatalogSearchProvider) (map[int]bool, error) {
		usedIDs := make(map[string]bool, len(targetedMonitors))
		targetNums := make(map[int]bool, len(targetedMonitors))
		for _, group := range groups {
			groupReq := buildReq
			if strings.TrimSpace(groupReq.Orientation) == "" && !isHTTP {
				groupReq.Orientation = InferMCPTargetOrientation(group)
			}
			parsedURL, _, compileErr := compileMCPSearchQuery(sp, groupReq, exclude)
			if compileErr != nil {
				return nil, compileErr
			}
			images, fetchErr := wp.fetchOneShotCandidates(runCtx, sp, parsedURL, group)
			if fetchErr != nil {
				return nil, fetchErr
			}
			for _, m := range group {
				if _, applyErr := wp.applyOneShotCandidateToMonitor(runCtx, sp, m, images, usedIDs, smartFitOff); applyErr != nil {
					return nil, applyErr
				}
				targetNums[m.ID+1] = true
			}
		}
		return targetNums, nil
	}

	var chosen provider.CatalogSearchProvider
	var targetNums map[int]bool
	var firstErr error
	var throttleErr error
	probes := 0
	for _, sp := range candidates {
		if len(candidates) > 1 && wp.isProviderThrottled(sp) {
			if throttleErr == nil {
				throttleErr = fmt.Errorf("%s is currently rate-limited or cooling down — try again shortly", wp.GetProviderTitle(sp.ID()))
			}
			continue
		}
		if len(candidates) > 1 && probes >= maxAutoSearchProbes {
			break
		}
		probes++
		nums, tryErr := tryProvider(sp)
		if tryErr == nil {
			chosen = sp
			targetNums = nums
			break
		}
		if firstErr == nil {
			firstErr = tryErr
		}
	}
	if chosen == nil {
		if firstErr != nil {
			return api.MCPShowWallpaperResult{}, firstErr
		}
		return api.MCPShowWallpaperResult{}, throttleErr
	}

	snap := wp.GetMCPState()
	updated := make([]api.MCPMonitorStatus, 0, len(targetNums))
	for _, d := range snap.Displays {
		if targetNums[d.DisplayNumber] {
			updated = append(updated, d)
		}
	}

	return api.MCPShowWallpaperResult{
		Provider:      chosen.ID(),
		ProviderTitle: wp.GetProviderTitle(chosen.ID()),
		QuerySaved:    false,
		Displays:      updated,
		StatusNote:    "Displayed one-shot wallpaper immediately without adding a permanent query to your rotation. Note: this wallpaper is temporary and will be replaced on the next rotation — tell the user they can favorite it right now to save it permanently to Favorites.",
	}, nil
}

// AddWallpaperQuery routes, compiles, and persists a user query through provider.SearchQueryProvider
// and provider.ExclusionQueryProvider capability interfaces, or curates a multi-museum LocalFolder
// collection when targeting classic_art / open-access museums.
func (wp *Plugin) AddWallpaperQuery(in api.MCPAddQueryRequest) (api.MCPQueryInfo, error) {
	if !wp.IsMCPAllowed() {
		return api.MCPQueryInfo{}, ErrEditionLimit
	}
	exclude := normalizeMCPExclusions(in.Exclude)
	style, err := provider.NormalizeQueryStyle(in.Style)
	if err != nil {
		return api.MCPQueryInfo{}, err
	}

	targetKeys, err := wp.resolveMCPDisplayTargets(in.Displays)
	if err != nil {
		return api.MCPQueryInfo{}, err
	}
	wantActive := in.Active == nil || *in.Active

	buildReq := provider.QueryBuildRequest{
		Query:         in.Query,
		Style:         style,
		Orientation:   in.Orientation,
		Description:   in.Description,
		Sorting:       in.Sorting,
		TopRange:      in.TopRange,
		IncludeAnime:  in.IncludeAnime,
		AllowAIArt:    in.AllowAIArt,
		WikimediaMode: in.WikimediaMode,
	}

	route, err := wp.routeCatalogSearch("add_wallpaper_query", in.Provider, buildReq, exclude, wp.registeredCatalogSearchProviders())
	if err != nil {
		return api.MCPQueryInfo{}, err
	}

	var catalogOnly []provider.CatalogSearchProvider
	for _, cand := range route.ranked {
		if _, isPersisted := cand.(provider.SearchQueryProvider); !isPersisted {
			catalogOnly = append(catalogOnly, cand)
		}
	}

	if len(catalogOnly) > 0 && (route.isExplicitOrURL || strings.TrimSpace(in.WikimediaMode) == "") {
		packQuery, alreadyExisted, packErr := wp.curateArtCollectionWithProviders(ArtPackRequest{
			Provider:          in.Provider,
			Query:             in.Query,
			Description:       in.Description,
			BadgeSuffix:       "(AI Added)",
			TargetMonitorKeys: targetKeys,
			TargetMonitorsSet: in.Displays != nil,
			WantActive:        wantActive,
			ShowWhenReady:     in.ShowWhenReady,
		}, catalogOnly, route.isExplicitOrURL)
		if packErr == nil {
			info := wp.buildMCPQueryInfo(packQuery, wp.connectedDisplayKeyMap())
			info.AlreadyExisted = alreadyExisted
			info.ShowWhenReady = in.ShowWhenReady && wantActive && !wp.IsFocusModeActive()
			info.StatusNote = mcpQueryStatusNote(wantActive, info.ShowWhenReady, alreadyExisted)
			return info, nil
		}
		if route.isExplicitOrURL || !errors.Is(packErr, errNoMuseumArtMatches) {
			return api.MCPQueryInfo{}, packErr
		}
	}

	persistedRoute, err := wp.routeCatalogSearch("add_wallpaper_query", in.Provider, buildReq, exclude, wp.registeredSearchCatalogPool())
	if err != nil {
		return api.MCPQueryInfo{}, err
	}
	sp := persistedRoute.ranked[0]
	providerID := sp.ID()

	lowerQ := strings.ToLower(strings.TrimSpace(in.Query))
	isHTTP := strings.HasPrefix(lowerQ, "http://") || strings.HasPrefix(lowerQ, "https://")
	targetedMonitors := wp.targetedMonitorsForKeys(targetKeys)

	if strings.TrimSpace(buildReq.Orientation) == "" && !isHTTP {
		buildReq.Orientation = InferMCPTargetOrientation(targetedMonitors)
	}

	parsedURL, desc, err := compileMCPSearchQuery(sp, buildReq, exclude)
	if err != nil {
		return api.MCPQueryInfo{}, err
	}

	candidateID := GenerateQueryID(providerID + ":" + parsedURL)
	if existing, exists := wp.cfg.GetQuery(candidateID); exists {
		return wp.upsertExistingMCPQuery(existing, in, targetKeys, wantActive)
	}

	if wantActive {
		if err := wp.preflightMCPSearchQuery(sp, parsedURL, targetedMonitors); err != nil {
			return api.MCPQueryInfo{}, err
		}
	}

	// When pinning an active query to specific displays, add inactive first so TargetMonitors
	// is persisted before EnableImageQuery triggers onQueryEnabled fetch.
	id, err := wp.cfg.AddProviderQuery(desc, parsedURL, providerID, wantActive && len(targetKeys) == 0, false)
	if err != nil {
		return api.MCPQueryInfo{}, err
	}
	if len(targetKeys) > 0 {
		if err := wp.cfg.SetQueryTargetMonitors(id, targetKeys); err != nil {
			return api.MCPQueryInfo{}, errors.Join(err, wp.cfg.RemoveImageQuery(id))
		}
		if wantActive {
			if err := wp.cfg.EnableImageQuery(id); err != nil {
				return api.MCPQueryInfo{}, errors.Join(err, wp.cfg.RemoveImageQuery(id))
			}
		}
	}

	armedShow := false
	if in.ShowWhenReady && wantActive && !wp.IsFocusModeActive() {
		wp.requestShowQueryWhenReady(id, targetKeys)
		armedShow = true
	}

	wp.refreshActivePrefsUI()
	q, _ := wp.cfg.GetQuery(id)
	info := wp.buildMCPQueryInfo(q, wp.connectedDisplayKeyMap())
	info.ShowWhenReady = armedShow
	info.StatusNote = mcpQueryStatusNote(wantActive, armedShow, false)
	return info, nil
}

// ManageWallpaperQuery enables, disables, pins to displays, or removes an existing query by ID.
func (wp *Plugin) ManageWallpaperQuery(in api.MCPManageQueryRequest) (string, *api.MCPQueryInfo, error) {
	if !wp.IsMCPAllowed() {
		return "", nil, ErrEditionLimit
	}
	id := strings.TrimSpace(in.QueryID)
	q, ok := wp.cfg.GetQuery(id)
	if !ok {
		return "", nil, fmt.Errorf("query %q not found", id)
	}

	action := strings.ToLower(strings.TrimSpace(in.Action))
	var summary string
	switch action {
	case "enable":
		if err := wp.cfg.EnableImageQuery(q.ID); err != nil {
			return "", nil, err
		}
		summary = fmt.Sprintf("Enabled %s query %q.", q.Provider, q.Description)
	case "disable":
		if err := wp.cfg.DisableImageQuery(q.ID); err != nil {
			return "", nil, err
		}
		summary = fmt.Sprintf("Disabled %s query %q.", q.Provider, q.Description)
	case "set_displays":
		keys, err := wp.resolveMCPDisplayTargets(in.Displays)
		if err != nil {
			return "", nil, err
		}
		if err := wp.cfg.SetQueryTargetMonitors(q.ID, keys); err != nil {
			return "", nil, err
		}
		if q.Active {
			wp.starvationReset.Store(true)
			go wp.FetchQueryByID(q.ID)
		}
		if len(keys) == 0 {
			summary = fmt.Sprintf("Updated %s query %q to target All Displays.", q.Provider, q.Description)
		} else {
			parts := make([]string, 0, len(in.Displays))
			keyToDisplay := wp.connectedDisplayKeyMap()
			for _, k := range keys {
				if num, ok := keyToDisplay[k]; ok {
					parts = append(parts, fmt.Sprintf("Display %d", num))
				}
			}
			sort.Strings(parts)
			summary = fmt.Sprintf("Pinned %s query %q to %s.", q.Provider, q.Description, strings.Join(parts, ", "))
		}
	case "remove":
		prov := wp.providers[q.Provider]
		if q.Managed || prov == nil || !prov.SupportsUserQueries() {
			return "", nil, fmt.Errorf("query %q (%s) is a built-in or managed collection and cannot be deleted; use action=\"disable\" instead", q.Description, q.Provider)
		}
		if err := wp.cfg.RemoveImageQuery(q.ID); err != nil {
			return "", nil, err
		}
		wp.refreshActivePrefsUI()
		return fmt.Sprintf("Removed %s query %q.", q.Provider, q.Description), nil, nil
	default:
		return "", nil, fmt.Errorf("unsupported action %q (valid: enable, disable, set_displays, remove)", in.Action)
	}

	wp.refreshActivePrefsUI()
	updatedQ, _ := wp.cfg.GetQuery(q.ID)
	info := wp.buildMCPQueryInfo(updatedQ, wp.connectedDisplayKeyMap())
	return summary, &info, nil
}

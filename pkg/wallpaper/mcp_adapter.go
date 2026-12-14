package wallpaper

import (
	"fmt"
	"sort"
	"strings"

	"github.com/dixieflatline76/Spice/v3/pkg/api"
	"github.com/dixieflatline76/Spice/v3/pkg/provider"
)

// IsMCPAllowed reports whether the built-in loopback MCP server is enabled in this edition.
func (wp *Plugin) IsMCPAllowed() bool {
	return wp.editionPolicy().IsMCPAllowed()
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
		img := mc.State.CurrentImage
		resKey := fmt.Sprintf("%dx%d", mon.Rect.Dx(), mon.Rect.Dy())
		opts := img.GetTuning(resKey)
		autoFramed := img.ProcessingFlags["VirtualFramed:"+resKey]
		paused := mc.State.Paused
		focus := mc.State.FocusMode
		mc.mu.RUnlock()

		framed := opts.FrameOverride == provider.FrameOverrideForceOn ||
			(opts.FrameOverride == provider.FrameOverrideInherit && autoFramed)

		provTitle := img.Provider
		if img.Provider != "" {
			provTitle = wp.GetProviderTitle(img.Provider)
		}

		anchorStr := ""
		if img.ID != "" {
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
			WallpaperID:   img.ID,
			Provider:      provTitle,
			Title:         img.Title,
			Attribution:   img.Attribution,
			ViewURL:       img.ViewURL,
			Favorited:     img.IsFavorited || img.Provider == "Favorites",
			VirtualFramed: framed,
			CropAnchor:    anchorStr,
		})
	}
	wp.monMu.RUnlock()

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

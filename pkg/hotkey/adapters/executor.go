package adapters

import (
	"context"
	"image"

	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/native"
	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/dixieflatline76/Spice/v3/pkg/wallpaper"
)

// WallpaperEngine is the narrow domain interface implemented by *wallpaper.Plugin.
type WallpaperEngine interface {
	SnapshotHUDMonitors() []wallpaper.HUDMonitorSnapshot
	IsFocusModeActive() bool
	IsFocusModeAllowed() bool
	IsAskChilliAllowed() bool
	ShouldShowQuickBarLabels() bool
	RecordQuickBarAction()
	QuickBarLabels() (zones [4]string, allHint string, spaceLabel string)
	IsFrameToggleShortcutAllowed() bool
	IsTuningBusy() bool
	ProcessingStatusText() string
	SetNextWallpaper(monitorID int, forceImmediate bool)
	SetPreviousWallpaper(monitorID int, forceImmediate bool)
	TriggerFavorite(monitorID int)
	DeleteCurrentImage(monitorID int)
	TogglePauseMonitorAction(monitorID int)
	TriggerShuffle(monitorID int)
	ViewCurrentImageOnWeb(monitorID int)
	DispatchToggleVirtualFrame(monitorID int)
	ToggleVirtualFrameAndWait(ctx context.Context, monitorID int) bool
	SetCropAnchor(monitorID int, anchor provider.CropAnchor)
	SetCropAnchorAndWait(ctx context.Context, monitorID int, anchor provider.CropAnchor) bool
	EvictTuningCaches()
	SyncMonitors(force bool)
	ToggleFocusMode() error
	TriggerOpenSettings()
	TriggerAskChilli(defaultMonitorID int, spawnBounds image.Rectangle)
}

// ThemeReader is an optional capability implemented by outer-ring UI managers to report Dark/Light theme
// without introducing any Fyne imports into pkg/hotkey/core/*.
type ThemeReader interface {
	IsDarkTheme() bool
}

// WallpaperExecutor adapts *wallpaper.Plugin onto native.WallpaperPort.
type WallpaperExecutor struct {
	engine      WallpaperEngine
	isDarkTheme func() bool
}

// NewWallpaperExecutor constructs a WallpaperExecutor with an optional ThemeReader.
func NewWallpaperExecutor(engine WallpaperEngine, theme ThemeReader) *WallpaperExecutor {
	darkFn := func() bool { return true }
	if theme != nil {
		darkFn = theme.IsDarkTheme
	}
	return &WallpaperExecutor{
		engine:      engine,
		isDarkTheme: darkFn,
	}
}

func (e *WallpaperExecutor) SnapshotHUDMonitors() []native.MonitorSnapshot {
	if e.engine == nil {
		return nil
	}
	raw := e.engine.SnapshotHUDMonitors()
	out := make([]native.MonitorSnapshot, len(raw))
	for i, m := range raw {
		out[i] = native.MonitorSnapshot{
			ID:           m.ID,
			Name:         m.Name,
			Primary:      m.Primary,
			Bounds:       m.Bounds,
			ImageID:      m.ImageID,
			Paused:       m.Paused,
			Favorited:    m.Favorited,
			ActiveAnchor: int(m.ActiveAnchor),
			FrameActive:  m.FrameActive,
			LockFrame:    m.LockFrame,
		}
	}
	return out
}

func (e *WallpaperExecutor) IsDarkTheme() bool {
	if e.isDarkTheme == nil {
		return true
	}
	return e.isDarkTheme()
}

func (e *WallpaperExecutor) IsFocusModeActive() bool {
	return e.engine != nil && e.engine.IsFocusModeActive()
}

func (e *WallpaperExecutor) IsFocusModeAllowed() bool {
	return e.engine != nil && e.engine.IsFocusModeAllowed()
}

func (e *WallpaperExecutor) IsAskChilliAllowed() bool {
	return e.engine != nil && e.engine.IsAskChilliAllowed()
}

func (e *WallpaperExecutor) ShouldShowQuickBarLabels() bool {
	if e.engine == nil {
		return true
	}
	return e.engine.ShouldShowQuickBarLabels()
}

func (e *WallpaperExecutor) RecordQuickBarAction() {
	if e.engine != nil {
		e.engine.RecordQuickBarAction()
	}
}

func (e *WallpaperExecutor) QuickBarLabels() ([4]string, string, string) {
	if e.engine != nil {
		return e.engine.QuickBarLabels()
	}
	return [4]string{"SCREENS", "CROP", "CYCLE / RATE", "MODES"}, "Press Tab or 1–2 for crop & frame", "Space"
}

func (e *WallpaperExecutor) IsFrameToggleAllowed() bool {
	return e.engine != nil && e.engine.IsFrameToggleShortcutAllowed()
}

func (e *WallpaperExecutor) IsTuningBusy() bool {
	return e.engine != nil && e.engine.IsTuningBusy()
}

func (e *WallpaperExecutor) ProcessingStatusText() string {
	if e.engine != nil {
		if txt := e.engine.ProcessingStatusText(); txt != "" {
			return txt
		}
	}
	return "Processing, please wait..."
}

func (e *WallpaperExecutor) SetNextWallpaper(monitorID int) {
	if e.engine != nil {
		e.engine.SetNextWallpaper(monitorID, true)
	}
}

func (e *WallpaperExecutor) SetPreviousWallpaper(monitorID int) {
	if e.engine != nil {
		e.engine.SetPreviousWallpaper(monitorID, true)
	}
}

func (e *WallpaperExecutor) TriggerFavorite(monitorID int) {
	if e.engine != nil {
		e.engine.TriggerFavorite(monitorID)
	}
}

func (e *WallpaperExecutor) DeleteCurrentImage(monitorID int) {
	if e.engine != nil {
		e.engine.DeleteCurrentImage(monitorID)
	}
}

func (e *WallpaperExecutor) TogglePauseMonitor(monitorID int) {
	if e.engine != nil {
		e.engine.TogglePauseMonitorAction(monitorID)
	}
}

func (e *WallpaperExecutor) TriggerShuffle(monitorID int) {
	if e.engine != nil {
		e.engine.TriggerShuffle(monitorID)
	}
}

func (e *WallpaperExecutor) ViewCurrentImageOnWeb(monitorID int) {
	if e.engine != nil {
		e.engine.ViewCurrentImageOnWeb(monitorID)
	}
}

func (e *WallpaperExecutor) DispatchToggleVirtualFrame(monitorID int) {
	if e.engine != nil {
		e.engine.DispatchToggleVirtualFrame(monitorID)
	}
}

func (e *WallpaperExecutor) ToggleVirtualFrameAndWait(monitorID int) bool {
	if e.engine == nil {
		return false
	}
	return e.engine.ToggleVirtualFrameAndWait(context.Background(), monitorID)
}

func (e *WallpaperExecutor) SetCropAnchor(monitorID int, anchor int) {
	if e.engine != nil {
		e.engine.SetCropAnchor(monitorID, provider.CropAnchor(anchor))
	}
}

func (e *WallpaperExecutor) SetCropAnchorAndWait(monitorID int, anchor int) bool {
	if e.engine == nil {
		return false
	}
	return e.engine.SetCropAnchorAndWait(context.Background(), monitorID, provider.CropAnchor(anchor))
}

func (e *WallpaperExecutor) EvictTuningCaches() {
	if e.engine != nil {
		e.engine.EvictTuningCaches()
	}
}

func (e *WallpaperExecutor) SyncMonitors() {
	if e.engine != nil {
		e.engine.SyncMonitors(true)
	}
}

func (e *WallpaperExecutor) ToggleFocusMode() {
	if e.engine != nil {
		_ = e.engine.ToggleFocusMode()
	}
}

func (e *WallpaperExecutor) OpenSettings() {
	if e.engine != nil {
		e.engine.TriggerOpenSettings()
	}
}

func (e *WallpaperExecutor) TriggerAskChilli(monitorID int, spawnBounds image.Rectangle) {
	if e.engine != nil {
		e.engine.TriggerAskChilli(monitorID, spawnBounds)
	}
}

package adapters

import (
	"context"
	"image"
	"testing"

	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/dixieflatline76/Spice/v3/pkg/wallpaper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type spyEngine struct {
	snaps            []wallpaper.HUDMonitorSnapshot
	focusActive      bool
	focusAllowed     bool
	askChilliAllowed bool
	showLabels       bool
	quickBarActions  int
	frameAllowed     bool
	tuningBusy       bool
	statusText       string
	calls            []string
	lastAnchor       provider.CropAnchor
	lastID           int
}

func (s *spyEngine) SnapshotHUDMonitors() []wallpaper.HUDMonitorSnapshot { return s.snaps }
func (s *spyEngine) IsFocusModeActive() bool                             { return s.focusActive }
func (s *spyEngine) IsFocusModeAllowed() bool                            { return s.focusAllowed }
func (s *spyEngine) IsAskChilliAllowed() bool                            { return s.askChilliAllowed }
func (s *spyEngine) ShouldShowQuickBarLabels() bool                      { return s.showLabels }
func (s *spyEngine) RecordQuickBarAction()                               { s.quickBarActions++ }
func (s *spyEngine) QuickBarLabels() ([4]string, string, string) {
	return [4]string{"MONITORE", "ZUSCHNITT", "WECHSEL", "MODI"}, "Tab oder 1–2", "Leertaste"
}
func (s *spyEngine) IsFrameToggleShortcutAllowed() bool { return s.frameAllowed }
func (s *spyEngine) IsTuningBusy() bool                 { return s.tuningBusy }
func (s *spyEngine) ProcessingStatusText() string       { return s.statusText }
func (s *spyEngine) SetNextWallpaper(id int, force bool) {
	s.lastID = id
	s.calls = append(s.calls, "next")
}
func (s *spyEngine) SetPreviousWallpaper(id int, force bool) {
	s.lastID = id
	s.calls = append(s.calls, "prev")
}
func (s *spyEngine) TriggerFavorite(id int) { s.lastID = id; s.calls = append(s.calls, "fav") }
func (s *spyEngine) DeleteCurrentImage(id int) {
	s.lastID = id
	s.calls = append(s.calls, "block")
}
func (s *spyEngine) TogglePauseMonitorAction(id int) {
	s.lastID = id
	s.calls = append(s.calls, "pause")
}
func (s *spyEngine) TriggerShuffle(id int) { s.lastID = id; s.calls = append(s.calls, "shuffle") }
func (s *spyEngine) ViewCurrentImageOnWeb(id int) {
	s.lastID = id
	s.calls = append(s.calls, "info")
}
func (s *spyEngine) DispatchToggleVirtualFrame(id int) {
	s.lastID = id
	s.calls = append(s.calls, "frame")
}
func (s *spyEngine) ToggleVirtualFrameAndWait(_ context.Context, id int) bool {
	s.lastID = id
	s.calls = append(s.calls, "frame_wait")
	return true
}
func (s *spyEngine) SetCropAnchor(id int, a provider.CropAnchor) {
	s.lastID = id
	s.lastAnchor = a
	s.calls = append(s.calls, "anchor")
}
func (s *spyEngine) SetCropAnchorAndWait(_ context.Context, id int, a provider.CropAnchor) bool {
	s.lastID = id
	s.lastAnchor = a
	s.calls = append(s.calls, "anchor_wait")
	return true
}
func (s *spyEngine) EvictTuningCaches()      { s.calls = append(s.calls, "evict") }
func (s *spyEngine) SyncMonitors(force bool) { s.calls = append(s.calls, "sync") }
func (s *spyEngine) ToggleFocusMode() error  { s.calls = append(s.calls, "focus"); return nil }
func (s *spyEngine) TriggerOpenSettings()    { s.calls = append(s.calls, "settings") }
func (s *spyEngine) TriggerAskChilli(id int, _ image.Rectangle) {
	s.lastID = id
	s.calls = append(s.calls, "ask_chilli")
}

type fixedTheme bool

func (f fixedTheme) IsDarkTheme() bool { return bool(f) }

func TestWallpaperExecutor_AllMethodsAndTheme(t *testing.T) {
	eng := &spyEngine{
		focusAllowed:     true,
		askChilliAllowed: true,
		showLabels:       true,
		frameAllowed:     true,
		tuningBusy:       true,
		statusText:       "Wird verarbeitet, bitte warten...",
		snaps: []wallpaper.HUDMonitorSnapshot{
			{ID: 0, Name: "Main", Primary: true, Bounds: image.Rect(0, 0, 1920, 1080), ImageID: "img_42", ActiveAnchor: provider.AnchorTopLeft, FrameActive: true},
		},
	}

	exec := NewWallpaperExecutor(eng, fixedTheme(false))
	assert.False(t, exec.IsDarkTheme())
	assert.False(t, exec.IsFocusModeActive())
	assert.True(t, exec.IsFocusModeAllowed())
	assert.True(t, exec.IsAskChilliAllowed())
	assert.True(t, exec.ShouldShowQuickBarLabels())
	exec.RecordQuickBarAction()
	assert.Equal(t, 1, eng.quickBarActions)
	z, h, sp := exec.QuickBarLabels()
	assert.Equal(t, "MONITORE", z[0])
	assert.Equal(t, "Tab oder 1–2", h)
	assert.Equal(t, "Leertaste", sp)
	assert.True(t, exec.IsFrameToggleAllowed())
	assert.True(t, exec.IsTuningBusy())
	assert.Equal(t, "Wird verarbeitet, bitte warten...", exec.ProcessingStatusText())
	eng.statusText = ""
	assert.Equal(t, "Processing, please wait...", exec.ProcessingStatusText())

	snaps := exec.SnapshotHUDMonitors()
	require.Len(t, snaps, 1)
	assert.Equal(t, "img_42", snaps[0].ImageID)
	assert.Equal(t, int(provider.AnchorTopLeft), snaps[0].ActiveAnchor)
	assert.True(t, snaps[0].FrameActive)

	exec.SetNextWallpaper(0)
	exec.SetPreviousWallpaper(1)
	exec.TriggerFavorite(-1)
	exec.DeleteCurrentImage(0)
	exec.TogglePauseMonitor(1)
	exec.TriggerShuffle(-1)
	exec.ViewCurrentImageOnWeb(0)
	exec.DispatchToggleVirtualFrame(0)
	assert.True(t, exec.ToggleVirtualFrameAndWait(0))
	exec.SetCropAnchor(0, int(provider.AnchorBottomRight))
	assert.True(t, exec.SetCropAnchorAndWait(0, int(provider.AnchorTopCenter)))
	exec.EvictTuningCaches()
	exec.SyncMonitors()
	exec.ToggleFocusMode()
	exec.OpenSettings()
	exec.TriggerAskChilli(1, image.Rect(0, 0, 1920, 1080))

	assert.Equal(t, provider.AnchorTopCenter, eng.lastAnchor)
	assert.Equal(t, []string{"next", "prev", "fav", "block", "pause", "shuffle", "info", "frame", "frame_wait", "anchor", "anchor_wait", "evict", "sync", "focus", "settings", "ask_chilli"}, eng.calls)

	// Nil engine & nil theme & zero-struct safe defaults
	assert.True(t, (&WallpaperExecutor{}).IsDarkTheme())
	nilExec := NewWallpaperExecutor(nil, nil)
	assert.True(t, nilExec.IsDarkTheme())
	assert.Nil(t, nilExec.SnapshotHUDMonitors())
	assert.False(t, nilExec.IsFocusModeActive())
	assert.False(t, nilExec.IsFocusModeAllowed())
	assert.False(t, nilExec.IsAskChilliAllowed())
	assert.True(t, nilExec.ShouldShowQuickBarLabels())
	nilExec.RecordQuickBarAction()
	nz, nh, nsp := nilExec.QuickBarLabels()
	assert.Equal(t, "SCREENS", nz[0])
	assert.NotEmpty(t, nh)
	assert.Equal(t, "Space", nsp)
	assert.False(t, nilExec.IsFrameToggleAllowed())
	assert.False(t, nilExec.IsTuningBusy())
	assert.Equal(t, "Processing, please wait...", nilExec.ProcessingStatusText())
	assert.False(t, nilExec.ToggleVirtualFrameAndWait(0))
	assert.False(t, nilExec.SetCropAnchorAndWait(0, 200))
	nilExec.SetNextWallpaper(0)
	nilExec.SetPreviousWallpaper(0)
	nilExec.TriggerFavorite(0)
	nilExec.DeleteCurrentImage(0)
	nilExec.TogglePauseMonitor(0)
	nilExec.TriggerShuffle(0)
	nilExec.ViewCurrentImageOnWeb(0)
	nilExec.DispatchToggleVirtualFrame(0)
	nilExec.SetCropAnchor(0, 200)
	nilExec.EvictTuningCaches()
	nilExec.SyncMonitors()
	nilExec.ToggleFocusMode()
	nilExec.OpenSettings()
	nilExec.TriggerAskChilli(0, image.Rectangle{})
}

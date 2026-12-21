package adapters

import (
	"image"
	"testing"

	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/dixieflatline76/Spice/v3/pkg/wallpaper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type spyEngine struct {
	snaps        []wallpaper.HUDMonitorSnapshot
	focusActive  bool
	focusAllowed bool
	frameAllowed bool
	calls        []string
	lastAnchor   provider.CropAnchor
	lastID       int
}

func (s *spyEngine) SnapshotHUDMonitors() []wallpaper.HUDMonitorSnapshot { return s.snaps }
func (s *spyEngine) IsFocusModeActive() bool                             { return s.focusActive }
func (s *spyEngine) IsFocusModeAllowed() bool                            { return s.focusAllowed }
func (s *spyEngine) IsFrameToggleShortcutAllowed() bool                  { return s.frameAllowed }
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
func (s *spyEngine) SetCropAnchor(id int, a provider.CropAnchor) {
	s.lastID = id
	s.lastAnchor = a
	s.calls = append(s.calls, "anchor")
}
func (s *spyEngine) EvictTuningCaches()      { s.calls = append(s.calls, "evict") }
func (s *spyEngine) SyncMonitors(force bool) { s.calls = append(s.calls, "sync") }
func (s *spyEngine) ToggleFocusMode() error  { s.calls = append(s.calls, "focus"); return nil }
func (s *spyEngine) TriggerOpenSettings()    { s.calls = append(s.calls, "settings") }

type fixedTheme bool

func (f fixedTheme) IsDarkTheme() bool { return bool(f) }

func TestWallpaperExecutor_AllMethodsAndTheme(t *testing.T) {
	eng := &spyEngine{
		focusAllowed: true,
		frameAllowed: true,
		snaps: []wallpaper.HUDMonitorSnapshot{
			{ID: 0, Name: "Main", Primary: true, Bounds: image.Rect(0, 0, 1920, 1080), ActiveAnchor: provider.AnchorTopLeft, FrameActive: true},
		},
	}

	exec := NewWallpaperExecutor(eng, fixedTheme(false))
	assert.False(t, exec.IsDarkTheme())
	assert.False(t, exec.IsFocusModeActive())
	assert.True(t, exec.IsFocusModeAllowed())
	assert.True(t, exec.IsFrameToggleAllowed())

	snaps := exec.SnapshotHUDMonitors()
	require.Len(t, snaps, 1)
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
	exec.SetCropAnchor(0, int(provider.AnchorBottomRight))
	exec.EvictTuningCaches()
	exec.SyncMonitors()
	exec.ToggleFocusMode()
	exec.OpenSettings()

	assert.Equal(t, provider.AnchorBottomRight, eng.lastAnchor)
	assert.Equal(t, []string{"next", "prev", "fav", "block", "pause", "shuffle", "info", "frame", "anchor", "evict", "sync", "focus", "settings"}, eng.calls)

	// Nil engine & nil theme & zero-struct safe defaults
	assert.True(t, (&WallpaperExecutor{}).IsDarkTheme())
	nilExec := NewWallpaperExecutor(nil, nil)
	assert.True(t, nilExec.IsDarkTheme())
	assert.Nil(t, nilExec.SnapshotHUDMonitors())
	assert.False(t, nilExec.IsFocusModeActive())
	assert.False(t, nilExec.IsFocusModeAllowed())
	assert.False(t, nilExec.IsFrameToggleAllowed())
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
}

package wallpaper

import (
	"context"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dixieflatline76/Spice/v2/pkg/provider"
	"github.com/dixieflatline76/Spice/v2/util"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSetNextWallpaper_ForceImmediateDispatchesManualCmdNext(t *testing.T) {
	cfg := GetConfig(NewMockPreferences())
	mc0 := &MonitorController{ID: 0, Commands: make(chan Command, 10), State: &MonitorState{Paused: true}}
	mc1 := &MonitorController{ID: 1, Commands: make(chan Command, 10), State: &MonitorState{Paused: true}}

	gateFlag := util.NewSafeBool()
	gateFlag.Set(true)
	wp := &Plugin{
		cfg:            cfg,
		Monitors:       map[int]*MonitorController{0: mc0, 1: mc1},
		resetTimerCh:   make(chan struct{}, 1),
		gateSuppressed: gateFlag,
	}

	// Manual Global Next (Ctrl+Alt+Right or All Displays -> Next Wallpaper) sets forceImmediate=true
	// and MUST dispatch CmdNext (manual) rather than CmdNextAuto so paused/suppressed monitors advance.
	wp.SetNextWallpaper(-1, true)

	select {
	case cmd := <-mc0.Commands:
		assert.Equal(t, CmdNext, cmd, "Monitor 0 must receive manual CmdNext when forceImmediate=true")
	case <-time.After(time.Second):
		t.Fatal("Timed out waiting for Monitor 0 command")
	}

	select {
	case cmd := <-mc1.Commands:
		assert.Equal(t, CmdNext, cmd, "Monitor 1 must receive manual CmdNext when forceImmediate=true")
	case <-time.After(time.Second):
		t.Fatal("Timed out waiting for Monitor 1 command")
	}
}

type slowSetWallpaperOS struct {
	delay     time.Duration
	callCount atomic.Int32
	startedCh chan struct{}
}

func (s *slowSetWallpaperOS) GetDesktopDimension() (int, int, error) { return 2560, 1440, nil }
func (s *slowSetWallpaperOS) GetMonitors() ([]Monitor, error)        { return nil, nil }
func (s *slowSetWallpaperOS) Stat(p string) (os.FileInfo, error)     { return os.Stat(p) }
func (s *slowSetWallpaperOS) SetWallpaper(_ string, _ int) error {
	n := s.callCount.Add(1)
	if n == 1 && s.startedCh != nil {
		close(s.startedCh)
	}
	time.Sleep(s.delay)
	return nil
}

func TestMonitorController_CoalescesRapidQueuedCmdNextBursts(t *testing.T) {
	cfg := GetConfig(NewMockPreferences())
	tmpDir := t.TempDir()
	imgPath := filepath.Join(tmpDir, "fitted.jpg")
	require.NoError(t, os.WriteFile(imgPath, []byte("jpeg"), 0o600))

	store := NewImageStore()
	for i := 0; i < 10; i++ {
		store.Add(provider.Image{
			ID:              fmt.Sprintf("Wallhaven_%d", i),
			Provider:        "Wallhaven",
			FilePath:        imgPath,
			DerivativePaths: map[string]string{"2560x1440": imgPath},
		})
	}

	slowOS := &slowSetWallpaperOS{
		delay:     80 * time.Millisecond,
		startedCh: make(chan struct{}),
	}
	mon := Monitor{ID: 0, DevicePath: "mon-0", Rect: image.Rect(0, 0, 2560, 1440)}
	mc := NewMonitorController(0, mon, store, nil, slowOS, cfg, nil)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go mc.Run(ctx)

	// Send initial CmdNext; wait until it enters slowOS.SetWallpaper.
	mc.Commands <- CmdNext
	<-slowOS.startedCh

	// While press #1 is blocked inside OS SetWallpaper, enqueue 4 rapid CmdNext presses
	// followed by CmdPauseOn to ensure non-CmdNext commands are never dropped!
	mc.Commands <- CmdNext
	mc.Commands <- CmdNext
	mc.Commands <- CmdNext
	mc.Commands <- CmdNext
	mc.Commands <- CmdPauseOn

	require.Eventually(t, func() bool {
		mc.mu.RLock()
		defer mc.mu.RUnlock()
		return mc.State.Paused
	}, 2*time.Second, 10*time.Millisecond, "Trailing CmdPauseOn must execute in order after coalesced burst")

	// Without coalescing, 1 + 4 = 5 OS SetWallpaper calls would execute sequentially (400ms+).
	// With coalescing, the 4 queued CmdNext presses collapse into 1 OS SetWallpaper call (total = 2)!
	assert.Equal(t, int32(2), slowOS.callCount.Load(), "Queued rapid CmdNext burst must coalesce into a single OS SetWallpaper call")
}

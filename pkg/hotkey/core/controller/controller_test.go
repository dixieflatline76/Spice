package controller

import (
	"image"
	"math/rand"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/core/keymap"
	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/native"
	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/native/fakehost"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func sampleMonitors() []native.MonitorSnapshot {
	return []native.MonitorSnapshot{
		{ID: 0, Name: "Main", Primary: true, Bounds: image.Rect(0, 0, 1920, 1080), ActiveAnchor: keymap.AnchorAuto},
		{ID: 1, Name: "Ultrawide", Primary: false, Bounds: image.Rect(1920, 0, 5360, 1440), ActiveAnchor: keymap.AnchorTopLeft, FrameActive: true, LockFrame: true},
		{ID: 2, Name: "Vertical", Primary: false, Bounds: image.Rect(-1440, 0, 0, 2560), ActiveAnchor: keymap.AnchorAuto, Paused: true, Favorited: true},
	}
}

func TestController_MultiDisplayOpensOnAll_TabRingAndDisabledPerImageActions(t *testing.T) {
	host := fakehost.NewFakeHost()
	host.Cursor = image.Pt(2500, 500) // Pointer on Monitor 1 (Ultrawide)
	wp := fakehost.NewSpyWallpaperPort(sampleMonitors()...)
	clk := fakehost.NewFakeClock(time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC))
	ctrl := New(host, wp, clk)

	// 1. Summoning on 2+ displays spawns on pointer monitor (1) and defaults to ALL (-1) with per-image controls disabled!
	ctrl.OnStage2Trigger()
	require.True(t, host.Stage2Armed)
	assert.Equal(t, 1, wp.SnapshotCalls)
	assert.Equal(t, 1, host.LastVM.SpawnMonitorID)
	assert.Equal(t, -1, host.LastVM.TargetID)
	assert.True(t, host.LastVM.PerImageControlsDisabled)
	assert.False(t, host.LastVM.Paused, "mixed pause state (1 paused, 2 playing) must show unpaused on ALL")
	assert.False(t, host.LastVM.OutOfRangeBump)

	// 2. While on ALL (2+ displays), all per-wallpaper keys (Crop grid, G, F, Up/Fav, Down/Block, I) are SILENT NO-OPS:
	// zero calls dispatched, HUD stays open, and ZERO red OutOfRangeBump flash!
	updatesBefore := host.UpdateCount
	for _, k := range []keymap.PhysicalKey{
		keymap.KeyGridTL, keymap.KeyGridMC, keymap.KeyGridBR, keymap.KeyAutoCrop,
		keymap.KeyFrame, keymap.KeyFav, keymap.KeyBlock, keymap.KeyInfo,
	} {
		ctrl.OnStage2Key(k)
		assert.True(t, host.Stage2Armed, "disabled ALL key %v must not close HUD", k)
		assert.False(t, host.LastVM.OutOfRangeBump, "disabled ALL key %v must NEVER flash red border", k)
	}
	assert.Empty(t, wp.GetCalls(), "disabled ALL keys must dispatch zero actions")
	assert.Equal(t, updatesBefore, host.UpdateCount, "silent no-op should not trigger unnecessary HUD redraws")

	// 3. Tab ring: ALL -> #1 (0) -> #2 (1) -> #3 (2) -> ALL (-1)
	ctrl.OnStage2Key(keymap.KeyTab)
	assert.Equal(t, 0, host.LastVM.TargetID)
	assert.False(t, host.LastVM.PerImageControlsDisabled)
	assert.Equal(t, 1, host.LastVM.SpawnMonitorID, "pill stays stationary on spawn display")

	ctrl.OnStage2Key(keymap.KeyTab)
	assert.Equal(t, 1, host.LastVM.TargetID)
	assert.True(t, host.LastVM.FrameActive)

	// Monitor 1 has LockFrame=true & FrameActive=true: KeyFrame must NOT flip FrameActive off
	ctrl.OnStage2Key(keymap.KeyFrame)
	assert.True(t, host.LastVM.FrameActive, "locked frame must stay active optimistically")

	ctrl.OnStage2Key(keymap.KeyTab)
	assert.Equal(t, 2, host.LastVM.TargetID)
	assert.True(t, host.LastVM.Paused)

	ctrl.OnStage2Key(keymap.KeyTab)
	assert.Equal(t, -1, host.LastVM.TargetID, "Tab after last monitor wraps back to ALL")
	assert.True(t, host.LastVM.PerImageControlsDisabled)

	// 4. Global actions (Next, Prev, Pause, Shuffle) DO work on ALL (-1)
	assert.False(t, host.LastVM.Paused, "ALL Pause badge starts unlit while any monitor is still playing")
	ctrl.OnStage2Key(keymap.KeyNext)
	ctrl.OnStage2Key(keymap.KeyPrev)
	ctrl.OnStage2Key(keymap.KeyPause)
	assert.True(t, host.LastVM.Paused, "first P press on ALL converges mixed monitors to paused and lights Pause badge")
	ctrl.OnStage2Key(keymap.KeyPause)
	assert.False(t, host.LastVM.Paused, "second P press on ALL resumes all monitors and clears Pause badge")
	ctrl.OnStage2Key(keymap.KeyPause)
	assert.True(t, host.LastVM.Paused)
	ctrl.OnStage2Key(keymap.KeyShuffle)
	calls := wp.GetCalls()
	require.Len(t, calls, 7) // Frame(locked toast on 1) + Next/Prev/3xPause/Shuffle on -1
	assert.Equal(t, fakehost.RecordedCall{Method: "Frame", MonitorID: 1}, calls[0])
	assert.Equal(t, fakehost.RecordedCall{Method: "Next", MonitorID: -1}, calls[1])
	assert.Equal(t, fakehost.RecordedCall{Method: "Prev", MonitorID: -1}, calls[2])
	assert.Equal(t, fakehost.RecordedCall{Method: "Pause", MonitorID: -1}, calls[3])
	assert.Equal(t, fakehost.RecordedCall{Method: "Pause", MonitorID: -1}, calls[4])
	assert.Equal(t, fakehost.RecordedCall{Method: "Pause", MonitorID: -1}, calls[5])
	assert.Equal(t, fakehost.RecordedCall{Method: "Shuffle", MonitorID: -1}, calls[6])

	// 5. Shift+Tab reverses: ALL -> #3 (2) -> #2 (1) -> #1 (0) -> ALL (-1)
	ctrl.OnStage2Key(keymap.KeyShiftTab)
	assert.Equal(t, 2, host.LastVM.TargetID)
	ctrl.OnStage2Key(keymap.KeyShiftTab)
	assert.Equal(t, 1, host.LastVM.TargetID)
	ctrl.OnStage2Key(keymap.KeyShiftTab)
	assert.Equal(t, 0, host.LastVM.TargetID)
	ctrl.OnStage2Key(keymap.KeyShiftTab)
	assert.Equal(t, -1, host.LastVM.TargetID)

	// 6. Digit keys: 1..N target displays, 0 jumps to ALL, >N flashes OutOfRangeBump
	ctrl.OnStage2Key(keymap.KeyDigit1)
	assert.Equal(t, 0, host.LastVM.TargetID)
	assert.False(t, host.LastVM.PerImageControlsDisabled)
	ctrl.OnStage2Key(keymap.KeyDigit9)
	assert.Equal(t, 0, host.LastVM.TargetID)
	assert.True(t, host.LastVM.OutOfRangeBump)

	// Crop nudge on targeted #1 updates anchor and clears bump
	ctrl.OnStage2Key(keymap.KeyGridBR)
	assert.False(t, host.LastVM.OutOfRangeBump)
	assert.Equal(t, keymap.AnchorBottomRight, host.LastVM.ActiveAnchor)

	// Frame toggle on targeted #1 (unlocked) flips FrameActive ON
	ctrl.OnStage2Key(keymap.KeyFrame)
	assert.True(t, host.LastVM.FrameActive)

	// Favorite, Block, Pause, Info on targeted #1 work cleanly
	ctrl.OnStage2Key(keymap.KeyFav)
	assert.True(t, host.LastVM.Favorited)
	ctrl.OnStage2Key(keymap.KeyBlock)
	assert.False(t, host.LastVM.Favorited)
	ctrl.OnStage2Key(keymap.KeyPause)
	ctrl.OnStage2Key(keymap.KeyDigit0)
	assert.Equal(t, -1, host.LastVM.TargetID)
	assert.True(t, host.LastVM.PerImageControlsDisabled)

	// Idle countdown drains smoothly and auto-closes at 3.5s (triggering EvictTuningCaches)
	clk.Advance(1750 * time.Millisecond)
	assert.True(t, host.Stage2Armed)
	assert.InDelta(t, 0.5, host.LastVM.IdleFraction, 0.08)

	clk.Advance(1800 * time.Millisecond)
	assert.False(t, host.Stage2Armed)
	assert.Equal(t, 1, host.HideCount)
	require.Eventually(t, func() bool {
		for _, c := range wp.GetCalls() {
			if c.Method == "EvictTuningCaches" {
				return true
			}
		}
		return false
	}, time.Second, 5*time.Millisecond)
}

func TestController_SingleDisplayOpensOnDisplay1_AndCustomTimeout(t *testing.T) {
	host := fakehost.NewFakeHost()
	wp := fakehost.NewSpyWallpaperPort(sampleMonitors()[0])
	clk := fakehost.NewFakeClock(time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC))
	ctrl := New(host, wp, clk)

	// 1 display connected: opens directly on #1 (ID=0) with PerImageControlsDisabled == false
	ctrl.OnStage2Trigger()
	require.True(t, host.Stage2Armed)
	assert.Equal(t, 0, host.LastVM.TargetID)
	assert.False(t, host.LastVM.PerImageControlsDisabled)

	// Tab, Shift+Tab, and Digit0 keep TargetID == 0; Digit2 flashes OutOfRangeBump
	ctrl.OnStage2Key(keymap.KeyTab)
	assert.Equal(t, 0, host.LastVM.TargetID)
	ctrl.OnStage2Key(keymap.KeyShiftTab)
	assert.Equal(t, 0, host.LastVM.TargetID)
	ctrl.OnStage2Key(keymap.KeyDigit0)
	assert.Equal(t, 0, host.LastVM.TargetID)
	ctrl.OnStage2Key(keymap.KeyDigit2)
	assert.True(t, host.LastVM.OutOfRangeBump)

	// Per-wallpaper controls work immediately without pressing Tab
	ctrl.OnStage2Key(keymap.KeyFav)
	ctrl.OnStage2Key(keymap.KeyFrame)
	assert.True(t, host.LastVM.FrameActive)
	ctrl.OnStage2Key(keymap.KeyInfo)
	assert.False(t, host.Stage2Armed, "KeyInfo on single display dispatches and closes HUD")

	// Custom SetIdleTimeout (4.5s) & reset (<= 0 -> 3.5s)
	ctrl.SetIdleTimeout(4500 * time.Millisecond)
	ctrl.OnStage2Trigger()
	require.True(t, host.Stage2Armed)
	clk.Advance(3600 * time.Millisecond)
	assert.True(t, host.Stage2Armed, "4.5s custom timeout must stay open past 3.6s")
	clk.Advance(950 * time.Millisecond)
	assert.False(t, host.Stage2Armed, "4.5s custom timeout must auto-close at 4.55s")

	ctrl.SetIdleTimeout(0)
	ctrl.OnStage2Trigger()
	clk.Advance(3550 * time.Millisecond)
	assert.False(t, host.Stage2Armed, "reset timeout must default back to 3.5s")
}

func TestController_DismissPathsOneShotExitsAndSyncRefresh(t *testing.T) {
	host := fakehost.NewFakeHost()
	wp := fakehost.NewSpyWallpaperPort(sampleMonitors()...)
	clk := fakehost.NewFakeClock(time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC))
	ctrl := New(host, wp, clk)

	// Re-trigger on same monitor closes
	ctrl.OnStage2Trigger()
	assert.True(t, host.Stage2Armed)
	ctrl.OnStage2Trigger()
	assert.False(t, host.Stage2Armed)

	// Space/Return/Esc closes
	ctrl.OnStage2Trigger()
	ctrl.OnStage2Key(keymap.KeyCommitClose)
	assert.False(t, host.Stage2Armed)

	// Outside click closes
	ctrl.OnStage2Trigger()
	ctrl.OnOutsideClick()
	assert.False(t, host.Stage2Armed)

	// App focus switch closes
	ctrl.OnStage2Trigger()
	ctrl.OnAppFocusChanged()
	assert.False(t, host.Stage2Armed)

	// One-shot keys O and H work on ALL and immediately close HUD; I works once display #1 is targeted
	for _, k := range []keymap.PhysicalKey{keymap.KeyPreferences, keymap.KeyBossMode} {
		ctrl.OnStage2Trigger()
		require.True(t, host.Stage2Armed)
		ctrl.OnStage2Key(k)
		assert.False(t, host.Stage2Armed, "one-shot key %v must dismiss HUD", k)
	}
	// Exit FocusMode back to OFF, and test Lite FocusModeAllowed=false
	ctrl.OnStage2Trigger()
	ctrl.OnStage2Key(keymap.KeyBossMode) // turns FocusMode OFF
	wp.FocusModeAllowed = false
	ctrl.OnStage2Trigger()
	ctrl.OnStage2Key(keymap.KeyBossMode)
	wp.FocusModeAllowed = true

	// Target #1 then press I -> dispatches Info(0) and closes HUD
	ctrl.OnStage2Trigger()
	ctrl.OnStage2Key(keymap.KeyDigit1)
	ctrl.OnStage2Key(keymap.KeyInfo)
	assert.False(t, host.Stage2Armed)

	// ActionSync (Y) refreshes monitor list and clamps TargetID/SpawnMonitorID cleanly
	ctrl.OnStage2Trigger()
	ctrl.OnStage2Key(keymap.KeyDigit3) // TargetID = 2
	assert.Equal(t, 2, host.LastVM.TargetID)
	// Keep Monitor 0 & 2 while dropping Monitor 1 (TargetID=2 still valid!)
	wp.Monitors = []native.MonitorSnapshot{sampleMonitors()[0], sampleMonitors()[2]}
	ctrl.OnStage2Key(keymap.KeySync)
	assert.True(t, host.Stage2Armed)
	assert.Equal(t, 2, host.LastVM.TargetID)
	// Now drop Monitor 0 (SpawnMonitorID=0) AND Monitor 2 (TargetID=2) while adding Monitor 1 & 4 -> clamps both Spawn and Target!
	wp.Monitors = []native.MonitorSnapshot{
		sampleMonitors()[1],
		{ID: 4, Name: "Extra", Bounds: image.Rect(5360, 0, 7280, 1080)},
	}
	ctrl.OnStage2Key(keymap.KeySync)
	assert.True(t, host.Stage2Armed)
	assert.Equal(t, 1, host.LastVM.SpawnMonitorID)
	assert.Equal(t, -1, host.LastVM.TargetID)
	assert.Len(t, host.LastVM.Monitors, 2)

	// Disconnect down to 1 monitor -> clamps TargetID to remaining monitor (PerImageControlsDisabled=false)
	wp.Monitors = sampleMonitors()[:1]
	ctrl.OnStage2Key(keymap.KeySync)
	assert.True(t, host.Stage2Armed)
	assert.Equal(t, 0, host.LastVM.TargetID)
	assert.False(t, host.LastVM.PerImageControlsDisabled)

	// Direct guard checks for unknown target / empty monitors / stale busy poll
	ctrl.mu.Lock()
	assert.False(t, ctrl.isTargetFrameLockedLocked(999))
	savedMons := ctrl.monitors
	ctrl.monitors = nil
	ctrl.clampTargetsLocked()
	ctrl.monitors = savedMons
	ctrl.mu.Unlock()
	ctrl.onExternalBusyPoll(999999)

	// If SyncMonitors results in 0 monitors -> closes HUD cleanly
	wp.Monitors = nil
	ctrl.OnStage2Key(keymap.KeySync)
	assert.False(t, host.Stage2Armed)
	wp.Monitors = sampleMonitors()

	// ArmStage2AndShowHUD error rolls back session cleanly
	host.ArmErr = assert.AnError
	ctrl.OnStage2Trigger()
	assert.False(t, host.Stage2Armed)
	host.ArmErr = nil

	// Cursor outside all monitor bounds falls back to Primary; no Primary falls back to index 0
	host.Cursor = image.Pt(99999, 99999)
	ctrl.OnStage2Trigger()
	assert.Equal(t, 0, host.LastVM.SpawnMonitorID)
	ctrl.Close()

	nonPrimaryOnly := fakehost.NewSpyWallpaperPort(
		native.MonitorSnapshot{ID: 7, Primary: false, Bounds: image.Rect(0, 0, 1920, 1080)},
	)
	ctrlNP := New(host, nonPrimaryOnly, nil) // verifies nil Clock -> RealClock
	ctrlNP.OnStage2Trigger()
	assert.Equal(t, 7, host.LastVM.SpawnMonitorID)
	ctrlNP.Close()

	// Empty monitors & nil WallpaperPort are safe no-ops
	ctrlEmpty := New(host, fakehost.NewSpyWallpaperPort(), clk)
	ctrlEmpty.OnStage2Trigger()
	assert.False(t, host.Stage2Armed)
	ctrlNil := New(host, nil, clk)
	ctrlNil.OnStage2Trigger()
	ctrlNil.OnStage2Key(keymap.KeyTab)
}

func TestController_SeededRandom20kInvariants(t *testing.T) {
	host := fakehost.NewFakeHost()
	wp := fakehost.NewSpyWallpaperPort(sampleMonitors()...)
	clk := fakehost.NewFakeClock(time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC))
	ctrl := New(host, wp, clk)

	rng := rand.New(rand.NewSource(42)) //nolint:gosec // deterministic PRNG for invariant test
	keys := []keymap.PhysicalKey{
		keymap.KeyDigit0, keymap.KeyDigit1, keymap.KeyDigit2, keymap.KeyDigit3, keymap.KeyDigit9,
		keymap.KeyTab, keymap.KeyShiftTab, keymap.KeyCommitClose,
		keymap.KeyGridTL, keymap.KeyGridTC, keymap.KeyGridTR, keymap.KeyGridML, keymap.KeyGridMC,
		keymap.KeyGridMR, keymap.KeyGridBL, keymap.KeyGridBC, keymap.KeyGridBR, keymap.KeyAutoCrop,
		keymap.KeyFrame, keymap.KeyPause, keymap.KeyShuffle, keymap.KeySync,
		keymap.KeyInfo, keymap.KeyPreferences, keymap.KeyBossMode,
		keymap.KeyNext, keymap.KeyPrev, keymap.KeyFav, keymap.KeyBlock,
	}

	for i := 0; i < 20000; i++ {
		switch rng.Intn(6) {
		case 0:
			ctrl.OnStage2Trigger()
		case 1, 2:
			ctrl.OnStage2Key(keys[rng.Intn(len(keys))])
		case 3:
			ctrl.OnOutsideClick()
		case 4:
			ctrl.OnAppFocusChanged()
		case 5:
			clk.Advance(time.Duration(rng.Intn(400)) * time.Millisecond)
		}
	}

	// Advancing past the 3.5s idle window MUST always leave Stage 2 completely disarmed!
	clk.Advance(4 * time.Second)
	assert.False(t, host.Stage2Armed, "after 4s idle, Stage 2 must never leak an armed binding")
}

type hookOrderHost struct {
	*fakehost.FakeHost
	onUpdate func(vm native.HUDViewModel)
}

func (h *hookOrderHost) UpdateHUD(vm native.HUDViewModel) error {
	if h.onUpdate != nil {
		h.onUpdate(vm)
	}
	return h.FakeHost.UpdateHUD(vm)
}

func TestController_Stage2NextDispatchesBeforeHUDUpdateAndConcurrentTicksAreRaceFree(t *testing.T) {
	wp := fakehost.NewSpyWallpaperPort(sampleMonitors()...)
	clk := fakehost.NewFakeClock(time.Date(2026, 12, 23, 15, 30, 0, 0, time.UTC))

	var callsAtUpdate atomic.Int32
	host := &hookOrderHost{
		FakeHost: fakehost.NewFakeHost(),
		onUpdate: func(vm native.HUDViewModel) {
			callsAtUpdate.Store(int32(len(wp.GetCalls()))) //nolint:gosec // G115: small test call count
			for _, m := range vm.Monitors {
				_ = m.FrameActive
			}
		},
	}

	ctrl := New(host, wp, clk)
	ctrl.OnStage2Trigger()
	require.True(t, host.Stage2Armed)

	// Pressing KeyNext must dispatch Next to WallpaperPort BEFORE blocking on host.UpdateHUD!
	ctrl.OnStage2Key(keymap.KeyNext)
	assert.Equal(t, int32(1), callsAtUpdate.Load(), "SetNextWallpaper must fire before UpdateHUD round-trip")

	// Unknown key in Stage 2 is a safe no-op
	ctrl.OnStage2Key(keymap.KeyNone)

	// Concurrent Stage 2 key presses + countdown ticks under -race must never share vm.Monitors backing slice
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 100; i++ {
			clk.Advance(50 * time.Millisecond)
		}
	}()
	for i := 0; i < 100; i++ {
		ctrl.OnStage2Key(keymap.KeyTab)
		ctrl.OnStage2Key(keymap.KeyFrame)
	}
	<-done
	ctrl.Close()
	ctrl.onCountdownTick(999999)
}

type hookSnapshotPort struct {
	*fakehost.SpyWallpaperPort
	onSnapshot func()
}

func (p *hookSnapshotPort) SnapshotHUDMonitors() []native.MonitorSnapshot {
	if p.onSnapshot != nil {
		p.onSnapshot()
	}
	return p.SpyWallpaperPort.SnapshotHUDMonitors()
}

func TestController_OnStage2TriggerSnapshotsOutsideLockAndHandlesConcurrentToggle(t *testing.T) {
	basePort := fakehost.NewSpyWallpaperPort(sampleMonitors()...)
	host := fakehost.NewFakeHost()
	clk := fakehost.NewFakeClock(time.Date(2026, 12, 23, 19, 0, 0, 0, time.UTC))

	var ctrl *Controller
	var reentered atomic.Bool
	port := &hookSnapshotPort{
		SpyWallpaperPort: basePort,
		onSnapshot: func() {
			if reentered.CompareAndSwap(false, true) {
				ctrl.OnStage2Trigger()
			}
		},
	}
	ctrl = New(host, port, clk)
	ctrl.OnStage2Trigger()
	assert.True(t, reentered.Load())
	assert.False(t, host.Stage2Armed, "concurrent second trigger during snapshot must toggle closed without deadlock")
}

type hookCursorHost struct {
	*fakehost.FakeHost
	onCursor func()
}

func (h *hookCursorHost) CursorAndGridLabels() (image.Point, bool, [9]string) {
	if h.onCursor != nil {
		h.onCursor()
	}
	return h.FakeHost.CursorAndGridLabels()
}

func TestController_CrossMonitorRelocation(t *testing.T) {
	host := fakehost.NewFakeHost()
	host.Cursor = image.Pt(500, 500) // Monitor 0
	wp := fakehost.NewSpyWallpaperPort(sampleMonitors()...)
	clk := fakehost.NewFakeClock(time.Date(2026, 12, 24, 10, 45, 0, 0, time.UTC))
	ctrl := New(host, wp, clk)

	ctrl.OnStage2Trigger()
	require.True(t, host.Stage2Armed)
	assert.Equal(t, 0, host.LastVM.SpawnMonitorID)
	assert.Equal(t, -1, host.LastVM.TargetID)

	// Moving cursor to Monitor 1 and summoning relocates HUD to Monitor 1 (resetting TargetID to ALL)
	host.Cursor = image.Pt(2500, 500)
	ctrl.OnStage2Trigger()
	assert.True(t, host.Stage2Armed)
	assert.Equal(t, 1, host.LastVM.SpawnMonitorID)
	assert.Equal(t, -1, host.LastVM.TargetID)
	assert.Equal(t, 1, wp.SnapshotCalls, "relocation must reuse session snapshots")

	// Summoning again on the SAME monitor toggles closed
	ctrl.OnStage2Trigger()
	assert.False(t, host.Stage2Armed)

	// Relocation error rollback & concurrent close mid-cursor-query guard
	ctrl.OnStage2Trigger()
	require.True(t, host.Stage2Armed)
	host.Cursor = image.Pt(500, 500)
	host.ArmErr = assert.AnError
	ctrl.OnStage2Trigger()
	assert.False(t, host.Stage2Armed)
	host.ArmErr = nil

	var raceCtrl *Controller
	cursorHost := &hookCursorHost{FakeHost: fakehost.NewFakeHost()}
	cursorHost.Cursor = image.Pt(500, 500)
	raceCtrl = New(cursorHost, wp, clk)
	raceCtrl.OnStage2Trigger()
	require.True(t, cursorHost.Stage2Armed)
	cursorHost.Cursor = image.Pt(2500, 500)
	cursorHost.onCursor = func() {
		raceCtrl.Close()
	}
	raceCtrl.OnStage2Trigger()
	assert.False(t, cursorHost.Stage2Armed)
}

type emptyStatusPort struct {
	*fakehost.SpyWallpaperPort
}

func (p *emptyStatusPort) ProcessingStatusText() string { return "" }

func TestController_ProcessingLockoutAndExternalBusySummon(t *testing.T) {
	host := fakehost.NewFakeHost()
	const testProcessingStatus = "Processing, please wait..."
	host.Cursor = image.Pt(500, 500) // Cursor on Display 1 (Monitor 0)
	wp := fakehost.NewSpyWallpaperPort(sampleMonitors()...)
	wp.StatusText = testProcessingStatus
	clk := fakehost.NewFakeClock(time.Date(2026, 12, 28, 13, 30, 0, 0, time.UTC))
	ctrl := New(host, wp, clk)

	// 1. Open Hover Card on Display 1 (ALL), Tab 3 times to target unlocked Display 3 (Monitor 2), and hit F:
	ctrl.OnStage2Trigger()
	require.True(t, host.Stage2Armed)
	assert.Equal(t, 0, host.LastVM.SpawnMonitorID)
	assert.Equal(t, -1, host.LastVM.TargetID)

	ctrl.OnStage2Key(keymap.KeyTab) // Target -> Monitor 0
	ctrl.OnStage2Key(keymap.KeyTab) // Target -> Monitor 1
	ctrl.OnStage2Key(keymap.KeyTab) // Target -> Monitor 2 (unlocked, unframed)
	assert.Equal(t, 0, host.LastVM.SpawnMonitorID)
	assert.Equal(t, 2, host.LastVM.TargetID)
	assert.False(t, host.LastVM.FrameActive)

	entered := make(chan struct{})
	release := make(chan struct{})
	wp.BlockTuning = func(method string, monitorID, _ int) bool {
		assert.Equal(t, "Frame", method)
		assert.Equal(t, 2, monitorID)
		close(entered)
		<-release
		return true
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		ctrl.OnStage2Key(keymap.KeyFrame)
	}()
	<-entered

	// Hover Card stays on Display 1 (SpawnMonitorID == 0), grays out in place with StatusText, and freezes bar at 1.0
	assert.True(t, host.Stage2Armed)
	assert.Equal(t, 0, host.LastVM.SpawnMonitorID)
	assert.Equal(t, 2, host.LastVM.TargetID)
	assert.True(t, host.LastVM.Processing)
	assert.Equal(t, testProcessingStatus, host.LastVM.StatusText)
	assert.InDelta(t, 1.0, host.LastVM.IdleFraction, 1e-6)

	// Moving cursor to Display 2 and tapping Left Ctrl+Alt MUST DO NOTHING (no relocation, no close, no 2nd HUD)
	host.Cursor = image.Pt(2500, 500)
	ctrl.OnStage2Trigger()
	assert.True(t, host.Stage2Armed)
	assert.Equal(t, 0, host.LastVM.SpawnMonitorID, "Hover Card must never jump to Display 2 while processing")

	// Tapping Left Ctrl+Alt on Display 1, clicking outside, switching focus, or spamming keys MUST DO NOTHING
	host.Cursor = image.Pt(500, 500)
	ctrl.OnStage2Trigger()
	ctrl.OnOutsideClick()
	ctrl.OnAppFocusChanged()
	ctrl.OnStage2Key(keymap.KeyNext)
	ctrl.OnStage2Key(keymap.KeyPrev)
	ctrl.OnStage2Key(keymap.KeyTab)
	ctrl.OnStage2Key(keymap.KeyFrame)
	ctrl.OnStage2Key(keymap.KeyGridTL)
	ctrl.OnStage2Key(keymap.KeyCommitClose)
	assert.Len(t, wp.GetCalls(), 1, "zero commands may queue while Processing lockout is active")

	// Advancing clock 20s mid-processing MUST NOT auto-close the Hover Card
	clk.Advance(20 * time.Second)
	assert.True(t, host.Stage2Armed)
	assert.True(t, host.LastVM.Processing)

	// Release framing -> Hover Card remains on Display 1 with Target=Display 3 updated, un-grayed, and countdown restarted
	close(release)
	<-done
	assert.True(t, host.Stage2Armed)
	assert.Equal(t, 0, host.LastVM.SpawnMonitorID)
	assert.Equal(t, 2, host.LastVM.TargetID)
	assert.False(t, host.LastVM.Processing)
	assert.Empty(t, host.LastVM.StatusText)
	assert.True(t, host.LastVM.FrameActive)

	// Failed anchor reprocess (applied == false) un-grays cleanly without mutating ActiveAnchor
	wp.BlockTuning = func(string, int, int) bool { return false }
	prevAnchor := host.LastVM.ActiveAnchor
	ctrl.OnStage2Key(keymap.KeyGridTR)
	assert.False(t, host.LastVM.Processing)
	assert.Equal(t, prevAnchor, host.LastVM.ActiveAnchor)
	wp.BlockTuning = nil

	// 2. Summoning while external Tune Image Popup is busy (wp.TuningBusy == true) MUST open
	// Hover Card in "Processing, please wait..." mode and un-gray automatically once cleared!
	ctrl.Close()
	wp.TuningBusy = true
	ctrl.OnStage2Trigger()
	require.True(t, host.Stage2Armed, "summoning during external tuning busy must show Processing HUD")
	assert.True(t, host.LastVM.Processing)
	assert.Equal(t, testProcessingStatus, host.LastVM.StatusText)

	// Still busy after 50ms poll -> stays in Processing mode
	clk.Advance(60 * time.Millisecond)
	assert.True(t, host.Stage2Armed)
	assert.True(t, host.LastVM.Processing)

	// External tuning completes -> next 50ms poll transitions cleanly to interactive!
	wp.TuningBusy = false
	clk.Advance(60 * time.Millisecond)
	assert.True(t, host.Stage2Armed)
	assert.False(t, host.LastVM.Processing)
	assert.Empty(t, host.LastVM.StatusText)

	// Now normal idle countdown closes it after 3.5s
	clk.Advance(3600 * time.Millisecond)
	assert.False(t, host.Stage2Armed)

	// 3. Close() mid-processing aborts session cleanly without resurrecting HUD on completion
	singleHost := fakehost.NewFakeHost()
	singleWP := fakehost.NewSpyWallpaperPort(sampleMonitors()[0])
	singleCtrl := New(singleHost, singleWP, clk)
	singleCtrl.OnStage2Trigger()

	closeEntered := make(chan struct{})
	closeRelease := make(chan struct{})
	singleWP.BlockTuning = func(string, int, int) bool {
		close(closeEntered)
		<-closeRelease
		return true
	}
	closeDone := make(chan struct{})
	go func() {
		defer close(closeDone)
		singleCtrl.OnStage2Key(keymap.KeyGridMC)
	}()
	<-closeEntered
	singleCtrl.Close()
	assert.False(t, singleHost.Stage2Armed)
	close(closeRelease)
	<-closeDone
	assert.False(t, singleHost.Stage2Armed)

	// 4. Edge-case coverage: FrameToggleAllow=false, FocusMode crop-anchor guard, empty StatusText fallback
	singleWP.BlockTuning = nil
	singleWP.FrameToggleAllow = false
	singleCtrl.OnStage2Trigger()
	singleCtrl.OnStage2Key(keymap.KeyFrame)
	assert.False(t, singleHost.LastVM.Processing)
	singleWP.FocusModeActive = true
	singleCtrl.OnStage2Key(keymap.KeyGridTL)
	assert.False(t, singleHost.LastVM.Processing)
	singleCtrl.Close()

	fallbackPort := &emptyStatusPort{SpyWallpaperPort: fakehost.NewSpyWallpaperPort(sampleMonitors()[0])}
	fallbackCtrl := New(singleHost, fallbackPort, clk)
	fallbackCtrl.OnStage2Trigger()
	fallbackCtrl.OnStage2Key(keymap.KeyFrame)
	assert.True(t, singleHost.LastVM.FrameActive)
	fallbackCtrl.Close()
}

func TestController_LiveBadgeSyncOnNextPrevBlockAndFocusModeVM(t *testing.T) {
	host := fakehost.NewFakeHost()
	host.Cursor = image.Pt(500, 500)
	mon0 := native.MonitorSnapshot{
		ID:           0,
		Name:         "Display 1",
		Primary:      true,
		Bounds:       image.Rect(0, 0, 1920, 1080),
		ImageID:      "img_A",
		Favorited:    true,
		ActiveAnchor: keymap.AnchorTopLeft,
		FrameActive:  true,
	}
	mon1 := native.MonitorSnapshot{
		ID:      1,
		Name:    "Display 2",
		Bounds:  image.Rect(1920, 0, 3840, 1080),
		ImageID: "img_X",
	}
	wp := fakehost.NewSpyWallpaperPort(mon0, mon1)
	clk := fakehost.NewFakeClock(time.Date(2026, 12, 29, 1, 10, 0, 0, time.UTC))
	ctrl := New(host, wp, clk)

	// 1. FocusModeActive propagates onto HUDViewModel on summon and relocation
	wp.FocusModeActive = true
	ctrl.OnStage2Trigger()
	assert.True(t, host.LastVM.FocusModeActive)
	host.Cursor = image.Pt(2400, 500)
	wp.FocusModeActive = false
	ctrl.OnStage2Trigger()
	assert.False(t, host.LastVM.FocusModeActive)

	// 2. Target #1 (Monitor 0) shows img_A's initial badges (Favorited, FrameActive, AnchorTopLeft)
	ctrl.OnStage2Key(keymap.KeyDigit1)
	assert.Equal(t, 0, host.LastVM.TargetID)
	assert.True(t, host.LastVM.Favorited)
	assert.True(t, host.LastVM.FrameActive)
	assert.Equal(t, keymap.AnchorTopLeft, host.LastVM.ActiveAnchor)

	// 3. User presses Next (->): optimistic state clears badges while transition is in flight
	ctrl.OnStage2Key(keymap.KeyNext)
	assert.False(t, host.LastVM.Favorited)
	assert.False(t, host.LastVM.FrameActive)
	assert.Equal(t, keymap.AnchorAuto, host.LastVM.ActiveAnchor)

	// First 100ms tick before engine updates ImageID keeps optimistic state (no stale flicker back to img_A)
	clk.Advance(100 * time.Millisecond)
	assert.False(t, host.LastVM.Favorited)
	assert.False(t, host.LastVM.FrameActive)

	// Engine finishes applying img_B (favorited, unframed, bottom-right crop) -> next 100ms tick syncs live badges!
	mon0B := mon0
	mon0B.ImageID = "img_B"
	mon0B.Favorited = true
	mon0B.FrameActive = false
	mon0B.ActiveAnchor = keymap.AnchorBottomRight
	wp.SetMonitors(mon0B, mon1)
	clk.Advance(100 * time.Millisecond)
	assert.True(t, host.LastVM.Favorited, "HUD Heart badge must light automatically once Next lands on favorited img_B")
	assert.False(t, host.LastVM.FrameActive)
	assert.Equal(t, keymap.AnchorBottomRight, host.LastVM.ActiveAnchor)

	// 4. Fast follow-up key press BEFORE 100ms tick: Prev (<-) lands on locked-frame portrait img_C in 20ms,
	// then immediate KeyFrame press reconciles LockFrame=true and fires locked-frame toast instead of reprocessing!
	ctrl.OnStage2Key(keymap.KeyPrev)
	mon0C := mon0
	mon0C.ImageID = "img_C"
	mon0C.Favorited = false
	mon0C.FrameActive = true
	mon0C.LockFrame = true
	mon0C.ActiveAnchor = keymap.AnchorMiddleCenter
	wp.SetMonitors(mon0C, mon1)

	blockingCalled := false
	wp.BlockTuning = func(string, int, int) bool {
		blockingCalled = true
		return true
	}
	ctrl.OnStage2Key(keymap.KeyFrame)
	assert.False(t, blockingCalled, "immediate KeyFrame must see reconciled LockFrame=true without launching reprocess")
	assert.True(t, host.LastVM.FrameActive)
	assert.Equal(t, keymap.AnchorMiddleCenter, host.LastVM.ActiveAnchor)
	wp.BlockTuning = nil

	// 5. 1-image folder no-op deadline fallback: Block/Next where ImageID remains img_C restores img_C badges after 1.5s
	ctrl.OnStage2Key(keymap.KeyBlock)
	assert.False(t, host.LastVM.FrameActive)
	clk.Advance(pendingImageSyncWindow + 100*time.Millisecond)
	assert.True(t, host.LastVM.FrameActive, "1-image no-op transition must restore live badges once sync window expires")

	// 6. Unplugged monitor during pending sync cleans up safely without panicking
	ctrl.OnStage2Key(keymap.KeyDigit2)
	ctrl.OnStage2Key(keymap.KeyNext)
	wp.SetMonitors(mon0C) // Monitor 1 unplugged mid-transition
	clk.Advance(100 * time.Millisecond)
	ctrl.Close()
}

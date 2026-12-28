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

func TestController_Stage1ActionsAndFocusModeAndLiteGuards(t *testing.T) {
	host := fakehost.NewFakeHost()
	wp := fakehost.NewSpyWallpaperPort(sampleMonitors()...)
	clk := fakehost.NewFakeClock(time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC))
	ctrl := New(host, wp, clk)

	// Multi-monitor (3 displays): Favorite, Block, and Frame MUST be strict no-ops in Stage 1
	// so users can never accidentally block/favorite/frame 2+ wallpapers simultaneously!
	ctrl.OnStage1Action(keymap.ActionNext)
	ctrl.OnStage1Action(keymap.ActionPrev)
	ctrl.OnStage1Action(keymap.ActionFavorite) // blocked on 3 displays
	ctrl.OnStage1Action(keymap.ActionBlock)    // blocked on 3 displays
	ctrl.OnStage1Action(keymap.ActionFrame)    // blocked on 3 displays
	ctrl.OnStage1Action(keymap.ActionPause)
	ctrl.OnStage1Action(keymap.ActionShuffle)
	ctrl.OnStage1Action(keymap.ActionInfo)
	ctrl.OnStage1Action(keymap.ActionPreferences)
	ctrl.OnStage1Action(keymap.ActionSync)
	ctrl.OnStage1Action(keymap.ActionFocusMode) // Turns Focus Mode ON

	calls := wp.GetCalls()
	require.Len(t, calls, 8)
	assert.Equal(t, fakehost.RecordedCall{Method: "Next", MonitorID: -1}, calls[0])
	assert.Equal(t, fakehost.RecordedCall{Method: "Info", MonitorID: 0}, calls[4])
	assert.Equal(t, fakehost.RecordedCall{Method: "FocusMode", MonitorID: -1}, calls[7])

	// While Focus Mode is active, navigation/curation are suppressed, while Settings & FocusMode still work
	ctrl.OnStage1Action(keymap.ActionNext)
	ctrl.OnStage1Action(keymap.ActionFrame)
	ctrl.OnStage1Action(keymap.ActionPreferences)
	ctrl.OnStage1Action(keymap.ActionFocusMode) // Exits Focus Mode
	calls = wp.GetCalls()
	require.Len(t, calls, 10)
	assert.Equal(t, "Settings", calls[8].Method)
	assert.Equal(t, "FocusMode", calls[9].Method)

	// Lite edition blocks FocusMode
	wp.FocusModeAllowed = false
	ctrl.OnStage1Action(keymap.ActionFocusMode)
	assert.Len(t, wp.GetCalls(), 10)

	// Single-display (1 monitor): Stage 1 Favorite, Block, and Frame target that exact display ID (0)
	singleWP := fakehost.NewSpyWallpaperPort(sampleMonitors()[0])
	singleCtrl := New(host, singleWP, clk)
	singleCtrl.OnStage1Action(keymap.ActionFavorite)
	singleCtrl.OnStage1Action(keymap.ActionBlock)
	singleCtrl.OnStage1Action(keymap.ActionFrame)
	singleCalls := singleWP.GetCalls()
	require.Len(t, singleCalls, 3)
	assert.Equal(t, fakehost.RecordedCall{Method: "Favorite", MonitorID: 0}, singleCalls[0])
	assert.Equal(t, fakehost.RecordedCall{Method: "Block", MonitorID: 0}, singleCalls[1])
	assert.Equal(t, fakehost.RecordedCall{Method: "Frame", MonitorID: 0}, singleCalls[2])

	// Custom SetIdleTimeout (4.5s) & reset (<= 0 -> DefaultIdleTimeout 3.5s)
	singleCtrl.SetIdleTimeout(4500 * time.Millisecond)
	singleCtrl.OnStage2Trigger()
	require.True(t, host.Stage2Armed)
	clk.Advance(3600 * time.Millisecond)
	assert.True(t, host.Stage2Armed, "4.5s custom timeout must stay open past 3.6s")
	clk.Advance(950 * time.Millisecond)
	assert.False(t, host.Stage2Armed, "4.5s custom timeout must auto-close at 4.55s")

	singleCtrl.SetIdleTimeout(0)
	singleCtrl.OnStage2Trigger()
	clk.Advance(3550 * time.Millisecond)
	assert.False(t, host.Stage2Armed, "reset timeout must default back to 3.5s")
}

func TestController_Stage2CursorTargetOptimisticAndLockFrame(t *testing.T) {
	host := fakehost.NewFakeHost()
	host.Cursor = image.Pt(2500, 500) // Inside Monitor 1 (Ultrawide)
	wp := fakehost.NewSpyWallpaperPort(sampleMonitors()...)
	clk := fakehost.NewFakeClock(time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC))
	ctrl := New(host, wp, clk)

	// Summon HUD -> snapshots ONCE, targets Monitor 1 under cursor
	ctrl.OnStage2Trigger()
	assert.True(t, host.Stage2Armed)
	assert.Equal(t, 1, wp.SnapshotCalls)
	assert.Equal(t, 1, host.LastVM.SpawnMonitorID)
	assert.Equal(t, 1, host.LastVM.TargetID)
	assert.Equal(t, keymap.AnchorTopLeft, host.LastVM.ActiveAnchor)
	assert.True(t, host.LastVM.FrameActive)

	// Monitor 1 has LockFrame=true & FrameActive=true: KeyFrame must NOT flip FrameActive off
	ctrl.OnStage2Key(keymap.KeyFrame)
	assert.True(t, host.LastVM.FrameActive, "locked frame must stay active optimistically")
	assert.Equal(t, 1, wp.SnapshotCalls, "must never re-snapshot engine while HUD is open")

	// Tab cycles to Monitor 2 while SpawnMonitorID remains 1!
	ctrl.OnStage2Key(keymap.KeyTab)
	assert.Equal(t, 1, host.LastVM.SpawnMonitorID, "pill stays stationary on spawn display")
	assert.Equal(t, 2, host.LastVM.TargetID)
	assert.True(t, host.LastVM.Paused)
	assert.True(t, host.LastVM.Favorited)

	// Shift+Tab cycles back to Monitor 1, then Digit1 selects Monitor 0, Digit9 bumps OutOfRange
	ctrl.OnStage2Key(keymap.KeyShiftTab)
	assert.Equal(t, 1, host.LastVM.TargetID)
	ctrl.OnStage2Key(keymap.KeyDigit1)
	assert.Equal(t, 0, host.LastVM.TargetID)
	ctrl.OnStage2Key(keymap.KeyDigit9)
	assert.Equal(t, 0, host.LastVM.TargetID)
	assert.True(t, host.LastVM.OutOfRangeBump)

	// Crop nudge updates optimistic anchor, dispatches SetCropAnchor, and clears bump
	ctrl.OnStage2Key(keymap.KeyGridBR)
	assert.False(t, host.LastVM.OutOfRangeBump)
	assert.Equal(t, keymap.AnchorBottomRight, host.LastVM.ActiveAnchor)

	// Frame toggle on Monitor 0 (unlocked) flips FrameActive ON and dispatches Frame
	ctrl.OnStage2Key(keymap.KeyFrame)
	assert.True(t, host.LastVM.FrameActive)

	// Digit0 selects All Displays (-1) and converges mixed FrameActive / Paused uniformly
	ctrl.OnStage2Key(keymap.KeyDigit0)
	assert.Equal(t, -1, host.LastVM.TargetID)
	// Before KeyFrame: Monitor 0 & 1 are framed, Monitor 2 is unframed -> pressing KeyFrame frames ALL displays!
	ctrl.OnStage2Key(keymap.KeyFrame)
	assert.True(t, host.LastVM.FrameActive)
	for _, m := range host.LastVM.Monitors {
		assert.True(t, m.FrameActive, "All Displays KeyFrame must converge mixed displays to framed")
	}
	// Second KeyFrame when all are framed -> unframes unlocked displays while Monitor 1 (LockFrame=true) stays framed!
	ctrl.OnStage2Key(keymap.KeyFrame)
	assert.False(t, host.LastVM.Monitors[0].FrameActive)
	assert.True(t, host.LastVM.Monitors[1].FrameActive)
	assert.False(t, host.LastVM.Monitors[2].FrameActive)

	ctrl.OnStage2Key(keymap.KeyNext)
	ctrl.OnStage2Key(keymap.KeyPrev)
	ctrl.OnStage2Key(keymap.KeyFav)
	ctrl.OnStage2Key(keymap.KeyBlock)
	ctrl.OnStage2Key(keymap.KeyPause)
	ctrl.OnStage2Key(keymap.KeyShuffle)
	ctrl.OnStage2Key(keymap.KeySync)

	// Snapshot was STILL called only once for the entire session!
	assert.Equal(t, 1, wp.SnapshotCalls)

	// Idle countdown drains smoothly and auto-closes at 3.5s (and triggers EvictTuningCaches)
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

func TestController_DismissPathsAndOneShotExits(t *testing.T) {
	host := fakehost.NewFakeHost()
	wp := fakehost.NewSpyWallpaperPort(sampleMonitors()...)
	clk := fakehost.NewFakeClock(time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC))
	ctrl := New(host, wp, clk)

	// Re-trigger closes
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

	// One-shot keys I, O, H dispatch and immediately close HUD
	for _, k := range []keymap.PhysicalKey{keymap.KeyInfo, keymap.KeyPreferences, keymap.KeyBossMode} {
		ctrl.OnStage2Trigger()
		require.True(t, host.Stage2Armed)
		ctrl.OnStage2Key(k)
		assert.False(t, host.Stage2Armed, "one-shot key %v must dismiss HUD", k)
	}

	// Close() disarms an open session cleanly
	ctrl.OnStage2Trigger()
	require.True(t, host.Stage2Armed)
	ctrl.Close()
	assert.False(t, host.Stage2Armed)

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
	ctrlNP := New(host, nonPrimaryOnly, nil) // also verifies nil Clock -> RealClock
	ctrlNP.OnStage2Trigger()
	assert.Equal(t, 7, host.LastVM.SpawnMonitorID)
	ctrlNP.Close()

	// Empty monitors & nil WallpaperPort are safe no-ops
	ctrlEmpty := New(host, fakehost.NewSpyWallpaperPort(), clk)
	ctrlEmpty.OnStage2Trigger()
	assert.False(t, host.Stage2Armed)
	ctrlNil := New(host, nil, clk)
	ctrlNil.OnStage1Action(keymap.ActionNext)
	ctrlNil.OnStage2Trigger()
	ctrlNil.OnStage2Key(keymap.KeyTab)
}

func TestController_SeededRandom20kInvariants(t *testing.T) {
	host := fakehost.NewFakeHost()
	wp := fakehost.NewSpyWallpaperPort(sampleMonitors()...)
	clk := fakehost.NewFakeClock(time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC))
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
	actions := []keymap.ActionID{
		keymap.ActionNext, keymap.ActionPrev, keymap.ActionFavorite, keymap.ActionBlock,
		keymap.ActionFrame, keymap.ActionPause, keymap.ActionShuffle, keymap.ActionInfo,
		keymap.ActionFocusMode, keymap.ActionPreferences, keymap.ActionSync,
	}

	for i := 0; i < 20000; i++ {
		switch rng.Intn(7) {
		case 0:
			ctrl.OnStage2Trigger()
		case 1, 2:
			ctrl.OnStage2Key(keys[rng.Intn(len(keys))])
		case 3:
			ctrl.OnStage1Action(actions[rng.Intn(len(actions))])
		case 4:
			ctrl.OnOutsideClick()
		case 5:
			ctrl.OnAppFocusChanged()
		case 6:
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
			// Read Monitors slice outside Controller.mu to verify snapshotVMLocked isolation under -race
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
		ctrl.OnStage2Key(keymap.KeyFrame)
		ctrl.OnStage2Key(keymap.KeyTab)
	}
	<-done
	ctrl.Close()
	// Stale countdown tick after Close() must no-op cleanly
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
			// Because SnapshotHUDMonitors runs OUTSIDE Controller.mu, a concurrent trigger
			// can acquire Controller.mu without deadlocking and arm Stage 2 first; the
			// outer OnStage2Trigger then observes c.active == true and toggles cleanly closed.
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

func TestController_Stage1WhileHUDActiveAndCrossMonitorRelocation(t *testing.T) {
	host := fakehost.NewFakeHost()
	host.Cursor = image.Pt(500, 500) // Monitor 0
	wp := fakehost.NewSpyWallpaperPort(sampleMonitors()...)
	clk := fakehost.NewFakeClock(time.Date(2026, 12, 24, 10, 45, 0, 0, time.UTC))
	ctrl := New(host, wp, clk)

	// 1. Open Stage 2 on Monitor 0, advance 2.5s, then press Stage 1 Global Pause / Next:
	// HUD must stay open, update optimistic state across monitors, and reset the 3.5s idle timer!
	ctrl.OnStage2Trigger()
	require.True(t, host.Stage2Armed)
	assert.Equal(t, 0, host.LastVM.SpawnMonitorID)
	assert.Equal(t, 1, wp.SnapshotCalls)

	clk.Advance(2500 * time.Millisecond)
	ctrl.OnStage1Action(keymap.ActionPause) // Monitor 0 & 1 were unpaused, Monitor 2 paused -> converges all to paused!
	assert.True(t, host.Stage2Armed)
	assert.True(t, host.LastVM.Paused, "Stage 1 Global Pause must update open HUD optimistic state")

	// Because Stage 1 reset the 3.5s timer, advancing another 2.0s (4.5s since initial open) keeps HUD open!
	clk.Advance(2000 * time.Millisecond)
	assert.True(t, host.Stage2Armed)

	// 2. Moving cursor to Monitor 1 (Ultrawide) and tapping OnStage2Trigger relocates HUD to Monitor 1
	// in a single tap (instead of requiring 2 taps) without re-snapshotting WallpaperPort!
	host.Cursor = image.Pt(2500, 500)
	ctrl.OnStage2Trigger()
	assert.True(t, host.Stage2Armed)
	assert.Equal(t, 1, host.LastVM.SpawnMonitorID)
	assert.Equal(t, 1, host.LastVM.TargetID)
	assert.Equal(t, 1, wp.SnapshotCalls, "relocation must reuse session snapshots")

	// Tapping OnStage2Trigger again on the SAME monitor (Monitor 1) toggles closed!
	ctrl.OnStage2Trigger()
	assert.False(t, host.Stage2Armed)

	// 3. Stage 1 one-shot exit actions (Preferences / FocusMode / Info) close an open Stage 2 HUD
	host.Cursor = image.Pt(500, 500)
	ctrl.OnStage2Trigger()
	require.True(t, host.Stage2Armed)
	ctrl.OnStage1Action(keymap.ActionPreferences)
	assert.False(t, host.Stage2Armed)

	// 4. Relocation error rollback & concurrent close mid-cursor-query guard
	ctrl.OnStage2Trigger()
	require.True(t, host.Stage2Armed)
	host.Cursor = image.Pt(2500, 500)
	host.ArmErr = assert.AnError
	ctrl.OnStage2Trigger()
	assert.False(t, host.Stage2Armed, "relocation ArmStage2AndShowHUD failure must roll back cleanly")
	host.ArmErr = nil

	var raceCtrl *Controller
	cursorHost := &hookCursorHost{FakeHost: fakehost.NewFakeHost()}
	cursorHost.Cursor = image.Pt(500, 500)
	raceCtrl = New(cursorHost, wp, clk)
	raceCtrl.OnStage2Trigger()
	require.True(t, cursorHost.Stage2Armed)
	cursorHost.Cursor = image.Pt(2500, 500)
	cursorHost.onCursor = func() {
		// Session closes concurrently while CursorAndGridLabels is running outside c.mu
		raceCtrl.Close()
	}
	raceCtrl.OnStage2Trigger()
	assert.False(t, cursorHost.Stage2Armed)
}

type emptyStatusPort struct {
	*fakehost.SpyWallpaperPort
}

func (p *emptyStatusPort) ProcessingStatusText() string { return "" }

func TestController_ProcessingLockout_CrossDisplayStayInPlaceAndClosedStage1Popup(t *testing.T) {
	host := fakehost.NewFakeHost()
	host.Cursor = image.Pt(500, 500) // Cursor on Display 1 (Monitor 0)
	wp := fakehost.NewSpyWallpaperPort(sampleMonitors()...)
	wp.StatusText = "Processing, please wait..."
	clk := fakehost.NewFakeClock(time.Date(2026, 12, 28, 13, 30, 0, 0, time.UTC))
	ctrl := New(host, wp, clk)

	// 1. Open Hover Card on Display 1 (Monitor 0), Tab twice to target unlocked Display 3 (Monitor 2), and hit F:
	ctrl.OnStage2Trigger()
	require.True(t, host.Stage2Armed)
	assert.Equal(t, 0, host.LastVM.SpawnMonitorID)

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
	assert.Equal(t, "Processing, please wait...", host.LastVM.StatusText)
	assert.Equal(t, 1.0, host.LastVM.IdleFraction)

	// Moving cursor to Display 2 and tapping Left Ctrl+Alt MUST DO NOTHING (no relocation, no close, no 2nd HUD)
	host.Cursor = image.Pt(2500, 500)
	ctrl.OnStage2Trigger()
	assert.True(t, host.Stage2Armed)
	assert.Equal(t, 0, host.LastVM.SpawnMonitorID, "Hover Card must never jump to Display 2 while processing")

	// Tapping Left Ctrl+Alt on Display 1, clicking outside, switching focus, or spamming keys/chords MUST DO NOTHING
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
	ctrl.OnStage1Action(keymap.ActionNext)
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

	// While external Tune Image Popup is busy (wp.TuningBusy == true), shortcuts and Hover Card triggers are ignored
	ctrl.Close()
	wp.TuningBusy = true
	ctrl.OnStage2Trigger()
	assert.False(t, host.Stage2Armed)
	callsBefore := len(wp.GetCalls())
	ctrl.OnStage1Action(keymap.ActionNext)
	assert.Len(t, wp.GetCalls(), callsBefore)
	wp.TuningBusy = false

	// 2. Closed-HUD single-display Stage 1 ActionFrame pops processing Hover Card and auto-dismisses on completion
	singleHost := fakehost.NewFakeHost()
	singleWP := fakehost.NewSpyWallpaperPort(sampleMonitors()[0])
	singleCtrl := New(singleHost, singleWP, clk)

	s1Entered := make(chan struct{})
	s1Release := make(chan struct{})
	singleWP.BlockTuning = func(string, int, int) bool {
		close(s1Entered)
		<-s1Release
		return true
	}
	s1Done := make(chan struct{})
	go func() {
		defer close(s1Done)
		singleCtrl.OnStage1Action(keymap.ActionFrame)
	}()
	<-s1Entered
	assert.True(t, singleHost.Stage2Armed, "closed-HUD Stage 1 Frame must pop processing Hover Card")
	assert.True(t, singleHost.LastVM.Processing)
	singleCtrl.OnStage2Trigger() // ignored while processing
	assert.True(t, singleHost.Stage2Armed)

	close(s1Release)
	<-s1Done
	assert.False(t, singleHost.Stage2Armed, "temporary processing Hover Card must auto-dismiss once finished")

	// Aspect-locked single-display Stage 1 Frame dispatches notification path without popping stuck overlay
	lockedWP := fakehost.NewSpyWallpaperPort(sampleMonitors()[1]) // FrameActive=true, LockFrame=true
	lockedCtrl := New(singleHost, lockedWP, clk)
	lockedCtrl.OnStage1Action(keymap.ActionFrame)
	assert.False(t, singleHost.Stage2Armed)
	require.Len(t, lockedWP.GetCalls(), 1)

	// Open-HUD single-display Stage 1 ActionFrame reuses open session and keeps HUD open afterward
	singleWP.BlockTuning = nil
	singleCtrl.OnStage2Trigger()
	require.True(t, singleHost.Stage2Armed)
	singleCtrl.OnStage1Action(keymap.ActionFrame)
	assert.True(t, singleHost.Stage2Armed)
	assert.False(t, singleHost.LastVM.Processing)
	assert.True(t, singleHost.LastVM.FrameActive)

	// Close() mid-processing aborts session cleanly without resurrecting HUD on completion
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

	// 3. Edge-case coverage: ArmErr rollback on closed-HUD Stage 1 Frame, FrameToggleAllow=false,
	// empty StatusText fallback, FocusMode crop-anchor guard, and All-Displays (-1) all-locked guard
	singleWP.BlockTuning = nil
	singleHost.ArmErr = assert.AnError
	singleCtrl.OnStage1Action(keymap.ActionFrame)
	assert.False(t, singleHost.Stage2Armed, "ArmStage2AndShowHUD failure must roll back processing state")
	singleHost.ArmErr = nil

	singleWP.FrameToggleAllow = false
	singleCtrl.OnStage1Action(keymap.ActionFrame)
	assert.False(t, singleHost.Stage2Armed)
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

	allLockedWP := fakehost.NewSpyWallpaperPort(
		native.MonitorSnapshot{ID: 0, Primary: true, Bounds: image.Rect(0, 0, 1920, 1080), FrameActive: true, LockFrame: true},
		native.MonitorSnapshot{ID: 1, Primary: false, Bounds: image.Rect(1920, 0, 3840, 1080), FrameActive: true, LockFrame: true},
	)
	allLockedCtrl := New(singleHost, allLockedWP, clk)
	allLockedCtrl.OnStage2Trigger()
	allLockedCtrl.OnStage2Key(keymap.KeyDigit0) // Target = -1 (All Displays), all locked
	allLockedCtrl.OnStage2Key(keymap.KeyFrame)
	assert.False(t, singleHost.LastVM.Processing)
	assert.True(t, singleHost.LastVM.FrameActive)
	allLockedCtrl.Close()
}

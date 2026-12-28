package hotkey

import (
	"context"
	"image"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/core/keymap"
	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/native"
	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/native/fakehost"
	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/dixieflatline76/Spice/v3/pkg/wallpaper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestService_ApplyConfigEndToEndDiffSkipAndStop(t *testing.T) {
	host := fakehost.NewFakeHost()
	host.Cursor = image.Pt(100, 100)
	wp := fakehost.NewSpyWallpaperPort(
		native.MonitorSnapshot{ID: 0, Primary: true, Bounds: image.Rect(0, 0, 1920, 1080), ActiveAnchor: keymap.AnchorAuto},
		native.MonitorSnapshot{ID: 1, Primary: false, Bounds: image.Rect(1920, 0, 3840, 1080), ActiveAnchor: keymap.AnchorAuto},
	)
	clk := fakehost.NewFakeClock(time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC))

	svc := NewService(host, wp, clk)

	winCfg := ServiceConfig{
		OSName:             "windows",
		ShortcutsDisabled:  false,
		PowerHUDEnabled:    true,
		Stage2TriggerID:    keymap.TriggerLeftModsTap,
		FocusModeAllowed:   true,
		FrameToggleAllowed: true,
		SingleDisplay:      true,
		IdleTimeout:        4500 * time.Millisecond,
	}

	// Enable shortcuts + Power HUD on Windows (1 display) with all 11 Stage 1 bindings
	_, err := svc.ApplyConfig(winCfg)
	require.NoError(t, err)
	assert.True(t, host.Started)
	assert.Len(t, host.Stage1, 11)
	assert.True(t, host.TriggerOn)
	assert.Equal(t, keymap.TriggerLeftModsTap, host.TriggerID)

	// Re-applying identical config is a no-op (does not overwrite/churn host registrations)
	host.Stage1 = nil
	_, err = svc.ApplyConfig(winCfg)
	require.NoError(t, err)
	assert.Nil(t, host.Stage1, "identical ServiceConfig must skip redundant OS rebind")

	// Changing IdleTimeout alone triggers re-apply and updates controller timeout
	winCfg.IdleTimeout = 2500 * time.Millisecond
	_, err = svc.ApplyConfig(winCfg)
	require.NoError(t, err)
	assert.Len(t, host.Stage1, 11)

	// Switching to multi-monitor (SingleDisplay=false) unregisters Favorite, Block, and Frame (11 -> 8)
	winCfg.SingleDisplay = false
	_, err = svc.ApplyConfig(winCfg)
	require.NoError(t, err)
	assert.Len(t, host.Stage1, 8)

	// End-to-end flow: summon HUD -> Tab to Display 2 -> Crop TopLeft (Q) -> Toggle Frame (F) -> Close (Space)
	host.Sink.OnStage2Trigger()
	assert.True(t, host.Stage2Armed)
	assert.Equal(t, 0, host.LastVM.TargetID)

	host.Sink.OnStage2Key(keymap.KeyTab)
	assert.Equal(t, 1, host.LastVM.TargetID)

	host.Sink.OnStage2Key(keymap.KeyGridTL)
	host.Sink.OnStage2Key(keymap.KeyFrame)
	host.Sink.OnStage2Key(keymap.KeyCommitClose)
	assert.False(t, host.Stage2Armed)

	require.Eventually(t, func() bool {
		return len(wp.GetCalls()) >= 3
	}, time.Second, 5*time.Millisecond)
	calls := wp.GetCalls()
	assert.Equal(t, fakehost.RecordedCall{Method: "Anchor", MonitorID: 1, Anchor: keymap.AnchorTopLeft}, calls[0])
	assert.Equal(t, fakehost.RecordedCall{Method: "Frame", MonitorID: 1}, calls[1])
	assert.Equal(t, fakehost.RecordedCall{Method: "EvictTuningCaches", MonitorID: -1}, calls[2])

	// macOS Lite edition (single display) omits FocusMode and uses Option+Tab default trigger
	_, err = svc.ApplyConfig(ServiceConfig{
		OSName:             "darwin",
		ShortcutsDisabled:  false,
		PowerHUDEnabled:    true,
		FocusModeAllowed:   false,
		FrameToggleAllowed: true,
		SingleDisplay:      true,
		DisabledStage1:     map[keymap.ActionID]bool{keymap.ActionFavorite: true, keymap.ActionBlock: true},
	})
	require.NoError(t, err)
	assert.Len(t, host.Stage1, 8) // 11 - FocusMode - Favorite - Block
	assert.Equal(t, keymap.TriggerOptionTab, host.TriggerID)

	// Disabling shortcuts stops the host cleanly; nil host is a safe no-op
	_, err = svc.ApplyConfig(ServiceConfig{ShortcutsDisabled: true})
	require.NoError(t, err)
	assert.False(t, host.Started)
	require.NoError(t, svc.Stop())

	nilHostSvc := NewService(nil, wp, clk)
	_, err = nilHostSvc.ApplyConfig(winCfg)
	require.NoError(t, err)
}

func TestBuildStage1Bindings_RespectsFrameFocusAndSingleDisplayFlags(t *testing.T) {
	fullSingle := BuildStage1Bindings(ServiceConfig{
		OSName:             "darwin",
		FocusModeAllowed:   true,
		FrameToggleAllowed: true,
		SingleDisplay:      true,
	})
	assert.Len(t, fullSingle, 11)

	fullMulti := BuildStage1Bindings(ServiceConfig{
		OSName:             "darwin",
		FocusModeAllowed:   true,
		FrameToggleAllowed: true,
		SingleDisplay:      false,
	})
	assert.Len(t, fullMulti, 8) // omits Favorite, Block, Frame

	liteMulti := BuildStage1Bindings(ServiceConfig{
		OSName:             "windows",
		FocusModeAllowed:   false,
		FrameToggleAllowed: true,
		SingleDisplay:      false,
	})
	assert.Len(t, liteMulti, 7)

	noFrameNoFocus := BuildStage1Bindings(ServiceConfig{
		OSName:             "windows",
		FocusModeAllowed:   false,
		FrameToggleAllowed: false,
		SingleDisplay:      true,
	})
	assert.Len(t, noFrameNoFocus, 9)

	// Invalid chord (e.g. Escape / Lock Screen Ctrl+Cmd+Q on macOS) is filtered out by ValidatePersistentChord
	filtered := buildStage1BindingsFromSpecs(
		ServiceConfig{OSName: "darwin", FocusModeAllowed: true, FrameToggleAllowed: true},
		[]keymap.Stage1Spec{
			{Action: keymap.ActionNext, Key: keymap.KeyGridTL}, // 'Q' -> Ctrl+Cmd+Q Lock Screen rejected!
			{Action: keymap.ActionPrev, Key: keymap.KeyPrev},
		},
	)
	require.Len(t, filtered, 1)
	assert.Equal(t, keymap.ActionPrev, filtered[0].Action)
}

type stubActiveSource struct {
	mu                sync.Mutex
	shortcutsDisabled bool
	powerHUDEnabled   bool
	triggerPreset     string
	disabledStage1    []string
	focusAllowed      bool
	frameAllowed      bool
	monitorCount      int
	powerHUDTimeout   float64
	onMonCountChanged func(int)
	panicOnRead       bool
}

func (s *stubActiveSource) GetShortcutsDisabled() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.panicOnRead {
		panic("simulated config panic")
	}
	return s.shortcutsDisabled
}
func (s *stubActiveSource) IsPowerHUDEnabled() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.powerHUDEnabled
}
func (s *stubActiveSource) GetStage2TriggerPreset() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.triggerPreset
}
func (s *stubActiveSource) GetTier1DisabledActions() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.disabledStage1...)
}
func (s *stubActiveSource) GetPowerHUDTimeoutSeconds() float64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.powerHUDTimeout == 0 {
		return wallpaper.DefaultPowerHUDTimeoutSeconds
	}
	return s.powerHUDTimeout
}
func (s *stubActiveSource) GetMonitorCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.monitorCount
}
func (s *stubActiveSource) SetOnMonitorCountChanged(fn func(int)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onMonCountChanged = fn
}
func (s *stubActiveSource) SnapshotHUDMonitors() []wallpaper.HUDMonitorSnapshot { return nil }
func (s *stubActiveSource) IsFocusModeActive() bool                             { return false }
func (s *stubActiveSource) IsFocusModeAllowed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.focusAllowed
}
func (s *stubActiveSource) IsFrameToggleShortcutAllowed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.frameAllowed
}
func (s *stubActiveSource) IsTuningBusy() bool                                  { return false }
func (s *stubActiveSource) ProcessingStatusText() string                        { return "" }
func (s *stubActiveSource) SetNextWallpaper(int, bool)                          {}
func (s *stubActiveSource) SetPreviousWallpaper(int, bool)                      {}
func (s *stubActiveSource) TriggerFavorite(int)                                 {}
func (s *stubActiveSource) DeleteCurrentImage(int)                              {}
func (s *stubActiveSource) TogglePauseMonitorAction(int)                        {}
func (s *stubActiveSource) TriggerShuffle(int)                                  {}
func (s *stubActiveSource) ViewCurrentImageOnWeb(int)                           {}
func (s *stubActiveSource) DispatchToggleVirtualFrame(int)                      {}
func (s *stubActiveSource) ToggleVirtualFrameAndWait(context.Context, int) bool { return true }
func (s *stubActiveSource) SetCropAnchor(int, provider.CropAnchor)              {}
func (s *stubActiveSource) SetCropAnchorAndWait(context.Context, int, provider.CropAnchor) bool {
	return true
}
func (s *stubActiveSource) EvictTuningCaches()     {}
func (s *stubActiveSource) SyncMonitors(bool)      {}
func (s *stubActiveSource) ToggleFocusMode() error { return nil }
func (s *stubActiveSource) TriggerOpenSettings()   {}

type countingFakeHost struct {
	*fakehost.FakeHost
	setStage1Calls atomic.Int32
	onSetStage1    func()
}

func (c *countingFakeHost) SetStage1Bindings(b []native.Stage1Binding) ([]native.BindingFailure, error) {
	c.setStage1Calls.Add(1)
	if c.onSetStage1 != nil {
		c.onSetStage1()
	}
	return c.FakeHost.SetStage1Bindings(b)
}

func TestStartListeners_DebounceCoalescingMainThreadDeadlockDisableStopAndPanicGuard(t *testing.T) {
	assert.True(t, HasAccessibility())
	_ = defaultConfigSource()

	schedMu.Lock()
	origDebounce := listenerDebounce
	schedMu.Unlock()
	svcMu.Lock()
	origGetSrc := getConfigSource
	origMakeHost := makeHostAdapter
	svcMu.Unlock()
	t.Cleanup(func() {
		StopListeners()
		schedMu.Lock()
		listenerDebounce = origDebounce
		schedMu.Unlock()
		svcMu.Lock()
		getConfigSource = origGetSrc
		makeHostAdapter = origMakeHost
		svcMu.Unlock()
	})

	ch := &countingFakeHost{FakeHost: fakehost.NewFakeHost()}
	src := &stubActiveSource{
		powerHUDEnabled: true,
		focusAllowed:    true,
		frameAllowed:    true,
		monitorCount:    1,
		powerHUDTimeout: 3.5,
		disabledStage1:  []string{string(keymap.ActionFrame), string(keymap.ActionFavorite)},
	}

	schedMu.Lock()
	listenerDebounce = 25 * time.Millisecond
	schedMu.Unlock()
	svcMu.Lock()
	getConfigSource = func() activeConfigSource { return src }
	makeHostAdapter = func() native.HostAdapter { return ch }
	svcMu.Unlock()

	// 1. Fire 5 rapid StartListeners calls (simulating 5 Preferences ApplyFunc callbacks):
	// must coalesce into strictly ONE SetStage1Bindings call!
	// Legacy "frame" in disabledStage1 is ignored; only ActionFavorite is disabled -> 10 bindings on 1 display.
	for i := 0; i < 5; i++ {
		StartListeners(nil)
	}
	require.Eventually(t, func() bool {
		return ch.setStage1Calls.Load() == 1
	}, time.Second, 5*time.Millisecond)
	assert.True(t, ch.IsStarted())
	assert.Equal(t, 10, ch.Stage1Count()) // 11 - ActionFavorite (legacy ActionFrame ignored)

	// 1b. Monitor hot-plug (1 -> 2 displays) fires registered onMonCountChanged callback
	// and drops Stage 1 bindings from 10 down to 8 (omitting Favorite, Block, Frame).
	src.mu.Lock()
	src.monitorCount = 2
	cb := src.onMonCountChanged
	src.mu.Unlock()
	require.NotNil(t, cb)
	cb(2)
	require.Eventually(t, func() bool {
		return ch.setStage1Calls.Load() == 2 && ch.Stage1Count() == 8
	}, time.Second, 5*time.Millisecond)

	// 2. MAIN-THREAD DEADLOCK REGRESSION TEST:
	// Block runScheduledReload inside SetStage1Bindings (simulating dispatch_sync(main_queue) holding svcMu),
	// then call StartListeners from the simulated main thread BEFORE releasing SetStage1Bindings!
	// If StartListeners touched svcMu, this would deadlock immediately.
	enteredMainSync := make(chan struct{})
	releaseMainSync := make(chan struct{})
	var blockOnce sync.Once
	ch.onSetStage1 = func() {
		blockOnce.Do(func() {
			close(enteredMainSync)
			<-releaseMainSync
		})
	}
	src.mu.Lock()
	src.monitorCount = 1
	src.disabledStage1 = nil // change config so ApplyConfig actually invokes SetStage1Bindings
	src.mu.Unlock()
	StartListeners(nil)
	<-enteredMainSync

	mainApplyDone := make(chan struct{})
	go func() {
		// Simulated Cocoa/Fyne main thread clicking Apply Changes while svcMu is held:
		src.mu.Lock()
		src.triggerPreset = string(keymap.TriggerCtrlAltSpace)
		src.powerHUDTimeout = 4.5
		src.mu.Unlock()
		StartListeners(nil)
		StartListeners(nil)
		close(mainApplyDone)
	}()

	select {
	case <-mainApplyDone:
	case <-time.After(time.Second):
		t.Fatal("DEADLOCK: StartListeners blocked on svcMu while background reload waited on main thread")
	}
	ch.onSetStage1 = nil
	close(releaseMainSync)

	require.Eventually(t, func() bool {
		return ch.setStage1Calls.Load() >= 4
	}, time.Second, 5*time.Millisecond)

	// Stale seq passed to runScheduledReload returns immediately without touching host
	beforeCalls := ch.setStage1Calls.Load()
	runScheduledReload(0, nil)
	assert.Equal(t, beforeCalls, ch.setStage1Calls.Load())

	// 3. Disabling global shortcuts stops the active host AND clears onMonCountChanged
	// so hot-plugging monitors while disabled does not wake or resurrect listeners.
	src.mu.Lock()
	src.shortcutsDisabled = true
	src.mu.Unlock()
	StartListeners(nil)
	require.Eventually(t, func() bool {
		return !ch.IsStarted()
	}, time.Second, 5*time.Millisecond)
	src.mu.Lock()
	assert.Nil(t, src.onMonCountChanged, "disabling shortcuts must clear monitor-count hook")
	src.shortcutsDisabled = false
	src.mu.Unlock()

	// Re-enabling shortcuts restores onMonCountChanged even when activeSvc already existed
	StartListeners(nil)
	require.Eventually(t, func() bool {
		src.mu.Lock()
		defer src.mu.Unlock()
		return ch.IsStarted() && src.onMonCountChanged != nil
	}, time.Second, 5*time.Millisecond)

	// StopListeners also clears onMonCountChanged so post-stop hot-plugs never resurrect activeSvc
	StopListeners()
	src.mu.Lock()
	assert.Nil(t, src.onMonCountChanged, "StopListeners must clear monitor-count hook")
	src.shortcutsDisabled = true
	src.mu.Unlock()

	// 4. Panic inside reload callback is recovered cleanly without crashing the process
	src.mu.Lock()
	src.panicOnRead = true
	src.mu.Unlock()
	StartListeners(nil)
	require.Eventually(t, func() bool {
		schedMu.Lock()
		defer schedMu.Unlock()
		return reloadTimer == nil
	}, time.Second, 5*time.Millisecond)

	// 5. Nil config source, immediate StopListeners while timer armed, & Stop error branch
	svcMu.Lock()
	getConfigSource = func() activeConfigSource { return nil }
	svcMu.Unlock()
	StartListeners(nil)
	require.Eventually(t, func() bool {
		schedMu.Lock()
		defer schedMu.Unlock()
		return reloadTimer == nil
	}, time.Second, 5*time.Millisecond)

	ch.StopErr = assert.AnError
	svcMu.Lock()
	getConfigSource = func() activeConfigSource {
		return &stubActiveSource{powerHUDEnabled: true}
	}
	svcMu.Unlock()
	StartListeners(nil)
	require.Eventually(t, func() bool { return ch.IsStarted() }, time.Second, 5*time.Millisecond)

	// Arm pending timer and immediately cancel via StopListeners
	StartListeners(nil)
	StopListeners()
}

func TestService_ErrorBranchesConfigEqualityAndPlatformFactory(t *testing.T) {
	assert.NotNil(t, newPlatformHost())
	assert.NotZero(t, getConfigSource)

	wp := fakehost.NewSpyWallpaperPort()
	clk := fakehost.NewFakeClock(time.Now())

	// 1. Start error
	hStartErr := fakehost.NewFakeHost()
	hStartErr.StartErr = assert.AnError
	svc1 := NewService(hStartErr, wp, clk)
	_, err := svc1.ApplyConfig(ServiceConfig{OSName: "windows"})
	assert.Error(t, err)

	// 2. SetStage1Bindings error + BindingFailures + SetStage2Trigger error
	hStageErr := fakehost.NewFakeHost()
	hStageErr.Stage1Fails = []native.BindingFailure{{Action: keymap.ActionNext, Reason: "busy"}}
	hStageErr.Stage1Err = assert.AnError
	svc2 := NewService(hStageErr, wp, clk)
	fails, err := svc2.ApplyConfig(ServiceConfig{OSName: "windows"})
	assert.Error(t, err)
	assert.Len(t, fails, 1)

	hStageErr.Stage1Err = nil
	hStageErr.TriggerErr = assert.AnError
	fails, err = svc2.ApplyConfig(ServiceConfig{OSName: "windows", PowerHUDEnabled: true})
	assert.Error(t, err)
	assert.Len(t, fails, 1)

	// 3. serviceConfigEqual same-len different-key & different-len DisabledStage1 map branches
	hStageErr.TriggerErr = nil
	_, err = svc2.ApplyConfig(ServiceConfig{
		OSName:         "windows",
		DisabledStage1: map[keymap.ActionID]bool{keymap.ActionFrame: true},
	})
	require.NoError(t, err)
	_, err = svc2.ApplyConfig(ServiceConfig{
		OSName:         "windows",
		DisabledStage1: map[keymap.ActionID]bool{keymap.ActionSync: true},
	})
	require.NoError(t, err)
	_, err = svc2.ApplyConfig(ServiceConfig{
		OSName:         "windows",
		DisabledStage1: nil,
	})
	require.NoError(t, err)
}

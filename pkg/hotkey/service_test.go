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
	clk := fakehost.NewFakeClock(time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC))

	svc := NewService(host, wp, clk)

	winCfg := ServiceConfig{
		OSName:          "windows",
		QuickBarEnabled: true,
		Stage2TriggerID: keymap.TriggerLeftModsTap,
		IdleTimeout:     4500 * time.Millisecond,
	}

	// Enable Quick Bar on Windows
	require.NoError(t, svc.ApplyConfig(winCfg))
	assert.True(t, host.Started)
	assert.True(t, host.TriggerOn)
	assert.Equal(t, keymap.TriggerLeftModsTap, host.TriggerID)

	// Re-applying identical config is a no-op (does not churn host trigger registrations)
	host.TriggerOn = false
	require.NoError(t, svc.ApplyConfig(winCfg))
	assert.False(t, host.TriggerOn, "identical ServiceConfig must skip redundant OS rebind")

	// Changing IdleTimeout alone triggers re-apply and updates controller timeout
	winCfg.IdleTimeout = 2500 * time.Millisecond
	require.NoError(t, svc.ApplyConfig(winCfg))
	assert.True(t, host.TriggerOn)

	// End-to-end flow: summon HUD (defaults to ALL on 2 displays) -> Tab to #1 -> Tab to #2 -> Crop Q -> Frame F -> Close
	host.Sink.OnStage2Trigger()
	assert.True(t, host.Stage2Armed)
	assert.Equal(t, -1, host.LastVM.TargetID)
	assert.True(t, host.LastVM.PerImageControlsDisabled)

	host.Sink.OnStage2Key(keymap.KeyTab) // #1 (ID 0)
	assert.Equal(t, 0, host.LastVM.TargetID)
	host.Sink.OnStage2Key(keymap.KeyTab) // #2 (ID 1)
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

	// macOS uses Option+Tab default trigger (also exercises IdleTimeout==0 -> DefaultIdleTimeout)
	macCfg := ServiceConfig{
		OSName:          "darwin",
		QuickBarEnabled: true,
	}
	require.NoError(t, svc.ApplyConfig(macCfg))
	require.NoError(t, svc.ApplyConfig(macCfg))
	assert.Equal(t, keymap.TriggerOptionTab, host.TriggerID)

	// Disabling Quick Bar stops the host cleanly; nil host is a safe no-op
	require.NoError(t, svc.ApplyConfig(ServiceConfig{QuickBarEnabled: false}))
	assert.False(t, host.Started)
	require.NoError(t, svc.Stop())

	nilHostSvc := NewService(nil, wp, clk)
	require.NoError(t, nilHostSvc.ApplyConfig(winCfg))
}

type stubActiveSource struct {
	mu              sync.Mutex
	quickBarEnabled bool
	triggerPreset   string
	powerHUDTimeout float64
	panicOnRead     bool
}

func (s *stubActiveSource) IsQuickBarShortcutEnabled() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.panicOnRead {
		panic("simulated config panic")
	}
	return s.quickBarEnabled
}
func (s *stubActiveSource) GetStage2TriggerPreset() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.triggerPreset
}
func (s *stubActiveSource) GetPowerHUDTimeoutSeconds() float64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.powerHUDTimeout == 0 {
		return wallpaper.DefaultPowerHUDTimeoutSeconds
	}
	return s.powerHUDTimeout
}
func (s *stubActiveSource) SnapshotHUDMonitors() []wallpaper.HUDMonitorSnapshot { return nil }
func (s *stubActiveSource) IsFocusModeActive() bool                             { return false }
func (s *stubActiveSource) IsFocusModeAllowed() bool                            { return true }
func (s *stubActiveSource) IsAskChilliAllowed() bool                            { return true }
func (s *stubActiveSource) ShouldShowQuickBarLabels() bool                      { return true }
func (s *stubActiveSource) RecordQuickBarAction()                               {}
func (s *stubActiveSource) QuickBarLabels() ([4]string, string, string) {
	return [4]string{"SCREENS", "CROP", "CYCLE / RATE", "MODES"}, "Hint", "Space"
}
func (s *stubActiveSource) IsFrameToggleShortcutAllowed() bool                  { return true }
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
func (s *stubActiveSource) EvictTuningCaches()                    {}
func (s *stubActiveSource) SyncMonitors(bool)                     {}
func (s *stubActiveSource) ToggleFocusMode() error                { return nil }
func (s *stubActiveSource) TriggerOpenSettings()                  {}
func (s *stubActiveSource) TriggerAskChilli(int, image.Rectangle) {}

type countingFakeHost struct {
	*fakehost.FakeHost
	setTriggerCalls atomic.Int32
	onSetTrigger    func()
}

func (c *countingFakeHost) SetStage2Trigger(enabled bool, preset keymap.Stage2TriggerID) error {
	c.setTriggerCalls.Add(1)
	if c.onSetTrigger != nil {
		c.onSetTrigger()
	}
	return c.FakeHost.SetStage2Trigger(enabled, preset)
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
		quickBarEnabled: true,
		powerHUDTimeout: 3.5,
	}

	schedMu.Lock()
	listenerDebounce = 25 * time.Millisecond
	schedMu.Unlock()
	svcMu.Lock()
	getConfigSource = func() activeConfigSource { return src }
	makeHostAdapter = func() native.HostAdapter { return ch }
	svcMu.Unlock()

	// 1. Fire 5 rapid StartListeners calls: must coalesce into strictly ONE SetStage2Trigger call!
	for i := 0; i < 5; i++ {
		StartListeners(nil)
	}
	require.Eventually(t, func() bool {
		return ch.setTriggerCalls.Load() == 1
	}, time.Second, 5*time.Millisecond)
	assert.True(t, ch.IsStarted())

	// 2. MAIN-THREAD DEADLOCK REGRESSION TEST:
	// Block runScheduledReload inside SetStage2Trigger (simulating dispatch_sync(main_queue) holding svcMu),
	// then call StartListeners from the simulated main thread BEFORE releasing SetStage2Trigger!
	enteredMainSync := make(chan struct{})
	releaseMainSync := make(chan struct{})
	var blockOnce sync.Once
	ch.onSetTrigger = func() {
		blockOnce.Do(func() {
			close(enteredMainSync)
			<-releaseMainSync
		})
	}
	src.mu.Lock()
	src.powerHUDTimeout = 4.0
	src.mu.Unlock()
	StartListeners(nil)
	<-enteredMainSync

	mainApplyDone := make(chan struct{})
	go func() {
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
	ch.onSetTrigger = nil
	close(releaseMainSync)

	require.Eventually(t, func() bool {
		return ch.setTriggerCalls.Load() >= 3
	}, time.Second, 5*time.Millisecond)

	// Stale seq passed to runScheduledReload returns immediately without touching host
	beforeCalls := ch.setTriggerCalls.Load()
	runScheduledReload(0, nil)
	assert.Equal(t, beforeCalls, ch.setTriggerCalls.Load())

	// 3. Disabling Quick Bar shortcut stops the active host cleanly
	src.mu.Lock()
	src.quickBarEnabled = false
	src.mu.Unlock()
	StartListeners(nil)
	require.Eventually(t, func() bool {
		return !ch.IsStarted()
	}, time.Second, 5*time.Millisecond)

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
		return &stubActiveSource{quickBarEnabled: true}
	}
	svcMu.Unlock()
	StartListeners(nil)
	require.Eventually(t, func() bool { return ch.IsStarted() }, time.Second, 5*time.Millisecond)

	// Arm pending timer and immediately cancel via StopListeners
	StartListeners(nil)
	StopListeners()

	// Exercise ApplyConfig error logging branch inside applyActiveListenersLocked
	ch.StopErr = nil
	ch.TriggerErr = assert.AnError
	svcMu.Lock()
	getConfigSource = func() activeConfigSource {
		return &stubActiveSource{quickBarEnabled: true}
	}
	svcMu.Unlock()
	beforeErrCalls := ch.setTriggerCalls.Load()
	StartListeners(nil)
	require.Eventually(t, func() bool {
		return ch.setTriggerCalls.Load() > beforeErrCalls
	}, time.Second, 5*time.Millisecond)
	StopListeners()
	ch.TriggerErr = nil
}

func TestService_ErrorBranchesAndPlatformFactory(t *testing.T) {
	assert.NotNil(t, newPlatformHost())
	assert.NotZero(t, getConfigSource)

	svcMu.Lock()
	initHostAdapterForEnvironment(false)
	prodHost := makeHostAdapter()
	initHostAdapterForEnvironment(true)
	testHost := makeHostAdapter()
	svcMu.Unlock()
	assert.NotNil(t, prodHost)
	assert.IsType(t, &fakehost.FakeHost{}, testHost)

	wp := fakehost.NewSpyWallpaperPort()
	clk := fakehost.NewFakeClock(time.Now())

	// 1. Start error
	hStartErr := fakehost.NewFakeHost()
	hStartErr.StartErr = assert.AnError
	svc1 := NewService(hStartErr, wp, clk)
	require.Error(t, svc1.ApplyConfig(ServiceConfig{OSName: "windows", QuickBarEnabled: true}))

	// 2. SetStage2Trigger error
	hTrigErr := fakehost.NewFakeHost()
	hTrigErr.TriggerErr = assert.AnError
	svc2 := NewService(hTrigErr, wp, clk)
	require.Error(t, svc2.ApplyConfig(ServiceConfig{OSName: "windows", QuickBarEnabled: true}))
}

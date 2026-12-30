package fakehost

import (
	"image"
	"sync"
	"time"

	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/core/keymap"
	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/native"
)

// FakeTimer is a deterministic timer driven by FakeClock.Advance.
type FakeTimer struct {
	mu       sync.Mutex
	deadline time.Time
	fn       func()
	stopped  bool
	fired    bool
}

func (t *FakeTimer) Stop() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.stopped || t.fired {
		return false
	}
	t.stopped = true
	return true
}

// FakeClock is a thread-safe manual clock for deterministic TDD tests.
type FakeClock struct {
	mu     sync.Mutex
	now    time.Time
	timers []*FakeTimer
}

func NewFakeClock(start time.Time) *FakeClock {
	return &FakeClock{now: start}
}

func (c *FakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *FakeClock) AfterFunc(d time.Duration, f func()) native.Timer {
	c.mu.Lock()
	defer c.mu.Unlock()
	tm := &FakeTimer{
		deadline: c.now.Add(d),
		fn:       f,
	}
	c.timers = append(c.timers, tm)
	return tm
}

// Advance moves the clock forward by d and fires all due timers in order.
func (c *FakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	target := c.now
	var toFire []func()
	remaining := c.timers[:0]
	for _, tm := range c.timers {
		tm.mu.Lock()
		if tm.stopped || tm.fired {
			tm.mu.Unlock()
			continue
		}
		if !tm.deadline.After(target) {
			tm.fired = true
			toFire = append(toFire, tm.fn)
			tm.mu.Unlock()
			continue
		}
		tm.mu.Unlock()
		remaining = append(remaining, tm)
	}
	c.timers = remaining
	c.mu.Unlock()

	for _, fn := range toFire {
		fn()
	}
}

// FakeHost is an in-memory HostAdapter test double.
type FakeHost struct {
	mu          sync.Mutex
	Caps        native.Capabilities
	Sink        native.EventSink
	Started     bool
	TriggerOn   bool
	TriggerID   keymap.Stage2TriggerID
	Stage2Armed bool
	ShowCount   int
	UpdateCount int
	HideCount   int
	LastVM      native.HUDViewModel
	Cursor      image.Point
	HasCursor   bool
	GridLabels  [9]string
	ArmErr      error
	UpdateErr   error
	StartErr    error
	StopErr     error
	TriggerErr  error
}

func NewFakeHost() *FakeHost {
	return &FakeHost{
		Caps:       native.CapModifierTapGate | native.CapStage2TriggerChord | native.CapNonActivatingHUD,
		HasCursor:  true,
		GridLabels: keymap.DefaultGridLabels(),
	}
}

func (h *FakeHost) Capabilities() native.Capabilities { return h.Caps }

func (h *FakeHost) IsStarted() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.Started
}

func (h *FakeHost) Start(sink native.EventSink) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.StartErr != nil {
		return h.StartErr
	}
	h.Sink = sink
	h.Started = true
	return nil
}

func (h *FakeHost) Stop() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.Started = false
	h.Stage2Armed = false
	return h.StopErr
}

func (h *FakeHost) SetStage2Trigger(enabled bool, preset keymap.Stage2TriggerID) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.TriggerErr != nil {
		return h.TriggerErr
	}
	h.TriggerOn = enabled
	h.TriggerID = preset
	return nil
}

func (h *FakeHost) ArmStage2AndShowHUD(vm native.HUDViewModel) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.ArmErr != nil {
		return h.ArmErr
	}
	h.Stage2Armed = true
	h.ShowCount++
	h.LastVM = vm
	return nil
}

func (h *FakeHost) UpdateHUD(vm native.HUDViewModel) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.UpdateErr != nil {
		return h.UpdateErr
	}
	h.UpdateCount++
	h.LastVM = vm
	return nil
}

func (h *FakeHost) DisarmStage2AndHideHUD() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.Stage2Armed = false
	h.HideCount++
	h.LastVM.Visible = false
	return nil
}

func (h *FakeHost) CursorAndGridLabels() (image.Point, bool, [9]string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.Cursor, h.HasCursor, h.GridLabels
}

// RecordedCall captures a single call made to SpyWallpaperPort.
type RecordedCall struct {
	Method    string
	MonitorID int
	Anchor    int
}

// SpyWallpaperPort records every WallpaperPort call for deterministic assertions.
type SpyWallpaperPort struct {
	mu               sync.Mutex
	Monitors         []native.MonitorSnapshot
	DarkTheme        bool
	FocusModeActive  bool
	FocusModeAllowed bool
	AskChilliAllowed bool
	ShowZoneLabels   bool
	QuickBarActions  int
	FrameToggleAllow bool
	TuningBusy       bool
	StatusText       string
	BlockTuning      func(method string, monitorID, anchor int) bool
	SnapshotCalls    int
	Calls            []RecordedCall
}

func NewSpyWallpaperPort(monitors ...native.MonitorSnapshot) *SpyWallpaperPort {
	return &SpyWallpaperPort{
		Monitors:         monitors,
		DarkTheme:        true,
		FocusModeAllowed: true,
		AskChilliAllowed: true,
		FrameToggleAllow: true,
	}
}

func (s *SpyWallpaperPort) record(method string, monitorID, anchor int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Calls = append(s.Calls, RecordedCall{Method: method, MonitorID: monitorID, Anchor: anchor})
}

func (s *SpyWallpaperPort) GetCalls() []RecordedCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]RecordedCall, len(s.Calls))
	copy(out, s.Calls)
	return out
}

func (s *SpyWallpaperPort) SetMonitors(monitors ...native.MonitorSnapshot) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Monitors = append([]native.MonitorSnapshot(nil), monitors...)
}

func (s *SpyWallpaperPort) SnapshotHUDMonitors() []native.MonitorSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.SnapshotCalls++
	out := make([]native.MonitorSnapshot, len(s.Monitors))
	copy(out, s.Monitors)
	return out
}

func (s *SpyWallpaperPort) IsDarkTheme() bool { s.mu.Lock(); defer s.mu.Unlock(); return s.DarkTheme }
func (s *SpyWallpaperPort) IsFocusModeActive() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.FocusModeActive
}
func (s *SpyWallpaperPort) IsFocusModeAllowed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.FocusModeAllowed
}
func (s *SpyWallpaperPort) IsAskChilliAllowed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.AskChilliAllowed
}
func (s *SpyWallpaperPort) ShouldShowQuickBarLabels() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ShowZoneLabels
}
func (s *SpyWallpaperPort) RecordQuickBarAction() {
	s.mu.Lock()
	s.QuickBarActions++
	s.mu.Unlock()
}
func (s *SpyWallpaperPort) QuickBarLabels() ([4]string, string, string) {
	return [4]string{"SCREENS", "CROP", "CYCLE / RATE", "MODES"}, "Press Tab or 1–2 for crop & frame", "Space"
}
func (s *SpyWallpaperPort) IsFrameToggleAllowed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.FrameToggleAllow
}
func (s *SpyWallpaperPort) IsTuningBusy() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.TuningBusy
}
func (s *SpyWallpaperPort) ProcessingStatusText() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.StatusText != "" {
		return s.StatusText
	}
	return "Processing, please wait..."
}

func (s *SpyWallpaperPort) SetNextWallpaper(id int)           { s.record("Next", id, 0) }
func (s *SpyWallpaperPort) SetPreviousWallpaper(id int)       { s.record("Prev", id, 0) }
func (s *SpyWallpaperPort) TriggerFavorite(id int)            { s.record("Favorite", id, 0) }
func (s *SpyWallpaperPort) DeleteCurrentImage(id int)         { s.record("Block", id, 0) }
func (s *SpyWallpaperPort) TogglePauseMonitor(id int)         { s.record("Pause", id, 0) }
func (s *SpyWallpaperPort) TriggerShuffle(id int)             { s.record("Shuffle", id, 0) }
func (s *SpyWallpaperPort) ViewCurrentImageOnWeb(id int)      { s.record("Info", id, 0) }
func (s *SpyWallpaperPort) DispatchToggleVirtualFrame(id int) { s.record("Frame", id, 0) }
func (s *SpyWallpaperPort) ToggleVirtualFrameAndWait(id int) bool {
	s.record("Frame", id, 0)
	s.mu.Lock()
	hook := s.BlockTuning
	s.mu.Unlock()
	if hook != nil {
		return hook("Frame", id, 0)
	}
	return true
}
func (s *SpyWallpaperPort) SetCropAnchor(id int, anchor int) { s.record("Anchor", id, anchor) }
func (s *SpyWallpaperPort) SetCropAnchorAndWait(id int, anchor int) bool {
	s.record("Anchor", id, anchor)
	s.mu.Lock()
	hook := s.BlockTuning
	s.mu.Unlock()
	if hook != nil {
		return hook("Anchor", id, anchor)
	}
	return true
}
func (s *SpyWallpaperPort) EvictTuningCaches() { s.record("EvictTuningCaches", -1, 0) }
func (s *SpyWallpaperPort) SyncMonitors()      { s.record("Sync", -1, 0) }
func (s *SpyWallpaperPort) ToggleFocusMode() {
	s.mu.Lock()
	s.FocusModeActive = !s.FocusModeActive
	s.mu.Unlock()
	s.record("FocusMode", -1, 0)
}
func (s *SpyWallpaperPort) OpenSettings() { s.record("Settings", -1, 0) }
func (s *SpyWallpaperPort) TriggerAskChilli(monitorID int, _ image.Rectangle) {
	s.record("AskChilli", monitorID, 0)
}

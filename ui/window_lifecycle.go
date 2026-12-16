package ui

import (
	"sync"
	"time"
)

const defaultBackgroundTransitionDelay = 120 * time.Millisecond

// windowLifecycleTracker coordinates foreground/background OS activation policy
// transitions (such as showing/hiding the macOS Dock icon) across all Spice windows.
//
// Invariants:
//   - Opening any tracked window immediately cancels pending background transitions
//     and transitions the app to foreground (Regular policy).
//   - Closing a window only schedules a background transition (Accessory policy) when
//     zero tracked windows remain open.
//   - Background transitions are deferred briefly and executed on the UI main thread
//     so Fyne/GLFW can finish destroying the closing native window viewport first,
//     and so rapid close->open transitions (e.g., EULA -> Splash) never flicker.
type windowLifecycleTracker struct {
	mu           sync.Mutex
	active       map[string]struct{}
	bgTimer      *time.Timer
	bgDelay      time.Duration
	toForeground func()
	toBackground func()
	dispatchMain func(func())
}

func newWindowLifecycleTracker(
	delay time.Duration,
	toForeground func(),
	toBackground func(),
	dispatchMain func(func()),
) *windowLifecycleTracker {
	if delay < 0 {
		delay = 0
	}
	return &windowLifecycleTracker{
		active:       make(map[string]struct{}),
		bgDelay:      delay,
		toForeground: toForeground,
		toBackground: toBackground,
		dispatchMain: dispatchMain,
	}
}

func (t *windowLifecycleTracker) open(token string) {
	if t == nil || token == "" {
		return
	}
	t.mu.Lock()
	if t.bgTimer != nil {
		t.bgTimer.Stop()
		t.bgTimer = nil
	}
	t.active[token] = struct{}{}
	fg := t.toForeground
	t.mu.Unlock()

	if fg != nil {
		fg()
	}
}

func (t *windowLifecycleTracker) close(token string) {
	if t == nil || token == "" {
		return
	}
	t.mu.Lock()
	delete(t.active, token)
	if len(t.active) > 0 {
		t.mu.Unlock()
		return
	}
	syncFire := t.scheduleBackgroundLocked(t.bgDelay)
	t.mu.Unlock()

	if syncFire != nil {
		syncFire()
	}
}

func (t *windowLifecycleTracker) ensureBackgroundIfIdle() {
	if t == nil {
		return
	}
	t.mu.Lock()
	if len(t.active) > 0 {
		t.mu.Unlock()
		return
	}
	bg := t.toBackground
	syncFire := t.scheduleBackgroundLocked(t.bgDelay)
	t.mu.Unlock()

	if bg != nil {
		bg()
	}
	if syncFire != nil {
		syncFire()
	}
}

func (t *windowLifecycleTracker) scheduleBackgroundLocked(delay time.Duration) func() {
	if t.bgTimer != nil {
		t.bgTimer.Stop()
		t.bgTimer = nil
	}
	var timer *time.Timer
	fire := func() {
		run := func() {
			t.mu.Lock()
			if timer != nil && t.bgTimer == timer {
				t.bgTimer = nil
			}
			idle := len(t.active) == 0
			bg := t.toBackground
			t.mu.Unlock()
			if idle && bg != nil {
				bg()
			}
		}
		if t.dispatchMain != nil {
			t.dispatchMain(run)
		} else {
			run()
		}
	}
	if delay == 0 {
		return fire
	}
	timer = time.AfterFunc(delay, fire)
	t.bgTimer = timer
	return nil
}

func (t *windowLifecycleTracker) hasActive() bool {
	if t == nil {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.active) > 0
}

func (t *windowLifecycleTracker) activeCount() int {
	if t == nil {
		return 0
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.active)
}

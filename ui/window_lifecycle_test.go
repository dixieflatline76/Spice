package ui

import (
	"sync/atomic"
	"testing"
	"time"

	"fyne.io/fyne/v2/test"
	"github.com/dixieflatline76/Spice/v3/pkg/ui"
	"github.com/dixieflatline76/Spice/v3/pkg/ui/schema"
	"github.com/dixieflatline76/Spice/v3/pkg/ui/setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWindowLifecycleTracker_SingleAndOverlappingWindows(t *testing.T) {
	var fgCalls, bgCalls, dispatchCalls atomic.Int32
	bgDone := make(chan struct{}, 4)

	tr := newWindowLifecycleTracker(
		15*time.Millisecond,
		func() { fgCalls.Add(1) },
		func() {
			bgCalls.Add(1)
			bgDone <- struct{}{}
		},
		func(fn func()) {
			dispatchCalls.Add(1)
			fn()
		},
	)

	// Nil / empty token safety guards.
	var nilTracker *windowLifecycleTracker
	nilTracker.open("x")
	nilTracker.close("x")
	nilTracker.ensureBackgroundIfIdle()
	assert.False(t, nilTracker.hasActive())
	assert.Equal(t, 0, nilTracker.activeCount())
	tr.open("")
	tr.close("")
	assert.Equal(t, int32(0), fgCalls.Load())

	// Open Preferences -> foreground, activeCount=1.
	tr.open("prefs")
	assert.True(t, tr.hasActive())
	assert.Equal(t, 1, tr.activeCount())
	assert.Equal(t, int32(1), fgCalls.Load())

	// Re-opening same token is idempotent for active count.
	tr.open("prefs")
	assert.Equal(t, 1, tr.activeCount())
	assert.Equal(t, int32(2), fgCalls.Load())

	// Open About while Preferences is open -> activeCount=2.
	tr.open("about")
	assert.Equal(t, 2, tr.activeCount())

	// Closing About must NOT transition to background while Preferences is open.
	tr.close("about")
	assert.Equal(t, 1, tr.activeCount())
	time.Sleep(40 * time.Millisecond)
	assert.Equal(t, int32(0), bgCalls.Load(), "must stay foreground while another window is open")

	// Closing Preferences (last window) schedules background transition on main thread.
	tr.close("prefs")
	assert.False(t, tr.hasActive())
	select {
	case <-bgDone:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("timed out waiting for deferred background transition")
	}
	assert.Equal(t, int32(1), bgCalls.Load())
	assert.Equal(t, int32(1), dispatchCalls.Load())
}

func TestWindowLifecycleTracker_RapidCloseOpenCancelsBackground(t *testing.T) {
	var bgCalls atomic.Int32
	bgDone := make(chan struct{}, 2)

	tr := newWindowLifecycleTracker(
		40*time.Millisecond,
		func() {},
		func() {
			bgCalls.Add(1)
			bgDone <- struct{}{}
		},
		func(fn func()) { fn() },
	)

	// Simulate EULA closing and Splash opening immediately afterward.
	tr.open("eula")
	tr.close("eula")
	tr.open("splash")

	time.Sleep(80 * time.Millisecond)
	assert.Equal(t, int32(0), bgCalls.Load(), "reopening before delay must cancel pending background transition")

	// Now close Splash -> should transition cleanly once.
	tr.close("splash")
	select {
	case <-bgDone:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("timed out waiting for background transition after splash close")
	}
	assert.Equal(t, int32(1), bgCalls.Load())
}

func TestWindowLifecycleTracker_EnsureBackgroundIfIdle(t *testing.T) {
	var bgCalls atomic.Int32
	bgDone := make(chan struct{}, 4)

	tr := newWindowLifecycleTracker(
		10*time.Millisecond,
		func() {},
		func() {
			bgCalls.Add(1)
			bgDone <- struct{}{}
		},
		nil, // nil dispatchMain executes directly
	)

	// When idle (e.g., App Store headless startup), ensureBackgroundIfIdle transitions immediately
	// plus performs one deferred safety check.
	tr.ensureBackgroundIfIdle()
	require.GreaterOrEqual(t, bgCalls.Load(), int32(1))
	select {
	case <-bgDone:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("timed out waiting for immediate background call")
	}
	select {
	case <-bgDone:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("timed out waiting for deferred background safety call")
	}
	assert.Equal(t, int32(2), bgCalls.Load())

	// When a window IS open (e.g., startup splash), ensureBackgroundIfIdle must be a no-op.
	tr.open("splash")
	before := bgCalls.Load()
	tr.ensureBackgroundIfIdle()
	time.Sleep(30 * time.Millisecond)
	assert.Equal(t, before, bgCalls.Load())

	// Zero / negative delay clamps to 0 and runs synchronously on close.
	syncTr := newWindowLifecycleTracker(-5*time.Millisecond, func() {}, func() { bgCalls.Add(1) }, nil)
	syncTr.open("w")
	syncTr.close("w")
	assert.Equal(t, before+1, bgCalls.Load())
}

type countingOS struct {
	spyOS
	fg atomic.Int32
	bg atomic.Int32
}

func (c *countingOS) TransformToForeground() { c.fg.Add(1) }
func (c *countingOS) TransformToBackground() { c.bg.Add(1) }

type stubPrefsCloseListenerPlugin struct {
	closedCalls atomic.Int32
}

func (s *stubPrefsCloseListenerPlugin) ID() string                         { return "StubClose" }
func (s *stubPrefsCloseListenerPlugin) Name() string                       { return "StubClose" }
func (s *stubPrefsCloseListenerPlugin) Init(ui.PluginManager)              {}
func (s *stubPrefsCloseListenerPlugin) Activate()                          {}
func (s *stubPrefsCloseListenerPlugin) Deactivate()                        {}
func (s *stubPrefsCloseListenerPlugin) CreateTrayMenu() *schema.MenuSchema { return nil }
func (s *stubPrefsCloseListenerPlugin) CreatePrefsSchema(setting.SettingsManager) *schema.TabsSchema {
	return nil
}
func (s *stubPrefsCloseListenerPlugin) OnPreferencesClosed() { s.closedCalls.Add(1) }

func TestSpiceApp_WindowLifecycleDelegation(t *testing.T) {
	app := test.NewApp()
	defer app.Quit()

	cos := &countingOS{}
	closePlugin := &stubPrefsCloseListenerPlugin{}
	sa := &SpiceApp{
		App:     app,
		os:      cos,
		plugins: []ui.Plugin{closePlugin},
	}

	// Override delay on the lazily created tracker for fast deterministic testing.
	tr := sa.lifecycleTracker()
	require.NotNil(t, tr)
	tr.mu.Lock()
	tr.bgDelay = 0
	tr.dispatchMain = func(fn func()) { fn() }
	tr.mu.Unlock()

	sa.ensureBackgroundIfIdle()
	assert.Equal(t, int32(2), cos.bg.Load())

	// Non-prefs window close does not notify PreferencesCloseListener
	sa.beginForegroundWindow("about")
	sa.endForegroundWindow("about")
	assert.Equal(t, int32(0), closePlugin.closedCalls.Load())

	// Prefs window close notifies PreferencesCloseListener
	sa.beginForegroundWindow("prefs")
	assert.Equal(t, int32(2), cos.fg.Load())
	sa.endForegroundWindow("prefs")
	assert.Equal(t, int32(1), closePlugin.closedCalls.Load())
	assert.Equal(t, int32(4), cos.bg.Load())

	// Nil SpiceApp safety.
	var nilApp *SpiceApp
	assert.Nil(t, nilApp.lifecycleTracker())
	nilApp.beginForegroundWindow("prefs")
	nilApp.endForegroundWindow("prefs")
	nilApp.ensureBackgroundIfIdle()
}

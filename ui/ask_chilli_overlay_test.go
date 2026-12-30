package ui

import (
	"context"
	"errors"
	"image"
	"testing"
	"time"

	"github.com/dixieflatline76/Spice/v3/asset"
	pkgui "github.com/dixieflatline76/Spice/v3/pkg/ui"
	"github.com/dixieflatline76/Spice/v3/pkg/ui/schema"
	"github.com/dixieflatline76/Spice/v3/pkg/ui/setting"
	"github.com/dixieflatline76/Spice/v3/ui/chillihost"
	"github.com/dixieflatline76/Spice/v3/ui/chillirender"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type failingOverlayHost struct {
	*chillihost.FakeHost
}

func (f *failingOverlayHost) Start(_ chillihost.EventCallbacks) error {
	return errors.New("simulated host start failure")
}

type stubDeactivatePlugin struct {
	deactivated bool
}

func (s *stubDeactivatePlugin) ID() string                         { return "stub" }
func (s *stubDeactivatePlugin) Name() string                       { return "Stub" }
func (s *stubDeactivatePlugin) Activate()                          {}
func (s *stubDeactivatePlugin) Deactivate()                        { s.deactivated = true }
func (s *stubDeactivatePlugin) CreateTrayMenu() *schema.MenuSchema { return nil }
func (s *stubDeactivatePlugin) CreatePrefsSchema(setting.SettingsManager) *schema.TabsSchema {
	return nil
}
func (s *stubDeactivatePlugin) Init(pkgui.PluginManager) {}

func TestAskChilliOverlay_NativeLifecycleEventsHitTestingAndAnim(t *testing.T) {
	fake := chillihost.NewFakeHost()
	origFactory := askChilliHostFactory
	t.Cleanup(func() { askChilliHostFactory = origFactory })
	askChilliHostFactory = func() chillihost.OverlayHost { return fake }

	sa := &SpiceApp{
		assetMgr: asset.NewManager(),
	}
	sa.darkThemeCached.Store(true)
	sa.darkThemeInit.Store(true)

	execCh := make(chan pkgui.AskChilliEval, 2)
	blockExec := make(chan struct{})
	spec := pkgui.AskChilliPopupSpec{
		DefaultMonitorID: 0,
		SpawnBounds:      image.Rect(0, 0, 3440, 1440),
		Displays: []pkgui.AskChilliDisplayTarget{
			{MonitorID: 0, DisplayNumber: 1},
			{MonitorID: 1, DisplayNumber: 2},
		},
		EvaluateFast: makeStubAskChilliEvaluator(),
		Execute: func(_ context.Context, eval pkgui.AskChilliEval) (string, error) {
			execCh <- eval
			<-blockExec
			return "OK", nil
		},
	}

	// Nil safety
	var nilSA *SpiceApp
	nilSA.ShowAskChilliPopup(spec)
	nilSA.closeAskChilliOverlay()
	assert.Empty(t, loadChilliSprites(nil))
	assert.Empty(t, loadChilliSpritesWith(func(name string) ([]byte, error) {
		if name == "chilli_idle.gif" {
			return nil, errors.New("missing")
		}
		return []byte("invalid-gif"), nil
	}))

	// Host start error handling
	_, startErr := newAskChilliOverlayController(sa.assetMgr, nil, &failingOverlayHost{FakeHost: chillihost.NewFakeHost()})
	assert.Error(t, startErr)
	askChilliHostFactory = func() chillihost.OverlayHost {
		return &failingOverlayHost{FakeHost: chillihost.NewFakeHost()}
	}
	saFail := &SpiceApp{assetMgr: sa.assetMgr}
	saFail.ShowAskChilliPopup(spec)
	assert.Nil(t, saFail.askChilliOverlay)
	askChilliHostFactory = func() chillihost.OverlayHost { return fake }

	// Open overlay via SpiceApp port
	sa.ShowAskChilliPopup(spec)
	require.NotNil(t, sa.askChilliOverlay)
	ctrl := sa.askChilliOverlay
	ctrl.mu.Lock()
	ctrl.animTickInterval = 10 * time.Millisecond
	ctrl.caretBlinkInterval = 20 * time.Millisecond
	ctrl.mu.Unlock()
	ctrl.startAnimLoop()
	assert.True(t, ctrl.visible.Load())
	assert.Greater(t, fake.LastPixW, 600)

	// Exercise keyboard callbacks: Text, MoveCursor, Backspace, Delete, SelectAll, Copy, Cut, Paste, Tab, VerticalArrow
	cb := fake.Callbacks
	cb.OnText("what can you do?")
	assert.Equal(t, "what can you do?", ctrl.vm.Snapshot().Input)
	assert.Equal(t, -1, ctrl.vm.Snapshot().SelectedRow)
	cb.OnVerticalArrow(1)
	assert.Equal(t, 0, ctrl.vm.Snapshot().SelectedRow)
	cb.OnVerticalArrow(1)
	assert.Equal(t, 1, ctrl.vm.Snapshot().SelectedRow)
	cb.OnCopy()
	assert.Equal(t, "what can you do?", fake.ReadClipboard())
	cb.OnSelectAll()
	cb.OnCut()
	assert.Empty(t, ctrl.vm.Snapshot().Input)
	fake.WriteClipboard("cyberpunk 2077x")
	cb.OnPaste()
	cb.OnMoveCursor(-1, false)
	cb.OnDeleteForward()
	cb.OnBackspace(false)
	assert.Equal(t, "cyberpunk 207", ctrl.vm.Snapshot().Input)
	cb.OnText("7")
	cb.OnTab(false) // #1 -> #2
	assert.Equal(t, "#2", ctrl.vm.Snapshot().TargetChip)

	// Exercise pointer hover & click across zones (Input, TargetBadge, Help Drawer Row, Outside)
	assert.Equal(t, chillihost.CursorIBeam, cb.OnPointerMove(float64(chillirender.ShadowPadX)+120, float64(chillirender.ShadowPadTop)+24))
	cb.OnPointerDown(float64(chillirender.ShadowPadX)+120, float64(chillirender.ShadowPadTop)+24)
	assert.Equal(t, chillihost.CursorHand, cb.OnPointerMove(float64(chillirender.ShadowPadX+chillirender.CardLogicalWidth)-30, float64(chillirender.ShadowPadTop)+25))
	cb.OnPointerDown(float64(chillirender.ShadowPadX+chillirender.CardLogicalWidth)-30, float64(chillirender.ShadowPadTop)+25)
	assert.Equal(t, "ALL", ctrl.vm.Snapshot().TargetChip)
	assert.Equal(t, chillihost.CursorArrow, cb.OnPointerMove(2, 2))

	// Open "what can you do?" drawer and click row 0 to fill prompt
	ctrl.vm.OnTextChanged("what can you do?")
	row0Y := float64(chillirender.ShadowPadTop + chillirender.HeaderLogicalH + 1 + chillirender.DrawerHeaderH + 16)
	assert.Equal(t, chillihost.CursorHand, cb.OnPointerMove(float64(chillirender.ShadowPadX)+140, row0Y))
	cb.OnPointerDown(float64(chillirender.ShadowPadX)+140, row0Y)
	assert.Contains(t, ctrl.vm.Snapshot().Input, "Monet water lilies")

	// Shift+Submit toggles persist; plain Submit starts async execution
	cb.OnSubmit(true)
	assert.True(t, ctrl.vm.Snapshot().ForcePersist)
	cb.OnSubmit(false)

	select {
	case eval := <-execCh:
		assert.Contains(t, eval.Plan, "add:")
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for overlay Submit execution")
	}

	ctrl.mu.Lock()
	ctrl.shimmerPhase = 0.98
	ctrl.mu.Unlock()
	time.Sleep(130 * time.Millisecond)
	close(blockExec)

	require.Eventually(t, func() bool {
		return !ctrl.visible.Load()
	}, 2*time.Second, 15*time.Millisecond)

	// Re-open with empty SpawnBounds, test Escape & FocusLost / OutsideClick dismissal, then clean shutdown
	emptyBoundsSpec := spec
	emptyBoundsSpec.SpawnBounds = image.Rectangle{}
	sa.ShowAskChilliPopup(emptyBoundsSpec)
	assert.True(t, ctrl.visible.Load())
	cb.OnPointerDown(1, 1)
	assert.False(t, ctrl.visible.Load())

	sa.ShowAskChilliPopup(spec)
	cb.OnFocusLost()
	assert.False(t, ctrl.visible.Load())

	sa.ShowAskChilliPopup(spec)
	cb.OnEscape()
	assert.False(t, ctrl.visible.Load())

	stubPlug := &stubDeactivatePlugin{}
	sa.plugins = []pkgui.Plugin{stubPlug}
	sa.deactivateAllPlugins()
	assert.True(t, stubPlug.deactivated)
	assert.True(t, fake.Closed)
}

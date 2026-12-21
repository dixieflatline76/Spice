//go:build windows && hotkey_integration

package windows

import (
	"image"
	"testing"

	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/core/keymap"
	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/native"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type noopSink struct{}

func (noopSink) OnStage1Action(keymap.ActionID) {}
func (noopSink) OnStage2Trigger()               {}
func (noopSink) OnStage2Key(keymap.PhysicalKey) {}
func (noopSink) OnOutsideClick()                {}
func (noopSink) OnAppFocusChanged()             {}

func TestHost_WindowsLifecycleAndLayeredHUD(t *testing.T) {
	h := NewHost()
	require.NoError(t, h.Start(noopSink{}))
	defer func() { _ = h.Stop() }()

	_, err := h.SetStage1Bindings([]native.Stage1Binding{
		{Action: keymap.ActionNext, Key: keymap.KeyNext, WinVK: 0x27},
	})
	require.NoError(t, err)
	require.NoError(t, h.SetStage2Trigger(true, keymap.TriggerLeftModsTap))

	pt, ok, labels := h.CursorAndGridLabels()
	assert.True(t, ok)
	assert.NotEmpty(t, labels[0])
	_ = pt

	vm := native.HUDViewModel{
		Visible:      true,
		DarkTheme:    true,
		SpawnBounds:  image.Rect(0, 0, 1920, 1080),
		GridLabels:   labels,
		IdleFraction: 1.0,
	}
	require.NoError(t, h.ArmStage2AndShowHUD(vm))
	require.NoError(t, h.UpdateHUD(vm))
	require.NoError(t, h.DisarmStage2AndHideHUD())
}

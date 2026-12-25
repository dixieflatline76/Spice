//go:build linux

package linux

import (
	"testing"

	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/core/keymap"
	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/native"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLinuxStubHost(t *testing.T) {
	h := NewHost()
	assert.Equal(t, native.Capabilities(0), h.Capabilities())
	require.NoError(t, h.Start(nil))
	_, err := h.SetStage1Bindings(nil)
	require.NoError(t, err)
	require.NoError(t, h.SetStage2Trigger(true, keymap.TriggerCtrlAltBackslash))
	require.NoError(t, h.ArmStage2AndShowHUD(native.HUDViewModel{}))
	require.NoError(t, h.UpdateHUD(native.HUDViewModel{}))
	require.NoError(t, h.DisarmStage2AndHideHUD())
	_, ok, labels := h.CursorAndGridLabels()
	assert.False(t, ok)
	assert.Equal(t, keymap.DefaultGridLabels(), labels)
	require.NoError(t, h.Stop())
}

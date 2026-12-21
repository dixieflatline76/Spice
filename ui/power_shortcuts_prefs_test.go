package ui

import (
	"testing"

	"fyne.io/fyne/v2/test"
	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/core/keymap"
	"github.com/stretchr/testify/assert"
)

func TestSpiceApp_IsDarkTheme(t *testing.T) {
	var nilApp *SpiceApp
	assert.True(t, nilApp.IsDarkTheme())

	emptyApp := &SpiceApp{}
	assert.True(t, emptyApp.IsDarkTheme())

	a := test.NewApp()
	defer a.Quit()
	sa := &SpiceApp{App: a}
	// Just assert it runs cleanly against a live Fyne test app without panicking
	_ = sa.IsDarkTheme()
}

func TestStage2TriggerLabel_AllPresetsLocalized(t *testing.T) {
	for _, osName := range []string{"darwin", "windows", "linux"} {
		for _, p := range keymap.Stage2TriggerPresets(osName) {
			got := stage2TriggerLabel(p.ID)
			assert.NotEmpty(t, got)
			assert.NotEqual(t, string(p.ID), got)
		}
	}
	assert.Equal(t, "custom_unknown", stage2TriggerLabel("custom_unknown"))
}

package wallpaper

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConfig_PowerShortcutsDefaultsAndSaveReloadRoundTrip(t *testing.T) {
	prefs := NewMockPreferences()
	cfg := newConfig(prefs, DefaultEditionPolicy())

	// Defaults: PowerHUD enabled by default, all Stage 1 actions enabled by default
	assert.True(t, cfg.IsPowerHUDEnabled())
	assert.Equal(t, "", cfg.GetStage2TriggerPreset())
	assert.Empty(t, cfg.GetTier1DisabledActions())
	assert.True(t, cfg.IsTier1ActionEnabled("next"))
	assert.True(t, cfg.IsTier1ActionEnabled("frame"))
	assert.True(t, cfg.IsTier1ActionEnabled("favorite"))
	assert.True(t, cfg.IsTier1ActionEnabled("block"))

	// Mutate & persist through c.save()
	cfg.SetPowerHUDEnabled(false)
	cfg.SetStage2TriggerPreset("ctrl_alt_backslash")
	cfg.SetTier1ActionEnabled("favorite", false)
	cfg.SetTier1ActionEnabled("block", false)
	cfg.SetTier1ActionEnabled("FAVORITE", false) // deduplicated
	cfg.SetTier1ActionEnabled("", false)         // ignored

	assert.False(t, cfg.IsPowerHUDEnabled())
	assert.Equal(t, "ctrl_alt_backslash", cfg.GetStage2TriggerPreset())
	assert.Equal(t, []string{"block", "favorite"}, cfg.GetTier1DisabledActions())
	assert.False(t, cfg.IsTier1ActionEnabled("favorite"))
	assert.False(t, cfg.IsTier1ActionEnabled("block"))
	assert.True(t, cfg.IsTier1ActionEnabled("frame"))

	// Reload fresh Config from the same Preferences to verify c.save() clone preserved every field!
	reloaded := newConfig(prefs, DefaultEditionPolicy())
	assert.False(t, reloaded.IsPowerHUDEnabled(), "PowerHUDEnabled=false must survive save/reload")
	assert.Equal(t, "ctrl_alt_backslash", reloaded.GetStage2TriggerPreset())
	assert.Equal(t, []string{"block", "favorite"}, reloaded.GetTier1DisabledActions())

	// Re-enabling removes from disabled slice cleanly
	reloaded.SetTier1ActionEnabled("favorite", true)
	assert.Equal(t, []string{"block"}, reloaded.GetTier1DisabledActions())
	assert.True(t, reloaded.IsTier1ActionEnabled("favorite"))

	// Nil receiver and zero-struct unset-default guards
	assert.True(t, (&Config{}).IsPowerHUDEnabled())
	var nilCfg *Config
	assert.True(t, nilCfg.IsPowerHUDEnabled())
	assert.Equal(t, "", nilCfg.GetStage2TriggerPreset())
	assert.Nil(t, nilCfg.GetTier1DisabledActions())
	assert.True(t, nilCfg.IsTier1ActionEnabled("frame"))
	nilCfg.SetPowerHUDEnabled(false)
	nilCfg.SetStage2TriggerPreset("x")
	nilCfg.SetTier1ActionEnabled("frame", false)

	// Plugin delegates work cleanly
	wp := &Plugin{cfg: reloaded}
	wp.SetPowerHUDEnabled(true)
	assert.True(t, wp.IsPowerHUDEnabled())
	wp.SetStage2TriggerPreset("option_tab")
	assert.Equal(t, "option_tab", wp.GetStage2TriggerPreset())
	wp.SetTier1ActionEnabled("block", true)
	assert.True(t, wp.IsTier1ActionEnabled("block"))
	require.Empty(t, wp.GetTier1DisabledActions())
}

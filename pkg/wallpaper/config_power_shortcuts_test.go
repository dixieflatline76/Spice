package wallpaper

import (
	"image"
	"math"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dixieflatline76/Spice/v3/util"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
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
	assert.False(t, nilCfg.GetShortcutsDisabled())
	nilCfg.SetShortcutsDisabled(true)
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

	// Unified Quick Bar shortcut toggle (IsQuickBarShortcutEnabled / SetQuickBarShortcutEnabled)
	var nilWP *Plugin
	assert.True(t, nilWP.IsQuickBarShortcutEnabled())
	nilWP.SetQuickBarShortcutEnabled(true)
	assert.True(t, nilCfg.IsQuickBarShortcutEnabled())
	nilCfg.SetQuickBarShortcutEnabled(true)

	wp.SetQuickBarShortcutEnabled(false)
	assert.False(t, wp.IsQuickBarShortcutEnabled())
	assert.True(t, wp.GetShortcutsDisabled())
	assert.False(t, wp.IsPowerHUDEnabled())

	reloadedQBOff := newConfig(prefs, DefaultEditionPolicy())
	assert.False(t, reloadedQBOff.IsQuickBarShortcutEnabled())

	wp.SetQuickBarShortcutEnabled(true)
	assert.True(t, wp.IsQuickBarShortcutEnabled())
	assert.False(t, wp.GetShortcutsDisabled())
	assert.True(t, wp.IsPowerHUDEnabled())

	reloadedQBOn := newConfig(prefs, DefaultEditionPolicy())
	assert.True(t, reloadedQBOn.IsQuickBarShortcutEnabled())
}

func TestConfig_PowerHUDTimeoutSeconds_ClampingSnappingAndReload(t *testing.T) {
	// Default on nil and zero-value Config
	var nilCfg *Config
	assert.Equal(t, DefaultPowerHUDTimeoutSeconds, nilCfg.GetPowerHUDTimeoutSeconds())
	nilCfg.SetPowerHUDTimeoutSeconds(4.0) // safe no-op
	assert.Equal(t, DefaultPowerHUDTimeoutSeconds, (&Config{}).GetPowerHUDTimeoutSeconds())

	prefs := NewMockPreferences()
	cfg := newConfig(prefs, DefaultEditionPolicy())
	assert.Equal(t, 3.5, cfg.GetPowerHUDTimeoutSeconds())

	// Unset / non-positive / non-finite -> default 3.5
	for _, raw := range []float64{0, -1.0, math.NaN(), math.Inf(1), math.Inf(-1)} {
		cfg.SetPowerHUDTimeoutSeconds(raw)
		assert.Equal(t, 3.5, cfg.GetPowerHUDTimeoutSeconds(), "raw=%v should fall back to default 3.5", raw)
	}

	// Positive below minimum -> clamps to 2.0
	for _, raw := range []float64{0.5, 1.0, 1.9} {
		cfg.SetPowerHUDTimeoutSeconds(raw)
		assert.Equal(t, 2.0, cfg.GetPowerHUDTimeoutSeconds(), "raw=%v should clamp to 2.0", raw)
	}

	// Above maximum -> clamps to 5.0
	cfg.SetPowerHUDTimeoutSeconds(9.0)
	assert.Equal(t, 5.0, cfg.GetPowerHUDTimeoutSeconds())

	// Off-grid values snap to nearest 0.5
	cfg.SetPowerHUDTimeoutSeconds(3.24)
	assert.Equal(t, 3.0, cfg.GetPowerHUDTimeoutSeconds())
	cfg.SetPowerHUDTimeoutSeconds(3.26)
	assert.Equal(t, 3.5, cfg.GetPowerHUDTimeoutSeconds())

	// Persist 4.5 and reload from fresh Config
	cfg.SetPowerHUDTimeoutSeconds(4.5)
	assert.Equal(t, 4.5, cfg.GetPowerHUDTimeoutSeconds())
	reloaded := newConfig(prefs, DefaultEditionPolicy())
	assert.Equal(t, 4.5, reloaded.GetPowerHUDTimeoutSeconds())

	// Plugin delegates
	wp := &Plugin{cfg: reloaded}
	assert.Equal(t, 4.5, wp.GetPowerHUDTimeoutSeconds())
	wp.SetPowerHUDTimeoutSeconds(2.5)
	assert.Equal(t, 2.5, wp.GetPowerHUDTimeoutSeconds())
}

func TestConfig_QuickBarStyleAndGraduation(t *testing.T) {
	var nilCfg *Config
	assert.Equal(t, QuickBarStyleAuto, nilCfg.GetQuickBarStyleMode())
	assert.Equal(t, 0, nilCfg.GetQuickBarUseCount())
	assert.True(t, nilCfg.ShouldShowQuickBarLabels())
	nilCfg.SetQuickBarStyleMode(QuickBarStyleCompact)
	nilCfg.RecordQuickBarAction()

	var nilWP *Plugin
	assert.Equal(t, QuickBarStyleAuto, nilWP.GetQuickBarStyleMode())
	assert.True(t, nilWP.ShouldShowQuickBarLabels())
	nilWP.SetQuickBarStyleMode(QuickBarStyleCompact)
	nilWP.RecordQuickBarAction()

	assert.Len(t, GetQuickBarStyleOptions(), 3)
	assert.Equal(t, QuickBarStyleAuto.String(), QuickBarStyleMode(99).String())

	prefs := NewMockPreferences()
	cfg := newConfig(prefs, DefaultEditionPolicy())
	assert.Equal(t, QuickBarStyleAuto, cfg.GetQuickBarStyleMode())
	assert.True(t, cfg.ShouldShowQuickBarLabels())

	// Out-of-range style clamps to Auto
	cfg.SetQuickBarStyleMode(QuickBarStyleMode(-5))
	assert.Equal(t, QuickBarStyleAuto, cfg.GetQuickBarStyleMode())
	cfg.SetQuickBarStyleMode(QuickBarStyleMode(42))
	assert.Equal(t, QuickBarStyleAuto, cfg.GetQuickBarStyleMode())

	// Auto mode graduates cleanly on the 15th completed Quick Bar action
	for i := 0; i < QuickBarGraduationUses-1; i++ {
		cfg.RecordQuickBarAction()
		assert.True(t, cfg.ShouldShowQuickBarLabels(), "use %d should still show labels", i+1)
	}
	cfg.RecordQuickBarAction() // 15th action
	assert.Equal(t, QuickBarGraduationUses, cfg.GetQuickBarUseCount())
	assert.False(t, cfg.ShouldShowQuickBarLabels(), "15th use must graduate Auto mode to compact")
	cfg.RecordQuickBarAction() // 16th action skips extra SetInt
	assert.Equal(t, QuickBarGraduationUses+1, cfg.GetQuickBarUseCount())

	// Explicit Labeled mode overrides graduation; Compact mode hides labels immediately
	cfg.SetQuickBarStyleMode(QuickBarStyleLabeled)
	assert.True(t, cfg.ShouldShowQuickBarLabels())
	reloaded := newConfig(prefs, DefaultEditionPolicy())
	assert.Equal(t, QuickBarStyleLabeled, reloaded.GetQuickBarStyleMode())
	assert.Equal(t, QuickBarGraduationUses, reloaded.GetQuickBarUseCount())
	assert.True(t, reloaded.ShouldShowQuickBarLabels())

	reloaded.SetQuickBarStyleMode(QuickBarStyleCompact)
	assert.False(t, reloaded.ShouldShowQuickBarLabels())

	wp := &Plugin{cfg: reloaded}
	assert.Equal(t, QuickBarStyleCompact, wp.GetQuickBarStyleMode())
	wp.SetQuickBarStyleMode(QuickBarStyleLabeled)
	assert.True(t, wp.ShouldShowQuickBarLabels())
	wp.RecordQuickBarAction()
	zones, hint, spc := wp.QuickBarLabels()
	assert.NotEmpty(t, zones[0])
	assert.NotEmpty(t, hint)
	assert.NotEmpty(t, spc)

	// Negative use counts clamp safely to 0 both on load and live atomic state
	negPrefs := NewMockPreferences()
	negPrefs.SetInt(QuickBarUseCountPrefKey, -5)
	negCfg := newConfig(negPrefs, DefaultEditionPolicy())
	assert.Equal(t, 0, negCfg.GetQuickBarUseCount())
	negCfg.quickBarUses.Store(-3)
	assert.Equal(t, 0, negCfg.GetQuickBarUseCount())
}

func TestPlugin_GetMonitorCountAndOnMonitorCountChanged(t *testing.T) {
	var nilWP *Plugin
	assert.Equal(t, 0, nilWP.GetMonitorCount())
	nilWP.SetOnMonitorCountChanged(func(int) {}) // safe no-op
	nilWP.notifyMonitorCountChanged(0, 1)        // safe no-op on nil receiver

	mon1 := Monitor{ID: 0, Name: "Primary", DevicePath: "dev-0", Rect: image.Rect(0, 0, 1920, 1080), Bounds: image.Rect(0, 0, 1920, 1080), Primary: true}
	mon2 := Monitor{ID: 1, Name: "Side", DevicePath: "dev-1", Rect: image.Rect(1920, 0, 3360, 2560), Bounds: image.Rect(1920, 0, 3360, 2560)}

	mockOS := new(MockOS)
	mockStore := new(MockImageStore)
	mockStore.On("GetUpdateChannel").Return((<-chan struct{})(make(chan struct{}))).Maybe()
	mockStore.On("GetIDsForResolution", mock.Anything).Return([]string{}).Maybe()
	mockStore.On("SeenCount").Return(0).Maybe()
	mockStore.On("UsableCount").Return(0).Maybe()

	cfg := newTestConfigForMonitor(t, DefaultEditionPolicy())
	mc0 := NewMonitorController(0, mon1, mockStore, nil, mockOS, cfg, nil)

	wp := &Plugin{
		os:             mockOS,
		store:          mockStore,
		cfg:            cfg,
		Monitors:       map[int]*MonitorController{0: mc0},
		shownImages:    map[int]string{},
		gateSuppressed: &util.SafeFlag{},
	}
	wp.gateSuppressed.Set(true) // suppress background fetch goroutines in unit test
	assert.Equal(t, 1, wp.GetMonitorCount())

	var lastCount atomic.Int32
	lastCount.Store(-1)
	cbCalled := make(chan int, 4)
	wp.SetOnMonitorCountChanged(func(n int) {
		// Verify wp.monMu is NOT held when callback runs (GetMonitorCount acquires wp.monMu.RLock)
		assert.Equal(t, n, wp.GetMonitorCount())
		lastCount.Store(int32(n)) //nolint:gosec // G115: small monitor count in unit test
		cbCalled <- n
	})

	// Transition 1 -> 2 displays
	mockOS.On("GetMonitors").Return([]Monitor{mon1, mon2}, nil).Once()
	wp.SyncMonitors(false)
	assert.Equal(t, 2, wp.GetMonitorCount())
	select {
	case got := <-cbCalled:
		assert.Equal(t, 2, got)
	case <-time.After(time.Second):
		t.Fatal("expected OnMonitorCountChanged(2) callback")
	}

	// Transition 2 -> 1 display
	mockOS.On("GetMonitors").Return([]Monitor{mon1}, nil).Once()
	wp.SyncMonitors(false)
	assert.Equal(t, 1, wp.GetMonitorCount())
	select {
	case got := <-cbCalled:
		assert.Equal(t, 1, got)
	case <-time.After(time.Second):
		t.Fatal("expected OnMonitorCountChanged(1) callback")
	}

	// Unchanged count (1 -> 1) must not fire callback; cold-boot (0 -> 1) must fire callback
	wp.notifyMonitorCountChanged(1, 1)
	assert.Empty(t, cbCalled)
	wp.notifyMonitorCountChanged(0, 1)
	select {
	case got := <-cbCalled:
		assert.Equal(t, 1, got)
	case <-time.After(time.Second):
		t.Fatal("expected cold-boot OnMonitorCountChanged(1) callback")
	}

	// Clearing callback with nil is safe
	wp.SetOnMonitorCountChanged(nil)
	for _, mc := range wp.Monitors {
		mc.Stop()
	}
}

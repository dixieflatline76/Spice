package ui

import (
	"testing"

	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"
	"github.com/dixieflatline76/Spice/v3/config"
	"github.com/dixieflatline76/Spice/v3/pkg/hotkey"
	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/core/keymap"
	"github.com/dixieflatline76/Spice/v3/pkg/i18n"
	"github.com/dixieflatline76/Spice/v3/pkg/ui"
	"github.com/dixieflatline76/Spice/v3/pkg/ui/schema"
	"github.com/dixieflatline76/Spice/v3/pkg/ui/setting"
	"github.com/dixieflatline76/Spice/v3/pkg/wallpaper"
	utilLog "github.com/dixieflatline76/Spice/v3/util/log"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubPrefsPlugin struct{}

func (stubPrefsPlugin) ID() string                         { return "StubPrefs" }
func (stubPrefsPlugin) Name() string                       { return "StubPrefs" }
func (stubPrefsPlugin) Init(ui.PluginManager)              {}
func (stubPrefsPlugin) Activate()                          {}
func (stubPrefsPlugin) Deactivate()                        {}
func (stubPrefsPlugin) CreateTrayMenu() *schema.MenuSchema { return nil }
func (stubPrefsPlugin) CreatePrefsSchema(setting.SettingsManager) *schema.TabsSchema {
	return &schema.TabsSchema{
		Items: []schema.TabItemSchema{
			{Title: "General", Accordion: &schema.AccordionSchema{}},
		},
	}
}

func TestSpiceApp_IsDarkTheme(t *testing.T) {
	var nilApp *SpiceApp
	assert.True(t, nilApp.IsDarkTheme())
	nilApp.syncDarkThemeCache()

	emptyApp := &SpiceApp{}
	assert.True(t, emptyApp.IsDarkTheme())
	emptyApp.syncDarkThemeCache()

	a := test.NewApp()
	defer a.Quit()
	sa := &SpiceApp{App: a}
	// First call populates atomic cache; second call hits the lock-free cached fast path
	first := sa.IsDarkTheme()
	second := sa.IsDarkTheme()
	assert.Equal(t, first, second)
	sa.syncDarkThemeCache()
	assert.Equal(t, first, sa.IsDarkTheme())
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

func TestAppPreferences_RealShortcutControlsAndTimeoutSlider(t *testing.T) {
	// Nil prefsWindow guard
	assert.Nil(t, (&SpiceApp{}).rebuildPreferencesContent("App", false))

	a := test.NewApp()
	defer a.Quit()
	w := a.NewWindow("prefs-real")
	defer w.Close()

	appCfg := config.NewAppConfig(a.Preferences())
	appCfg.SetTheme("Dark")
	langs := i18n.GetLanguageNames()
	if len(langs) > 1 {
		appCfg.SetLanguage(langs[1])
	}
	sa := &SpiceApp{
		App:         a,
		appConfig:   appCfg,
		prefsWindow: w,
		plugins:     []ui.Plugin{stubPrefsPlugin{}},
	}
	wp := ensureTestWallpaperPluginInit(sa)
	t.Cleanup(func() {
		hotkey.StopListeners()
		i18n.SetLanguage("")
		appCfg.SetLanguage("")
		appCfg.SetTheme("System")
		appCfg.SetDebugLoggingEnabled(false)
		utilLog.SetDebugEnabled(false)
		wp.SetQuickBarShortcutEnabled(true)
		wp.SetStage2TriggerPreset("")
		wp.SetPowerHUDTimeoutSeconds(wallpaper.DefaultPowerHUDTimeoutSeconds)
		wp.SetQuickBarStyleMode(wallpaper.QuickBarStyleAuto)
	})

	wp.SetQuickBarShortcutEnabled(true)
	wp.SetPowerHUDTimeoutSeconds(wallpaper.DefaultPowerHUDTimeoutSeconds)
	wp.SetQuickBarStyleMode(wallpaper.QuickBarStyleAuto)

	sm := sa.rebuildPreferencesContent("App", false)
	require.NotNil(t, sm)

	// Legacy Stage 1 checkboxes must be gone
	for _, legacyKey := range []string{"enableShortcuts", "enablePowerHUD", "enableStage1Curate", "enableStage1Frame"} {
		_, exists := sm.allWidgets[legacyKey]
		assert.False(t, exists, "legacy shortcut checkbox %q must not exist", legacyKey)
	}

	enableQuickBar, ok := sm.allWidgets["enableQuickBar"].(*widget.Check)
	require.True(t, ok)
	triggerSelect, ok := sm.allWidgets["stage2TriggerPreset"].(*widget.Select)
	require.True(t, ok)
	slider, ok := sm.allWidgets["powerHUDTimeout"].(*widget.Slider)
	require.True(t, ok)
	styleSelect, ok := sm.allWidgets["quickBarStyle"].(*widget.Select)
	require.True(t, ok)
	assert.NotNil(t, sm.allWidgets["shortcutsLink"], "offline shortcut reference section must include View all shortcuts link")

	assert.Equal(t, 2.0, slider.Min)
	assert.Equal(t, 5.0, slider.Max)
	assert.Equal(t, 0.5, slider.Step)
	assert.Equal(t, 3.5, slider.Value)
	assert.False(t, slider.Disabled())
	assert.False(t, styleSelect.Disabled())
	assert.True(t, sm.applyButton.Disabled())

	// EnabledIf dependencies: disabling enableQuickBar disables trigger dropdown, timeout slider, and style dropdown
	enableQuickBar.SetChecked(false)
	assert.True(t, slider.Disabled())
	assert.True(t, triggerSelect.Disabled())
	assert.True(t, styleSelect.Disabled())

	// Re-enabling enableQuickBar restores baseline (Apply disabled again)
	enableQuickBar.SetChecked(true)
	assert.False(t, slider.Disabled())
	assert.False(t, triggerSelect.Disabled())
	assert.False(t, styleSelect.Disabled())
	assert.True(t, sm.applyButton.Disabled())

	// Dragging timeout slider stages changes without early Config mutation
	slider.SetValue(4.5)
	require.NotNil(t, slider.OnChangeEnded)
	slider.OnChangeEnded(4.5)

	assert.Equal(t, 3.5, wp.GetPowerHUDTimeoutSeconds(), "must not mutate Config before Apply")
	assert.False(t, sm.applyButton.Disabled())

	// Reverting slider to baseline disables Apply
	slider.SetValue(3.5)
	slider.OnChangeEnded(3.5)
	assert.True(t, sm.applyButton.Disabled())

	// Stage 4.5s and tap Apply Changes -> persists to real Config
	slider.SetValue(4.5)
	slider.OnChangeEnded(4.5)
	test.Tap(sm.applyButton)

	assert.Equal(t, 4.5, wp.GetPowerHUDTimeoutSeconds())

	// Exercise remaining App tab ApplyFuncs (quick bar toggle, trigger, notifications, update check, theme, debug, language)
	sm.applyFuncs["enableNotifications"](false)
	assert.False(t, appCfg.GetAppNotificationsEnabled())
	sm.applyFuncs["enableUpdateCheck"](false)
	assert.False(t, appCfg.GetUpdateCheckEnabled())
	sm.applyFuncs["stage2TriggerPreset"](-1) // out-of-bounds guard
	sm.applyFuncs["stage2TriggerPreset"](0)
	sm.applyFuncs["quickBarStyle"](int(wallpaper.QuickBarStyleCompact))
	assert.Equal(t, wallpaper.QuickBarStyleCompact, wp.GetQuickBarStyleMode())
	sm.applyFuncs["enableQuickBar"](false)
	assert.False(t, wp.IsQuickBarShortcutEnabled())
	assert.True(t, wp.GetShortcutsDisabled())
	assert.False(t, wp.IsPowerHUDEnabled())
	sm.applyFuncs["enableQuickBar"](true)
	assert.True(t, wp.IsQuickBarShortcutEnabled())
	sm.applyFuncs["theme"](-1) // out-of-bounds guard
	sm.applyFuncs["theme"](1)  // Dark
	sm.applyFuncs["theme"](2)  // Light
	sm.applyFuncs["theme"](0)  // System
	sm.applyFuncs["enableDebugLogging"](true)
	assert.True(t, appCfg.GetDebugLoggingEnabled())
	sm.applyFuncs["language"](-1) // out-of-bounds guard
	sm.applyFuncs["language"](0)  // triggers RebuildPreferencesContent("App")
}

func TestRenderSliderSetting_SetValueVisibilityAndCompactBranches(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	w := a.NewWindow("slider-branches")
	defer w.Close()

	sm := NewSettingsManager(w).(*SettingsManager)
	visible := true
	changedVal := 0.0
	appliedVal := 0.0

	panel := schema.PanelSchema{
		Sections: []schema.SectionSchema{
			{
				Title:   "CompactSection",
				Compact: true,
				Items: []schema.ItemSchema{
					schema.SliderItem{
						Name:         "compactSlider",
						Label:        "Compact Label",
						Help:         "Muted wrapped description",
						Min:          2.0,
						Max:          5.0,
						Step:         0.5,
						Format:       "%.1fs",
						InitialValue: 3.5,
						NeedsRefresh: true,
						OnChanged:    func(f float64) { changedVal = f },
						ApplyFunc:    func(f float64) { appliedVal = f },
						VisibleIf:    func() bool { return visible },
					},
					schema.SelectItem{
						Name:         "sampleSelect",
						Label:        "Sample Select",
						Options:      []string{"Opt A", "Opt B"},
						InitialValue: 0,
						ApplyFunc:    func(interface{}) {},
					},
				},
			},
		},
	}

	_ = sm.RenderSchema(panel)
	slider, ok := sm.allWidgets["compactSlider"].(*widget.Slider)
	require.True(t, ok)
	sel, ok := sm.allWidgets["sampleSelect"].(*widget.Select)
	require.True(t, ok)

	// Missing key is a safe no-op; Select SetValue supports both int index and option string
	sm.SetValue("nonExistentKey", 123)
	sm.SetValue("sampleSelect", 1)
	assert.Equal(t, "Opt B", sel.Selected)
	sm.SetValue("sampleSelect", "Opt A")
	assert.Equal(t, "Opt A", sel.Selected)

	// Programmatic SeedBaseline + SetValue syncs slider value cleanly with zero pending dirty state
	sm.SeedBaseline("compactSlider", 2.5)
	sm.SetValue("compactSlider", 2.5)
	assert.Equal(t, 2.5, slider.Value)
	assert.False(t, sm.HasPendingChange("compactSlider"))

	// VisibleIf hides and shows slider, row, and help together
	visible = false
	sm.refreshWidgetStates()
	assert.False(t, slider.Visible())
	visible = true
	sm.refreshWidgetStates()
	assert.True(t, slider.Visible())

	// OnChangeEnded triggers OnChanged, NeedsRefresh flag, and Apply wrapper
	slider.SetValue(4.0)
	slider.OnChangeEnded(4.0)
	assert.Equal(t, 4.0, changedVal)
	assert.True(t, sm.HasPendingChange("compactSlider"))
	sm.CommitSetting("compactSlider")
	assert.Equal(t, 4.0, appliedVal)
}

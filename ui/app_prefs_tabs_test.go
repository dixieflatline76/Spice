package ui

import (
	"runtime"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/test"
	"github.com/dixieflatline76/Spice/v3/config"
	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/core/keymap"
	"github.com/dixieflatline76/Spice/v3/pkg/i18n"
	"github.com/dixieflatline76/Spice/v3/pkg/ui"
	"github.com/dixieflatline76/Spice/v3/pkg/ui/schema"
	"github.com/dixieflatline76/Spice/v3/pkg/wallpaper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func extractAppSubTabs(t *testing.T, sa *SpiceApp) *container.AppTabs {
	t.Helper()
	item := sa.tabItems["App"]
	require.NotNil(t, item, "App tab item must exist")
	stack, ok := item.Content.(*fyne.Container)
	require.True(t, ok, "RenderTabs wraps AppTabs inside a stack container")
	require.NotEmpty(t, stack.Objects)
	appTabs, ok := stack.Objects[0].(*container.AppTabs)
	require.True(t, ok, "App tab root child must be *container.AppTabs")
	return appTabs
}

func TestAppPreferences_LeadingSidebarSubTabsAndPersistence(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	win := a.NewWindow("Preferences")
	defer win.Close()

	appCfg := config.NewAppConfig(a.Preferences())
	sa := &SpiceApp{
		App:         a,
		appConfig:   appCfg,
		prefsWindow: win,
		plugins:     []ui.Plugin{stubPrefsPlugin{}},
	}
	_ = ensureTestWallpaperPluginInit(sa)
	cfg := wallpaper.GetConfig(a.Preferences())
	prevPolicy := cfg.GetEditionPolicy()
	cfg.SetEditionPolicy(wallpaper.EditionPolicy{Lite: false})
	t.Cleanup(func() {
		cfg.SetEditionPolicy(prevPolicy)
	})

	sm := sa.rebuildPreferencesContent("App", false)
	require.NotNil(t, sm)

	presets := keymap.Stage2TriggerPresets(runtime.GOOS)
	opts := make([]string, len(presets))
	for i, p := range presets {
		opts[i] = stage2TriggerLabel(p.ID)
	}
	tabsSchema := sa.buildAppPrefsTabsSchema(sm, []string{"System", "Dark", "Light"}, 0, presets, opts, 0, []string{"", "en"}, []string{"System Default", "en"}, 0)
	assert.Equal(t, schema.TabLocationLeading, tabsSchema.Location)

	subTabs := extractAppSubTabs(t, sa)
	require.Len(t, subTabs.Items, 3)
	assert.Equal(t, i18n.T("General"), subTabs.Items[0].Text)
	assert.Equal(t, i18n.T("Shortcuts"), subTabs.Items[1].Text)
	assert.Equal(t, i18n.T("AI & MCP"), subTabs.Items[2].Text)
	assert.Equal(t, 0, subTabs.SelectedIndex())

	// All widgets across all 3 sub-tabs must be eagerly registered on initial open
	for _, key := range []string{
		"theme",
		"language",
		"enableNotifications",
		"enableDebugLogging",
		"enableShortcuts",
		"powerHUDTimeout",
		"mcpAccessMode",
		"mcpPort",
	} {
		assert.NotNil(t, sm.allWidgets[key], "widget %q must be eagerly registered", key)
	}

	// Selecting AI & MCP updates sa.appSubTabIdx and persists across RebuildPreferencesContent("App")
	subTabs.SelectIndex(2)
	assert.Equal(t, 2, sa.appSubTabIdx)

	sm2 := sa.rebuildPreferencesContent("App", false)
	require.NotNil(t, sm2)
	subTabs2 := extractAppSubTabs(t, sa)
	require.Len(t, subTabs2.Items, 3)
	assert.Equal(t, 2, subTabs2.SelectedIndex())
}

func TestAppPreferences_LiteEditionOmitsAIMCPSubTabAndClampsSelection(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	win := a.NewWindow("Preferences")
	defer win.Close()

	appCfg := config.NewAppConfig(a.Preferences())
	sa := &SpiceApp{
		App:          a,
		appConfig:    appCfg,
		prefsWindow:  win,
		plugins:      []ui.Plugin{stubPrefsPlugin{}},
		appSubTabIdx: 2, // Simulate prior Full Edition index out of bounds in Lite
	}
	_ = ensureTestWallpaperPluginInit(sa)
	cfg := wallpaper.GetConfig(a.Preferences())
	prevPolicy := cfg.GetEditionPolicy()
	cfg.SetEditionPolicy(wallpaper.EditionPolicy{Lite: true})
	t.Cleanup(func() {
		cfg.SetEditionPolicy(prevPolicy)
	})

	sm := sa.rebuildPreferencesContent("App", false)
	require.NotNil(t, sm)

	subTabs := extractAppSubTabs(t, sa)
	require.Len(t, subTabs.Items, 2)
	assert.Equal(t, i18n.T("General"), subTabs.Items[0].Text)
	assert.Equal(t, i18n.T("Shortcuts"), subTabs.Items[1].Text)
	assert.Equal(t, 0, subTabs.SelectedIndex())
	assert.Equal(t, 0, sa.appSubTabIdx)
}

func TestRenderTabs_LocationsIconsAndOnSelected(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	win := a.NewWindow("tabs")
	defer win.Close()

	sm := NewSettingsManager(win).(*SettingsManager)
	selected := -1
	for _, loc := range []schema.TabLocation{
		schema.TabLocationTop,
		schema.TabLocationBottom,
		schema.TabLocationTrailing,
		schema.TabLocationLeading,
	} {
		obj := sm.RenderTabs(schema.TabsSchema{
			Location: loc,
			Selected: 1,
			OnSelected: func(idx int) {
				selected = idx
			},
			Items: []schema.TabItemSchema{
				{
					Title:     "InlineIconEmpty",
					IconName:  "inline.svg",
					IconBytes: []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="8" height="8"></svg>`),
				},
				{
					Title: "NoIconAccordion",
					Accordion: &schema.AccordionSchema{
						Items: []schema.AccordionItemSchema{
							{Title: "Sec", Open: true, Content: &schema.PanelSchema{}},
						},
					},
				},
			},
		})
		stack := obj.(*fyne.Container)
		tabs := stack.Objects[0].(*container.AppTabs)
		assert.Equal(t, 1, tabs.SelectedIndex())
		tabs.SelectIndex(0)
		assert.Equal(t, 0, selected)
	}
}

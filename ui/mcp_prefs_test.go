package ui

import (
	"errors"
	"sync"
	"testing"
	"time"

	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"
	"github.com/dixieflatline76/Spice/v3/config"
	"github.com/dixieflatline76/Spice/v3/pkg/api"
	"github.com/dixieflatline76/Spice/v3/pkg/ui"
	"github.com/dixieflatline76/Spice/v3/pkg/ui/schema"
	"github.com/dixieflatline76/Spice/v3/pkg/wallpaper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var testWallpaperPluginInitOnce sync.Once

func ensureTestWallpaperPluginInit(pm ui.PluginManager) *wallpaper.Plugin {
	wp := wallpaper.GetInstance()
	testWallpaperPluginInitOnce.Do(func() {
		wp.Init(pm)
	})
	return wp
}

func TestMCPAccessModeLabel_AllModesLocalized(t *testing.T) {
	assert.NotEmpty(t, mcpAccessModeLabel(api.MCPAccessDisabled))
	assert.Contains(t, mcpAccessModeLabel(api.MCPAccessLocalhost), "127.0.0.1")
	assert.Contains(t, mcpAccessModeLabel(api.MCPAccessLAN), "0.0.0.0")
	assert.Equal(t, mcpAccessModeLabel(api.MCPAccessDisabled), mcpAccessModeLabel(api.MCPAccessMode("unknown")))
}

func TestAppPreferences_MCPAccessControlsValidationAndCoalescedApply(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	w := a.NewWindow("prefs-mcp")
	defer w.Close()

	appCfg := config.NewAppConfig(a.Preferences())
	sa := &SpiceApp{
		App:         a,
		appConfig:   appCfg,
		prefsWindow: w,
		plugins:     []ui.Plugin{stubPrefsPlugin{}},
	}
	wp := ensureTestWallpaperPluginInit(sa)
	cfg := wallpaper.GetConfig(a.Preferences())
	prevPolicy := cfg.GetEditionPolicy()
	cfg.SetEditionPolicy(wallpaper.EditionPolicy{Lite: false})

	// Unstarted API server so ApplyMCPConfigAsync updates in-memory policy without opening OS sockets/firewall popups
	srv := api.NewServer()
	srv.EnableMCP(wp)
	t.Cleanup(func() {
		cfg.SetEditionPolicy(prevPolicy)
		wp.SetMCPAccessMode(api.MCPAccessDisabled)
		wp.SetMCPPort(api.DefaultMCPPort)
		_ = srv.Stop()
	})

	wp.SetMCPAccessMode(api.MCPAccessDisabled)
	wp.SetMCPPort(api.DefaultMCPPort)

	sm := sa.rebuildPreferencesContent("App", false)
	require.NotNil(t, sm)

	mcpSelect, ok := sm.allWidgets["mcpAccessMode"].(*widget.Select)
	require.True(t, ok, "mcpAccessMode Select must be registered")
	mcpPortEntry, ok := sm.allWidgets["mcpPort"].(*widget.Entry)
	require.True(t, ok, "mcpPort Entry must be registered")
	copyLocalBtn, ok := sm.allWidgets["copyMCPLocalURL"].(*widget.Button)
	require.True(t, ok, "copyMCPLocalURL Button must be registered")
	copyLANBtn, ok := sm.allWidgets["copyMCPLANURL"].(*widget.Button)
	require.True(t, ok, "copyMCPLANURL Button must be registered")

	// 1. Default Disabled state hides port & copy buttons and leaves Apply disabled
	assert.Equal(t, 0, mcpSelect.SelectedIndex())
	assert.False(t, mcpPortEntry.Visible())
	assert.False(t, copyLocalBtn.Visible())
	assert.False(t, copyLANBtn.Visible())
	assert.True(t, sm.applyButton.Disabled())

	// 2. Select This Machine Only (127.0.0.1) -> reveals port + local copy button without early Config mutation
	mcpSelect.SetSelectedIndex(1)
	assert.True(t, mcpPortEntry.Visible())
	assert.True(t, copyLocalBtn.Visible())
	assert.False(t, copyLANBtn.Visible())
	assert.Equal(t, api.MCPAccessDisabled, wp.GetMCPAccessMode(), "must stage without mutating Config before Apply")
	assert.False(t, sm.applyButton.Disabled())

	// Tap Copy Local URL -> copies default port 49453 URL
	test.Tap(copyLocalBtn)
	assert.Equal(t, "http://127.0.0.1:49453/mcp", a.Clipboard().Content())

	// 3. Invalid port MUST disable Apply Changes even when mcpAccessMode is also dirty!
	mcpPortEntry.SetText("49452")
	assert.True(t, sm.applyButton.Disabled(), "invalid visible port must block Apply even when mode is dirty")
	mcpSelect.SetSelectedIndex(2)
	assert.True(t, sm.applyButton.Disabled(), "switching between active modes must remain blocked while port is invalid")

	// Edit port to blank (auto-default 49453) and custom 49555 -> re-enables Apply and updates live clipboard URL
	mcpSelect.SetSelectedIndex(1)
	mcpPortEntry.SetText("")
	assert.False(t, sm.applyButton.Disabled())
	test.Tap(copyLocalBtn)
	assert.Equal(t, "http://127.0.0.1:49453/mcp", a.Clipboard().Content())

	mcpPortEntry.SetText("49555")
	assert.False(t, sm.applyButton.Disabled())
	test.Tap(copyLocalBtn)
	assert.Equal(t, "http://127.0.0.1:49555/mcp", a.Clipboard().Content())

	// 4. Select Local Network (0.0.0.0), switch active tab to StubPrefs, and tap Apply Changes ->
	// coalesces (LAN, 49555) to Config & api.Server AND preserves selected StubPrefs tab!
	mcpSelect.SetSelectedIndex(2)
	assert.True(t, mcpPortEntry.Visible())
	assert.False(t, copyLocalBtn.Visible())
	assert.True(t, copyLANBtn.Visible())
	require.NotNil(t, sa.tabItems["StubPrefs"])
	sa.prefsTabs.Select(sa.tabItems["StubPrefs"])

	test.Tap(sm.applyButton)
	assert.Equal(t, api.MCPAccessLAN, wp.GetMCPAccessMode())
	assert.Equal(t, 49555, wp.GetMCPPort())
	assert.Equal(t, api.MCPAccessLAN, srv.GetMCPAccessMode())
	assert.Equal(t, 49555, srv.GetMCPPort())
	assert.Equal(t, "StubPrefs", sa.activePreferencesTabID(), "port save rebuild must preserve currently selected tab")

	// 5. Port validator rejects reserved 49452 and out-of-range 80, but switching mode to Disabled hides
	// mcpPort and unblocks Apply Changes so the user can turn MCP off without fixing a hidden port field
	sm2 := sa.rebuildPreferencesContent("App", false)
	require.NotNil(t, sm2)
	modeSelect2 := sm2.allWidgets["mcpAccessMode"].(*widget.Select)
	portEntry2 := sm2.allWidgets["mcpPort"].(*widget.Entry)
	assert.Equal(t, "49555", portEntry2.Text)
	assert.True(t, sm2.applyButton.Disabled())

	portEntry2.SetText("49452")
	assert.True(t, sm2.applyButton.Disabled())
	assert.Contains(t, sm2.statusLabels["mcpPort"].Text, "49452")

	portEntry2.SetText("80")
	assert.True(t, sm2.applyButton.Disabled())
	assert.Contains(t, sm2.statusLabels["mcpPort"].Text, "1024")

	// Hiding mcpPort by selecting Disabled unblocks Apply Changes
	modeSelect2.SetSelectedIndex(0)
	assert.False(t, portEntry2.Visible())
	assert.False(t, sm2.applyButton.Disabled(), "hidden invalid mcpPort must not block applying Disabled mode")
	modeSelect2.SetSelectedIndex(2) // back to LAN -> mcpPort visible again -> blocked again!
	assert.True(t, sm2.applyButton.Disabled())

	// Reverting back to baseline 49555 keeps Apply disabled and clears error
	portEntry2.SetText("49555")
	assert.True(t, sm2.applyButton.Disabled())
	assert.Empty(t, sm2.statusLabels["mcpPort"].Text)

	// Out-of-bounds ApplyFunc guard, activePreferencesTabID fallbacks, & reportMCPBindError coverage
	sm2.applyFuncs["mcpAccessMode"](-1)
	assert.Equal(t, api.MCPAccessLAN, wp.GetMCPAccessMode())
	var nilSA *SpiceApp
	assert.Equal(t, "App", nilSA.activePreferencesTabID())
	unmatchedSA := &SpiceApp{
		prefsTabs: container.NewAppTabs(container.NewTabItem("Orphan", widget.NewLabel("x"))),
		tabItems:  map[string]*container.TabItem{"App": container.NewTabItem("App", widget.NewLabel("y"))},
	}
	assert.Equal(t, "App", unmatchedSA.activePreferencesTabID())
	sa.reportMCPBindError(nil)
	sa.reportMCPBindError(errors.New("bind: address already in use"))
}

func TestBuildMCPPreferencesSection_LiteAndOfflineLANBranches(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	w := a.NewWindow("prefs-mcp-branches")
	defer w.Close()

	sa := &SpiceApp{App: a, prefsWindow: w}
	wp := ensureTestWallpaperPluginInit(sa)
	cfg := wallpaper.GetConfig(a.Preferences())
	prevPolicy := cfg.GetEditionPolicy()
	cfg.SetEditionPolicy(wallpaper.EditionPolicy{Lite: false})
	t.Cleanup(func() {
		cfg.SetEditionPolicy(prevPolicy)
		wp.SetMCPAccessMode(api.MCPAccessDisabled)
		wp.SetMCPPort(api.DefaultMCPPort)
	})

	// 1. Spice Lite (!mcpAllowed) or nil plugin returns nil section
	smLite := NewSettingsManager(w).(*SettingsManager)
	assert.Nil(t, sa.buildMCPPreferencesSection(smLite, wp, false, "192.168.0.142"))
	assert.Nil(t, sa.buildMCPPreferencesSection(smLite, nil, true, "192.168.0.142"))

	// 2. Online LAN IP copies detected LAN URL with custom port
	wp.SetMCPAccessMode(api.MCPAccessLAN)
	wp.SetMCPPort(49610)
	smOnline := NewSettingsManager(w).(*SettingsManager)
	secOnline := sa.buildMCPPreferencesSection(smOnline, wp, true, "192.168.0.142")
	require.NotNil(t, secOnline)
	_ = smOnline.RenderSchema(schema.PanelSchema{Sections: []schema.SectionSchema{*secOnline}})
	smOnline.refreshWidgetStates()

	lanBtnOnline, ok := smOnline.allWidgets["copyMCPLANURL"].(*widget.Button)
	require.True(t, ok)
	assert.True(t, lanBtnOnline.Visible())
	assert.False(t, lanBtnOnline.Disabled())
	test.Tap(lanBtnOnline)
	assert.Equal(t, "http://192.168.0.142:49610/mcp", a.Clipboard().Content())

	// 3. Offline (no LAN IPv4 detected) disables Copy Network URL button cleanly
	smOffline := NewSettingsManager(w).(*SettingsManager)
	secOffline := sa.buildMCPPreferencesSection(smOffline, wp, true, "")
	require.NotNil(t, secOffline)
	_ = smOffline.RenderSchema(schema.PanelSchema{Sections: []schema.SectionSchema{*secOffline}})
	smOffline.refreshWidgetStates()

	lanBtnOffline, ok := smOffline.allWidgets["copyMCPLANURL"].(*widget.Button)
	require.True(t, ok)
	assert.True(t, lanBtnOffline.Visible())
	assert.True(t, lanBtnOffline.Disabled())
}

func TestSettingsManager_SelectAndTextVisibleIfHidesRows(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	w := a.NewWindow("vis-rows")
	defer w.Close()

	sm := NewSettingsManager(w).(*SettingsManager)
	show := true
	changedLabel := ""
	appliedIdx := -1
	panel := schema.PanelSchema{
		Sections: []schema.SectionSchema{
			{
				Items: []schema.ItemSchema{
					schema.SelectItem{
						Name:         "visSelect",
						Label:        "Visible Select",
						Help:         "Select Help",
						Options:      []string{"A", "B"},
						InitialValue: 0,
						NeedsRefresh: true,
						OnChanged: func(s string, _ interface{}) {
							changedLabel = s
						},
						ApplyFunc: func(v interface{}) {
							appliedIdx = v.(int)
						},
						VisibleIf: func() bool { return show },
					},
					schema.SelectItem{
						Name:         "bareSelect",
						Options:      []string{"X", "Y"},
						InitialValue: 0,
						ApplyFunc:    func(interface{}) {},
					},
					schema.TextItem{
						Name:         "visText",
						Label:        "Visible Text",
						Help:         "Text Help",
						InitialValue: "49453",
						ApplyFunc:    func(string) {},
						VisibleIf:    func() bool { return show },
					},
				},
			},
		},
	}
	w.SetContent(sm.RenderSchema(panel))
	sm.refreshWidgetStates()

	sel := sm.allWidgets["visSelect"].(*widget.Select)
	txt := sm.allWidgets["visText"].(*widget.Entry)
	assert.True(t, sel.Visible())
	assert.True(t, txt.Visible())

	// Exercise SelectItem string apply wrapper, OnChanged, NeedsRefresh, and revert-to-baseline
	sm.applyFuncs["visSelect"]("B")
	assert.Equal(t, 1, appliedIdx)
	sel.SetSelectedIndex(1)
	assert.Equal(t, "B", changedLabel)
	test.Tap(sm.applyButton)
	assert.Equal(t, 1, appliedIdx)
	sel.SetSelectedIndex(0)
	sel.SetSelectedIndex(1) // revert to new baseline

	show = false
	sm.refreshWidgetStates()
	assert.False(t, sel.Visible())
	assert.False(t, txt.Visible())

	show = true
	sm.refreshWidgetStates()
	assert.True(t, sel.Visible())
	assert.True(t, txt.Visible())
}

func TestSettingsManager_TextEntryDebouncePostCheckAndValidationBlocking(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	w := a.NewWindow("text-postcheck")
	defer w.Close()

	sm := NewSettingsManager(w).(*SettingsManager)
	var changedCalls []string
	var appliedVal string
	panel := schema.PanelSchema{
		Sections: []schema.SectionSchema{
			{
				Items: []schema.ItemSchema{
					schema.BoolItem{
						Name:         "otherDirty",
						Label:        "Other Toggle",
						InitialValue: false,
						ApplyFunc:    func(bool) {},
					},
					schema.TextItem{
						Name:               "timerField",
						Label:              "Timer Debounced",
						InitialValue:       "init",
						ValidationDebounce: 5 * time.Second,
						Validator: func(s string) error {
							if s == "stop-timer" {
								return errors.New("stopped timer")
							}
							return nil
						},
						ApplyFunc: func(string) {},
					},
					schema.TextItem{
						Name:          "postCheckedField",
						Label:         "Post Checked",
						Help:          "Validated with post-check",
						InitialValue:  "good",
						DisplayStatus: true,
						NeedsRefresh:  true,
						Validator: func(s string) error {
							if s == "bad-sync" {
								return errors.New("sync validation failed")
							}
							return nil
						},
						PostValidateCheck: func(s string) error {
							if s == "bad-post" {
								return errors.New("post validation failed")
							}
							return nil
						},
						OnChanged: func(s string) {
							changedCalls = append(changedCalls, s)
						},
						ApplyFunc: func(s string) {
							appliedVal = s
						},
					},
				},
			},
		},
	}
	w.SetContent(sm.RenderSchema(panel))

	chk := sm.allWidgets["otherDirty"].(*widget.Check)
	timerEntry := sm.allWidgets["timerField"].(*widget.Entry)
	entry := sm.allWidgets["postCheckedField"].(*widget.Entry)

	// Make another setting dirty so Apply is enabled
	chk.SetChecked(true)
	assert.False(t, sm.applyButton.Disabled())

	// 1. Arm and cancel ValidationDebounce timer cleanly, then restore valid baseline
	timerEntry.SetText("armed")
	timerEntry.SetText("stop-timer")
	assert.True(t, sm.applyButton.Disabled())
	timerEntry.SetText("init")

	// 2. Sync validator error blocks Apply and triggers OnChanged
	entry.SetText("bad-sync")
	assert.True(t, sm.applyButton.Disabled())

	// 3. Post-validate error also blocks Apply
	entry.SetText("bad-post")
	assert.Equal(t, "post validation failed", sm.statusLabels["postCheckedField"].Text)
	assert.True(t, sm.applyButton.Disabled())

	// 4. Valid new value passes post-check, displays "<Name> OK", and unblocks Apply
	entry.SetText("updated")
	assert.Equal(t, "postCheckedField OK", sm.statusLabels["postCheckedField"].Text)
	assert.False(t, sm.applyButton.Disabled())
	assert.NotEmpty(t, changedCalls)

	test.Tap(sm.applyButton)
	assert.Equal(t, "updated", appliedVal)
}

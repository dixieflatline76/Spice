package ui

import (
	"net/http"
	"net/url"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"
	"github.com/dixieflatline76/Spice/v3/pkg/i18n"
	"github.com/dixieflatline76/Spice/v3/pkg/ui/schema"
	"github.com/dixieflatline76/Spice/v3/pkg/wallpaper"
	"github.com/dixieflatline76/Spice/v3/pkg/wallpaper/providers/wallhaven"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/zalando/go-keyring"
)

func TestFormatDisplayTargetBadge(t *testing.T) {
	single := []schema.DisplayOption{
		{ID: "mon-1", Label: "Display 1", Detail: "Display 1 (2560x1440, Primary)", Connected: true},
	}

	// Single-monitor setup with All Displays -> hidden
	lbl, vis := formatDisplayTargetBadge(nil, single)
	assert.Equal(t, "Displays: All", lbl)
	assert.False(t, vis, "Displays button must stay hidden on single-monitor setups when set to All Displays")

	// Single-monitor setup with saved offline external monitor filter -> visible so laptop user can reset while undocked
	withOffline := append(single, schema.DisplayOption{
		ID:        "mon-2",
		Label:     "Display 2",
		Detail:    "Display 2 (1600x2560) (Disconnected)",
		Connected: false,
	})
	lbl, vis = formatDisplayTargetBadge([]string{"mon-2"}, withOffline)
	assert.True(t, vis)
	assert.Equal(t, "Displays: Display 2 (Offline)", lbl)

	// Multi-monitor setups
	triple := []schema.DisplayOption{
		{ID: "mon-1", Label: "Display 1", Detail: "Display 1 (3440x1440, Primary)", Connected: true},
		{ID: "mon-2", Label: "Display 2", Detail: "Display 2 (1600x2560)", Connected: true},
		{ID: "mon-3", Label: "Display 3", Detail: "Display 3 (1920x1080)", Connected: true},
	}
	lbl, vis = formatDisplayTargetBadge(nil, triple)
	assert.True(t, vis)
	assert.Equal(t, "Displays: All", lbl)

	lbl, vis = formatDisplayTargetBadge([]string{"mon-2"}, triple)
	assert.True(t, vis)
	assert.Equal(t, "Displays: Display 2", lbl)

	lbl, vis = formatDisplayTargetBadge([]string{"mon-1", "mon-2"}, triple)
	assert.True(t, vis)
	assert.Equal(t, "Displays: 2", lbl)
}

func TestDisplaySelectionModalControls_SyncAndZeroGuard(t *testing.T) {
	app := test.NewApp()
	defer test.NewApp()
	_ = app

	dual := []schema.DisplayOption{
		{ID: "mon-1", Label: "Display 1", Detail: "Display 1 (3440x1440, Primary)", Connected: true},
		{ID: "mon-2", Label: "Display 2", Detail: "Display 2 (1600x2560)", Connected: true},
	}

	var confirmed []string
	confirmCalled := false
	ctrls := buildDisplaySelectionModalControls(nil, dual, nil, func(res []string) {
		confirmCalled = true
		confirmed = res
	})

	// Initial state: All Displays checked, both monitors checked, OK enabled
	assert.True(t, ctrls.allCheck.Checked)
	assert.True(t, ctrls.monChecks[0].Checked)
	assert.True(t, ctrls.monChecks[1].Checked)
	assert.False(t, ctrls.okBtn.Disabled())

	// Uncheck All Displays -> unchecks all monitors -> zero-selection guard disables OK & shows hint
	ctrls.allCheck.SetChecked(false)
	assert.False(t, ctrls.monChecks[0].Checked)
	assert.False(t, ctrls.monChecks[1].Checked)
	assert.True(t, ctrls.okBtn.Disabled(), "OK button must be disabled when 0 displays are checked")
	assert.True(t, ctrls.hintLabel.Visible())

	// Check Display 2 only -> OK enables, All Displays remains unchecked
	ctrls.monChecks[1].SetChecked(true)
	assert.False(t, ctrls.allCheck.Checked)
	assert.False(t, ctrls.okBtn.Disabled())
	assert.False(t, ctrls.hintLabel.Visible())

	test.Tap(ctrls.okBtn)
	require.True(t, confirmCalled)
	assert.Equal(t, []string{"mon-2"}, confirmed)

	// Checking BOTH Display 1 and Display 2 manually snaps All Displays back ON (emitting nil)
	confirmCalled = false
	ctrls.monChecks[0].SetChecked(true)
	assert.True(t, ctrls.allCheck.Checked, "Checking every connected monitor must snap All Displays back ON")
	test.Tap(ctrls.okBtn)
	require.True(t, confirmCalled)
	assert.Nil(t, confirmed, "All Displays must emit nil TargetMonitors")
}

func TestDisplayTargetSetting_StagedApplyAndNoDoublePersistence(t *testing.T) {
	app := test.NewApp()
	defer test.NewApp()
	win := app.NewWindow("Prefs")
	smIface := NewSettingsManager(win)
	sm := smIface.(*SettingsManager)
	applyBtn := sm.GetApplySettingsButton()

	dual := []schema.DisplayOption{
		{ID: "mon-1", Label: "Display 1", Detail: "Display 1 (3440x1440, Primary)", Connected: true},
		{ID: "mon-2", Label: "Display 2", Detail: "Display 2 (1600x2560)", Connected: true},
	}

	var persistedActive *bool
	var persistedTargets []string
	targetApplyCalls := 0

	panel := schema.PanelSchema{
		Sections: []schema.SectionSchema{
			{
				Title: "Curated Collections",
				Items: []schema.ItemSchema{
					schema.HorizontalRowItem{
						ID:     "met_scrolls_row",
						Layout: schema.RowLayoutHBoxSpacer,
						Items: []schema.ItemSchema{
							schema.BoolItem{
								Name:         "met_scrolls",
								Label:        "Hanging Scrolls (30 Pieces)",
								InitialValue: false,
								NeedsRefresh: true,
								ApplyFunc: func(b bool) {
									val := b
									persistedActive = &val
								},
							},
							schema.DisplayTargetItem{
								Name:         "met_scrolls_displays",
								SourceTitle:  "Hanging Scrolls",
								InitialValue: nil,
								GetDisplays:  func() []schema.DisplayOption { return dual },
								NeedsRefresh: true,
								ApplyFunc: func(targets []string) {
									targetApplyCalls++
									persistedTargets = append([]string(nil), targets...)
								},
							},
							schema.ButtonItem{
								Name:       "met_scrolls_preview",
								ButtonText: "Preview",
								OnPressed:  func() {},
							},
						},
					},
				},
			},
		},
	}

	rendered := sm.RenderSchema(panel)
	require.NotNil(t, rendered)
	win.SetContent(rendered)

	dispBtn := sm.allWidgets["met_scrolls_displays"].(*widget.Button)
	activeChk := sm.allWidgets["met_scrolls"].(*widget.Check)
	assert.True(t, dispBtn.Visible())
	assert.False(t, dispBtn.Disabled(), "Displays button must stay clickable even while row Active checkbox is unchecked")
	assert.Equal(t, "Displays: All", dispBtn.Text)
	assert.True(t, applyBtn.Disabled())

	// Check Active AND verify zero premature persistence before clicking Apply Changes
	activeChk.SetChecked(true)
	assert.False(t, applyBtn.Disabled())
	assert.Nil(t, persistedActive, "Must not persist Active before clicking Apply Changes")
	assert.Nil(t, persistedTargets)

	// Tap Apply Changes -> commits Active
	test.Tap(applyBtn)
	require.NotNil(t, persistedActive)
	assert.True(t, *persistedActive)
	assert.Equal(t, 0, targetApplyCalls)
	assert.Nil(t, persistedTargets)
	assert.True(t, applyBtn.Disabled())
}

func TestTabularRowAlignment_QueryListAndCuratedMuseumRows(t *testing.T) {
	app := test.NewApp()
	defer test.NewApp()
	win := app.NewWindow("Alignment")
	win.Resize(fyne.NewSize(960, 640))

	dual := []schema.DisplayOption{
		{ID: "mon-1", Label: "Display 1", Detail: "Display 1 (3440x1440, Primary)", Connected: true},
		{ID: "mon-2", Label: "Display 2", Detail: "Display 2 (1920x1080)", Connected: true},
	}

	queries := []schema.Query{
		{ID: "q1", Description: "Dark Desire (NSFW)", URL: "https://wallhaven.cc/1", Active: false, TargetMonitors: nil},
		{ID: "q2", Description: "Toplist last 3 months General", URL: "https://wallhaven.cc/2", Active: false, TargetMonitors: nil},
		{ID: "q3", Description: "Collection: NSFW - Private - 59 images", URL: "https://wallhaven.cc/3", Active: false, TargetMonitors: []string{"mon-2"}, Managed: true},
		{ID: "q4", Description: "Collection: SFW - Public - 28 images", URL: "https://wallhaven.cc/4", Active: false, TargetMonitors: nil, Managed: true},
	}

	sm := NewSettingsManager(win).(*SettingsManager)
	panel := schema.PanelSchema{
		Sections: []schema.SectionSchema{
			{
				Title: "wallhaven Queries and Collections (Favorites)",
				Items: []schema.ItemSchema{
					schema.QueryListItem{
						ID:                "queries",
						GetQueries:        func() []schema.Query { return queries },
						EnableQuery:       func(string) error { return nil },
						DisableQuery:      func(string) error { return nil },
						RemoveQuery:       func(string) error { return nil },
						GetDisplays:       func() []schema.DisplayOption { return dual },
						GetTargetMonitors: func(string) []string { return nil },
						SetTargetMonitors: func(string, []string) error { return nil },
					},
				},
			},
			{
				Title: "Curated Collections",
				Items: []schema.ItemSchema{
					schema.HorizontalRowItem{
						ID:     "npm_row_1",
						Layout: schema.RowLayoutHBoxSpacer,
						Items: []schema.ItemSchema{
							schema.BoolItem{Name: "npm_1", Label: "Masterpieces (20 Pieces)"},
							schema.DisplayTargetItem{
								Name:         "npm_1_displays",
								InitialValue: nil,
								GetDisplays:  func() []schema.DisplayOption { return dual },
							},
							schema.ButtonItem{Name: "npm_1_preview", ButtonText: "Preview", OnPressed: func() {}},
						},
					},
					schema.HorizontalRowItem{
						ID:     "npm_row_2",
						Layout: schema.RowLayoutHBoxSpacer,
						Items: []schema.ItemSchema{
							schema.BoolItem{Name: "npm_2", Label: "Paintings"},
							schema.DisplayTargetItem{
								Name:         "npm_2_displays",
								InitialValue: []string{"mon-2"},
								GetDisplays:  func() []schema.DisplayOption { return dual },
							},
						},
					},
				},
			},
		},
	}

	rendered := sm.RenderSchema(panel)
	win.SetContent(rendered)
	win.Resize(fyne.NewSize(960, 640))

	ql := sm.allWidgets["queries"].(*queryListWidget)
	require.Len(t, ql.rows, 4)
	assert.Equal(t, "Displays: All", ql.rows[0].displayButton.Text)
	assert.Equal(t, "Displays: Display 2", ql.rows[2].displayButton.Text)

	// Every row's Active checkbox, Displays button, and Delete button must align in straight vertical columns.
	baseActiveX := ql.rows[0].activeCheck.Position().X
	baseDispX := ql.rows[0].displayButton.Position().X
	baseDispW := ql.rows[0].displayButton.Size().Width
	baseDelX := ql.rows[0].deleteButton.Position().X
	baseDelW := ql.rows[0].deleteButton.Size().Width
	require.Greater(t, baseDispW, float32(0))

	for i, r := range ql.rows {
		assert.InDelta(t, baseActiveX, r.activeCheck.Position().X, 0.5, "row %d Active checkbox X must align", i)
		assert.InDelta(t, baseDispX, r.displayButton.Position().X, 0.5, "row %d Displays button X must align", i)
		assert.InDelta(t, baseDispW, r.displayButton.Size().Width, 0.5, "row %d Displays button Width must match", i)
		assert.InDelta(t, baseDelX, r.deleteButton.Position().X, 0.5, "row %d Delete button X must align", i)
		assert.InDelta(t, baseDelW, r.deleteButton.Size().Width, 0.5, "row %d Delete button Width must match", i)
	}

	// Curated Museum rows (even mixing Preview and non-Preview entries like NPM) must also align their Displays column.
	npmDisp1 := sm.allWidgets["npm_1_displays"].(*widget.Button)
	npmDisp2 := sm.allWidgets["npm_2_displays"].(*widget.Button)
	assert.Equal(t, "Displays: All", npmDisp1.Text)
	assert.Equal(t, "Displays: Display 2", npmDisp2.Text)
	assert.InDelta(t, npmDisp1.Size().Width, npmDisp2.Size().Width, 0.5, "Curated rows must share identical Displays button width")
	row1 := sm.allWidgets["npm_row_1"].(*fyne.Container)
	row2 := sm.allWidgets["npm_row_2"].(*fyne.Container)
	// Within each row container, the DisplayTargetItem wrapper sits at index 1 of row.Objects (after BoolItem at index 0).
	assert.InDelta(t, row1.Objects[1].Position().X, row2.Objects[1].Position().X, 0.5, "Curated rows must align Displays column even when Preview is absent on search rows")
}

func TestQueryList_ExternalRefreshBaselineAndInteractions(t *testing.T) {
	keyring.MockInit()

	app := test.NewApp()
	defer app.Quit()
	win := app.NewWindow("QueryListLifecycle")
	defer win.Close()

	dual := []schema.DisplayOption{
		{ID: "mon-1", Label: "Display 1", Detail: "Display 1 (Primary)", Connected: true},
		{ID: "mon-2", Label: "Display 2", Detail: "Display 2 (Side)", Connected: true},
	}

	queries := []schema.Query{
		{ID: "q1", Description: "Cyberpunk", URL: "https://wallhaven.cc/1", Active: true, TargetMonitors: []string{"mon-1"}},
		{ID: "q2", Description: "Forest", URL: "https://wallhaven.cc/2", Active: false, TargetMonitors: nil},
		{ID: "q3", Description: "Synced Favorites", URL: "https://wallhaven.cc/3", Active: false, Managed: true},
	}

	var enabledID, disabledID, removedID string
	var savedTargets []string
	savedTargetsCalled := false

	sm := NewSettingsManager(win).(*SettingsManager)
	panel := schema.PanelSchema{
		Sections: []schema.SectionSchema{{
			Title: "Wallhaven",
			Items: []schema.ItemSchema{
				schema.QueryListItem{
					ID:                   "qlist",
					MaxActive:            1,
					DeleteLabel:          "Remove",
					DeleteConfirmMessage: "Delete query?",
					GetQueries:           func() []schema.Query { return queries },
					GetDisplayText:       func(q schema.Query) string { return "[WH] " + q.Description },
					GetDisplayURL:        func(schema.Query) *url.URL { u, _ := url.Parse("https://wallhaven.cc"); return u },
					EnableQuery:          func(id string) error { enabledID = id; return nil },
					DisableQuery:         func(id string) error { disabledID = id; return nil },
					RemoveQuery: func(id string) error {
						removedID = id
						filtered := queries[:0]
						for _, q := range queries {
							if q.ID != id {
								filtered = append(filtered, q)
							}
						}
						queries = filtered
						return nil
					},
					GetDisplays:       func() []schema.DisplayOption { return dual },
					GetTargetMonitors: func(id string) []string { return nil },
					SetTargetMonitors: func(_ string, targets []string) error {
						savedTargetsCalled = true
						savedTargets = targets
						return nil
					},
				},
			},
		}},
	}

	win.SetContent(sm.RenderSchema(panel))
	ql := sm.allWidgets["qlist"].(*queryListWidget)
	require.Len(t, ql.rows, 3)
	assert.True(t, ql.rows[1].activeCheck.Disabled(), "MaxActive=1 must disable second unchecked row")
	assert.True(t, ql.rows[2].deleteButton.Disabled(), "Managed row delete button must be disabled")
	assert.Equal(t, []string{"mon-1"}, sm.GetBaseline("q1_displays"))

	// 1. External MCP set_displays update re-seeds baseline when row has no pending UI edit.
	queries[0].TargetMonitors = []string{"mon-2"}
	ql.Refresh()
	assert.Equal(t, []string{"mon-2"}, sm.GetBaseline("q1_displays"))
	assert.Equal(t, "Displays: Display 2", ql.rows[0].displayButton.Text)

	// 2. Toggle q1 off -> revert back to true (clears pending callback) -> toggle q1 off + q2 on -> tap Apply.
	ql.rows[0].activeCheck.SetChecked(false)
	ql.rows[0].activeCheck.SetChecked(true)
	assert.False(t, sm.HasPendingChange("q1"))
	ql.rows[0].activeCheck.SetChecked(false)
	assert.False(t, ql.rows[1].activeCheck.Disabled())
	ql.rows[1].activeCheck.SetChecked(true)
	// Refresh while pending toggle is staged to cover isRowChecked pending branch.
	ql.Refresh()
	assert.False(t, ql.rows[0].activeCheck.Checked)
	assert.True(t, ql.rows[1].activeCheck.Checked)
	test.Tap(sm.applyButton)
	assert.Equal(t, "q1", disabledID)
	assert.Equal(t, "q2", enabledID)
	queries[0].Active = false
	queries[1].Active = true

	// Helper to collect checkboxes inside a modal overlay (recursing through Fyne WidgetRenderers).
	var findOverlayChecks func(fyne.CanvasObject, *[]*widget.Check)
	findOverlayChecks = func(o fyne.CanvasObject, checks *[]*widget.Check) {
		switch w := o.(type) {
		case *widget.Check:
			*checks = append(*checks, w)
		case *fyne.Container:
			for _, child := range w.Objects {
				findOverlayChecks(child, checks)
			}
		case fyne.Widget:
			for _, child := range test.WidgetRenderer(w).Objects() {
				findOverlayChecks(child, checks)
			}
		}
	}

	// 3a. Open Display Selection modal on q1 (currently baseline ["mon-2"]), select All Displays, tap OK.
	test.Tap(ql.rows[0].displayButton)
	overlays := win.Canvas().Overlays().List()
	require.NotEmpty(t, overlays)
	var modalChecks []*widget.Check
	findOverlayChecks(overlays[len(overlays)-1], &modalChecks)
	require.GreaterOrEqual(t, len(modalChecks), 3, "Expected All Displays + 2 monitor checkboxes")
	modalChecks[0].SetChecked(true) // All Displays -> stagedTargets = nil
	okBtn := findButtonByText(overlays[len(overlays)-1], i18n.T("OK"))
	require.NotNil(t, okBtn)
	test.Tap(okBtn)
	assert.True(t, sm.HasPendingChange("q1_displays"))
	assert.Equal(t, "Displays: All", ql.rows[0].displayButton.Text)

	// Refreshing while q1_displays has a staged pending change must preserve the staged UI state.
	ql.Refresh()
	assert.True(t, sm.HasPendingChange("q1_displays"))
	assert.Equal(t, "Displays: All", ql.rows[0].displayButton.Text)

	// 3b. Reopen Display Selection modal and revert back to Display 2 (mon-2) -> clears pending change.
	test.Tap(ql.rows[0].displayButton)
	overlays = win.Canvas().Overlays().List()
	require.NotEmpty(t, overlays)
	modalChecks = nil
	findOverlayChecks(overlays[len(overlays)-1], &modalChecks)
	require.GreaterOrEqual(t, len(modalChecks), 3)
	modalChecks[0].SetChecked(false)
	modalChecks[2].SetChecked(true) // Display 2 -> matches baseline ["mon-2"]
	okBtn = findButtonByText(overlays[len(overlays)-1], i18n.T("OK"))
	require.NotNil(t, okBtn)
	test.Tap(okBtn)
	assert.False(t, sm.HasPendingChange("q1_displays"))

	// 3c. Reopen Display Selection modal, stage All Displays again, and tap Apply Changes -> persists via SetTargetMonitors.
	test.Tap(ql.rows[0].displayButton)
	overlays = win.Canvas().Overlays().List()
	require.NotEmpty(t, overlays)
	modalChecks = nil
	findOverlayChecks(overlays[len(overlays)-1], &modalChecks)
	modalChecks[0].SetChecked(true)
	okBtn = findButtonByText(overlays[len(overlays)-1], i18n.T("OK"))
	require.NotNil(t, okBtn)
	test.Tap(okBtn)
	require.False(t, sm.applyButton.Disabled())
	test.Tap(sm.applyButton)
	assert.True(t, savedTargetsCalled)
	assert.Empty(t, savedTargets)

	// 4. Open Delete confirm dialog on active row and confirm removal via "Yes".
	queries[0].Active = true
	ql.Refresh()
	test.Tap(ql.rows[0].deleteButton)
	overlays = win.Canvas().Overlays().List()
	require.NotEmpty(t, overlays)
	yesBtn := findButtonByText(overlays[len(overlays)-1], i18n.T("Yes"))
	require.NotNil(t, yesBtn, "Confirmation dialog must expose a Yes button")
	test.Tap(yesBtn)
	assert.Equal(t, "q1", removedID)
	assert.Len(t, ql.rows, 2)

	// 5. Verify real production Wallhaven CreateQueryPanel builder renders external Config target updates cleanly.
	cfg := wallpaper.GetConfig(app.Preferences())
	cfg.SetEditionPolicy(wallpaper.EditionPolicy{Lite: false})
	wh := wallhaven.NewProvider(cfg, &http.Client{})
	qID, addErr := cfg.AddProviderQuery("Mountains", "https://wallhaven.cc/api/v1/search?q=mountains", wh.ID(), true, false)
	require.NoError(t, addErr)
	require.NotEmpty(t, qID)

	realSM := NewSettingsManager(win).(*SettingsManager)
	realPanel := wh.CreateQueryPanel(realSM, "")
	require.NotNil(t, realPanel)
	// Attach real Config target hooks matching PrefsPanelBuilder.bindItemDisplayTargeting.
	for sIdx := range realPanel.Sections {
		for iIdx := range realPanel.Sections[sIdx].Items {
			if qItem, ok := realPanel.Sections[sIdx].Items[iIdx].(schema.QueryListItem); ok {
				qItem.ID = "real_wh_qlist"
				qItem.GetDisplays = func() []schema.DisplayOption { return dual }
				qItem.GetTargetMonitors = cfg.GetQueryTargetMonitors
				qItem.SetTargetMonitors = cfg.SetQueryTargetMonitors
				realPanel.Sections[sIdx].Items[iIdx] = qItem
			}
		}
	}
	win.SetContent(realSM.RenderSchema(*realPanel))
	realQL := realSM.allWidgets["real_wh_qlist"].(*queryListWidget)
	assert.Equal(t, "Displays: All", realQL.rows[0].displayButton.Text)

	// Simulate external MCP manage_wallpaper_query(set_displays) mutating Config + calling sm.RefreshUI().
	require.NoError(t, cfg.SetQueryTargetMonitors(qID, []string{"mon-2"}))
	realSM.RefreshUI()
	assert.Equal(t, []string{"mon-2"}, realSM.GetBaseline(qID+"_displays"))
	assert.Equal(t, "Displays: Display 2", realQL.rows[0].displayButton.Text)
}

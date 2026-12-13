package ui

import (
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"
	"github.com/dixieflatline76/Spice/v2/pkg/ui/schema"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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

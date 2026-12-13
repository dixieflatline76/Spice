package ui

import (
	"image/color"
	"net/url"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"
	"github.com/dixieflatline76/Spice/v3/config"
	"github.com/dixieflatline76/Spice/v3/pkg/ui/schema"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClaimFirstLaunchLiteNotice(t *testing.T) {
	app := test.NewApp()
	defer app.Quit()
	prefs := app.Preferences()
	win := app.NewWindow("Prefs")
	defer win.Close()

	// Full edition never claims or marks shown
	assert.False(t, claimFirstLaunchLiteNotice(false, prefs))
	assert.False(t, prefs.Bool(firstLaunchLiteNoticePrefKey))

	// Nil prefs / nil parent safe guards
	assert.False(t, claimFirstLaunchLiteNotice(true, nil))
	shownNilParent, _ := showFirstLaunchLiteNotice(true, prefs, nil, nil)
	assert.False(t, shownNilParent)
	var nilApp *SpiceApp
	nilApp.maybeShowFirstLaunchLiteNotice(win)

	// Lite edition shows dialog once on first Preferences window open, then never again
	var openedURL string
	shown, onAction := showFirstLaunchLiteNotice(true, prefs, win, func(u *url.URL) error {
		openedURL = u.String()
		return nil
	})
	require.True(t, shown)
	require.NotNil(t, onAction)
	assert.True(t, prefs.Bool(firstLaunchLiteNoticePrefKey))

	// Dismiss (upgrade=false) does not open URL; Confirm (upgrade=true) opens StoreUpgradeURL()
	onAction(false)
	assert.Empty(t, openedURL)
	onAction(true)
	assert.Equal(t, config.StoreUpgradeURL(), openedURL)

	shownAgain, _ := showFirstLaunchLiteNotice(true, prefs, win, nil)
	assert.False(t, shownAgain, "Second Preferences open must not re-show Lite notice")

	nonNilApp := &SpiceApp{App: app}
	nonNilApp.maybeShowFirstLaunchLiteNotice(win)
}

func TestSettingsManager_ApplyOrdersDeactivationsBeforeActivationsAndManagesFolderPicker(t *testing.T) {
	app := test.NewApp()
	defer app.Quit()
	win := app.NewWindow("Test")
	defer win.Close()

	sm := NewSettingsManager(win).(*SettingsManager)

	allowFolder := false
	var order []string
	panel := schema.PanelSchema{
		Sections: []schema.SectionSchema{{
			Title: "Test",
			Items: []schema.ItemSchema{
				schema.BoolItem{
					Name:         "museum_z_was_active",
					Label:        "Museum Z",
					InitialValue: true,
					ApplyFunc: func(b bool) {
						if !b {
							order = append(order, "deactivate:z")
						}
					},
				},
				schema.BoolItem{
					Name:         "museum_a_newly_active",
					Label:        "Museum A",
					InitialValue: false,
					ApplyFunc: func(b bool) {
						if b {
							order = append(order, "activate:a")
						}
					},
				},
				schema.FolderPickerItem{
					Name:       "local_folder_add",
					ButtonText: "Add Folder",
					EnabledIf:  func() bool { return allowFolder },
				},
			},
		}},
	}

	_ = sm.RenderSchema(panel)
	sm.GetCheckAndEnableApplyFunc()()

	// FolderPickerItem respects EnabledIf dynamically
	pickerBtn, ok := sm.allWidgets["local_folder_add"].(*widget.Button)
	require.True(t, ok)
	assert.True(t, pickerBtn.Disabled(), "FolderPickerItem must be disabled when EnabledIf returns false")

	allowFolder = true
	sm.refreshWidgetStates()
	assert.False(t, pickerBtn.Disabled(), "FolderPickerItem must enable when EnabledIf returns true")

	// Simulate user unchecking museum_z (true -> false) and checking museum_a (false -> true)
	checkZ := sm.allWidgets["museum_z_was_active"].(*widget.Check)
	checkA := sm.allWidgets["museum_a_newly_active"].(*widget.Check)
	checkZ.SetChecked(false)
	checkA.SetChecked(true)

	// Click Apply Changes: deactivation MUST run before activation even though "museum_a" sorts before "museum_z"!
	test.Tap(sm.GetApplySettingsButton())
	assert.Equal(t, []string{"deactivate:z", "activate:a"}, order)
}

func collectCanvasTexts(obj fyne.CanvasObject, out *[]*canvas.Text) {
	switch v := obj.(type) {
	case *canvas.Text:
		*out = append(*out, v)
	case *fyne.Container:
		for _, child := range v.Objects {
			collectCanvasTexts(child, out)
		}
	}
}

func TestBuildSplashOverlay_LiteAndFull(t *testing.T) {
	expectedColor := color.RGBA{100, 50, 0, 200}

	// 1. Full Edition: only version text bottom-right, no "Lite" badge
	fullOverlay := buildSplashOverlay("v3.0.0", false)
	require.NotNil(t, fullOverlay)
	var fullTexts []*canvas.Text
	collectCanvasTexts(fullOverlay, &fullTexts)
	require.Len(t, fullTexts, 1)
	assert.Equal(t, "v3.0.0", fullTexts[0].Text)
	assert.Equal(t, expectedColor, fullTexts[0].Color)
	assert.Equal(t, float32(18), fullTexts[0].TextSize)
	assert.True(t, fullTexts[0].TextStyle.Bold)
	assert.Equal(t, fyne.TextAlignTrailing, fullTexts[0].Alignment)

	// 2. Spice Lite: adds matching "Lite" badge top-right alongside bottom-right version
	liteOverlay := buildSplashOverlay("v3.0.0", true)
	require.NotNil(t, liteOverlay)
	var liteTexts []*canvas.Text
	collectCanvasTexts(liteOverlay, &liteTexts)
	require.Len(t, liteTexts, 2)

	byText := map[string]*canvas.Text{}
	for _, txt := range liteTexts {
		byText[txt.Text] = txt
		assert.Equal(t, expectedColor, txt.Color)
		assert.Equal(t, float32(18), txt.TextSize)
		assert.True(t, txt.TextStyle.Bold)
		assert.Equal(t, fyne.TextAlignTrailing, txt.Alignment)
	}
	assert.Contains(t, byText, "Lite")
	assert.Contains(t, byText, "v3.0.0")
}

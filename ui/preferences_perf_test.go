package ui

import (
	"net/http"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"
	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/dixieflatline76/Spice/v3/pkg/ui/schema"
	"github.com/dixieflatline76/Spice/v3/pkg/wallpaper"
	"github.com/dixieflatline76/Spice/v3/pkg/wallpaper/providers/artic"
	"github.com/dixieflatline76/Spice/v3/pkg/wallpaper/providers/cleveland"
	"github.com/dixieflatline76/Spice/v3/pkg/wallpaper/providers/favorites"
	"github.com/dixieflatline76/Spice/v3/pkg/wallpaper/providers/getty"
	"github.com/dixieflatline76/Spice/v3/pkg/wallpaper/providers/googlephotos"
	"github.com/dixieflatline76/Spice/v3/pkg/wallpaper/providers/localfolder"
	"github.com/dixieflatline76/Spice/v3/pkg/wallpaper/providers/metmuseum"
	"github.com/dixieflatline76/Spice/v3/pkg/wallpaper/providers/pexels"
	"github.com/dixieflatline76/Spice/v3/pkg/wallpaper/providers/rijksmuseum"
	"github.com/dixieflatline76/Spice/v3/pkg/wallpaper/providers/smk"
	"github.com/dixieflatline76/Spice/v3/pkg/wallpaper/providers/wallhaven"
	"github.com/dixieflatline76/Spice/v3/pkg/wallpaper/providers/wikimedia"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/zalando/go-keyring"
)

func collectHeaderButtons(obj fyne.CanvasObject, out *[]*widget.Button) {
	switch o := obj.(type) {
	case *widget.Button:
		*out = append(*out, o)
	case *fyne.Container:
		for _, child := range o.Objects {
			collectHeaderButtons(child, out)
		}
	}
}

func TestRenderAccordion_LazyRendersCollapsedAndPreservesState(t *testing.T) {
	app := test.NewApp()
	defer app.Quit()
	win := app.NewWindow("LazyAccordion")

	sm := NewSettingsManager(win).(*SettingsManager)

	var appliedPanel2 bool
	accSchema := schema.AccordionSchema{
		Items: []schema.AccordionItemSchema{
			{
				Title:    "Panel 0",
				IconName: "settings",
				Open:     true,
				Content: &schema.PanelSchema{
					Sections: []schema.SectionSchema{{
						Items: []schema.ItemSchema{
							schema.BoolItem{Name: "p0_flag", Label: "P0 Flag", InitialValue: false},
						},
					}},
				},
			},
			{
				Title:     "Panel 1",
				TitleFunc: func() string { return "Panel 1 Dynamic" },
				IconBytes: []byte{0x89, 0x50, 0x4e, 0x47},
				Open:      false,
				Content: &schema.PanelSchema{
					Sections: []schema.SectionSchema{{
						Items: []schema.ItemSchema{
							schema.BoolItem{Name: "p1_flag", Label: "P1 Flag", InitialValue: false},
						},
					}},
				},
			},
			{
				Title: "Panel 2",
				Open:  false,
				Content: &schema.PanelSchema{
					Sections: []schema.SectionSchema{{
						Items: []schema.ItemSchema{
							schema.BoolItem{
								Name:         "p2_flag",
								Label:        "P2 Flag",
								InitialValue: false,
								ApplyFunc:    func(b bool) { appliedPanel2 = b },
							},
							schema.BoolItem{
								Name:         "p2_dep",
								Label:        "P2 Dependent",
								InitialValue: false,
								EnabledIf: func() bool {
									v, _ := sm.GetValue("p2_flag").(bool)
									return v
								},
							},
						},
					}},
				},
			},
		},
	}

	accObj := sm.RenderAccordion(accSchema)
	win.SetContent(accObj)

	// Only Panel 0 (Open: true) should be eagerly rendered.
	_, hasP0 := sm.registry["p0_flag"]
	_, hasP1 := sm.registry["p1_flag"]
	_, hasP2 := sm.registry["p2_flag"]
	assert.True(t, hasP0, "initially open accordion item must be rendered")
	assert.False(t, hasP1, "collapsed accordion item 1 must not be eagerly rendered")
	assert.False(t, hasP2, "collapsed accordion item 2 must not be eagerly rendered")

	// Tap Panel 2's header button -> should lazily render Panel 2 and evaluate EnabledIf.
	var headerBtns []*widget.Button
	collectHeaderButtons(accObj, &headerBtns)
	require.Len(t, headerBtns, 3)
	test.Tap(headerBtns[2])

	_, hasP2After := sm.registry["p2_flag"]
	assert.True(t, hasP2After, "tapping collapsed accordion item must lazily render it")
	_, hasP1Still := sm.registry["p1_flag"]
	assert.False(t, hasP1Still, "untouched collapsed item must remain unrendered")

	depCheck, ok := sm.allWidgets["p2_dep"].(*widget.Check)
	require.True(t, ok)
	assert.True(t, depCheck.Disabled(), "EnabledIf must be evaluated immediately upon lazy render")

	// Toggle p2_flag -> stages pending change and enables p2_dep.
	p2Check, ok := sm.allWidgets["p2_flag"].(*widget.Check)
	require.True(t, ok)
	p2Check.SetChecked(true)
	assert.False(t, depCheck.Disabled())
	assert.False(t, sm.GetApplySettingsButton().Disabled())
	assert.False(t, appliedPanel2, "staged change must not persist before Apply Changes")

	// Collapse Panel 2 (tap Panel 0) and reopen Panel 2 -> cached widget state must survive!
	headerBtns = nil
	collectHeaderButtons(accObj, &headerBtns)
	test.Tap(headerBtns[0])
	headerBtns = nil
	collectHeaderButtons(accObj, &headerBtns)
	test.Tap(headerBtns[2])
	assert.True(t, p2Check.Checked, "cached widget state must be preserved across collapse/expand")

	// Apply Changes commits the lazily rendered panel's staged change and triggers accordion refresh.
	test.Tap(sm.GetApplySettingsButton())
	assert.True(t, appliedPanel2)

	// Tapping the already-open Panel 2 cycles open to Panel 0.
	headerBtns = nil
	collectHeaderButtons(accObj, &headerBtns)
	test.Tap(headerBtns[2])

	// Trigger registered refresh callbacks.
	for _, rf := range sm.refreshFuncs {
		rf()
	}

	// Empty accordion fallback message.
	emptyObj := sm.RenderAccordion(schema.AccordionSchema{})
	require.NotNil(t, emptyObj)
	customEmpty := sm.RenderAccordion(schema.AccordionSchema{EmptyMessage: "Nothing here"})
	require.NotNil(t, customEmpty)
}

func TestTabularRowGroup_CachingAndInvalidation(t *testing.T) {
	app := test.NewApp()
	defer app.Quit()

	refreshed := 0
	grp := newTabularRowGroup(map[int]float32{0: 40}, func() { refreshed++ })

	lbl1 := widget.NewLabel("Row 1")
	btn1 := widget.NewButton("Short", nil)
	row1 := grp.addRow(lbl1, btn1)

	lbl2 := widget.NewLabel("Row 2")
	btn2 := widget.NewButton("Much Longer Button", nil)
	row2 := grp.addRow(lbl2, btn2)

	w1 := grp.colWidths()
	require.Len(t, w1, 1)
	assert.False(t, grp.dirty)

	// Repeated calls hit cache and return identical slice.
	w2 := grp.colWidths()
	assert.Equal(t, w1, w2)

	// setColMinWidth larger than current invalidates and widens.
	grp.setColMinWidth(0, w1[0]+50)
	assert.True(t, grp.dirty)
	w3 := grp.colWidths()
	assert.InDelta(t, w1[0]+50, w3[0], 0.5)

	// refresh marks dirty and triggers callback.
	grp.refresh()
	assert.True(t, grp.dirty)
	assert.Equal(t, 1, refreshed)

	// invalidate marks dirty without invoking callback.
	_ = grp.colWidths()
	grp.invalidate()
	assert.True(t, grp.dirty)
	assert.Equal(t, 1, refreshed)

	// Exercise MinSize + Layout on both rows.
	box := container.NewVBox(row1, row2)
	minSz := box.MinSize()
	assert.Greater(t, minSz.Width, float32(0))
	box.Resize(fyne.NewSize(minSz.Width+100, minSz.Height))

	// Exercise empty-cols group and nil colMinWidth map initialization.
	emptyGrp := &tabularRowGroup{dirty: true}
	emptyGrp.addRow(widget.NewLabel("Lead only"))
	assert.Nil(t, emptyGrp.colWidths())
	emptyGrp.setColMinWidth(0, 32)
	assert.Equal(t, float32(32), emptyGrp.colMinWidth[0])

	// Nil safety.
	var nilGrp *tabularRowGroup
	nilGrp.invalidate()
	nilGrp.refresh()
}

func TestPreferencesAllProviders_FastOpenBudget(t *testing.T) {
	keyring.MockInit()

	app := test.NewApp()
	defer app.Quit()
	win := app.NewWindow("PerfBudget")
	cfg := wallpaper.GetConfig(app.Preferences())
	cfg.SetEditionPolicy(wallpaper.EditionPolicy{Lite: false})
	client := &http.Client{}

	providers := []provider.ImageProvider{
		wallhaven.NewProvider(cfg, client),
		pexels.NewProvider(cfg, client),
		wikimedia.NewProvider(cfg, client),
		localfolder.NewProvider(cfg),
		googlephotos.NewProvider(cfg, client),
		favorites.NewProvider(cfg),
		metmuseum.NewProvider(cfg, client),
		artic.NewProvider(cfg, client),
		rijksmuseum.NewProvider(cfg, client),
		cleveland.NewProvider(cfg, client),
		getty.NewProvider(cfg, client),
		smk.NewProvider(cfg, client),
	}

	// Warm up one-time Fyne font loading before timing repeated Preferences opens.
	warmSM := NewSettingsManager(win).(*SettingsManager)
	_ = warmSM.RenderSchema(schema.PanelSchema{Sections: []schema.SectionSchema{{
		Title: "Warm",
		Items: []schema.ItemSchema{schema.BoolItem{Name: "w", Label: "Warm"}},
	}}})

	start := time.Now()
	sm := NewSettingsManager(win).(*SettingsManager)

	var accItems []schema.AccordionItemSchema
	for _, p := range providers {
		var sections []schema.SectionSchema
		if s := p.CreateSettingsPanel(sm); s != nil {
			sections = append(sections, s.Sections...)
		}
		if q := p.CreateQueryPanel(sm, ""); q != nil {
			sections = append(sections, q.Sections...)
		}
		accItems = append(accItems, schema.AccordionItemSchema{
			Title:   p.Name(),
			Open:    false,
			Content: &schema.PanelSchema{Sections: sections},
		})
	}
	tabs := sm.RenderTabs(schema.TabsSchema{
		Items: []schema.TabItemSchema{
			{Title: "Sources", Accordion: &schema.AccordionSchema{Items: accItems}},
		},
	})
	win.SetContent(newMinSizeContainer(tabs))
	_ = win.Content().MinSize()
	elapsed := time.Since(start)

	t.Logf("Full 12-provider Preferences build + MinSize took %v", elapsed)
	assert.Less(t, elapsed, 300*time.Millisecond, "Preferences open build should stay well under 300ms")
}

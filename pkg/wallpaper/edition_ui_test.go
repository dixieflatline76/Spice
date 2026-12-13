//go:build !linux

package wallpaper

import (
	"testing"

	"github.com/dixieflatline76/Spice/v3/config"
	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/dixieflatline76/Spice/v3/pkg/ui/schema"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type liteValueSM struct {
	*MockSettingsManager
	liveValues map[string]interface{}
	openedURLs []string
}

func newLiteValueSM() *liteValueSM {
	return &liteValueSM{
		MockSettingsManager: NewMockSettingsManager(),
		liveValues:          make(map[string]interface{}),
	}
}

func (s *liteValueSM) GetValue(name string) interface{} {
	if v, ok := s.liveValues[name]; ok {
		return v
	}
	return s.MockSettingsManager.GetValue(name)
}

func (s *liteValueSM) OpenURL(u string) {
	s.openedURLs = append(s.openedURLs, u)
}

func TestCreateCuratedQueryPanel_LiteBannerStagedOneMuseumAndHiddenDisplayPinning(t *testing.T) {
	ResetConfig()
	prefs := NewMockPreferences()
	// Simulate upgraded v2.8 user with 3 active museums in persisted Config
	cfg := newConfig(prefs, EditionPolicy{Lite: false})
	cfg.Queries = []ImageQuery{
		{ID: "m-met", Description: "⭐ Best of the Met", URL: "metmuseum_best_of", Active: true, Provider: "MetMuseum", TargetMonitors: []string{"mon-1"}},
		{ID: "m-rijks", Description: "⭐ Rijksmuseum Masterpieces", URL: "rijks_masterpieces", Active: true, Provider: "Rijksmuseum", TargetMonitors: []string{"mon-2"}},
		{ID: "m-getty", Description: "⭐ Getty Masterpieces", URL: "getty_masterpieces", Active: true, Provider: "Getty"},
	}
	cfg.SetEditionPolicy(EditionPolicy{Lite: true})

	sm := newLiteValueSM()
	metProv := &recordingFetchProvider{id: "MetMuseum", pType: provider.TypeMuseum}
	rijksProv := &recordingFetchProvider{id: "Rijksmuseum", pType: provider.TypeMuseum}

	metPanel := CreateCuratedQueryPanel(metProv, sm, cfg)
	rijksPanel := CreateCuratedQueryPanel(rijksProv, sm, cfg)
	require.NotNil(t, metPanel)
	require.NotNil(t, rijksPanel)
	require.NotEmpty(t, metPanel.Sections)
	require.NotEmpty(t, rijksPanel.Sections)

	// 1. Lite banner + Store CTA button must be present at top of Curated Collections, and NO DisplayTargetItem anywhere
	var upgradeBtn *schema.ButtonItem
	var metBestBool *schema.BoolItem
	for _, it := range metPanel.Sections[0].Items {
		switch v := it.(type) {
		case schema.ButtonItem:
			if v.Name == "MetMuseum_lite_upgrade" {
				cp := v
				upgradeBtn = &cp
			}
		case schema.HorizontalRowItem:
			for _, sub := range v.Items {
				if _, isDisplayTarget := sub.(schema.DisplayTargetItem); isDisplayTarget {
					t.Fatalf("Lite curated row %s must omit DisplayTargetItem", v.ID)
				}
				if b, ok := sub.(schema.BoolItem); ok && b.Name == "MetMuseum_metmuseum_best_of" {
					cp := b
					metBestBool = &cp
				}
				if b, ok := sub.(schema.ButtonItem); ok && b.Name == "MetMuseum_lite_upgrade" {
					cp := b
					upgradeBtn = &cp
				}
			}
		}
	}
	require.NotNil(t, upgradeBtn, "Expected Store upgrade CTA button in Lite museum panel")
	require.NotNil(t, upgradeBtn.OnPressed)
	upgradeBtn.OnPressed()
	assert.Equal(t, []string{config.StoreUpgradeURL()}, sm.openedURLs)

	require.NotNil(t, metBestBool)
	assert.True(t, metBestBool.InitialValue, "1st active museum must show checked")

	var rijksBestBool *schema.BoolItem
	for _, it := range rijksPanel.Sections[0].Items {
		if row, ok := it.(schema.HorizontalRowItem); ok {
			for _, sub := range row.Items {
				if b, ok := sub.(schema.BoolItem); ok && b.Name == "Rijksmuseum_rijks_masterpieces" {
					cp := b
					rijksBestBool = &cp
				}
			}
		}
	}
	require.NotNil(t, rijksBestBool)
	assert.False(t, rijksBestBool.InitialValue, "2nd museum must show unchecked in Lite effective view")

	// 2. Cross-museum EnabledIf: while Met is checked, Met stays enabled (so user can uncheck it) and Rijks is disabled!
	sm.liveValues["MetMuseum_metmuseum_best_of"] = true
	sm.liveValues["Rijksmuseum_rijks_masterpieces"] = false
	require.NotNil(t, metBestBool.EnabledIf)
	require.NotNil(t, rijksBestBool.EnabledIf)
	assert.True(t, metBestBool.EnabledIf(), "Currently checked museum must stay enabled so user can uncheck it")
	assert.False(t, rijksBestBool.EnabledIf(), "Unchecked museum must be disabled while 1 museum is already checked")

	// 3. Staged uncheck of Met immediately enables Rijks via EnabledIf!
	sm.liveValues["MetMuseum_metmuseum_best_of"] = false
	assert.True(t, rijksBestBool.EnabledIf(), "Unchecking active museum must enable other museum checkboxes")

	// 4. Staged check of Rijks disables Met!
	sm.liveValues["Rijksmuseum_rijks_masterpieces"] = true
	assert.False(t, metBestBool.EnabledIf(), "Checking Rijks must disable unchecked Met")
	assert.True(t, rijksBestBool.EnabledIf(), "Newly checked Rijks must stay enabled")

	// 5. Apply swap (Pass 1 unchecks Met, Pass 2 checks Rijks) even with dormant v2.8 Getty in raw Config!
	disabledCh := make(chan string, 4)
	cfg.SetQueryDisabledCallback(func(id string) {
		disabledCh <- id
	})
	metBestBool.OnChanged(false)
	metBestBool.ApplyFunc(false)
	rijksBestBool.ApplyFunc(true)
	assert.NotEmpty(t, <-disabledCh)
	effectiveIDs := cfg.GetActiveQueryIDs()
	assert.Equal(t, map[string]bool{"m-rijks": true}, effectiveIDs, "Swapping museum in Lite must cleanly activate Rijksmuseum even when v2.8 config had dormant active museums")

	// 6. Exercise fallback branches of isCuratedEntryEnabledInLite (nil sm, extra museum query not in manifest, and Full policy)
	cfg.Queries = append(cfg.Queries, ImageQuery{
		ID: "m-custom-extra", Description: "Custom", URL: "met_custom_extra", Active: true, Provider: "MetMuseum",
	})
	assert.False(t, isCuratedEntryEnabledInLite(nil, cfg, "Getty", "getty_masterpieces"))
	assert.True(t, isCuratedEntryEnabledInLite(nil, nil, "Getty", "getty_masterpieces"))
	cfg.SetEditionPolicy(EditionPolicy{Lite: false})
	assert.True(t, isCuratedEntryEnabledInLite(sm, cfg, "Getty", "getty_masterpieces"))
}

func TestPrefsPanelBuilder_LiteHidesDisplayTargetingAndUsesEffectiveTitleCounts(t *testing.T) {
	ResetConfig()
	prefs := NewMockPreferences()
	cfg := newConfig(prefs, EditionPolicy{Lite: false})
	cfg.Queries = []ImageQuery{
		{ID: "m-met", Description: "Met", URL: "metmuseum_best_of", Active: true, Provider: "MetMuseum"},
		{ID: "m-rijks", Description: "Rijks", URL: "rijks_masterpieces", Active: true, Provider: "Rijksmuseum"},
		{ID: "px-1", Description: "Ocean", URL: "https://api.pexels.com/v1/search?query=ocean", Active: true, Provider: "Pexels"},
		{ID: "wh-pub", Description: "Forest", URL: "https://wallhaven.cc/api/v1/search?q=forest", Active: true, Provider: "Wallhaven", Managed: false},
		{ID: "wh-col", Description: "♥ Collection", URL: "https://wallhaven.cc/api/v1/collections/u/1", Active: true, Provider: "Wallhaven", Managed: true},
	}

	sm := newLiteValueSM()
	metProv := &recordingFetchProvider{id: "MetMuseum", pType: provider.TypeMuseum}
	rijksProv := &recordingFetchProvider{id: "Rijksmuseum", pType: provider.TypeMuseum}
	pexelsProv := &recordingFetchProvider{id: "Pexels", pType: provider.TypeCommunity}
	whProv := &recordingFetchProvider{id: "Wallhaven", pType: provider.TypeCommunity}

	wp := &Plugin{
		cfg: cfg,
		providers: map[string]provider.ImageProvider{
			"MetMuseum":   metProv,
			"Rijksmuseum": rijksProv,
			"Pexels":      pexelsProv,
			"Wallhaven":   whProv,
		},
	}
	builder := NewPrefsPanelBuilder(wp, sm)

	// Switch to Lite
	cfg.SetEditionPolicy(EditionPolicy{Lite: true})

	// 1. attachDisplayTargeting must NOT wire GetDisplays / SetTargetMonitors in Lite
	samplePanel := &schema.PanelSchema{
		Sections: []schema.SectionSchema{{
			Items: []schema.ItemSchema{
				schema.QueryListItem{},
			},
		}},
	}
	builder.attachDisplayTargeting(samplePanel)
	qli := samplePanel.Sections[0].Items[0].(schema.QueryListItem)
	assert.Nil(t, qli.GetDisplays, "Lite must leave QueryListItem.GetDisplays nil so per-row Displays button stays hidden")
	assert.Nil(t, qli.SetTargetMonitors, "Lite must leave QueryListItem.SetTargetMonitors nil")

	// 2. createTitleFunc reflects effective active counts in Lite
	assert.Contains(t, builder.createTitleFunc(metProv)(), "(1 active)")
	assert.Equal(t, "Rijksmuseum", builder.createTitleFunc(rijksProv)(), "2nd museum inactive in Lite must not display (1 active)")
	assert.Equal(t, "Pexels", builder.createTitleFunc(pexelsProv)(), "Locked Pexels must not display active query count in Lite")
	assert.Contains(t, builder.createTitleFunc(whProv)(), "(1 active)", "Wallhaven title count must exclude managed collections in Lite")

	// 3. Under Full, attachDisplayTargeting wires GetDisplays and all counts reappear
	cfg.SetEditionPolicy(EditionPolicy{Lite: false})
	builder.attachDisplayTargeting(samplePanel)
	qliFull := samplePanel.Sections[0].Items[0].(schema.QueryListItem)
	assert.NotNil(t, qliFull.GetDisplays)
	assert.Contains(t, builder.createTitleFunc(rijksProv)(), "(1 active)")
	assert.Contains(t, builder.createTitleFunc(pexelsProv)(), "(1 active)")
	assert.Contains(t, builder.createTitleFunc(whProv)(), "(2 active)")
}

func TestApplyEditionQuotaToPanel_NormalizesAllCappedQueryLists(t *testing.T) {
	ResetConfig()
	prefs := NewMockPreferences()
	cfg := newConfig(prefs, EditionPolicy{Lite: false})
	cfg.Queries = []ImageQuery{
		{ID: "wh1", Description: "One", URL: "https://wallhaven.cc/api/v1/search?q=one", Active: true, Provider: "Wallhaven"},
		{ID: "wh2", Description: "Two", URL: "https://wallhaven.cc/api/v1/search?q=two", Active: true, Provider: "Wallhaven"},
	}

	// Nil safety guards
	var nilCfg *Config
	ApplyEditionQuotaToPanel(nilCfg, "Wallhaven", nil)
	ApplyEditionQuotaToPanel(cfg, "Wallhaven", nil)

	buildSample := func() *schema.PanelSchema {
		return &schema.PanelSchema{
			Sections: []schema.SectionSchema{{
				Items: []schema.ItemSchema{
					schema.LabelItem{Text: "Header"},
					schema.HorizontalRowItem{
						Items: []schema.ItemSchema{
							schema.QueryListItem{
								GetQueries: func() []schema.Query {
									return []schema.Query{
										{ID: "wh1", Active: true},
										{ID: "wh2", Active: true},
									}
								},
								EnableQuery:  cfg.EnableImageQuery,
								DisableQuery: cfg.DisableImageQuery,
							},
						},
					},
				},
			}},
		}
	}

	// In Full: MaxActive stays 0 and both rows stay Active
	fullPanel := buildSample()
	ApplyEditionQuotaToPanel(cfg, "Wallhaven", fullPanel)
	fullQLI := fullPanel.Sections[0].Items[1].(schema.HorizontalRowItem).Items[0].(schema.QueryListItem)
	assert.Zero(t, fullQLI.MaxActive)
	assert.True(t, fullQLI.GetQueries()[1].Active)

	// In Lite: MaxActive=1, 2nd row is masked inactive, and DisableQuery deactivates the quota group
	cfg.SetEditionPolicy(EditionPolicy{Lite: true})
	litePanel := buildSample()
	ApplyEditionQuotaToPanel(cfg, "Wallhaven", litePanel)
	// Idempotent second call (mirrors provider.CreateQueryPanel + PrefsPanelBuilder.buildProviderContent)
	ApplyEditionQuotaToPanel(cfg, "Wallhaven", litePanel)
	liteQLI := litePanel.Sections[0].Items[1].(schema.HorizontalRowItem).Items[0].(schema.QueryListItem)
	assert.Equal(t, LiteMaxActiveWallhavenQueries, liteQLI.MaxActive)
	rows := liteQLI.GetQueries()
	assert.True(t, rows[0].Active)
	assert.False(t, rows[1].Active)

	require.NoError(t, liteQLI.DisableQuery("wh1"))
	require.NoError(t, liteQLI.EnableQuery("wh2"))
	assert.Equal(t, map[string]bool{"wh2": true}, cfg.GetActiveQueryIDs())

	// Unlimited provider (Wikimedia) in Lite remains untouched
	wikiPanel := buildSample()
	ApplyEditionQuotaToPanel(cfg, "Wikimedia", wikiPanel)
	wikiQLI := wikiPanel.Sections[0].Items[1].(schema.HorizontalRowItem).Items[0].(schema.QueryListItem)
	assert.Zero(t, wikiQLI.MaxActive)
}

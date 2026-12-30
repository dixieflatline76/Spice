package wallpaper

import (
	"testing"

	"github.com/dixieflatline76/Spice/v3/config"
	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEditionPolicy_FullIdentity(t *testing.T) {
	var nilCfg *Config
	assert.Equal(t, DefaultEditionPolicy(), nilCfg.GetEditionPolicy())

	ResetConfig()
	assert.Equal(t, config.IsLite(), GetConfig(NewMockPreferences()).IsLiteEdition(), "GetConfig singleton must inherit build-tag edition policy")

	pol := EditionPolicy{Lite: false}
	assert.Equal(t, config.IsLite(), DefaultEditionPolicy().Lite)
	assert.True(t, pol.IsDisplayPinningAllowed())
	assert.True(t, pol.IsFrameToggleShortcutAllowed())
	assert.True(t, pol.IsFocusModeAllowed())
	assert.True(t, pol.IsMCPAllowed())
	assert.True(t, pol.IsAskChilliAllowed())

	for _, prov := range []string{
		"Wikimedia", "Favorites", LocalFolderProviderID, "Wallhaven",
		"GooglePhotos", "Pexels",
		"MetMuseum", "ArtInstituteChicago", "Rijksmuseum", "ClevelandMuseum",
		"Getty", "NationalPalaceMuseum", "StatensMuseumForKunst",
	} {
		assert.True(t, pol.IsProviderAllowed(prov), "Full must allow %s", prov)
		assert.True(t, pol.IsProviderSyncAllowed(prov), "Full must allow sync for %s", prov)
		grp, capN := pol.QuotaGroup(prov, nil)
		assert.Empty(t, grp, "Full must have no quota group for %s", prov)
		assert.Zero(t, capN, "Full must have 0 (unlimited) cap for %s", prov)
	}

	input := []ImageQuery{
		{ID: "gp1", Provider: "GooglePhotos", Active: true, TargetMonitors: []string{"mon-1"}},
		{ID: "px1", Provider: "Pexels", Active: true, TargetMonitors: []string{"mon-2"}},
		{ID: "wh-col", Provider: "Wallhaven", Active: true, Managed: true},
		{ID: "m1", Provider: "MetMuseum", Active: true},
		{ID: "m2", Provider: "Getty", Active: true},
	}

	got := pol.EffectiveQueries(input, nil)
	require.Equal(t, input, got)

	// Deep-copy verification: mutating returned slice or TargetMonitors must not affect input
	got[0].Active = false
	got[0].TargetMonitors[0] = "mutated"
	assert.True(t, input[0].Active)
	assert.Equal(t, []string{"mon-1"}, input[0].TargetMonitors)

	activeIDs := pol.EffectiveActiveQueryIDs(input, nil)
	assert.Equal(t, map[string]bool{
		"gp1": true, "px1": true, "wh-col": true, "m1": true, "m2": true,
	}, activeIDs)
	assert.Len(t, pol.EffectiveActiveQueries(input, nil), 5)
}

func TestEditionPolicy_LiteProviderAndQueryRules(t *testing.T) {
	pol := EditionPolicy{Lite: true}
	assert.False(t, pol.IsDisplayPinningAllowed())
	assert.True(t, pol.IsFrameToggleShortcutAllowed())
	assert.False(t, pol.IsFocusModeAllowed())
	assert.False(t, pol.IsMCPAllowed())
	assert.False(t, pol.IsAskChilliAllowed())

	assert.False(t, pol.IsProviderAllowed("GooglePhotos"))
	assert.False(t, pol.IsProviderAllowed("Pexels"))
	assert.False(t, pol.IsProviderSyncAllowed("GooglePhotos"))
	assert.False(t, pol.IsProviderSyncAllowed("Pexels"))
	assert.False(t, pol.IsProviderSyncAllowed("Wallhaven"), "Wallhaven collection sync is Full-only")

	for _, allowed := range []string{
		"Wikimedia", "Favorites", LocalFolderProviderID, "Wallhaven",
		"MetMuseum", "ArtInstituteChicago", "Rijksmuseum", "ClevelandMuseum",
		"Getty", "NationalPalaceMuseum", "StatensMuseumForKunst",
	} {
		assert.True(t, pol.IsProviderAllowed(allowed), "Lite must allow %s", allowed)
	}
	assert.True(t, pol.IsProviderSyncAllowed("MetMuseum"), "Museum remote config sync stays allowed in Lite")

	input := []ImageQuery{
		// Inactive museum first must NOT consume the 1-active-museum allowance
		{ID: "m-inactive", Provider: "MetMuseum", URL: "met_inactive", Active: false, TargetMonitors: []string{"mon-1"}},
		// Three active museums across different institutions -> only rijks1 stays active
		{ID: "rijks1", Provider: "Rijksmuseum", URL: "rijks_masterpieces", Active: true, TargetMonitors: []string{"mon-1"}},
		{ID: "getty2", Provider: "Getty", URL: "getty_masterpieces", Active: true, TargetMonitors: []string{"mon-2"}},
		{ID: "custom3", Provider: "CustomMuseum", URL: "custom_art", Active: true},
		// Inactive local folder first must NOT consume the 1-active-folder allowance
		{ID: "lf-inactive", Provider: LocalFolderProviderID, URL: "/pics/off", Active: false},
		// Two active local folders -> only lf1 stays active
		{ID: "lf1", Provider: LocalFolderProviderID, URL: "/pics/one", Active: true, TargetMonitors: []string{"mon-1"}},
		{ID: "lf2", Provider: LocalFolderProviderID, URL: "/pics/two", Active: true, TargetMonitors: []string{"mon-2"}},
		// Locked providers -> excluded from effective view
		{ID: "gp1", Provider: "GooglePhotos", URL: "album-1", Active: true},
		{ID: "px1", Provider: "Pexels", URL: "https://api.pexels.com/v1/search?query=ocean", Active: true},
		// Wallhaven: inactive public search must NOT consume the 1-active-search allowance;
		// two active public searches -> only wh-pub stays active; managed collection sync excluded
		{ID: "wh-inactive", Provider: "Wallhaven", URL: "https://wallhaven.cc/api/v1/search?q=off", Active: false},
		{ID: "wh-pub", Provider: "Wallhaven", URL: "https://wallhaven.cc/api/v1/search?q=nature", Active: true, Managed: false, TargetMonitors: []string{"mon-1"}},
		{ID: "wh-pub2", Provider: "Wallhaven", URL: "https://wallhaven.cc/api/v1/search?q=cyberpunk", Active: true, Managed: false},
		{ID: "wh-sync", Provider: "Wallhaven", URL: "https://wallhaven.cc/api/v1/collections/user/1", Active: true, Managed: true},
		// Wikimedia & Favorites -> unlimited
		{ID: "wiki1", Provider: "Wikimedia", URL: "category:Featured", Active: true, TargetMonitors: []string{"mon-1"}},
		{ID: "wiki2", Provider: "Wikimedia", URL: "page:Astronomy", Active: true},
		{ID: FavoritesQueryID, Provider: "Favorites", URL: FavoritesQueryID, Active: true, Managed: true},
	}

	provTypes := map[string]provider.ProviderType{
		"CustomMuseum": provider.TypeMuseum,
	}

	gMuseum, cMuseum := pol.QuotaGroup("CustomMuseum", provTypes)
	assert.Equal(t, QuotaGroupMuseum, gMuseum)
	assert.Equal(t, LiteMaxActiveMuseums, cMuseum)
	gLF, cLF := pol.QuotaGroup(LocalFolderProviderID, provTypes)
	assert.Equal(t, QuotaGroupLocalFolder, gLF)
	assert.Equal(t, LiteMaxActiveLocalFolders, cLF)
	gWH, cWH := pol.QuotaGroup("Wallhaven", provTypes)
	assert.Equal(t, QuotaGroupWallhaven, gWH)
	assert.Equal(t, LiteMaxActiveWallhavenQueries, cWH)
	gWiki, cWiki := pol.QuotaGroup("Wikimedia", provTypes)
	assert.Empty(t, gWiki)
	assert.Zero(t, cWiki)

	effective := pol.EffectiveQueries(input, provTypes)

	// Excluded completely: gp1, px1, wh-sync
	effectiveByID := make(map[string]ImageQuery, len(effective))
	for _, q := range effective {
		effectiveByID[q.ID] = q
		assert.Nil(t, q.TargetMonitors, "Lite must ignore per-display pinning on %s", q.ID)
	}
	assert.NotContains(t, effectiveByID, "gp1")
	assert.NotContains(t, effectiveByID, "px1")
	assert.NotContains(t, effectiveByID, "wh-sync")

	// Museums: rijks1 active, getty2 & custom3 non-destructively inactive in effective view
	assert.False(t, effectiveByID["m-inactive"].Active)
	assert.True(t, effectiveByID["rijks1"].Active)
	assert.False(t, effectiveByID["getty2"].Active)
	assert.False(t, effectiveByID["custom3"].Active)

	// Local folders: lf1 active, lf2 non-destructively inactive in effective view
	assert.False(t, effectiveByID["lf-inactive"].Active)
	assert.True(t, effectiveByID["lf1"].Active)
	assert.False(t, effectiveByID["lf2"].Active)

	// Wallhaven public searches: wh-pub active, wh-pub2 non-destructively inactive in effective view
	assert.False(t, effectiveByID["wh-inactive"].Active)
	assert.True(t, effectiveByID["wh-pub"].Active)
	assert.False(t, effectiveByID["wh-pub2"].Active)

	// Unlimited sources
	assert.True(t, effectiveByID["wiki1"].Active)
	assert.True(t, effectiveByID["wiki2"].Active)
	assert.True(t, effectiveByID[FavoritesQueryID].Active)

	// Input slice must remain completely untouched
	assert.True(t, input[2].Active, "getty2 must remain Active in raw input slice")
	assert.Equal(t, []string{"mon-2"}, input[2].TargetMonitors, "TargetMonitors must remain intact in raw input slice")
	assert.True(t, input[6].Active, "lf2 must remain Active in raw input slice")
	assert.True(t, input[11].Active, "wh-pub2 must remain Active in raw input slice")

	// EffectiveActiveQueryIDs matches exact surviving active IDs
	activeIDs := pol.EffectiveActiveQueryIDs(input, provTypes)
	assert.Equal(t, map[string]bool{
		"rijks1":         true,
		"lf1":            true,
		"wh-pub":         true,
		"wiki1":          true,
		"wiki2":          true,
		FavoritesQueryID: true,
	}, activeIDs)

	activeList := pol.EffectiveActiveQueries(input, provTypes)
	assert.Len(t, activeList, 6)
}

func TestConfig_FreshInstallLiteStarterSeed_PreservesExistingConfigs(t *testing.T) {
	t.Run("FreshLiteInstallSeedsSingleActiveMuseum", func(t *testing.T) {
		ResetConfig()
		prefs := NewMockPreferences()
		cfg := newConfig(prefs, EditionPolicy{Lite: true})

		pol := cfg.GetEditionPolicy()
		assert.True(t, pol.Lite)

		activeMuseums := 0
		totalMuseums := 0
		activeWallhaven := 0
		activeWikimedia := 0
		var activeMuseumURL string
		var activeWikimediaURL string
		for _, q := range cfg.GetQueries() {
			if pol.IsMuseumProvider(q.Provider, nil) {
				totalMuseums++
				if q.Active {
					activeMuseums++
					activeMuseumURL = q.URL
				}
			}
			if q.Provider == "Wikimedia" && q.Active {
				activeWikimedia++
				activeWikimediaURL = q.URL
			}
			if q.Provider == "Wallhaven" {
				assert.Contains(t, q.URL, "categories=100")
				assert.Contains(t, q.URL, "purity=100")
				assert.NotContains(t, q.URL, "atleast=", "Starter Wallhaven queries must let WithResolution adapt dynamically to the user's displays")
				if q.Active {
					activeWallhaven++
					assert.Equal(t, "Toplist Landscapes", q.Description)
				}
			}
		}
		assert.Equal(t, 7, totalMuseums, "All 7 starter museum entries should still exist in Config")
		assert.Equal(t, 1, activeMuseums, "Fresh Lite install must seed only 1 active museum so UI checkboxes match reality")
		assert.Equal(t, 1, activeWallhaven, "Fresh Lite install must seed 1 active clean Wallhaven starter query")
		assert.Equal(t, 1, activeWikimedia, "Fresh install must enable only Wikimedia Featured Astronomy by default")
		assert.Equal(t, "page:Commons:Featured_pictures/Astronomy", activeWikimediaURL)
		assert.Equal(t, "metmuseum_best_of", activeMuseumURL)
	})

	t.Run("ExistingPersistedConfigIsNeverOverwrittenOnLiteUpgrade", func(t *testing.T) {
		ResetConfig()
		prefs := NewMockPreferences()
		fullCfg := newConfig(prefs, EditionPolicy{Lite: false})

		// Verify fresh Full install seeds 6 active museums (NPM is inactive by default)
		defaultActiveMuseums := 0
		for _, q := range fullCfg.GetQueries() {
			if fullCfg.GetEditionPolicy().IsMuseumProvider(q.Provider, nil) {
				if q.Active {
					defaultActiveMuseums++
				} else {
					assert.Equal(t, "npm_masterpieces", q.URL)
					// Simulate user enabling all 7 museums in Full before saving
					assert.NoError(t, fullCfg.EnableImageQuery(q.ID))
				}
			}
		}
		assert.Equal(t, 6, defaultActiveMuseums, "Fresh Full install should seed 6 active museums with NPM disabled by default")
		fullCfg.Save()

		// Now boot Lite against those same saved preferences:
		// disabled NPM is auto-deactivated on load while all 6 active museums are preserved non-destructively
		liteCfg := newConfig(prefs, EditionPolicy{Lite: true})
		rawActiveMuseums := 0
		for _, q := range liteCfg.GetQueries() {
			if liteCfg.GetEditionPolicy().IsMuseumProvider(q.Provider, nil) && q.Active {
				rawActiveMuseums++
			}
		}
		assert.Equal(t, 6, rawActiveMuseums, "Saved enabled museum queries must never be destructively overwritten on Lite launch")

		// Effective active query IDs enforce the 1-museum cap non-destructively
		effectiveIDs := liteCfg.GetActiveQueryIDs()
		effectiveActiveMuseums := 0
		for _, q := range liteCfg.GetQueries() {
			if liteCfg.GetEditionPolicy().IsMuseumProvider(q.Provider, nil) && effectiveIDs[q.ID] {
				effectiveActiveMuseums++
			}
		}
		assert.Equal(t, 1, effectiveActiveMuseums, "Effective active queries in Lite must cap museums at 1")
	})
}

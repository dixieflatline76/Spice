//go:build !linux

package wallpaper

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestConfigMigration_LegacyToUnified(t *testing.T) {
	// 1. Setup Legacy JSON
	legacyJSON := `{
		"query_urls": [
			{"url": "http://wallhaven.cc/legacy1", "active": true}
		]
	}`

	// 2. Setup Mock Preferences
	p := NewMockPreferences()
	p.SetString("wallhaven_image_queries", legacyJSON)

	// 3. Load Config
	// GetConfig calls loadFromPrefs internally
	ResetConfig() // Ensure fresh instance
	cfg := GetConfig(p)

	// 4. Verify Migration
	assert.NotEmpty(t, cfg.Queries)

	// Check content
	foundWallhaven := false

	for _, q := range cfg.Queries {
		if q.URL == "http://wallhaven.cc/legacy1" {
			foundWallhaven = true
			assert.Equal(t, "Wallhaven", q.Provider)
			assert.NotEmpty(t, q.ID)
		}
	}

	assert.True(t, foundWallhaven, "Legacy Wallhaven query not migrated")

	// Verify Favorites was added
	foundFav := false
	for _, q := range cfg.Queries {
		if q.ID == FavoritesQueryID {
			foundFav = true
			break
		}
	}
	assert.True(t, foundFav, "Favorites query should be auto-added")
}

func TestConfigMigration_PrunesAndMigratesStaleCuratedQueries(t *testing.T) {
	legacyJSON := `{
		"queries": [
			{"id": "1", "desc": "⭐ Best of SMK", "url": "smk_highlights", "active": false, "provider": "StatensMuseumForKunst"},
			{"id": "2", "desc": "Best of SMK", "url": "Best of SMK", "active": true, "provider": "StatensMuseumForKunst"},
			{"id": "3", "desc": "European Old Masters (1300-1800)", "url": "European Old Masters (1300-1800)", "active": false, "provider": "StatensMuseumForKunst"},
			{"id": "4", "desc": "⭐ Best of The Met", "url": "spice_melange", "active": true, "provider": "MetMuseum"},
			{"id": "5", "desc": "Direct Met Object", "url": "object:436535", "active": true, "provider": "MetMuseum"},
			{"id": "6", "desc": "Dutch Golden Age", "url": "rijks_golden_age", "active": false, "provider": "Rijksmuseum"},
			{"id": "7", "desc": "⭐ NPM Masterpieces", "url": "npm_masterpieces", "active": true, "provider": "NationalPalaceMuseum"}
		]
	}`

	p := NewMockPreferences()
	p.SetString("wallhaven_image_queries", legacyJSON)

	ResetConfig()
	cfg := GetConfig(p)

	byProviderURL := make(map[string]ImageQuery)
	for _, q := range cfg.Queries {
		byProviderURL[q.Provider+":"+q.URL] = q
	}

	// Duplicate stale "Best of SMK" and orphaned "European Old Masters" + "rijks_golden_age" must be pruned
	assert.Contains(t, byProviderURL, "StatensMuseumForKunst:smk_highlights")
	assert.NotContains(t, byProviderURL, "StatensMuseumForKunst:Best of SMK")
	assert.NotContains(t, byProviderURL, "StatensMuseumForKunst:European Old Masters (1300-1800)")
	assert.NotContains(t, byProviderURL, "Rijksmuseum:rijks_golden_age")

	// Standalone legacy "spice_melange" must upgrade in place to "metmuseum_best_of", and "object:..." must survive
	assert.Contains(t, byProviderURL, "MetMuseum:metmuseum_best_of")
	assert.True(t, byProviderURL["MetMuseum:metmuseum_best_of"].Active)
	assert.NotContains(t, byProviderURL, "MetMuseum:spice_melange")
	assert.Contains(t, byProviderURL, "MetMuseum:object:436535")

	// Disabled canonical museum provider (NationalPalaceMuseum) must be preserved non-destructively with Active=false
	assert.Contains(t, byProviderURL, "NationalPalaceMuseum:npm_masterpieces")
	assert.False(t, byProviderURL["NationalPalaceMuseum:npm_masterpieces"].Active)
}

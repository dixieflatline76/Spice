//go:build !linux

package wallpaper

import (
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/zalando/go-keyring"
)

func TestConfig_LiteLocalFolderLimits(t *testing.T) {
	ResetConfig()
	prefs := NewMockPreferences()
	cfg := newConfig(prefs, EditionPolicy{Lite: true})
	cfg.Queries = nil

	dir1 := filepath.Join(t.TempDir(), "FolderOne")
	dir2 := filepath.Join(t.TempDir(), "FolderTwo")

	// 1st local folder: add inactive + enable (mirrors FolderPickerItem flow) succeeds
	id1, err := cfg.AddLocalFolderQuery("Folder One", dir1, false)
	require.NoError(t, err)
	require.NoError(t, cfg.EnableImageQuery(id1))

	// 2nd local folder in Lite: blocked with ErrEditionLimit
	_, err = cfg.AddLocalFolderQuery("Folder Two", dir2, false)
	assert.ErrorIs(t, err, ErrEditionLimit)
	_, err = cfg.AddLocalFolderQuery("Folder Two", dir2, true)
	assert.ErrorIs(t, err, ErrEditionLimit)

	// Upgrade scenario: 2 local folders were saved previously in Full
	cfg.SetEditionPolicy(EditionPolicy{Lite: false})
	id2, err := cfg.AddLocalFolderQuery("Folder Two", dir2, false)
	require.NoError(t, err)

	// Back in Lite: enabling id2 while id1 is active fails with ErrEditionLimit
	cfg.SetEditionPolicy(EditionPolicy{Lite: true})
	err = cfg.EnableImageQuery(id2)
	assert.ErrorIs(t, err, ErrEditionLimit)

	// Disabling id1 succeeds, and then enabling id2 succeeds!
	require.NoError(t, cfg.DisableImageQuery(id1))
	require.NoError(t, cfg.EnableImageQuery(id2))
}

func TestConfig_LiteMuseumLimits(t *testing.T) {
	ResetConfig()
	prefs := NewMockPreferences()
	cfg := newConfig(prefs, EditionPolicy{Lite: true})

	// Fresh Lite config already seeded 1 active museum (metmuseum_best_of)
	metID := ""
	rijksID := ""
	for _, q := range cfg.GetQueries() {
		if q.URL == "metmuseum_best_of" {
			metID = q.ID
		}
		if q.URL == "rijks_masterpieces" {
			rijksID = q.ID
		}
	}
	require.NotEmpty(t, metID)
	require.NotEmpty(t, rijksID)

	// Re-applying active=true on the ALREADY active museum is idempotent
	_, err := cfg.SetOrCreateCuratedQueryActive("⭐ Best of the Met", "metmuseum_best_of", "MetMuseum", true)
	require.NoError(t, err)
	require.NoError(t, cfg.EnableImageQuery(metID))

	// Activating a 2nd museum collection via either SetOrCreateCuratedQueryActive or EnableImageQuery fails
	_, err = cfg.SetOrCreateCuratedQueryActive("⭐ Rijksmuseum Masterpieces", "rijks_masterpieces", "Rijksmuseum", true)
	assert.ErrorIs(t, err, ErrEditionLimit)
	_, err = cfg.SetOrCreateCuratedQueryActive("Brand New Curated", "met_new_set", "MetMuseum", true)
	assert.ErrorIs(t, err, ErrEditionLimit)
	err = cfg.EnableImageQuery(rijksID)
	assert.ErrorIs(t, err, ErrEditionLimit)
	_, err = cfg.AddMetMuseumQuery("Direct Add Active", "met_direct", true)
	assert.ErrorIs(t, err, ErrEditionLimit)

	// Unchecking the 1st museum always succeeds, after which checking Rijksmuseum succeeds!
	_, err = cfg.SetOrCreateCuratedQueryActive("⭐ Best of the Met", "metmuseum_best_of", "MetMuseum", false)
	require.NoError(t, err)
	_, err = cfg.SetOrCreateCuratedQueryActive("⭐ Rijksmuseum Masterpieces", "rijks_masterpieces", "Rijksmuseum", true)
	require.NoError(t, err)

	qRijks, ok := cfg.GetQuery(rijksID)
	require.True(t, ok)
	assert.True(t, qRijks.Active)
}

func TestConfig_LiteLockedProvidersAndManagedWallhaven(t *testing.T) {
	ResetConfig()
	prefs := NewMockPreferences()
	cfg := newConfig(prefs, EditionPolicy{Lite: false})
	cfg.Queries = nil

	// Seed pre-existing queries in Full (including an active Managed Wallhaven collection, which must NOT
	// consume the 1-active-public-search slot once switched to Lite!)
	gpID, err := cfg.AddGooglePhotosQuery("Family Album", "album-1", false)
	require.NoError(t, err)
	pxID, err := cfg.AddPexelsQuery("Ocean", "https://api.pexels.com/v1/search?query=ocean", false)
	require.NoError(t, err)
	whManagedID, err := cfg.AddProviderQuery("♥ Collection: Cyberpunk", "https://wallhaven.cc/api/v1/collections/u/1", "Wallhaven", true, true)
	require.NoError(t, err)

	// Switch to Lite
	cfg.SetEditionPolicy(EditionPolicy{Lite: true})

	// Adding GooglePhotos, Pexels, or managed Wallhaven queries returns ErrEditionLimit
	_, err = cfg.AddGooglePhotosQuery("New Album", "album-2", true)
	assert.ErrorIs(t, err, ErrEditionLimit)
	_, err = cfg.AddPexelsQuery("Mountains", "https://api.pexels.com/v1/search?query=mountains", true)
	assert.ErrorIs(t, err, ErrEditionLimit)
	_, err = cfg.AddProviderQuery("♥ Collection: SciFi", "https://wallhaven.cc/api/v1/collections/u/2", "Wallhaven", true, true)
	assert.ErrorIs(t, err, ErrEditionLimit)

	// Enabling pre-existing locked queries returns ErrEditionLimit
	assert.ErrorIs(t, cfg.EnableImageQuery(gpID), ErrEditionLimit)
	assert.ErrorIs(t, cfg.EnableImageQuery(pxID), ErrEditionLimit)
	assert.ErrorIs(t, cfg.EnableImageQuery(whManagedID), ErrEditionLimit)

	// Public Wallhaven searches: 1st active search allowed; adding a 2nd search (e.g. via Browser Extension)
	// saves cleanly as inactive (clamped) rather than erroring, and enabling a 2nd while 1st is active returns ErrEditionLimit
	wh1ID, err := cfg.AddImageQuery("WH Public 1", "https://wallhaven.cc/api/v1/search?q=landscape", true)
	require.NoError(t, err)
	wh2ID, err := cfg.AddImageQuery("WH Public 2", "https://wallhaven.cc/api/v1/search?q=minimal", true)
	require.NoError(t, err)
	wh1Q, ok := cfg.GetQuery(wh1ID)
	require.True(t, ok)
	assert.True(t, wh1Q.Active)
	wh2Q, ok := cfg.GetQuery(wh2ID)
	require.True(t, ok)
	assert.False(t, wh2Q.Active, "2nd added Wallhaven search in Lite must save clamped as inactive when 1 is already active")
	assert.ErrorIs(t, cfg.EnableImageQuery(wh2ID), ErrEditionLimit, "Enabling a 2nd Wallhaven search while 1st is active must fail in Lite")

	// Deactivating via DisableQuotaGroupQueries(QuotaGroupWallhaven) lets wh2ID activate cleanly
	cfg.DisableQuotaGroupQueries(QuotaGroupWallhaven)
	cfg.DisableQuotaGroupQueries("") // no-op guard
	require.NoError(t, cfg.EnableImageQuery(wh2ID))
	effWH := cfg.GetEffectiveQueriesByProvider("Wallhaven")
	require.Len(t, effWH, 2, "GetEffectiveQueriesByProvider must omit managed Wallhaven collection in Lite")
	assert.True(t, effWH[0].Active)
	assert.False(t, effWH[1].Active)

	// Wikimedia and Favorites remain open and unlimited
	_, err = cfg.AddWikimediaQuery("Wiki 1", "category:Featured_1", true)
	require.NoError(t, err)
	_, err = cfg.AddWikimediaQuery("Wiki 2", "category:Featured_2", true)
	require.NoError(t, err)
	_, err = cfg.AddFavoritesQuery("Favorites", FavoritesQueryID, true)
	require.NoError(t, err)
}

func TestConfig_LiteDisplayTargetingGuards(t *testing.T) {
	ResetConfig()
	prefs := NewMockPreferences()
	cfg := newConfig(prefs, EditionPolicy{Lite: true})

	qID, err := cfg.AddWikimediaQuery("Wiki", "category:Art", true)
	require.NoError(t, err)

	assert.ErrorIs(t, cfg.SetQueryTargetMonitors(qID, []string{"mon-1"}), ErrEditionLimit)
	_, err = cfg.SetOrCreateCuratedQueryTargets("⭐ Best of the Met", "metmuseum_best_of", "MetMuseum", []string{"mon-1"})
	assert.ErrorIs(t, err, ErrEditionLimit)

	// Clearing to All Displays (nil / empty) is harmless
	require.NoError(t, cfg.SetQueryTargetMonitors(qID, nil))
	_, err = cfg.SetOrCreateCuratedQueryTargets("⭐ Best of the Met", "metmuseum_best_of", "MetMuseum", nil)
	require.NoError(t, err)
}

func TestConfig_LiteWallhavenKeyringAndSyncIgnoredNonDestructively(t *testing.T) {
	keyring.MockInit()
	ResetConfig()
	prefs := NewMockPreferences()
	cfg := newConfig(prefs, EditionPolicy{Lite: false})

	cfg.SetWallhavenAPIKey("wh-secret-key-123")
	cfg.SetWallhavenSyncEnabled(true)
	assert.Equal(t, "wh-secret-key-123", cfg.GetWallhavenAPIKey())
	assert.True(t, cfg.GetWallhavenSyncEnabled())

	// In Lite, stored Wallhaven key and sync flag are ignored without deleting keyring or prefs
	cfg.SetEditionPolicy(EditionPolicy{Lite: true})
	assert.Empty(t, cfg.GetWallhavenAPIKey(), "Lite must never return or send stored Wallhaven API key")
	assert.False(t, cfg.GetWallhavenSyncEnabled(), "Lite must report Wallhaven sync disabled")

	// Upgrading to Full immediately restores both!
	cfg.SetEditionPolicy(EditionPolicy{Lite: false})
	assert.Equal(t, "wh-secret-key-123", cfg.GetWallhavenAPIKey(), "Stored keyring key must remain intact for Full")
	assert.True(t, cfg.GetWallhavenSyncEnabled(), "Stored sync preference must remain intact for Full")
}

func TestConfig_DisableAllLocalFolderQueries(t *testing.T) {
	ResetConfig()
	prefs := NewMockPreferences()
	cfg := newConfig(prefs, EditionPolicy{Lite: false})
	cfg.Queries = nil

	f1, err := cfg.AddLocalFolderQuery("Folder 1", filepath.Join(t.TempDir(), "f1"), true)
	require.NoError(t, err)
	f2, err := cfg.AddLocalFolderQuery("Folder 2", filepath.Join(t.TempDir(), "f2"), true)
	require.NoError(t, err)
	wikiID, err := cfg.AddWikimediaQuery("Wiki", "category:Art", true)
	require.NoError(t, err)

	var disabled []string
	var mu sync.Mutex
	done := make(chan struct{}, 2)
	cfg.SetQueryDisabledCallback(func(queryID string) {
		mu.Lock()
		disabled = append(disabled, queryID)
		mu.Unlock()
		done <- struct{}{}
	})

	cfg.SetEditionPolicy(EditionPolicy{Lite: true})
	cfg.DisableAllLocalFolderQueries()

	for range 2 {
		<-done
	}

	// Second call when none active is a clean no-op
	cfg.DisableAllLocalFolderQueries()

	// Both local folders remain saved non-destructively, both deactivated, so f1 or f2 can now be enabled cleanly
	lfQueries := cfg.GetLocalFolderQueries()
	require.Len(t, lfQueries, 2)
	assert.False(t, lfQueries[0].Active)
	assert.False(t, lfQueries[1].Active)
	mu.Lock()
	assert.ElementsMatch(t, []string{f1, f2}, disabled)
	mu.Unlock()

	// Non-local-folder queries remain untouched
	wq, ok := cfg.GetQuery(wikiID)
	require.True(t, ok)
	assert.True(t, wq.Active)

	// Enabling f1 (previously dormant second folder) now succeeds in Lite without ErrEditionLimit
	require.NoError(t, cfg.EnableImageQuery(f1))
	assert.Equal(t, map[string]bool{f1: true, wikiID: true}, cfg.GetActiveQueryIDs())
}

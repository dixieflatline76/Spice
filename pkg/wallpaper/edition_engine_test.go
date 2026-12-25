//go:build !linux

package wallpaper

import (
	"context"
	"fmt"
	"image"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/dixieflatline76/Spice/v3/pkg/ui/schema"
	"github.com/dixieflatline76/Spice/v3/pkg/ui/setting"
	"github.com/dixieflatline76/Spice/v3/util"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

type recordingFetchProvider struct {
	id                string
	pType             provider.ProviderType
	supportsUserQuery bool
	parseFn           func(string) (string, error)

	mu          sync.Mutex
	fetchedURLs []string
}

func (r *recordingFetchProvider) ID() string                   { return r.id }
func (r *recordingFetchProvider) Name() string                 { return r.id }
func (r *recordingFetchProvider) Title() string                { return r.id }
func (r *recordingFetchProvider) GetProviderIcon() interface{} { return nil }
func (r *recordingFetchProvider) Type() provider.ProviderType  { return r.pType }
func (r *recordingFetchProvider) GetAttributionType() provider.AttributionType {
	return provider.AttributionBy
}
func (r *recordingFetchProvider) HomeURL() string           { return "https://example.com" }
func (r *recordingFetchProvider) SupportsUserQueries() bool { return r.supportsUserQuery }
func (r *recordingFetchProvider) ParseURL(u string) (string, error) {
	if r.parseFn != nil {
		return r.parseFn(u)
	}
	return "", fmt.Errorf("unsupported")
}
func (r *recordingFetchProvider) FetchImages(_ context.Context, apiURL string, _ int) ([]provider.Image, error) {
	r.mu.Lock()
	r.fetchedURLs = append(r.fetchedURLs, apiURL)
	idx := len(r.fetchedURLs)
	r.mu.Unlock()
	return []provider.Image{{
		ID:       fmt.Sprintf("%s_img_%d", r.id, idx),
		Path:     "https://example.com/img.jpg",
		Provider: r.id,
	}}, nil
}
func (r *recordingFetchProvider) EnrichImage(_ context.Context, img provider.Image) (provider.Image, error) {
	return img, nil
}
func (r *recordingFetchProvider) CreateSettingsPanel(_ setting.SettingsManager) *schema.PanelSchema {
	return nil
}
func (r *recordingFetchProvider) CreateQueryPanel(_ setting.SettingsManager, _ string) *schema.PanelSchema {
	return nil
}

func (r *recordingFetchProvider) urls() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := make([]string, len(r.fetchedURLs))
	copy(cp, r.fetchedURLs)
	return cp
}

func (r *recordingFetchProvider) reset() {
	r.mu.Lock()
	r.fetchedURLs = nil
	r.mu.Unlock()
}

type liteRecordingSubmitter struct {
	mu   sync.Mutex
	jobs []DownloadJob
}

func (n *liteRecordingSubmitter) Submit(_ context.Context, job DownloadJob) bool {
	n.mu.Lock()
	n.jobs = append(n.jobs, job)
	n.mu.Unlock()
	return true
}

func TestFetchNewImages_LitePolicyEnforcesCapsAndRestoresOnFull(t *testing.T) {
	ResetConfig()
	prefs := NewMockPreferences()
	cfg := newConfig(prefs, EditionPolicy{Lite: false})
	cfg.Queries = []ImageQuery{
		{ID: "m1", Description: "Met", URL: "met_1", Active: true, Provider: "MetMuseum", TargetMonitors: []string{"unplugged-mon"}},
		{ID: "m2", Description: "Rijks", URL: "rijks_2", Active: true, Provider: "Rijksmuseum"},
		{ID: "m3", Description: "Getty", URL: "getty_3", Active: true, Provider: "Getty"},
		{ID: "lf1", Description: "Folder 1", URL: "/photos/one", Active: true, Provider: LocalFolderProviderID},
		{ID: "lf2", Description: "Folder 2", URL: "/photos/two", Active: true, Provider: LocalFolderProviderID},
		{ID: "gp1", Description: "Album", URL: "gp_album", Active: true, Provider: "GooglePhotos"},
		{ID: "px1", Description: "Pexels", URL: "https://api.pexels.com/v1/search?query=sea", Active: true, Provider: "Pexels"},
		{ID: "wh-pub", Description: "WH Public", URL: "https://wallhaven.cc/api/v1/search?q=forest", Active: true, Provider: "Wallhaven", Managed: false},
		{ID: "wh-pub2", Description: "WH Public 2", URL: "https://wallhaven.cc/api/v1/search?q=mountains", Active: true, Provider: "Wallhaven", Managed: false},
		{ID: "wh-sync", Description: "WH Sync", URL: "https://wallhaven.cc/api/v1/collections/u/1", Active: true, Provider: "Wallhaven", Managed: true},
		{ID: "wk1", Description: "Wiki 1", URL: "category:One", Active: true, Provider: "Wikimedia"},
		{ID: "wk2", Description: "Wiki 2", URL: "category:Two", Active: true, Provider: "Wikimedia"},
	}

	tempDir := t.TempDir()
	store := NewImageStore()
	fm := NewFileManager(tempDir)
	store.SetFileManager(fm, filepath.Join(tempDir, "cache.json"))
	osStub := &dynamicMonitorStubOS{
		monitors: []Monitor{{ID: 0, Name: "Main", DevicePath: "connected-mon", Rect: image.Rect(0, 0, 2560, 1440), Primary: true}},
	}
	store.SetOS(osStub)
	submitter := &liteRecordingSubmitter{}

	provs := map[string]*recordingFetchProvider{
		"MetMuseum":           {id: "MetMuseum", pType: provider.TypeMuseum},
		"Rijksmuseum":         {id: "Rijksmuseum", pType: provider.TypeMuseum},
		"Getty":               {id: "Getty", pType: provider.TypeMuseum},
		LocalFolderProviderID: {id: LocalFolderProviderID, pType: provider.TypePersonal},
		"GooglePhotos":        {id: "GooglePhotos", pType: provider.TypePersonal},
		"Pexels":              {id: "Pexels", pType: provider.TypeCommunity},
		"Wallhaven":           {id: "Wallhaven", pType: provider.TypeCommunity},
		"Wikimedia":           {id: "Wikimedia", pType: provider.TypeCommunity},
	}

	mgr := &MockPluginManager{}
	mgr.On("NotifyUser", mock.Anything, mock.Anything).Maybe()

	wp := &Plugin{
		ctx:                context.Background(),
		os:                 osStub,
		cfg:                cfg,
		store:              store,
		fm:                 fm,
		jobSubmitter:       submitter,
		fetchingInProgress: util.NewSafeBool(),
		interrupt:          util.NewSafeBoolWithValue(false),
		queryPages:         make(map[string]*util.SafeCounter),
		providers:          make(map[string]provider.ImageProvider, len(provs)),
		manager:            mgr,
	}
	for k, v := range provs {
		wp.providers[k] = v
	}

	// 1. Run under Lite policy
	cfg.SetEditionPolicy(EditionPolicy{Lite: true})
	wp.FetchNewImages(true)

	require.Eventually(t, func() bool {
		submitter.mu.Lock()
		jobCount := len(submitter.jobs)
		submitter.mu.Unlock()
		if jobCount != 5 {
			return false
		}
		// Ensure all Phase 1 fetchFromProvider goroutines have released inFlightQueries
		// before Phase 2 resets provider mocks and re-fetches the same query IDs.
		inFlight := false
		wp.inFlightQueries.Range(func(_, _ any) bool {
			inFlight = true
			return false
		})
		return !inFlight
	}, 3*time.Second, 20*time.Millisecond)

	// Note m1 had TargetMonitors=["unplugged-mon"], which would be dormant in Full,
	// but in Lite display pinning is ignored so m1 fetches across All Displays!
	assert.Equal(t, []string{"met_1"}, provs["MetMuseum"].urls())
	assert.Empty(t, provs["Rijksmuseum"].urls(), "2nd active museum must be skipped in Lite")
	assert.Empty(t, provs["Getty"].urls(), "3rd active museum must be skipped in Lite")
	assert.Equal(t, []string{"/photos/one"}, provs[LocalFolderProviderID].urls(), "Only 1st active local folder may fetch in Lite")
	assert.Empty(t, provs["GooglePhotos"].urls(), "GooglePhotos must not fetch in Lite")
	assert.Empty(t, provs["Pexels"].urls(), "Pexels must not fetch in Lite")
	assert.Equal(t, []string{"https://wallhaven.cc/api/v1/search?q=forest"}, provs["Wallhaven"].urls(), "Public Wallhaven search must work while managed collection is skipped")
	assert.Len(t, provs["Wikimedia"].urls(), 2, "Wikimedia must remain unlimited in Lite")

	// 2. Restore Full policy on the SAME Config -> everything comes back with zero data loss!
	for _, p := range provs {
		p.reset()
	}
	submitter.mu.Lock()
	submitter.jobs = nil
	submitter.mu.Unlock()
	osStub.monitors = append(osStub.monitors, Monitor{ID: 1, Name: "Portrait", DevicePath: "unplugged-mon", Rect: image.Rect(0, 0, 1440, 2560)})

	cfg.SetEditionPolicy(EditionPolicy{Lite: false})
	wp.FetchNewImages(true)

	require.Eventually(t, func() bool {
		submitter.mu.Lock()
		defer submitter.mu.Unlock()
		return len(submitter.jobs) == 12
	}, 3*time.Second, 20*time.Millisecond)

	assert.Equal(t, []string{"met_1"}, provs["MetMuseum"].urls())
	assert.Equal(t, []string{"rijks_2"}, provs["Rijksmuseum"].urls())
	assert.Equal(t, []string{"getty_3"}, provs["Getty"].urls())
	assert.Len(t, provs[LocalFolderProviderID].urls(), 2)
	assert.Equal(t, []string{"gp_album"}, provs["GooglePhotos"].urls())
	assert.Equal(t, []string{"https://api.pexels.com/v1/search?query=sea"}, provs["Pexels"].urls())
	assert.Len(t, provs["Wallhaven"].urls(), 3, "2nd public search and managed Wallhaven collection must both resume in Full")
}

func TestSyncProviders_LiteSkipsWallhavenUserSyncButAllowsMuseumRemoteSync(t *testing.T) {
	ResetConfig()
	prefs := NewMockPreferences()
	cfg := newConfig(prefs, EditionPolicy{Lite: true})

	wp := &Plugin{
		ctx:                context.Background(),
		cfg:                cfg,
		fetchingInProgress: util.NewSafeBool(),
		queryPages:         make(map[string]*util.SafeCounter),
		providers:          make(map[string]provider.ImageProvider),
		httpClient:         &http.Client{Timeout: 10 * time.Millisecond},
		store:              NewImageStore(),
		fm:                 NewFileManager(t.TempDir()),
	}

	whSync := &mockSyncerProvider{}
	whSync.On("ID").Return("Wallhaven")
	wp.providers["Wallhaven"] = whSync

	museumSync := &mockSyncerProvider{}
	museumSync.On("ID").Return("MetMuseum")
	wp.providers["MetMuseum"] = museumSync

	wp.SyncProviders()

	require.Eventually(t, func() bool {
		return museumSync.remoteConfigCalled.Load() == 1
	}, 2*time.Second, 20*time.Millisecond)
	time.Sleep(50 * time.Millisecond)

	assert.Equal(t, int32(0), whSync.syncCalled.Load(), "Lite must not run Wallhaven user collection sync")
}

func TestMonitorPinning_IgnoredInLiteAndRestoredInFull(t *testing.T) {
	ResetConfig()
	prefs := NewMockPreferences()
	cfg := newConfig(prefs, EditionPolicy{Lite: false})
	cfg.Queries = nil

	qID, err := cfg.AddImageQuery("Pinned", "https://wallhaven.cc/search?q=sky", true)
	require.NoError(t, err)
	require.NoError(t, cfg.SetQueryTargetMonitors(qID, []string{"mon-1"}))

	// Full honors pinning
	assert.True(t, cfg.HasMonitorScopedQueries())
	assert.Equal(t, []string{"mon-1"}, cfg.GetQueryTargetMonitors(qID))
	assert.False(t, cfg.IsQueryAllowedOnMonitor(qID, "mon-2"))
	scoped, disallowed := cfg.DisallowedQueriesForMonitor("mon-2")
	assert.True(t, scoped)
	assert.True(t, disallowed[qID])

	// Lite ignores pinning without deleting stored TargetMonitors
	cfg.SetEditionPolicy(EditionPolicy{Lite: true})
	assert.False(t, cfg.HasMonitorScopedQueries())
	assert.Nil(t, cfg.GetQueryTargetMonitors(qID))
	assert.True(t, cfg.IsQueryAllowedOnMonitor(qID, "mon-2"))
	scopedLite, disallowedLite := cfg.DisallowedQueriesForMonitor("mon-2")
	assert.False(t, scopedLite)
	assert.Nil(t, disallowedLite)

	// Switching back to Full restores stored TargetMonitors immediately
	cfg.SetEditionPolicy(EditionPolicy{Lite: false})
	assert.True(t, cfg.HasMonitorScopedQueries())
	assert.Equal(t, []string{"mon-1"}, cfg.GetQueryTargetMonitors(qID))
	assert.False(t, cfg.IsQueryAllowedOnMonitor(qID, "mon-2"))
	scopedRestored, disallowedRestored := cfg.DisallowedQueriesForMonitor("mon-2")
	assert.True(t, scopedRestored)
	assert.True(t, disallowedRestored[qID])
}

func TestOpenAddCollectionUI_LiteRedirectsLockedProviderWithoutPendingAddURL(t *testing.T) {
	ResetConfig()
	prefs := NewMockPreferences()
	cfg := newConfig(prefs, EditionPolicy{Lite: true})
	mgr := &MockPluginManager{}
	mgr.On("OpenPreferences", "Wallpaper").Return()

	wp := &Plugin{
		cfg:       cfg,
		manager:   mgr,
		providers: make(map[string]provider.ImageProvider),
	}
	wp.providers["Pexels"] = &recordingFetchProvider{
		id:                "Pexels",
		pType:             provider.TypeCommunity,
		supportsUserQuery: true,
		parseFn: func(u string) (string, error) {
			if u == "https://www.pexels.com/search/ocean/" {
				return "https://api.pexels.com/v1/search?query=ocean", nil
			}
			return "", fmt.Errorf("no match")
		},
	}
	wp.providers["Wallhaven"] = &recordingFetchProvider{
		id:                "Wallhaven",
		pType:             provider.TypeCommunity,
		supportsUserQuery: true,
		parseFn: func(u string) (string, error) {
			if u == "https://wallhaven.cc/search?q=ocean" {
				return "https://wallhaven.cc/api/v1/search?q=ocean", nil
			}
			return "", fmt.Errorf("no match")
		},
	}

	// Locked provider URL from browser extension: focuses Pexels tab (to show Store CTA) without setting pendingAddUrl
	wp.pendingAddUrl = "stale"
	require.NoError(t, wp.OpenAddCollectionUI("https://www.pexels.com/search/ocean/"))
	assert.Equal(t, "Pexels", wp.focusProviderName)
	assert.Empty(t, wp.pendingAddUrl, "Locked provider URL must not populate pendingAddUrl in Lite")
	mgr.AssertCalled(t, "OpenPreferences", "Wallpaper")

	// Allowed provider URL from browser extension: works normally
	require.NoError(t, wp.OpenAddCollectionUI("https://wallhaven.cc/search?q=ocean"))
	assert.Equal(t, "Wallhaven", wp.focusProviderName)
	assert.Equal(t, "https://wallhaven.cc/search?q=ocean", wp.pendingAddUrl)
}

func TestStoreSync_LiteSafetyPreservesFavoritesAndExternalLocalFolderOriginals(t *testing.T) {
	ResetConfig()
	prefs := NewMockPreferences()
	cfg := newConfig(prefs, EditionPolicy{Lite: false})

	downloadsDir := filepath.Join(t.TempDir(), "wallpaper_downloads")
	externalUserFolder1 := filepath.Join(t.TempDir(), "UserPhotos1")
	externalUserFolder2 := filepath.Join(t.TempDir(), "UserPhotos2")
	require.NoError(t, os.MkdirAll(downloadsDir, 0755))
	require.NoError(t, os.MkdirAll(externalUserFolder1, 0755))
	require.NoError(t, os.MkdirAll(externalUserFolder2, 0755))

	userOrig1 := filepath.Join(externalUserFolder1, "family.jpg")
	userOrig2 := filepath.Join(externalUserFolder2, "vacation.jpg")
	writeSolidJPEG(t, userOrig1, 1920, 1080)
	writeSolidJPEG(t, userOrig2, 1920, 1080)

	cfg.Queries = []ImageQuery{
		{ID: FavoritesQueryID, Description: "Favorites", URL: FavoritesQueryID, Active: true, Provider: "Favorites", Managed: true},
		{ID: "m1", Description: "Met", URL: "met_1", Active: true, Provider: "MetMuseum"},
		{ID: "m2", Description: "Rijks", URL: "rijks_2", Active: true, Provider: "Rijksmuseum"},
		{ID: "lf1", Description: "Photos 1", URL: externalUserFolder1, Active: true, Provider: LocalFolderProviderID},
		{ID: "lf2", Description: "Photos 2", URL: externalUserFolder2, Active: true, Provider: LocalFolderProviderID},
	}

	fm := NewFileManager(downloadsDir)
	require.NoError(t, fm.EnsureDirs())
	store := NewImageStore()
	store.SetOS(&realStatMockSetOS{})
	store.SetFileManager(fm, filepath.Join(downloadsDir, "image_cache_map.json"))

	flags := cfg.BuildProcessingFlags()
	seedCachedMaster := func(id, prov, qID string, fav bool) string {
		mp, err := fm.GetMasterPath(id, ".jpg")
		require.NoError(t, err)
		writeSolidJPEG(t, mp, 2560, 1440)
		store.Add(provider.Image{
			ID:              id,
			Provider:        prov,
			SourceQueryID:   qID,
			FilePath:        mp,
			Width:           2560,
			Height:          1440,
			IsFavorited:     fav,
			ProcessingFlags: flags,
		})
		return mp
	}

	favMaster := seedCachedMaster("Rijksmuseum_fav_art", "Rijksmuseum", "m2", true)
	m1Master := seedCachedMaster("MetMuseum_1", "MetMuseum", "m1", false)
	_ = seedCachedMaster("Rijksmuseum_2", "Rijksmuseum", "m2", false)

	// Add 2nd LocalFolder entry referencing external user original + cached derivative inside downloadsDir
	lf2ID := "LocalFolder_hash2_vacation"
	lf2Deriv, err := fm.GetDerivativePath(lf2ID, ".jpg", filepath.Join(FittedRootDir, FlexibilityDir, FaceCropDir))
	require.NoError(t, err)
	writeSolidJPEG(t, lf2Deriv, 1920, 1080)
	store.Add(provider.Image{
		ID:              lf2ID,
		Provider:        LocalFolderProviderID,
		SourceQueryID:   "lf2",
		Path:            userOrig2,
		FilePath:        userOrig2,
		DerivativePaths: map[string]string{"1920x1080": lf2Deriv},
		Width:           1920,
		Height:          1080,
		ProcessingFlags: flags,
	})

	wp := &Plugin{
		cfg:   cfg,
		store: store,
		fm:    fm,
		providers: map[string]provider.ImageProvider{
			"MetMuseum":   &recordingFetchProvider{id: "MetMuseum", pType: provider.TypeMuseum},
			"Rijksmuseum": &recordingFetchProvider{id: "Rijksmuseum", pType: provider.TypeMuseum},
		},
	}

	// Switch to Lite and sync store
	cfg.SetEditionPolicy(EditionPolicy{Lite: true})
	wp.syncStoreWithConfig()
	store.WaitTimeout(5 * time.Second)

	// 1. Favorited image MUST survive even though its source query (m2) is inactive in Lite
	_, favExists := store.GetByID("Rijksmuseum_fav_art")
	assert.True(t, favExists, "Favorited image must never be evicted under Lite")
	assert.FileExists(t, favMaster)

	// 2. 1st active museum image survives; 2nd museum non-favorited image is evicted from cache
	_, m1Exists := store.GetByID("MetMuseum_1")
	assert.True(t, m1Exists)
	assert.FileExists(t, m1Master)
	_, m2Exists := store.GetByID("Rijksmuseum_2")
	assert.False(t, m2Exists, "2nd museum's non-favorited cache entry should be groomed under Lite")

	// 3. User's original files outside wallpaper_downloads MUST NEVER be touched!
	assert.FileExists(t, userOrig1, "User original photo in 1st local folder must never be deleted")
	assert.FileExists(t, userOrig2, "User original photo in 2nd local folder must NEVER be deleted when evicted from Lite cache")
}

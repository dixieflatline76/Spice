package wallpaper

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dixieflatline76/Spice/v3/pkg/api"
	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/dixieflatline76/Spice/v3/util"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// stubCatalogOnlyMuseum implements provider.CatalogSearchProvider (and intentionally NOT provider.SearchQueryProvider).
type stubCatalogOnlyMuseum struct {
	*mcpStubQueryProvider
	aliases    []string
	styleScore int
	ready      bool
	readyMsg   string
	urlHost    string
	artFetchFn func(ctx context.Context, query string, page int) ([]provider.Image, error)
	buildErr   error
	headers    map[string]string
	client     *http.Client
	calls      atomic.Int32
}

func newCatalogMuseumProvider(id, title, alias, host string, score int, fetchFn func(context.Context, string, int) ([]provider.Image, error)) *stubCatalogOnlyMuseum {
	return &stubCatalogOnlyMuseum{
		mcpStubQueryProvider: &mcpStubQueryProvider{
			id:           id,
			title:        title,
			supportsUser: false,
		},
		aliases:    []string{alias},
		styleScore: score,
		ready:      true,
		urlHost:    host,
		artFetchFn: fetchFn,
	}
}

func (m *stubCatalogOnlyMuseum) Type() provider.ProviderType { return provider.TypeMuseum }
func (m *stubCatalogOnlyMuseum) HomeURL() string             { return "https://" + m.urlHost }
func (m *stubCatalogOnlyMuseum) ParseURL(raw string) (string, error) {
	if strings.Contains(raw, m.urlHost+"/art/") {
		return "object:123", nil
	}
	return "", errors.New("unsupported")
}
func (m *stubCatalogOnlyMuseum) FetchImages(ctx context.Context, query string, page int) ([]provider.Image, error) {
	m.calls.Add(1)
	if m.artFetchFn != nil {
		return m.artFetchFn(ctx, query, page)
	}
	return nil, nil
}
func (m *stubCatalogOnlyMuseum) QueryAliases() []string { return m.aliases }
func (m *stubCatalogOnlyMuseum) IsSearchReady() (bool, string) {
	if m.ready {
		return true, ""
	}
	if m.readyMsg != "" {
		return false, m.readyMsg
	}
	return false, "not ready"
}
func (m *stubCatalogOnlyMuseum) MatchesQueryURL(raw string) bool {
	return m.urlHost != "" && strings.Contains(strings.ToLower(raw), strings.ToLower(m.urlHost))
}
func (m *stubCatalogOnlyMuseum) MatchesNativeSyntax(_ provider.QueryBuildRequest) bool { return false }
func (m *stubCatalogOnlyMuseum) SupportsQueryStyle(style provider.QueryStyle) int {
	if style == provider.QueryStyleClassicArt {
		return m.styleScore
	}
	return 0
}
func (m *stubCatalogOnlyMuseum) BuildSearchQuery(req provider.QueryBuildRequest) (string, string, error) {
	if m.buildErr != nil {
		return "", "", m.buildErr
	}
	q := strings.TrimSpace(req.Query)
	if q == "" {
		return "", "", errors.New("empty query")
	}
	if strings.HasPrefix(strings.ToLower(q), "http") {
		p, err := m.ParseURL(q)
		return p, m.title + ": " + q, err
	}
	return "search:" + q, m.title + ": " + q, nil
}
func (m *stubCatalogOnlyMuseum) GetDownloadHeaders() map[string]string { return m.headers }
func (m *stubCatalogOnlyMuseum) GetClient() *http.Client               { return m.client }

// Compile-time check: stubCatalogOnlyMuseum satisfies CatalogSearchProvider, NOT SearchQueryProvider.
var _ provider.CatalogSearchProvider = (*stubCatalogOnlyMuseum)(nil)

type recordingArtJobSubmitter struct {
	mu  sync.Mutex
	ids []string
}

func (r *recordingArtJobSubmitter) Submit(_ context.Context, job DownloadJob) bool {
	r.mu.Lock()
	r.ids = append(r.ids, job.Image.ID)
	r.mu.Unlock()
	return true
}

func (r *recordingArtJobSubmitter) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.ids)
}

func makeTestPNGBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.NRGBA{R: uint8((x * 3) % 255), G: uint8((y * 5) % 255), B: 180, A: 255}) //nolint:gosec // G115: modulo 255 fits in uint8
		}
	}
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, img))
	return buf.Bytes()
}

// testLocalFolderStub mimics localfolder.Provider inside package wallpaper tests while
// reading real files & metadata.json from the target folder directory.
type testLocalFolderStub struct {
	*mcpStubQueryProvider
	mu           sync.Mutex
	fetchedPages []int
	lastFiles    []string
}

func newTestLocalFolderStub() *testLocalFolderStub {
	return &testLocalFolderStub{
		mcpStubQueryProvider: &mcpStubQueryProvider{
			id:           LocalFolderProviderID,
			title:        "Local Folders",
			supportsUser: true,
		},
	}
}

func (l *testLocalFolderStub) Type() provider.ProviderType { return provider.TypePersonal }

func (l *testLocalFolderStub) GetAttributionType() provider.AttributionType {
	return provider.AttributionIn
}

func (l *testLocalFolderStub) FetchImages(_ context.Context, folderPath string, page int) ([]provider.Image, error) {
	l.mu.Lock()
	l.fetchedPages = append(l.fetchedPages, page)
	l.mu.Unlock()

	if page > 1 {
		return nil, nil
	}
	entries, err := os.ReadDir(folderPath)
	if err != nil {
		return nil, err
	}
	var imgs []provider.Image
	var names []string
	colID := HashFolderPath(folderPath)
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(e.Name()))
		if ext != ".jpg" && ext != ".jpeg" && ext != ".png" && ext != ".webp" {
			continue
		}
		names = append(names, e.Name())
		imgs = append(imgs, provider.Image{
			ID:            "LocalFolder_" + colID + "_" + strings.TrimSuffix(e.Name(), ext),
			Path:          filepath.Join(folderPath, e.Name()),
			Provider:      LocalFolderProviderID,
			SourceQueryID: GenerateQueryID(LocalFolderProviderID + ":" + folderPath),
		})
	}
	l.mu.Lock()
	l.lastFiles = names
	l.mu.Unlock()
	return imgs, nil
}

func TestShowWallpaperNow_RankedMuseumAutoFallbackAndFavoriteReminder(t *testing.T) {
	mon0 := Monitor{ID: 0, Name: "Ultrawide", DevicePath: "mon-uw", Rect: image.Rect(0, 0, 688, 288), Primary: true}
	wp, _, _, _, _, srv := newOneShotTestHarness(t, []Monitor{mon0})

	cma := newCatalogMuseumProvider("ClevelandMuseum", "CMA", "cleveland", "clevelandart.org", 120,
		func(_ context.Context, _ string, _ int) ([]provider.Image, error) {
			return nil, nil // 0 results for Krøyer at Cleveland -> should cascade to SMK!
		})
	smk := newCatalogMuseumProvider("StatensMuseumForKunst", "SMK", "smk", "open.smk.dk", 110,
		func(_ context.Context, _ string, _ int) ([]provider.Image, error) {
			return []provider.Image{{
				ID:          "KMS1",
				Path:        srv.URL + "/wide.jpg",
				ViewURL:     "https://open.smk.dk/artwork/image/KMS1",
				Title:       "Summer Evening at Skagen",
				Artist:      "P.S. Krøyer",
				Year:        "1893",
				Description: "Oil on canvas.",
				Width:       1200,
				Height:      500,
			}}, nil
		})
	wh := newOneShotSearchProvider("Wallhaven", "wallhaven", "wallhaven",
		map[provider.QueryStyle]int{provider.QueryStyleDigitalArt: 100, provider.QueryStyleClassicArt: 30},
		func(_ context.Context, _ string, _ int) ([]provider.Image, error) {
			t.Fatal("Wallhaven (score 30) must NOT be queried during classic_art auto-fallback!")
			return nil, nil
		})

	wp.providers["ClevelandMuseum"] = cma
	wp.providers["StatensMuseumForKunst"] = smk
	wp.providers["Wallhaven"] = wh

	res, err := wp.ShowWallpaperNow(context.Background(), api.MCPShowWallpaperRequest{
		Query:   "Krøyer",
		Style:   "classic_art",
		Display: 1,
	})
	require.NoError(t, err)
	assert.False(t, res.QuerySaved)
	assert.Equal(t, "StatensMuseumForKunst", res.Provider)
	assert.Equal(t, int32(1), cma.calls.Load())
	assert.Equal(t, int32(1), smk.calls.Load())
	assert.Contains(t, strings.ToLower(res.StatusNote), "favorite", "StatusNote must remind user to favorite temporary one-shot wallpaper")
	assert.Contains(t, strings.ToLower(res.StatusNote), "temporary")

	// When all classic_art museums return 0 results, must fail cleanly WITHOUT spilling to Wallhaven (score 30)
	smk.artFetchFn = func(_ context.Context, _ string, _ int) ([]provider.Image, error) { return nil, nil }
	_, err = wp.ShowWallpaperNow(context.Background(), api.MCPShowWallpaperRequest{
		Query:   "NonexistentArtist999",
		Style:   "classic_art",
		Display: 1,
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "0 matching wallpapers")

	// When all tier candidates are throttled, returns cooldown error without calling FetchImages
	cmaBefore := cma.calls.Load()
	smkBefore := smk.calls.Load()
	wp.providerCooldowns.RecordHTTPFailure("ClevelandMuseum", http.StatusTooManyRequests, "60", DefaultTuningConfig())
	wp.providerCooldowns.RecordHTTPFailure("StatensMuseumForKunst", http.StatusTooManyRequests, "60", DefaultTuningConfig())
	_, err = wp.ShowWallpaperNow(context.Background(), api.MCPShowWallpaperRequest{
		Query:   "Renoir",
		Style:   "classic_art",
		Display: 1,
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "cooling down")
	assert.Equal(t, cmaBefore, cma.calls.Load())
	assert.Equal(t, smkBefore, smk.calls.Load())
}

func TestCurateArtCollection_MultiMuseumBlendHydrationPageResetAndSafeCleanup(t *testing.T) {
	aiRoot := filepath.Join(t.TempDir(), AICollectionsDirName)
	restoreRoot := SetAICollectionsRootDirForTest(aiRoot)
	defer restoreRoot()

	mon0 := Monitor{ID: 0, Name: "Ultrawide", DevicePath: "mon-uw", Rect: image.Rect(0, 0, 688, 288), Primary: true}
	mon1 := Monitor{ID: 1, Name: "Portrait", DevicePath: "mon-port", Rect: image.Rect(0, 0, 320, 512)}
	wp, _, cfg, _, _, _ := newOneShotTestHarness(t, []Monitor{mon0, mon1})
	wp.ctx, wp.cancel = context.WithCancel(context.Background())
	defer wp.cancel()
	wp.queryPages = make(map[string]*util.SafeCounter)
	wp.queryContexts = make(map[string]context.Context)
	wp.queryCancelFuncs = make(map[string]context.CancelFunc)
	wp.fetchingInProgress = util.NewSafeBool()
	wp.gateSuppressed = util.NewSafeBool()
	wp.interrupt = util.NewSafeBool()

	mockSub := &recordingArtJobSubmitter{}
	wp.jobSubmitter = mockSub
	cfg.SetQueryEnabledCallback(wp.onQueryEnabled)
	cfg.SetQueryRemovedCallback(wp.onQueryRemoved)
	cfg.SetAICollectionRemovedCallback(wp.onAICollectionRemoved)

	wideJPG := makeTestJPEGBytes(t, 1200, 500)
	widePNG := makeTestPNGBytes(t, 1200, 500)
	tinyJPG := makeTestJPEGBytes(t, 200, 100) // Fails Never-Upscale on both monitors!
	imgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/cma1.jpg":
			_, _ = w.Write(wideJPG)
		case "/smk1": // Extensionless URL returning PNG! Must decode as .png!
			_, _ = w.Write(widePNG)
		case "/aic1.jpg":
			_, _ = w.Write(wideJPG)
		case "/tiny.jpg":
			_, _ = w.Write(tinyJPG)
		case "/bad.tif":
			_, _ = w.Write([]byte("II*\x00fake-tiff-bytes"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer imgSrv.Close()
	wp.httpClient = imgSrv.Client()

	cma := newCatalogMuseumProvider("ClevelandMuseum", "CMA", "cleveland", "clevelandart.org", 120,
		func(_ context.Context, _ string, _ int) ([]provider.Image, error) {
			return []provider.Image{
				{ID: "bad_tiff", Path: imgSrv.URL + "/bad.tif", Width: 1200, Height: 500},
				{ID: "lying_tiny", Path: imgSrv.URL + "/tiny.jpg", Width: 1200, Height: 500},
				{ID: "135428", Path: imgSrv.URL + "/cma1.jpg", ViewURL: "https://www.clevelandart.org/art/1942.1065", Title: "Romaine Lacaux", Artist: "Pierre-Auguste Renoir", Year: "1864", Description: "Oil on canvas", Attribution: "Renoir - Romaine Lacaux", Width: 1200, Height: 500},
			}, nil
		})
	smk := newCatalogMuseumProvider("StatensMuseumForKunst", "SMK", "smk", "open.smk.dk", 110,
		func(_ context.Context, _ string, _ int) ([]provider.Image, error) {
			return []provider.Image{
				{ID: "KMS99", Path: imgSrv.URL + "/smk1", ViewURL: "https://open.smk.dk/artwork/image/KMS99", Title: "Renoir Study", Artist: "Pierre-Auguste Renoir", Year: "1875", Attribution: "Renoir - Study", Width: 1200, Height: 500},
			}, nil
		})
	aic := newCatalogMuseumProvider("ArtInstituteChicago", "AIC", "artic", "artic.edu", 108,
		func(_ context.Context, _ string, _ int) ([]provider.Image, error) {
			return []provider.Image{
				{ID: "14655", Path: imgSrv.URL + "/aic1.jpg", ViewURL: "https://www.artic.edu/artworks/14655", Title: "Two Sisters", Artist: "Pierre-Auguste Renoir", Year: "1881", Attribution: "Renoir - Two Sisters", Width: 1200, Height: 500},
			}, nil
		})
	lfStub := newTestLocalFolderStub()

	wp.providers["ClevelandMuseum"] = cma
	wp.providers["StatensMuseumForKunst"] = smk
	wp.providers["ArtInstituteChicago"] = aic
	wp.providers[LocalFolderProviderID] = lfStub

	// 1. Add recurring classic_art collection -> materializes into LocalFolder "<Title> (AI Added)"
	info, err := wp.AddWallpaperQuery(api.MCPAddQueryRequest{
		Query:         "Renoir",
		Description:   "Renoir Paintings",
		Style:         "classic_art",
		Displays:      []int{1},
		ShowWhenReady: true,
	})
	require.NoError(t, err)
	assert.Equal(t, LocalFolderProviderID, info.Provider)
	assert.Equal(t, "Renoir Paintings (AI Added)", info.Description)
	assert.True(t, info.Active)
	assert.True(t, info.Removable)
	assert.True(t, info.ShowWhenReady)
	assert.Equal(t, []int{1}, info.TargetDisplays)
	assert.True(t, IsManagedAICollectionPath(info.URL))

	// Wait for background hydration to download all 3 valid paintings (across SMK .png, AIC .jpg, CMA .jpg)
	require.Eventually(t, func() bool {
		_, active := wp.aiPackWorkers.Load(info.ID)
		return !active
	}, 5*time.Second, 20*time.Millisecond)

	entries, err := os.ReadDir(info.URL)
	require.NoError(t, err)
	var savedNames []string
	for _, e := range entries {
		savedNames = append(savedNames, e.Name())
	}
	assert.Contains(t, savedNames, "ClevelandMuseum_135428.jpg")
	assert.Contains(t, savedNames, "StatensMuseumForKunst_KMS99.png", "Extensionless PNG must be saved with decoded .png extension")
	assert.Contains(t, savedNames, "ArtInstituteChicago_14655.jpg")
	assert.Contains(t, savedNames, "metadata.json")
	assert.NotContains(t, savedNames, "ClevelandMuseum_bad_tiff.jpg")
	assert.NotContains(t, savedNames, "ClevelandMuseum_lying_tiny.jpg")

	// Verify metadata.json contains full curatorial metadata
	metaBytes, err := os.ReadFile(filepath.Join(info.URL, "metadata.json"))
	require.NoError(t, err)
	var metaDoc map[string]any
	require.NoError(t, json.Unmarshal(metaBytes, &metaDoc))
	assert.Equal(t, "Renoir Paintings (AI Added)", metaDoc["description"])
	filesMap := metaDoc["files"].(map[string]any)
	cmaMeta := filesMap["ClevelandMuseum_135428.jpg"].(map[string]any)
	assert.Equal(t, "Romaine Lacaux", cmaMeta["title"])
	assert.Equal(t, "Pierre-Auguste Renoir", cmaMeta["artist"])
	assert.Equal(t, "1864", cmaMeta["year"])
	assert.Equal(t, "Oil on canvas", cmaMeta["description"])

	// Verify Guardrail 1: FetchQueryByID re-scanned Page 1 after hydration and submitted all 3 paintings!
	require.Eventually(t, func() bool {
		return mockSub.count() >= 3
	}, 2*time.Second, 20*time.Millisecond)

	// 2. Idempotent upsert when called again for the same query (retargets to Display 2 without duplicating)
	info2, err := wp.AddWallpaperQuery(api.MCPAddQueryRequest{
		Query:    "Renoir",
		Style:    "classic_art",
		Displays: []int{2},
	})
	require.NoError(t, err)
	assert.True(t, info2.AlreadyExisted)
	assert.Equal(t, info.ID, info2.ID)
	assert.Equal(t, []int{2}, info2.TargetDisplays)

	// 3. ListWallpaperQueries alias resolution for "local_folders" and museum aliases ("artic", "cma", "smk")
	assert.Equal(t, "localfolder", wp.resolveProviderFilterAlias("local_folders"))
	assert.Equal(t, "artinstitutechicago", wp.resolveProviderFilterAlias("artic"))
	assert.Equal(t, "clevelandmuseum", wp.resolveProviderFilterAlias("cleveland"))
	assert.Equal(t, "statensmuseumforkunst", wp.resolveProviderFilterAlias("smk"))
	snap, err := wp.ListWallpaperQueries("local_folders", true)
	require.NoError(t, err)
	assert.Equal(t, 1, snap.Count)
	assert.Contains(t, snap.AvailableSearchProviders, "cleveland")
	assert.Contains(t, snap.AvailableSearchProviders, "smk")
	assert.Contains(t, snap.AvailableSearchProviders, "artic")

	// 4. Safe disk cleanup on ManageWallpaperQuery("remove"): deletes managed ai_collections folder,
	// while removing a normal user folder leaves user files completely untouched!
	userDir := filepath.Join(t.TempDir(), "MyPersonalPhotos")
	require.NoError(t, os.MkdirAll(userDir, 0755))
	userPhoto := filepath.Join(userDir, "family.jpg")
	require.NoError(t, os.WriteFile(userPhoto, wideJPG, 0644))
	userQID, err := cfg.AddLocalFolderQuery(userDir, userDir, false)
	require.NoError(t, err)

	_, _, err = wp.ManageWallpaperQuery(api.MCPManageQueryRequest{QueryID: info.ID, Action: "remove"})
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		_, statErr := os.Stat(info.URL)
		return os.IsNotExist(statErr)
	}, 2*time.Second, 20*time.Millisecond, "Managed AI collection directory must be cleaned up on remove")

	require.NoError(t, cfg.RemoveLocalFolderQuery(userQID))
	time.Sleep(50 * time.Millisecond)
	_, err = os.Stat(userPhoto)
	assert.NoError(t, err, "User-browsed local folder files MUST NEVER be deleted from disk")
}

func TestAddWallpaperQuery_MuseumFallbackToWikimediaAndEdgeGuards(t *testing.T) {
	aiRoot := filepath.Join(t.TempDir(), AICollectionsDirName)
	restoreRoot := SetAICollectionsRootDirForTest(aiRoot)
	defer restoreRoot()

	mon0 := Monitor{ID: 0, Name: "Primary", DevicePath: "mon-0", Rect: image.Rect(0, 0, 688, 288), Primary: true}
	wp, _, cfg, _, _, srv := newOneShotTestHarness(t, []Monitor{mon0})
	wp.queryPages = make(map[string]*util.SafeCounter)
	wp.queryContexts = make(map[string]context.Context)
	wp.queryCancelFuncs = make(map[string]context.CancelFunc)
	wp.fetchingInProgress = util.NewSafeBool()
	wp.gateSuppressed = util.NewSafeBool()

	cma := newCatalogMuseumProvider("ClevelandMuseum", "CMA", "cleveland", "clevelandart.org", 120,
		func(_ context.Context, _ string, _ int) ([]provider.Image, error) {
			return nil, nil // 0 hits in museum -> auto classic_art should fall back to Wikimedia!
		})
	wiki := newOneShotSearchProvider("Wikimedia", "Wikimedia", "wikimedia",
		map[provider.QueryStyle]int{provider.QueryStyleClassicArt: 100},
		func(_ context.Context, _ string, _ int) ([]provider.Image, error) {
			return []provider.Image{{ID: "Wikimedia_taj", Path: srv.URL + "/wide.jpg", Width: 1200, Height: 500}}, nil
		})
	wp.providers["ClevelandMuseum"] = cma
	wp.providers["Wikimedia"] = wiki

	// 1. Auto classic_art falls back seamlessly to Wikimedia when museums return 0 results
	info, err := wp.AddWallpaperQuery(api.MCPAddQueryRequest{
		Query: "Taj Mahal",
		Style: "classic_art",
	})
	require.NoError(t, err)
	assert.Equal(t, "Wikimedia", info.Provider)

	// 2. Explicit museum + exclude returns actionable error
	_, err = wp.AddWallpaperQuery(api.MCPAddQueryRequest{
		Provider: "cleveland",
		Query:    "Renoir",
		Exclude:  []string{"people"},
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "exclusion")

	// 3. Explicit museum with 0 hits returns clean error and leaves 0 empty directories
	_, err = wp.AddWallpaperQuery(api.MCPAddQueryRequest{
		Provider: "cleveland",
		Query:    "Nonexistent",
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "0 compatible artworks")

	// 4. Explicit museum upstream error propagates cleanly
	cma.artFetchFn = func(_ context.Context, _ string, _ int) ([]provider.Image, error) {
		return nil, errors.New("upstream 503")
	}
	_, err = wp.AddWallpaperQuery(api.MCPAddQueryRequest{
		Provider: "cleveland",
		Query:    "Monet",
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "upstream 503")

	// 5. Explicit museum with failed downloads removes staging dir cleanly
	cma.artFetchFn = func(_ context.Context, _ string, _ int) ([]provider.Image, error) {
		return []provider.Image{{ID: "bad1", Path: srv.URL + "/fail.jpg", Width: 1200, Height: 500}}, nil
	}
	_, err = wp.AddWallpaperQuery(api.MCPAddQueryRequest{
		Provider: "cleveland",
		Query:    "Monet",
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to download")

	// 6. Direct museum URL routes to museum pack builder; throttled museum errors cleanly
	wp.providerCooldowns.RecordHTTPFailure("ClevelandMuseum", http.StatusTooManyRequests, "60", DefaultTuningConfig())
	_, err = wp.AddWallpaperQuery(api.MCPAddQueryRequest{
		Query: "https://www.clevelandart.org/art/1942.1065",
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "cooling down")
	wp.providerCooldowns.Reset("ClevelandMuseum")

	// 7. Empty query guard, not-ready museum guard, and Config fallback os.RemoveAll when callback is nil
	_, _, err = wp.CurateArtCollection(ArtPackRequest{Query: "   "})
	assert.Error(t, err)
	cma.ready = false
	_, _, err = wp.CurateArtCollection(ArtPackRequest{Provider: "cleveland", Query: "Renoir"})
	assert.Error(t, err)
	cma.ready = true

	// Test standalone Config RemoveLocalFolderQuery cleanup when AICollectionRemovedCallback is nil
	standaloneDir := filepath.Join(aiRoot, "standalone_cleanup_1234")
	require.NoError(t, os.MkdirAll(standaloneDir, 0755))
	require.NoError(t, os.WriteFile(filepath.Join(standaloneDir, "test.jpg"), makeTestJPEGBytes(t, 100, 100), 0644))
	standaloneCfg := newConfig(NewMockPreferences(), EditionPolicy{Lite: false})
	qid, err := standaloneCfg.AddLocalFolderQuery("Standalone (AI Added)", standaloneDir, false)
	require.NoError(t, err)
	require.NoError(t, standaloneCfg.RemoveLocalFolderQuery(qid))
	_, statErr := os.Stat(standaloneDir)
	assert.True(t, os.IsNotExist(statErr), "Config.RemoveImageQuery must remove managed ai_collections dir even when callback is nil")

	// 8. Helper edge coverage: sanitizeArtworkFilename, decodedFormatToExt, buildAICollectionSlug, waitInFlightQueryDrain, stopAllAIPackWorkers
	assert.Equal(t, "CMA_artwork.jpg", sanitizeArtworkFilename("CMA", "///", ".jpg"))
	ext, ok := decodedFormatToExt("webp")
	assert.True(t, ok)
	assert.Equal(t, ".webp", ext)
	_, ok = decodedFormatToExt("gif")
	assert.False(t, ok)
	assert.True(t, strings.HasPrefix(buildAICollectionSlug("auto", "!!!"), "collection_"))

	wp.inFlightQueries.Store("busy_q", struct{}{})
	go func() {
		time.Sleep(40 * time.Millisecond)
		wp.inFlightQueries.Delete("busy_q")
	}()
	wp.waitInFlightQueryDrain(context.Background(), "busy_q")

	workerCtx, workerCancel := context.WithCancel(context.Background())
	workerDone := make(chan struct{})
	go func() {
		<-workerCtx.Done()
		close(workerDone)
	}()
	wp.aiPackWorkers.Store("w1", &aiPackWorker{cancel: workerCancel, done: workerDone})
	wp.stopAllAIPackWorkers()
	_, stillPresent := wp.aiPackWorkers.Load("w1")
	assert.False(t, stillPresent)
	_ = cfg
}

// stubPacedCatalogMuseum adds provider.PacedProvider on top of stubCatalogOnlyMuseum.
type stubPacedCatalogMuseum struct {
	*stubCatalogOnlyMuseum
	apiPacing  time.Duration
	procPacing time.Duration
}

func (p *stubPacedCatalogMuseum) GetAPIPacing() time.Duration     { return p.apiPacing }
func (p *stubPacedCatalogMuseum) GetProcessPacing() time.Duration { return p.procPacing }

func TestCurateArtCollection_BranchAndErrorCoverage(t *testing.T) {
	// Exercise default AICollectionsRootDir before installing test override
	assert.True(t, strings.HasSuffix(AICollectionsRootDir(), AICollectionsDirName))

	aiRoot := filepath.Join(t.TempDir(), AICollectionsDirName)
	restoreRoot := SetAICollectionsRootDirForTest(aiRoot)
	defer restoreRoot()

	// 1. Config.RemoveImageQuery missing & managed error branches
	standaloneCfg := newConfig(NewMockPreferences(), EditionPolicy{Lite: false})
	assert.Error(t, standaloneCfg.RemoveImageQuery("does_not_exist"))
	managedID, err := standaloneCfg.AddProviderQuery("Managed Q", "https://example.com/m", "Wallhaven", false, true)
	require.NoError(t, err)
	assert.Error(t, standaloneCfg.RemoveImageQuery(managedID))

	// 2. probeDecodedFormatAndDims: missing file + unsupported GIF format
	_, _, _, err = probeDecodedFormatAndDims(filepath.Join(t.TempDir(), "missing.jpg"))
	assert.Error(t, err)
	gifPath := filepath.Join(t.TempDir(), "anim.gif")
	var gifBuf bytes.Buffer
	pal := image.NewPaletted(image.Rect(0, 0, 10, 10), color.Palette{color.Black, color.White})
	require.NoError(t, gif.Encode(&gifBuf, pal, nil))
	require.NoError(t, os.WriteFile(gifPath, gifBuf.Bytes(), 0644))
	_, _, _, err = probeDecodedFormatAndDims(gifPath)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "unsupported image format")

	// 3. writeLocalFolderMetadataAtomic: nonexistent dir fails WriteFile; blocking directory fails Rename
	err = writeLocalFolderMetadataAtomic(filepath.Join(t.TempDir(), "no_such_dir"), "Title", nil)
	assert.Error(t, err)
	metaBlockDir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(metaBlockDir, "metadata.json", "sub"), 0755))
	err = writeLocalFolderMetadataAtomic(metaBlockDir, "Title", nil)
	assert.Error(t, err)

	// 4. Helper edge cases: FormatCollectionTitleWithBadge badge-only, buildAICollectionSlug >28 chars,
	//    interleaveArtPackCandidates dedupe, isArtPackDimsCompatible nil processor & empty monitors,
	//    resetQueryPage nil map & existing key, waitInFlightQueryDrain cancelled ctx, stopAIPackWorker active worker
	assert.Equal(t, "(AI Added)", FormatCollectionTitleWithBadge("(ai added)", "", "(AI Added)"))
	longSlug := buildAICollectionSlug("cleveland", "extremely long impressionist landscape collection title exceeding twenty eight chars")
	assert.True(t, len(longSlug) <= 28+1+8)

	mon0 := Monitor{ID: 0, Name: "Primary", DevicePath: "mon-0", Rect: image.Rect(0, 0, 688, 288), Primary: true}
	wp, _, cfg, _, _, _ := newOneShotTestHarness(t, []Monitor{mon0})
	wp.fetchingInProgress = util.NewSafeBool()
	wp.gateSuppressed = util.NewSafeBool()
	wp.interrupt = util.NewSafeBool()
	wp.queryContexts = make(map[string]context.Context)
	wp.queryCancelFuncs = make(map[string]context.CancelFunc)

	// isArtPackDimsCompatible nil processor and empty monitors
	origProc := wp.imgProcessor
	wp.imgProcessor = nil
	assert.True(t, wp.isArtPackDimsCompatible("CMA", 10, 10, []Monitor{mon0}))
	wp.imgProcessor = origProc
	assert.True(t, wp.isArtPackDimsCompatible("CMA", 10, 10, nil))

	// resetQueryPage nil map then existing key
	wp.queryPages = nil
	wp.resetQueryPage("q1")
	assert.Equal(t, 1, wp.queryPages["q1"].Value())
	wp.queryPages["q1"].Set(4)
	wp.resetQueryPage("q1")
	assert.Equal(t, 1, wp.queryPages["q1"].Value())

	// waitInFlightQueryDrain cancelled context
	wp.inFlightQueries.Store("stuck_q", struct{}{})
	cCtx, cCancel := context.WithCancel(context.Background())
	cCancel()
	wp.waitInFlightQueryDrain(cCtx, "stuck_q")
	wp.inFlightQueries.Delete("stuck_q")

	// stopAIPackWorker on an active worker
	wCtx, wCancel := context.WithCancel(context.Background())
	wDone := make(chan struct{})
	go func() {
		<-wCtx.Done()
		close(wDone)
	}()
	wp.aiPackWorkers.Store("active_q", &aiPackWorker{cancel: wCancel, done: wDone})
	wp.stopAIPackWorker("active_q")
	_, exists := wp.aiPackWorkers.Load("active_q")
	assert.False(t, exists)

	// onAICollectionRemoved with a locked/open file (exercises error-log path on Windows, clean remove elsewhere)
	lockDir := filepath.Join(aiRoot, "locked_cleanup_test")
	require.NoError(t, os.MkdirAll(lockDir, 0755))
	lockFile, err := os.Create(filepath.Join(lockDir, "held.bin"))
	require.NoError(t, err)
	wp.onAICollectionRemoved("locked_q", lockDir)
	_ = lockFile.Close()
	_ = os.RemoveAll(lockDir)

	// 5. Unified router + curateArtCollectionWithProviders: 0-score, not-ready, throttled, tie-breaker sort, and none-available
	mZero := newCatalogMuseumProvider("ZeroArt", "Zero", "zero", "zero.org", 0, nil)
	mNotReady := newCatalogMuseumProvider("NotReadyArt", "NotReady", "notready", "nr.org", 120, nil)
	mNotReady.ready = false
	mThrottled := newCatalogMuseumProvider("ThrottledArt", "Throttled", "throttled", "th.org", 120, nil)
	mTieB := newCatalogMuseumProvider("TieMuseumB", "TieB", "tieb", "tieb.org", 110, nil)
	mTieA := newCatalogMuseumProvider("TieMuseumA", "TieA", "tiea", "tiea.org", 110, nil)
	wp.providers = map[string]provider.ImageProvider{
		"ZeroArt":      mZero,
		"NotReadyArt":  mNotReady,
		"ThrottledArt": mThrottled,
		"TieMuseumB":   mTieB,
		"TieMuseumA":   mTieA,
	}
	wp.providerCooldowns.RecordHTTPFailure("ThrottledArt", http.StatusTooManyRequests, "60", DefaultTuningConfig())
	route, err := wp.routeCatalogSearch("curate_art_collection", "auto", provider.QueryBuildRequest{Query: "Monet", Style: provider.QueryStyleClassicArt}, nil, wp.registeredCatalogOnlySearchProviders())
	require.NoError(t, err)
	assert.False(t, route.isExplicitOrURL)
	require.Len(t, route.ranked, 3)
	assert.Equal(t, "ThrottledArt", route.ranked[0].ID())
	assert.Equal(t, "TieMuseumA", route.ranked[1].ID(), "Equal scores must tie-break lexicographically by ID")
	assert.Equal(t, "TieMuseumB", route.ranked[2].ID())

	// Non-matching explicit provider in routeCatalogSearch
	_, err = wp.routeCatalogSearch("curate_art_collection", "nonexistent_museum", provider.QueryBuildRequest{Query: "Monet", Style: provider.QueryStyleClassicArt}, nil, wp.registeredCatalogOnlySearchProviders())
	assert.ErrorContains(t, err, "curate_art_collection supports auto or")

	// All museums ineligible -> error
	wp.providers = map[string]provider.ImageProvider{"ZeroArt": mZero}
	_, err = wp.routeCatalogSearch("curate_art_collection", "auto", provider.QueryBuildRequest{Query: "Monet", Style: provider.QueryStyleClassicArt}, nil, wp.registeredCatalogOnlySearchProviders())
	assert.Error(t, err)

	// Throttled-only candidates in curateArtCollectionWithProviders -> errNoMuseumArtMatches on auto
	_, _, err = wp.curateArtCollectionWithProviders(ArtPackRequest{Query: "Monet"}, []provider.CatalogSearchProvider{mThrottled}, false)
	assert.ErrorIs(t, err, errNoMuseumArtMatches)

	// sanitizeArtworkFilename strips already-namespaced provider prefix & nil receiver guard
	assert.Equal(t, "ClevelandMuseum_135428.jpg", sanitizeArtworkFilename("ClevelandMuseum", "ClevelandMuseum_135428", ".jpg"))
	var nilWP *Plugin
	_, foundNil := nilWP.findExistingAICollection("renoir_12345678")
	assert.False(t, foundNil)
	assert.False(t, matchesAICollectionPackKey(t.TempDir(), "renoir_12345678"))

	// interleaveArtPackCandidates duplicate skipping
	dupList := interleaveArtPackCandidates([][]artPackCandidate{
		{{sp: mTieA, img: provider.Image{ID: "1"}}, {sp: mTieA, img: provider.Image{ID: "1"}}},
	})
	assert.Len(t, dupList, 1)

	// 6. downloadArtPackItem edge cases: empty Path, CustomClientProvider, nil httpClient, rename error
	wideJPG := makeTestJPEGBytes(t, 1200, 500)
	imgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ok.jpg" {
			_, _ = w.Write(wideJPG)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer imgSrv.Close()

	dlDir := t.TempDir()
	_, _, err = wp.downloadArtPackItem(context.Background(), dlDir, artPackCandidate{sp: mTieA, img: provider.Image{ID: "x", Path: "   "}}, []Monitor{mon0})
	assert.Error(t, err)

	mTieA.client = imgSrv.Client()
	wp.httpClient = nil
	name, _, err := wp.downloadArtPackItem(context.Background(), dlDir, artPackCandidate{sp: mTieA, img: provider.Image{ID: "custom1", Path: imgSrv.URL + "/ok.jpg"}}, []Monitor{mon0})
	require.NoError(t, err)
	assert.Equal(t, "TieMuseumA_custom1.jpg", name)

	// Trigger nil httpClient -> http.DefaultClient fallback (hits 127.0.0.1 test server directly)
	mTieA.client = nil
	wp.httpClient = nil
	_, _, err = wp.downloadArtPackItem(context.Background(), dlDir, artPackCandidate{sp: mTieA, img: provider.Image{ID: "defclient", Path: imgSrv.URL + "/ok.jpg"}}, []Monitor{mon0})
	require.NoError(t, err)
	wp.httpClient = imgSrv.Client()

	// Trigger os.Rename failure by creating a non-empty directory at the destination filename
	collisionDir := filepath.Join(dlDir, "TieMuseumA_collide.jpg")
	require.NoError(t, os.MkdirAll(collisionDir, 0755))
	require.NoError(t, os.WriteFile(filepath.Join(collisionDir, "blocker"), []byte("x"), 0644))
	_, _, err = wp.downloadArtPackItem(context.Background(), dlDir, artPackCandidate{sp: mTieA, img: provider.Image{ID: "collide", Path: imgSrv.URL + "/ok.jpg"}}, []Monitor{mon0})
	assert.Error(t, err)

	// 7. CurateArtCollection: build error, AvoidSet skip, incompatible meta skip, maxFirstSyncAttempts cap,
	//    auto all-downloads-fail -> errNoMuseumArtMatches, existing inactive query re-enabled + ShowWhenReady,
	//    and startArtPackHydration with nil wp.ctx + PacedProvider + maxAICollectionArtworks (16) cap!
	cfg.AddToAvoidSet("skip_avoid")
	pacedBad := &stubPacedCatalogMuseum{
		stubCatalogOnlyMuseum: newCatalogMuseumProvider("PacedBad", "PacedBad", "pacedbad", "pb.org", 120, nil),
		apiPacing:             time.Millisecond,
		procPacing:            time.Millisecond,
	}
	pacedBad.buildErr = errors.New("bad syntax")

	pacedGood := &stubPacedCatalogMuseum{
		stubCatalogOnlyMuseum: newCatalogMuseumProvider("PacedGood", "PacedGood", "pacedgood", "pg.org", 115,
			func(_ context.Context, _ string, _ int) ([]provider.Image, error) {
				// Return 7 failing downloads to test maxFirstSyncAttempts break on auto mode
				failImgs := []provider.Image{
					{ID: "", Path: imgSrv.URL + "/ok.jpg"},
					{ID: "skip_avoid", Path: imgSrv.URL + "/ok.jpg", Width: 1200, Height: 500},
					{ID: "too_small_meta", Path: imgSrv.URL + "/ok.jpg", Width: 100, Height: 100},
				}
				for i := 0; i < 7; i++ {
					failImgs = append(failImgs, provider.Image{ID: "fail" + string(rune('a'+i)), Path: imgSrv.URL + "/404.jpg", Width: 1200, Height: 500})
				}
				return failImgs, nil
			}),
		apiPacing:  time.Millisecond,
		procPacing: time.Millisecond,
	}
	wp.providers = map[string]provider.ImageProvider{
		"PacedBad":            pacedBad,
		"PacedGood":           pacedGood,
		LocalFolderProviderID: newTestLocalFolderStub(),
	}
	_, _, err = wp.CurateArtCollection(ArtPackRequest{Query: "Monet", WantActive: true})
	assert.ErrorIs(t, err, errNoMuseumArtMatches)

	// Now return 20 valid candidates so startArtPackHydration runs with wp.ctx == nil and hits the 16-artwork cap!
	wp.ctx = nil
	pacedGood.artFetchFn = func(_ context.Context, _ string, _ int) ([]provider.Image, error) {
		imgs := make([]provider.Image, 0, 20)
		for i := 0; i < 20; i++ {
			imgs = append(imgs, provider.Image{
				ID:     "art_" + string(rune('a'+i)),
				Path:   imgSrv.URL + "/ok.jpg",
				Title:  "Painting",
				Width:  1200,
				Height: 500,
			})
		}
		return imgs, nil
	}
	qPack, existed, err := wp.CurateArtCollection(ArtPackRequest{
		Query:         "Water Lilies",
		Description:   "Monet Water Lilies",
		BadgeSuffix:   "(AI Added)",
		WantActive:    true,
		ShowWhenReady: true,
	})
	require.NoError(t, err)
	assert.False(t, existed)
	require.Eventually(t, func() bool {
		_, active := wp.aiPackWorkers.Load(qPack.ID)
		return !active
	}, 5*time.Second, 20*time.Millisecond)
	packEntries, err := os.ReadDir(qPack.URL)
	require.NoError(t, err)
	// 16 artworks + 1 metadata.json = 17 entries
	assert.Len(t, packEntries, maxAICollectionArtworks+1, "Hydration must cap at 16 artworks + metadata.json")

	// Disable the existing pack, then call CurateArtCollection again with WantActive=true & ShowWhenReady=true
	// to cover the existing-inactive re-enable + ShowWhenReady branch!
	require.NoError(t, cfg.DisableImageQuery(qPack.ID))
	qReenabled, existed2, err := wp.CurateArtCollection(ArtPackRequest{
		Query:         "Water Lilies",
		WantActive:    true,
		ShowWhenReady: true,
	})
	require.NoError(t, err)
	assert.True(t, existed2)
	assert.True(t, qReenabled.Active)

	// Cover os.MkdirAll error in CurateArtCollection when AICollectionsRootDir points to a regular file
	blockerFile := filepath.Join(t.TempDir(), "not_a_dir")
	require.NoError(t, os.WriteFile(blockerFile, []byte("x"), 0644))
	restoreBlocker := SetAICollectionsRootDirForTest(blockerFile)
	_, _, err = wp.CurateArtCollection(ArtPackRequest{
		Query:      "Sunflowers",
		WantActive: true,
	})
	restoreBlocker()
	assert.Error(t, err)
}

func TestMuseumBoundaryFixes_NamespacingProvenanceDisjointReAddAndRouter(t *testing.T) {
	aiRoot := filepath.Join(t.TempDir(), AICollectionsDirName)
	restoreRoot := SetAICollectionsRootDirForTest(aiRoot)
	defer restoreRoot()

	mon0 := Monitor{ID: 0, Name: "Ultrawide", DevicePath: "mon-uw", Rect: image.Rect(0, 0, 688, 288), Primary: true}
	wp, store, cfg, _, _, srv := newOneShotTestHarness(t, []Monitor{mon0})
	wp.ctx, wp.cancel = context.WithCancel(context.Background())
	defer wp.cancel()
	wp.queryPages = make(map[string]*util.SafeCounter)
	wp.queryContexts = make(map[string]context.Context)
	wp.queryCancelFuncs = make(map[string]context.CancelFunc)
	wp.fetchingInProgress = util.NewSafeBool()
	wp.gateSuppressed = util.NewSafeBool()
	wp.interrupt = util.NewSafeBool()
	cfg.SetAICollectionRemovedCallback(wp.onAICollectionRemoved)

	cma := newCatalogMuseumProvider("ClevelandMuseum", "Cleveland Museum", "cleveland", "clevelandart.org", 120,
		func(_ context.Context, _ string, _ int) ([]provider.Image, error) {
			return []provider.Image{
				{ID: "135428", Path: srv.URL + "/wide.jpg", Title: "Blocked Painting", Width: 1200, Height: 500},
				{ID: "194210", Path: srv.URL + "/wide.jpg", Title: "Allowed Painting", Width: 1200, Height: 500},
			}, nil
		})
	smk := newCatalogMuseumProvider("StatensMuseumForKunst", "SMK", "smk", "open.smk.dk", 110, nil)
	aic := newCatalogMuseumProvider("ArtInstituteChicago", "AIC", "artic", "artic.edu", 108, nil)
	wh := newOneShotSearchProvider("Wallhaven", "Wallhaven", "wallhaven", map[provider.QueryStyle]int{provider.QueryStyleDigitalArt: 100}, nil)
	px := newOneShotSearchProvider("Pexels", "Pexels", "pexels", map[provider.QueryStyle]int{provider.QueryStylePhoto: 100}, nil)
	wm := newOneShotSearchProvider("Wikimedia", "Wikimedia", "wikimedia", map[provider.QueryStyle]int{provider.QueryStyleClassicArt: 100}, nil)

	wp.providers = map[string]provider.ImageProvider{
		"ClevelandMuseum":       cma,
		"StatensMuseumForKunst": smk,
		"ArtInstituteChicago":   aic,
		"Wallhaven":             wh,
		"Pexels":                px,
		"Wikimedia":             wm,
		LocalFolderProviderID:   newTestLocalFolderStub(),
	}

	// 1. ShowWallpaperNow prefixes raw museum IDs and skips blocked ClevelandMuseum_135428
	cfg.AddToAvoidSet("ClevelandMuseum_135428")
	res, err := wp.ShowWallpaperNow(context.Background(), api.MCPShowWallpaperRequest{
		Provider: "cleveland",
		Query:    "Renoir",
		Display:  1,
	})
	require.NoError(t, err)
	require.Len(t, res.Displays, 1)
	assert.Equal(t, "ClevelandMuseum_194210", res.Displays[0].WallpaperID)
	_, storedOK := store.GetByID("ClevelandMuseum_194210")
	assert.True(t, storedOK)
	assert.Equal(t, []provider.Image(nil), namespaceCatalogImages(nil, nil))

	// 2. Data-driven SourceProvider provenance (Open/Closed: works for ANY future museum without hardcoded tables!)
	cfg.SetMuseumFraming("FutureLouvreMuseum", true)
	squareFromPack := &provider.Image{
		ID:             "LocalFolder_abc_1",
		Provider:       LocalFolderProviderID,
		SourceProvider: "FutureLouvreMuseum",
		Width:          688,
		Height:         688, // 1:1 square on 21.5:9 (688x288): rejected by Balanced unless FutureLouvreMuseum Always Frame applies!
	}
	assert.NoError(t, wp.checkImageCompatibility(squareFromPack), "Structured SourceProvider must honor per-museum Always Frame without hardcoded lists")
	assert.NoError(t, wp.checkImageCompatibility(&provider.Image{ID: "unknown_dims"}))
	assert.Error(t, wp.checkImageCompatibility(&provider.Image{
		ID:              "pretagged",
		Provider:        LocalFolderProviderID,
		Width:           688,
		Height:          688,
		ProcessingFlags: map[string]bool{"incompatible:688x288": true},
	}))
	offlineQID, err := cfg.AddLocalFolderQuery("Offline Scoped", t.TempDir(), false)
	require.NoError(t, err)
	require.NoError(t, cfg.SetQueryTargetMonitors(offlineQID, []string{"offline-display-key"}))
	assert.ErrorIs(t, wp.checkImageCompatibility(&provider.Image{ID: "scoped_offline", SourceQueryID: offlineQID, Width: 1920, Height: 1080}), errTargetMonitorOffline)

	fallbackOS := new(MockOS)
	fallbackOS.On("GetMonitors").Return([]Monitor{{ID: 0, Rect: image.Rect(0, 0, 0, 0)}}, nil)
	fallbackOS.On("GetDesktopDimension").Return(688, 288, nil)
	fallbackWP := &Plugin{cfg: cfg, os: fallbackOS, imgProcessor: wp.imgProcessor}
	assert.NoError(t, fallbackWP.checkImageCompatibility(squareFromPack))

	// Verify end-to-end generateMissingDerivatives framing/matting provenance + edge guards
	assert.Error(t, wp.generateMissingDerivatives(context.Background(), *squareFromPack, filepath.Join(t.TempDir(), "missing.jpg"), "fitted", ".jpg", []Resolution{{Width: 688, Height: 288}}, map[string]string{}))
	squareMaster := filepath.Join(t.TempDir(), "square_master.jpg")
	require.NoError(t, saveImageAtomic(context.Background(), createNoisyImage(688, 688), squareMaster))
	squareMatted := *squareFromPack
	squareMatted.ProcessingFlags = make(map[string]bool)
	squareMatted.Tuning = map[string]provider.TuningOptions{
		"688x288": {Matting: provider.MattingOverrideOn},
	}
	derivPaths := make(map[string]string)
	resList := []Resolution{{Width: 688, Height: 288}, {Width: 1200, Height: 1200}}
	require.NoError(t, wp.generateMissingDerivatives(context.Background(), squareMatted, squareMaster, "fitted_louvre", ".jpg", resList, derivPaths))
	assert.Contains(t, derivPaths, "688x288")
	assert.True(t, squareMatted.ProcessingFlags["VirtualFramed:688x288"])
	assert.True(t, squareMatted.ProcessingFlags["VirtualMatted:688x288"])
	assert.True(t, squareMatted.ProcessingFlags["incompatible:1200x1200"])
	// Second pass with empty map picks up existing derivative from disk; pre-populated map skips immediately
	derivPathsExisting := make(map[string]string)
	require.NoError(t, wp.generateMissingDerivatives(context.Background(), squareMatted, squareMaster, "fitted_louvre", ".jpg", []Resolution{{Width: 688, Height: 288}}, derivPathsExisting))
	assert.Contains(t, derivPathsExisting, "688x288")
	canceledCtx, cancelNow := context.WithCancel(context.Background())
	cancelNow()
	assert.ErrorIs(t, wp.generateMissingDerivatives(canceledCtx, squareMatted, squareMaster, "fitted_louvre", ".jpg", resList, derivPathsExisting), context.Canceled)
	// MkdirAll failure when derivative parent is blocked by a file
	blockerRel := "blocked_deriv_dir"
	require.NoError(t, os.WriteFile(filepath.Join(wp.fm.GetDownloadDir(), blockerRel), []byte("x"), 0644))
	assert.Error(t, wp.generateMissingDerivatives(context.Background(), squareMatted, squareMaster, blockerRel, ".jpg", []Resolution{{Width: 688, Height: 288}}, map[string]string{}))

	// ensureMaster security check, alternate cached extension (.jpeg when FileType=image/png), and missing local master guard
	_, err = wp.ensureMaster(context.Background(), provider.Image{ID: "../traversal"}, nil)
	assert.Error(t, err)
	_, err = wp.ensureMaster(context.Background(), provider.Image{ID: "missing_local_master", FileType: "image/png"}, nil)
	assert.Error(t, err)
	altMasterPath := filepath.Join(wp.fm.GetDownloadDir(), "alt_cached_master.jpeg")
	require.NoError(t, os.WriteFile(altMasterPath, []byte("cached"), 0644))
	gotAlt, err := wp.ensureMaster(context.Background(), provider.Image{ID: "alt_cached_master", FileType: "image/png"}, nil)
	require.NoError(t, err)
	assert.Equal(t, altMasterPath, gotAlt)

	var framed bool
	fitCtx := context.WithValue(context.Background(), provider.VirtualFramedKey, &framed)
	fitCtx = context.WithValue(fitCtx, provider.ProviderIDKey, effectiveFramingProviderID(squareFromPack.EffectiveProvider(), squareFromPack.ID))
	_, err = wp.imgProcessor.FitImage(fitCtx, createNoisyImage(640, 360), 688, 288, provider.TuningOptions{})
	require.NoError(t, err)
	assert.True(t, framed, "16:9 artwork with SourceProvider=FutureLouvreMuseum must honor Always Frame")

	// 3.Unified router diagnostics for show_wallpaper_now & add_wallpaper_query
	_, err = wp.ShowWallpaperNow(context.Background(), api.MCPShowWallpaperRequest{
		Provider: "metmuseum",
		Query:    "Monet",
		Display:  1,
	})
	require.Error(t, err)
	assert.ErrorContains(t, err, "show_wallpaper_now supports auto or artic, cleveland, pexels, smk, wallhaven, wikimedia")

	_, err = wp.AddWallpaperQuery(api.MCPAddQueryRequest{Provider: "metmuseum", Query: "Monet"})
	require.Error(t, err)
	assert.ErrorContains(t, err, "add_wallpaper_query supports auto or artic, cleveland, pexels, smk, wallhaven, wikimedia")

	_, err = wp.AddWallpaperQuery(api.MCPAddQueryRequest{Query: "https://www.metmuseum.org/art/collection/search/436535"})
	require.Error(t, err)
	assert.ErrorContains(t, err, "artic, cleveland, pexels, smk, wallhaven, wikimedia")

	// 4. Delete + immediate re-add uses disjoint unique folder paths (zero shared-path race, zero extra locks!)
	blockHydrate := make(chan struct{})
	hydrateEntered := make(chan struct{}, 1)
	var hydrateOnce sync.Once
	wideJPG := makeTestJPEGBytes(t, 1200, 500)
	slowSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow.jpg" {
			hydrateOnce.Do(func() { hydrateEntered <- struct{}{} })
			select {
			case <-blockHydrate:
			case <-r.Context().Done():
				return
			}
		}
		_, _ = w.Write(wideJPG)
	}))
	defer slowSrv.Close()
	wp.httpClient = slowSrv.Client()
	cma.artFetchFn = func(_ context.Context, _ string, _ int) ([]provider.Image, error) {
		return []provider.Image{
			{ID: "fast1", Path: slowSrv.URL + "/fast.jpg", Title: "First", Width: 1200, Height: 500},
			{ID: "slow2", Path: slowSrv.URL + "/slow.jpg", Title: "Second", Width: 1200, Height: 500},
		}, nil
	}

	q1, _, err := wp.CurateArtCollection(ArtPackRequest{Query: "Renoir", Description: "Renoir", BadgeSuffix: "(AI Added)", WantActive: true})
	require.NoError(t, err)
	<-hydrateEntered

	// Remove q1 while hydration is mid-flight, then immediately re-add "Renoir"
	require.NoError(t, cfg.RemoveLocalFolderQuery(q1.ID))
	q2, existed, err := wp.CurateArtCollection(ArtPackRequest{Query: "Renoir", Description: "Renoir", BadgeSuffix: "(AI Added)", WantActive: true})
	close(blockHydrate)
	require.NoError(t, err)
	assert.False(t, existed)
	assert.NotEqual(t, q1.URL, q2.URL, "Re-created pack must get a fresh disjoint directory path")
	assert.NotEqual(t, q1.ID, q2.ID)

	// Old folder is cleaned up asynchronously; new folder & metadata.json (with source_provider) remain untouched!
	require.Eventually(t, func() bool {
		_, statErr := os.Stat(q1.URL)
		return os.IsNotExist(statErr)
	}, 3*time.Second, 20*time.Millisecond)
	require.Eventually(t, func() bool {
		_, busy := wp.aiPackWorkers.Load(q2.ID)
		return !busy
	}, 5*time.Second, 20*time.Millisecond)

	metaBytes, err := os.ReadFile(filepath.Join(q2.URL, "metadata.json"))
	require.NoError(t, err)
	assert.Contains(t, string(metaBytes), `"source_provider": "ClevelandMuseum"`)
	assert.Contains(t, string(metaBytes), `"source_id": "ClevelandMuseum_fast1"`)
}

func TestMuseumProvenance_StoreSyncAlwaysFrameBidirectionalAvoidSetAndTrayGrammar(t *testing.T) {
	aiRoot := filepath.Join(t.TempDir(), AICollectionsDirName)
	restoreRoot := SetAICollectionsRootDirForTest(aiRoot)
	defer restoreRoot()

	mon0 := Monitor{ID: 0, Name: "Ultrawide", DevicePath: "mon-uw", Rect: image.Rect(0, 0, 688, 288), Primary: true}
	wp, store, cfg, fm, _, srv := newOneShotTestHarness(t, []Monitor{mon0})
	wp.ctx, wp.cancel = context.WithCancel(context.Background())
	defer wp.cancel()
	wp.wireStoreCompatibilityCheck(store)

	cma := newCatalogMuseumProvider("ClevelandMuseum", "Cleveland Museum of Art", "cleveland", "clevelandart.org", 120,
		func(_ context.Context, _ string, _ int) ([]provider.Image, error) {
			return []provider.Image{
				{ID: "194210", Path: srv.URL + "/wide.jpg", Title: "Blocked From Pack", Width: 1200, Height: 500},
				{ID: "888888", Path: srv.URL + "/wide.jpg", Title: "Surviving Painting", Width: 1200, Height: 500},
			}, nil
		})
	lf := newTestLocalFolderStub()
	wp.providers = map[string]provider.ImageProvider{
		"ClevelandMuseum":     cma,
		LocalFolderProviderID: lf,
	}

	// canonicalUpstreamArtworkID edge guards
	assert.Equal(t, "", canonicalUpstreamArtworkID("ClevelandMuseum", "   "))
	assert.Equal(t, "135428", canonicalUpstreamArtworkID("", "135428"))
	assert.Equal(t, "ClevelandMuseum_135428", canonicalUpstreamArtworkID("ClevelandMuseum", "135428"))
	assert.Equal(t, "ClevelandMuseum_135428", canonicalUpstreamArtworkID("ClevelandMuseum", "clevelandmuseum_135428"))

	// 1. Store.Sync Per-Museum "Always Frame" Toggle Invalidation on (AI Added) LocalFolder Derivatives
	packDir := filepath.Join(aiRoot, "renoir_test-0001")
	require.NoError(t, os.MkdirAll(packDir, 0755))
	master16x9 := filepath.Join(packDir, "ClevelandMuseum_194210.jpg")
	require.NoError(t, saveImageAtomic(context.Background(), createNoisyImage(960, 540), master16x9))
	packQID, err := cfg.AddLocalFolderQuery("Renoir Paintings (AI Added)", packDir, true)
	require.NoError(t, err)

	packServeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, master16x9)
	}))
	defer packServeSrv.Close()

	packImg := provider.Image{
		ID:             "LocalFolder_col1_LocalFolder_col1_ClevelandMuseum_194210",
		Path:           packServeSrv.URL + "/ClevelandMuseum_194210.jpg",
		Provider:       LocalFolderProviderID,
		SourceProvider: "ClevelandMuseum",
		SourceID:       "ClevelandMuseum_194210",
		SourceQueryID:  packQID,
		Attribution:    "Pierre-Auguste Renoir - Romaine Lacaux",
		Title:          "Romaine Lacaux",
		Artist:         "Pierre-Auguste Renoir",
		Year:           "1864",
	}

	// Initially Always Frame is OFF -> 16:9 painting crops unframed on 688x288
	processedUnframed, err := wp.ProcessImageJob(context.Background(), DownloadJob{
		Ctx:      context.Background(),
		Image:    packImg,
		Provider: lf,
	})
	require.NoError(t, err)
	assert.False(t, processedUnframed.ProcessingFlags["VirtualFramed:688x288"], "16:9 painting should initially crop unframed when ClevelandMuseum Always Frame is OFF")
	assert.False(t, processedUnframed.ProcessingFlags["MuseumFraming:ClevelandMuseum"])
	require.True(t, store.Add(processedUnframed))
	require.NotEmpty(t, processedUnframed.DerivativePaths["688x288"])

	// Enabling a DIFFERENT museum's Always Frame (MetMuseum) must NOT invalidate our ClevelandMuseum pack derivative!
	cfg.SetMuseumFraming("MetMuseum", true)
	activeQ := map[string]bool{packQID: true}
	store.Sync(100, cfg.BuildProcessingFlags(), activeQ)
	afterMet, ok := store.GetByID(packImg.ID)
	require.True(t, ok)
	assert.NotEmpty(t, afterMet.DerivativePaths["688x288"], "Unrelated museum Always Frame toggle must not invalidate ClevelandMuseum derivative")

	// Enabling ClevelandMuseum Always Frame MUST invalidate the stale unframed derivative in ImageStore.Sync!
	cfg.SetMuseumFraming("ClevelandMuseum", true)
	store.Sync(100, cfg.BuildProcessingFlags(), activeQ)
	require.True(t, fm.WaitTimeout(2*time.Second))
	afterCMAOn, ok := store.GetByID(packImg.ID)
	require.True(t, ok)
	assert.Empty(t, afterCMAOn.DerivativePaths, "Enabling ClevelandMuseum Always Frame must invalidate cached unframed derivative on LocalFolder pack artwork")

	// Re-processing (backlog healing) now frames the painting and stamps MuseumFraming:ClevelandMuseum
	processedFramed, err := wp.ProcessImageJob(context.Background(), DownloadJob{
		Ctx:      context.Background(),
		Image:    afterCMAOn,
		Provider: lf,
	})
	require.NoError(t, err)
	assert.True(t, processedFramed.ProcessingFlags["VirtualFramed:688x288"], "Re-processed artwork must now be virtually framed")
	assert.True(t, processedFramed.ProcessingFlags["MuseumFraming:ClevelandMuseum"])
	store.replace(processedFramed)

	// Eligibility-only global Balanced->Aggressive change on an already-framed work exercises ImageActionUpdateFlags in-place
	cfg.SetVirtualFramingMode(FramingAggressive)
	store.Sync(100, cfg.BuildProcessingFlags(), activeQ)
	afterInPlace, ok := store.GetByID(packImg.ID)
	require.True(t, ok)
	assert.NotEmpty(t, afterInPlace.DerivativePaths["688x288"])
	assert.True(t, afterInPlace.ProcessingFlags["MuseumFraming:ClevelandMuseum"])
	assert.False(t, afterInPlace.ProcessingFlags["MuseumFraming:MetMuseum"], "Other museum flags must never leak during ImageActionUpdateFlags")

	// Turning ClevelandMuseum Always Frame back OFF invalidates the framed derivative (reverse flag check)
	cfg.SetVirtualFramingMode(FramingBalanced)
	cfg.SetMuseumFraming("ClevelandMuseum", false)
	store.Sync(100, cfg.BuildProcessingFlags(), activeQ)
	require.True(t, fm.WaitTimeout(2*time.Second))
	afterCMAOff, ok := store.GetByID(packImg.ID)
	require.True(t, ok)
	assert.Empty(t, afterCMAOff.DerivativePaths, "Disabling ClevelandMuseum Always Frame must invalidate cached framed derivative")

	// 2. System Tray Attribution Grammar: "By: <Artist - Painting>" for (AI Added) packs vs "In: <Folder>" for user folders
	wp.monMu.RLock()
	mc0 := wp.Monitors[0]
	wp.monMu.RUnlock()
	require.NotNil(t, mc0)
	rehealedUnframed, err := wp.ProcessImageJob(context.Background(), DownloadJob{
		Ctx:      context.Background(),
		Image:    afterCMAOff,
		Provider: lf,
	})
	require.NoError(t, err)
	require.True(t, store.replace(rehealedUnframed))
	require.True(t, mc0.RequestShowImageNow(context.Background(), packImg.ID))

	trayPack := wp.CreateTrayMenu()
	var labelsPack []string
	for _, it := range trayPack.Items {
		labelsPack = append(labelsPack, it.Label)
	}
	assert.Contains(t, labelsPack, "Source: Local Folders")
	foundBy := false
	for _, lbl := range labelsPack {
		if strings.HasPrefix(lbl, "By: Pierre-Auguste Renoir") {
			foundBy = true
		}
		assert.False(t, strings.HasPrefix(lbl, "In: Pierre-Auguste Renoir"), "AI-curated museum artwork must never say 'In: <Artist>'")
	}
	assert.True(t, foundBy, "Expected 'By: Pierre-Auguste Renoir...' in tray menu, got %v", labelsPack)

	// Regular personal photo folder (SourceProvider == "") must still say "In: SFW"
	personalImg := provider.Image{
		ID:              "LocalFolder_user_LocalFolder_user_DSC0042",
		Provider:        LocalFolderProviderID,
		SourceQueryID:   packQID,
		Attribution:     "SFW",
		FilePath:        master16x9,
		DerivativePaths: map[string]string{"688x288": master16x9},
	}
	require.True(t, store.Add(personalImg))
	require.True(t, mc0.RequestShowImageNow(context.Background(), personalImg.ID))
	trayPersonal := wp.CreateTrayMenu()
	foundIn := false
	for _, it := range trayPersonal.Items {
		if it.Label == "In: SFW" {
			foundIn = true
		}
	}
	assert.True(t, foundIn, "Personal folder photos without SourceProvider must still render 'In: SFW'")

	// 3. Bidirectional Cross-Surface Delete & Block + Personal Folder Isolation + Favorites Immunity
	require.True(t, mc0.RequestShowImageNow(context.Background(), packImg.ID))
	wp.DeleteCurrentImage(0)
	require.Eventually(t, func() bool {
		return cfg.InAvoidSet(packImg.ID) && cfg.InAvoidSet("ClevelandMuseum_194210")
	}, 2*time.Second, 15*time.Millisecond, "Deleting an (AI Added) pack artwork must block both its LocalFolder ID and upstream SourceID")

	// ShowWallpaperNow on ClevelandMuseum now skips blocked 194210 and displays 888888
	oneShotRes, err := wp.ShowWallpaperNow(context.Background(), api.MCPShowWallpaperRequest{
		Provider: "cleveland",
		Query:    "Renoir",
		Display:  1,
	})
	require.NoError(t, err)
	require.Len(t, oneShotRes.Displays, 1)
	assert.Equal(t, "ClevelandMuseum_888888", oneShotRes.Displays[0].WallpaperID)

	// Direction B: Blocking upstream "ClevelandMuseum_777" blocks existing/incoming LocalFolder pack copies,
	// keeps personal photo folders isolated, and leaves saved Favorites immune!
	var nilCfg *Config
	assert.False(t, nilCfg.IsImageAvoided(packImg))
	cfg.AddToAvoidSet("ClevelandMuseum_777")
	packCopyOf777 := provider.Image{
		ID:             "LocalFolder_other_LocalFolder_other_ClevelandMuseum_777",
		Provider:       LocalFolderProviderID,
		SourceProvider: "ClevelandMuseum",
		SourceID:       "ClevelandMuseum_777",
		SourceQueryID:  packQID,
		DerivativePaths: map[string]string{
			"688x288": master16x9,
		},
	}
	assert.True(t, cfg.IsImageAvoided(packCopyOf777))
	_, dlAvoidErr := wp.ProcessImageJob(context.Background(), DownloadJob{Ctx: context.Background(), Image: packCopyOf777, Provider: lf})
	assert.ErrorContains(t, dlAvoidErr, "avoid set")

	store.LoadAvoidSet(cfg.GetAvoidSet())
	assert.False(t, store.Add(packCopyOf777), "ImageStore.Add must reject non-favorited container images whose upstream SourceID is avoided")

	// Favorites copy of blocked upstream artwork remains immune & Favorites upsert preserves provenance fields
	favMasterPath, err := fm.GetMasterPath("LocalFolder_favorite_images_ClevelandMuseum_777", ".jpg")
	require.NoError(t, err)
	require.NoError(t, saveImageAtomic(context.Background(), createNoisyImage(960, 540), favMasterPath))
	favSeed := provider.Image{
		ID:              "LocalFolder_favorite_images_ClevelandMuseum_777",
		Provider:        "Favorites",
		SourceQueryID:   FavoritesQueryID,
		IsFavorited:     true,
		Width:           960,
		Height:          540,
		FilePath:        favMasterPath,
		DerivativePaths: map[string]string{"688x288": favMasterPath},
	}
	assert.False(t, cfg.IsImageAvoided(favSeed))
	require.True(t, store.Add(favSeed))
	// Async second upsert after metadata.json write populates rich provenance fields
	require.True(t, store.Add(provider.Image{
		ID:             favSeed.ID,
		Provider:       "Favorites",
		SourceQueryID:  FavoritesQueryID,
		IsFavorited:    true,
		Attribution:    "Claude Monet - Water Lilies",
		ViewURL:        "https://www.clevelandart.org/art/777",
		Title:          "Water Lilies",
		Artist:         "Claude Monet",
		Year:           "1916",
		Description:    "Oil on canvas",
		SourceProvider: "ClevelandMuseum",
		SourceID:       "ClevelandMuseum_777",
	}))
	favStored, ok := store.GetByID(favSeed.ID)
	require.True(t, ok)
	assert.Equal(t, "ClevelandMuseum", favStored.SourceProvider)
	assert.Equal(t, "ClevelandMuseum_777", favStored.SourceID)
	assert.Equal(t, "Water Lilies", favStored.Title)
	assert.Equal(t, "Claude Monet", favStored.Artist)
	assert.Equal(t, "1916", favStored.Year)
	assert.Equal(t, "Oil on canvas", favStored.Description)

	store.Sync(100, nil, map[string]bool{packQID: true, FavoritesQueryID: true})
	_, favStillThere := store.GetByID(favSeed.ID)
	assert.True(t, favStillThere, "Protected Favorites entry must survive Store.Sync even if upstream SourceID was blocked from general rotation")

	// Personal folder isolation: blocking Folder A's DSC0042 must not affect Folder B's DSC0042
	cfg.AddToAvoidSet("LocalFolder_folderA_LocalFolder_folderA_DSC0042")
	folderBPhoto := provider.Image{
		ID:       "LocalFolder_folderB_LocalFolder_folderB_DSC0042",
		Provider: LocalFolderProviderID,
	}
	assert.False(t, cfg.IsImageAvoided(folderBPhoto))

	// 4.MonitorController.next skips both directly-blocked IDs and upstream-SourceID-blocked pack items during rotation
	rotPackBlocked := provider.Image{
		ID:              "LocalFolder_rot_LocalFolder_rot_ClevelandMuseum_555",
		Provider:        LocalFolderProviderID,
		SourceProvider:  "ClevelandMuseum",
		SourceID:        "ClevelandMuseum_555",
		SourceQueryID:   packQID,
		FilePath:        master16x9,
		DerivativePaths: map[string]string{"688x288": master16x9},
	}
	rotDirectBlocked := provider.Image{
		ID:              "LocalFolder_rot_direct_blocked",
		Provider:        LocalFolderProviderID,
		SourceQueryID:   packQID,
		FilePath:        master16x9,
		DerivativePaths: map[string]string{"688x288": master16x9},
	}
	require.True(t, store.Add(rotPackBlocked))
	require.True(t, store.Add(rotDirectBlocked))
	// Reconcile shuffle deck with both candidates present, then block both (one directly, one via upstream SourceID)
	wp.SetNextWallpaper(0, true)
	require.Eventually(t, func() bool {
		mc0.mu.RLock()
		defer mc0.mu.RUnlock()
		return len(mc0.State.ShuffleIDs) >= 3
	}, 2*time.Second, 15*time.Millisecond)
	cfg.AddToAvoidSet("ClevelandMuseum_555")
	cfg.AddToAvoidSet(rotDirectBlocked.ID)
	// Rotate through a full deck cycle and confirm neither blocked image is ever displayed
	for step := 0; step < 5; step++ {
		wp.SetNextWallpaper(0, true)
		require.Eventually(t, func() bool {
			mc0.mu.RLock()
			defer mc0.mu.RUnlock()
			cur := mc0.State.CurrentID
			return cur != "" && cur != rotDirectBlocked.ID && cur != rotPackBlocked.ID
		}, 2*time.Second, 15*time.Millisecond)
	}

	// 5. healMissingStoreDerivatives skips SourceID-blocked, missing-master, already-claimed, and handles Submit=false / canceled ctx
	healGoodID := "LocalFolder_heal_good"
	healGoodMaster, err := fm.GetMasterPath(healGoodID, ".jpg")
	require.NoError(t, err)
	require.NoError(t, saveImageAtomic(context.Background(), createNoisyImage(960, 540), healGoodMaster))
	healDupID := "LocalFolder_heal_dup"
	healDupMaster, err := fm.GetMasterPath(healDupID, ".jpg")
	require.NoError(t, err)
	require.NoError(t, saveImageAtomic(context.Background(), createNoisyImage(960, 540), healDupMaster))
	require.True(t, store.Add(provider.Image{ID: "LocalFolder_heal_nomaster", Provider: LocalFolderProviderID, SourceQueryID: packQID}))
	require.True(t, store.Add(provider.Image{ID: healDupID, Provider: LocalFolderProviderID, SourceQueryID: packQID}))
	require.True(t, store.Add(provider.Image{ID: healGoodID, Provider: LocalFolderProviderID, SourceQueryID: packQID}))
	unblockedToBlock := provider.Image{
		ID:             "LocalFolder_heal_avoided_src",
		Provider:       LocalFolderProviderID,
		SourceProvider: "ClevelandMuseum",
		SourceID:       "ClevelandMuseum_9999",
		SourceQueryID:  packQID,
	}
	require.True(t, store.Add(unblockedToBlock))
	cfg.AddToAvoidSet("ClevelandMuseum_9999")

	var submittedIDs []string
	mockPipe := &MockPipeline{}
	mockPipe.On("Submit", mock.Anything, mock.Anything).Return(true).Run(func(args mock.Arguments) {
		submittedIDs = append(submittedIDs, args.Get(1).(DownloadJob).Image.ID)
	})
	wp.downloadMutex.Lock()
	wp.jobSubmitter = mockPipe
	wp.downloadMutex.Unlock()

	wp.healMissingStoreDerivatives(context.Background(), store, func(id string) bool {
		return id != healDupID
	})
	assert.Contains(t, submittedIDs, healGoodID)
	assert.NotContains(t, submittedIDs, unblockedToBlock.ID)
	assert.NotContains(t, submittedIDs, healDupID)

	rejectPipe := &MockPipeline{}
	rejectPipe.On("Submit", mock.Anything, mock.Anything).Return(false)
	wp.downloadMutex.Lock()
	wp.jobSubmitter = rejectPipe
	wp.downloadMutex.Unlock()
	wp.healMissingStoreDerivatives(context.Background(), store, nil)

	canceledHealCtx, cancelHeal := context.WithCancel(context.Background())
	cancelHeal()
	wp.healMissingStoreDerivatives(canceledHealCtx, store, nil)
}

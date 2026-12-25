package wallpaper

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/disintegration/imaging"
	"github.com/dixieflatline76/Spice/v3/pkg/api"
	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type oneShotSearchProvider struct {
	*mcpStubExclusionProvider
	fetchFn     func(ctx context.Context, apiURL string, page int) ([]provider.Image, error)
	buildURLs   []string
	fetchedURLs []string
	buildExcl   [][]string
	buildOrient []string
	mu          sync.Mutex
}

func newOneShotSearchProvider(id, title, slug string, styles map[provider.QueryStyle]int, fetchFn func(context.Context, string, int) ([]provider.Image, error)) *oneShotSearchProvider {
	p := &oneShotSearchProvider{fetchFn: fetchFn}
	search := &mcpStubSearchProvider{
		mcpStubQueryProvider: &mcpStubQueryProvider{
			id:           id,
			title:        title,
			supportsUser: true,
			parseFn:      func(raw string) (string, error) { return raw, nil },
		},
		aliases: []string{slug},
		styleScoreFn: func(style provider.QueryStyle) int {
			return styles[style]
		},
		buildFn: func(req provider.QueryBuildRequest) (string, string, error) {
			p.mu.Lock()
			p.buildOrient = append(p.buildOrient, req.Orientation)
			u := "https://example.test/" + strings.ToLower(id) + "?q=" + req.Query + "&o=" + req.Orientation
			p.buildURLs = append(p.buildURLs, u)
			p.mu.Unlock()
			return u, id + ": " + req.Query, nil
		},
	}
	p.mcpStubExclusionProvider = &mcpStubExclusionProvider{
		mcpStubSearchProvider: search,
		buildExclFn: func(req provider.QueryBuildRequest, excl []string) (string, string, error) {
			p.mu.Lock()
			p.buildOrient = append(p.buildOrient, req.Orientation)
			p.buildExcl = append(p.buildExcl, append([]string(nil), excl...))
			u := "https://example.test/" + strings.ToLower(id) + "?q=" + req.Query + "&excl=" + strings.Join(excl, ",") + "&o=" + req.Orientation
			p.buildURLs = append(p.buildURLs, u)
			p.mu.Unlock()
			return u, id + ": " + req.Query, nil
		},
	}
	return p
}

func (p *oneShotSearchProvider) FetchImages(ctx context.Context, apiURL string, page int) ([]provider.Image, error) {
	p.mu.Lock()
	p.fetchedURLs = append(p.fetchedURLs, apiURL)
	p.mu.Unlock()
	if p.fetchFn != nil {
		return p.fetchFn(ctx, apiURL, page)
	}
	return nil, nil
}

func (p *oneShotSearchProvider) WithResolution(apiURL string, w, h int) string {
	return fmt.Sprintf("%s&min=%dx%d", apiURL, w, h)
}

func newOneShotTestHarness(t *testing.T, monitors []Monitor) (*Plugin, *ImageStore, *Config, *FileManager, *recordingOS, *httptest.Server) {
	t.Helper()
	ResetConfig()
	cfg := newConfig(NewMockPreferences(), EditionPolicy{Lite: false})
	cfg.SetSmartFit(true)
	cfg.SetSmartFitMode(SmartFitNormal)
	cfg.SetVirtualFramingMode(FramingBalanced)

	tmpDir := t.TempDir()
	fm := NewFileManager(tmpDir)
	require.NoError(t, fm.EnsureDirs())

	store := NewImageStore()
	store.SetAsyncSave(false)
	store.SetFileManager(fm, filepath.Join(tmpDir, "cache.json"))

	recOS := newRecordingOS(monitors)
	proc := NewVirtualFramer(NewSmartImageProcessor(recOS, cfg, nil), cfg)

	wideJPG := makeTestJPEGBytes(t, 1200, 500)
	portJPG := makeTestJPEGBytes(t, 400, 640)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/wide.jpg":
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write(wideJPG)
		case "/port.jpg":
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write(portJPG)
		case "/fail.jpg":
			w.WriteHeader(http.StatusInternalServerError)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	wp := &Plugin{
		cfg:               cfg,
		fm:                fm,
		os:                recOS,
		store:             store,
		imgProcessor:      proc,
		httpClient:        srv.Client(),
		providers:         make(map[string]provider.ImageProvider),
		Monitors:          make(map[int]*MonitorController),
		shownImages:       make(map[int]string),
		providerCooldowns: NewProviderCooldownTracker(),
	}
	wp.wireStoreCompatibilityCheck(store)
	store.SetQueryActiveFunc(func(queryID string) bool {
		if queryID == "Favorites" || queryID == FavoritesQueryID {
			return true
		}
		return cfg.GetEffectiveActiveQueryIDs(wp.providerTypeMap())[queryID]
	})

	for _, m := range monitors {
		mc := NewMonitorController(m.ID, m, store, fm, recOS, cfg, proc)
		mc.ClaimImage = wp.claimImage
		mc.Start()
		t.Cleanup(mc.Stop)
		wp.Monitors[m.ID] = mc
	}
	return wp, store, cfg, fm, recOS, srv
}

func TestShowWallpaperNow_SingleDisplayRoutingFallbackAndZeroQueryMutation(t *testing.T) {
	mon0 := Monitor{ID: 0, Name: "Ultrawide", DevicePath: "mon-uw", Rect: image.Rect(0, 0, 688, 288), Primary: true}
	mon1 := Monitor{ID: 1, Name: "Vertical", DevicePath: "mon-vert", Rect: image.Rect(0, 0, 320, 512)}
	wp, store, cfg, _, _, srv := newOneShotTestHarness(t, []Monitor{mon0, mon1})

	wh := newOneShotSearchProvider("Wallhaven", "wallhaven", "wallhaven",
		map[provider.QueryStyle]int{provider.QueryStyleDigitalArt: 10, provider.QueryStylePhoto: 5},
		func(_ context.Context, _ string, _ int) ([]provider.Image, error) {
			return []provider.Image{
				{ID: "Wallhaven_fail", Path: srv.URL + "/fail.jpg", Width: 1200, Height: 500},
				{ID: "Wallhaven_bad_aspect", Path: srv.URL + "/port.jpg", Width: 400, Height: 640}, // metadata incompatible with 688x288
				{ID: "Wallhaven_lying_dim", Path: srv.URL + "/port.jpg", Width: 1200, Height: 500}, // ground-truth probe rejects 688x288
				{ID: "Wallhaven_cyber_ok", Path: srv.URL + "/wide.jpg", Width: 1200, Height: 500},
			}, nil
		},
	)
	px := newOneShotSearchProvider("Pexels", "Pexels", "pexels",
		map[provider.QueryStyle]int{provider.QueryStylePhoto: 10},
		func(_ context.Context, _ string, _ int) ([]provider.Image, error) {
			return []provider.Image{
				{ID: "Pexels_pine_ok", Path: srv.URL + "/port.jpg", Width: 400, Height: 640},
			}, nil
		},
	)
	wp.providers["Wallhaven"] = wh
	wp.providers["Pexels"] = px

	initialQueryCount := len(cfg.GetQueries())

	// 1. Display 1 cyberpunk digital art with exclusions -> routes to Wallhaven, skips fail/incompatible, zero saved queries
	res1, err := wp.ShowWallpaperNow(context.Background(), api.MCPShowWallpaperRequest{
		Query:    "cyberpunk neon",
		Style:    "digital_art",
		Exclude:  []string{"people"},
		Displays: []int{1},
	})
	require.NoError(t, err)
	assert.False(t, res1.QuerySaved)
	assert.Equal(t, "Wallhaven", res1.Provider)
	require.Len(t, res1.Displays, 1)
	assert.Equal(t, 1, res1.Displays[0].DisplayNumber)
	assert.Equal(t, "Wallhaven_cyber_ok", res1.Displays[0].WallpaperID)
	assert.Equal(t, initialQueryCount, len(cfg.GetQueries()), "show_wallpaper_now must NEVER mutate Config.Queries")
	assert.Equal(t, []string{"landscape"}, wh.buildOrient)
	assert.Equal(t, [][]string{{"people"}}, wh.buildExcl)

	// 2. Display 2 portrait photo -> routes to Pexels with orientation=portrait
	res2, err := wp.ShowWallpaperNow(context.Background(), api.MCPShowWallpaperRequest{
		Query:   "misty pine forest",
		Style:   "photo",
		Display: 2,
	})
	require.NoError(t, err)
	assert.False(t, res2.QuerySaved)
	assert.Equal(t, "Pexels", res2.Provider)
	require.Len(t, res2.Displays, 1)
	assert.Equal(t, 2, res2.Displays[0].DisplayNumber)
	assert.Equal(t, "Pexels_pine_ok", res2.Displays[0].WallpaperID)
	assert.Equal(t, initialQueryCount, len(cfg.GetQueries()))
	assert.Equal(t, []string{"portrait"}, px.buildOrient)

	// 3. Ephemeral images are searchable by ID (Tune/Favorite/Preview work) but absent from Shuffle buckets!
	assert.NotContains(t, store.GetIDsForResolution("688x288"), "Wallhaven_cyber_ok")
	assert.NotContains(t, store.GetIDsForResolution("320x512"), "Pexels_pine_ok")
	_, exists1 := store.GetByID("Wallhaven_cyber_ok")
	_, exists2 := store.GetByID("Pexels_pine_ok")
	assert.True(t, exists1)
	assert.True(t, exists2)

	// 4. On-screen protection in Store.Sync: kept while shown, pruned once rotated off screen!
	flags := cfg.BuildProcessingFlags()
	store.Sync(100, flags, map[string]bool{})
	require.True(t, store.WaitTimeout(5*time.Second))
	_, stillOnScreen := store.GetByID("Wallhaven_cyber_ok")
	assert.True(t, stillOnScreen, "One-shot wallpaper must survive Store.Sync while displayed on screen")

	// Simulate rotating Display 1 to another image so Wallhaven_cyber_ok is no longer on screen
	wp.claimImage(0, "other_wallpaper", true)
	store.Sync(100, flags, map[string]bool{})
	require.True(t, store.WaitTimeout(5*time.Second))
	_, afterOffScreen := store.GetByID("Wallhaven_cyber_ok")
	assert.False(t, afterOffScreen, "Unfavorited one-shot wallpaper must be pruned once rotated off screen")
}

func TestShowWallpaperNow_MixedOrientationDualDisplayAndPreservesExistingCollection(t *testing.T) {
	mon0 := Monitor{ID: 0, Name: "Ultrawide", DevicePath: "mon-uw", Rect: image.Rect(0, 0, 688, 288), Primary: true}
	mon1 := Monitor{ID: 1, Name: "Vertical", DevicePath: "mon-vert", Rect: image.Rect(0, 0, 320, 512)}
	wp, store, cfg, fm, _, srv := newOneShotTestHarness(t, []Monitor{mon0, mon1})

	existingQID, err := cfg.AddMetMuseumQuery("Existing", "paintings", true)
	require.NoError(t, err)
	existingMaster, err := fm.GetMasterPath("Wallhaven_existing", ".jpg")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(existingMaster, makeTestJPEGBytes(t, 1200, 500), 0644))
	existingDeriv, err := fm.GetDerivativePath("Wallhaven_existing", ".jpg", filepath.Join(FittedRootDir, QualityDir, StandardDir, "688x288"))
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(existingDeriv), 0755))
	require.NoError(t, imaging.Save(imaging.New(688, 288, color.NRGBA{R: 30, G: 60, B: 90, A: 255}), existingDeriv))
	require.True(t, store.Add(provider.Image{
		ID:              "Wallhaven_existing",
		Provider:        "Wallhaven",
		SourceQueryID:   existingQID,
		Width:           1200,
		Height:          500,
		FilePath:        existingDeriv,
		DerivativePaths: map[string]string{"688x288": existingDeriv},
		ProcessingFlags: cfg.BuildProcessingFlags(),
		IsFavorited:     true,
		Seen:            true,
	}))

	wh := newOneShotSearchProvider("Wallhaven", "wallhaven", "wallhaven",
		map[provider.QueryStyle]int{provider.QueryStyleDigitalArt: 10},
		func(_ context.Context, apiURL string, _ int) ([]provider.Image, error) {
			if strings.Contains(apiURL, "o=portrait") {
				return []provider.Image{{ID: "Wallhaven_port_all", Path: srv.URL + "/port.jpg", Width: 400, Height: 640}}, nil
			}
			return []provider.Image{{ID: "Wallhaven_existing", Path: srv.URL + "/wide.jpg", Width: 1200, Height: 500}}, nil
		},
	)
	wp.providers["Wallhaven"] = wh

	res, err := wp.ShowWallpaperNow(context.Background(), api.MCPShowWallpaperRequest{
		Query: "minimal",
		Style: "digital_art",
	})
	require.NoError(t, err)
	require.Len(t, res.Displays, 2)
	assert.Equal(t, "Wallhaven_existing", res.Displays[0].WallpaperID)
	assert.Equal(t, "Wallhaven_port_all", res.Displays[1].WallpaperID)

	preserved, ok := store.GetByID("Wallhaven_existing")
	require.True(t, ok)
	assert.Equal(t, existingQID, preserved.SourceQueryID, "Existing collection image must keep its real SourceQueryID")
	assert.True(t, preserved.IsFavorited, "Existing favorite flag must be preserved")
	assert.True(t, preserved.Seen, "Existing Seen flag must be preserved")
	assert.Contains(t, store.GetIDsForResolution("688x288"), "Wallhaven_existing")
	// nil store guard
	(&Plugin{}).persistOneShotImage("ignored", provider.Image{ID: "ignored"})
}

func TestShowWallpaperNow_GuardsAndEphemeralStoreBucketIsolation(t *testing.T) {
	mon0 := Monitor{ID: 0, Name: "Primary", DevicePath: "mon-0", Rect: image.Rect(0, 0, 688, 288), Primary: true}
	wp, store, cfg, _, _, srv := newOneShotTestHarness(t, []Monitor{mon0})

	// Ephemeral bucket isolation across SetDerivativePath, replace, rebuildBucketsLocked, rebuildInternalStateLocked
	ephImg := provider.Image{
		ID:              "eph_1",
		Provider:        "Wallhaven",
		SourceQueryID:   EphemeralMCPQueryID,
		DerivativePaths: map[string]string{"688x288": filepath.Join(t.TempDir(), "eph_1.jpg")},
	}
	require.True(t, store.Add(ephImg))
	assert.Empty(t, store.GetIDsForResolution("688x288"))
	require.True(t, store.SetDerivativePath("eph_1", "1920x1080", filepath.Join(t.TempDir(), "eph_1_hd.jpg")))
	assert.Empty(t, store.GetIDsForResolution("1920x1080"))
	require.True(t, store.replace(ephImg))
	assert.Empty(t, store.GetIDsForResolution("688x288"))
	store.mu.Lock()
	store.rebuildBucketsLocked()
	store.rebuildInternalStateLocked()
	store.mu.Unlock()
	assert.Empty(t, store.GetIDsForResolution("688x288"))

	// RequestShowImageNow edge cases: nil controller, empty ID, missing store ID, inert controller, FocusMode
	var nilMC *MonitorController
	assert.False(t, nilMC.RequestShowImageNow(context.Background(), "x"))
	inertMC := NewMonitorController(9, mon0, store, wp.fm, wp.os, cfg, wp.imgProcessor)
	assert.False(t, inertMC.RequestShowImageNow(context.Background(), ""))
	assert.False(t, inertMC.RequestShowImageNow(context.Background(), "missing_id"))
	inertMC.State.FocusMode = true
	assert.False(t, inertMC.RequestShowImageNow(context.Background(), "eph_1"))

	// Helper edge cases
	_, err := mergeMCPDisplays(-1, nil)
	assert.Error(t, err)
	assert.Len(t, groupMonitorsByOrientation([]Monitor{mon0}, ""), 1)
	assert.False(t, hasDerivativeForMonitor(provider.Image{}, mon0, true))

	// Lite edition refusal
	liteCfg := newConfig(NewMockPreferences(), EditionPolicy{Lite: true})
	liteWP := &Plugin{cfg: liteCfg}
	_, err = liteWP.ShowWallpaperNow(context.Background(), api.MCPShowWallpaperRequest{Query: "forest"})
	assert.ErrorIs(t, err, ErrEditionLimit)

	// Invalid style / negative display / no monitors
	_, err = wp.ShowWallpaperNow(context.Background(), api.MCPShowWallpaperRequest{Query: "forest", Style: "invalid"})
	assert.Error(t, err)
	_, err = wp.ShowWallpaperNow(context.Background(), api.MCPShowWallpaperRequest{Query: "forest"})
	assert.Error(t, err) // no search providers yet

	wh := newOneShotSearchProvider("Wallhaven", "wallhaven", "wallhaven",
		map[provider.QueryStyle]int{provider.QueryStyleDigitalArt: 10}, nil)
	wp.providers["Wallhaven"] = wh
	_, err = wp.ShowWallpaperNow(context.Background(), api.MCPShowWallpaperRequest{Query: "forest", Display: -1})
	assert.Error(t, err)

	// Zero search results
	wh.fetchFn = func(_ context.Context, _ string, _ int) ([]provider.Image, error) { return nil, nil }
	_, err = wp.ShowWallpaperNow(context.Background(), api.MCPShowWallpaperRequest{Query: "zxqv999", Style: "digital_art"})
	assert.ErrorContains(t, err, "0 matching wallpapers")

	// Search error
	wh.fetchFn = func(_ context.Context, _ string, _ int) ([]provider.Image, error) { return nil, errors.New("boom") }
	_, err = wp.ShowWallpaperNow(context.Background(), api.MCPShowWallpaperRequest{Query: "boom", Style: "digital_art"})
	assert.ErrorContains(t, err, "search failed")

	// Throttled provider refusal (with zero monitors floor check too)
	wpNoMon := &Plugin{
		cfg:               cfg,
		os:                newRecordingOS(nil),
		providers:         map[string]provider.ImageProvider{"Wallhaven": wh},
		providerCooldowns: NewProviderCooldownTracker(),
	}
	_, err = wpNoMon.ShowWallpaperNow(context.Background(), api.MCPShowWallpaperRequest{Query: "forest", Style: "digital_art"})
	assert.ErrorContains(t, err, "no displays connected")

	// All candidates incompatible
	wh.fetchFn = func(_ context.Context, _ string, _ int) ([]provider.Image, error) {
		return []provider.Image{{ID: "Wallhaven_port_only", Path: srv.URL + "/port.jpg", Width: 400, Height: 640}}, nil
	}
	_, err = wp.ShowWallpaperNow(context.Background(), api.MCPShowWallpaperRequest{Query: "portrait", Style: "digital_art"})
	assert.ErrorContains(t, err, "none fit Display 1")

	// Throttled provider refusal
	wp.providerCooldowns.RecordHTTPFailure("Wallhaven", http.StatusTooManyRequests, "60", DefaultTuningConfig())
	_, err = wp.ShowWallpaperNow(context.Background(), api.MCPShowWallpaperRequest{Query: "cyber", Style: "digital_art"})
	assert.ErrorContains(t, err, "cooling down")
	wp.providerCooldowns.Reset("Wallhaven")

	// Zero search results with no monitors floor
	wh.fetchFn = func(_ context.Context, _ string, _ int) ([]provider.Image, error) { return nil, nil }
	imagesZero, err := wpNoMon.fetchOneShotCandidates(context.Background(), wh, "https://example.test/wh?q=empty", nil)
	assert.Nil(t, imagesZero)
	assert.ErrorContains(t, err, "0 matching wallpapers")

	// Empty image ID, AvoidSet, already-used, already-on-screen fallback, nil controller, and max-attempts error
	cfg.AddToAvoidSet("Wallhaven_avoided")
	used := map[string]bool{"Wallhaven_used": true}
	wp.claimImage(0, "Wallhaven_already_shown", true)
	fallbackCands := []provider.Image{
		{ID: ""},
		{ID: "Wallhaven_avoided", Path: srv.URL + "/wide.jpg", Width: 1200, Height: 500},
		{ID: "Wallhaven_used", Path: srv.URL + "/wide.jpg", Width: 1200, Height: 500},
		{ID: "Wallhaven_already_shown", Path: srv.URL + "/wide.jpg", Width: 1200, Height: 500},
	}
	okFallback, err := wp.applyOneShotCandidateToMonitor(context.Background(), wh, mon0, fallbackCands, used, false)
	require.NoError(t, err)
	assert.True(t, okFallback)

	// Missing monitor controller
	_, err = wp.applyOneShotCandidateToMonitor(context.Background(), wh, Monitor{ID: 77, Rect: image.Rect(0, 0, 688, 288)}, []provider.Image{
		{ID: "Wallhaven_nomc", Path: srv.URL + "/wide.jpg", Width: 1200, Height: 500},
	}, map[string]bool{}, false)
	assert.ErrorContains(t, err, "controller unavailable")

	// Max attempts cap when all candidates fail download
	failCands := []provider.Image{
		{ID: "f1", Path: srv.URL + "/fail.jpg", Width: 1200, Height: 500},
		{ID: "f2", Path: srv.URL + "/fail.jpg", Width: 1200, Height: 500},
		{ID: "f3", Path: srv.URL + "/fail.jpg", Width: 1200, Height: 500},
		{ID: "f4", Path: srv.URL + "/fail.jpg", Width: 1200, Height: 500},
		{ID: "f5", Path: srv.URL + "/fail.jpg", Width: 1200, Height: 500},
	}
	_, err = wp.applyOneShotCandidateToMonitor(context.Background(), wh, mon0, failCands, map[string]bool{}, false)
	assert.ErrorContains(t, err, "failed to display a matching wallpaper")

	// isImageShownOnAnyMonitor empty/nil guards
	assert.False(t, wp.isImageShownOnAnyMonitor(""))
	assert.False(t, (*Plugin)(nil).isImageShownOnAnyMonitor("abc"))

	// RequestShowImageNow with cancelled context while ShowImageChan is full
	fullMC := NewMonitorController(5, mon0, store, wp.fm, wp.os, cfg, wp.imgProcessor)
	fullMC.mu.Lock()
	fullMC.isRunning = true
	fullMC.actorDone = make(chan struct{})
	fullMC.mu.Unlock()
	for i := 0; i < cap(fullMC.ShowImageChan); i++ {
		fullMC.ShowImageChan <- showImageRequest{id: "fill"}
	}
	cancelledCtx, cancelNow := context.WithCancel(context.Background())
	cancelNow()
	assert.False(t, fullMC.RequestShowImageNow(cancelledCtx, "eph_1"))
	var nilCtx context.Context
	assert.False(t, inertMC.RequestShowImageNow(nilCtx, ""))

	// RequestShowImageNow returns false when actor stops while channel is full (send select)
	stopSendMC := NewMonitorController(6, mon0, store, wp.fm, wp.os, cfg, wp.imgProcessor)
	stopSendDone := make(chan struct{})
	close(stopSendDone)
	stopSendMC.mu.Lock()
	stopSendMC.isRunning = true
	stopSendMC.actorDone = stopSendDone
	stopSendMC.mu.Unlock()
	for i := 0; i < cap(stopSendMC.ShowImageChan); i++ {
		stopSendMC.ShowImageChan <- showImageRequest{id: "fill"}
	}
	assert.False(t, stopSendMC.RequestShowImageNow(context.Background(), "eph_1"))

	// RequestShowImageNow returns false when actor stops while waiting for req.done (wait select)
	waitStopMC := NewMonitorController(7, mon0, store, wp.fm, wp.os, cfg, wp.imgProcessor)
	waitStopDone := make(chan struct{})
	waitStopMC.mu.Lock()
	waitStopMC.isRunning = true
	waitStopMC.actorDone = waitStopDone
	waitStopMC.mu.Unlock()
	go func() {
		time.Sleep(15 * time.Millisecond)
		close(waitStopDone)
	}()
	assert.False(t, waitStopMC.RequestShowImageNow(context.Background(), "eph_1"))

	// RequestShowImageNow returns false when ctx expires while waiting for req.done (wait select ctx.Done)
	waitCtxMC := NewMonitorController(8, mon0, store, wp.fm, wp.os, cfg, wp.imgProcessor)
	waitCtxMC.mu.Lock()
	waitCtxMC.isRunning = true
	waitCtxMC.actorDone = make(chan struct{})
	waitCtxMC.mu.Unlock()
	waitTimeoutCtx, cancelWait := context.WithTimeout(context.Background(), 15*time.Millisecond)
	defer cancelWait()
	assert.False(t, waitCtxMC.RequestShowImageNow(waitTimeoutCtx, "eph_1"))

	// Focus Mode refusal
	wp.focusModeActive.Store(true)
	_, err = wp.ShowWallpaperNow(context.Background(), api.MCPShowWallpaperRequest{Query: "forest", Style: "digital_art"})
	assert.ErrorContains(t, err, "Focus Mode")
	wp.focusModeActive.Store(false)
}

func TestMonitorController_RequestShowImageNowConcurrentWithStopRace(t *testing.T) {
	mon0 := Monitor{ID: 0, Name: "Primary", DevicePath: "mon-0", Rect: image.Rect(0, 0, 688, 288), Primary: true}
	wp, store, _, fm, _, _ := newOneShotTestHarness(t, []Monitor{mon0})

	imgPath := filepath.Join(fm.GetDownloadDir(), "race_oneshot.jpg")
	require.NoError(t, os.WriteFile(imgPath, makeTestJPEGBytes(t, 688, 288), 0644))
	store.Add(provider.Image{
		ID:              "race_oneshot",
		SourceQueryID:   EphemeralMCPQueryID,
		FilePath:        imgPath,
		DerivativePaths: map[string]string{"688x288": imgPath},
	})

	mc := wp.Monitors[0]
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 20; i++ {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
			_ = mc.RequestShowImageNow(ctx, "race_oneshot")
			cancel()
		}
	}()
	go func() {
		defer wg.Done()
		time.Sleep(5 * time.Millisecond)
		mc.Stop()
	}()
	wg.Wait()
}

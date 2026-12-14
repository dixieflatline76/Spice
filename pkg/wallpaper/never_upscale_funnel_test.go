package wallpaper

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/disintegration/imaging"
	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/dixieflatline76/Spice/v3/pkg/ui/schema"
	"github.com/dixieflatline76/Spice/v3/pkg/ui/setting"
	"github.com/dixieflatline76/Spice/v3/util"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type resolutionRecordingProvider struct {
	id              string
	providerType    provider.ProviderType
	lastFetchedURLs []string
	returnImages    []provider.Image
}

func (r *resolutionRecordingProvider) ID() string                             { return r.id }
func (r *resolutionRecordingProvider) Name() string                           { return r.id }
func (r *resolutionRecordingProvider) Title() string                          { return r.id }
func (r *resolutionRecordingProvider) HomeURL() string                        { return "" }
func (r *resolutionRecordingProvider) GetProviderIcon() interface{}           { return nil }
func (r *resolutionRecordingProvider) Type() provider.ProviderType            { return r.providerType }
func (r *resolutionRecordingProvider) SupportsUserQueries() bool              { return true }
func (r *resolutionRecordingProvider) ParseURL(webURL string) (string, error) { return webURL, nil }
func (r *resolutionRecordingProvider) GetAttributionType() provider.AttributionType {
	return provider.AttributionBy
}
func (r *resolutionRecordingProvider) CreateSettingsPanel(_ setting.SettingsManager) *schema.PanelSchema {
	return nil
}
func (r *resolutionRecordingProvider) CreateQueryPanel(_ setting.SettingsManager, _ string) *schema.PanelSchema {
	return nil
}
func (r *resolutionRecordingProvider) EnrichImage(_ context.Context, img provider.Image) (provider.Image, error) {
	return img, nil
}
func (r *resolutionRecordingProvider) WithResolution(apiURL string, width, height int) string {
	return apiURL + "?min=" + formatRes(width, height)
}
func (r *resolutionRecordingProvider) FetchImages(_ context.Context, apiURL string, _ int) ([]provider.Image, error) {
	r.lastFetchedURLs = append(r.lastFetchedURLs, apiURL)
	return r.returnImages, nil
}

func formatRes(w, h int) string {
	return fmt.Sprintf("%dx%d", w, h)
}

type noopJobSubmitter struct{}

func (n *noopJobSubmitter) Submit(_ context.Context, _ DownloadJob) bool { return true }

// TestNeverUpscale_StrictFloorAcrossModesAndFraming verifies that SmartImageProcessor and
// VirtualFramer NEVER allow or rescue images smaller than a monitor's pixel dimensions.
func TestNeverUpscale_StrictFloorAcrossModesAndFraming(t *testing.T) {
	ResetConfig()
	cfg := GetConfig(NewMockPreferences())
	cfg.SetSmartFit(true)

	mockOS := new(MockOS)
	baseProc := NewSmartImageProcessor(mockOS, cfg, nil)
	framer := NewVirtualFramer(baseProc, cfg)
	wp := &Plugin{cfg: cfg, os: mockOS, imgProcessor: framer}

	modes := []SmartFitMode{SmartFitNormal, SmartFitAggressive}
	framingModes := []VirtualFramingMode{FramingOff, FramingBalanced, FramingAggressive}

	for _, fitMode := range modes {
		cfg.SetSmartFitMode(fitMode)
		for _, frameMode := range framingModes {
			cfg.SetVirtualFramingMode(frameMode)
			cfg.SetMuseumFraming("StatensMuseumForKunst", true) // Even with Always-Frame ON!

			// Exact KMS317 bug: 1600x1072 on 3440x1440 ultrawide MUST be rejected (insufficient size).
			err := wp.isCompatibleWithMonitor("StatensMuseumForKunst", 1600, 1072, 3440, 1440)
			require.Error(t, err, "1600x1072 must be rejected on 3440x1440 (fit=%v, frame=%v)", fitMode, frameMode)
			assert.Contains(t, err.Error(), "insufficient size")

			// Exact DEP42 bug: 728x999 on 1600x2560 vertical display MUST be rejected.
			err = wp.isCompatibleWithMonitor("StatensMuseumForKunst", 728, 999, 1600, 2560)
			require.Error(t, err, "728x999 must be rejected on 1600x2560 (fit=%v, frame=%v)", fitMode, frameMode)
			assert.Contains(t, err.Error(), "insufficient size")

			// Width ok (3840 >= 3440) but height too short (1200 < 1440) MUST be rejected.
			err = wp.isCompatibleWithMonitor("Wallhaven", 3840, 1200, 3440, 1440)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "insufficient size")
		}
	}
}

// TestNeverUpscale_Gate0RejectsBeforeDownloadingMaster proves that an undersized image
// whose metadata includes Width/Height (or a mixed-orientation "dead-zone" image like 2560x1440
// on 3440x1440 + 1600x2560) is rejected at Gate 0 with ZERO network downloads.
func TestNeverUpscale_Gate0RejectsBeforeDownloadingMaster(t *testing.T) {
	var downloadHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		downloadHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	ResetConfig()
	cfg := GetConfig(NewMockPreferences())
	cfg.SetSmartFit(true)
	cfg.SetSmartFitMode(SmartFitNormal)
	cfg.SetVirtualFramingMode(FramingBalanced)
	cfg.SetMuseumFraming("StatensMuseumForKunst", true)

	tmpDir := t.TempDir()
	fm := NewFileManager(tmpDir)
	require.NoError(t, fm.EnsureDirs())

	dualMonitors := []Monitor{
		{ID: 0, Name: "Ultrawide", DevicePath: "mon-uw", Rect: image.Rect(0, 0, 3440, 1440), Primary: true},
		{ID: 1, Name: "Portrait", DevicePath: "mon-vert", Rect: image.Rect(0, 0, 1600, 2560)},
	}
	osStub := &dynamicMonitorStubOS{monitors: dualMonitors}
	wp := &Plugin{
		ctx:          context.Background(),
		cfg:          cfg,
		fm:           fm,
		os:           osStub,
		httpClient:   srv.Client(),
		store:        NewImageStore(),
		imgProcessor: NewVirtualFramer(NewSmartImageProcessor(osStub, cfg, nil), cfg),
	}

	// 1. KMS317 (1600x1072): fits neither 3440x1440 nor 1600x2560 -> rejected at Gate 0, 0 HTTP hits!
	resImg, err := wp.ProcessImageJob(context.Background(), DownloadJob{
		Ctx: context.Background(),
		Image: provider.Image{
			ID:       "StatensMuseumForKunst_KMS317",
			Provider: "StatensMuseumForKunst",
			Path:     srv.URL + "/KMS317.jpg",
			Width:    1600,
			Height:   1072,
		},
	})
	require.Error(t, err)
	assert.Equal(t, int32(0), downloadHits.Load(), "Gate 0 must prevent downloading undersized master")
	assert.True(t, resImg.ProcessingFlags["incompatible:3440x1440"])
	assert.True(t, resImg.ProcessingFlags["incompatible:1600x2560"])

	// 1b. Same 1600x1072 KMS317 image IS compatible on a 1366x768 laptop (zero upscaling: 1600>=1366 && 1072>=768)!
	assert.NoError(t, wp.isCompatibleWithMonitor("StatensMuseumForKunst", 1600, 1072, 1366, 768),
		"Keeping policy out of providers allows 1600x1072 artwork on 1366x768 displays without upscaling")

	// 2. Mixed-orientation "dead-zone" image (2560x1440): satisfies minW=1600, minH=1440 at API search
	// level, yet fits NEITHER 3440x1440 (2560 < 3440) NOR 1600x2560 (1440 < 2560) -> 0 HTTP hits!
	resDeadZone, err := wp.ProcessImageJob(context.Background(), DownloadJob{
		Ctx: context.Background(),
		Image: provider.Image{
			ID:       "Wallhaven_deadzone",
			Provider: "Wallhaven",
			Path:     srv.URL + "/deadzone.jpg",
			Width:    2560,
			Height:   1440,
		},
	})
	require.Error(t, err)
	assert.Equal(t, int32(0), downloadHits.Load(), "Dead-zone image fitting zero displays must not be downloaded")
	assert.True(t, resDeadZone.ProcessingFlags["incompatible:3440x1440"])
	assert.True(t, resDeadZone.ProcessingFlags["incompatible:1600x2560"])
}

// TestNeverUpscale_MultiDisplayTopOfFunnelWithResolution verifies that fetchFromProvider passes:
//   - component-wise (minW, minH) across connected monitors for unscoped (All Displays) queries so
//     mixed-orientation portrait monitors (1600x2560) are never starved by ultrawide width (3440),
//   - exact targeted monitor dimensions for per-display pinned queries.
func TestNeverUpscale_MultiDisplayTopOfFunnelWithResolution(t *testing.T) {
	ResetConfig()
	cfg := GetConfig(NewMockPreferences())
	cfg.SetEditionPolicy(EditionPolicy{Lite: false})
	cfg.Queries = nil

	dualMonitors := []Monitor{
		{ID: 0, Name: "Ultrawide", DevicePath: "mon-uw", Rect: image.Rect(0, 0, 3440, 1440), Primary: true},
		{ID: 1, Name: "Portrait", DevicePath: "mon-vert", Rect: image.Rect(0, 0, 1600, 2560)},
	}
	osStub := &dynamicMonitorStubOS{monitors: dualMonitors}

	_, err := cfg.AddImageQuery("All", "https://example.test/search", true)
	require.NoError(t, err)
	qUW, err := cfg.AddImageQuery("UW", "https://example.test/uw", true)
	require.NoError(t, err)
	require.NoError(t, cfg.SetQueryTargetMonitors(qUW, []string{"mon-uw"}))
	qVert, err := cfg.AddImageQuery("Vert", "https://example.test/vert", true)
	require.NoError(t, err)
	require.NoError(t, cfg.SetQueryTargetMonitors(qVert, []string{"mon-vert"}))

	recProv := &resolutionRecordingProvider{
		id:           "RecProv",
		providerType: provider.TypeCommunity,
	}

	wp := &Plugin{
		ctx:              context.Background(),
		cfg:              cfg,
		os:               osStub,
		store:            NewImageStore(),
		jobSubmitter:     &noopJobSubmitter{},
		queryPages:       make(map[string]*util.SafeCounter),
		queryContexts:    make(map[string]context.Context),
		queryCancelFuncs: make(map[string]context.CancelFunc),
	}

	var srcMu sync.Mutex
	activeSources := make(map[string]bool)
	totalQueued := util.NewSafeInt()

	for _, q := range cfg.GetImageQueries() {
		wp.fetchFromProvider(context.Background(), q, recProv, false, &srcMu, activeSources, totalQueued, nil)
	}

	require.Len(t, recProv.lastFetchedURLs, 3)
	assert.Contains(t, recProv.lastFetchedURLs, "https://example.test/search?min=1600x1440",
		"All-Displays query on 3440x1440 + 1600x2560 must request component-wise floor 1600x1440")
	assert.Contains(t, recProv.lastFetchedURLs, "https://example.test/uw?min=3440x1440",
		"Display-1 pinned query must request exact 3440x1440 floor")
	assert.Contains(t, recProv.lastFetchedURLs, "https://example.test/vert?min=1600x2560",
		"Display-2 pinned query must request exact 1600x2560 floor")
}

// TestNeverUpscale_StoreSyncInvalidatesStaleUpscaledDerivatives verifies that cached
// upscaled derivatives from older builds (like KMS317 1600x1072 -> 3440x1440) are automatically
// invalidated during Store.Sync so users self-heal on startup without wiping their whole cache.
func TestNeverUpscale_StoreSyncInvalidatesStaleUpscaledDerivatives(t *testing.T) {
	tmpDir := t.TempDir()
	fm := NewFileManager(tmpDir)
	require.NoError(t, fm.EnsureDirs())

	store := NewImageStore()
	store.SetAsyncSave(false)
	store.SetFileManager(fm, filepath.Join(tmpDir, "cache.json"))

	id := "StatensMuseumForKunst_KMS317"
	masterPath, err := fm.GetMasterPath(id, ".jpg")
	require.NoError(t, err)
	require.NoError(t, imaging.Save(imaging.New(1600, 1072, color.NRGBA{R: 90, G: 90, B: 60, A: 255}), masterPath))

	derivPath, err := fm.GetDerivativePath(id, ".jpg", filepath.Join(FittedRootDir, QualityDir, FaceCropDir, "3440x1440"))
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(derivPath), 0755))
	require.NoError(t, imaging.Save(imaging.New(3440, 1440, color.NRGBA{R: 90, G: 90, B: 60, A: 255}), derivPath))

	flags := map[string]bool{"SmartFit": true, "FitQuality": true, "FaceCrop": true}
	store.Add(provider.Image{
		ID:              id,
		Provider:        "StatensMuseumForKunst",
		SourceQueryID:   "q1",
		Width:           1600,
		Height:          1072,
		FilePath:        derivPath,
		DerivativePaths: map[string]string{"3440x1440": derivPath, "primary": derivPath},
		ProcessingFlags: flags,
	})
	require.Equal(t, 1, store.GetBucketSize("3440x1440"))

	store.Sync(100, flags, map[string]bool{"q1": true})
	require.True(t, store.WaitTimeout(5*time.Second))

	assert.Equal(t, 0, store.GetBucketSize("3440x1440"), "Store.Sync must evict upscaled 3440x1440 derivative for 1600x1072 master")
}

type withResolutionSpyProvider struct {
	resolutionRecordingProvider
	withResolutionCalls atomic.Int32
}

func (s *withResolutionSpyProvider) WithResolution(apiURL string, width, height int) string {
	s.withResolutionCalls.Add(1)
	return s.resolutionRecordingProvider.WithResolution(apiURL, width, height)
}

// TestNeverUpscale_LyingAPIMetadataCaughtByGroundTruthProbe verifies that API Width/Height
// metadata is treated strictly as an untrusted pre-download hint: if an API claims 7174x5536
// (passing Gate 0) while actually delivering a 1600x1072 JPEG (e.g., restricted IIIF or CDN
// fallback), probeDimensions overwrites Width/Height with on-disk ground truth, rejects the
// image across 3440x1440 + 1600x2560, and DeepDeletes the downloaded master from disk.
func TestNeverUpscale_LyingAPIMetadataCaughtByGroundTruthProbe(t *testing.T) {
	smallJPEG := makeTestJPEGBytes(t, 1600, 1072)
	var downloadHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		downloadHits.Add(1)
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write(smallJPEG)
	}))
	defer srv.Close()

	ResetConfig()
	cfg := GetConfig(NewMockPreferences())
	cfg.SetSmartFit(true)
	cfg.SetSmartFitMode(SmartFitNormal)
	cfg.SetVirtualFramingMode(FramingBalanced)

	tmpDir := t.TempDir()
	fm := NewFileManager(tmpDir)
	require.NoError(t, fm.EnsureDirs())

	dualMonitors := []Monitor{
		{ID: 0, Name: "Ultrawide", DevicePath: "mon-uw", Rect: image.Rect(0, 0, 3440, 1440), Primary: true},
		{ID: 1, Name: "Portrait", DevicePath: "mon-vert", Rect: image.Rect(0, 0, 1600, 2560)},
	}
	osStub := &dynamicMonitorStubOS{monitors: dualMonitors}
	wp := &Plugin{
		ctx:          context.Background(),
		cfg:          cfg,
		fm:           fm,
		os:           osStub,
		httpClient:   srv.Client(),
		store:        NewImageStore(),
		imgProcessor: NewVirtualFramer(NewSmartImageProcessor(osStub, cfg, nil), cfg),
	}

	resImg, err := wp.ProcessImageJob(context.Background(), DownloadJob{
		Ctx: context.Background(),
		Image: provider.Image{
			ID:       "ArtInstituteChicago_lying_meta",
			Provider: "ArtInstituteChicago",
			Path:     srv.URL + "/restricted_iiif.jpg",
			Width:    7174, // API metadata claims 7174x5536
			Height:   5536,
		},
	})
	require.Error(t, err, "On-disk 1600x1072 file must be rejected despite 7174x5536 API hint")
	assert.Equal(t, int32(1), downloadHits.Load(), "Gate 0 allows download based on optimistic hint, then Step 2.5 catches actual header")
	assert.Equal(t, 1600, resImg.Width, "Ground-truth header width must overwrite untrusted API hint")
	assert.Equal(t, 1072, resImg.Height, "Ground-truth header height must overwrite untrusted API hint")
	assert.True(t, resImg.ProcessingFlags["incompatible:3440x1440"])
	assert.True(t, resImg.ProcessingFlags["incompatible:1600x2560"])

	masterPath, pathErr := fm.GetMasterPath("ArtInstituteChicago_lying_meta", ".jpg")
	require.NoError(t, pathErr)
	_, statErr := os.Stat(masterPath)
	assert.True(t, os.IsNotExist(statErr), "Rejected undersized master must be DeepDeleted from disk")
}

// TestNeverUpscale_EnsureMasterNeverCallsWithResolutionOnDownloadURL verifies that
// ResolutionAwareProvider.WithResolution is strictly a search-query filter hint (fetch_logic.go)
// and is NEVER called on Master image download URLs inside ensureMaster.
func TestNeverUpscale_EnsureMasterNeverCallsWithResolutionOnDownloadURL(t *testing.T) {
	validJPEG := makeTestJPEGBytes(t, 800, 600)
	var requestedURI string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestedURI = r.URL.RequestURI()
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write(validJPEG)
	}))
	defer srv.Close()

	ResetConfig()
	cfg := GetConfig(NewMockPreferences())
	cfg.SetSmartFit(true)
	cfg.SetSmartFitMode(SmartFitNormal)

	tmpDir := t.TempDir()
	fm := NewFileManager(tmpDir)
	require.NoError(t, fm.EnsureDirs())

	laptopMonitor := []Monitor{
		{ID: 0, Name: "SmallScreen", DevicePath: "mon-small", Rect: image.Rect(0, 0, 640, 480), Primary: true},
	}
	osStub := &dynamicMonitorStubOS{monitors: laptopMonitor}
	spyProv := &withResolutionSpyProvider{
		resolutionRecordingProvider: resolutionRecordingProvider{
			id:           "SearchProv",
			providerType: provider.TypeCommunity,
		},
	}

	wp := &Plugin{
		ctx:          context.Background(),
		cfg:          cfg,
		fm:           fm,
		os:           osStub,
		httpClient:   srv.Client(),
		store:        NewImageStore(),
		imgProcessor: NewVirtualFramer(NewSmartImageProcessor(osStub, cfg, nil), cfg),
	}

	_, err := wp.ProcessImageJob(context.Background(), DownloadJob{
		Ctx:      context.Background(),
		Provider: spyProv,
		Image: provider.Image{
			ID:       "SearchProv_asset1",
			Provider: "SearchProv",
			Path:     srv.URL + "/master.jpg",
			Width:    800,
			Height:   600,
		},
	})
	require.NoError(t, err)
	assert.Equal(t, int32(0), spyProv.withResolutionCalls.Load(), "ensureMaster must never call WithResolution on master download URLs")
	assert.Equal(t, "/master.jpg", requestedURI, "Master download URL must remain completely untouched")
}

package wallpaper

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"log"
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
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type countingEnrichProvider struct {
	MockImageProvider
	id          string
	provType    provider.ProviderType
	enrichCalls atomic.Int32
	enrichFn    func(ctx context.Context, img provider.Image) (provider.Image, error)
}

func (p *countingEnrichProvider) ID() string                  { return p.id }
func (p *countingEnrichProvider) Name() string                { return p.id }
func (p *countingEnrichProvider) Type() provider.ProviderType { return p.provType }
func (p *countingEnrichProvider) EnrichImage(ctx context.Context, img provider.Image) (provider.Image, error) {
	p.enrichCalls.Add(1)
	if p.enrichFn != nil {
		return p.enrichFn(ctx, img)
	}
	return img, nil
}

func newTombstoneDedupTestEnv(t *testing.T, client *http.Client) (*Plugin, *Config, *ImageStore, *FileManager) {
	t.Helper()
	ResetConfig()
	cfg := GetConfig(NewMockPreferences())
	cfg.SetSmartFit(true)
	cfg.SetSmartFitMode(SmartFitNormal)
	cfg.SetVirtualFramingMode(FramingBalanced)

	tmpDir := t.TempDir()
	fm := NewFileManager(tmpDir)
	require.NoError(t, fm.EnsureDirs())

	store := NewImageStore()
	store.SetAsyncSave(false)
	store.SetFileManager(fm, filepath.Join(tmpDir, "cache.json"))

	mockOS := new(MockOS)
	// 1/5 scale of Karl's 3440x1440 ultrawide + 1600x2560 portrait monitors
	monitors := []Monitor{
		{ID: 0, Name: "Ultrawide", Rect: image.Rect(0, 0, 688, 288), Primary: true},
		{ID: 1, Name: "Portrait", Rect: image.Rect(688, 0, 1008, 512)},
	}
	mockOS.On("GetMonitors").Return(monitors, nil)
	mockOS.On("GetDesktopDimension").Return(688, 288, nil).Maybe()

	baseProc := NewSmartImageProcessor(mockOS, cfg, nil)
	framer := NewVirtualFramer(baseProc, cfg)
	wp := &Plugin{
		cfg:          cfg,
		os:           mockOS,
		fm:           fm,
		store:        store,
		httpClient:   client,
		imgProcessor: framer,
		Monitors:     make(map[int]*MonitorController),
	}
	wp.wireStoreCompatibilityCheck(store)
	return wp, cfg, store, fm
}

// TestTombstoneDedup_QueuedSecondJobSkipsEnrichAndDownload reproduces the overnight museum scenario:
// Fetch Cycle #1 and Fetch Cycle #2 (Apply Changes) both enqueue an unprobed 0x0 museum artwork
// before Cycle #1's job has run. Once Job #1 probes 565x450 (< 688x288 and < 320x512) and commits
// the 0-file tombstone to Store, Job #2 must reject at Gate 0 with ZERO extra EnrichImage or
// master HTTP downloads (protecting museum rate-limit budgets) and ZERO pointless DeepDelete walks.
func TestTombstoneDedup_QueuedSecondJobSkipsEnrichAndDownload(t *testing.T) {
	undersized := createNoisyImage(565, 450)
	var downloadCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		downloadCalls.Add(1)
		w.Header().Set("Content-Type", "image/jpeg")
		_ = imaging.Encode(w, undersized, imaging.JPEG)
	}))
	defer srv.Close()

	wp, _, store, fm := newTombstoneDedupTestEnv(t, srv.Client())
	aic := &countingEnrichProvider{id: "ArtInstituteChicago", provType: provider.TypeMuseum}

	rawCatalogImg := provider.Image{
		ID:            "ArtInstituteChicago_6762",
		Provider:      "ArtInstituteChicago",
		SourceQueryID: "q_aic",
		Path:          srv.URL + "/6762.jpg",
		Width:         0, // AIC catalog omits pixel dimensions prior to probing
		Height:        0,
	}

	// Job #1 (from startup fetch): enriches, downloads once, probes 565x450, rejects & cleans up master
	res1, err1 := wp.ProcessImageJob(context.Background(), DownloadJob{
		Ctx:      context.Background(),
		Image:    rawCatalogImg,
		Provider: aic,
	})
	require.Error(t, err1)
	assert.Contains(t, err1.Error(), "incompatible image skipped")
	assert.Equal(t, int32(1), aic.enrichCalls.Load())
	assert.Equal(t, int32(1), downloadCalls.Load())
	require.True(t, store.Add(res1))
	require.True(t, fm.WaitTimeout(2*time.Second))

	// Capture standard log output during Job #2 to verify pre-download Gate 0 rejection
	// does NOT run a redundant DeepDelete walk on an uncached master.
	var logBuf bytes.Buffer
	origOut := log.Writer()
	log.SetOutput(&logBuf)
	t.Cleanup(func() { log.SetOutput(origOut) })

	// Job #2 (already queued by overlapping Apply Changes fetch with stale 0x0 Image snapshot)
	res2, err2 := wp.ProcessImageJob(context.Background(), DownloadJob{
		Ctx:      context.Background(),
		Image:    rawCatalogImg,
		Provider: aic,
	})
	log.SetOutput(origOut)

	require.Error(t, err2)
	assert.Contains(t, err2.Error(), "incompatible image skipped")
	assert.Equal(t, int32(1), aic.enrichCalls.Load(), "Second queued job must skip EnrichImage when Store already holds probed tombstone")
	assert.Equal(t, int32(1), downloadCalls.Load(), "Second queued job must skip HTTP download when Store already holds probed dimensions")
	assert.NotContains(t, logBuf.String(), "[DeepDelete] Requested for ID: ArtInstituteChicago_6762",
		"Pre-download Gate 0 rejection with no cached master must not walk fitted/ via DeepDelete")

	// Simulate stateManagerLoop receiving res2 and calling store.replace(res2): tombstone must remain intact!
	store.replace(res2)
	got, ok := store.GetByID("ArtInstituteChicago_6762")
	require.True(t, ok)
	assert.Equal(t, 565, got.Width)
	assert.Equal(t, 450, got.Height)
	assert.True(t, got.ProcessingFlags["incompatible:688x288"])
	assert.True(t, got.ProcessingFlags["incompatible:320x512"])
	assert.Equal(t, 0, store.UsableCount())
	assert.True(t, wp.allMonitorDerivativesExist(got))
}

// TestTombstoneDedup_ConcurrentSameIDZeroGapSkipsSecondDownload tests the sub-millisecond race where
// multiple workers pick up duplicate jobs for the same unprobed 0x0 ID simultaneously: Worker B wakes
// up from per-ID serialization BEFORE stateManagerLoop has written Worker A's tombstone into Store.
func TestTombstoneDedup_ConcurrentSameIDZeroGapSkipsSecondDownload(t *testing.T) {
	undersized := createNoisyImage(565, 450)
	var downloadCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		downloadCalls.Add(1)
		time.Sleep(40 * time.Millisecond) // Hold Worker 1 long enough for Workers 2..4 to queue on the per-ID slot
		w.Header().Set("Content-Type", "image/jpeg")
		_ = imaging.Encode(w, undersized, imaging.JPEG)
	}))
	defer srv.Close()

	wp, _, store, _ := newTombstoneDedupTestEnv(t, srv.Client())
	smk := &countingEnrichProvider{id: "StatensMuseumForKunst", provType: provider.TypeMuseum}

	rawImg := provider.Image{
		ID:            "StatensMuseumForKunst_KMS3329",
		Provider:      "StatensMuseumForKunst",
		SourceQueryID: "q_smk",
		Path:          srv.URL + "/kms3329.jpg",
	}

	// Intentionally do NOT write results to `store` until after ALL 4 workers return,
	// reproducing the exact window before stateManagerLoop drains Pipeline.resultChan.
	const workers = 4
	var wg sync.WaitGroup
	errs := make([]error, workers)
	results := make([]provider.Image, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx], errs[idx] = wp.ProcessImageJob(context.Background(), DownloadJob{
				Ctx:      context.Background(),
				Image:    rawImg,
				Provider: smk,
			})
		}(i)
	}
	wg.Wait()

	for i := 0; i < workers; i++ {
		require.Error(t, errs[i])
		assert.Contains(t, errs[i].Error(), "incompatible image skipped")
		assert.Equal(t, 565, results[i].Width)
		assert.Equal(t, 450, results[i].Height)
	}
	assert.Equal(t, int32(1), smk.enrichCalls.Load(), "Concurrent duplicate jobs must call EnrichImage only once")
	assert.Equal(t, int32(1), downloadCalls.Load(), "Concurrent duplicate jobs must download the undersized master only once")
	assert.Equal(t, 0, wp.inFlightSlotCount(), "Per-ID in-flight tracking map must self-clean to 0 entries once workers finish")
	assert.Equal(t, 0, store.Count())
}

// TestTombstoneDedup_SettingsLoosenedInApplyChangesDoesNotPoisonEligibleArtwork verifies that
// if Job #1 stamped incompatible:* under strict settings (e.g. FramingOff) and landed in Store
// right after Apply Changes enabled FramingBalanced, Job #2 strips the stale incompatible:* tags,
// re-evaluates the probed dimensions against live config, and frames eligible paintings while
// still rejecting truly undersized Never-Upscale failures without re-downloading.
func TestTombstoneDedup_SettingsLoosenedInApplyChangesDoesNotPoisonEligibleArtwork(t *testing.T) {
	// 800x640 (5:4) fits 688x288 when FramingBalanced is enabled, but fails Quality SmartFit when FramingOff.
	painting5x4 := createNoisyImage(800, 640)
	undersized := createNoisyImage(565, 450)

	var paintingDownloads, undersizedDownloads atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		if r.URL.Path == "/5x4.jpg" {
			paintingDownloads.Add(1)
			_ = imaging.Encode(w, painting5x4, imaging.JPEG)
			return
		}
		undersizedDownloads.Add(1)
		_ = imaging.Encode(w, undersized, imaging.JPEG)
	}))
	defer srv.Close()

	wp, cfg, store, _ := newTombstoneDedupTestEnv(t, srv.Client())
	cfg.SetVirtualFramingMode(FramingOff)
	cma := &countingEnrichProvider{id: "ClevelandMuseum", provType: provider.TypeMuseum}

	raw5x4 := provider.Image{
		ID:            "ClevelandMuseum_5x4",
		Provider:      "ClevelandMuseum",
		SourceQueryID: "q_cma",
		Path:          srv.URL + "/5x4.jpg",
	}
	rawSmall := provider.Image{
		ID:            "ClevelandMuseum_small",
		Provider:      "ClevelandMuseum",
		SourceQueryID: "q_cma",
		Path:          srv.URL + "/small.jpg",
	}

	// 1. Under FramingOff, BOTH paintings fail all monitors and write tombstones to Store.
	tomb5x4, err := wp.ProcessImageJob(context.Background(), DownloadJob{Ctx: context.Background(), Image: raw5x4, Provider: cma})
	require.Error(t, err)
	require.True(t, store.Add(tomb5x4))

	tombSmall, err := wp.ProcessImageJob(context.Background(), DownloadJob{Ctx: context.Background(), Image: rawSmall, Provider: cma})
	require.Error(t, err)
	require.True(t, store.Add(tombSmall))

	require.Equal(t, int32(1), paintingDownloads.Load())
	require.Equal(t, int32(1), undersizedDownloads.Load())

	// 2. User enables VirtualFraming = FramingBalanced (simulating tomb5x4 landing in Store after Sync).
	cfg.SetVirtualFramingMode(FramingBalanced)

	// 2a. Queued Job #2 for 800x640 MUST NOT be poisoned by the stale FramingOff incompatible:* tag!
	resFramed, err := wp.ProcessImageJob(context.Background(), DownloadJob{Ctx: context.Background(), Image: raw5x4, Provider: cma})
	require.NoError(t, err, "Loosening VirtualFraming must allow queued 5:4 painting to be downloaded and framed")
	assert.Contains(t, resFramed.DerivativePaths, "688x288")
	assert.True(t, resFramed.ProcessingFlags["VirtualFramed:688x288"])
	assert.Equal(t, int32(2), paintingDownloads.Load())

	// 2b. Queued Job #2 for 565x450 STILL violates Never-Upscale (565 < 688), so Gate 0 rejects it
	// using the cached 565x450 dimensions with ZERO extra network downloads!
	resSmall2, err := wp.ProcessImageJob(context.Background(), DownloadJob{Ctx: context.Background(), Image: rawSmall, Provider: cma})
	require.Error(t, err)
	assert.Equal(t, int32(1), undersizedDownloads.Load(), "Truly undersized tombstone must still skip re-download after Framing change")
	assert.True(t, resSmall2.ProcessingFlags["FrameBalanced"], "Re-evaluated tombstone must be re-stamped with current processing flags")
}

// TestTombstoneDedup_ClearCacheAllowsReprobeOfUpdatedImage ensures no stale dimensions survive
// after Store.Wipe() (ClearCache) once in-flight workers have completed.
func TestTombstoneDedup_ClearCacheAllowsReprobeOfUpdatedImage(t *testing.T) {
	var serveHiRes atomic.Bool
	var downloads atomic.Int32
	small := createNoisyImage(400, 300)
	large := createNoisyImage(800, 640)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		downloads.Add(1)
		w.Header().Set("Content-Type", "image/jpeg")
		if serveHiRes.Load() {
			_ = imaging.Encode(w, large, imaging.JPEG)
			return
		}
		_ = imaging.Encode(w, small, imaging.JPEG)
	}))
	defer srv.Close()

	wp, _, store, _ := newTombstoneDedupTestEnv(t, srv.Client())
	raw := provider.Image{
		ID:            "LocalFolder_photo_1",
		Provider:      "LocalFolder",
		SourceQueryID: "q_local",
		Path:          srv.URL + "/photo_1.jpg",
	}

	res1, err := wp.ProcessImageJob(context.Background(), DownloadJob{Ctx: context.Background(), Image: raw})
	require.Error(t, err)
	store.Add(res1)
	assert.Equal(t, int32(1), downloads.Load())

	// User replaces photo_1.jpg with high-res version and clears cache
	store.Wipe()
	serveHiRes.Store(true)

	res2, err := wp.ProcessImageJob(context.Background(), DownloadJob{Ctx: context.Background(), Image: raw})
	require.NoError(t, err, "After Store.Wipe(), ProcessImageJob must re-probe fresh file dimensions")
	assert.Equal(t, 800, res2.Width)
	assert.Equal(t, 640, res2.Height)
	assert.Equal(t, int32(2), downloads.Load())
}

// TestTombstoneDedup_EndToEndPipelineRaceStress stresses real Pipeline workers, stateManagerLoop,
// ImageStore, and concurrent O(1) Store readers under `go test -race` to prove zero deadlocks,
// zero data races, preserved user Tuning, and <= 1 download per unique ID across overlapping batches.
func TestTombstoneDedup_EndToEndPipelineRaceStress(t *testing.T) {
	validWide := createNoisyImage(720, 320) // >= 688x288, wide landscape passes Quality SmartFit
	tooSmall := createNoisyImage(500, 400)  // < 688x288 and < 320x512 -> 0-monitor tombstone

	var downloadCounts sync.Map // path -> *atomic.Int32
	countFor := func(p string) *atomic.Int32 {
		v, _ := downloadCounts.LoadOrStore(p, &atomic.Int32{})
		return v.(*atomic.Int32)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		countFor(r.URL.Path).Add(1)
		w.Header().Set("Content-Type", "image/jpeg")
		if filepath.Ext(r.URL.Path) == ".jpg" && len(r.URL.Path) > 6 && r.URL.Path[:7] == "/valid_" {
			_ = imaging.Encode(w, validWide, imaging.JPEG)
			return
		}
		_ = imaging.Encode(w, tooSmall, imaging.JPEG)
	}))
	defer srv.Close()

	wp, cfg, store, fm := newTombstoneDedupTestEnv(t, srv.Client())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Pre-populate one valid image in Store with user Tuning to verify overlapping jobs never clobber Tuning
	tunedID := "ArtInstituteChicago_valid_0"
	store.Add(provider.Image{
		ID:            tunedID,
		Provider:      "ArtInstituteChicago",
		SourceQueryID: "q_aic",
		Tuning: map[string]provider.TuningOptions{
			"688x288": {Anchor: provider.AnchorTopCenter},
		},
	})

	var completedJobs atomic.Int32
	trackedProcessor := func(jctx context.Context, job DownloadJob) (provider.Image, error) {
		res, err := wp.ProcessImageJob(jctx, job)
		completedJobs.Add(1)
		return res, err
	}

	pipeline := NewPipeline(ctx, cfg, store, trackedProcessor, nil, nil)
	pipeline.Start(4)

	// Concurrent reader goroutine hammering Store read paths (simulating live Next/Prev rotation + tray reads)
	stopReaders := make(chan struct{})
	var readerWg sync.WaitGroup
	for r := 0; r < 3; r++ {
		readerWg.Add(1)
		go func() {
			defer readerWg.Done()
			for {
				select {
				case <-stopReaders:
					return
				default:
					_ = store.UsableCount()
					_ = store.GetIDsForResolution("688x288")
					_, _ = store.GetByID(tunedID)
					_, _ = store.GetByID("ArtInstituteChicago_small_0")
				}
			}
		}()
	}

	aic := &countingEnrichProvider{id: "ArtInstituteChicago", provType: provider.TypeMuseum}

	// Submit 3 overlapping waves of the same 4 valid + 6 undersized artworks (30 total jobs)
	for wave := 0; wave < 3; wave++ {
		for i := 0; i < 4; i++ {
			id := fmt.Sprintf("ArtInstituteChicago_valid_%d", i)
			require.True(t, pipeline.Submit(ctx, DownloadJob{
				Ctx:      ctx,
				Provider: aic,
				Image: provider.Image{
					ID:            id,
					Provider:      "ArtInstituteChicago",
					SourceQueryID: "q_aic",
					Path:          fmt.Sprintf("%s/valid_%d.jpg", srv.URL, i),
				},
			}))
		}
		for i := 0; i < 6; i++ {
			id := fmt.Sprintf("ArtInstituteChicago_small_%d", i)
			require.True(t, pipeline.Submit(ctx, DownloadJob{
				Ctx:      ctx,
				Provider: aic,
				Image: provider.Image{
					ID:            id,
					Provider:      "ArtInstituteChicago",
					SourceQueryID: "q_aic",
					Path:          fmt.Sprintf("%s/small_%d.jpg", srv.URL, i),
				},
			}))
		}
		time.Sleep(15 * time.Millisecond)
	}

	// Wait for all 30 jobs across all 3 waves to finish executing and land in Store
	const totalSubmitted = 3 * (4 + 6)
	require.Eventually(t, func() bool {
		return completedJobs.Load() == totalSubmitted &&
			store.UsableCount() == 4 &&
			store.Count() == 10 &&
			wp.inFlightSlotCount() == 0
	}, 10*time.Second, 25*time.Millisecond)

	close(stopReaders)
	readerWg.Wait()
	pipeline.Stop()
	// Allow stateManagerLoop to finish its final synchronous cache.json write after resultChan closes
	time.Sleep(50 * time.Millisecond)
	store.Close()
	require.True(t, fm.WaitTimeout(3*time.Second))

	for i := 0; i < 4; i++ {
		p := fmt.Sprintf("/valid_%d.jpg", i)
		assert.Equal(t, int32(1), countFor(p).Load(), "Valid artwork %s must be downloaded only once across 3 overlapping waves", p)
	}
	for i := 0; i < 6; i++ {
		p := fmt.Sprintf("/small_%d.jpg", i)
		assert.Equal(t, int32(1), countFor(p).Load(), "Undersized museum artwork %s must be downloaded only once across 3 overlapping waves", p)
	}

	gotTuned, ok := store.GetByID(tunedID)
	require.True(t, ok)
	assert.Equal(t, provider.AnchorTopCenter, gotTuned.GetTuning("688x288").Anchor, "User Tuning must survive overlapping pipeline waves")
	assert.Contains(t, gotTuned.DerivativePaths, "688x288")
}

// TestDeepDeleteBatch_SilencesMissingPathNoise verifies that disappearing .spice_tmp files
// (os.ErrNotExist during filepath.Walk) do not emit scary "Error accessing path" log lines.
func TestDeepDeleteBatch_SilencesMissingPathNoise(t *testing.T) {
	var logBuf bytes.Buffer
	origOut := log.Writer()
	log.SetOutput(&logBuf)
	t.Cleanup(func() { log.SetOutput(origOut) })

	// Walk error handler helper: os.ErrNotExist must be silent, real errors must log.
	logDeepDeleteWalkError("C:\\fitted\\Pexels_1.jpeg.123.spice_tmp", os.ErrNotExist)
	assert.Empty(t, logBuf.String(), "Disappearing .spice_tmp (os.ErrNotExist) during walk must not emit error noise")

	logDeepDeleteWalkError("C:\\fitted\\locked_dir", os.ErrPermission)
	assert.Contains(t, logBuf.String(), "DeepDeleteBatch: Error accessing path", "Real permission/IO errors must still be logged")

	// Cover DeepDeleteBatch edge branches: empty slice no-op, missing rootDir, and closing abort
	tmpDir := t.TempDir()
	fm := NewFileManager(tmpDir)
	require.NoError(t, fm.DeepDeleteBatch(nil))

	missingFM := NewFileManager(filepath.Join(tmpDir, "nonexistent_root"))
	require.NoError(t, missingFM.DeepDeleteBatch([]string{"art_1"}))

	closingMaster := filepath.Join(tmpDir, "art_closing.jpg")
	require.NoError(t, os.WriteFile(closingMaster, []byte("keep"), 0644))
	fm.Close()
	require.NoError(t, fm.DeepDeleteBatch([]string{"art_closing"}))
	assert.FileExists(t, closingMaster, "DeepDeleteBatch must abort deletions once FileManager is closing")

	// Also cover refreshJobMetadataFromStore edge branches (lying API dims overwritten by in-flight ground truth,
	// pre-existing incompatible flags on job.Image, and nil cfg guard in cachedRejectionTagsStillValid).
	wpNilCfg := &Plugin{}
	assert.False(t, wpNilCfg.cachedRejectionTagsStillValid(provider.Image{ID: "x"}))

	wp, cfg, store, _ := newTombstoneDedupTestEnv(t, http.DefaultClient)
	cfg.SetVirtualFramingMode(FramingOff)
	store.Add(provider.Image{
		ID:       "Museum_stale",
		Provider: "ClevelandMuseum",
		Width:    800,
		Height:   640,
		ProcessingFlags: map[string]bool{
			"incompatible:688x288": true,
		},
	})
	cfg.SetVirtualFramingMode(FramingBalanced)

	jobImg := provider.Image{
		ID:       "Museum_stale",
		Provider: "ClevelandMuseum",
		Width:    1200, // Lying API hint differing from in-flight ground truth (900x700)
		Height:   900,
		ProcessingFlags: map[string]bool{
			"incompatible:999x999": true,
		},
	}
	wp.refreshJobMetadataFromStore(&jobImg, probedDims{width: 900, height: 700})
	assert.Equal(t, 900, jobImg.Width)
	assert.Equal(t, 700, jobImg.Height)
	assert.False(t, jobImg.ProcessingFlags["incompatible:688x288"], "Stale store rejection tag must be cleared")
	assert.False(t, jobImg.ProcessingFlags["incompatible:999x999"], "In-flight ground-truth dimension mismatch must clear stale rejection tags")

	// Cover recentProbedDims bounded eviction and empty/zero no-op guard
	wp.inFlightMu.Lock()
	wp.recordRecentProbedDimsLocked("", 100, 100, 2)
	wp.recordRecentProbedDimsLocked("a", 100, 100, 2)
	wp.recordRecentProbedDimsLocked("b", 200, 200, 2)
	wp.recordRecentProbedDimsLocked("b", 210, 210, 2) // in-place update at cap must not wipe sibling
	assert.Len(t, wp.recentProbedDims, 2)
	wp.recordRecentProbedDimsLocked("c", 300, 300, 2) // new key above cap resets bounded map
	assert.Len(t, wp.recentProbedDims, 1)
	assert.Equal(t, probedDims{width: 300, height: 300}, wp.recentProbedDims["c"])
	wp.inFlightMu.Unlock()
}

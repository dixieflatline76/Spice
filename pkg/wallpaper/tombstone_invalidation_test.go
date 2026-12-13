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
	"testing"
	"time"

	"github.com/disintegration/imaging"
	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTombstone_EvictedWhenVirtualFramingEnabledAndMetThumbnailIgnored(t *testing.T) {
	// Serve a synthetic 5:4 painting (800x640 on 1/5 scale monitors: 688x288 ultrawide + 320x512 portrait:
	// 800>=688 && 640>=288 passes Never-Upscale on 688x288, with 47.7% crop loss > 45% Quality!).
	masterImg := createNoisyImage(800, 640)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		_ = imaging.Encode(w, masterImg, imaging.JPEG)
	}))
	defer srv.Close()

	ResetConfig()
	cfg := GetConfig(NewMockPreferences())
	cfg.SetSmartFit(true)
	cfg.SetSmartFitMode(SmartFitNormal)
	cfg.SetVirtualFramingMode(FramingOff)

	tmpDir := t.TempDir()
	fm := NewFileManager(tmpDir)
	require.NoError(t, fm.EnsureDirs())

	store := NewImageStore()
	store.SetAsyncSave(false)
	store.SetFileManager(fm, filepath.Join(tmpDir, "cache.json"))

	mockOS := new(MockOS)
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
		httpClient:   srv.Client(),
		imgProcessor: framer,
		Monitors:     make(map[int]*MonitorController),
	}

	// Simulate MetMuseum returning a 4:3 painting with DerivativePaths["thumbnail"] pre-populated
	oxbow := provider.Image{
		ID:            "MetMuseum_10159",
		Provider:      "MetMuseum",
		SourceQueryID: "q_met",
		Path:          srv.URL + "/fur_traders.jpg",
		Width:         800,
		Height:        640,
		DerivativePaths: map[string]string{
			"thumbnail": srv.URL + "/fur_traders_thumb.jpg",
		},
	}

	// 1. With FramingOff + Quality (45%), 5:4 (47.7% loss) fails 688x288 and fails 320x512 (opposite orientation)
	resImg, err := wp.ProcessImageJob(context.Background(), DownloadJob{
		Ctx:   context.Background(),
		Image: oxbow,
	})
	require.Error(t, err)
	require.True(t, store.Add(resImg))

	assert.Equal(t, 0, store.UsableCount(), "Met thumbnail URL must not make a 0-monitor tombstone count as a usable wallpaper")
	assert.True(t, wp.allMonitorDerivativesExist(resImg), "Tombstone should suppress redundant re-downloads while settings remain unchanged")

	// 2. Sync with UNCHANGED settings (FramingOff): tombstone MUST be kept to avoid re-downloading
	store.Sync(100, cfg.BuildProcessingFlags(), map[string]bool{"q_met": true})
	require.True(t, store.WaitTimeout(5*time.Second))
	_, stillThere := store.GetByID("MetMuseum_10159")
	assert.True(t, stillThere, "Tombstone must be retained when processing flags have not changed")

	// 3. User enables Virtual Framing (Balanced) and clicks Apply -> Sync MUST purge the stale tombstone!
	cfg.SetVirtualFramingMode(FramingBalanced)
	store.Sync(100, cfg.BuildProcessingFlags(), map[string]bool{"q_met": true})
	require.True(t, store.WaitTimeout(5*time.Second))

	_, poisoned := store.GetByID("MetMuseum_10159")
	require.False(t, poisoned, "Stale FramingOff tombstone MUST be evicted when Virtual Framing is enabled")

	// 4. Subsequent fetch re-processes The Oxbow and frames it onto 688x288!
	framedRes, err := wp.ProcessImageJob(context.Background(), DownloadJob{
		Ctx:   context.Background(),
		Image: oxbow,
	})
	require.NoError(t, err)
	assert.Contains(t, framedRes.DerivativePaths, "688x288")
	assert.True(t, framedRes.ProcessingFlags["VirtualFramed:688x288"])
}

func TestTombstone_LegacyUnstampedAndTuningOverrideChangesPurgeTombstones(t *testing.T) {
	ResetConfig()
	cfg := GetConfig(NewMockPreferences())
	cfg.SetSmartFit(true)
	cfg.SetSmartFitMode(SmartFitNormal)
	cfg.SetVirtualFramingMode(FramingOff)

	tmpDir := t.TempDir()
	fm := NewFileManager(tmpDir)
	require.NoError(t, fm.EnsureDirs())

	store := NewImageStore()
	store.SetAsyncSave(false)
	store.SetFileManager(fm, filepath.Join(tmpDir, "cache.json"))

	// 1. Legacy unstamped tombstone (identical to pre-fix image_cache_map.json entries)
	store.Add(provider.Image{
		ID:            "StatensMuseumForKunst_KMS4087",
		Provider:      "StatensMuseumForKunst",
		SourceQueryID: "q_smk",
		Width:         7911,
		Height:        6370,
		ProcessingFlags: map[string]bool{
			"incompatible:3440x1440": true,
			"incompatible:1600x2560": true,
		},
	})

	// 2. Properly stamped 0.41 tombstone (4:3 canvas = 44.2% loss > 41%)
	stampedFlags := cfg.BuildProcessingFlags()
	stampedFlags["incompatible:3440x1440"] = true
	stampedFlags["incompatible:1600x2560"] = true
	store.Add(provider.Image{
		ID:              "Getty_4x3_canvas",
		Provider:        "Getty",
		SourceQueryID:   "q_getty",
		Width:           8000,
		Height:          6000,
		ProcessingFlags: stampedFlags,
	})

	active := map[string]bool{"q_smk": true, "q_getty": true}
	store.Sync(100, cfg.BuildProcessingFlags(), active)
	require.True(t, store.WaitTimeout(5*time.Second))

	_, legacyExists := store.GetByID("StatensMuseumForKunst_KMS4087")
	assert.False(t, legacyExists, "Legacy unstamped tombstone must be purged on startup Sync")

	_, stampedExists := store.GetByID("Getty_4x3_canvas")
	assert.True(t, stampedExists, "Stamped tombstone matching current 0.41 settings must remain")

	// 3. Developer loosens max_quality_crop_loss in tuning.json from 0.41 -> 0.45 and reloads tuning!
	tuningDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(tuningDir, TuningFileName), []byte(`{"max_quality_crop_loss": 0.45}`), 0644))
	cfg.ReloadTuningFromDir(tuningDir)

	store.Sync(100, cfg.BuildProcessingFlags(), active)
	require.True(t, store.WaitTimeout(5*time.Second))

	_, afterLoosen := store.GetByID("Getty_4x3_canvas")
	assert.False(t, afterLoosen, "Loosening max_quality_crop_loss via tuning.json must evict 0.41 tombstones on Sync")
}

func TestDownloader_OverlappingJobPreservesVirtualFramedFlagOnDiskReuse(t *testing.T) {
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
	monitors := []Monitor{{ID: 0, Name: "Ultrawide", Rect: image.Rect(0, 0, 688, 288), Primary: true}}
	mockOS.On("GetMonitors").Return(monitors, nil)

	baseProc := NewSmartImageProcessor(mockOS, cfg, nil)
	framer := NewVirtualFramer(baseProc, cfg)
	wp := &Plugin{
		cfg:          cfg,
		os:           mockOS,
		fm:           fm,
		store:        store,
		imgProcessor: framer,
		Monitors:     make(map[int]*MonitorController),
	}

	id := "Rijksmuseum_200109383"
	masterPath, err := fm.GetMasterPath(id, ".jpg")
	require.NoError(t, err)
	// 5:4 image (800x640 on 688x288 -> 47.7% loss > 45% -> framed!)
	require.NoError(t, imaging.Save(imaging.New(800, 640, color.NRGBA{R: 80, G: 110, B: 140, A: 255}), masterPath))

	// Job 1 generates the framed derivative and records VirtualFramed:688x288 = true in Store
	res1, err := wp.ProcessImageJob(context.Background(), DownloadJob{
		Ctx:   context.Background(),
		Image: provider.Image{ID: id, Provider: "Rijksmuseum", SourceQueryID: "q_rijks"},
	})
	require.NoError(t, err)
	require.True(t, res1.ProcessingFlags["VirtualFramed:688x288"])
	require.True(t, store.Add(res1))

	// Job 2 was queued before Job 1 finished (carrying empty ProcessingFlags) and reuses the existing file on disk
	res2, err := wp.ProcessImageJob(context.Background(), DownloadJob{
		Ctx:   context.Background(),
		Image: provider.Image{ID: id, Provider: "Rijksmuseum", SourceQueryID: "q_rijks"},
	})
	require.NoError(t, err)
	store.replace(res2)

	got, ok := store.GetByID(id)
	require.True(t, ok)
	assert.True(t, got.ProcessingFlags["VirtualFramed:688x288"],
		"Reusing an already-framed on-disk derivative must not strip VirtualFramed:<WxH>")
}

func TestStoreSync_InvalidatesStaleIncompatibleDerivativesWhilePreservingValidAndForceOn(t *testing.T) {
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
	baseProc := NewSmartImageProcessor(mockOS, cfg, nil)
	framer := NewVirtualFramer(baseProc, cfg)
	wp := &Plugin{
		cfg:          cfg,
		os:           mockOS,
		fm:           fm,
		store:        store,
		imgProcessor: framer,
		Monitors:     make(map[int]*MonitorController),
	}
	wp.wireStoreCompatibilityCheck(store)

	// Create dummy master files so Store.Sync treats all three as active cached masters
	for _, id := range []string{"Rijksmuseum_200108304", "Rijksmuseum_200472892", "Rijksmuseum_UserForceOn"} {
		mp, err := fm.GetMasterPath(id, ".jpg")
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(mp, []byte("master"), 0644))
	}

	flags := cfg.BuildProcessingFlags()

	// 1. Stale 0.97:1 White Kimono (4543x4678) previously framed onto 3440x1440 under old 0.35 rule
	store.Add(provider.Image{
		ID:              "Rijksmuseum_200108304",
		Provider:        "Rijksmuseum",
		SourceQueryID:   "q_rijks",
		Width:           4543,
		Height:          4678,
		ProcessingFlags: cloneFlags(flags),
		DerivativePaths: map[string]string{
			"3440x1440": filepath.Join(tmpDir, "fitted_3440_kimono.jpg"),
			"1600x2560": filepath.Join(tmpDir, "fitted_1600_kimono.jpg"),
		},
	})

	// 2. Valid 4:3 painting (6024x4410, shapeFit 0.572 >= 0.52) on 3440x1440 -> MUST stay cached untouched
	store.Add(provider.Image{
		ID:              "Rijksmuseum_200472892",
		Provider:        "Rijksmuseum",
		SourceQueryID:   "q_rijks",
		Width:           6024,
		Height:          4410,
		ProcessingFlags: cloneFlags(flags),
		DerivativePaths: map[string]string{
			"3440x1440": filepath.Join(tmpDir, "fitted_3440_beach.jpg"),
		},
	})

	// 3. User-overridden ForceOn 1:1 square on 3440x1440 -> MUST be respected and kept
	store.Add(provider.Image{
		ID:              "Rijksmuseum_UserForceOn",
		Provider:        "Rijksmuseum",
		SourceQueryID:   "q_rijks",
		Width:           4543,
		Height:          4678,
		ProcessingFlags: cloneFlags(flags),
		Tuning: map[string]provider.TuningOptions{
			"3440x1440": {FrameOverride: provider.FrameOverrideForceOn},
		},
		DerivativePaths: map[string]string{
			"3440x1440": filepath.Join(tmpDir, "fitted_3440_forced.jpg"),
		},
	})

	store.Sync(100, flags, map[string]bool{"q_rijks": true})
	require.True(t, store.WaitTimeout(5*time.Second))

	kimono, ok := store.GetByID("Rijksmuseum_200108304")
	require.True(t, ok)
	assert.Empty(t, kimono.DerivativePaths, "Stale 3440x1440 derivative on 0.97:1 White Kimono must be invalidated for selective healing")

	beach, ok := store.GetByID("Rijksmuseum_200472892")
	require.True(t, ok)
	assert.Contains(t, beach.DerivativePaths, "3440x1440", "Valid 4:3 ultrawide derivative must remain cached without churn")

	forced, ok := store.GetByID("Rijksmuseum_UserForceOn")
	require.True(t, ok)
	assert.Contains(t, forced.DerivativePaths, "3440x1440", "Explicit user FrameOverrideForceOn must never be invalidated by Sync")

	// 4. When Virtual Framing is Off under 0.41 Quality:
	// - Stale 0.45-era 4:3 full-bleed derivative (6024x4410, 42.8% > 41%) on 3440x1440 MUST self-invalidate on startup Sync!
	// - Stale 0-file tombstone from 0.38 Quality era (The Oxbow 4000x2733, 38.7% <= 41%) MUST self-evict!
	// - Genuinely incompatible 4:3 tombstone (3600x2700, 44.2% > 41%) MUST remain cached!
	cfg.SetVirtualFramingMode(FramingOff)
	offFlags := cfg.BuildProcessingFlags()

	// Re-stamp Rijksmuseum_200472892 (6024x4410, 42.8% loss) with offFlags as if generated under 0.45 + FramingOff
	store.Add(provider.Image{
		ID:              "Rijksmuseum_200472892",
		Provider:        "Rijksmuseum",
		SourceQueryID:   "q_rijks",
		Width:           6024,
		Height:          4410,
		ProcessingFlags: cloneFlags(offFlags),
		DerivativePaths: map[string]string{
			"3440x1440": filepath.Join(tmpDir, "fitted_3440_beach.jpg"),
		},
	})

	oxbowFlags := cloneFlags(offFlags)
	oxbowFlags["incompatible:3440x1440"] = true
	oxbowFlags["incompatible:1600x2560"] = true
	store.Add(provider.Image{
		ID:              "MetMuseum_10497_Oxbow",
		Provider:        "MetMuseum",
		SourceQueryID:   "q_rijks",
		Width:           4000,
		Height:          2733,
		ProcessingFlags: oxbowFlags,
	})

	furFlags := cloneFlags(offFlags)
	furFlags["incompatible:3440x1440"] = true
	furFlags["incompatible:1600x2560"] = true
	store.Add(provider.Image{
		ID:              "MetMuseum_4x3_PorcelainDish",
		Provider:        "MetMuseum",
		SourceQueryID:   "q_rijks",
		Width:           4000,
		Height:          3001,
		ProcessingFlags: furFlags,
	})

	store.Sync(100, offFlags, map[string]bool{"q_rijks": true})
	require.True(t, store.WaitTimeout(5*time.Second))

	beachAfterTighten, ok := store.GetByID("Rijksmuseum_200472892")
	require.True(t, ok)
	assert.NotContains(t, beachAfterTighten.DerivativePaths, "3440x1440",
		"Stale 0.45-era 4:3 full-bleed derivative (42.8%% > 41%%) must self-invalidate on startup Sync when FramingOff")

	_, oxbowStillTombstoned := store.GetByID("MetMuseum_10497_Oxbow")
	assert.False(t, oxbowStillTombstoned, "Stale 0.38 tombstone for 4000x2733 Oxbow (38.7%% <= 41%%) must self-evict on startup Sync")

	_, dishStillTombstoned := store.GetByID("MetMuseum_4x3_PorcelainDish")
	assert.True(t, dishStillTombstoned, "Genuinely incompatible 4:3 tombstone (44.2%% > 41%% with FramingOff) must remain cached")
}

func TestStoreLoad_DeduplicatesCollidingGooglePhotosLegacyMigrations(t *testing.T) {
	tmpDir := t.TempDir()
	fm := NewFileManager(tmpDir)
	require.NoError(t, fm.EnsureDirs())

	cachePath := filepath.Join(tmpDir, "image_cache_map.json")
	derivPath := filepath.Join(tmpDir, "fitted", "quality", "facecrop", "1600x2560", "GooglePhotos_LocalFolder_album_001.jpg")
	require.NoError(t, os.MkdirAll(filepath.Dir(derivPath), 0755))
	require.NoError(t, os.WriteFile(derivPath, []byte("deriv"), 0644))

	masterPath, err := fm.GetMasterPath("LocalFolder_album_001", ".jpg")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(masterPath, []byte("master"), 0644))

	// Simulate 3 restarts worth of colliding GooglePhotos records:
	// 1. Invalidated ghost duplicate
	// 2. Active derivative duplicate
	// 3. Newly-fetched unprefixed LocalFolder_album_001 with IsFavorited=true
	rawJSON := `[
		{
			"ID": "GooglePhotos_LocalFolder_album_001",
			"Provider": "GooglePhotos",
			"SourceQueryID": "q_gp",
			"Width": 3072,
			"Height": 4080,
			"DerivativePaths": {}
		},
		{
			"ID": "GooglePhotos_LocalFolder_album_001",
			"Provider": "GooglePhotos",
			"SourceQueryID": "q_gp",
			"FilePath": ` + fmt.Sprintf("%q", derivPath) + `,
			"Width": 3072,
			"Height": 4080,
			"Seen": true,
			"DerivativePaths": {
				"1600x2560": ` + fmt.Sprintf("%q", derivPath) + `
			}
		},
		{
			"ID": "LocalFolder_album_001",
			"Provider": "GooglePhotos",
			"SourceQueryID": "q_gp",
			"Width": 3072,
			"Height": 4080,
			"IsFavorited": true,
			"DerivativePaths": {}
		}
	]`
	require.NoError(t, os.WriteFile(cachePath, []byte(rawJSON), 0644))

	store := NewImageStore()
	store.SetAsyncSave(false)
	store.SetFileManager(fm, cachePath)
	require.NoError(t, store.LoadCache())

	assert.Equal(t, 1, store.Count(), "Colliding legacy and already-migrated GooglePhotos records must collapse into 1 unique entry")
	assert.Equal(t, 1, store.GetBucketSize("1600x2560"), "Resolution bucket must not contain duplicate IDs")
	got, ok := store.GetByID("GooglePhotos_LocalFolder_album_001")
	require.True(t, ok)
	assert.Equal(t, derivPath, got.DerivativePaths["1600x2560"], "Deduplication must retain active DerivativePaths over empty ghost shells")
	assert.True(t, got.IsFavorited, "Deduplication must preserve IsFavorited across merged records")
	assert.True(t, got.Seen, "Deduplication must preserve Seen across merged records")
}

func cloneFlags(src map[string]bool) map[string]bool {
	dst := make(map[string]bool, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

package wallpaper

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/disintegration/imaging"
	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCanonicalTuning_SyncsFavoritesAndSourceSiblingsOnDiskAndStore(t *testing.T) {
	tmpDir := t.TempDir()
	fm := NewFileManager(tmpDir)
	require.NoError(t, fm.EnsureDirs())

	prefs := NewMockPreferences()
	cfg := newConfig(prefs, DefaultEditionPolicy())
	cfg.SetSmartFit(true)
	cfg.SetSmartFitMode(SmartFitNormal)
	cfg.SetVirtualFramingMode(FramingBalanced)

	mon := Monitor{
		ID:         0,
		Name:       "Ultrawide",
		DevicePath: `\\?\DISPLAY#U34G2G1#0`,
		Rect:       image.Rect(0, 0, 688, 288),
		Bounds:     image.Rect(0, 0, 688, 288),
		Primary:    true,
	}
	recOS := newRecordingOS([]Monitor{mon})
	proc := NewVirtualFramer(NewSmartImageProcessor(recOS, cfg, nil), cfg)

	store := NewImageStore()
	store.SetAsyncSave(false)
	store.SetFileManager(fm, filepath.Join(tmpDir, "image_cache_map.json"))
	resKey := "688x288"
	derivDir := filepath.Join(tmpDir, FittedRootDir, QualityDir, StandardDir, resKey)
	require.NoError(t, os.MkdirAll(derivDir, 0755))

	// Create 3:2 Masters (900x600 >= 688x288: passes SmartFit Quality crop by default unless FrameOverrideForceOn is set!)
	srcMasterPath := filepath.Join(tmpDir, "Wallhaven_lyjmyy.jpg")
	favMasterPath := filepath.Join(tmpDir, "LocalFolder_favorite_images_Wallhaven_lyjmyy.jpg")
	brightMaster := image.NewNRGBA(image.Rect(0, 0, 900, 600))
	for y := 0; y < 600; y++ {
		for x := 0; x < 900; x++ {
			brightMaster.SetNRGBA(x, y, color.NRGBA{R: 230, G: 150, B: 60, A: 255})
		}
	}
	require.NoError(t, imaging.Save(brightMaster, srcMasterPath))
	require.NoError(t, imaging.Save(brightMaster, favMasterPath))

	// Both derivatives start out as unframed full-bleed orange crops
	srcDerivPath := filepath.Join(derivDir, "Wallhaven_lyjmyy.jpg")
	favDerivPath := filepath.Join(derivDir, "LocalFolder_favorite_images_Wallhaven_lyjmyy.jpg")
	unframedCrop := imaging.Fill(brightMaster, 688, 288, imaging.Center, imaging.Lanczos)
	require.NoError(t, imaging.Save(unframedCrop, srcDerivPath))
	require.NoError(t, imaging.Save(unframedCrop, favDerivPath))

	srcImg := provider.Image{
		ID:              "Wallhaven_lyjmyy",
		Provider:        "Wallhaven",
		Width:           900,
		Height:          600,
		FilePath:        srcDerivPath,
		DerivativePaths: map[string]string{resKey: srcDerivPath, "primary": srcDerivPath},
		ProcessingFlags: map[string]bool{"SmartFit": true},
		IsFavorited:     true,
	}
	favImg := provider.Image{
		ID:              "LocalFolder_favorite_images_Wallhaven_lyjmyy",
		Provider:        "Favorites",
		Width:           900,
		Height:          600,
		FilePath:        favDerivPath,
		DerivativePaths: map[string]string{resKey: favDerivPath, "primary": favDerivPath},
		ProcessingFlags: map[string]bool{"SmartFit": true},
		IsFavorited:     true,
	}
	require.True(t, store.Add(srcImg))
	require.True(t, store.Add(favImg))

	// Display 1 is currently showing the Favorites copy (exact reproducer of 13:40:38!)
	mc := NewMonitorController(0, mon, store, fm, recOS, cfg, proc)
	mc.State.CurrentID = favImg.ID
	mc.State.CurrentImage = favImg
	mc.Start()
	defer mc.Stop()

	// User toggles Virtual Frame ON on LocalFolder_favorite_images_Wallhaven_lyjmyy
	require.True(t, mc.ApplyTuningAndWait(context.Background(), provider.TuningOptions{
		Anchor:        provider.AnchorAuto,
		FrameOverride: provider.FrameOverrideForceOn,
	}))

	// 1. BOTH store records (Favorites AND Wallhaven) must now carry FrameOverrideForceOn AND VirtualFramed:688x288!
	gotFav, okFav := store.GetByID(favImg.ID)
	require.True(t, okFav)
	assert.Equal(t, provider.FrameOverrideForceOn, gotFav.GetTuning(resKey).FrameOverride)
	assert.True(t, gotFav.ProcessingFlags["VirtualFramed:"+resKey])

	gotSrc, okSrc := store.GetByID(srcImg.ID)
	require.True(t, okSrc)
	assert.Equal(t, provider.FrameOverrideForceOn, gotSrc.GetTuning(resKey).FrameOverride,
		"framing Favorites copy must immediately sync Tuning to source Wallhaven_lyjmyy record")
	assert.True(t, gotSrc.ProcessingFlags["VirtualFramed:"+resKey],
		"framing Favorites copy must sync VirtualFramed flag to source Wallhaven_lyjmyy record")

	// 2. The sibling derivative file on disk (Wallhaven_lyjmyy.jpg) MUST have been overwritten
	// with the framed gallery wall (corner pixel (2,2) is no longer bright R=230 orange!)
	reloadedSrcDeriv, err := imaging.Open(srcDerivPath)
	require.NoError(t, err)
	r, _, _, _ := reloadedSrcDeriv.At(2, 2).RGBA()
	assert.Less(t, int(r>>8), 200, "sibling source derivative on disk must be framed immediately so next rotation never flashes unframed")

	// 3. Durable Config.ImageTuning persisted canonical "Wallhaven_lyjmyy" across JSON reload!
	reloadedCfg := newConfig(prefs, DefaultEditionPolicy())
	persisted := reloadedCfg.GetImageTuning("LocalFolder_favorite_images_Wallhaven_lyjmyy")
	require.NotNil(t, persisted)
	assert.Equal(t, provider.FrameOverrideForceOn, persisted[resKey].FrameOverride)
	assert.Equal(t, persisted, reloadedCfg.GetImageTuning("Favorites_Wallhaven_lyjmyy"))

	// 4. Even if ImageStore is completely cleared (evicting Wallhaven_lyjmyy) and ProcessImageJob
	// re-processes Wallhaven_lyjmyy from scratch, durable Config.ImageTuning restores FrameOverrideForceOn!
	store.Clear()
	wp := &Plugin{
		cfg:          reloadedCfg,
		os:           recOS,
		fm:           fm,
		store:        store,
		imgProcessor: proc,
		Monitors:     map[int]*MonitorController{0: mc},
	}
	freshCandidate := provider.Image{
		ID:       "Wallhaven_lyjmyy",
		Provider: "Wallhaven",
	}
	wp.refreshJobMetadataFromStore(&freshCandidate, probedDims{})
	assert.Equal(t, provider.FrameOverrideForceOn, freshCandidate.GetTuning(resKey).FrameOverride,
		"re-fetched wallpaper after cache eviction must inherit durable framing from Config.ImageTuning")

	// 5. Resetting tuning back to default clears both siblings in Store and removes entry from Config.ImageTuning
	require.True(t, store.Add(gotSrc))
	require.True(t, store.Add(gotFav))
	require.True(t, store.SetTuningOptions(srcImg.ID, resKey, provider.TuningOptions{Anchor: provider.AnchorAuto}))
	reloadedCfg.SetImageTuning(srcImg.ID, resKey, provider.TuningOptions{})
	assert.Nil(t, reloadedCfg.GetImageTuning(srcImg.ID))
	afterClear, _ := store.GetByID(favImg.ID)
	assert.Equal(t, provider.FrameOverrideInherit, afterClear.GetTuning(resKey).FrameOverride)
}

func TestConfigImageTuning_CapAvoidSetStartupReconcileAndConcurrentRace(t *testing.T) {
	tmpDir := t.TempDir()
	fm := NewFileManager(tmpDir)
	require.NoError(t, fm.EnsureDirs())

	// 1. Nil receiver and empty key guards
	var nilCfg *Config
	assert.Nil(t, nilCfg.GetImageTuning("Wallhaven_1"))
	nilCfg.SetImageTuning("Wallhaven_1", "3440x1440", provider.TuningOptions{FrameOverride: provider.FrameOverrideForceOn})
	assert.Nil(t, nilCfg.SeedImageTunings(nil))

	prefs := NewMockPreferences()
	cfg := newConfig(prefs, DefaultEditionPolicy())
	assert.Equal(t, "", canonicalWallpaperID(""))
	assert.Equal(t, "Favorites_", canonicalWallpaperID("Favorites_"))
	assert.Nil(t, cfg.GetImageTuning(""))
	cfg.SetImageTuning("", "3440x1440", provider.TuningOptions{FrameOverride: provider.FrameOverrideForceOn})
	cfg.SetImageTuning("Wallhaven_1", "", provider.TuningOptions{FrameOverride: provider.FrameOverrideForceOn})
	// Clearing a non-existent tuning entry is a clean no-op
	cfg.SetImageTuning("Wallhaven_nonexistent", "3440x1440", provider.TuningOptions{})

	// Direct malformed/default normalization guards for mergeMissingTuningMap & normalizePersistedImageTuning
	mergeMissingTuningMap(nil, map[string]provider.TuningOptions{"3440x1440": {FrameOverride: provider.FrameOverrideForceOn}})
	dummyImg := provider.Image{ID: "Wallhaven_merge"}
	mergeMissingTuningMap(&dummyImg, map[string]provider.TuningOptions{
		"":          {FrameOverride: provider.FrameOverrideForceOn},
		"3440x1440": {Anchor: provider.AnchorAuto},
		"1600x2560": {Anchor: provider.AnchorTopRight},
	})
	assert.Equal(t, provider.AnchorTopRight, dummyImg.GetTuning("1600x2560").Anchor)
	normMap := normalizePersistedImageTuning(map[string]map[string]provider.TuningOptions{
		"":                                {},
		"Wallhaven_empty":                 {},
		"LocalFolder_favorite_images_abc": {"": {FrameOverride: provider.FrameOverrideForceOn}, "3440x1440": {Anchor: provider.AnchorAuto}, "1600x2560": {FrameOverride: provider.FrameOverrideForceOn}},
	})
	assert.Len(t, normMap, 1)
	assert.Equal(t, provider.FrameOverrideForceOn, normMap["abc"]["1600x2560"].FrameOverride)

	// 2. Multi-resolution set, idempotent duplicate set, partial resolution clear, and AddToAvoidSet cleanup
	cfg.SetImageTuning("Wallhaven_multi", "3440x1440", provider.TuningOptions{FrameOverride: provider.FrameOverrideForceOn})
	cfg.SetImageTuning("Wallhaven_multi", "3440x1440", provider.TuningOptions{FrameOverride: provider.FrameOverrideForceOn}) // idempotent
	cfg.SetImageTuning("Wallhaven_multi", "1600x2560", provider.TuningOptions{Anchor: provider.AnchorTopCenter})
	cfg.SetImageTuning("Wallhaven_multi", "9999x9999", provider.TuningOptions{}) // missing resKey delete no-op
	cfg.SetImageTuning("Wallhaven_multi", "1600x2560", provider.TuningOptions{}) // partial delete keeps 3440x1440
	require.Len(t, cfg.GetImageTuning("Wallhaven_multi"), 1)

	cfg.AddToAvoidSet("LocalFolder_favorite_images_Wallhaven_multi")
	assert.Nil(t, cfg.GetImageTuning("Wallhaven_multi"), "blocking/deleting an image must purge its persisted ImageTuning")

	// 3. MaxPersistedImageTunings cap enforcement via SeedImageTunings + SetImageTuning
	bulk := make(map[string]map[string]provider.TuningOptions, MaxPersistedImageTunings+10)
	bulk[""] = map[string]provider.TuningOptions{"3440x1440": {FrameOverride: provider.FrameOverrideForceOn}}
	for i := 0; i < MaxPersistedImageTunings+5; i++ {
		id := fmt.Sprintf("Wallhaven_cap_%04d", i)
		bulk[id] = map[string]provider.TuningOptions{
			"3440x1440": {FrameOverride: provider.FrameOverrideForceOn},
			"":          {FrameOverride: provider.FrameOverrideForceOn},
			"default":   {Anchor: provider.AnchorAuto},
		}
	}
	merged := cfg.SeedImageTunings(bulk)
	assert.LessOrEqual(t, len(merged), MaxPersistedImageTunings)
	cfg.SetImageTuning("Wallhaven_cap_extra", "3440x1440", provider.TuningOptions{Anchor: provider.AnchorBottomLeft})
	reloaded := newConfig(prefs, DefaultEditionPolicy())
	assert.Equal(t, provider.AnchorBottomLeft, reloaded.GetImageTuning("Wallhaven_cap_extra")["3440x1440"].Anchor)

	// 4. Startup reconcileImageTuning harvests pre-existing store tunings and invalidates mismatched sibling derivatives
	store := NewImageStore()
	store.SetAsyncSave(false)
	store.SetFileManager(fm, filepath.Join(tmpDir, "cache.json"))
	assert.False(t, store.SetTuningOptions("", "3440x1440", provider.TuningOptions{FrameOverride: provider.FrameOverrideForceOn}))
	assert.False(t, store.SetVirtualFramingFlags("", "3440x1440", true, true))
	assert.Nil(t, store.GetCanonicalTuning(""))
	assert.Nil(t, store.GetCanonicalSiblingDerivativePaths("", "3440x1440", ""))

	fittedDir := filepath.Join(tmpDir, FittedRootDir, QualityDir, StandardDir, "3440x1440")
	require.NoError(t, os.MkdirAll(fittedDir, 0755))
	staleSibMaster := filepath.Join(tmpDir, "LocalFolder_favorite_images_Wallhaven_harvest1.jpg")
	require.NoError(t, os.WriteFile(staleSibMaster, []byte("raw_master_must_survive"), 0644))
	staleSibDeriv := filepath.Join(fittedDir, "LocalFolder_favorite_images_Wallhaven_harvest1.jpg")
	require.NoError(t, os.WriteFile(staleSibDeriv, []byte("unframed"), 0644))
	staleFlagDeriv := filepath.Join(fittedDir, "Wallhaven_harvest2.jpg")
	require.NoError(t, os.WriteFile(staleFlagDeriv, []byte("unframed2"), 0644))

	require.True(t, store.Add(provider.Image{
		ID:       "Wallhaven_harvest1",
		Provider: "Wallhaven",
		Tuning: map[string]provider.TuningOptions{
			"3440x1440": {FrameOverride: provider.FrameOverrideForceOn},
			"default":   {Anchor: provider.AnchorAuto},
		},
	}))
	// Sibling missing Tuning AND holding a stale unframed derivative on disk
	require.True(t, store.Add(provider.Image{
		ID:              "LocalFolder_favorite_images_Wallhaven_harvest1",
		Provider:        "Favorites",
		FilePath:        staleSibDeriv,
		DerivativePaths: map[string]string{"3440x1440": staleSibDeriv},
	}))
	// Entry that already has FrameOverrideForceOn in Tuning, but derivative on disk lacks VirtualFramed:3440x1440
	require.True(t, store.Add(provider.Image{
		ID:              "Wallhaven_harvest2",
		Provider:        "Wallhaven",
		FilePath:        staleFlagDeriv,
		DerivativePaths: map[string]string{"3440x1440": staleFlagDeriv},
		ProcessingFlags: map[string]bool{"SmartFit": true},
		Tuning: map[string]provider.TuningOptions{
			"3440x1440": {FrameOverride: provider.FrameOverrideForceOn},
		},
	}))

	freshCfg := newConfig(NewMockPreferences(), DefaultEditionPolicy())
	var nilWP *Plugin
	nilWP.reconcileImageTuning()
	wp := &Plugin{cfg: freshCfg, store: store, fm: fm}
	wp.reconcileImageTuning()

	assert.Equal(t, provider.FrameOverrideForceOn, freshCfg.GetImageTuning("Wallhaven_harvest1")["3440x1440"].FrameOverride)
	sibAfter, ok := store.GetByID("LocalFolder_favorite_images_Wallhaven_harvest1")
	require.True(t, ok)
	assert.Equal(t, provider.FrameOverrideForceOn, sibAfter.GetTuning("3440x1440").FrameOverride)
	assert.Empty(t, sibAfter.DerivativePaths, "stale unframed sibling derivative must be invalidated for healing")
	assert.NoFileExists(t, staleSibDeriv)
	assert.NoFileExists(t, staleFlagDeriv)
	assert.FileExists(t, staleSibMaster, "raw Master outside fitted/ must never be deleted during derivative invalidation")

	// Inherit from canonical store sibling even when cfg has no entry
	cand := provider.Image{ID: "LocalFolder_favorite_images_Wallhaven_harvest1", Provider: "Favorites"}
	wpNoCfg := &Plugin{store: store}
	wpNoCfg.refreshJobMetadataFromStore(&cand, probedDims{})
	assert.Equal(t, provider.FrameOverrideForceOn, cand.GetTuning("3440x1440").FrameOverride)

	// 5. Concurrent -race stress across GetImageTuning / SetImageTuning / SeedImageTunings
	var wg sync.WaitGroup
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			key := fmt.Sprintf("Wallhaven_race_%d", id%3)
			for k := 0; k < 40; k++ {
				freshCfg.SetImageTuning(key, "3440x1440", provider.TuningOptions{FrameOverride: provider.FrameOverrideForceOn})
				_ = freshCfg.GetImageTuning("LocalFolder_favorite_images_" + key)
				if k%10 == 0 {
					_ = freshCfg.SeedImageTunings(map[string]map[string]provider.TuningOptions{
						key: {"1600x2560": {Anchor: provider.AnchorMiddleCenter}},
					})
				}
			}
		}(g)
	}
	wg.Wait()
}

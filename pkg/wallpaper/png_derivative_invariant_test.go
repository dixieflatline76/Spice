package wallpaper

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/disintegration/imaging"
	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLosslessPNGDerivativeInvariant_NeverDowngradesPNGAndPreservesJPEG(t *testing.T) {
	ResetConfig()
	prefs := NewMockPreferences()
	cfg := GetConfig(prefs)
	cfg.SetEditionPolicy(EditionPolicy{Lite: false})
	cfg.SetSmartFit(true)
	cfg.SetSmartFitMode(SmartFitNormal)
	cfg.SetVirtualFramingMode(FramingBalanced)

	tmpDir := t.TempDir()
	fm := NewFileManager(tmpDir)
	require.NoError(t, fm.EnsureDirs())

	store := NewImageStore()
	store.SetAsyncSave(false)
	store.SetFileManager(fm, filepath.Join(tmpDir, "cache.json"))

	mon0 := Monitor{ID: 0, Name: "Primary", DevicePath: "mon-0", Rect: image.Rect(0, 0, 688, 288), Primary: true}
	recOS := newRecordingOS([]Monitor{mon0})

	wp := &Plugin{
		cfg:          cfg,
		fm:           fm,
		os:           recOS,
		store:        store,
		imgProcessor: NewVirtualFramer(NewSmartImageProcessor(recOS, cfg, nil), cfg),
		Monitors:     make(map[int]*MonitorController),
	}

	// 1. Raw .png Master MUST produce a genuine lossless .png derivative (never downgraded to .jpg)
	pngID := "Wallhaven_lossless"
	pngMaster, err := fm.GetMasterPath(pngID, ".png")
	require.NoError(t, err)
	var rawPNGBuf bytes.Buffer
	require.NoError(t, png.Encode(&rawPNGBuf, imaging.New(1200, 675, color.NRGBA{R: 25, G: 110, B: 200, A: 255})))
	rawPNGBytes := rawPNGBuf.Bytes()
	require.NoError(t, os.WriteFile(pngMaster, rawPNGBytes, 0644))

	pngRes, err := wp.ProcessImageJob(context.Background(), DownloadJob{
		Ctx: context.Background(),
		Image: provider.Image{
			ID:            pngID,
			Provider:      "Wallhaven",
			SourceQueryID: "q_wh",
			Path:          pngMaster,
		},
	})
	require.NoError(t, err)

	pngMasterAfter, err := os.ReadFile(pngMaster)
	require.NoError(t, err)
	assert.Equal(t, rawPNGBytes, pngMasterAfter, "Raw .png Master bytes must never be altered")

	pngDerivPath := pngRes.DerivativePaths["688x288"]
	require.NotEmpty(t, pngDerivPath)
	assert.Equal(t, ".png", filepath.Ext(pngDerivPath), "PNG Master must stay lossless .png")
	pngDerivBytes, err := os.ReadFile(pngDerivPath)
	require.NoError(t, err)
	require.True(t, bytes.HasPrefix(pngDerivBytes, []byte("\x89PNG\r\n\x1a\n")),
		"PNG derivative must retain genuine PNG magic header, never downgraded to JPEG")

	decodedPNG, err := png.Decode(bytes.NewReader(pngDerivBytes))
	require.NoError(t, err)
	assert.Equal(t, 688, decodedPNG.Bounds().Dx())
	assert.Equal(t, 288, decodedPNG.Bounds().Dy())

	// 2. Raw .jpg Master preserves .jpg derivative format (no 4x cache bloat)
	jpgID := "MetMuseum_436535"
	jpgMaster, err := fm.GetMasterPath(jpgID, ".jpg")
	require.NoError(t, err)
	rawJPGBytes := makeTestJPEGBytes(t, 1200, 675)
	require.NoError(t, os.WriteFile(jpgMaster, rawJPGBytes, 0644))

	jpgRes, err := wp.ProcessImageJob(context.Background(), DownloadJob{
		Ctx: context.Background(),
		Image: provider.Image{
			ID:            jpgID,
			Provider:      "MetMuseum",
			SourceQueryID: "q_met",
			Path:          jpgMaster,
		},
	})
	require.NoError(t, err)

	jpgMasterAfter, err := os.ReadFile(jpgMaster)
	require.NoError(t, err)
	assert.Equal(t, rawJPGBytes, jpgMasterAfter, "Raw .jpg Master bytes must never be altered")

	jpgDerivPath := jpgRes.DerivativePaths["688x288"]
	require.NotEmpty(t, jpgDerivPath)
	assert.Equal(t, ".jpg", filepath.Ext(jpgDerivPath), "JPEG Master must preserve .jpg derivative format")
	jpgDerivBytes, err := os.ReadFile(jpgDerivPath)
	require.NoError(t, err)
	_, err = jpeg.Decode(bytes.NewReader(jpgDerivBytes))
	require.NoError(t, err, "JPEG derivative must decode cleanly as JPEG")

	// 3. Re-running ensureDerivative reuses existing derivative; SmartFitOff passes master through
	reusedPaths, err := wp.ensureDerivative(context.Background(), jpgRes, jpgMaster)
	require.NoError(t, err)
	assert.Equal(t, jpgDerivPath, reusedPaths["688x288"])

	// Extensionless master fallback defaults to lossless .png
	noExtMaster := filepath.Join(tmpDir, "Wallhaven_noext")
	require.NoError(t, os.WriteFile(noExtMaster, rawPNGBytes, 0644))
	noExtPaths, err := wp.ensureDerivative(context.Background(), provider.Image{ID: "Wallhaven_noext", Provider: "Wallhaven"}, noExtMaster)
	require.NoError(t, err)
	assert.Equal(t, DerivativeExt, filepath.Ext(noExtPaths["688x288"]), "Extensionless master must default derivative to lossless .png")

	cfg.SetSmartFitMode(SmartFitOff)
	passthroughPaths, err := wp.ensureDerivative(context.Background(), jpgRes, jpgMaster)
	require.NoError(t, err)
	assert.Equal(t, jpgMaster, passthroughPaths["primary"])

	// 4. Target monitor offline guard in ensureDerivative
	cfg.SetSmartFitMode(SmartFitNormal)
	offlineQueryID, err := cfg.AddMetMuseumQuery("Offline Display Query", "paintings", false)
	require.NoError(t, err)
	require.NoError(t, cfg.SetQueryTargetMonitors(offlineQueryID, []string{"disconnected-display"}))
	_, err = wp.ensureDerivative(context.Background(), provider.Image{ID: jpgID, SourceQueryID: offlineQueryID}, jpgMaster)
	assert.ErrorIs(t, err, errTargetMonitorOffline)
}

func TestLosslessPNGDerivativeInvariant_TuningResolvesJPEGMastersAndPreservesFormat(t *testing.T) {
	ResetConfig()
	prefs := NewMockPreferences()
	cfg := GetConfig(prefs)
	cfg.SetEditionPolicy(EditionPolicy{Lite: false})
	cfg.SetSmartFit(true)
	cfg.SetSmartFitMode(SmartFitNormal)
	cfg.SetVirtualFramingMode(FramingBalanced)

	tmpDir := t.TempDir()
	fm := NewFileManager(tmpDir)
	require.NoError(t, fm.EnsureDirs())

	store := NewImageStore()
	store.SetAsyncSave(false)
	store.SetFileManager(fm, filepath.Join(tmpDir, "cache.json"))

	mon0 := Monitor{ID: 0, Name: "Primary", DevicePath: "mon-0", Rect: image.Rect(0, 0, 688, 288), Primary: true}
	recOS := newRecordingOS([]Monitor{mon0})
	proc := NewVirtualFramer(NewSmartImageProcessor(recOS, cfg, nil), cfg)

	// 1. Seed a .jpeg Master (like Pexels) + .jpg fitted derivative path
	imgID := "Pexels_9090801"
	jpegMaster, err := fm.GetMasterPath(imgID, ".jpeg")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(jpegMaster, makeTestJPEGBytes(t, 1200, 675), 0644))

	jpgDeriv, err := fm.GetDerivativePath(imgID, ".jpg", filepath.Join(FittedRootDir, QualityDir, StandardDir, "688x288"))
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(jpgDeriv), 0755))
	require.NoError(t, os.WriteFile(jpgDeriv, makeTestJPEGBytes(t, 688, 288), 0644))

	initial := provider.Image{
		ID:              imgID,
		Provider:        "Pexels",
		SourceQueryID:   "q_pexels",
		Width:           1200,
		Height:          675,
		FilePath:        jpgDeriv,
		DerivativePaths: map[string]string{"688x288": jpgDeriv, "primary": jpgDeriv},
		ProcessingFlags: cfg.BuildProcessingFlags(),
	}
	require.True(t, store.Add(initial))

	mc := NewMonitorController(0, mon0, store, fm, recOS, cfg, proc)
	mc.State.CurrentImage = cloneImage(initial)
	mc.State.CurrentID = imgID

	// 2. Reprocess tuning: resolves .jpeg Master cleanly and preserves .jpg derivative format
	mc.reprocessWithTuning(provider.TuningOptions{
		Anchor:        provider.AnchorTopCenter,
		FrameOverride: provider.FrameOverrideForceOn,
	})
	assert.FileExists(t, jpgDeriv)
	assert.Equal(t, jpgDeriv, mc.State.CurrentImage.DerivativePaths["688x288"])

	// 3. Reprocess tuning on a .png Master keeps lossless .png output
	pngID := "Wallhaven_tune_png"
	pngMaster, err := fm.GetMasterPath(pngID, ".png")
	require.NoError(t, err)
	require.NoError(t, imaging.Save(imaging.New(1200, 675, color.NRGBA{R: 10, G: 120, B: 80, A: 255}), pngMaster))
	pngDeriv, err := fm.GetDerivativePath(pngID, ".png", filepath.Join(FittedRootDir, QualityDir, StandardDir, "688x288"))
	require.NoError(t, err)
	require.NoError(t, imaging.Save(imaging.New(688, 288, color.NRGBA{R: 10, G: 120, B: 80, A: 255}), pngDeriv))

	mc.clearTuningCache()
	mc.State.CurrentImage = provider.Image{
		ID:              pngID,
		Provider:        "Wallhaven",
		Width:           1200,
		Height:          675,
		FilePath:        pngDeriv,
		DerivativePaths: map[string]string{"688x288": pngDeriv},
		ProcessingFlags: cfg.BuildProcessingFlags(),
	}
	mc.State.CurrentID = pngID
	mc.reprocessWithTuning(provider.TuningOptions{Anchor: provider.AnchorBottomCenter})
	pngBytes, err := os.ReadFile(pngDeriv)
	require.NoError(t, err)
	assert.True(t, bytes.HasPrefix(pngBytes, []byte("\x89PNG\r\n\x1a\n")), "Tuning a .png derivative must keep lossless PNG encoding")

	// 4. External FilePath fallback branch when image ID is not in fm.rootDir
	extDir := t.TempDir()
	extMaster := filepath.Join(extDir, "external_master.jpg")
	extDeriv := filepath.Join(tmpDir, FittedRootDir, QualityDir, StandardDir, "688x288", "External_1.png")
	require.NoError(t, os.WriteFile(extMaster, makeTestJPEGBytes(t, 1200, 675), 0644))
	mc.clearTuningCache()
	mc.State.CurrentImage = provider.Image{
		ID:              "External_1",
		FilePath:        extMaster,
		DerivativePaths: map[string]string{"688x288": extDeriv},
	}
	resolvedExt, err := mc.resolveTuningMasterPath(mc.State.CurrentImage, "688x288")
	require.NoError(t, err)
	assert.Equal(t, extMaster, resolvedExt)
}

func TestLosslessPNGDerivativeInvariant_StoreSyncPreservesCachedJPEGAndPNGDerivatives(t *testing.T) {
	ResetConfig()
	prefs := NewMockPreferences()
	cfg := GetConfig(prefs)
	cfg.SetEditionPolicy(EditionPolicy{Lite: false})
	cfg.SetSmartFit(true)
	cfg.SetSmartFitMode(SmartFitNormal)

	tmpDir := t.TempDir()
	fm := NewFileManager(tmpDir)
	require.NoError(t, fm.EnsureDirs())

	store := NewImageStore()
	store.SetAsyncSave(false)
	store.SetFileManager(fm, filepath.Join(tmpDir, "cache.json"))

	flags := cfg.BuildProcessingFlags()

	// 1. Existing .jpg derivative with .jpg Master -> MUST remain preserved untouched (no mass re-encode)
	cachedJPGID := "Wallhaven_cached_jpg"
	cachedJPGMaster, err := fm.GetMasterPath(cachedJPGID, ".jpg")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(cachedJPGMaster, makeTestJPEGBytes(t, 1920, 1080), 0644))
	cachedJPGDeriv, err := fm.GetDerivativePath(cachedJPGID, ".jpg", filepath.Join(FittedRootDir, QualityDir, StandardDir, "1920x1080"))
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(cachedJPGDeriv), 0755))
	require.NoError(t, os.WriteFile(cachedJPGDeriv, []byte("cached-jpg-q95"), 0644))

	// 2. Existing .jpeg derivative (Pexels) with .jpeg Master -> MUST remain preserved untouched
	cachedJPEGID := "Pexels_cached_jpeg"
	cachedJPEGMaster, err := fm.GetMasterPath(cachedJPEGID, ".jpeg")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(cachedJPEGMaster, makeTestJPEGBytes(t, 1920, 1080), 0644))
	cachedJPEGDeriv, err := fm.GetDerivativePath(cachedJPEGID, ".jpeg", filepath.Join(FittedRootDir, QualityDir, StandardDir, "1920x1080"))
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(cachedJPEGDeriv, []byte("cached-jpeg-q95"), 0644))

	// 3. Existing lossless .png derivative with .png Master -> MUST remain preserved untouched
	cachedPNGID := "Wallhaven_cached_png"
	cachedPNGMaster, err := fm.GetMasterPath(cachedPNGID, ".png")
	require.NoError(t, err)
	require.NoError(t, imaging.Save(imaging.New(1920, 1080, color.NRGBA{R: 50, G: 80, B: 120, A: 255}), cachedPNGMaster))
	cachedPNGDeriv, err := fm.GetDerivativePath(cachedPNGID, DerivativeExt, filepath.Join(FittedRootDir, QualityDir, StandardDir, "1920x1080"))
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(cachedPNGDeriv, []byte("cached-lossless-png"), 0644))

	store.Add(provider.Image{
		ID:              cachedJPGID,
		Provider:        "Wallhaven",
		SourceQueryID:   "q1",
		Width:           1920,
		Height:          1080,
		FilePath:        cachedJPGDeriv,
		DerivativePaths: map[string]string{"1920x1080": cachedJPGDeriv, "primary": cachedJPGDeriv},
		ProcessingFlags: cloneFlags(flags),
	})
	store.Add(provider.Image{
		ID:              cachedJPEGID,
		Provider:        "Pexels",
		SourceQueryID:   "q1",
		Width:           1920,
		Height:          1080,
		FilePath:        cachedJPEGDeriv,
		DerivativePaths: map[string]string{"1920x1080": cachedJPEGDeriv},
		ProcessingFlags: cloneFlags(flags),
	})
	store.Add(provider.Image{
		ID:              cachedPNGID,
		Provider:        "Wallhaven",
		SourceQueryID:   "q1",
		Width:           1920,
		Height:          1080,
		FilePath:        cachedPNGDeriv,
		DerivativePaths: map[string]string{"1920x1080": cachedPNGDeriv},
		ProcessingFlags: cloneFlags(flags),
	})

	store.Sync(100, flags, map[string]bool{"q1": true})
	require.True(t, store.WaitTimeout(5*time.Second))

	gotJPG, ok := store.GetByID(cachedJPGID)
	require.True(t, ok)
	assert.Equal(t, cachedJPGDeriv, gotJPG.DerivativePaths["1920x1080"], "Existing cached .jpg derivative must remain intact")
	assert.FileExists(t, cachedJPGDeriv)

	gotJPEG, ok := store.GetByID(cachedJPEGID)
	require.True(t, ok)
	assert.Equal(t, cachedJPEGDeriv, gotJPEG.DerivativePaths["1920x1080"], "Existing cached .jpeg derivative must remain intact")
	assert.FileExists(t, cachedJPEGDeriv)

	gotPNG, ok := store.GetByID(cachedPNGID)
	require.True(t, ok)
	assert.Equal(t, cachedPNGDeriv, gotPNG.DerivativePaths["1920x1080"], "Existing lossless .png derivative must remain intact")
	assert.FileExists(t, cachedPNGDeriv)
}

func TestResolveMasterPath_AndMCPOriginalLookupWhenFilePathIsFittedPNG(t *testing.T) {
	tmpDir := t.TempDir()
	fm := NewFileManager(tmpDir)
	require.NoError(t, fm.EnsureDirs())

	// 1. Path traversal rejected & missing ID returns os.ErrNotExist
	_, err := fm.ResolveMasterPath("../bad")
	assert.Error(t, err)
	_, err = fm.ResolveMasterPath("non_existent_id")
	assert.ErrorIs(t, err, os.ErrNotExist)

	// 2. Custom statFn branch + nil FileManager masterFileExists guard
	nilFMStore := NewImageStore()
	assert.False(t, nilFMStore.masterFileExists("any"))

	var statCalls int
	_, err = fm.ResolveMasterPath("custom_stat", func(p string) (os.FileInfo, error) {
		statCalls++
		if filepath.Ext(p) == ".webp" {
			return nil, nil
		}
		return nil, os.ErrNotExist
	})
	require.NoError(t, err)
	assert.Equal(t, 4, statCalls)

	// 3. Live runtime MCP get_wallpaper_image(original=true) when mc.applyImage overwrote
	//    CurrentImage.FilePath with the fitted .png derivative path!
	ResetConfig()
	fullCfg := newConfig(NewMockPreferences(), EditionPolicy{Lite: false})
	mon0 := Monitor{ID: 0, Name: "Ultrawide", DevicePath: "dev-0", Rect: image.Rect(0, 0, 1720, 720), Primary: true}
	recOS := newRecordingOS([]Monitor{mon0})

	imgID := "Wallhaven_live_runtime"
	jpgMaster, err := fm.GetMasterPath(imgID, ".jpg")
	require.NoError(t, err)
	require.NoError(t, imaging.Save(imaging.New(2400, 1350, color.NRGBA{R: 30, G: 70, B: 110, A: 255}), jpgMaster))

	fittedPNG := filepath.Join(tmpDir, FittedRootDir, QualityDir, StandardDir, "1720x720", imgID+DerivativeExt)
	require.NoError(t, os.MkdirAll(filepath.Dir(fittedPNG), 0755))
	require.NoError(t, imaging.Save(imaging.New(1720, 720, color.NRGBA{R: 110, G: 70, B: 30, A: 255}), fittedPNG))

	mc0 := NewMonitorController(0, mon0, nil, fm, recOS, fullCfg, nil)
	mc0.State.CurrentImage = provider.Image{
		ID:              imgID,
		Provider:        "Wallhaven",
		FilePath:        fittedPNG, // Overwritten by mc.applyImage in live runtime!
		DerivativePaths: map[string]string{"1720x720": fittedPNG},
	}
	wp := &Plugin{
		cfg:      fullCfg,
		os:       recOS,
		fm:       fm,
		Monitors: map[int]*MonitorController{0: mc0},
	}

	origPreview, err := wp.GetWallpaperImage(0, true)
	require.NoError(t, err)
	assert.Equal(t, "original", origPreview.Variant)
	assert.Equal(t, 2400, origPreview.SourceWidth, "original=true must read the 2400x1350 .jpg Master, not CurrentImage.FilePath's 1720x720 .png derivative")
	assert.Equal(t, 1350, origPreview.SourceHeight)

	// Cover external FilePath branch & helper edge cases
	assert.False(t, isPathUnderFittedRoot(""))
	assert.True(t, isPathUnderFittedRoot(fittedPNG))
	extFile := filepath.Join(t.TempDir(), "custom_local.jpg")
	require.NoError(t, os.WriteFile(extFile, []byte("x"), 0600))
	assert.Equal(t, extFile, wp.findExistingMasterPath("not_in_fm", extFile, ""))
	assert.Equal(t, "", wp.findExistingMasterPath("not_in_fm", fittedPNG, fittedPNG))
}

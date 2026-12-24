package wallpaper

import (
	"context"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/disintegration/imaging"
	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/dixieflatline76/Spice/v3/pkg/ui/schema"
	"github.com/dixieflatline76/Spice/v3/util"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestVirtualFraming_UIBuilderNeedsRefresh(t *testing.T) {
	ResetConfig()
	cfg := GetConfig(NewMockPreferences())

	wp := &Plugin{cfg: cfg}
	builder := NewPrefsPanelBuilder(wp, nil)
	panel := builder.BuildGeneralTabSchema()
	require.NotNil(t, panel)

	itemsByName := make(map[string]schema.ItemSchema)
	for _, sec := range panel.Sections {
		for _, item := range sec.Items {
			switch v := item.(type) {
			case schema.BoolItem:
				itemsByName[v.Name] = v
			case schema.SelectItem:
				itemsByName[v.Name] = v
			case schema.SliderItem:
				itemsByName[v.Name] = v
			}
		}
	}

	modeItem, ok := itemsByName["virtualFramingMode"].(schema.SelectItem)
	require.True(t, ok, "Virtual Museum Framing must expose virtualFramingMode SelectItem dropdown")
	assert.Equal(t, []string{"Disabled", "Balanced", "Aggressive"}, modeItem.Options)
	assert.True(t, modeItem.NeedsRefresh, "virtualFramingMode must set NeedsRefresh=true")
	modeItem.ApplyFunc(int(FramingAggressive))
	assert.Equal(t, FramingAggressive, cfg.GetVirtualFramingMode())

	wallItem, ok := itemsByName["virtualWallColor"].(schema.SelectItem)
	require.True(t, ok)
	assert.True(t, wallItem.NeedsRefresh, "virtualWallColor must set NeedsRefresh=true")

	mattingItem, ok := itemsByName["virtualPaperMatting"].(schema.BoolItem)
	require.True(t, ok)
	assert.True(t, mattingItem.NeedsRefresh, "virtualPaperMatting must set NeedsRefresh=true")

	sizeItem, ok := itemsByName["virtualFrameSize"].(schema.SliderItem)
	require.True(t, ok)
	assert.True(t, sizeItem.NeedsRefresh, "virtualFrameSize must set NeedsRefresh=true")
}

func TestVirtualFraming_MetadataTagsAndMuseumScoping(t *testing.T) {
	ResetConfig()
	cfg := GetConfig(NewMockPreferences())

	tmpDir := t.TempDir()
	fm := NewFileManager(tmpDir)
	store := NewImageStore()
	store.SetAsyncSave(false)
	store.SetFileManager(fm, filepath.Join(tmpDir, "cache.json"))

	rijksFlags := cfg.BuildProcessingFlags()
	rijksFlags["VirtualFramed:3440x1440"] = true
	rijksFlags["incompatible:1600x2560"] = true

	rijksPath := filepath.Join(tmpDir, "fitted", "quality", "standard", "3440x1440", "Rijksmuseum_1.png")
	metPath := filepath.Join(tmpDir, "fitted", "quality", "standard", "3440x1440", "MetMuseum_1.png")
	require.NoError(t, os.MkdirAll(filepath.Dir(rijksPath), 0755))
	require.NoError(t, os.WriteFile(rijksPath, []byte("rijks"), 0644))
	require.NoError(t, os.WriteFile(metPath, []byte("met"), 0644))

	rijksImg := provider.Image{
		ID:              "Rijksmuseum_1",
		Provider:        "Rijksmuseum",
		SourceQueryID:   "qRijks",
		FilePath:        rijksPath,
		ProcessingFlags: rijksFlags,
		DerivativePaths: map[string]string{"3440x1440": rijksPath},
	}
	metImg := provider.Image{
		ID:              "MetMuseum_1",
		Provider:        "MetMuseum",
		SourceQueryID:   "qMet",
		FilePath:        metPath,
		ProcessingFlags: cfg.BuildProcessingFlags(),
		DerivativePaths: map[string]string{"3440x1440": metPath},
	}
	createMasterFile(t, fm, rijksImg.ID)
	createMasterFile(t, fm, metImg.ID)
	require.True(t, store.Add(rijksImg))
	require.True(t, store.Add(metImg))

	active := map[string]bool{"qRijks": true, "qMet": true}

	// 1. Re-sync with unchanged settings: VirtualFramed:<WxH> and incompatible:<WxH> must NOT trigger false invalidation.
	store.Sync(100, cfg.BuildProcessingFlags(), active)
	require.True(t, store.WaitTimeout(5*time.Second))

	gotRijks, _ := store.GetByID("Rijksmuseum_1")
	gotMet, _ := store.GetByID("MetMuseum_1")
	assert.NotEmpty(t, gotRijks.DerivativePaths, "VirtualFramed metadata tag must not cause spurious invalidation")
	assert.NotEmpty(t, gotMet.DerivativePaths)

	// 2. Enable MuseumFraming ONLY for MetMuseum: MetMuseum_1 must invalidate while Rijksmuseum_1 stays intact!
	cfg.SetMuseumFraming("MetMuseum", true)
	store.Sync(100, cfg.BuildProcessingFlags(), active)
	require.True(t, store.WaitTimeout(5*time.Second))

	gotRijks, _ = store.GetByID("Rijksmuseum_1")
	gotMet, _ = store.GetByID("MetMuseum_1")
	assert.NotEmpty(t, gotRijks.DerivativePaths, "Toggling MetMuseum framing must NOT wipe Rijksmuseum derivatives")
	assert.FileExists(t, rijksPath)
	assert.Empty(t, gotMet.DerivativePaths, "Toggling MetMuseum framing MUST invalidate MetMuseum derivatives")
	_, statErr := os.Stat(metPath)
	assert.True(t, os.IsNotExist(statErr), "MetMuseum derivative file must be deleted on invalidation")

	// 3. Disable MuseumFraming for MetMuseum again: reverse check must catch removal of MuseumFraming:MetMuseum.
	metImgReprocessed := gotMet
	metImgReprocessed.FilePath = metPath
	metImgReprocessed.DerivativePaths = map[string]string{"3440x1440": metPath}
	require.NoError(t, os.WriteFile(metPath, []byte("met-framed"), 0644))
	require.True(t, store.replace(metImgReprocessed))

	cfg.SetMuseumFraming("MetMuseum", false)
	store.Sync(100, cfg.BuildProcessingFlags(), active)
	require.True(t, store.WaitTimeout(5*time.Second))

	gotMet, _ = store.GetByID("MetMuseum_1")
	assert.Empty(t, gotMet.DerivativePaths, "Disabling MetMuseum framing must also invalidate MetMuseum derivatives")
}

func TestVirtualFraming_GlobalSettingsInvalidateDerivatives(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(cfg *Config)
	}{
		{
			name:   "ToggleVirtualFramingFallback",
			mutate: func(cfg *Config) { cfg.VirtualFramingFallback = false },
		},
		{
			name:   "ToggleVirtualWallColor",
			mutate: func(cfg *Config) { cfg.VirtualWallColor = WallNeutral },
		},
		{
			name:   "ToggleVirtualPaperMatting",
			mutate: func(cfg *Config) { cfg.VirtualPaperMatting = false },
		},
		{
			name:   "ChangeVirtualFrameSize",
			mutate: func(cfg *Config) { cfg.VirtualFrameSize = 0.70 },
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ResetConfig()
			cfg := GetConfig(NewMockPreferences())

			tmpDir := t.TempDir()
			fm := NewFileManager(tmpDir)
			store := NewImageStore()
			store.SetAsyncSave(false)
			store.SetFileManager(fm, filepath.Join(tmpDir, "cache.json"))

			derivPath := filepath.Join(tmpDir, "fitted", "quality", "standard", "3440x1440", "MetMuseum_1.jpg")
			require.NoError(t, os.MkdirAll(filepath.Dir(derivPath), 0755))
			require.NoError(t, os.WriteFile(derivPath, []byte("old-framed"), 0644))

			img := provider.Image{
				ID:              "MetMuseum_1",
				Provider:        "MetMuseum",
				SourceQueryID:   "q1",
				FilePath:        derivPath,
				ProcessingFlags: cfg.BuildProcessingFlags(),
				DerivativePaths: map[string]string{"3440x1440": derivPath},
			}
			createMasterFile(t, fm, img.ID)
			require.True(t, store.Add(img))

			tc.mutate(cfg)
			store.Sync(100, cfg.BuildProcessingFlags(), map[string]bool{"q1": true})
			require.True(t, store.WaitTimeout(5*time.Second))

			got, exists := store.GetByID(img.ID)
			require.True(t, exists)
			assert.Empty(t, got.DerivativePaths)
			assert.Empty(t, got.FilePath)
			_, statErr := os.Stat(derivPath)
			assert.True(t, os.IsNotExist(statErr), "Derivative file must be removed by DeleteDerivativesBatch")
		})
	}
}

func TestVirtualFraming_StoreReplaceWakesWaitForImagesAndUpdateChannel(t *testing.T) {
	tmpDir := t.TempDir()
	fm := NewFileManager(tmpDir)
	store := NewImageStore()
	store.SetAsyncSave(false)
	store.SetFileManager(fm, filepath.Join(tmpDir, "cache.json"))

	img := provider.Image{
		ID:              "MetMuseum_42",
		SourceQueryID:   "q1",
		FilePath:        filepath.Join(tmpDir, "fitted", "MetMuseum_42.jpg"),
		ProcessingFlags: map[string]bool{"FrameFallback": true},
		DerivativePaths: map[string]string{"3440x1440": filepath.Join(tmpDir, "fitted", "MetMuseum_42.jpg")},
	}
	createMasterFile(t, fm, img.ID)
	require.True(t, store.Add(img))

	// Invalidate all derivatives: store still has 1 shell record, 0 usable derivatives.
	store.Sync(100, map[string]bool{"FrameFallback": false}, map[string]bool{"q1": true})
	require.True(t, store.WaitTimeout(5*time.Second))
	require.Equal(t, 1, store.Count())
	require.Equal(t, 0, store.GetBucketSize("3440x1440"))

	shortCtx, cancelShort := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancelShort()
	assert.ErrorIs(t, store.WaitForImages(shortCtx), context.DeadlineExceeded,
		"WaitForImages must wait when store only contains invalidated records with empty derivatives")

	updateCh := store.GetUpdateChannel()
	waitDone := make(chan error, 1)
	waitCtx, cancelWait := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancelWait()
	go func() {
		waitDone <- store.WaitForImages(waitCtx)
	}()

	time.Sleep(25 * time.Millisecond)

	regenerated := provider.Image{
		ID:              "MetMuseum_42",
		SourceQueryID:   "q1",
		FilePath:        filepath.Join(tmpDir, "fitted", "MetMuseum_42_unframed.jpg"),
		ProcessingFlags: map[string]bool{"FrameFallback": false},
		DerivativePaths: map[string]string{"3440x1440": filepath.Join(tmpDir, "fitted", "MetMuseum_42_unframed.jpg")},
	}
	require.True(t, store.replace(regenerated))

	select {
	case err := <-waitDone:
		assert.NoError(t, err, "store.replace() with regenerated derivatives must unblock WaitForImages")
	case <-time.After(1 * time.Second):
		t.Fatal("timed out waiting for WaitForImages after store.replace()")
	}

	select {
	case <-updateCh:
	default:
		t.Fatal("store.replace() must close updateCh so MonitorController wakes from WaitingForImages")
	}
}

func TestVirtualFraming_EndToEndRefreshHealsCachedMastersWithoutNetwork(t *testing.T) {
	ResetConfig()
	prefs := NewMockPreferences()
	cfg := GetConfig(prefs)
	cfg.SetEditionPolicy(EditionPolicy{Lite: false})
	cfg.SetSmartFit(true)
	cfg.SetSmartFitMode(SmartFitNormal)
	cfg.SetFaceCropEnabled(false)
	cfg.SetFaceBoostEnabled(false)
	cfg.SetVirtualFramingMode(FramingAggressive)

	// Single active museum query already on page 2 (returns 0 remote items),
	// proving RefreshImagesAndPulse heals local cached masters without network downloads.
	qID, err := cfg.AddProviderQuery("Highlights", "highlights", "MetMuseum", true, false)
	require.NoError(t, err)
	for _, q := range cfg.GetQueries() {
		if q.ID != qID {
			_ = cfg.DisableImageQuery(q.ID)
		}
	}

	tmpDir := t.TempDir()
	fm := NewFileManager(tmpDir)
	require.NoError(t, fm.EnsureDirs())

	store := NewImageStore()
	store.SetAsyncSave(false)
	store.SetFileManager(fm, filepath.Join(tmpDir, "cache.json"))

	portraitID := "MetMuseum_portrait"
	landscapeID := "MetMuseum_landscape"

	portraitMaster, err := fm.GetMasterPath(portraitID, ".jpg")
	require.NoError(t, err)
	require.NoError(t, imaging.Save(imaging.New(2000, 3000, color.NRGBA{R: 180, G: 60, B: 60, A: 255}), portraitMaster))

	landscapeMaster, err := fm.GetMasterPath(landscapeID, ".jpg")
	require.NoError(t, err)
	require.NoError(t, imaging.Save(imaging.New(1920, 1080, color.NRGBA{R: 40, G: 110, B: 170, A: 255}), landscapeMaster))

	mockOS := new(MockOS)
	mon := Monitor{ID: 0, Name: "Primary", Rect: image.Rect(0, 0, 1920, 1080), Primary: true}
	mockOS.On("GetMonitors").Return([]Monitor{mon}, nil)
	mockOS.On("GetDesktopDimension").Return(1920, 1080, nil).Maybe()
	mockOS.On("Stat", mock.Anything).Return(nil, nil).Maybe()

	var appliedMu sync.Mutex
	var appliedPaths []string
	mockOS.On("SetWallpaper", mock.Anything, 0).Run(func(args mock.Arguments) {
		appliedMu.Lock()
		appliedPaths = append(appliedPaths, args.String(0))
		appliedMu.Unlock()
	}).Return(nil)

	mockPM := new(MockPluginManager)
	mockPM.On("RebuildTrayMenu").Return().Maybe()
	mockPM.On("NotifyUser", mock.Anything, mock.Anything).Return().Maybe()

	emptyProv := new(MockImageProvider)
	emptyProv.On("ID").Return("MetMuseum")
	emptyProv.On("Type").Return(provider.TypeMuseum).Maybe()
	emptyProv.On("FetchImages", mock.Anything, "highlights", mock.Anything).Return([]provider.Image{}, nil)

	baseProc := NewSmartImageProcessor(mockOS, cfg, nil)
	framer := NewVirtualFramer(baseProc, cfg)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	wp := &Plugin{
		ctx:                ctx,
		cfg:                cfg,
		os:                 mockOS,
		fm:                 fm,
		store:              store,
		manager:            mockPM,
		imgProcessor:       framer,
		downloadedDir:      tmpDir,
		providers:          map[string]provider.ImageProvider{"MetMuseum": emptyProv},
		Monitors:           make(map[int]*MonitorController),
		queryPages:         map[string]*util.SafeCounter{qID: util.NewSafeIntWithValue(2)},
		queryContexts:      make(map[string]context.Context),
		queryCancelFuncs:   make(map[string]context.CancelFunc),
		fetchingInProgress: util.NewSafeBool(),
	}

	pipeline := NewPipeline(ctx, cfg, store, wp.ProcessImageJob, nil, nil)
	wp.pipeline = pipeline
	wp.jobSubmitter = pipeline
	pipeline.Start(2)
	defer pipeline.Stop()

	portraitProcessed, err := wp.ProcessImageJob(ctx, DownloadJob{
		Ctx:   ctx,
		Image: provider.Image{ID: portraitID, Provider: "MetMuseum", SourceQueryID: qID},
	})
	require.NoError(t, err)
	require.True(t, portraitProcessed.ProcessingFlags["VirtualFramed:1920x1080"])
	portraitDerivPath := portraitProcessed.DerivativePaths["1920x1080"]
	require.FileExists(t, portraitDerivPath)
	require.True(t, store.Add(portraitProcessed))

	landscapeProcessed, err := wp.ProcessImageJob(ctx, DownloadJob{
		Ctx:   ctx,
		Image: provider.Image{ID: landscapeID, Provider: "MetMuseum", SourceQueryID: qID},
	})
	require.NoError(t, err)
	assert.False(t, landscapeProcessed.ProcessingFlags["VirtualFramed:1920x1080"])
	require.True(t, store.Add(landscapeProcessed))

	mc := NewMonitorController(0, mon, store, fm, mockOS, cfg, framer)
	mc.ClaimImage = wp.claimImage
	mc.State.CurrentID = portraitID
	mc.State.CurrentImage = portraitProcessed
	wp.claimImage(0, portraitID, true)
	wp.Monitors[0] = mc
	go mc.Run(ctx)

	// User unchecks "Download & Frame Mismatched Images" and clicks Apply Changes!
	cfg.VirtualFramingFallback = false
	wp.RefreshImagesAndPulse()

	require.Eventually(t, func() bool {
		mc.mu.RLock()
		curID := mc.State.CurrentImage.ID
		mc.mu.RUnlock()
		return curID == landscapeID
	}, 5*time.Second, 25*time.Millisecond, "Monitor 0 must refresh away from invalidated framed portrait to unframed landscape")

	_, statErr := os.Stat(portraitDerivPath)
	assert.True(t, os.IsNotExist(statErr), "Framed portrait derivative file must be deleted when VirtualFramingFallback is turned off")

	bucket := store.GetIDsForResolution("1920x1080")
	assert.Equal(t, []string{landscapeID}, bucket)

	portraitAfter, ok := store.GetByID(portraitID)
	require.True(t, ok)
	assert.True(t, portraitAfter.ProcessingFlags["incompatible:1920x1080"], "Incompatible portrait must retain incompatible:1920x1080 tag")

	appliedMu.Lock()
	defer appliedMu.Unlock()
	require.NotEmpty(t, appliedPaths)
}

func TestVirtualFraming_AsyncSaveAndHealConcurrentMapRace(t *testing.T) {
	ResetConfig()
	cfg := GetConfig(NewMockPreferences())
	cfg.SetEditionPolicy(EditionPolicy{Lite: false})
	cfg.SetSmartFit(true)
	cfg.SetSmartFitMode(SmartFitNormal)
	cfg.SetFaceCropEnabled(false)
	cfg.SetFaceBoostEnabled(false)
	cfg.VirtualFramingFallback = false
	cfg.SetMuseumFraming("NationalPalaceMuseum", true)
	var qNPM string
	for _, q := range cfg.GetQueries() {
		if q.Provider == "NationalPalaceMuseum" {
			qNPM = q.ID
			break
		}
	}
	require.NotEmpty(t, qNPM)
	require.NoError(t, cfg.EnableImageQuery(qNPM))

	tmpDir := t.TempDir()
	fm := NewFileManager(tmpDir)
	require.NoError(t, fm.EnsureDirs())

	store := NewImageStore()
	store.SetAsyncSave(true)
	store.SetDebounceDuration(2 * time.Millisecond)
	store.SetFileManager(fm, filepath.Join(tmpDir, "cache.json"))

	mockOS := new(MockOS)
	monitors := []Monitor{
		{ID: 0, Name: "Ultrawide", Rect: image.Rect(0, 0, 640, 270), Primary: true},
		{ID: 1, Name: "Portrait", Rect: image.Rect(0, 0, 300, 480)},
	}
	mockOS.On("GetMonitors").Return(monitors, nil)
	mockOS.On("GetDesktopDimension").Return(640, 270, nil).Maybe()

	baseProc := NewSmartImageProcessor(mockOS, cfg, nil)
	framer := NewVirtualFramer(baseProc, cfg)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	wp := &Plugin{
		ctx:                ctx,
		cfg:                cfg,
		os:                 mockOS,
		fm:                 fm,
		store:              store,
		imgProcessor:       framer,
		downloadedDir:      tmpDir,
		providers:          map[string]provider.ImageProvider{},
		Monitors:           make(map[int]*MonitorController),
		queryPages:         make(map[string]*util.SafeCounter),
		queryContexts:      make(map[string]context.Context),
		queryCancelFuncs:   make(map[string]context.CancelFunc),
		fetchingInProgress: util.NewSafeBool(),
	}

	pipeline := NewPipeline(ctx, cfg, store, wp.ProcessImageJob, nil, nil)
	wp.pipeline = pipeline
	wp.jobSubmitter = pipeline
	pipeline.Start(4)
	defer pipeline.Stop()

	for i := 0; i < 7; i++ {
		id := filepath.Base(filepath.Join("x", "NationalPalaceMuseum_"+string(rune('A'+i))))
		masterPath, err := fm.GetMasterPath(id, ".jpg")
		require.NoError(t, err)
		require.NoError(t, imaging.Save(imaging.New(700, 900, color.NRGBA{R: 120, G: 90, B: 60, A: 255}), masterPath))

		store.Add(provider.Image{
			ID:              id,
			Provider:        "NationalPalaceMuseum",
			SourceQueryID:   qNPM,
			ProcessingFlags: map[string]bool{"SmartFit": true}, // mismatched so Sync invalidates all 7
			DerivativePaths: map[string]string{"640x270": filepath.Join(tmpDir, id+".jpg")},
		})
	}

	// Invalidate all 7 NPM images (triggers async SaveCache timer) and concurrently heal + read store
	wp.syncStoreWithConfig()
	require.True(t, store.WaitTimeout(5*time.Second))

	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 40; i++ {
			_, _ = store.GetByID("NationalPalaceMuseum_A")
			_ = store.List()
			time.Sleep(2 * time.Millisecond)
		}
	}()

	wp.healMissingStoreDerivatives(ctx, store, nil)

	require.Eventually(t, func() bool {
		return store.GetBucketSize("640x270") == 7 && store.GetBucketSize("300x480") == 7
	}, 10*time.Second, 25*time.Millisecond)
	<-done
	time.Sleep(10 * time.Millisecond) // allow final debounced SaveCache to finish before TempDir cleanup
}

func TestVirtualFraming_PerMuseumFramingDoesNotLeakMismatchedCropsToOtherProviders(t *testing.T) {
	// Reproduces the exact MetMuseum_50799 (2978x3722 portrait) bug:
	// Global VirtualFramingFallback is OFF, NPM MuseumFraming is ON, MetMuseum MuseumFraming is OFF.
	// On a 3440x1440 + 1600x2560 setup:
	// - NPM portrait MUST be framed for both 3440x1440 and 1600x2560.
	// - MetMuseum portrait MUST ONLY fit 1600x2560 and MUST be rejected/tagged incompatible:3440x1440
	//   instead of sneaking past VirtualFramer.CheckCompatibility and getting chopped to 3440x1440!
	ResetConfig()
	cfg := GetConfig(NewMockPreferences())
	cfg.SetSmartFit(true)
	cfg.SetSmartFitMode(SmartFitNormal)
	cfg.SetFaceCropEnabled(false)
	cfg.SetFaceBoostEnabled(false)
	cfg.VirtualFramingFallback = false
	cfg.SetMuseumFraming("NationalPalaceMuseum", true)
	cfg.SetMuseumFraming("MetMuseum", false)

	tmpDir := t.TempDir()
	fm := NewFileManager(tmpDir)
	require.NoError(t, fm.EnsureDirs())

	mockOS := new(MockOS)
	// 1/5 scale of 3440x1440 (688x288) and 1600x2560 (320x512): identical aspect ratios, 25x faster under -race
	monitors := []Monitor{
		{ID: 0, Name: "Ultrawide", Rect: image.Rect(0, 0, 688, 288), Primary: true},
		{ID: 1, Name: "Portrait", Rect: image.Rect(0, 0, 320, 512)},
	}
	mockOS.On("GetMonitors").Return(monitors, nil)
	mockOS.On("GetDesktopDimension").Return(688, 288, nil).Maybe()

	baseProc := NewSmartImageProcessor(mockOS, cfg, nil)
	framer := NewVirtualFramer(baseProc, cfg)

	wp := &Plugin{
		ctx:           context.Background(),
		cfg:           cfg,
		os:            mockOS,
		fm:            fm,
		store:         NewImageStore(),
		imgProcessor:  framer,
		downloadedDir: tmpDir,
	}

	npmMaster, err := fm.GetMasterPath("NationalPalaceMuseum_1831", ".jpg")
	require.NoError(t, err)
	require.NoError(t, imaging.Save(imaging.New(720, 1080, color.NRGBA{R: 150, G: 110, B: 70, A: 255}), npmMaster))

	metMaster, err := fm.GetMasterPath("MetMuseum_50799", ".jpg")
	require.NoError(t, err)
	require.NoError(t, imaging.Save(imaging.New(720, 900, color.NRGBA{R: 180, G: 140, B: 50, A: 255}), metMaster))

	npmRes, err := wp.ProcessImageJob(context.Background(), DownloadJob{
		Ctx:   context.Background(),
		Image: provider.Image{ID: "NationalPalaceMuseum_1831", Provider: "NationalPalaceMuseum"},
	})
	require.NoError(t, err)
	assert.Contains(t, npmRes.DerivativePaths, "688x288", "NPM portrait should be framed onto 688x288")
	assert.Contains(t, npmRes.DerivativePaths, "320x512", "NPM portrait should be framed onto 320x512")
	assert.True(t, npmRes.ProcessingFlags["VirtualFramed:688x288"])

	metRes, err := wp.ProcessImageJob(context.Background(), DownloadJob{
		Ctx:   context.Background(),
		Image: provider.Image{ID: "MetMuseum_50799", Provider: "MetMuseum"},
	})
	require.NoError(t, err)
	assert.Contains(t, metRes.DerivativePaths, "320x512", "Met portrait should naturally fit 320x512 portrait monitor")
	assert.NotContains(t, metRes.DerivativePaths, "688x288", "Met portrait MUST NOT get cropped onto 688x288 ultrawide")
	assert.True(t, metRes.ProcessingFlags["incompatible:688x288"], "Met portrait must be tagged incompatible:688x288")
}

func TestVirtualFramingMode_BalancedVsAggressiveGeometryAndPersistence(t *testing.T) {
	// 1. Persistence, reload, out-of-range clamping, and legacy JSON migration
	ResetConfig()
	prefs := NewMockPreferences()
	cfg := GetConfig(prefs)
	assert.Equal(t, FramingBalanced, cfg.GetVirtualFramingMode(), "Fresh config must default to Balanced")
	assert.Equal(t, "Unknown", VirtualFramingMode(99).String())

	cfg.SetVirtualFramingMode(FramingAggressive)
	ResetConfig()
	reloaded := GetConfig(prefs)
	assert.Equal(t, FramingAggressive, reloaded.GetVirtualFramingMode())
	assert.True(t, reloaded.BuildProcessingFlags()["FrameAggressive"])
	assert.False(t, reloaded.BuildProcessingFlags()["FrameBalanced"])

	reloaded.SetVirtualFramingMode(FramingOff)
	ResetConfig()
	reloadedOff := GetConfig(prefs)
	assert.Equal(t, FramingOff, reloadedOff.GetVirtualFramingMode())
	assert.False(t, reloadedOff.BuildProcessingFlags()["FrameFallback"])

	// Clamp invalid mode to Balanced
	reloadedOff.SetVirtualFramingMode(VirtualFramingMode(-5))
	assert.Equal(t, FramingBalanced, reloadedOff.GetVirtualFramingMode())
	reloadedOff.VirtualFramingMode = VirtualFramingMode(99)
	assert.Equal(t, FramingBalanced, reloadedOff.GetVirtualFramingMode())

	// Legacy JSON without virtual_framing_mode_set migrates true -> Balanced and false -> Off
	legacyPrefsTrue := NewMockPreferences()
	legacyPrefsTrue.SetString(WallhavenConfigPrefKey, `{"virtual_frame_size":0.85,"virtual_framing_fallback":true}`)
	ResetConfig()
	assert.Equal(t, FramingBalanced, GetConfig(legacyPrefsTrue).GetVirtualFramingMode())

	legacyPrefsFalse := NewMockPreferences()
	legacyPrefsFalse.SetString(WallhavenConfigPrefKey, `{"virtual_frame_size":0.85,"virtual_framing_fallback":false}`)
	ResetConfig()
	assert.Equal(t, FramingOff, GetConfig(legacyPrefsFalse).GetVirtualFramingMode())

	// 2. Geometry checks on Dual Monitor: 3440x1440 (21:9 ultrawide) + 1600x2560 (10:16 portrait)
	defTuning := DefaultTuningConfig()
	assert.False(t, canRescueWithFraming(FramingBalanced, defTuning, 0, 100, 3440, 1440))
	assert.False(t, canRescueWithFraming(VirtualFramingMode(99), defTuning, 2000, 2000, 3440, 1440))
	assert.False(t, canRescueWithFraming(FramingBalanced, defTuning, 4000, 400, 1920, 1080), "Extreme 10:1 ribbon (<52% fill) should be skipped in Balanced")

	ResetConfig()
	dualCfg := GetConfig(NewMockPreferences())
	dualCfg.SetSmartFit(true)
	dualCfg.SetSmartFitMode(SmartFitNormal)
	dualCfg.SetVirtualFramingMode(FramingBalanced)
	// Enable Always Frame on NPM to verify it never leaks opposite-orientation Favorites/Met images in Balanced mode!
	dualCfg.SetMuseumFraming("NationalPalaceMuseum", true)

	mockOS := new(MockOS)
	mockOS.On("GetMonitors").Return([]Monitor{
		{ID: 0, Name: "Ultrawide", Rect: image.Rect(0, 0, 3440, 1440), Primary: true},
		{ID: 1, Name: "Portrait", Rect: image.Rect(3440, 0, 5040, 2560)},
	}, nil)

	baseProc := NewSmartImageProcessor(mockOS, dualCfg, nil)
	framer := NewVirtualFramer(baseProc, dualCfg)
	wp := &Plugin{cfg: dualCfg, os: mockOS, imgProcessor: framer}

	// A. 4:3 Landscape (3600x2700): Balanced frames on Ultrawide, rejects on Portrait!
	assert.NoError(t, wp.isCompatibleWithMonitor("MetMuseum", 3600, 2700, 3440, 1440))
	assert.Error(t, wp.isCompatibleWithMonitor("MetMuseum", 3600, 2700, 1600, 2560))

	// B. Panorama Favorite (5600x2604): Balanced fits/frames on Ultrawide, rejects on Portrait!
	assert.NoError(t, wp.isCompatibleWithMonitor("Favorites", 5600, 2604, 3440, 1440))
	assert.Error(t, wp.isCompatibleWithMonitor("Favorites", 5600, 2604, 1600, 2560))

	// C. Near-Square (3600x3636, shapeFit=0.414 on 21.5:9, 0.557 on 16:9, 0.631 on 10:16):
	// Balanced rejects on 21.5:9 ultrawide (<0.52), frames on 16:9 (>=0.52), and fits Portrait!
	assert.Error(t, wp.isCompatibleWithMonitor("MetMuseum", 3600, 3636, 3440, 1440))
	assert.NoError(t, wp.isCompatibleWithMonitor("MetMuseum", 3600, 3636, 2560, 1440))
	assert.NoError(t, wp.isCompatibleWithMonitor("MetMuseum", 3600, 3636, 1600, 2560))

	// D. Vertical Scroll (3500x8750, 1:2.5): Balanced rejects on Ultrawide, fits Portrait!
	assert.Error(t, wp.isCompatibleWithMonitor("MetMuseum", 3500, 8750, 3440, 1440))
	assert.NoError(t, wp.isCompatibleWithMonitor("MetMuseum", 3500, 8750, 1600, 2560))

	// E. Aggressive mode loosens shapeFit to 0.28 (rescuing squares & 3:4 portraits on ultrawide and panoramas on portrait,
	// while blocking extreme <0.28 1:2.5 vertical scroll ribbons on ultrawide)!
	dualCfg.SetVirtualFramingMode(FramingAggressive)
	assert.NoError(t, wp.isCompatibleWithMonitor("Favorites", 5600, 2604, 1600, 2560))
	assert.NoError(t, wp.isCompatibleWithMonitor("MetMuseum", 3600, 3636, 3440, 1440))
	assert.NoError(t, wp.isCompatibleWithMonitor("MetMuseum", 4500, 6000, 3440, 1440))
	assert.Error(t, wp.isCompatibleWithMonitor("MetMuseum", 3500, 8750, 3440, 1440), "Extreme 1:2.5 vertical scroll (shapeFit 0.167 < 0.28) must not render as a postage-stamp ribbon on ultrawide")
	// Undersized images are NEVER rescued even in Aggressive mode!
	assert.Error(t, wp.isCompatibleWithMonitor("StatensMuseumForKunst", 1600, 1072, 3440, 1440))

	// F. Explicit FrameOverrideForceOn / FrameOverrideForceOff in FitImage
	sample := imaging.New(800, 600, color.NRGBA{R: 120, G: 80, B: 60, A: 255})
	_, err := framer.FitImage(context.Background(), sample, 3440, 1440, provider.TuningOptions{FrameOverride: provider.FrameOverrideForceOn})
	assert.NoError(t, err)
	_, err = framer.FitImage(context.Background(), sample, 800, 600, provider.TuningOptions{FrameOverride: provider.FrameOverrideForceOff})
	assert.NoError(t, err)
}

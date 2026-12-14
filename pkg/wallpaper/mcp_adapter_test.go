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
	"github.com/dixieflatline76/Spice/v3/util"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

type spyFavoriter struct {
	mu   sync.Mutex
	favs map[string]bool
	err  error
}

func newSpyFavoriter() *spyFavoriter {
	return &spyFavoriter{favs: make(map[string]bool)}
}

func (s *spyFavoriter) AddFavorite(img provider.Image) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return s.err
	}
	s.favs[img.ID] = true
	return nil
}

func (s *spyFavoriter) RemoveFavorite(img provider.Image) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return s.err
	}
	delete(s.favs, img.ID)
	return nil
}

func (s *spyFavoriter) IsFavorited(img provider.Image) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.favs[img.ID]
}

func (s *spyFavoriter) GetSourceQueryID() string {
	return FavoritesQueryID
}

func TestMCPAdapter_LiteEditionBlocksAllOperations(t *testing.T) {
	ResetConfig()
	liteCfg := newConfig(NewMockPreferences(), EditionPolicy{Lite: true})
	liteWP := &Plugin{
		cfg:      liteCfg,
		Monitors: make(map[int]*MonitorController),
	}

	assert.False(t, liteWP.IsMCPAllowed())
	assert.Empty(t, liteWP.GetMCPState().Displays)
	assert.ErrorIs(t, liteWP.NextWallpaper(-1), ErrEditionLimit)
	assert.ErrorIs(t, liteWP.PreviousWallpaper(-1), ErrEditionLimit)
	assert.ErrorIs(t, liteWP.ShuffleWallpapers(-1), ErrEditionLimit)
	assert.ErrorIs(t, liteWP.SetRotationPaused(-1, true), ErrEditionLimit)
	assert.ErrorIs(t, liteWP.SetFocusMode(true), ErrEditionLimit)

	_, _, err := liteWP.SetFavoriteWallpaper(0, nil)
	assert.ErrorIs(t, err, ErrEditionLimit)

	_, err = liteWP.BlockCurrentWallpaper(0)
	assert.ErrorIs(t, err, ErrEditionLimit)

	_, err = liteWP.TuneCurrentWallpaper(0, nil, "center")
	assert.ErrorIs(t, err, ErrEditionLimit)
}

func TestMCPAdapter_FullEditionActorCommandsAndValidation(t *testing.T) {
	tmpDir := t.TempDir()
	fm := NewFileManager(tmpDir)
	require.NoError(t, fm.EnsureDirs())

	store := NewImageStore()
	store.SetAsyncSave(false)
	store.SetFileManager(fm, filepath.Join(tmpDir, "cache.json"))

	monitors := []Monitor{
		{ID: 0, Name: "Ultrawide", DevicePath: "dev-0", Rect: image.Rect(0, 0, 688, 288), Primary: true},
		{ID: 1, Name: "Portrait", DevicePath: "dev-1", Rect: image.Rect(688, 0, 1008, 512)},
	}
	recOS := newRecordingOS(monitors)

	ResetConfig()
	fullCfg := newConfig(NewMockPreferences(), EditionPolicy{Lite: false})
	fullCfg.SetSmartFit(true)
	fullCfg.SetSmartFitMode(SmartFitNormal)
	fullCfg.SetVirtualFramingMode(FramingBalanced)
	fullCfg.SetWallpaperChangeFrequency(Frequency(15))

	mgr := new(MockPluginManager)
	mgr.On("RebuildTrayMenu").Return().Maybe()
	mgr.On("NotifyUser", mock.Anything, mock.Anything).Return().Maybe()

	favSpy := newSpyFavoriter()
	fullProc := NewVirtualFramer(NewSmartImageProcessor(recOS, fullCfg, nil), fullCfg)

	wp := &Plugin{
		cfg:                fullCfg,
		os:                 recOS,
		fm:                 fm,
		store:              store,
		manager:            mgr,
		imgProcessor:       fullProc,
		favoriter:          favSpy,
		providers:          make(map[string]provider.ImageProvider),
		Monitors:           make(map[int]*MonitorController),
		shownImages:        make(map[int]string),
		queryPages:         make(map[string]*util.SafeCounter),
		queryContexts:      make(map[string]context.Context),
		queryCancelFuncs:   make(map[string]context.CancelFunc),
		fetchingInProgress: util.NewSafeBool(),
		gateSuppressed:     util.NewSafeBoolWithValue(false),
		interrupt:          util.NewSafeBoolWithValue(false),
		downloadWaitGroup:  &sync.WaitGroup{},
	}
	require.True(t, wp.IsMCPAllowed())

	// Seed valid masters + derivatives for 688x288 and 320x512
	derivBase := filepath.Join(tmpDir, FittedRootDir, QualityDir, StandardDir)
	require.NoError(t, os.MkdirAll(filepath.Join(derivBase, "688x288"), 0755))
	require.NoError(t, os.MkdirAll(filepath.Join(derivBase, "320x512"), 0755))

	wide1ID := "Wallhaven_mcp1"
	wide2ID := "Wallhaven_mcp2"
	art1ID := "MetMuseum_mcp_portrait"
	for _, item := range []struct {
		id     string
		mw, mh int
		res    string
		dw, dh int
	}{
		{wide1ID, 720, 405, "688x288", 688, 288},
		{wide2ID, 720, 405, "688x288", 688, 288},
		{art1ID, 400, 640, "320x512", 320, 512},
	} {
		masterPath, err := fm.GetMasterPath(item.id, ".jpg")
		require.NoError(t, err)
		require.NoError(t, imaging.Save(createNoisyImage(item.mw, item.mh), masterPath))
		derivPath := filepath.Join(derivBase, item.res, item.id+".jpg")
		require.NoError(t, imaging.Save(imaging.New(item.dw, item.dh, color.NRGBA{R: 90, G: 110, B: 130, A: 255}), derivPath))
		img := provider.Image{
			ID:              item.id,
			Provider:        "Wallhaven",
			Title:           item.id,
			Attribution:     "Artist",
			ViewURL:         "https://example.com/" + item.id,
			Width:           item.mw,
			Height:          item.mh,
			FilePath:        derivPath,
			DerivativePaths: map[string]string{item.res: derivPath, "primary": derivPath},
			ProcessingFlags: fullCfg.BuildProcessingFlags(),
		}
		require.True(t, store.Add(img))
	}

	for _, m := range monitors {
		mc := NewMonitorController(m.ID, m, store, fm, recOS, fullCfg, fullProc)
		mc.IsGateSuppressed = wp.IsGateSuppressed
		mc.ClaimImage = wp.claimImage
		mc.Start()
		defer mc.Stop()
		wp.Monitors[m.ID] = mc
	}

	// 1. Advance all displays via NextWallpaper(-1) and inspect GetMCPState()
	require.NoError(t, wp.NextWallpaper(-1))
	require.Eventually(t, func() bool {
		st := wp.GetMCPState()
		return len(st.Displays) == 2 && st.Displays[0].WallpaperID != "" && st.Displays[1].WallpaperID != ""
	}, 3*time.Second, 10*time.Millisecond)

	snap := wp.GetMCPState()
	assert.Equal(t, 15, snap.FrequencyMinutes)
	assert.Equal(t, "Quality", snap.SmartFitMode)
	assert.Equal(t, 1, snap.Displays[0].DisplayNumber)
	assert.Equal(t, 2, snap.Displays[1].DisplayNumber)

	// Out-of-range monitor ID validation
	assert.Error(t, wp.NextWallpaper(9))
	assert.Error(t, wp.PreviousWallpaper(9))
	assert.Error(t, wp.ShuffleWallpapers(9))
	assert.Error(t, wp.SetRotationPaused(9, true))
	_, _, err := wp.SetFavoriteWallpaper(9, nil)
	assert.Error(t, err)
	_, err = wp.BlockCurrentWallpaper(9)
	assert.Error(t, err)
	_, err = wp.TuneCurrentWallpaper(9, nil, "center")
	assert.Error(t, err)

	// 2. NextWallpaper(0), PreviousWallpaper(0), ShuffleWallpapers(-1)
	firstOn0 := snap.Displays[0].WallpaperID
	require.NoError(t, wp.NextWallpaper(0))
	require.Eventually(t, func() bool {
		return wp.GetMCPState().Displays[0].WallpaperID != firstOn0
	}, 3*time.Second, 10*time.Millisecond)

	require.NoError(t, wp.PreviousWallpaper(0))
	require.Eventually(t, func() bool {
		return wp.GetMCPState().Displays[0].WallpaperID == firstOn0
	}, 3*time.Second, 10*time.Millisecond)

	require.NoError(t, wp.ShuffleWallpapers(-1))
	require.NoError(t, wp.ShuffleWallpapers(0))

	// 3. SetRotationPaused (targeted & all displays)
	require.NoError(t, wp.SetRotationPaused(1, true))
	require.Eventually(t, func() bool { return wp.IsMonitorPaused(1) }, 2*time.Second, 5*time.Millisecond)
	assert.False(t, wp.IsMonitorPaused(0))

	wp.gate = &ActivityGate{wp: wp, engaged: true}
	wp.gateSuppressed.Set(true)
	require.NoError(t, wp.SetRotationPaused(-1, false))
	assert.False(t, wp.gate.IsEngaged())
	assert.False(t, wp.IsGateSuppressed())
	require.Eventually(t, func() bool { return !wp.IsMonitorPaused(1) }, 2*time.Second, 5*time.Millisecond)

	// 4. SetFavoriteWallpaper (toggle & idempotent target)
	newFav, favID, err := wp.SetFavoriteWallpaper(0, nil)
	require.NoError(t, err)
	assert.True(t, newFav)
	assert.Equal(t, firstOn0, favID)

	// Idempotent call requesting favorited=true when already true
	wantTrue := true
	stillFav, _, err := wp.SetFavoriteWallpaper(0, &wantTrue)
	require.NoError(t, err)
	assert.True(t, stillFav)

	// Explicit unfavorite
	wantFalse := false
	unFav, _, err := wp.SetFavoriteWallpaper(0, &wantFalse)
	require.NoError(t, err)
	assert.False(t, unFav)

	// 5. TuneCurrentWallpaper (virtual frame + crop anchors + validation + lockFrame protection)
	_, err = wp.TuneCurrentWallpaper(0, nil, "")
	assert.Error(t, err, "TuneCurrentWallpaper with neither virtual_frame nor anchor must fail validation")

	_, err = wp.TuneCurrentWallpaper(0, nil, "invalid_direction")
	assert.Error(t, err, "TuneCurrentWallpaper with invalid anchor name must fail validation")

	frameOn := true
	summary, err := wp.TuneCurrentWallpaper(0, &frameOn, "top_left")
	require.NoError(t, err)
	assert.Contains(t, summary, "Display 1")
	require.Eventually(t, func() bool {
		st := wp.GetMCPState()
		return st.Displays[0].VirtualFramed && st.Displays[0].CropAnchor == "TopLeft"
	}, 5*time.Second, 20*time.Millisecond)

	// All remaining anchor names parse cleanly
	for _, a := range []string{"auto", "default", "top", "up", "top_right", "topright", "topleft", "left", "center", "middle", "right", "bottom_left", "bottomleft", "bottom", "down", "bottom_right", "bottomright"} {
		_, tuneErr := parseMCPCropAnchor(a)
		assert.NoError(t, tuneErr, "anchor %s", a)
	}

	// lockFrame protection: 5:4 artwork on 688x288 cannot have virtual_frame forced off in Quality mode
	lockedID := "MetMuseum_locked5x4"
	lockedMaster, err := fm.GetMasterPath(lockedID, ".jpg")
	require.NoError(t, err)
	require.NoError(t, imaging.Save(createNoisyImage(800, 640), lockedMaster))
	lockedDeriv := filepath.Join(derivBase, "688x288", lockedID+".jpg")
	require.NoError(t, imaging.Save(createNoisyImage(688, 288), lockedDeriv))
	lockedFlags := fullCfg.BuildProcessingFlags()
	lockedFlags["VirtualFramed:688x288"] = true
	lockedImg := provider.Image{
		ID:              lockedID,
		Provider:        "MetMuseum",
		Width:           800,
		Height:          640,
		FilePath:        lockedDeriv,
		DerivativePaths: map[string]string{"688x288": lockedDeriv},
		ProcessingFlags: lockedFlags,
	}
	require.True(t, store.Add(lockedImg))
	wp.Monitors[0].mu.Lock()
	wp.Monitors[0].State.CurrentID = lockedID
	wp.Monitors[0].State.CurrentImage = lockedImg
	wp.Monitors[0].mu.Unlock()

	frameOff := false
	_, err = wp.TuneCurrentWallpaper(0, &frameOff, "")
	assert.Error(t, err, "Forcing virtual_frame=false on aspect-incompatible artwork in Quality mode must be rejected")

	// SmartFitOff guard on TuneCurrentWallpaper
	fullCfg.SetSmartFitMode(SmartFitOff)
	_, err = wp.TuneCurrentWallpaper(0, &frameOn, "")
	assert.Error(t, err)
	fullCfg.SetSmartFitMode(SmartFitNormal)

	// 6. Focus Mode guard on wallpaper mutations via MCP, then exit Focus Mode & BlockCurrentWallpaper
	require.NoError(t, wp.SetFocusMode(true))
	assert.True(t, wp.GetMCPState().FocusModeActive)
	assert.Error(t, wp.NextWallpaper(0))
	assert.Error(t, wp.PreviousWallpaper(0))
	assert.Error(t, wp.ShuffleWallpapers(0))
	_, _, err = wp.SetFavoriteWallpaper(0, nil)
	assert.Error(t, err)
	_, err = wp.BlockCurrentWallpaper(0)
	assert.Error(t, err)
	_, err = wp.TuneCurrentWallpaper(0, &frameOn, "")
	assert.Error(t, err)

	require.NoError(t, wp.SetFocusMode(false))
	require.Eventually(t, func() bool { return !wp.GetMCPState().FocusModeActive }, 2*time.Second, 5*time.Millisecond)

	blockedID, err := wp.BlockCurrentWallpaper(0)
	require.NoError(t, err)
	assert.Equal(t, lockedID, blockedID)
	require.Eventually(t, func() bool {
		return fullCfg.InAvoidSet(lockedID)
	}, 2*time.Second, 10*time.Millisecond)

	// 7. Additional edge branches for >= 95% statement coverage
	assert.Equal(t, "Disabled", smartFitModeLabel(SmartFitOff))
	assert.Equal(t, "Flexibility", smartFitModeLabel(SmartFitAggressive))
	assert.Equal(t, "Quality", smartFitModeLabel(SmartFitNormal))

	// Compatible 16:9 image allows virtual_frame=false via TuneCurrentWallpaper
	wp.Monitors[0].mu.Lock()
	wp.Monitors[0].State.CurrentID = wide1ID
	if wImg, ok := store.GetByID(wide1ID); ok {
		wp.Monitors[0].State.CurrentImage = wImg
	}
	wp.Monitors[0].mu.Unlock()
	sumOff, err := wp.TuneCurrentWallpaper(0, &frameOff, "center")
	require.NoError(t, err)
	assert.Contains(t, sumOff, "Virtual Frame Off")
	require.Eventually(t, func() bool {
		st := wp.GetMCPState()
		return !st.Displays[0].VirtualFramed && st.Displays[0].CropAnchor == "MiddleCenter"
	}, 5*time.Second, 20*time.Millisecond)

	// Empty image & nil favoriter & zero-display guards
	wp.Monitors[1].mu.Lock()
	wp.Monitors[1].State.CurrentID = ""
	wp.Monitors[1].State.CurrentImage = provider.Image{}
	wp.Monitors[1].mu.Unlock()
	_, _, err = wp.SetFavoriteWallpaper(1, nil)
	assert.Error(t, err)
	_, err = wp.BlockCurrentWallpaper(1)
	assert.Error(t, err)
	_, err = wp.TuneCurrentWallpaper(1, &frameOn, "")
	assert.Error(t, err)

	wp.favoriter = nil
	_, _, err = wp.SetFavoriteWallpaper(0, nil)
	assert.Error(t, err)

	emptyWP := &Plugin{
		cfg:      fullCfg,
		Monitors: make(map[int]*MonitorController),
	}
	assert.Error(t, emptyWP.NextWallpaper(-1))
}

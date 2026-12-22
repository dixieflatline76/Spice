package wallpaper

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/disintegration/imaging"
	"github.com/dixieflatline76/Spice/v3/pkg/api"
	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/dixieflatline76/Spice/v3/pkg/ui/schema"
	"github.com/dixieflatline76/Spice/v3/pkg/ui/setting"
	"github.com/dixieflatline76/Spice/v3/util"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"github.com/zalando/go-keyring"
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

	_, err = liteWP.GetWallpaperImage(0, false)
	assert.ErrorIs(t, err, ErrEditionLimit)

	_, err = liteWP.ListWallpaperQueries("", false)
	assert.ErrorIs(t, err, ErrEditionLimit)

	_, err = liteWP.AddWallpaperQuery(api.MCPAddQueryRequest{Provider: "wallhaven", Query: "forest"})
	assert.ErrorIs(t, err, ErrEditionLimit)

	_, _, err = liteWP.ManageWallpaperQuery(api.MCPManageQueryRequest{QueryID: "q1", Action: "enable"})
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

func TestMCPAdapter_GetWallpaperImage_DownscaleVariantsAndGuards(t *testing.T) {
	tmpDir := t.TempDir()
	fm := NewFileManager(tmpDir)
	require.NoError(t, fm.EnsureDirs())

	ResetConfig()
	fullCfg := newConfig(NewMockPreferences(), EditionPolicy{Lite: false})

	mon0 := Monitor{ID: 0, Name: "Ultrawide", DevicePath: "dev-0", Rect: image.Rect(0, 0, 1720, 720), Primary: true}
	mon1 := Monitor{ID: 1, Name: "Portrait", DevicePath: "dev-1", Rect: image.Rect(1720, 0, 2040, 512)}
	recOS := newRecordingOS([]Monitor{mon0, mon1})

	wp := &Plugin{
		cfg:      fullCfg,
		os:       recOS,
		fm:       fm,
		Monitors: make(map[int]*MonitorController),
	}

	derivDir := filepath.Join(tmpDir, FittedRootDir, QualityDir, StandardDir)
	require.NoError(t, os.MkdirAll(filepath.Join(derivDir, "1720x720"), 0755))
	require.NoError(t, os.MkdirAll(filepath.Join(derivDir, "320x512"), 0755))

	// Display 1: large landscape master (2400x1350) + fitted derivative (1720x720)
	idWide := "Wallhaven_wide_preview"
	wideMaster, err := fm.GetMasterPath(idWide, ".jpg")
	require.NoError(t, err)
	require.NoError(t, imaging.Save(imaging.New(2400, 1350, color.NRGBA{R: 40, G: 80, B: 120, A: 255}), wideMaster))
	wideDeriv := filepath.Join(derivDir, "1720x720", idWide+".jpg")
	require.NoError(t, imaging.Save(imaging.New(1720, 720, color.NRGBA{R: 120, G: 60, B: 40, A: 255}), wideDeriv))

	// Display 2: small portrait master (.png 400x640) + small fitted derivative (320x512)
	idPort := "MetMuseum_port_preview"
	portMaster, err := fm.GetMasterPath(idPort, ".png")
	require.NoError(t, err)
	require.NoError(t, imaging.Save(imaging.New(400, 640, color.NRGBA{R: 20, G: 100, B: 90, A: 255}), portMaster))
	portDeriv := filepath.Join(derivDir, "320x512", idPort+".jpg")
	require.NoError(t, imaging.Save(imaging.New(320, 512, color.NRGBA{R: 80, G: 120, B: 160, A: 255}), portDeriv))

	// Tall portrait image (> 1024px tall) to test vertical long-edge downscale branch
	idTall := "MetMuseum_tall_preview"
	tallMaster, err := fm.GetMasterPath(idTall, ".jpg")
	require.NoError(t, err)
	require.NoError(t, imaging.Save(imaging.New(800, 2000, color.NRGBA{R: 90, G: 70, B: 50, A: 255}), tallMaster))

	mc0 := NewMonitorController(0, mon0, nil, fm, recOS, fullCfg, nil)
	mc0.State.CurrentImage = provider.Image{
		ID:              idWide,
		Provider:        "Wallhaven",
		FilePath:        wideMaster,
		DerivativePaths: map[string]string{"1720x720": wideDeriv},
		ProcessingFlags: map[string]bool{"VirtualFramed:1720x720": true},
		Tuning:          map[string]provider.TuningOptions{"1720x720": {Anchor: provider.AnchorTopLeft}},
	}
	mc1 := NewMonitorController(1, mon1, nil, fm, recOS, fullCfg, nil)
	mc1.State.CurrentImage = provider.Image{
		ID:              idPort,
		Provider:        "MetMuseum",
		FilePath:        "", // empty FilePath -> findExistingMasterPath locates .png master via fm
		DerivativePaths: map[string]string{"primary": portDeriv},
	}
	wp.Monitors[0] = mc0
	wp.Monitors[1] = mc1

	// 1. Fitted downscale on Display 1 (1720x720 -> 1024x429)
	gotFitted, err := wp.GetWallpaperImage(0, false)
	require.NoError(t, err)
	assert.Equal(t, 1, gotFitted.DisplayNumber)
	assert.Equal(t, "Ultrawide", gotFitted.DisplayName)
	assert.Equal(t, idWide, gotFitted.WallpaperID)
	assert.Equal(t, "fitted", gotFitted.Variant)
	assert.Equal(t, 1720, gotFitted.SourceWidth)
	assert.Equal(t, 720, gotFitted.SourceHeight)
	assert.Equal(t, 640, gotFitted.PreviewWidth)
	assert.Equal(t, 268, gotFitted.PreviewHeight)
	assert.Equal(t, "image/jpeg", gotFitted.MIMEType)
	assert.True(t, gotFitted.VirtualFramed)
	assert.Equal(t, "TopLeft", gotFitted.CropAnchor)
	assert.Contains(t, gotFitted.VisionNote, "ImageContent")
	decoded, err := jpeg.Decode(bytes.NewReader(gotFitted.JPEGBytes))
	require.NoError(t, err)
	assert.Equal(t, 640, decoded.Bounds().Dx())
	assert.Equal(t, 268, decoded.Bounds().Dy())

	// 2. Original downscale on Display 1 (2400x1350 -> 640x360)
	gotOrig, err := wp.GetWallpaperImage(0, true)
	require.NoError(t, err)
	assert.Equal(t, "original", gotOrig.Variant)
	assert.Equal(t, 2400, gotOrig.SourceWidth)
	assert.Equal(t, 1350, gotOrig.SourceHeight)
	assert.Equal(t, 640, gotOrig.PreviewWidth)
	assert.Equal(t, 360, gotOrig.PreviewHeight)

	// 3. Small portrait on Display 2 (primary fallback) MUST NOT upscale (320x512 -> 320x512)
	gotSmall, err := wp.GetWallpaperImage(1, false)
	require.NoError(t, err)
	assert.Equal(t, "fitted", gotSmall.Variant)
	assert.Equal(t, 320, gotSmall.PreviewWidth)
	assert.Equal(t, 512, gotSmall.PreviewHeight)

	// 4. Empty FilePath resolves .png master via wp.fm on original=true
	gotPortOrig, err := wp.GetWallpaperImage(1, true)
	require.NoError(t, err)
	assert.Equal(t, "original", gotPortOrig.Variant)
	assert.Equal(t, 400, gotPortOrig.SourceWidth)
	assert.Equal(t, 640, gotPortOrig.SourceHeight)

	// 5. Tall portrait (>640px height) downscales height to 640 and preserves aspect ratio (256x640)
	mc1.State.CurrentImage = provider.Image{
		ID:       idTall,
		Provider: "MetMuseum",
		FilePath: tallMaster,
	}
	gotTall, err := wp.GetWallpaperImage(1, false) // empty DerivativePaths -> falls back to FilePath as fitted
	require.NoError(t, err)
	assert.Equal(t, "fitted", gotTall.Variant)
	assert.Equal(t, 800, gotTall.SourceWidth)
	assert.Equal(t, 2000, gotTall.SourceHeight)
	assert.Equal(t, 256, gotTall.PreviewWidth)
	assert.Equal(t, 640, gotTall.PreviewHeight)

	// 6. Missing master on original=true gracefully falls back to existing derivPath with truthful variant="fitted"
	mc1.State.CurrentImage = provider.Image{
		ID:              "MissingMaster_1",
		FilePath:        filepath.Join(tmpDir, "missing_master.jpg"),
		DerivativePaths: map[string]string{"320x512": portDeriv},
	}
	gotFallback, err := wp.GetWallpaperImage(1, true)
	require.NoError(t, err)
	assert.Equal(t, "fitted", gotFallback.Variant)
	assert.Equal(t, 320, gotFallback.PreviewWidth)

	// 7. Error guards
	_, err = wp.GetWallpaperImage(99, false)
	assert.Error(t, err)

	wp.focusModeActive.Store(true)
	_, err = wp.GetWallpaperImage(0, false)
	assert.ErrorContains(t, err, "Focus Mode is active")
	wp.focusModeActive.Store(false)

	mc1.State.CurrentImage = provider.Image{}
	_, err = wp.GetWallpaperImage(1, false)
	assert.ErrorContains(t, err, "no active wallpaper")

	mc1.State.CurrentImage = provider.Image{ID: "Ghost_404", FilePath: filepath.Join(tmpDir, "nope.jpg")}
	_, err = wp.GetWallpaperImage(1, false)
	assert.ErrorContains(t, err, "not found on disk")

	// Corrupt non-image file bytes
	corruptPath := filepath.Join(tmpDir, "corrupt.jpg")
	require.NoError(t, os.WriteFile(corruptPath, []byte("not a valid image"), 0600))
	mc1.State.CurrentImage = provider.Image{ID: "Corrupt_1", FilePath: corruptPath}
	_, err = wp.GetWallpaperImage(1, false)
	assert.Error(t, err)

	// encodeMCPPreviewJPEG direct error guards: missing file + >100MP PNG header decompression bomb
	_, _, _, _, _, err = encodeMCPPreviewJPEG(filepath.Join(tmpDir, "does-not-exist.jpg"), mcpPreviewMaxLongEdge, mcpPreviewJPEGQuality)
	assert.Error(t, err)

	// Minimal 33-byte PNG IHDR declaring 20000x20000 (400 MP > 100 MP limit) with valid CRC32
	bombPNG := []byte{
		0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A, // PNG signature
		0x00, 0x00, 0x00, 0x0D, 'I', 'H', 'D', 'R', // IHDR length + type
		0x00, 0x00, 0x4E, 0x20, // width = 20000
		0x00, 0x00, 0x4E, 0x20, // height = 20000
		0x08, 0x02, 0x00, 0x00, 0x00, // 8-bit RGB
		0x00, 0x00, 0x00, 0x00, // CRC32 filled below
	}
	binary.BigEndian.PutUint32(bombPNG[29:33], crc32.ChecksumIEEE(bombPNG[12:29]))
	bombPath := filepath.Join(tmpDir, "bomb.png")
	require.NoError(t, os.WriteFile(bombPath, bombPNG, 0600))
	_, _, _, _, _, err = encodeMCPPreviewJPEG(bombPath, mcpPreviewMaxLongEdge, mcpPreviewJPEGQuality)
	assert.ErrorContains(t, err, "exceed safe preview limit")
}

func TestMCPAdapter_GetWallpaperImage_ConcurrentTuningMapRace(t *testing.T) {
	tmpDir := t.TempDir()
	fm := NewFileManager(tmpDir)
	require.NoError(t, fm.EnsureDirs())

	ResetConfig()
	fullCfg := newConfig(NewMockPreferences(), EditionPolicy{Lite: false})
	mon0 := Monitor{ID: 0, Name: "RaceMon", DevicePath: "dev-0", Rect: image.Rect(0, 0, 640, 360), Primary: true}
	recOS := newRecordingOS([]Monitor{mon0})

	imgPath := filepath.Join(tmpDir, "race.jpg")
	require.NoError(t, imaging.Save(imaging.New(640, 360, color.NRGBA{R: 50, G: 100, B: 150, A: 255}), imgPath))

	mc0 := NewMonitorController(0, mon0, nil, fm, recOS, fullCfg, nil)
	mc0.State.CurrentImage = provider.Image{
		ID:              "Race_1",
		Provider:        "Wallhaven",
		FilePath:        imgPath,
		DerivativePaths: map[string]string{"640x360": imgPath},
		ProcessingFlags: map[string]bool{"VirtualFramed:640x360": false},
		Tuning:          map[string]provider.TuningOptions{"640x360": {Anchor: provider.AnchorAuto}},
	}
	wp := &Plugin{
		cfg:      fullCfg,
		os:       recOS,
		fm:       fm,
		Monitors: map[int]*MonitorController{0: mc0},
	}

	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		for i := 0; i < 100; i++ {
			mc0.mu.Lock()
			mc0.State.CurrentImage.Tuning["640x360"] = provider.TuningOptions{Anchor: provider.AnchorTopLeft + provider.CropAnchor(i%9)}
			mc0.State.CurrentImage.DerivativePaths["640x360"] = imgPath
			mc0.State.CurrentImage.ProcessingFlags["VirtualFramed:640x360"] = i%2 == 0
			mc0.State.CurrentImage.Tags = []string{"tag", fmt.Sprintf("iter-%d", i)}
			mc0.mu.Unlock()
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 20; i++ {
			got, err := wp.GetWallpaperImage(0, false)
			assert.NoError(t, err)
			assert.NotEmpty(t, got.JPEGBytes)
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 40; i++ {
			st := wp.GetMCPState()
			assert.Len(t, st.Displays, 1)
			if len(st.Displays[0].Tags) > 0 {
				st.Displays[0].Tags[0] = "caller-mutated"
			}
		}
	}()
	wg.Wait()
}

func TestMCPAdapter_GetMCPState_RichMetadataFavoritesBackfillAndPexelsSlug(t *testing.T) {
	ResetConfig()
	fullCfg := newConfig(NewMockPreferences(), EditionPolicy{Lite: false})

	store := NewImageStore()
	store.SetAsyncSave(false)
	require.True(t, store.Add(provider.Image{
		ID:          "MetMuseum_436535",
		Provider:    "MetMuseum",
		Title:       "Wheat Field with Cypresses",
		Artist:      "Vincent van Gogh",
		Year:        "1889",
		Description: "Oil on canvas painted at Saint-Rémy.",
		Tags:        []string{"landscape", "cypresses"},
	}))
	require.True(t, store.Add(provider.Image{
		ID:       "Wallhaven_lyjmyy",
		Provider: "Wallhaven",
		Artist:   "Dehisim",
		Tags:     []string{"portrait", "studio"},
	}))

	mon0 := Monitor{ID: 0, Name: "U34G2G1", DevicePath: "dev-0", Rect: image.Rect(0, 0, 3440, 1440), Primary: true}
	mon1 := Monitor{ID: 1, Name: "Portrait", DevicePath: "dev-1", Rect: image.Rect(3440, 0, 5040, 2560)}
	mon2 := Monitor{ID: 2, Name: "Side", DevicePath: "dev-2", Rect: image.Rect(5040, 0, 6960, 1080)}
	recOS := newRecordingOS([]Monitor{mon0, mon1, mon2})

	mc0 := NewMonitorController(0, mon0, store, nil, recOS, fullCfg, nil)
	mc0.State.CurrentImage = provider.Image{
		ID:          "LocalFolder_favorite_images_MetMuseum_436535",
		Provider:    "Favorites",
		Attribution: "Vincent van Gogh - Wheat Field with Cypresses",
		ViewURL:     "https://www.metmuseum.org/art/collection/search/436535",
		IsFavorited: true,
	}

	mc1 := NewMonitorController(1, mon1, store, nil, recOS, fullCfg, nil)
	mc1.State.CurrentImage = provider.Image{
		ID:          "Pexels_6102553",
		Provider:    "Pexels",
		Attribution: "Laura James",
		ViewURL:     "https://www.pexels.com/photo/decorated-christmas-tree-with-wrapped-gifts-and-candles-in-cozy-apartment-6102553/",
	}

	mc2 := NewMonitorController(2, mon2, store, nil, recOS, fullCfg, nil)
	mc2.State.CurrentImage = provider.Image{
		ID:       "Favorites_Wallhaven_lyjmyy",
		Provider: "Favorites",
		Title:    "Keep Existing Title",
		ViewURL:  "https://whvn.cc/lyjmyy",
	}

	wp := &Plugin{
		cfg:   fullCfg,
		os:    recOS,
		store: store,
		Monitors: map[int]*MonitorController{
			0: mc0,
			1: mc1,
			2: mc2,
		},
	}

	snap := wp.GetMCPState()
	require.Len(t, snap.Displays, 3)

	// Display 1: Favorites wrapper backfilled from original store entry
	d1 := snap.Displays[0]
	assert.Equal(t, "Wheat Field with Cypresses", d1.Title)
	assert.Equal(t, "Vincent van Gogh", d1.Artist)
	assert.Equal(t, "1889", d1.Year)
	assert.Equal(t, "Oil on canvas painted at Saint-Rémy.", d1.Description)
	assert.Equal(t, []string{"landscape", "cypresses"}, d1.Tags)
	// Mutating returned Tags must not mutate store's original slice
	d1.Tags[0] = "tampered"
	orig, ok := store.GetByID("MetMuseum_436535")
	require.True(t, ok)
	assert.Equal(t, "landscape", orig.Tags[0])

	// Display 2: Legacy cached Pexels image derives human-readable fallback title from ViewURL slug
	d2 := snap.Displays[1]
	assert.Equal(t, "Decorated christmas tree with wrapped gifts and candles in cozy apartment", d2.Title)

	// Display 3: Favorites_ prefix preserves existing non-empty Title while backfilling Artist & Tags
	d3 := snap.Displays[2]
	assert.Equal(t, "Keep Existing Title", d3.Title)
	assert.Equal(t, "Dehisim", d3.Artist)
	assert.Equal(t, []string{"portrait", "studio"}, d3.Tags)

	// Direct unit checks on derivePexelsSlugTitle edge cases
	assert.Equal(t, "", derivePexelsSlugTitle(""))
	assert.Equal(t, "", derivePexelsSlugTitle("://bad-url"))
	assert.Equal(t, "", derivePexelsSlugTitle("https://whvn.cc/lyjmyy"))
	assert.Equal(t, "", derivePexelsSlugTitle("https://www.pexels.com/collections/abc/"))
	assert.Equal(t, "", derivePexelsSlugTitle("https://www.pexels.com/photo/"))
	assert.Equal(t, "", derivePexelsSlugTitle("https://www.pexels.com/photo/6102553/"))
	assert.Equal(t, "", derivePexelsSlugTitle("https://www.pexels.com/photo/---12345/"))
	assert.Equal(t, "Alpine lake", derivePexelsSlugTitle("https://www.pexels.com/photo/alpine-lake-12345/"))
	assert.Equal(t, "Sunset over ocean", derivePexelsSlugTitle("https://www.pexels.com/photo/sunset-over-ocean/"))
	assert.Equal(t, "Alpen see", derivePexelsSlugTitle("https://www.pexels.com/de-de/foto/alpen-see-12345/"))
	assert.Equal(t, "Lac alpin", derivePexelsSlugTitle("https://www.pexels.com/fr-fr/photo/lac-alpin-98765/"))
	assert.False(t, isAllASCIIDigits(""))
	assert.False(t, isAllASCIIDigits("12a"))
	assert.True(t, isAllASCIIDigits("6102553"))
}

type mcpStubQueryProvider struct {
	id           string
	title        string
	supportsUser bool
	parseFn      func(string) (string, error)
}

func (p *mcpStubQueryProvider) ID() string                   { return p.id }
func (p *mcpStubQueryProvider) Name() string                 { return p.id }
func (p *mcpStubQueryProvider) Title() string                { return p.title }
func (p *mcpStubQueryProvider) GetProviderIcon() interface{} { return nil }
func (p *mcpStubQueryProvider) Type() provider.ProviderType  { return provider.TypeCommunity }
func (p *mcpStubQueryProvider) GetAttributionType() provider.AttributionType {
	return provider.AttributionBy
}
func (p *mcpStubQueryProvider) HomeURL() string                     { return "https://example.com" }
func (p *mcpStubQueryProvider) SupportsUserQueries() bool           { return p.supportsUser }
func (p *mcpStubQueryProvider) ParseURL(raw string) (string, error) { return p.parseFn(raw) }
func (p *mcpStubQueryProvider) FetchImages(context.Context, string, int) ([]provider.Image, error) {
	return nil, nil
}
func (p *mcpStubQueryProvider) EnrichImage(_ context.Context, img provider.Image) (provider.Image, error) {
	return img, nil
}
func (p *mcpStubQueryProvider) CreateSettingsPanel(setting.SettingsManager) *schema.PanelSchema {
	return nil
}
func (p *mcpStubQueryProvider) CreateQueryPanel(setting.SettingsManager, string) *schema.PanelSchema {
	return nil
}

type countingPrefsSM struct {
	setting.SettingsManager
	refreshCount atomic.Int32
	onSaved      []func()
}

func (c *countingPrefsSM) RefreshUI() {
	c.refreshCount.Add(1)
}

func (c *countingPrefsSM) RegisterOnSettingsSaved(cb func()) {
	c.onSaved = append(c.onSaved, cb)
}

func TestMCPAdapter_QueryCompilationAndLifecycle(t *testing.T) {
	keyring.MockInit()

	// 1. CompileMCPQueryInput & normalizeMCPAddProvider unit checks
	for _, tc := range []struct {
		in   string
		want string
	}{
		{"wallhaven", "Wallhaven"},
		{"Wallhaven", "Wallhaven"},
		{"pexels", "Pexels"},
		{"wikimedia", "Wikimedia"},
		{"wikimedia_commons", "Wikimedia"},
		{"Wikimedia Commons", "Wikimedia"},
		{"commons", "Wikimedia"},
	} {
		got, err := normalizeMCPAddProvider(tc.in)
		require.NoError(t, err, "provider %q", tc.in)
		assert.Equal(t, tc.want, got)
	}
	_, err := normalizeMCPAddProvider("metmuseum")
	assert.Error(t, err)

	// Wallhaven defaults (General only, SFW purity=100, toplist, 6M, ai_art_filter=1)
	rawWH, descWH, err := CompileMCPQueryInput(api.MCPAddQueryRequest{
		Provider: "wallhaven",
		Query:    "cyberpunk rain",
	}, "Wallhaven")
	require.NoError(t, err)
	assert.Equal(t, "Wallhaven: cyberpunk rain", descWH)
	assert.Contains(t, rawWH, "https://wallhaven.cc/search?")
	assert.Contains(t, rawWH, "categories=100")
	assert.Contains(t, rawWH, "purity=100")
	assert.Contains(t, rawWH, "sorting=toplist")
	assert.Contains(t, rawWH, "topRange=6M")
	assert.Contains(t, rawWH, "ai_art_filter=1")

	// Wallhaven with anime + AI allowed + random sort (omits topRange) + custom description
	rawWH2, descWH2, err := CompileMCPQueryInput(api.MCPAddQueryRequest{
		Provider:     "wallhaven",
		Query:        "neon city",
		Description:  "Neon Vibes",
		IncludeAnime: true,
		AllowAIArt:   true,
		Sorting:      "random",
	}, "Wallhaven")
	require.NoError(t, err)
	assert.Equal(t, "Neon Vibes", descWH2)
	assert.Contains(t, rawWH2, "categories=110")
	assert.Contains(t, rawWH2, "ai_art_filter=0")
	assert.Contains(t, rawWH2, "sorting=random")
	assert.NotContains(t, rawWH2, "topRange=")

	// Wallhaven topRange case normalization (1m -> 1M, 1y -> 1y) and invalid sorting/topRange
	rawWH3, _, err := CompileMCPQueryInput(api.MCPAddQueryRequest{
		Provider: "wallhaven", Query: "forest", Sorting: "toplist", TopRange: "1m",
	}, "Wallhaven")
	require.NoError(t, err)
	assert.Contains(t, rawWH3, "topRange=1M")

	for _, tr := range []string{"1d", "3d", "1w", "3m", "6m", "1y"} {
		_, _, trErr := CompileMCPQueryInput(api.MCPAddQueryRequest{
			Provider: "wallhaven", Query: "forest", TopRange: tr,
		}, "Wallhaven")
		require.NoError(t, trErr, "topRange %s", tr)
	}

	_, _, err = CompileMCPQueryInput(api.MCPAddQueryRequest{Provider: "wallhaven", Query: "forest", Sorting: "bogus"}, "Wallhaven")
	assert.Error(t, err)
	_, _, err = CompileMCPQueryInput(api.MCPAddQueryRequest{Provider: "wallhaven", Query: "forest", TopRange: "10y"}, "Wallhaven")
	assert.Error(t, err)

	// Direct HTTP URL passthrough
	rawURL, descURL, err := CompileMCPQueryInput(api.MCPAddQueryRequest{
		Provider: "wallhaven",
		Query:    "https://wallhaven.cc/toplist?topRange=1y",
	}, "Wallhaven")
	require.NoError(t, err)
	assert.Equal(t, "https://wallhaven.cc/toplist?topRange=1y", rawURL)
	assert.NotEmpty(t, descURL)

	// Pexels keywords + orientation + slash sanitization + invalid orientation
	rawPX, descPX, err := CompileMCPQueryInput(api.MCPAddQueryRequest{
		Provider:    "pexels",
		Query:       "minimalist/architecture",
		Orientation: "landscape",
	}, "Pexels")
	require.NoError(t, err)
	assert.Equal(t, "Pexels: minimalist/architecture", descPX)
	assert.Equal(t, "https://www.pexels.com/search/minimalist%20architecture/?orientation=landscape", rawPX)

	_, _, err = CompileMCPQueryInput(api.MCPAddQueryRequest{Provider: "pexels", Query: "sky", Orientation: "diagonal"}, "Pexels")
	assert.Error(t, err)
	_, _, err = CompileMCPQueryInput(api.MCPAddQueryRequest{Provider: "pexels", Query: "///"}, "Pexels")
	assert.Error(t, err)

	// Wikimedia search, category (strips duplicate Category:), page, pre-prefixed, and invalid mode
	rawWM1, _, err := CompileMCPQueryInput(api.MCPAddQueryRequest{Provider: "wikimedia", Query: "ukiyo-e"}, "Wikimedia")
	require.NoError(t, err)
	assert.Equal(t, "search:ukiyo-e", rawWM1)

	rawWM2, _, err := CompileMCPQueryInput(api.MCPAddQueryRequest{Provider: "wikimedia", Query: "Category:Impressionist paintings", WikimediaMode: "category"}, "Wikimedia")
	require.NoError(t, err)
	assert.Equal(t, "category:Impressionist paintings", rawWM2)

	rawWM3, _, err := CompileMCPQueryInput(api.MCPAddQueryRequest{Provider: "wikimedia", Query: "Commons:Featured_pictures/Astronomy", WikimediaMode: "page"}, "Wikimedia")
	require.NoError(t, err)
	assert.Equal(t, "page:Commons:Featured_pictures/Astronomy", rawWM3)

	rawWM4, _, err := CompileMCPQueryInput(api.MCPAddQueryRequest{Provider: "wikimedia", Query: "category:Astronomy"}, "Wikimedia")
	require.NoError(t, err)
	assert.Equal(t, "category:Astronomy", rawWM4)

	_, _, err = CompileMCPQueryInput(api.MCPAddQueryRequest{Provider: "wikimedia", Query: "stars", WikimediaMode: "gallery"}, "Wikimedia")
	assert.Error(t, err)
	_, _, err = CompileMCPQueryInput(api.MCPAddQueryRequest{Provider: "wikimedia", Query: "category:   "}, "Wikimedia")
	assert.Error(t, err)

	// Empty query & unsupported provider
	_, _, err = CompileMCPQueryInput(api.MCPAddQueryRequest{Provider: "wallhaven", Query: "  "}, "Wallhaven")
	assert.Error(t, err)
	_, _, err = CompileMCPQueryInput(api.MCPAddQueryRequest{Provider: "metmuseum", Query: "monet"}, "MetMuseum")
	assert.Error(t, err)

	// 2. Full lifecycle on Plugin with monitors + live Preferences RefreshUI + Pexels key guard
	ResetConfig()
	fullCfg := newConfig(NewMockPreferences(), EditionPolicy{Lite: false})
	mon0 := Monitor{ID: 0, Name: "Ultrawide", DevicePath: "dev-0", Rect: image.Rect(0, 0, 1920, 1080), Primary: true}
	mon1 := Monitor{ID: 1, Name: "Vertical", DevicePath: "dev-1", Rect: image.Rect(1920, 0, 3000, 1920)}
	recOS := newRecordingOS([]Monitor{mon0, mon1})

	wp := &Plugin{
		cfg:                fullCfg,
		os:                 recOS,
		Monitors:           make(map[int]*MonitorController),
		fetchingInProgress: util.NewSafeBool(),
		gateSuppressed:     util.NewSafeBoolWithValue(true), // suppress background network fetches
		providers: map[string]provider.ImageProvider{
			"Wallhaven": &mcpStubQueryProvider{
				id: "Wallhaven", title: "Wallhaven", supportsUser: true,
				parseFn: func(raw string) (string, error) {
					if strings.Contains(raw, "bad-parse") {
						return "", fmt.Errorf("unsupported Wallhaven URL")
					}
					return strings.Replace(raw, "https://wallhaven.cc/search", "https://wallhaven.cc/api/v1/search", 1), nil
				},
			},
			"Pexels": &mcpStubQueryProvider{
				id: "Pexels", title: "Pexels", supportsUser: true,
				parseFn: func(raw string) (string, error) { return "https://api.pexels.com/v1/search?query=forest", nil },
			},
			"Wikimedia": &mcpStubQueryProvider{
				id: "Wikimedia", title: "Wikimedia Commons", supportsUser: true,
				parseFn: func(raw string) (string, error) { return raw, nil },
			},
			"MetMuseum": &mcpStubQueryProvider{
				id: "MetMuseum", title: "The Metropolitan Museum of Art", supportsUser: false,
				parseFn: func(raw string) (string, error) { return raw, nil },
			},
		},
	}
	wp.Monitors[0] = NewMonitorController(0, mon0, nil, nil, recOS, fullCfg, nil)
	wp.Monitors[1] = NewMonitorController(1, mon1, nil, nil, recOS, fullCfg, nil)

	mockSM := &countingPrefsSM{}
	_ = NewPrefsPanelBuilder(wp, mockSM)
	for _, cb := range mockSM.onSaved {
		cb()
	}

	// Pexels pre-flight API key check fails cleanly when unset, succeeds when set
	fullCfg.SetPexelsAPIKey("")
	_, err = wp.AddWallpaperQuery(api.MCPAddQueryRequest{Provider: "pexels", Query: "forest"})
	assert.ErrorContains(t, err, "Pexels requires a free API key")

	fullCfg.SetPexelsAPIKey("test-pexels-key")
	pxInfo, err := wp.AddWallpaperQuery(api.MCPAddQueryRequest{Provider: "pexels", Query: "forest"})
	require.NoError(t, err)
	assert.Equal(t, "Pexels", pxInfo.Provider)
	assert.True(t, pxInfo.Active)
	assert.True(t, pxInfo.Removable)
	assert.GreaterOrEqual(t, mockSM.refreshCount.Load(), int32(1))

	// Invalid displays fails BEFORE creating an orphaned query in Config
	beforeCount := len(fullCfg.GetQueries())
	_, err = wp.AddWallpaperQuery(api.MCPAddQueryRequest{
		Provider: "wallhaven",
		Query:    "orphan check",
		Displays: []int{9},
	})
	assert.ErrorContains(t, err, "display 9 not found")
	assert.Len(t, fullCfg.GetQueries(), beforeCount, "failed display validation must not leave an orphaned query")

	_, err = wp.AddWallpaperQuery(api.MCPAddQueryRequest{
		Provider: "wallhaven",
		Query:    "negative display",
		Displays: []int{0, -1},
	})
	assert.Error(t, err)
	_, err = wp.AddWallpaperQuery(api.MCPAddQueryRequest{
		Provider: "wallhaven",
		Query:    "zero plus invalid display",
		Displays: []int{0, 99},
	})
	assert.Error(t, err)

	// ParseURL error propagation, uninitialized provider, invalid provider/compile args, and duplicate query errors
	emptyProvidersWP := &Plugin{cfg: fullCfg, providers: map[string]provider.ImageProvider{}}
	_, err = emptyProvidersWP.AddWallpaperQuery(api.MCPAddQueryRequest{Provider: "wallhaven", Query: "forest"})
	assert.ErrorContains(t, err, "is not initialized")
	_, err = wp.AddWallpaperQuery(api.MCPAddQueryRequest{Provider: "metmuseum", Query: "monet"})
	assert.Error(t, err)
	_, err = wp.AddWallpaperQuery(api.MCPAddQueryRequest{Provider: "wallhaven", Query: "forest", Sorting: "bogus"})
	assert.Error(t, err)
	_, err = wp.AddWallpaperQuery(api.MCPAddQueryRequest{Provider: "wallhaven", Query: "bad-parse"})
	assert.ErrorContains(t, err, "unsupported Wallhaven URL")

	// Add active Wallhaven query pinned to Display 2 (race-free add-inactive -> pin -> enable)
	whInfo, err := wp.AddWallpaperQuery(api.MCPAddQueryRequest{
		Provider: "wallhaven",
		Query:    "cyberpunk rain",
		Displays: []int{2, 2}, // duplicates normalized
	})
	require.NoError(t, err)
	assert.Equal(t, "Wallhaven", whInfo.Provider)
	assert.True(t, whInfo.Active)
	assert.Equal(t, []int{2}, whInfo.TargetDisplays)
	assert.Equal(t, []string{mon1.DeviceKey()}, fullCfg.GetQueryTargetMonitors(whInfo.ID))

	// Duplicate pinned active query and duplicate unpinned query both surface error cleanly
	_, err = wp.AddWallpaperQuery(api.MCPAddQueryRequest{
		Provider: "wallhaven",
		Query:    "cyberpunk rain",
		Displays: []int{2},
	})
	assert.ErrorContains(t, err, "duplicate query")
	_, err = wp.AddWallpaperQuery(api.MCPAddQueryRequest{
		Provider: "wallhaven",
		Query:    "cyberpunk rain",
	})
	assert.ErrorContains(t, err, "duplicate query")

	// Add inactive Wikimedia query pinned to Display 1
	wantInactive := false
	wmInfo, err := wp.AddWallpaperQuery(api.MCPAddQueryRequest{
		Provider:      "wikimedia",
		Query:         "Impressionist paintings",
		WikimediaMode: "category",
		Displays:      []int{1},
		Active:        &wantInactive,
	})
	require.NoError(t, err)
	assert.False(t, wmInfo.Active)
	assert.Equal(t, []int{1}, wmInfo.TargetDisplays)

	// ListWallpaperQueries filtering (all, by provider + commons alias, activeOnly) + disconnected target detection
	require.NoError(t, fullCfg.SetQueryTargetMonitors(wmInfo.ID, []string{mon0.DeviceKey(), "offline-monitor-key"}))
	wmList, err := wp.ListWallpaperQueries("commons", false)
	require.NoError(t, err)
	foundWM := false
	for _, q := range wmList.Queries {
		assert.Equal(t, "Wikimedia", q.Provider)
		if q.ID == wmInfo.ID {
			foundWM = true
			assert.True(t, q.HasDisconnectedTargets)
			assert.Equal(t, []int{1}, q.TargetDisplays)
		}
	}
	assert.True(t, foundWM)

	activeWHList, err := wp.ListWallpaperQueries("wallhaven", true)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, activeWHList.Count, 1)
	for _, q := range activeWHList.Queries {
		assert.True(t, q.Active)
		assert.Equal(t, "Wallhaven", q.Provider)
	}

	// ManageWallpaperQuery: disable -> enable -> set_displays ([1], then [0]/All) -> remove
	refreshesBefore := mockSM.refreshCount.Load()
	sum, updated, err := wp.ManageWallpaperQuery(api.MCPManageQueryRequest{QueryID: whInfo.ID, Action: "disable"})
	require.NoError(t, err)
	require.NotNil(t, updated)
	assert.False(t, updated.Active)
	assert.Contains(t, sum, "Disabled")

	sum, updated, err = wp.ManageWallpaperQuery(api.MCPManageQueryRequest{QueryID: whInfo.ID, Action: "enable"})
	require.NoError(t, err)
	require.NotNil(t, updated)
	assert.True(t, updated.Active)
	assert.Contains(t, sum, "Enabled")

	wp.starvationReset.Store(false)
	sum, updated, err = wp.ManageWallpaperQuery(api.MCPManageQueryRequest{QueryID: whInfo.ID, Action: "set_displays", Displays: []int{1}})
	require.NoError(t, err)
	require.NotNil(t, updated)
	assert.Equal(t, []int{1}, updated.TargetDisplays)
	assert.Contains(t, sum, "Display 1")
	assert.True(t, wp.starvationReset.Load(), "repinning active query must reset dry-source starvation backoff")

	sum, updated, err = wp.ManageWallpaperQuery(api.MCPManageQueryRequest{QueryID: whInfo.ID, Action: "set_displays", Displays: []int{0}})
	require.NoError(t, err)
	require.NotNil(t, updated)
	assert.Empty(t, updated.TargetDisplays)
	assert.Contains(t, sum, "All Displays")
	assert.Greater(t, mockSM.refreshCount.Load(), refreshesBefore)

	// Built-in museum preset (!SupportsUserQueries) and Managed query MUST NOT be removable
	metID, err := fullCfg.AddProviderQuery("Met Highlights", "met_highlights", "MetMuseum", true, false)
	require.NoError(t, err)
	_, _, err = wp.ManageWallpaperQuery(api.MCPManageQueryRequest{QueryID: metID, Action: "remove"})
	assert.ErrorContains(t, err, `action="disable"`)

	managedID, err := fullCfg.AddProviderQuery("Synced Favorites", "https://wallhaven.cc/api/v1/collections/u/1", "Wallhaven", true, true)
	require.NoError(t, err)
	_, _, err = wp.ManageWallpaperQuery(api.MCPManageQueryRequest{QueryID: managedID, Action: "remove"})
	assert.ErrorContains(t, err, `action="disable"`)

	// User-added Wallhaven query removes cleanly
	remSum, remUpdated, err := wp.ManageWallpaperQuery(api.MCPManageQueryRequest{QueryID: whInfo.ID, Action: "remove"})
	require.NoError(t, err)
	assert.Nil(t, remUpdated)
	assert.Contains(t, remSum, "Removed")
	_, exists := fullCfg.GetQuery(whInfo.ID)
	assert.False(t, exists)

	// Unknown query ID, invalid action, and invalid set_displays
	_, _, err = wp.ManageWallpaperQuery(api.MCPManageQueryRequest{QueryID: "missing-id", Action: "enable"})
	assert.Error(t, err)
	_, _, err = wp.ManageWallpaperQuery(api.MCPManageQueryRequest{QueryID: wmInfo.ID, Action: "explode"})
	assert.Error(t, err)
	_, _, err = wp.ManageWallpaperQuery(api.MCPManageQueryRequest{QueryID: wmInfo.ID, Action: "set_displays", Displays: []int{99}})
	assert.Error(t, err)

	// Missing provider registration error on AddWallpaperQuery
	delete(wp.providers, "Wikimedia")
	_, err = wp.AddWallpaperQuery(api.MCPAddQueryRequest{Provider: "wikimedia", Query: "stars"})
	assert.Error(t, err)

	// OnPreferencesClosed & nil safety on settings manager helpers
	wp.OnPreferencesClosed()
	assert.Nil(t, wp.activeSettingsMgr.Load())
	wp.refreshActivePrefsUI()
	var nilWP *Plugin
	nilWP.OnPreferencesClosed()
	nilWP.setActiveSettingsManager(nil)
	nilWP.refreshActivePrefsUI()
}

func TestConfigAndPlugin_MCPAccessModeAndPortPersistence(t *testing.T) {
	// Nil safety
	var nilCfg *Config
	assert.Equal(t, api.MCPAccessDisabled, nilCfg.GetMCPAccessMode())
	assert.Equal(t, api.DefaultMCPPort, nilCfg.GetMCPPort())
	nilCfg.SetMCPAccessMode(api.MCPAccessLAN)
	nilCfg.SetMCPPort(49500)

	var nilWP *Plugin
	assert.Equal(t, api.MCPAccessDisabled, nilWP.GetMCPAccessMode())
	assert.Equal(t, api.DefaultMCPPort, nilWP.GetMCPPort())
	nilWP.SetMCPAccessMode(api.MCPAccessLAN)
	nilWP.SetMCPPort(49500)

	// Fresh Full Edition config defaults to Disabled + 49453
	prefs := NewMockPreferences()
	cfg := newConfig(prefs, EditionPolicy{Lite: false})
	assert.Equal(t, api.MCPAccessDisabled, cfg.GetMCPAccessMode())
	assert.Equal(t, api.DefaultMCPPort, cfg.GetMCPPort())

	// Persist LAN mode + custom port 49550 and reload from same MockPreferences
	cfg.SetMCPAccessMode(api.MCPAccessLAN)
	cfg.SetMCPPort(49550)
	assert.Equal(t, api.MCPAccessLAN, cfg.GetMCPAccessMode())
	assert.Equal(t, 49550, cfg.GetMCPPort())

	reloaded := newConfig(prefs, EditionPolicy{Lite: false})
	assert.Equal(t, api.MCPAccessLAN, reloaded.GetMCPAccessMode())
	assert.Equal(t, 49550, reloaded.GetMCPPort())

	// Invalid ports and mode strings normalize cleanly on Set and reload
	reloaded.SetMCPPort(api.InternalBridgePort) // 49452 reserved
	assert.Equal(t, api.DefaultMCPPort, reloaded.GetMCPPort())
	reloaded.SetMCPPort(80)
	assert.Equal(t, api.DefaultMCPPort, reloaded.GetMCPPort())
	reloaded.SetMCPPort(70000)
	assert.Equal(t, api.DefaultMCPPort, reloaded.GetMCPPort())
	reloaded.SetMCPAccessMode(api.MCPAccessMode("bogus"))
	assert.Equal(t, api.MCPAccessDisabled, reloaded.GetMCPAccessMode())

	// Plugin wrappers (Full edition)
	wp := &Plugin{cfg: reloaded}
	wp.SetMCPAccessMode(api.MCPAccessLocalhost)
	wp.SetMCPPort(49600)
	assert.Equal(t, api.MCPAccessLocalhost, wp.GetMCPAccessMode())
	assert.Equal(t, 49600, wp.GetMCPPort())

	// Spice Lite always clamps GetMCPAccessMode to Disabled and ignores SetMCPAccessMode/SetMCPPort
	litePrefs := NewMockPreferences()
	liteCfg := newConfig(litePrefs, EditionPolicy{Lite: true})
	liteCfg.SetMCPAccessMode(api.MCPAccessLAN)
	assert.Equal(t, api.MCPAccessDisabled, liteCfg.GetMCPAccessMode())

	liteWP := &Plugin{cfg: liteCfg}
	liteWP.SetMCPAccessMode(api.MCPAccessLAN)
	liteWP.SetMCPPort(49700)
	assert.Equal(t, api.MCPAccessDisabled, liteWP.GetMCPAccessMode())
	assert.Equal(t, api.DefaultMCPPort, liteWP.GetMCPPort())
}

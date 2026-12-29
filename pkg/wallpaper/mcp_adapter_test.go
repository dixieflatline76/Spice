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
	fetchFn      func(context.Context, string, int) ([]provider.Image, error)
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
func (p *mcpStubQueryProvider) FetchImages(ctx context.Context, apiURL string, page int) ([]provider.Image, error) {
	if p.fetchFn != nil {
		return p.fetchFn(ctx, apiURL, page)
	}
	return []provider.Image{{ID: p.id + "_probe_1", Provider: p.id, Width: 3840, Height: 2160}}, nil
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

// mcpStubSearchProvider implements provider.SearchQueryProvider (without ExclusionQueryProvider).
type mcpStubSearchProvider struct {
	*mcpStubQueryProvider
	aliases      []string
	readyFn      func() (bool, string)
	urlMatchFn   func(string) bool
	nativeFn     func(provider.QueryBuildRequest) bool
	styleScoreFn func(provider.QueryStyle) int
	buildFn      func(provider.QueryBuildRequest) (string, string, error)
}

func (p *mcpStubSearchProvider) QueryAliases() []string { return p.aliases }
func (p *mcpStubSearchProvider) IsSearchReady() (bool, string) {
	if p.readyFn != nil {
		return p.readyFn()
	}
	return true, ""
}
func (p *mcpStubSearchProvider) MatchesQueryURL(raw string) bool {
	if p.urlMatchFn != nil {
		return p.urlMatchFn(raw)
	}
	return false
}
func (p *mcpStubSearchProvider) MatchesNativeSyntax(req provider.QueryBuildRequest) bool {
	if p.nativeFn != nil {
		return p.nativeFn(req)
	}
	return false
}
func (p *mcpStubSearchProvider) SupportsQueryStyle(style provider.QueryStyle) int {
	if p.styleScoreFn != nil {
		return p.styleScoreFn(style)
	}
	return 0
}
func (p *mcpStubSearchProvider) SupportsPersistedSearchQueries() bool {
	return true
}
func (p *mcpStubSearchProvider) BuildSearchQuery(req provider.QueryBuildRequest) (string, string, error) {
	return p.buildFn(req)
}

// mcpStubExclusionProvider implements provider.ExclusionQueryProvider.
type mcpStubExclusionProvider struct {
	*mcpStubSearchProvider
	buildExclFn func(provider.QueryBuildRequest, []string) (string, string, error)
}

func (p *mcpStubExclusionProvider) BuildSearchQueryWithExclusions(req provider.QueryBuildRequest, exclude []string) (string, string, error) {
	return p.buildExclFn(req, exclude)
}

func newTestMCPStubProviders(cfg *Config) map[string]provider.ImageProvider {
	whSearch := &mcpStubSearchProvider{
		mcpStubQueryProvider: &mcpStubQueryProvider{
			id: "Wallhaven", title: "Wallhaven", supportsUser: true,
			parseFn: func(raw string) (string, error) { return raw, nil },
		},
		aliases: []string{"wallhaven"},
		urlMatchFn: func(raw string) bool {
			return strings.Contains(strings.ToLower(raw), "wallhaven.cc")
		},
		nativeFn: func(req provider.QueryBuildRequest) bool {
			return req.IncludeAnime || req.AllowAIArt || req.Sorting != "" || req.TopRange != "" || strings.HasPrefix(strings.TrimSpace(req.Query), "-")
		},
		styleScoreFn: func(style provider.QueryStyle) int {
			switch style {
			case provider.QueryStyleDigitalArt, provider.QueryStyleAnime:
				return 100
			case provider.QueryStyleAuto, provider.QueryStylePhoto:
				return 80
			case provider.QueryStyleClassicArt:
				return 30
			default:
				return 0
			}
		},
		buildFn: func(req provider.QueryBuildRequest) (string, string, error) {
			if strings.Contains(req.Query, "bad-parse") {
				return "", "", fmt.Errorf("unsupported Wallhaven URL")
			}
			if req.Sorting == "bogus" {
				return "", "", fmt.Errorf("unsupported Wallhaven sorting")
			}
			return "https://wallhaven.cc/api/v1/search?q=" + strings.ReplaceAll(strings.TrimSpace(req.Query), " ", "+"), "Wallhaven: " + req.Query, nil
		},
	}
	whExcl := &mcpStubExclusionProvider{
		mcpStubSearchProvider: whSearch,
		buildExclFn: func(req provider.QueryBuildRequest, exclude []string) (string, string, error) {
			base, _, err := whSearch.BuildSearchQuery(req)
			if err != nil {
				return "", "", err
			}
			for _, ex := range exclude {
				base += "+-" + strings.ReplaceAll(ex, " ", "-")
			}
			return base, fmt.Sprintf("Wallhaven: %s (no %s)", req.Query, strings.Join(exclude, ", ")), nil
		},
	}
	pxSearch := &mcpStubSearchProvider{
		mcpStubQueryProvider: &mcpStubQueryProvider{
			id: "Pexels", title: "Pexels", supportsUser: true,
			parseFn: func(raw string) (string, error) { return raw, nil },
		},
		aliases: []string{"pexels"},
		readyFn: func() (bool, string) {
			if cfg != nil && strings.TrimSpace(cfg.GetPexelsAPIKey()) != "" {
				return true, ""
			}
			return false, "Pexels requires a free API key"
		},
		urlMatchFn: func(raw string) bool {
			return strings.Contains(strings.ToLower(raw), "pexels.com")
		},
		styleScoreFn: func(style provider.QueryStyle) int {
			if style == provider.QueryStyleAuto || style == provider.QueryStylePhoto {
				return 100
			}
			return 0
		},
		buildFn: func(req provider.QueryBuildRequest) (string, string, error) {
			u := "https://api.pexels.com/v1/search?query=" + strings.ReplaceAll(strings.TrimSpace(req.Query), " ", "+")
			if req.Orientation != "" {
				u += "&orientation=" + req.Orientation
			}
			return u, "Pexels: " + req.Query, nil
		},
	}
	wmSearch := &mcpStubSearchProvider{
		mcpStubQueryProvider: &mcpStubQueryProvider{
			id: "Wikimedia", title: "Wikimedia Commons", supportsUser: true,
			parseFn: func(raw string) (string, error) { return raw, nil },
		},
		aliases: []string{"wikimedia", "wikimedia_commons", "wikimedia commons", "commons"},
		urlMatchFn: func(raw string) bool {
			return strings.Contains(strings.ToLower(raw), "wikimedia.org")
		},
		nativeFn: func(req provider.QueryBuildRequest) bool {
			lower := strings.ToLower(strings.TrimSpace(req.Query))
			return req.WikimediaMode != "" || strings.HasPrefix(lower, "category:") || strings.HasPrefix(lower, "page:")
		},
		styleScoreFn: func(style provider.QueryStyle) int {
			if style == provider.QueryStyleClassicArt {
				return 100
			}
			if style == provider.QueryStyleAuto || style == provider.QueryStylePhoto {
				return 40
			}
			return 0
		},
		buildFn: func(req provider.QueryBuildRequest) (string, string, error) {
			mode := req.WikimediaMode
			if mode == "" {
				mode = "search"
			}
			return mode + ":" + req.Query, "Wikimedia: " + req.Query, nil
		},
	}
	return map[string]provider.ImageProvider{
		"Wallhaven": whExcl,
		"Pexels":    pxSearch,
		"Wikimedia": wmSearch,
		"MetMuseum": &mcpStubQueryProvider{
			id: "MetMuseum", title: "The Metropolitan Museum of Art", supportsUser: false,
			parseFn: func(raw string) (string, error) { return raw, nil },
		},
	}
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
	t.Cleanup(keyring.MockInit)

	// Full lifecycle on Plugin with monitors + live Preferences RefreshUI + polymorphic SearchQueryProvider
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
		providers:          newTestMCPStubProviders(fullCfg),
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
	_, err := wp.AddWallpaperQuery(api.MCPAddQueryRequest{Provider: "pexels", Query: "forest"})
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

	// ParseURL / build error propagation, empty search providers, invalid provider/compile args
	emptyProvidersWP := &Plugin{cfg: fullCfg, providers: map[string]provider.ImageProvider{}}
	_, err = emptyProvidersWP.AddWallpaperQuery(api.MCPAddQueryRequest{Provider: "wallhaven", Query: "forest"})
	assert.Error(t, err)
	_, err = emptyProvidersWP.AddWallpaperQuery(api.MCPAddQueryRequest{Query: "forest"})
	assert.ErrorContains(t, err, "no search providers")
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

	// Re-adding an existing query is an idempotent upsert (updates pinning/re-enables cleanly instead of failing)
	dupPinned, err := wp.AddWallpaperQuery(api.MCPAddQueryRequest{
		Provider: "wallhaven",
		Query:    "cyberpunk rain",
		Displays: []int{2},
	})
	require.NoError(t, err)
	assert.Equal(t, whInfo.ID, dupPinned.ID)
	assert.True(t, dupPinned.AlreadyExisted)
	assert.Equal(t, []int{2}, dupPinned.TargetDisplays)

	require.NoError(t, fullCfg.DisableImageQuery(whInfo.ID))
	dupReEnabled, err := wp.AddWallpaperQuery(api.MCPAddQueryRequest{
		Provider: "wallhaven",
		Query:    "cyberpunk rain",
		Displays: []int{0}, // retarget to All Displays and re-enable
	})
	require.NoError(t, err)
	assert.Equal(t, whInfo.ID, dupReEnabled.ID)
	assert.True(t, dupReEnabled.AlreadyExisted)
	assert.True(t, dupReEnabled.Active)
	assert.Empty(t, dupReEnabled.TargetDisplays)
	// Restore Display 2 pin so subsequent assertions remain consistent
	require.NoError(t, fullCfg.SetQueryTargetMonitors(whInfo.ID, []string{mon1.DeviceKey()}))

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

func TestMonitorController_ShowQueryWhenReady(t *testing.T) {
	// Nil safety & full-channel latest-wins overwrite on RequestShowQueryWhenReady
	var nilMC *MonitorController
	nilMC.RequestShowQueryWhenReady("q-nil")
	(&MonitorController{}).RequestShowQueryWhenReady("q-nochan")

	buf1MC := &MonitorController{ShowQueryChan: make(chan string, 1)}
	buf1MC.RequestShowQueryWhenReady("q-stale")
	buf1MC.RequestShowQueryWhenReady("q-latest")
	assert.Equal(t, "q-latest", <-buf1MC.ShowQueryChan)

	tmpDir := t.TempDir()
	makeFile := func(name string) string {
		p := filepath.Join(tmpDir, name)
		require.NoError(t, os.WriteFile(p, []byte("fake-jpg"), 0600))
		return p
	}

	cfg := newConfig(NewMockPreferences(), EditionPolicy{Lite: false})
	qOldID, err := cfg.AddProviderQuery("Old", "https://wallhaven.cc/api/v1/search?q=old", "Wallhaven", true, false)
	require.NoError(t, err)
	qWaterID, err := cfg.AddProviderQuery("Waterfalls", "https://wallhaven.cc/api/v1/search?q=waterfalls", "Wallhaven", true, false)
	require.NoError(t, err)
	qStreamID, err := cfg.AddProviderQuery("Stream", "https://wallhaven.cc/api/v1/search?q=stream", "Wallhaven", true, false)
	require.NoError(t, err)
	qCancelID, err := cfg.AddProviderQuery("Cancel", "https://wallhaven.cc/api/v1/search?q=cancel", "Wallhaven", true, false)
	require.NoError(t, err)
	qDisabledID, err := cfg.AddProviderQuery("Disabled", "https://wallhaven.cc/api/v1/search?q=disabled", "Wallhaven", false, false)
	require.NoError(t, err)

	mon0 := Monitor{ID: 0, Name: "Landscape", DevicePath: "dev-0", Rect: image.Rect(0, 0, 1920, 1080), Primary: true}
	mon1 := Monitor{ID: 1, Name: "Portrait", DevicePath: "dev-1", Rect: image.Rect(1920, 0, 3000, 1920)}
	recOS := newRecordingOS([]Monitor{mon0, mon1})
	store := NewImageStore()
	store.SetOS(recOS)

	wp := &Plugin{cfg: cfg, os: recOS, store: store}

	applied0 := make(chan string, 16)
	applied1 := make(chan string, 16)
	mc0 := NewMonitorController(0, mon0, store, nil, recOS, cfg, nil)
	mc1 := NewMonitorController(1, mon1, store, nil, recOS, cfg, nil)
	mc0.ClaimImage = wp.claimImage
	mc1.ClaimImage = wp.claimImage
	mc0.OnWallpaperChanged = func(img provider.Image, _ int) { applied0 <- img.ID }
	mc1.OnWallpaperChanged = func(img provider.Image, _ int) { applied1 <- img.ID }

	// Seed old wallpaper + immediate waterfall wallpaper
	oldPath := makeFile("old.jpg")
	waterPath := makeFile("water1.jpg")
	store.Add(provider.Image{
		ID:            "Wallhaven_old1",
		SourceQueryID: qOldID,
		FilePath:      oldPath,
		DerivativePaths: map[string]string{
			"1920x1080": oldPath,
			"1080x1920": oldPath,
		},
	})
	store.Add(provider.Image{
		ID:            "Wallhaven_water1",
		SourceQueryID: qWaterID,
		FilePath:      waterPath,
		DerivativePaths: map[string]string{
			"1920x1080": waterPath,
			"1080x1920": waterPath,
		},
	})

	mc0.Start()
	mc1.Start()
	defer mc0.Stop()
	defer mc1.Stop()

	waitApplied := func(ch <-chan string) string {
		t.Helper()
		select {
		case id := <-ch:
			return id
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for wallpaper application")
			return ""
		}
	}

	// 1. Immediate cache hit on ShowQueryChan
	mc0.RequestShowQueryWhenReady(qWaterID)
	assert.Equal(t, "Wallhaven_water1", waitApplied(applied0))

	// Re-arming for the same already-shown query is a clean no-op (clears pendingShowQueryID)
	mc0.RequestShowQueryWhenReady(qWaterID)
	// Disabled query clears pendingShowQueryID immediately without applying
	mc0.RequestShowQueryWhenReady(qDisabledID)

	// 2. Deferred arrival via <-updateCh + cross-monitor de-duplication
	mc0.RequestShowQueryWhenReady(qStreamID)
	mc1.RequestShowQueryWhenReady(qStreamID)

	// Unrelated image must NOT trigger either monitor
	otherPath := makeFile("other.jpg")
	store.Add(provider.Image{
		ID:            "Wallhaven_other1",
		SourceQueryID: qOldID,
		FilePath:      otherPath,
		DerivativePaths: map[string]string{
			"1920x1080": otherPath,
			"1080x1920": otherPath,
		},
	})

	// Add two distinct stream images: mc0 and mc1 should each claim a distinct one
	s1Path := makeFile("stream1.jpg")
	s2Path := makeFile("stream2.jpg")
	store.Add(provider.Image{
		ID:            "Wallhaven_stream1",
		SourceQueryID: qStreamID,
		FilePath:      s1Path,
		DerivativePaths: map[string]string{
			"1920x1080": s1Path,
			"1080x1920": s1Path,
		},
	})
	store.Add(provider.Image{
		ID:            "Wallhaven_stream2",
		SourceQueryID: qStreamID,
		FilePath:      s2Path,
		DerivativePaths: map[string]string{
			"1920x1080": s2Path,
			"1080x1920": s2Path,
		},
	})

	got0 := waitApplied(applied0)
	got1 := waitApplied(applied1)
	assert.Contains(t, []string{"Wallhaven_stream1", "Wallhaven_stream2"}, got0)
	assert.Contains(t, []string{"Wallhaven_stream1", "Wallhaven_stream2"}, got1)
	assert.NotEqual(t, got0, got1, "ClaimImage must prevent both monitors from showing the same newly arrived image")

	// 3. Cancellation on manual CmdNext: armed pending query must NOT hijack after manual next
	mc0.RequestShowQueryWhenReady(qCancelID)
	mc0.Commands <- CmdNext
	_ = waitApplied(applied0)

	cancelPath := makeFile("cancel1.jpg")
	store.Add(provider.Image{
		ID:            "Wallhaven_cancel1",
		SourceQueryID: qCancelID,
		FilePath:      cancelPath,
		DerivativePaths: map[string]string{
			"1920x1080": cancelPath,
		},
	})
	// Synchronize actor via CmdSyncState to prove <-updateCh was processed without switching to Wallhaven_cancel1
	mc0.Commands <- CmdSyncState
	assert.Eventually(t, func() bool {
		mc0.mu.RLock()
		defer mc0.mu.RUnlock()
		return mc0.pendingShowQueryID == ""
	}, time.Second, 10*time.Millisecond)
	mc0.mu.RLock()
	cur0 := mc0.State.CurrentID
	mc0.mu.RUnlock()
	assert.NotEqual(t, "Wallhaven_cancel1", cur0)

	// 4. Cancellation on CmdFocusModeOn + CmdBlock, plus tryShowPendingQueryLocked guard edge cases
	mc0.RequestShowQueryWhenReady(qCancelID)
	mc0.Commands <- CmdFocusModeOn
	assert.Eventually(t, func() bool {
		mc0.mu.RLock()
		defer mc0.mu.RUnlock()
		return mc0.State.FocusMode && mc0.pendingShowQueryID == ""
	}, time.Second, 10*time.Millisecond)
	mc0.mu.Lock()
	assert.False(t, mc0.tryShowPendingQueryLocked())
	mc0.mu.Unlock()
	mc0.Commands <- CmdFocusModeOff
	mc0.RequestShowQueryWhenReady(qCancelID)
	mc0.Commands <- CmdBlock
	assert.Eventually(t, func() bool {
		mc0.mu.RLock()
		defer mc0.mu.RUnlock()
		return !mc0.State.FocusMode && mc0.pendingShowQueryID == ""
	}, time.Second, 10*time.Millisecond)

	// Missing-file candidate in tryShowPendingQueryLocked gracefully falls through to next candidate / returns false
	qMissingID, err := cfg.AddProviderQuery("Missing", "https://wallhaven.cc/api/v1/search?q=missing", "Wallhaven", true, false)
	require.NoError(t, err)
	store.Add(provider.Image{
		ID:            "Wallhaven_missing1",
		SourceQueryID: qMissingID,
		FilePath:      filepath.Join(tmpDir, "does-not-exist.jpg"),
		DerivativePaths: map[string]string{
			"1920x1080": filepath.Join(tmpDir, "does-not-exist.jpg"),
		},
	})
	mc0.mu.Lock()
	mc0.pendingShowQueryID = qMissingID
	assert.False(t, mc0.tryShowPendingQueryLocked())
	mc0.pendingShowQueryID = ""
	mc0.mu.Unlock()
}

func TestMCPAdapter_ZeroJargonRoutingAndAutoOrientation(t *testing.T) {
	keyring.MockInit()
	t.Cleanup(keyring.MockInit)

	// 1. InferMCPTargetOrientation & search-provider helper edge cases
	assert.Equal(t, "", InferMCPTargetOrientation(nil))
	noAliasSP := &mcpStubSearchProvider{
		mcpStubQueryProvider: &mcpStubQueryProvider{id: "CustomSource", title: "Custom"},
	}
	assert.Equal(t, "customsource", catalogProviderPrimarySlug(noAliasSP))
	assert.False(t, matchesCatalogProviderAlias(noAliasSP, "   "))
	assert.Equal(t, "", InferMCPTargetOrientation([]Monitor{{Rect: image.Rect(0, 0, 0, 0)}}))
	assert.Equal(t, "landscape", InferMCPTargetOrientation([]Monitor{{Rect: image.Rect(0, 0, 3440, 1440)}}))
	assert.Equal(t, "portrait", InferMCPTargetOrientation([]Monitor{{Rect: image.Rect(0, 0, 1600, 2560)}}))
	assert.Equal(t, "square", InferMCPTargetOrientation([]Monitor{{Rect: image.Rect(0, 0, 1080, 1080)}}))
	assert.Equal(t, "", InferMCPTargetOrientation([]Monitor{
		{Rect: image.Rect(0, 0, 3440, 1440)},
		{Rect: image.Rect(3440, 0, 5040, 2560)},
	}))

	// 2. End-to-end polymorphic SearchQueryProvider vs ExclusionQueryProvider routing
	fullCfg := newConfig(NewMockPreferences(), EditionPolicy{Lite: false})
	mon0 := Monitor{ID: 0, Name: "Ultrawide", DevicePath: "dev-0", Rect: image.Rect(0, 0, 3440, 1440), Primary: true}
	mon1 := Monitor{ID: 1, Name: "Vertical", DevicePath: "dev-1", Rect: image.Rect(3440, 0, 5040, 2560)}
	recOS := newRecordingOS([]Monitor{mon0, mon1})

	wp := &Plugin{
		cfg:                fullCfg,
		os:                 recOS,
		Monitors:           make(map[int]*MonitorController),
		fetchingInProgress: util.NewSafeBool(),
		gateSuppressed:     util.NewSafeBoolWithValue(true),
		providers:          newTestMCPStubProviders(fullCfg),
	}
	mc0 := NewMonitorController(0, mon0, nil, nil, recOS, fullCfg, nil)
	mc1 := NewMonitorController(1, mon1, nil, nil, recOS, fullCfg, nil)
	wp.Monitors[0] = mc0
	wp.Monitors[1] = mc1

	// Without Pexels API key: AvailableSearchProviders omits pexels, and omitted provider falls back to Wallhaven
	fullCfg.SetPexelsAPIKey("")
	snapNoKey, err := wp.ListWallpaperQueries("", false)
	require.NoError(t, err)
	assert.Equal(t, []string{"wallhaven", "wikimedia"}, snapNoKey.AvailableSearchProviders)

	whFallback, err := wp.AddWallpaperQuery(api.MCPAddQueryRequest{
		Query: "waterfall landscapes",
		Style: "photo",
	})
	require.NoError(t, err)
	assert.Equal(t, "Wallhaven", whFallback.Provider)
	assert.False(t, whFallback.AlreadyExisted)
	assert.False(t, whFallback.ShowWhenReady)
	assert.Contains(t, whFallback.StatusNote, "Added to active rotation")

	// With Pexels API key: AvailableSearchProviders includes pexels (sorted deterministically)
	fullCfg.SetPexelsAPIKey("test-pexels-key")
	snapWithKey, err := wp.ListWallpaperQueries("", false)
	require.NoError(t, err)
	assert.Equal(t, []string{"pexels", "wallhaven", "wikimedia"}, snapWithKey.AvailableSearchProviders)
	// Non-search provider filter falls through resolveProviderFilterAlias cleanly
	metSnap, err := wp.ListWallpaperQueries("metmuseum", false)
	require.NoError(t, err)
	require.GreaterOrEqual(t, metSnap.Count, 1)
	assert.Equal(t, "MetMuseum", metSnap.Queries[0].Provider)

	// "waterfalls" (no exclusions, photo) -> Pexels wins via SupportsQueryStyle(photo)=100
	pxAll, err := wp.AddWallpaperQuery(api.MCPAddQueryRequest{
		Query:         "waterfall landscapes",
		Style:         "photo",
		ShowWhenReady: true,
	})
	require.NoError(t, err)
	assert.Equal(t, "Pexels", pxAll.Provider)
	assert.NotContains(t, pxAll.URL, "orientation=")
	assert.True(t, pxAll.ShowWhenReady)
	assert.Contains(t, pxAll.StatusNote, "do not call control_rotation next")
	assert.Equal(t, pxAll.ID, <-mc0.ShowQueryChan)
	assert.Equal(t, pxAll.ID, <-mc1.ShowQueryChan)

	// "waterfalls, no people" (exclude non-empty, style=photo, even with Pexels ready!)
	// -> automatically skips Pexels/Wikimedia and routes to Wallhaven (ExclusionQueryProvider)!
	whExcl, err := wp.AddWallpaperQuery(api.MCPAddQueryRequest{
		Query:   "waterfall",
		Exclude: []string{"people", "  ", "People", "text"},
		Style:   "photo",
	})
	require.NoError(t, err)
	assert.Equal(t, "Wallhaven", whExcl.Provider)
	assert.Contains(t, whExcl.URL, "-people")
	assert.Contains(t, whExcl.URL, "-text")
	assert.Contains(t, whExcl.Description, "no people, text")

	// Explicit provider="pexels" + exclude -> clean capability error!
	_, err = wp.AddWallpaperQuery(api.MCPAddQueryRequest{
		Provider: "pexels",
		Query:    "waterfall",
		Exclude:  []string{"people"},
	})
	require.Error(t, err)
	assert.ErrorContains(t, err, "does not support negative exclusion filters")

	// Pasted Pexels URL + exclude -> clean capability error!
	_, err = wp.AddWallpaperQuery(api.MCPAddQueryRequest{
		Query:   "https://www.pexels.com/search/waterfalls/",
		Exclude: []string{"people"},
	})
	require.Error(t, err)
	assert.ErrorContains(t, err, "does not support negative exclusion filters")

	// Pasted URL auto-detection (Wallhaven, Pexels, Wikimedia, unsupported host, malformed URL)
	urlWH, err := wp.AddWallpaperQuery(api.MCPAddQueryRequest{
		Query:   "https://wallhaven.cc/search?q=neon",
		Exclude: []string{"cars"},
	})
	require.NoError(t, err)
	assert.Equal(t, "Wallhaven", urlWH.Provider)

	urlPX, err := wp.AddWallpaperQuery(api.MCPAddQueryRequest{
		Query: "https://www.pexels.com/search/aurora/",
	})
	require.NoError(t, err)
	assert.Equal(t, "Pexels", urlPX.Provider)

	urlWM, err := wp.AddWallpaperQuery(api.MCPAddQueryRequest{
		Query: "https://commons.wikimedia.org/wiki/Category:Waterfalls",
	})
	require.NoError(t, err)
	assert.Equal(t, "Wikimedia", urlWM.Provider)

	_, err = wp.AddWallpaperQuery(api.MCPAddQueryRequest{Query: "https://unsplash.com/s/photos/waterfall"})
	assert.ErrorContains(t, err, "unsupported URL")
	_, err = wp.AddWallpaperQuery(api.MCPAddQueryRequest{Query: "https://"})
	assert.ErrorContains(t, err, "invalid URL")

	// Native syntax routing (Wikimedia category:, Wallhaven -rock-band) and style routing (digital_art, anime, classic_art)
	wmCat, err := wp.AddWallpaperQuery(api.MCPAddQueryRequest{Query: "Category:Waterfalls"})
	require.NoError(t, err)
	assert.Equal(t, "Wikimedia", wmCat.Provider)

	wmClassic, err := wp.AddWallpaperQuery(api.MCPAddQueryRequest{Query: "ukiyo-e", Style: "classic_art"})
	require.NoError(t, err)
	assert.Equal(t, "Wikimedia", wmClassic.Provider)

	whDig, err := wp.AddWallpaperQuery(api.MCPAddQueryRequest{Query: "cyberpunk neon", Style: "digital_art"})
	require.NoError(t, err)
	assert.Equal(t, "Wallhaven", whDig.Provider)

	whAnime, err := wp.AddWallpaperQuery(api.MCPAddQueryRequest{Query: "ghibli", Style: "anime"})
	require.NoError(t, err)
	assert.Equal(t, "Wallhaven", whAnime.Provider)

	whRawDSL, err := wp.AddWallpaperQuery(api.MCPAddQueryRequest{Query: "-rock-band -text"})
	require.NoError(t, err)
	assert.Equal(t, "Wallhaven", whRawDSL.Provider)

	// Invalid style returns validation error
	_, err = wp.AddWallpaperQuery(api.MCPAddQueryRequest{Query: "waterfalls", Style: "vaporwave_invalid"})
	assert.ErrorContains(t, err, "photo, digital_art, anime, classic_art")

	// No ready exclusion provider error
	noExclWP := &Plugin{
		cfg: fullCfg,
		providers: map[string]provider.ImageProvider{
			"Pexels": wp.providers["Pexels"],
		},
	}
	_, err = noExclWP.AddWallpaperQuery(api.MCPAddQueryRequest{Query: "waterfall", Exclude: []string{"people"}})
	assert.ErrorContains(t, err, "supports exclusion filters")

	// No ready search provider error when Pexels is the only registered provider and unconfigured
	fullCfg.SetPexelsAPIKey("")
	_, err = noExclWP.AddWallpaperQuery(api.MCPAddQueryRequest{Query: "waterfall"})
	assert.ErrorContains(t, err, "no search providers are ready")
	_, err = noExclWP.AddWallpaperQuery(api.MCPAddQueryRequest{Query: "https://www.pexels.com/search/waterfalls/"})
	assert.ErrorContains(t, err, "Pexels requires a free API key")
	fullCfg.SetPexelsAPIKey("test-pexels-key")

	// No ready provider supports requested style
	_, err = noExclWP.AddWallpaperQuery(api.MCPAddQueryRequest{Query: "cyberpunk", Style: "digital_art"})
	assert.ErrorContains(t, err, "supports style")

	// Pinned to Display 1 (3440x1440 landscape) -> orientation=landscape and arms ONLY mc0
	pxLand, err := wp.AddWallpaperQuery(api.MCPAddQueryRequest{
		Query:         "misty mountains",
		Displays:      []int{1},
		ShowWhenReady: true,
	})
	require.NoError(t, err)
	assert.Equal(t, "Pexels", pxLand.Provider)
	assert.Contains(t, pxLand.URL, "orientation=landscape")
	assert.Equal(t, pxLand.ID, <-mc0.ShowQueryChan)
	assert.Empty(t, mc1.ShowQueryChan)

	// Pinned to Display 2 (1600x2560 portrait) -> orientation=portrait
	pxPort, err := wp.AddWallpaperQuery(api.MCPAddQueryRequest{
		Query:    "forest path",
		Displays: []int{2},
	})
	require.NoError(t, err)
	assert.Equal(t, "Pexels", pxPort.Provider)
	assert.Contains(t, pxPort.URL, "orientation=portrait")

	// Explicit Orientation wins over inferred display orientation
	pxExplicit, err := wp.AddWallpaperQuery(api.MCPAddQueryRequest{
		Query:       "zen garden",
		Displays:    []int{1},
		Orientation: "square",
	})
	require.NoError(t, err)
	assert.Contains(t, pxExplicit.URL, "orientation=square")

	// Idempotent duplicate upsert with ShowWhenReady arms mc0 immediately
	pxDup, err := wp.AddWallpaperQuery(api.MCPAddQueryRequest{
		Query:         "misty mountains",
		Displays:      []int{1},
		ShowWhenReady: true,
	})
	require.NoError(t, err)
	assert.Equal(t, pxLand.ID, pxDup.ID)
	assert.True(t, pxDup.AlreadyExisted)
	assert.True(t, pxDup.ShowWhenReady)
	assert.Equal(t, pxLand.ID, <-mc0.ShowQueryChan)

	// Focus Mode active: ShowWhenReady does NOT arm monitors and reports ShowWhenReady=false
	wp.focusModeActive.Store(true)
	pxFocus, err := wp.AddWallpaperQuery(api.MCPAddQueryRequest{
		Query:         "quiet desert",
		Displays:      []int{1},
		ShowWhenReady: true,
	})
	require.NoError(t, err)
	assert.False(t, pxFocus.ShowWhenReady)
	assert.Empty(t, mc0.ShowQueryChan)
	wp.focusModeActive.Store(false)
}

type mcpPreflightStubProvider struct {
	*mcpStubExclusionProvider
	throttled  bool
	apiPacing  time.Duration
	withResFn  func(string, int, int) string
	fetchCalls int
}

func (p *mcpPreflightStubProvider) IsThrottled() bool               { return p.throttled }
func (p *mcpPreflightStubProvider) GetAPIPacing() time.Duration     { return p.apiPacing }
func (p *mcpPreflightStubProvider) GetProcessPacing() time.Duration { return 0 }
func (p *mcpPreflightStubProvider) WithResolution(apiURL string, w, h int) string {
	if p.withResFn != nil {
		return p.withResFn(apiURL, w, h)
	}
	return fmt.Sprintf("%s&atleast=%dx%d", apiURL, w, h)
}

func TestMCPAdapter_PreflightPreventsEmptyQuerySave(t *testing.T) {
	// 1. resolutionFloorForMonitors & hasCompatiblePreflightCandidate direct edge cases
	w, h := resolutionFloorForMonitors(nil)
	assert.Equal(t, 0, w)
	assert.Equal(t, 0, h)
	w, h = resolutionFloorForMonitors([]Monitor{
		{Rect: image.Rect(0, 0, 3440, 1440)},
		{Rect: image.Rect(3440, 0, 5040, 2560)},
	})
	assert.Equal(t, 1600, w)
	assert.Equal(t, 1440, h)
	w, h = resolutionFloorForMonitors([]Monitor{
		{Rect: image.Rect(0, 0, 1600, 2560)},
		{Rect: image.Rect(1600, 0, 5040, 1440)},
	})
	assert.Equal(t, 1600, w)
	assert.Equal(t, 1440, h)

	cfg := newConfig(NewMockPreferences(), EditionPolicy{Lite: false})
	cfg.SetSmartFit(true)
	cfg.SetSmartFitMode(SmartFitNormal)
	cfg.SetVirtualFramingMode(FramingBalanced)

	mon0 := Monitor{ID: 0, Name: "Ultrawide", DevicePath: "dev-0", Rect: image.Rect(0, 0, 3440, 1440), Primary: true}
	mon1 := Monitor{ID: 1, Name: "Vertical", DevicePath: "dev-1", Rect: image.Rect(3440, 0, 5040, 2560)}
	recOS := newRecordingOS([]Monitor{mon0, mon1})
	proc := NewVirtualFramer(NewSmartImageProcessor(recOS, cfg, nil), cfg)

	var lastProbeURL string
	var probeImages []provider.Image
	var probeErr error

	baseStubs := newTestMCPStubProviders(cfg)
	whBase := baseStubs["Wallhaven"].(*mcpStubExclusionProvider)
	preflightProv := &mcpPreflightStubProvider{
		mcpStubExclusionProvider: whBase,
		apiPacing:                time.Millisecond,
	}
	whBase.fetchFn = func(_ context.Context, apiURL string, _ int) ([]provider.Image, error) {
		preflightProv.fetchCalls++
		lastProbeURL = apiURL
		return probeImages, probeErr
	}

	wp := &Plugin{
		cfg:                cfg,
		os:                 recOS,
		imgProcessor:       proc,
		Monitors:           make(map[int]*MonitorController),
		fetchingInProgress: util.NewSafeBool(),
		gateSuppressed:     util.NewSafeBoolWithValue(true),
		providers: map[string]provider.ImageProvider{
			"Wallhaven": preflightProv,
		},
	}
	mc0 := NewMonitorController(0, mon0, nil, nil, recOS, cfg, nil)
	mc1 := NewMonitorController(1, mon1, nil, nil, recOS, cfg, nil)
	wp.Monitors[0] = mc0
	wp.Monitors[1] = mc1

	assert.False(t, wp.hasCompatiblePreflightCandidate("Wallhaven", nil, []Monitor{mon0}))
	assert.True(t, wp.hasCompatiblePreflightCandidate("Wallhaven", []provider.Image{{ID: "a", Width: 800, Height: 600}}, nil))
	assert.True(t, wp.hasCompatiblePreflightCandidate("Wallhaven", []provider.Image{{ID: "a", Width: 0, Height: 0}}, []Monitor{mon0}))
	assert.False(t, wp.hasCompatiblePreflightCandidate("Wallhaven", []provider.Image{{ID: "a", Width: 800, Height: 600}}, []Monitor{mon0}))
	assert.True(t, wp.hasCompatiblePreflightCandidate("Wallhaven", []provider.Image{{ID: "a", Width: 3440, Height: 1440}}, []Monitor{mon0}))

	beforeCount := len(cfg.GetQueries())

	// 2. 0 results at targeted display resolution -> NOT saved & ShowQueryChan NOT armed!
	probeImages = nil
	probeErr = nil
	_, err := wp.AddWallpaperQuery(api.MCPAddQueryRequest{
		Query:         "cyberpunk rainy neon",
		Style:         "digital_art",
		Displays:      []int{1},
		ShowWhenReady: true,
	})
	require.Error(t, err)
	assert.ErrorContains(t, err, "returned 0 matching wallpapers at >= 3440x1440")
	assert.ErrorContains(t, err, "query was not saved")
	assert.Contains(t, lastProbeURL, "atleast=3440x1440")
	assert.Len(t, cfg.GetQueries(), beforeCount, "0-result MCP query must NOT be saved to Config")
	assert.Empty(t, mc0.ShowQueryChan, "0-result MCP query must NOT arm ShowQueryChan")

	// 3. Results returned, but ALL incompatible (undersized for 3440x1440) -> NOT saved!
	probeImages = []provider.Image{
		{ID: "tiny1", Provider: "Wallhaven", Width: 1920, Height: 1080},
		{ID: "tiny2", Provider: "Wallhaven", Width: 1280, Height: 720},
	}
	_, err = wp.AddWallpaperQuery(api.MCPAddQueryRequest{
		Query:    "cyberpunk tiny",
		Style:    "digital_art",
		Displays: []int{1},
	})
	require.Error(t, err)
	assert.ErrorContains(t, err, "none fit your targeted display resolution/orientation")
	assert.Len(t, cfg.GetQueries(), beforeCount)

	// 4. Upstream API error -> records cooldown failure & NOT saved!
	probeImages = nil
	probeErr = fmt.Errorf("HTTP 503 service unavailable")
	_, err = wp.AddWallpaperQuery(api.MCPAddQueryRequest{
		Query: "cyberpunk outage",
		Style: "digital_art",
	})
	require.Error(t, err)
	assert.ErrorContains(t, err, "search check failed")
	assert.Len(t, cfg.GetQueries(), beforeCount)

	// 5. Throttled provider -> fails fast without hitting FetchImages & NOT saved!
	callsBeforeThrottle := preflightProv.fetchCalls
	preflightProv.throttled = true
	_, err = wp.AddWallpaperQuery(api.MCPAddQueryRequest{
		Query: "cyberpunk throttled",
		Style: "digital_art",
	})
	require.Error(t, err)
	assert.ErrorContains(t, err, "rate-limited or cooling down")
	assert.Equal(t, callsBeforeThrottle, preflightProv.fetchCalls)
	assert.Len(t, cfg.GetQueries(), beforeCount)
	preflightProv.throttled = false

	// 6. 0 results when no displays are connected -> clean error without resolution suffix
	noMonOS := newRecordingOS(nil)
	noMonWP := &Plugin{
		cfg:                cfg,
		os:                 noMonOS,
		Monitors:           make(map[int]*MonitorController),
		fetchingInProgress: util.NewSafeBool(),
		gateSuppressed:     util.NewSafeBoolWithValue(true),
		providers:          map[string]provider.ImageProvider{"Wallhaven": preflightProv},
	}
	probeImages = nil
	probeErr = nil
	_, err = noMonWP.AddWallpaperQuery(api.MCPAddQueryRequest{
		Query: "cyberpunk empty nomon",
		Style: "digital_art",
	})
	require.Error(t, err)
	assert.ErrorContains(t, err, "returned 0 matching wallpapers; query was not saved")
	assert.Len(t, cfg.GetQueries(), beforeCount)

	// 7. active=false skips pre-flight probe and saves inactive cleanly
	callsBeforeInactive := preflightProv.fetchCalls
	wantInactive := false
	inactiveInfo, err := wp.AddWallpaperQuery(api.MCPAddQueryRequest{
		Query:  "cyberpunk draft",
		Style:  "digital_art",
		Active: &wantInactive,
	})
	require.NoError(t, err)
	assert.False(t, inactiveInfo.Active)
	assert.Equal(t, callsBeforeInactive, preflightProv.fetchCalls)
	assert.Len(t, cfg.GetQueries(), beforeCount+1)

	// 8. Compatible image returned -> saves active query and arms ShowQueryChan!
	probeImages = []provider.Image{
		{ID: "good1", Provider: "Wallhaven", Width: 3440, Height: 1440},
	}
	probeErr = nil
	goodInfo, err := wp.AddWallpaperQuery(api.MCPAddQueryRequest{
		Query:         "cyberpunk neon",
		Style:         "digital_art",
		Displays:      []int{1},
		ShowWhenReady: true,
	})
	require.NoError(t, err)
	assert.True(t, goodInfo.Active)
	assert.True(t, goodInfo.ShowWhenReady)
	assert.Equal(t, goodInfo.ID, <-mc0.ShowQueryChan)
	assert.Len(t, cfg.GetQueries(), beforeCount+2)
}

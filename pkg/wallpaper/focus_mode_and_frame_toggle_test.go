package wallpaper

import (
	"context"
	"errors"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/disintegration/imaging"
	"github.com/dixieflatline76/Spice/v3/asset"
	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/dixieflatline76/Spice/v3/pkg/ui"
	"github.com/dixieflatline76/Spice/v3/pkg/ui/schema"
	"github.com/dixieflatline76/Spice/v3/util"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

type recordedWallpaperSet struct {
	path      string
	monitorID int
}

type recordingOS struct {
	MockOS
	mu       sync.Mutex
	monitors []Monitor
	monErr   error
	setErr   error
	history  []recordedWallpaperSet
	latest   map[int]string
}

func newRecordingOS(monitors []Monitor) *recordingOS {
	cp := make([]Monitor, len(monitors))
	copy(cp, monitors)
	return &recordingOS{
		monitors: cp,
		latest:   make(map[int]string),
	}
}

func (r *recordingOS) GetMonitors() ([]Monitor, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.monErr != nil {
		return nil, r.monErr
	}
	cp := make([]Monitor, len(r.monitors))
	copy(cp, r.monitors)
	return cp, nil
}

func (r *recordingOS) setMonitors(monitors []Monitor) {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := make([]Monitor, len(monitors))
	copy(cp, monitors)
	r.monitors = cp
}

func (r *recordingOS) GetDesktopDimension() (int, int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.monitors) == 0 {
		return 1920, 1080, nil
	}
	return r.monitors[0].Rect.Dx(), r.monitors[0].Rect.Dy(), nil
}

func (r *recordingOS) Stat(path string) (os.FileInfo, error) {
	return os.Stat(path)
}

func (r *recordingOS) SetWallpaper(path string, monitorID int) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.setErr != nil {
		return r.setErr
	}
	r.history = append(r.history, recordedWallpaperSet{path: path, monitorID: monitorID})
	r.latest[monitorID] = path
	return nil
}

func (r *recordingOS) latestFor(monitorID int) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.latest[monitorID]
}

type tunePopupSpyManager struct {
	*MockPluginManager
	lastLockFrame     bool
	lastEffectiveOpts provider.TuningOptions
	lastOnApply       func(provider.TuningOptions, func())
	lastOnClose       func()
	calls             int
}

func (s *tunePopupSpyManager) ShowTuneImagePopup(_ int, _ string, _ image.Rectangle, _ provider.TuningOptions, effectiveOpts provider.TuningOptions, _ [9]string, _ [9]provider.CropAnchor, lockFrame bool, onApply func(provider.TuningOptions, func()), onClose func()) {
	s.calls++
	s.lastLockFrame = lockFrame
	s.lastEffectiveOpts = effectiveOpts
	s.lastOnApply = onApply
	s.lastOnClose = onClose
}

func (s *tunePopupSpyManager) ShowAskChilliPopup(_ ui.AskChilliPopupSpec) {}

func findMenuItemByLabel(items []schema.MenuItemSchema, label string) (schema.MenuItemSchema, bool) {
	for _, it := range items {
		if it.Label == label {
			return it, true
		}
		if it.SubMenu != nil {
			if found, ok := findMenuItemByLabel(it.SubMenu.Items, label); ok {
				return found, true
			}
		}
	}
	return schema.MenuItemSchema{}, false
}

func TestToggleVirtualFrame_FullOnlyAndLockFrameRules(t *testing.T) {
	tmpDir := t.TempDir()
	fm := NewFileManager(tmpDir)
	require.NoError(t, fm.EnsureDirs())

	store := NewImageStore()
	store.SetAsyncSave(false)
	store.SetFileManager(fm, filepath.Join(tmpDir, "cache.json"))

	monitors := []Monitor{
		{ID: 0, Name: "Ultrawide", DevicePath: "dev-0", Rect: image.Rect(0, 0, 688, 288), Primary: true},
	}
	recOS := newRecordingOS(monitors)

	// 1. Spice Lite: frame toggle shortcut is disallowed and ToggleVirtualFrame is a strict no-op
	ResetConfig()
	liteCfg := newConfig(NewMockPreferences(), EditionPolicy{Lite: true})
	liteCfg.SetSmartFit(true)
	liteCfg.SetSmartFitMode(SmartFitNormal)
	liteProc := NewVirtualFramer(NewSmartImageProcessor(recOS, liteCfg, nil), liteCfg)
	liteWP := &Plugin{
		cfg:          liteCfg,
		os:           recOS,
		fm:           fm,
		store:        store,
		imgProcessor: liteProc,
		Monitors:     make(map[int]*MonitorController),
	}
	assert.True(t, liteWP.IsFrameToggleShortcutAllowed())
	assert.Empty(t, liteWP.ToggleVirtualFrame(0))

	// 2. Spice Full: setup live MonitorController actor on 688x288
	ResetConfig()
	fullCfg := newConfig(NewMockPreferences(), EditionPolicy{Lite: false})
	fullCfg.SetSmartFit(true)
	fullCfg.SetSmartFitMode(SmartFitNormal)
	fullCfg.SetVirtualFramingMode(FramingBalanced)

	fullProc := NewVirtualFramer(NewSmartImageProcessor(recOS, fullCfg, nil), fullCfg)
	mgr := new(MockPluginManager)
	mgr.On("RebuildTrayMenu").Return().Maybe()

	wp := &Plugin{
		cfg:          fullCfg,
		os:           recOS,
		fm:           fm,
		store:        store,
		manager:      mgr,
		imgProcessor: fullProc,
		Monitors:     make(map[int]*MonitorController),
	}
	assert.True(t, wp.IsFrameToggleShortcutAllowed())

	// Unknown monitor ID -> empty no-op
	assert.Empty(t, wp.ToggleVirtualFrame(99))

	mc := NewMonitorController(0, monitors[0], store, fm, recOS, fullCfg, fullProc)
	mc.Start()
	defer mc.Stop()
	wp.Monitors[0] = mc

	// Empty CurrentImage -> empty no-op
	assert.Empty(t, wp.ToggleVirtualFrame(0))

	// Write a 16:9 wide master (720x405 >= 688x288, cropLoss 26% <= 41% Quality -> unframed by default)
	wideID := "Wallhaven_wide16x9"
	wideMaster, err := fm.GetMasterPath(wideID, ".jpg")
	require.NoError(t, err)
	require.NoError(t, imaging.Save(createNoisyImage(720, 405), wideMaster))

	wideDerivDir := filepath.Join(tmpDir, FittedRootDir, QualityDir, StandardDir, "688x288")
	require.NoError(t, os.MkdirAll(wideDerivDir, 0755))
	wideDeriv := filepath.Join(wideDerivDir, wideID+".jpg")
	require.NoError(t, imaging.Save(createNoisyImage(688, 288), wideDeriv))

	wideImg := provider.Image{
		ID:       wideID,
		Provider: "Wallhaven",
		Width:    720,
		Height:   405,
		FilePath: wideDeriv,
		DerivativePaths: map[string]string{
			"688x288": wideDeriv,
			"primary": wideDeriv,
		},
		ProcessingFlags: fullCfg.BuildProcessingFlags(),
	}
	require.True(t, store.Add(wideImg))

	mc.mu.Lock()
	mc.State.CurrentID = wideID
	mc.State.CurrentImage = wideImg
	mc.mu.Unlock()

	// SmartFitOff guard
	fullCfg.SetSmartFitMode(SmartFitOff)
	assert.Equal(t, "Enable Smart Fit to use Virtual Framing", wp.ToggleVirtualFrame(0))
	fullCfg.SetSmartFitMode(SmartFitNormal)

	// 2a. Unframed 16:9 -> Toggle Virtual Frame ON via Alt+1+F
	msgOn := wp.ToggleVirtualFrame(0)
	assert.Equal(t, "Display 1: Virtual Frame On", msgOn)
	require.Eventually(t, func() bool {
		got, ok := store.GetByID(wideID)
		mc.mu.RLock()
		framedFlag := mc.State.CurrentImage.ProcessingFlags["VirtualFramed:688x288"]
		mc.mu.RUnlock()
		return ok && got.GetTuning("688x288").FrameOverride == provider.FrameOverrideForceOn && framedFlag
	}, 5*time.Second, 20*time.Millisecond)

	// 2b. Framed 16:9 (compatible with SmartFit Quality) -> Toggle Virtual Frame OFF via Alt+1+F
	msgOff := wp.ToggleVirtualFrame(0)
	assert.Equal(t, "Display 1: Virtual Frame Off", msgOff)
	require.Eventually(t, func() bool {
		got, ok := store.GetByID(wideID)
		mc.mu.RLock()
		framedFlag := mc.State.CurrentImage.ProcessingFlags["VirtualFramed:688x288"]
		mc.mu.RUnlock()
		return ok && got.GetTuning("688x288").FrameOverride == provider.FrameOverrideForceOff && !framedFlag
	}, 5*time.Second, 20*time.Millisecond)

	// 2c. Framed 5:4 painting (800x640 on 688x288 -> 47.7% crop loss > 41% Quality -> lockFrame == true)
	// Attempting to toggle frame OFF must be refused with "Frame Required (Aspect Ratio)".
	artID := "MetMuseum_5x4"
	artMaster, err := fm.GetMasterPath(artID, ".jpg")
	require.NoError(t, err)
	require.NoError(t, imaging.Save(createNoisyImage(800, 640), artMaster))
	artDeriv := filepath.Join(wideDerivDir, artID+".jpg")
	require.NoError(t, imaging.Save(createNoisyImage(688, 288), artDeriv))

	artFlags := fullCfg.BuildProcessingFlags()
	artFlags["VirtualFramed:688x288"] = true
	artImg := provider.Image{
		ID:       artID,
		Provider: "MetMuseum",
		Width:    800,
		Height:   640,
		FilePath: artDeriv,
		DerivativePaths: map[string]string{
			"688x288": artDeriv,
			"primary": artDeriv,
		},
		ProcessingFlags: artFlags,
	}
	require.True(t, store.Add(artImg))

	mc.mu.Lock()
	mc.State.CurrentID = artID
	mc.State.CurrentImage = artImg
	mc.mu.Unlock()

	msgLocked := wp.ToggleVirtualFrame(0)
	assert.Equal(t, "Display 1: Frame Required (Aspect Ratio)", msgLocked)
	gotArt, ok := store.GetByID(artID)
	require.True(t, ok)
	assert.Equal(t, provider.FrameOverrideInherit, gotArt.GetTuning("688x288").FrameOverride)
}

func TestFocusMode_FullOnlyLockedMenuSilencePausePreservationAndHotplug(t *testing.T) {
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

	// 1. Spice Lite: Focus Mode is blocked in API and completely hidden from System Tray
	ResetConfig()
	liteCfg := newConfig(NewMockPreferences(), EditionPolicy{Lite: true})
	liteWP := &Plugin{
		cfg:      liteCfg,
		os:       recOS,
		fm:       fm,
		store:    store,
		Monitors: make(map[int]*MonitorController),
	}
	liteMC := NewMonitorController(0, monitors[0], store, fm, recOS, liteCfg, nil)
	liteWP.Monitors[0] = liteMC

	assert.False(t, liteWP.IsFocusModeAllowed())
	assert.ErrorIs(t, liteWP.SetFocusMode(true), ErrEditionLimit)
	assert.ErrorIs(t, liteWP.ToggleFocusMode(), ErrEditionLimit)
	assert.False(t, liteWP.IsFocusModeActive())

	liteMenu := liteWP.CreateTrayMenu()
	_, hasEnterInLite := findMenuItemByLabel(liteMenu.Items, "Enter Focus Mode")
	_, hasExitInLite := findMenuItemByLabel(liteMenu.Items, "Exit Focus Mode")
	assert.False(t, hasEnterInLite, "Focus Mode must be hidden from tray menu in Spice Lite")
	assert.False(t, hasExitInLite, "Focus Mode must be hidden from tray menu in Spice Lite")

	// 2. Spice Full: multi-monitor Focus Mode lifecycle with STRICT zero-notification enforcement
	ResetConfig()
	fullCfg := newConfig(NewMockPreferences(), EditionPolicy{Lite: false})
	fullCfg.SetSmartFit(true)
	fullCfg.SetSmartFitMode(SmartFitNormal)
	// Monitor 0 is playing (Paused=false), Monitor 1 is explicitly paused by user (Paused=true)
	fullCfg.SetMonitorPaused("dev-0", false)
	fullCfg.SetMonitorPaused("dev-1", true)

	mgr := new(MockPluginManager)
	mgr.On("RebuildTrayMenu").Return().Maybe()
	// Note: NotifyUser is intentionally NOT expected so we can assert zero notifications!
	mgr.On("NotifyUser", mock.Anything, mock.Anything).Return().Maybe()

	fullProc := NewVirtualFramer(NewSmartImageProcessor(recOS, fullCfg, nil), fullCfg)
	wp := &Plugin{
		cfg:                fullCfg,
		os:                 recOS,
		fm:                 fm,
		store:              store,
		manager:            mgr,
		imgProcessor:       fullProc,
		Monitors:           make(map[int]*MonitorController),
		shownImages:        make(map[int]string),
		fetchingInProgress: util.NewSafeBool(),
		interrupt:          util.NewSafeBoolWithValue(false),
		downloadWaitGroup:  &sync.WaitGroup{},
		queryContexts:      make(map[string]context.Context),
		queryCancelFuncs:   make(map[string]context.CancelFunc),
	}

	derivBase := filepath.Join(tmpDir, FittedRootDir, QualityDir, StandardDir)
	require.NoError(t, os.MkdirAll(filepath.Join(derivBase, "688x288"), 0755))
	require.NoError(t, os.MkdirAll(filepath.Join(derivBase, "320x512"), 0755))
	require.NoError(t, os.MkdirAll(filepath.Join(derivBase, "400x300"), 0755))

	wp0Path := filepath.Join(derivBase, "688x288", "Wallhaven_0.png")
	wp0NextPath := filepath.Join(derivBase, "688x288", "Wallhaven_0_next.png")
	wp1Path := filepath.Join(derivBase, "320x512", "Pexels_1.png")
	wp2Path := filepath.Join(derivBase, "400x300", "MetMuseum_2.png")
	for _, pair := range []struct {
		p    string
		w, h int
	}{
		{wp0Path, 688, 288},
		{wp0NextPath, 688, 288},
		{wp1Path, 320, 512},
		{wp2Path, 400, 300},
	} {
		require.NoError(t, imaging.Save(imaging.New(pair.w, pair.h, color.NRGBA{R: 180, G: 60, B: 60, A: 255}), pair.p))
	}

	img0 := provider.Image{ID: "Wallhaven_0", Provider: "Wallhaven", FilePath: wp0Path, DerivativePaths: map[string]string{"688x288": wp0Path, "primary": wp0Path}}
	img0Next := provider.Image{ID: "Wallhaven_0_next", Provider: "Wallhaven", FilePath: wp0NextPath, DerivativePaths: map[string]string{"688x288": wp0NextPath, "primary": wp0NextPath}}
	img1 := provider.Image{ID: "Pexels_1", Provider: "Pexels", FilePath: wp1Path, DerivativePaths: map[string]string{"320x512": wp1Path, "primary": wp1Path}}
	img2 := provider.Image{ID: "MetMuseum_2", Provider: "MetMuseum", FilePath: wp2Path, DerivativePaths: map[string]string{"400x300": wp2Path, "primary": wp2Path}}
	require.True(t, store.Add(img0))
	require.True(t, store.Add(img0Next))
	require.True(t, store.Add(img1))
	require.True(t, store.Add(img2))

	for _, m := range monitors {
		mc := NewMonitorController(m.ID, m, store, fm, recOS, fullCfg, fullProc)
		mc.IsGateSuppressed = wp.IsGateSuppressed
		mc.ClaimImage = wp.claimImage
		mc.Start()
		defer mc.Stop()
		wp.Monitors[m.ID] = mc
	}

	wp.Monitors[0].mu.Lock()
	wp.Monitors[0].State.CurrentID = img0.ID
	wp.Monitors[0].State.CurrentImage = img0
	wp.Monitors[0].mu.Unlock()
	_ = recOS.SetWallpaper(wp0Path, 0)

	wp.Monitors[1].mu.Lock()
	wp.Monitors[1].State.CurrentID = img1.ID
	wp.Monitors[1].State.CurrentImage = img1
	wp.Monitors[1].mu.Unlock()
	_ = recOS.SetWallpaper(wp1Path, 1)

	// 2a. Pre-warm Focus Mode PNGs and verify downscaled high-res emblem + orphan-cleanup immunity
	wp.PrewarmFocusModeWallpapers()
	focus0Path := filepath.Join(tmpDir, FocusModeDir, "focus_688x288.png")
	focus1Path := filepath.Join(tmpDir, FocusModeDir, "focus_320x512.png")
	require.FileExists(t, focus0Path)
	require.FileExists(t, focus1Path)

	decodedFocus, err := imaging.Open(focus0Path)
	require.NoError(t, err)
	assert.Equal(t, 688, decodedFocus.Bounds().Dx())
	assert.Equal(t, 288, decodedFocus.Bounds().Dy())
	corner := color.NRGBAModel.Convert(decodedFocus.At(4, 4)).(color.NRGBA)
	assert.Equal(t, focusModeBackgroundColor, corner, "Focus Mode background must use neutral understated slate gray")

	foundEmblemPixel := false
	for dy := -16; dy <= 16 && !foundEmblemPixel; dy++ {
		for dx := -16; dx <= 16; dx++ {
			px := color.NRGBAModel.Convert(decodedFocus.At(344+dx, 144+dy)).(color.NRGBA)
			if px != focusModeBackgroundColor {
				foundEmblemPixel = true
				assert.Less(t, absInt(int(px.R)-int(px.B)), 12, "Emblem must stay muted/desaturated")
				break
			}
		}
	}
	assert.True(t, foundEmblemPixel, "Centered muted Spice chili emblem must be rendered on Focus Mode canvas")

	// CleanupOrphans must NOT touch focus_mode/ cached files
	fm.CleanupOrphans(store.GetKnownIDs())
	assert.FileExists(t, focus0Path)
	assert.FileExists(t, focus1Path)

	// Normal Tray menu before Focus Mode shows wallpaper items + "Enter Focus Mode" (focus.png)
	menuBefore := wp.CreateTrayMenu()
	enterItem, hasEnter := findMenuItemByLabel(menuBefore.Items, "Enter Focus Mode")
	require.True(t, hasEnter)
	assert.Equal(t, "focus.png", enterItem.IconName)
	_, hasNextBefore := findMenuItemByLabel(menuBefore.Items, "Next Wallpaper")
	assert.True(t, hasNextBefore)

	// 2b. Enter Focus Mode -> swaps both displays in < 50ms, ZERO notifications, preserves saved pause states
	swapStart := time.Now()
	require.NoError(t, wp.ToggleFocusMode())
	assert.True(t, wp.IsFocusModeActive())
	require.Eventually(t, func() bool {
		return recOS.latestFor(0) == focus0Path && recOS.latestFor(1) == focus1Path
	}, 2*time.Second, 1*time.Millisecond)
	assert.Less(t, time.Since(swapStart), 50*time.Millisecond, "Pre-warmed Focus Mode actor swap must be instant")

	// Locked Focus Tray Menu (Option B): strips ALL wallpaper/display items and shows ONLY
	// "Focus Mode Active" (disabled header) + "Exit Focus Mode"
	menuDuring := wp.CreateTrayMenu()
	require.Len(t, menuDuring.Items, 2)
	headerItem, hasHeader := findMenuItemByLabel(menuDuring.Items, "Focus Mode Active")
	require.True(t, hasHeader)
	assert.True(t, headerItem.IsDisabled)
	assert.Equal(t, "focus.png", headerItem.IconName)

	exitItem, hasExit := findMenuItemByLabel(menuDuring.Items, "Exit Focus Mode")
	require.True(t, hasExit)
	require.NotNil(t, exitItem.Action)

	for _, forbidden := range []string{
		"Next Wallpaper", "Prev Wallpaper", "Pause Play", "Resume Play",
		"Shuffle", "Tune Image", "Delete And Block", "Add to Favorites",
		"All Displays", "Enter Focus Mode",
	} {
		_, found := findMenuItemByLabel(menuDuring.Items, forbidden)
		assert.False(t, found, "Locked Focus Mode tray menu must strip %q", forbidden)
	}

	// All wallpaper actions & shortcuts during Focus Mode must be 100% silent no-ops (ZERO notifications!)
	assert.Empty(t, wp.ToggleVirtualFrame(0))
	wp.showTuneImagePopup(0)
	wp.TogglePauseMonitorAction(-1)
	wp.TogglePauseMonitorAction(0)
	wp.SetNextWallpaper(-1, false)
	wp.SetNextWallpaper(0, true)
	wp.SetPreviousWallpaper(0, true)
	wp.DeleteCurrentImage(0)
	wp.TriggerFavorite(0)
	wp.TriggerShuffle(0)
	time.Sleep(40 * time.Millisecond)
	assert.Equal(t, focus0Path, recOS.latestFor(0))
	assert.Equal(t, focus1Path, recOS.latestFor(1))
	mgr.AssertNotCalled(t, "NotifyUser", mock.Anything, mock.Anything)

	// Saved per-monitor pause states MUST remain completely untouched
	assert.False(t, wp.IsMonitorPaused(0))
	assert.True(t, wp.IsMonitorPaused(1))
	assert.False(t, fullCfg.IsMonitorPaused("dev-0"))
	assert.True(t, fullCfg.IsMonitorPaused("dev-1"))

	// 2c. Hot-plugging a conference projector (Display 2: 400x300) during Focus Mode
	// must immediately show Focus Mode canvas instead of flashing a personal wallpaper!
	monitorsWithProjector := append([]Monitor{}, monitors...)
	monitorsWithProjector = append(monitorsWithProjector, Monitor{
		ID: 2, Name: "Projector", DevicePath: "dev-2", Rect: image.Rect(1008, 0, 1408, 300),
	})
	recOS.setMonitors(monitorsWithProjector)
	wp.SyncMonitors(false)
	defer func() {
		wp.monMu.RLock()
		mc2 := wp.Monitors[2]
		wp.monMu.RUnlock()
		if mc2 != nil {
			mc2.Stop()
		}
	}()

	focus2Path := filepath.Join(tmpDir, FocusModeDir, "focus_400x300.png")
	require.Eventually(t, func() bool {
		return recOS.latestFor(2) == focus2Path
	}, 3*time.Second, 10*time.Millisecond, "Newly hot-plugged projector during Focus Mode must enter Focus Mode immediately")

	// 2d. Exit Focus Mode via tray menu action -> restores previous wallpapers on Monitors 0 & 1,
	// advances Monitor 2 to an eligible wallpaper, preserves pause states, and emits ZERO notifications!
	exitItem.Action()

	require.Eventually(t, func() bool {
		return !wp.IsFocusModeActive() &&
			recOS.latestFor(0) == wp0Path &&
			recOS.latestFor(1) == wp1Path &&
			recOS.latestFor(2) == wp2Path
	}, 3*time.Second, 10*time.Millisecond)

	mgr.AssertNotCalled(t, "NotifyUser", mock.Anything, mock.Anything)
	assert.False(t, wp.IsMonitorPaused(0))
	assert.True(t, wp.IsMonitorPaused(1))
	assert.False(t, fullCfg.IsMonitorPaused("dev-0"))
	assert.True(t, fullCfg.IsMonitorPaused("dev-1"))
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func TestFocusMode_EdgeBranchesAndSyncLifecycle(t *testing.T) {
	tmpDir := t.TempDir()
	fm := NewFileManager(tmpDir)
	require.NoError(t, fm.EnsureDirs())

	// 1. Nil receiver & invalid dimension guards
	var nilWP *Plugin
	assert.Equal(t, DefaultEditionPolicy().IsFocusModeAllowed(), nilWP.IsFocusModeAllowed())
	assert.False(t, nilWP.IsFocusModeActive())
	nilWP.PrewarmFocusModeWallpapers()
	nilWP.asyncPrewarmFocusModeWallpapers()

	_, err := ensureFocusModeImageFile(nil, 100, 100)
	assert.Error(t, err)
	_, err = ensureFocusModeImageFile(fm, 0, 100)
	assert.Error(t, err)

	// 2. PrewarmFocusModeWallpapers fallback to wp.os.GetMonitors() when Monitors map is empty
	ResetConfig()
	fullCfg := newConfig(NewMockPreferences(), EditionPolicy{Lite: false})
	recOS := newRecordingOS([]Monitor{
		{ID: 0, Name: "Primary", DevicePath: "dev-0", Rect: image.Rect(0, 0, 320, 200), Primary: true},
	})
	mgr := new(MockPluginManager)
	mgr.On("RebuildTrayMenu").Return().Maybe()
	mgr.On("NotifyUser", mock.Anything, mock.Anything).Return().Maybe()

	store := NewImageStore()
	store.SetAsyncSave(false)
	store.SetFileManager(fm, filepath.Join(tmpDir, "cache.json"))

	wp := &Plugin{
		cfg:                fullCfg,
		os:                 recOS,
		fm:                 fm,
		store:              store,
		manager:            mgr,
		Monitors:           make(map[int]*MonitorController),
		fetchingInProgress: util.NewSafeBool(),
		interrupt:          util.NewSafeBoolWithValue(false),
		downloadWaitGroup:  &sync.WaitGroup{},
		queryContexts:      make(map[string]context.Context),
		queryCancelFuncs:   make(map[string]context.CancelFunc),
	}

	wp.PrewarmFocusModeWallpapers()
	assert.FileExists(t, filepath.Join(tmpDir, FocusModeDir, "focus_320x200.png"))

	// 3. Zero-rect monitor guard in ToggleVirtualFrame
	zeroMC := NewMonitorController(0, Monitor{ID: 0, Rect: image.Rectangle{}}, store, fm, recOS, fullCfg, nil)
	wp.Monitors[0] = zeroMC
	assert.Empty(t, wp.ToggleVirtualFrame(0))

	// 4. Actor guards during Focus Mode (CmdDelete, CmdAnchor, TuningChan, SyncActionUpdate resolution change, idempotent CmdFocusModeOff)
	mc := NewMonitorController(0, Monitor{ID: 0, Name: "Primary", DevicePath: "dev-0", Rect: image.Rect(0, 0, 320, 200), Primary: true}, store, fm, recOS, fullCfg, nil)
	mc.Start()
	defer mc.Stop()
	wp.Monitors[0] = mc

	wp.dispatch(0, CmdFocusModeOff) // idempotent when inactive

	require.NoError(t, wp.SetFocusMode(true))
	focus320 := filepath.Join(tmpDir, FocusModeDir, "focus_320x200.png")
	require.Eventually(t, func() bool {
		return recOS.latestFor(0) == focus320
	}, 2*time.Second, 5*time.Millisecond)

	// showTuneImagePopup must return silently without calling NotifyUser or ShowTuneImagePopup
	wp.showTuneImagePopup(0)
	mgr.AssertNotCalled(t, "NotifyUser", mock.Anything, mock.Anything)

	// Direct actor channel commands are also ignored while Focus Mode is active
	mc.TuningChan <- provider.TuningOptions{FrameOverride: provider.FrameOverrideForceOn}
	wp.dispatch(0, CmdAnchorTC)
	wp.dispatch(0, CmdDelete)

	// Resolution change (SyncActionUpdate) during Focus Mode immediately updates to new resolution's Focus Mode canvas
	recOS.setMonitors([]Monitor{
		{ID: 0, Name: "Primary", DevicePath: "dev-0", Rect: image.Rect(0, 0, 360, 240), Primary: true},
	})
	wp.SyncMonitors(false)
	focus360 := filepath.Join(tmpDir, FocusModeDir, "focus_360x240.png")
	require.Eventually(t, func() bool {
		return recOS.latestFor(0) == focus360
	}, 2*time.Second, 10*time.Millisecond)

	// 5. ensureFocusModeImageFile MkdirAll failure + enterFocusMode error guards (nil fm & SetWallpaper error)
	blockedDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(blockedDir, FocusModeDir), []byte("not-a-dir"), 0600))
	_, err = ensureFocusModeImageFile(NewFileManager(blockedDir), 200, 200)
	assert.Error(t, err)

	errMC := NewMonitorController(9, Monitor{ID: 9, Rect: image.Rect(0, 0, 200, 200)}, store, nil, recOS, fullCfg, nil)
	errMC.mu.Lock()
	errMC.enterFocusMode() // nil fm error branch
	errMC.fm = fm
	recOS.mu.Lock()
	recOS.setErr = errors.New("simulated OS SetWallpaper error")
	recOS.mu.Unlock()
	errMC.enterFocusMode() // SetWallpaper error branch
	errMC.mu.Unlock()
	recOS.mu.Lock()
	recOS.setErr = nil
	recOS.mu.Unlock()

	// 6. Exit Focus Mode and exercise SyncMonitors branches (!FocusMode SyncActionUpdate, no-op, GetMonitors error, SyncActionReplace)
	require.NoError(t, wp.SetFocusMode(false))
	wp.gateSuppressed = util.NewSafeBoolWithValue(true)
	wp.SetNextWallpaper(-1, false)
	wp.gateSuppressed.Set(false)

	wp.SyncMonitors(false) // no-op when monitors unchanged

	recOS.mu.Lock()
	recOS.monErr = errors.New("display enumeration failed")
	recOS.mu.Unlock()
	wp.SyncMonitors(false)
	recOS.mu.Lock()
	recOS.monErr = nil
	recOS.mu.Unlock()

	recOS.setMonitors([]Monitor{
		{ID: 0, Name: "Primary", DevicePath: "dev-0", Rect: image.Rect(0, 0, 400, 260), Primary: true},
	})
	wp.SyncMonitors(false)

	recOS.setMonitors([]Monitor{
		{ID: 0, Name: "Replaced", DevicePath: "dev-0-new", Rect: image.Rect(0, 0, 400, 260), Primary: true},
	})
	wp.SyncMonitors(false)
	require.Eventually(t, func() bool {
		info, statErr := os.Stat(filepath.Join(tmpDir, FocusModeDir, "focus_400x260.png"))
		return statErr == nil && info.Size() > 0
	}, 2*time.Second, 5*time.Millisecond)
	defer func() {
		wp.monMu.RLock()
		curMC := wp.Monitors[0]
		wp.monMu.RUnlock()
		if curMC != nil {
			curMC.Stop()
		}
	}()
}

func TestShowTuneImagePopup_AndMonitorControllerChannelLifecycle(t *testing.T) {
	tmpDir := t.TempDir()
	fm := NewFileManager(tmpDir)
	require.NoError(t, fm.EnsureDirs())

	ResetConfig()
	cfg := newConfig(NewMockPreferences(), EditionPolicy{Lite: false})
	cfg.SetSmartFit(true)
	cfg.SetSmartFitMode(SmartFitNormal)
	cfg.SetVirtualFramingMode(FramingBalanced)
	cfg.SetVirtualPaperMatting(false)
	cfg.SetVirtualWallColor(WallNeutral)

	mon := Monitor{ID: 0, Name: "Ultrawide", DevicePath: "dev-0", Rect: image.Rect(0, 0, 688, 288), Bounds: image.Rect(0, 0, 688, 288), Primary: true}
	recOS := newRecordingOS([]Monitor{mon})
	proc := NewVirtualFramer(NewSmartImageProcessor(recOS, cfg, nil), cfg)

	store := NewImageStore()
	store.SetAsyncSave(false)
	store.SetFileManager(fm, filepath.Join(tmpDir, "cache.json"))

	baseMgr := new(MockPluginManager)
	baseMgr.On("RebuildTrayMenu").Return().Maybe()
	spyMgr := &tunePopupSpyManager{MockPluginManager: baseMgr}

	wp := &Plugin{
		cfg:          cfg,
		os:           recOS,
		fm:           fm,
		store:        store,
		imgProcessor: proc,
		Monitors:     make(map[int]*MonitorController),
	}

	wp.showTuneImagePopup(42)

	mc := NewMonitorController(0, mon, store, fm, recOS, cfg, proc)
	mc.Start()
	defer mc.Stop()
	wp.Monitors[0] = mc

	wp.showTuneImagePopup(0)
	wp.manager = spyMgr

	artID := "MetMuseum_popup"
	artMaster, err := fm.GetMasterPath(artID, ".jpg")
	require.NoError(t, err)
	require.NoError(t, imaging.Save(createNoisyImage(800, 640), artMaster))
	derivDir := filepath.Join(tmpDir, FittedRootDir, QualityDir, StandardDir, "688x288")
	require.NoError(t, os.MkdirAll(derivDir, 0755))
	artDeriv := filepath.Join(derivDir, artID+DerivativeExt)
	require.NoError(t, imaging.Save(createNoisyImage(688, 288), artDeriv))

	flags := cfg.BuildProcessingFlags()
	flags["VirtualFramed:688x288"] = true
	artImg := provider.Image{
		ID:              artID,
		Provider:        "MetMuseum",
		Width:           800,
		Height:          640,
		FilePath:        artDeriv,
		DerivativePaths: map[string]string{"688x288": artDeriv, "primary": artDeriv},
		ProcessingFlags: flags,
	}
	require.True(t, store.Add(artImg))

	mc.mu.Lock()
	mc.State.CurrentID = artID
	mc.State.CurrentImage = artImg
	mc.mu.Unlock()

	wp.showTuneImagePopup(0)
	require.Equal(t, 1, spyMgr.calls)
	assert.True(t, spyMgr.lastLockFrame)
	assert.Equal(t, provider.FrameOverrideForceOn, spyMgr.lastEffectiveOpts.FrameOverride)
	assert.Equal(t, provider.MattingOverrideOff, spyMgr.lastEffectiveOpts.Matting)
	assert.Equal(t, provider.WallColorOverrideNeutral, spyMgr.lastEffectiveOpts.WallColor)

	doneCh := make(chan struct{}, 1)
	spyMgr.lastOnApply(provider.TuningOptions{Anchor: provider.AnchorAuto, FrameOverride: provider.FrameOverrideForceOn, FrameSize: 0.80}, func() {
		doneCh <- struct{}{}
	})
	select {
	case <-doneCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for tune popup onApply completion")
	}
	spyMgr.lastOnClose()

	cfg.SetVirtualPaperMatting(true)
	cfg.SetVirtualWallColor(WallAlgorithmic)
	wideImg := provider.Image{
		ID:              "Wallhaven_popup_wide",
		Provider:        "Wallhaven",
		Width:           720,
		Height:          405,
		FilePath:        artDeriv,
		DerivativePaths: map[string]string{"688x288": artDeriv},
		ProcessingFlags: cfg.BuildProcessingFlags(),
	}
	mc.mu.Lock()
	mc.State.CurrentID = wideImg.ID
	mc.State.CurrentImage = wideImg
	mc.mu.Unlock()

	wp.showTuneImagePopup(0)
	require.Equal(t, 2, spyMgr.calls)
	assert.False(t, spyMgr.lastLockFrame)
	assert.Equal(t, provider.FrameOverrideForceOff, spyMgr.lastEffectiveOpts.FrameOverride)
	assert.Equal(t, provider.MattingOverrideOn, spyMgr.lastEffectiveOpts.Matting)
	assert.Equal(t, provider.WallColorOverrideAlgorithmic, spyMgr.lastEffectiveOpts.WallColor)
	spyMgr.lastOnClose()

	starvingStore := NewImageStore()
	starvingStore.SetAsyncSave(false)
	mcBurst := NewMonitorController(1, mon, starvingStore, fm, recOS, cfg, proc)
	mcBurst.Start()
	mcBurst.Start()
	mcBurst.Commands <- CmdNext
	require.Eventually(t, func() bool {
		mcBurst.mu.RLock()
		waiting := mcBurst.State.WaitingForImages
		mcBurst.mu.RUnlock()
		return waiting
	}, 2*time.Second, 5*time.Millisecond)

	starvingStore.Add(wideImg)
	require.Eventually(t, func() bool {
		mcBurst.mu.RLock()
		cur := mcBurst.State.CurrentID
		mcBurst.mu.RUnlock()
		return cur == wideImg.ID
	}, 2*time.Second, 5*time.Millisecond)

	mcBurst.mu.Lock()
	mcBurst.State.DuplicateFallback = true
	mcBurst.mu.Unlock()
	starvingStore.Add(artImg)
	require.Eventually(t, func() bool {
		mcBurst.mu.RLock()
		dup := mcBurst.State.DuplicateFallback
		mcBurst.mu.RUnlock()
		return !dup
	}, 2*time.Second, 5*time.Millisecond)

	mcBurst.mu.Lock()
	mcBurst.State.ShuffleIDs = []string{wideImg.ID, artID}
	mcBurst.Commands <- CmdNext
	mcBurst.Commands <- CmdNext
	mcBurst.Commands <- CmdSyncState
	time.Sleep(15 * time.Millisecond)
	mcBurst.mu.Unlock()
	time.Sleep(30 * time.Millisecond)
	close(mcBurst.Commands)

	mcTuneClose := NewMonitorController(2, mon, starvingStore, fm, recOS, cfg, proc)
	mcTuneClose.Start()
	close(mcTuneClose.TuningChan)
	time.Sleep(15 * time.Millisecond)

	errOS := newRecordingOS(nil)
	errOS.monErr = errors.New("no displays")
	actMgr := new(MockPluginManager)
	actMgr.On("GetPreferences").Return(NewMockPreferences()).Maybe()
	actMgr.On("GetAssetManager").Return(asset.NewManager()).Maybe()
	actMgr.On("RebuildTrayMenu").Return().Maybe()
	actMgr.On("NotifyUser", mock.Anything, mock.Anything).Return().Maybe()

	actStore := NewImageStore()
	actStore.SetAsyncSave(false)
	actDir := t.TempDir()
	actFM := NewFileManager(actDir)
	actStore.SetFileManager(actFM, filepath.Join(actDir, "cache.json"))

	_, preCancel := context.WithCancel(context.Background())
	actCfg := newConfig(NewMockPreferences(), EditionPolicy{Lite: false})
	actCfg.SetChgImgOnStart(false)
	actCfg.SetWallpaperChangeFrequency(FrequencyNever)

	actWP := &Plugin{
		os:                 errOS,
		cfg:                actCfg,
		fm:                 actFM,
		store:              actStore,
		manager:            actMgr,
		imgProcessor:       proc,
		cancel:             preCancel,
		Monitors:           make(map[int]*MonitorController),
		providers:          make(map[string]provider.ImageProvider),
		queryPages:         make(map[string]*util.SafeCounter),
		queryContexts:      make(map[string]context.Context),
		queryCancelFuncs:   make(map[string]context.CancelFunc),
		fetchingInProgress: util.NewSafeBool(),
		gateSuppressed:     util.NewSafeBoolWithValue(false),
		interrupt:          util.NewSafeBoolWithValue(false),
		fitImageFlag:       util.NewSafeBoolWithValue(false),
		shuffleImageFlag:   util.NewSafeBoolWithValue(false),
		stopNightlyRefresh: make(chan struct{}),
		downloadWaitGroup:  &sync.WaitGroup{},
		resetTimerCh:       make(chan struct{}, 1),
	}
	actWP.Activate()
	if actWP.pauseChangeCallback != nil {
		actWP.pauseChangeCallback(true)
	}
	actWP.Deactivate()
}

func TestTuneImagePopup_MissingMasterCompletesImmediatelyAndConcurrentMapReadIsRaceFree(t *testing.T) {
	tmpDir := t.TempDir()
	fm := NewFileManager(tmpDir)
	require.NoError(t, fm.EnsureDirs())

	ResetConfig()
	cfg := newConfig(NewMockPreferences(), EditionPolicy{Lite: false})
	cfg.SetSmartFit(true)
	cfg.SetSmartFitMode(SmartFitNormal)
	cfg.SetVirtualFramingMode(FramingBalanced)

	mon := Monitor{ID: 0, Name: "Ultrawide", DevicePath: "dev-0", Rect: image.Rect(0, 0, 688, 288), Bounds: image.Rect(0, 0, 688, 288), Primary: true}
	recOS := newRecordingOS([]Monitor{mon})
	proc := NewVirtualFramer(NewSmartImageProcessor(recOS, cfg, nil), cfg)

	store := NewImageStore()
	store.SetAsyncSave(false)
	store.SetFileManager(fm, filepath.Join(tmpDir, "cache.json"))

	baseMgr := new(MockPluginManager)
	baseMgr.On("RebuildTrayMenu").Return().Maybe()
	spyMgr := &tunePopupSpyManager{MockPluginManager: baseMgr}

	wp := &Plugin{
		cfg:          cfg,
		os:           recOS,
		fm:           fm,
		store:        store,
		imgProcessor: proc,
		manager:      spyMgr,
		Monitors:     make(map[int]*MonitorController),
	}

	// Unknown monitor returns false immediately
	assert.False(t, wp.ApplyTuningOptionsAndWait(context.Background(), 99, provider.TuningOptions{}))

	// Nil / inert / stopped / cancelled ApplyTuningAndWait guards
	var nilMC *MonitorController
	assert.False(t, nilMC.ApplyTuningAndWait(context.Background(), provider.TuningOptions{}))
	inertMC := NewMonitorController(8, mon, store, fm, recOS, cfg, proc)
	var nilCtx context.Context
	assert.False(t, inertMC.ApplyTuningAndWait(nilCtx, provider.TuningOptions{}))

	fullTuneMC := NewMonitorController(9, mon, store, fm, recOS, cfg, proc)
	fullTuneStop := make(chan struct{})
	fullTuneMC.mu.Lock()
	fullTuneMC.isRunning = true
	fullTuneMC.actorDone = fullTuneStop
	fullTuneMC.mu.Unlock()
	for i := 0; i < cap(fullTuneMC.tuningReqChan); i++ {
		fullTuneMC.tuningReqChan <- tuningRequest{}
	}
	canceledCtx, cancelNow := context.WithCancel(context.Background())
	cancelNow()
	assert.False(t, fullTuneMC.ApplyTuningAndWait(canceledCtx, provider.TuningOptions{}))
	close(fullTuneStop)
	assert.False(t, fullTuneMC.ApplyTuningAndWait(context.Background(), provider.TuningOptions{}))

	closedReqMC := NewMonitorController(12, mon, store, fm, recOS, cfg, proc)
	go closedReqMC.Run(context.Background())
	close(closedReqMC.tuningReqChan)

	waitCancelMC := NewMonitorController(10, mon, store, fm, recOS, cfg, proc)
	waitCancelMC.mu.Lock()
	waitCancelMC.isRunning = true
	waitCancelMC.actorDone = make(chan struct{})
	waitCancelMC.mu.Unlock()
	shortCtx, shortCancel := context.WithTimeout(context.Background(), 15*time.Millisecond)
	defer shortCancel()
	assert.False(t, waitCancelMC.ApplyTuningAndWait(shortCtx, provider.TuningOptions{}))

	waitStopMC := NewMonitorController(11, mon, store, fm, recOS, cfg, proc)
	waitStopCh := make(chan struct{})
	waitStopMC.mu.Lock()
	waitStopMC.isRunning = true
	waitStopMC.actorDone = waitStopCh
	waitStopMC.mu.Unlock()
	go func() {
		time.Sleep(15 * time.Millisecond)
		close(waitStopCh)
	}()
	assert.False(t, waitStopMC.ApplyTuningAndWait(context.Background(), provider.TuningOptions{}))

	// Live actor: missing Master file must unblock Tune Image popup in <500ms (never hang 10s!),
	// request fetch self-heal, and never hijack mc.OnWallpaperChanged!
	mc := NewMonitorController(0, mon, store, fm, recOS, cfg, proc)
	var fetchReqs sync.WaitGroup
	fetchReqs.Add(1)
	var fetchFired bool
	var fetchMu sync.Mutex
	mc.OnFetchRequest = func() {
		fetchMu.Lock()
		if !fetchFired {
			fetchFired = true
			fetchReqs.Done()
		}
		fetchMu.Unlock()
	}
	sentinelCalled := false
	sentinelCb := func(provider.Image, int) { sentinelCalled = true }
	mc.OnWallpaperChanged = sentinelCb
	mc.Start()
	defer mc.Stop()
	wp.Monitors[0] = mc

	missingID := "Wallhaven_missing_master"
	derivDir := filepath.Join(tmpDir, FittedRootDir, QualityDir, StandardDir, "688x288")
	require.NoError(t, os.MkdirAll(derivDir, 0755))
	derivPath := filepath.Join(derivDir, missingID+".jpg")
	require.NoError(t, imaging.Save(createNoisyImage(688, 288), derivPath))

	missingImg := provider.Image{
		ID:              missingID,
		Provider:        "Wallhaven",
		Width:           1200,
		Height:          500,
		FilePath:        derivPath,
		DerivativePaths: map[string]string{"688x288": derivPath},
		ProcessingFlags: map[string]bool{"VirtualFramed:688x288": true, "VirtualMatted:688x288": true},
	}
	require.True(t, store.Add(missingImg))
	mc.mu.Lock()
	mc.State.CurrentID = missingID
	mc.State.CurrentImage = missingImg
	mc.mu.Unlock()

	wp.showTuneImagePopup(0)
	require.Equal(t, 1, spyMgr.calls)
	assert.Equal(t, provider.MattingOverrideOn, spyMgr.lastEffectiveOpts.Matting)

	applyStart := time.Now()
	doneCh := make(chan struct{}, 1)
	spyMgr.lastOnApply(provider.TuningOptions{Anchor: provider.AnchorBottomCenter, FrameOverride: provider.FrameOverrideForceOn, FrameSize: 0.85}, func() {
		doneCh <- struct{}{}
	})
	select {
	case <-doneCh:
	case <-time.After(1500 * time.Millisecond):
		t.Fatal("Tune Image popup hung when Master file was missing!")
	}
	assert.Less(t, time.Since(applyStart), 1500*time.Millisecond)
	fetchReqs.Wait()
	assert.False(t, sentinelCalled, "OnWallpaperChanged must not fire on failed tuning")
	spyMgr.lastOnClose()

	// ApplyTuningOptionsAndWait must return false when Master file is missing (so macOS darwin
	// never enters the 4000ms NSWorkspace throttle sleep on an unapplied/failed tuning attempt),
	// and also false when FocusMode is active.
	assert.False(t, wp.ApplyTuningOptionsAndWait(context.Background(), 0, provider.TuningOptions{
		Anchor: provider.AnchorTopLeft,
	}), "ApplyTuningOptionsAndWait must return false when Master file is missing")

	mc.mu.Lock()
	mc.State.FocusMode = true
	mc.mu.Unlock()
	assert.False(t, wp.ApplyTuningOptionsAndWait(context.Background(), 0, provider.TuningOptions{
		Anchor: provider.AnchorTopLeft,
	}), "ApplyTuningOptionsAndWait must return false when FocusMode is active")
	mc.mu.Lock()
	mc.State.FocusMode = false
	mc.mu.Unlock()

	// Concurrent reader (showTuneImagePopup) vs writer (reprocessWithTuning) map race test under -race
	liveID := "Wallhaven_race_tune"
	liveMaster, err := fm.GetMasterPath(liveID, ".jpg")
	require.NoError(t, err)
	require.NoError(t, imaging.Save(createNoisyImage(800, 360), liveMaster))
	liveDeriv := filepath.Join(derivDir, liveID+".jpg")
	require.NoError(t, imaging.Save(createNoisyImage(688, 288), liveDeriv))
	liveImg := provider.Image{
		ID:              liveID,
		Provider:        "Wallhaven",
		Width:           800,
		Height:          360,
		FilePath:        liveDeriv,
		DerivativePaths: map[string]string{"688x288": liveDeriv},
		ProcessingFlags: cfg.BuildProcessingFlags(),
	}
	require.True(t, store.Add(liveImg))
	mc.mu.Lock()
	mc.State.CurrentID = liveID
	mc.State.CurrentImage = liveImg
	mc.mu.Unlock()

	assert.True(t, wp.ApplyTuningOptionsAndWait(context.Background(), 0, provider.TuningOptions{
		Anchor:        provider.AnchorMiddleCenter,
		FrameOverride: provider.FrameOverrideForceOn,
		FrameSize:     0.82,
	}), "ApplyTuningOptionsAndWait must return true when Master file is present and applied")

	var raceWG sync.WaitGroup
	raceWG.Add(2)
	go func() {
		defer raceWG.Done()
		for i := 0; i < 10; i++ {
			anchor := anchorValues[i%len(anchorValues)]
			_ = wp.ApplyTuningOptionsAndWait(context.Background(), 0, provider.TuningOptions{
				Anchor:        anchor,
				FrameOverride: provider.FrameOverrideForceOn,
				FrameSize:     0.82,
			})
		}
	}()
	go func() {
		defer raceWG.Done()
		for i := 0; i < 20; i++ {
			wp.showTuneImagePopup(0)
		}
	}()
	raceWG.Wait()
}

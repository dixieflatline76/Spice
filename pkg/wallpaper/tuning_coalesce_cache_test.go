package wallpaper

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/disintegration/imaging"
	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/dixieflatline76/Spice/v3/util"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func setupTuningTestController(t *testing.T, imgW, imgH, monW, monH int, edition EditionPolicy) (*MonitorController, *MockImageStore, *MockOS, *MockImageProcessor, *FileManager, *Config, string) {
	t.Helper()
	tmpDir := t.TempDir()
	fm := NewFileManager(tmpDir)
	require.NoError(t, fm.EnsureDirs())

	rkStr := fmt.Sprintf("%dx%d", monW, monH)
	resDir := filepath.Join(tmpDir, "fitted", "quality", rkStr)
	require.NoError(t, os.MkdirAll(resDir, 0755))

	imgID := "test_tune_img"
	masterPath, err := fm.GetMasterPath(imgID, ".png")
	require.NoError(t, err)
	src := image.NewNRGBA(image.Rect(0, 0, imgW, imgH))
	for y := 0; y < imgH; y++ {
		for x := 0; x < imgW; x++ {
			src.SetNRGBA(x, y, color.NRGBA{R: uint8(x % 256), G: uint8(y % 256), B: 128, A: 255}) //nolint:gosec // G115: modulo 256 fits in uint8
		}
	}
	require.NoError(t, imaging.Save(src, masterPath))

	rk := image.Rect(0, 0, monW, monH)
	derivPath := filepath.Join(resDir, imgID+".png")
	require.NoError(t, imaging.Save(image.NewNRGBA(rk), derivPath))

	mockStore := new(MockImageStore)
	mockStore.On("GetUpdateChannel").Return((<-chan struct{})(make(chan struct{}))).Maybe()
	mockStore.On("MarkSeen", mock.Anything).Maybe()

	mockOS := new(MockOS)
	mockOS.On("SetWallpaper", mock.Anything, 0).Return(nil).Maybe()
	mockOS.On("Stat", mock.Anything).Return(nil, nil).Maybe()

	mockIP := new(MockImageProcessor)

	cfg := newTestConfigForMonitor(t, edition)
	mon := Monitor{
		ID:         0,
		Name:       "Primary",
		DevicePath: "dev-0",
		Rect:       rk,
		Bounds:     rk,
		Primary:    true,
	}

	mc := NewMonitorController(0, mon, mockStore, fm, mockOS, cfg, mockIP)
	mc.State.CurrentID = imgID
	mc.State.CurrentImage = provider.Image{
		ID:       imgID,
		Provider: "Wallhaven",
		Width:    imgW,
		Height:   imgH,
		FilePath: derivPath,
		DerivativePaths: map[string]string{
			rkStr:     derivPath,
			"primary": derivPath,
		},
		ProcessingFlags: map[string]bool{},
	}

	return mc, mockStore, mockOS, mockIP, fm, cfg, masterPath
}

func newTestConfigForMonitor(t *testing.T, edition EditionPolicy) *Config {
	t.Helper()
	prefs := NewMockPreferences()
	cfg := &Config{
		Preferences:        prefs,
		editionPolicy:      edition,
		MonitorPauseStates: map[string]bool{},
		KnownMonitors:      map[string]string{},
		MuseumFraming:      map[string]bool{},
		AvoidSet:           map[string]bool{},
		Tuning:             DefaultTuningConfig(),
	}
	cfg.SetSmartFitMode(SmartFitNormal)
	return cfg
}

func TestMonitorController_AnchorThenToggleFrame_PreservesAnchorAndSerializes(t *testing.T) {
	mc, mockStore, _, mockIP, _, cfg, _ := setupTuningTestController(t, 400, 300, 320, 180, DefaultEditionPolicy())

	var mu sync.Mutex
	var seenOpts []provider.TuningOptions
	mockStore.On("SetTuningOptions", "test_tune_img", "320x180", mock.Anything).Return(true)
	mockIP.On("CheckCompatibility", 400, 300, 320, 180).Return(nil)
	mockIP.On("FitImage", mock.Anything, mock.Anything, 320, 180, mock.Anything).Run(func(args mock.Arguments) {
		opts := args.Get(4).(provider.TuningOptions)
		mu.Lock()
		seenOpts = append(seenOpts, opts)
		mu.Unlock()
	}).Return(image.NewNRGBA(image.Rect(0, 0, 320, 180)), nil)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go mc.Run(ctx)

	// 1. Send Anchor TopLeft followed immediately by CmdToggleFrame (ON), then CmdToggleFrame (OFF)
	mc.Commands <- CmdAnchorTL
	mc.Commands <- CmdToggleFrame
	mc.Commands <- CmdToggleFrame

	require.Eventually(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(seenOpts) == 3
	}, 3*time.Second, 10*time.Millisecond)

	mu.Lock()
	assert.Equal(t, provider.AnchorTopLeft, seenOpts[0].Anchor)
	assert.Equal(t, provider.FrameOverrideInherit, seenOpts[0].FrameOverride)

	// Second call: Frame ON MUST preserve AnchorTopLeft!
	assert.Equal(t, provider.AnchorTopLeft, seenOpts[1].Anchor)
	assert.Equal(t, provider.FrameOverrideForceOn, seenOpts[1].FrameOverride)

	// Third call: Frame OFF MUST preserve AnchorTopLeft!
	assert.Equal(t, provider.AnchorTopLeft, seenOpts[2].Anchor)
	assert.Equal(t, provider.FrameOverrideForceOff, seenOpts[2].FrameOverride)
	mu.Unlock()

	// Guards: SmartFitOff, FocusMode, and LockFrame refusal (with user notification callbacks)
	var notifMu sync.Mutex
	var notifs []string
	mc.OnNotifyUser = func(title, message string) {
		notifMu.Lock()
		notifs = append(notifs, title+": "+message)
		notifMu.Unlock()
	}

	cfg.SetSmartFitMode(SmartFitOff)
	mc.mu.Lock()
	mc.handleCommand(CmdToggleFrame)
	mc.mu.Unlock()
	mu.Lock()
	assert.Len(t, seenOpts, 3, "SmartFitOff must ignore CmdToggleFrame")
	mu.Unlock()
	require.Eventually(t, func() bool {
		notifMu.Lock()
		defer notifMu.Unlock()
		return len(notifs) == 1
	}, time.Second, 5*time.Millisecond)
	notifMu.Lock()
	assert.Contains(t, notifs[0], "Enable Smart Fit to use Virtual Framing")
	notifMu.Unlock()

	cfg.SetSmartFitMode(SmartFitNormal)
	mc.mu.Lock()
	mc.State.FocusMode = true
	mc.handleCommand(CmdToggleFrame)
	mc.State.FocusMode = false
	mc.mu.Unlock()
	mu.Lock()
	assert.Len(t, seenOpts, 3, "FocusMode must ignore CmdToggleFrame")
	mu.Unlock()

	// LockFrame guard: when framed and CheckCompatibility fails, cannot force frame off and notifies user
	mockIP2 := new(MockImageProcessor)
	mockIP2.On("CheckCompatibility", 400, 300, 320, 180).Return(errors.New("incompatible aspect"))
	mc.mu.Lock()
	mc.processor = mockIP2
	mc.State.CurrentImage.Tuning = map[string]provider.TuningOptions{
		"320x180": {Anchor: provider.AnchorTopLeft, FrameOverride: provider.FrameOverrideForceOn},
	}
	mc.handleCommand(CmdToggleFrame)
	gotAfterLocked := mc.State.CurrentImage.GetTuning("320x180")
	mc.mu.Unlock()
	assert.Equal(t, provider.FrameOverrideForceOn, gotAfterLocked.FrameOverride, "locked frame must not toggle OFF")
	require.Eventually(t, func() bool {
		notifMu.Lock()
		defer notifMu.Unlock()
		return len(notifs) == 2
	}, time.Second, 5*time.Millisecond)
	notifMu.Lock()
	assert.Contains(t, notifs[1], "Display 1: Frame Required (Aspect Ratio)")
	notifMu.Unlock()

	// Explicit CmdFrameOn / CmdFrameOff idempotency (already framed / already unframed do nothing) & empty image guard
	mc.mu.Lock()
	mc.processor = mockIP
	mc.State.CurrentImage.Tuning = map[string]provider.TuningOptions{
		"320x180": {Anchor: provider.AnchorTopLeft, FrameOverride: provider.FrameOverrideForceOff},
	}
	mc.handleCommand(CmdFrameOff) // Already unframed -> no-op
	mu.Lock()
	assert.Len(t, seenOpts, 3)
	mu.Unlock()

	mc.handleCommand(CmdFrameOn)  // Unframed -> turns ON
	mc.handleCommand(CmdFrameOn)  // Already framed -> no-op
	mc.handleCommand(CmdFrameOff) // Framed & compatible -> turns OFF

	savedID := mc.State.CurrentImage.ID
	mc.State.CurrentImage.ID = ""
	mc.handleCommand(CmdToggleFrame) // Empty image ID -> no-op
	mc.State.CurrentImage.ID = savedID
	mc.mu.Unlock()
	mu.Lock()
	assert.Len(t, seenOpts, 5)
	mu.Unlock()
}

func TestMonitorController_AnchorBurstCoalescesLatest(t *testing.T) {
	mc, mockStore, _, mockIP, _, _, _ := setupTuningTestController(t, 400, 300, 320, 180, DefaultEditionPolicy())

	// Pre-seed FrameOverrideForceOn to prove coalesced anchor preserves it
	mc.State.CurrentImage.Tuning = map[string]provider.TuningOptions{
		"320x180": {Anchor: provider.AnchorAuto, FrameOverride: provider.FrameOverrideForceOn},
	}

	firstStarted := make(chan struct{})
	releaseFirst := make(chan struct{})
	var callCount atomic.Int32
	var mu sync.Mutex
	var applied []provider.TuningOptions

	mockStore.On("SetTuningOptions", "test_tune_img", "320x180", mock.Anything).Return(true)
	mockIP.On("FitImage", mock.Anything, mock.Anything, 320, 180, mock.Anything).Run(func(args mock.Arguments) {
		n := callCount.Add(1)
		opts := args.Get(4).(provider.TuningOptions)
		if n == 1 {
			close(firstStarted)
			<-releaseFirst
		}
		mu.Lock()
		applied = append(applied, opts)
		mu.Unlock()
	}).Return(image.NewNRGBA(image.Rect(0, 0, 320, 180)), nil)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go mc.Run(ctx)

	mc.Commands <- CmdAnchorTL
	<-firstStarted

	// Queue a burst of 4 rapid anchor taps while call #1 is in flight, followed by a deterministic sentinel
	mc.Commands <- CmdAnchorTC
	mc.Commands <- CmdAnchorTR
	mc.Commands <- CmdAnchorMC
	mc.Commands <- CmdAnchorBR
	mc.Commands <- CmdPauseOn
	close(releaseFirst)

	require.Eventually(t, func() bool {
		mc.mu.RLock()
		defer mc.mu.RUnlock()
		return mc.State.Paused
	}, 3*time.Second, 5*time.Millisecond)

	assert.Equal(t, int32(2), callCount.Load(), "burst must coalesce to exactly 2 FitImage runs (initial + latest)")
	mu.Lock()
	defer mu.Unlock()
	require.Len(t, applied, 2)
	assert.Equal(t, provider.AnchorTopLeft, applied[0].Anchor)
	assert.Equal(t, provider.AnchorBottomRight, applied[1].Anchor)
	assert.Equal(t, provider.FrameOverrideForceOn, applied[1].FrameOverride)
}

func TestMonitorController_AnchorDrainPreservesFollowingNonAnchorCmd(t *testing.T) {
	mc, mockStore, _, mockIP, _, _, _ := setupTuningTestController(t, 400, 300, 320, 180, DefaultEditionPolicy())

	firstStarted := make(chan struct{})
	releaseFirst := make(chan struct{})
	var callCount atomic.Int32

	mockStore.On("SetTuningOptions", "test_tune_img", "320x180", mock.Anything).Return(true)
	mockIP.On("FitImage", mock.Anything, mock.Anything, 320, 180, mock.Anything).Run(func(args mock.Arguments) {
		if callCount.Add(1) == 1 {
			close(firstStarted)
			<-releaseFirst
		}
	}).Return(image.NewNRGBA(image.Rect(0, 0, 320, 180)), nil)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go mc.Run(ctx)

	mc.Commands <- CmdAnchorTL
	<-firstStarted

	mc.Commands <- CmdAnchorTC
	mc.Commands <- CmdAnchorBR
	mc.Commands <- CmdPauseOn // Must NOT be dropped by anchor draining!
	close(releaseFirst)

	require.Eventually(t, func() bool {
		mc.mu.RLock()
		defer mc.mu.RUnlock()
		return mc.State.Paused && mc.State.CurrentImage.GetTuning("320x180").Anchor == provider.AnchorBottomRight
	}, 3*time.Second, 10*time.Millisecond)
	assert.Equal(t, int32(2), callCount.Load())
}

func TestMonitorController_TuningChanBurstCoalescesLatest(t *testing.T) {
	mc, mockStore, _, mockIP, _, _, _ := setupTuningTestController(t, 400, 300, 320, 180, DefaultEditionPolicy())

	firstStarted := make(chan struct{})
	releaseFirst := make(chan struct{})
	secondDone := make(chan struct{})
	var callCount atomic.Int32
	var mu sync.Mutex
	var applied []provider.TuningOptions

	mockStore.On("SetTuningOptions", "test_tune_img", "320x180", mock.Anything).Return(true)
	mockIP.On("FitImage", mock.Anything, mock.Anything, 320, 180, mock.Anything).Run(func(args mock.Arguments) {
		n := callCount.Add(1)
		if n == 1 {
			close(firstStarted)
			<-releaseFirst
		}
		mu.Lock()
		applied = append(applied, args.Get(4).(provider.TuningOptions))
		mu.Unlock()
		if n == 2 {
			close(secondDone)
		}
	}).Return(image.NewNRGBA(image.Rect(0, 0, 320, 180)), nil)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go mc.Run(ctx)

	mc.TuningChan <- provider.TuningOptions{Anchor: provider.AnchorTopLeft}
	<-firstStarted

	mc.TuningChan <- provider.TuningOptions{Anchor: provider.AnchorTopCenter}
	mc.TuningChan <- provider.TuningOptions{Anchor: provider.AnchorMiddleCenter}
	mc.TuningChan <- provider.TuningOptions{Anchor: provider.AnchorBottomRight, FrameOverride: provider.FrameOverrideForceOn}
	close(releaseFirst)
	<-secondDone

	// Flush actor queue with deterministic command sentinel instead of time.Sleep
	mc.Commands <- CmdPauseOn
	require.Eventually(t, func() bool {
		mc.mu.RLock()
		defer mc.mu.RUnlock()
		return mc.State.Paused
	}, time.Second, 5*time.Millisecond)

	assert.Equal(t, int32(2), callCount.Load())
	mu.Lock()
	defer mu.Unlock()
	require.Len(t, applied, 2)
	assert.Equal(t, provider.AnchorBottomRight, applied[1].Anchor)
	assert.Equal(t, provider.FrameOverrideForceOn, applied[1].FrameOverride)
}

func TestMonitorController_LosslessTuningCache_PassiveTimerOnPausedMonitor_And24MPCap(t *testing.T) {
	// Unit checks for the 24 MP cap helper
	assert.True(t, shouldCacheTuningMaster(3840, 2160), "4K (8.3 MP) should be cached losslessly")
	assert.True(t, shouldCacheTuningMaster(6000, 4000), "exact 24 MP should be cached")
	assert.False(t, shouldCacheTuningMaster(6001, 4000), "> 24 MP giant museum scan must skip cache")
	assert.False(t, shouldCacheTuningMaster(0, 100), "zero dimensions must not be cached")

	mc, mockStore, _, mockIP, _, _, masterPath := setupTuningTestController(t, 450, 320, 360, 200, DefaultEditionPolicy())
	mc.State.Paused = true
	mc.tuningCacheTTLOverride = 250 * time.Millisecond

	mockStore.On("SetTuningOptions", "test_tune_img", "360x200", mock.Anything).Return(true)
	mockIP.On("FitImage", mock.Anything, mock.Anything, 360, 200, mock.Anything).Return(image.NewNRGBA(image.Rect(0, 0, 360, 200)), nil)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go mc.Run(ctx)

	// 1. First tap decodes from disk and caches exact unscaled 450x320 master
	mc.Commands <- CmdAnchorTL
	require.Eventually(t, func() bool {
		mc.mu.RLock()
		defer mc.mu.RUnlock()
		return mc.tuningCacheImg != nil && mc.tuningCacheID == "test_tune_img" &&
			mc.tuningCacheImg.Bounds() == image.Rect(0, 0, 450, 320)
	}, 2*time.Second, 5*time.Millisecond)

	// 2. While still inside 250ms TTL, remove master on disk: second anchor tap MUST succeed from cache!
	mc.mu.Lock()
	mc.tuningCacheAt = time.Now()
	mc.mu.Unlock()
	require.NoError(t, os.Remove(masterPath))
	mc.Commands <- CmdAnchorBR
	require.Eventually(t, func() bool {
		mc.mu.RLock()
		defer mc.mu.RUnlock()
		return mc.State.CurrentImage.GetTuning("360x200").Anchor == provider.AnchorBottomRight
	}, 2*time.Second, 5*time.Millisecond)

	// 3. PASSIVE EXPIRY ON PAUSED MONITOR: with zero further commands or manual evict calls,
	// mc.Run()'s internal eviction timer MUST release tuningCacheImg automatically!
	require.Eventually(t, func() bool {
		mc.mu.RLock()
		defer mc.mu.RUnlock()
		return mc.tuningCacheImg == nil && mc.tuningCacheID == ""
	}, 3*time.Second, 10*time.Millisecond, "paused monitor must automatically evict decoded tuning cache after TTL")

	// 4. Explicit CmdEvictTuningCache & CmdTuningEnd & FocusMode evict immediately without waiting for TTL
	mc.mu.Lock()
	mc.tuningCacheID = "test_tune_img"
	mc.tuningCacheImg = image.NewNRGBA(image.Rect(0, 0, 10, 10))
	mc.tuningCacheAt = time.Now()
	mc.handleCommand(CmdEvictTuningCache)
	assert.Nil(t, mc.tuningCacheImg)

	mc.tuningCacheID = "test_tune_img"
	mc.tuningCacheImg = image.NewNRGBA(image.Rect(0, 0, 10, 10))
	mc.handleCommand(CmdTuningEnd)
	assert.Nil(t, mc.tuningCacheImg)

	mc.tuningCacheID = "test_tune_img"
	mc.tuningCacheImg = image.NewNRGBA(image.Rect(0, 0, 10, 10))
	mc.enterFocusMode()
	assert.Nil(t, mc.tuningCacheImg)
	mc.mu.Unlock()
}

func TestSmartImageProcessor_ManualAnchorSkipsEnergy(t *testing.T) {
	cfg := newTestConfigForMonitor(t, DefaultEditionPolicy())
	proc := NewSmartImageProcessor(nil, cfg, nil)

	src := image.NewNRGBA(image.Rect(0, 0, 800, 600))
	for y := 0; y < 600; y++ {
		for x := 0; x < 800; x++ {
			src.SetNRGBA(x, y, color.NRGBA{R: uint8((x * 3) % 256), G: uint8((y * 5) % 256), B: 90, A: 255}) //nolint:gosec // G115: modulo 256 fits in uint8
		}
	}

	assert.True(t, shouldCalculateEnergyForAnchor(provider.AnchorAuto))
	assert.False(t, shouldCalculateEnergyForAnchor(provider.AnchorTopLeft))
	assert.False(t, shouldCalculateEnergyForAnchor(provider.AnchorBottomRight))

	out, err := proc.FitImage(context.Background(), src, 600, 300, provider.TuningOptions{Anchor: provider.AnchorTopLeft})
	require.NoError(t, err)
	assert.Equal(t, image.Rect(0, 0, 600, 300), out.Bounds())
}

func TestPlugin_SetCropAnchor_DispatchToggleFrame_AndSnapshotHUDMonitors(t *testing.T) {
	cfg := newTestConfigForMonitor(t, DefaultEditionPolicy())
	mockOS := new(MockOS)
	mockIP := new(MockImageProcessor)
	mockIP.On("CheckCompatibility", 400, 300, 1920, 1080).Return(nil).Maybe()
	mockIP.On("CheckCompatibility", 800, 640, 1440, 2560).Return(errors.New("locked")).Maybe()

	mc0 := &MonitorController{
		ID:       0,
		Monitor:  Monitor{ID: 0, Name: "Main", Primary: true, Rect: image.Rect(0, 0, 1920, 1080), Bounds: image.Rect(0, 0, 1920, 1080)},
		Commands: make(chan Command, 10),
		State: &MonitorState{
			Paused: true,
			CurrentImage: provider.Image{
				ID:          "img0",
				Width:       400,
				Height:      300,
				IsFavorited: true,
				Tuning: map[string]provider.TuningOptions{
					"1920x1080": {Anchor: provider.AnchorTopRight, FrameOverride: provider.FrameOverrideForceOn},
				},
			},
		},
	}
	mc1 := &MonitorController{
		ID:       1,
		Monitor:  Monitor{ID: 1, Name: "Side", Primary: false, Rect: image.Rect(0, 0, 1440, 2560), Bounds: image.Rect(1920, 0, 3360, 2560)},
		Commands: make(chan Command, 10),
		State: &MonitorState{
			Paused: false,
			CurrentImage: provider.Image{
				ID:              "img1",
				Width:           800,
				Height:          640,
				ProcessingFlags: map[string]bool{"VirtualFramed:1440x2560": true},
			},
		},
	}

	wp := &Plugin{
		cfg:          cfg,
		os:           mockOS,
		imgProcessor: mockIP,
		Monitors:     map[int]*MonitorController{1: mc1, 0: mc0},
	}

	// SnapshotHUDMonitors returns sorted by ID with accurate Bounds and live state
	snaps := wp.SnapshotHUDMonitors()
	require.Len(t, snaps, 2)
	assert.Equal(t, 0, snaps[0].ID)
	assert.Equal(t, image.Rect(0, 0, 1920, 1080), snaps[0].Bounds)
	assert.True(t, snaps[0].Primary)
	assert.True(t, snaps[0].Paused)
	assert.True(t, snaps[0].Favorited)
	assert.Equal(t, provider.AnchorTopRight, snaps[0].ActiveAnchor)
	assert.True(t, snaps[0].FrameActive)
	assert.False(t, snaps[0].LockFrame)

	assert.Equal(t, 1, snaps[1].ID)
	assert.Equal(t, image.Rect(1920, 0, 3360, 2560), snaps[1].Bounds)
	assert.Equal(t, provider.AnchorAuto, snaps[1].ActiveAnchor)
	assert.True(t, snaps[1].FrameActive)
	assert.True(t, snaps[1].LockFrame)

	// SetCropAnchor dispatches CmdAnchor*
	wp.SetCropAnchor(0, provider.AnchorBottomLeft)
	assert.Equal(t, CmdAnchorBL, <-mc0.Commands)

	// Invalid anchor is ignored
	wp.SetCropAnchor(0, provider.CropAnchor(999))
	assert.Empty(t, mc0.Commands)

	// DispatchToggleVirtualFrame(0) dispatches CmdToggleFrame to a single monitor
	wp.DispatchToggleVirtualFrame(0)
	assert.Equal(t, CmdToggleFrame, <-mc0.Commands)

	// DispatchToggleVirtualFrame(-1) converges mixed monitors uniformly:
	// First make mc1 unframed while mc0 is framed -> All Displays (-1) must send CmdFrameOn!
	mc1.State.CurrentImage.ProcessingFlags["VirtualFramed:1440x2560"] = false
	wp.DispatchToggleVirtualFrame(-1)
	assert.Equal(t, CmdFrameOn, <-mc0.Commands)
	assert.Equal(t, CmdFrameOn, <-mc1.Commands)

	// When both mc0 and mc1 are framed -> All Displays (-1) must send CmdFrameOff!
	mc1.State.CurrentImage.ProcessingFlags["VirtualFramed:1440x2560"] = true
	wp.DispatchToggleVirtualFrame(-1)
	assert.Equal(t, CmdFrameOff, <-mc0.Commands)
	assert.Equal(t, CmdFrameOff, <-mc1.Commands)

	// EvictTuningCaches dispatches CmdEvictTuningCache to all monitors (and nil Plugin is a safe no-op)
	var nilWP *Plugin
	nilWP.EvictTuningCaches()
	assert.Nil(t, nilWP.SnapshotHUDMonitors())
	wp.EvictTuningCaches()
	assert.Equal(t, CmdEvictTuningCache, <-mc0.Commands)
	assert.Equal(t, CmdEvictTuningCache, <-mc1.Commands)

	// Combined refusal notification when turning OFF across multiple locked displays (1 toast, not 2!)
	mockIPAllLocked := new(MockImageProcessor)
	mockIPAllLocked.On("CheckCompatibility", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(errors.New("locked"))
	wp.imgProcessor = mockIPAllLocked
	mockPMLocked := new(MockPluginManager)
	mockPMLocked.On("NotifyUser", "Virtual Museum Frame", "Display 1, 2: Frame Required (Aspect Ratio)").Return().Once()
	wp.manager = mockPMLocked
	wp.DispatchToggleVirtualFrame(-1)
	assert.Equal(t, CmdFrameOff, <-mc0.Commands)
	assert.Equal(t, CmdFrameOff, <-mc1.Commands)
	mockPMLocked.AssertExpectations(t)
	wp.imgProcessor = mockIP

	// SmartFitOff notifies user once and does not dispatch
	mockPM := new(MockPluginManager)
	mockPM.On("NotifyUser", "Virtual Museum Frame", "Enable Smart Fit to use Virtual Framing").Return().Once()
	wp.manager = mockPM
	cfg.SetSmartFitMode(SmartFitOff)
	wp.DispatchToggleVirtualFrame(-1)
	assert.Empty(t, mc0.Commands)
	mockPM.AssertExpectations(t)
	cfg.SetSmartFitMode(SmartFitNormal)

	// FocusMode blocks SetCropAnchor and DispatchToggleVirtualFrame
	wp.focusModeActive.Store(true)
	wp.SetCropAnchor(0, provider.AnchorTopLeft)
	wp.DispatchToggleVirtualFrame(0)
	assert.Empty(t, mc0.Commands)
}

func TestDispatchToggleVirtualFrame_ConcurrentWithLiveReprocess_ZeroMapRace(t *testing.T) {
	// Runs a live MonitorController actor continuously mutating CurrentImage.Tuning and ProcessingFlags
	// in place inside reprocessWithTuning while concurrent reader goroutines hammer
	// DispatchToggleVirtualFrame(-1) and SnapshotHUDMonitors() under -race.
	mc, mockStore, _, mockIP, _, cfg, _ := setupTuningTestController(t, 400, 300, 320, 180, DefaultEditionPolicy())
	mockStore.On("SetTuningOptions", "test_tune_img", "320x180", mock.Anything).Return(true)
	mockIP.On("CheckCompatibility", 400, 300, 320, 180).Return(nil)
	mockIP.On("FitImage", mock.Anything, mock.Anything, 320, 180, mock.Anything).
		Return(image.NewNRGBA(image.Rect(0, 0, 320, 180)), nil)

	wp := &Plugin{
		cfg:          cfg,
		imgProcessor: mockIP,
		Monitors:     map[int]*MonitorController{0: mc},
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go mc.Run(ctx)

	var wg sync.WaitGroup
	// Writer goroutine sending rapid crop/tuning mutations
	wg.Add(1)
	go func() {
		defer wg.Done()
		anchors := []Command{CmdAnchorTL, CmdAnchorMC, CmdAnchorBR, CmdAnchorAuto}
		for i := 0; i < 60; i++ {
			wp.dispatch(0, anchors[i%len(anchors)])
		}
	}()

	// Concurrent reader+dispatcher goroutines reading CurrentImage maps via DispatchToggleVirtualFrame(-1) & SnapshotHUDMonitors()
	for r := 0; r < 3; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 40; i++ {
				wp.DispatchToggleVirtualFrame(-1)
				snaps := wp.SnapshotHUDMonitors()
				assert.Len(t, snaps, 1)
			}
		}()
	}
	wg.Wait()
}

func TestSnapshotHUDMonitors_NeverBlocksWhileReprocessWithTuningIsRendering(t *testing.T) {
	// Regression test: while FitImage is mid-render (e.g. 1-3.5s 4K/8K VirtualFramer render),
	// mc.Run() must release mc.mu so SnapshotHUDMonitors (Alt+Ctrl hover card summon) returns immediately!
	mc, mockStore, _, mockIP, _, cfg, _ := setupTuningTestController(t, 400, 300, 320, 180, DefaultEditionPolicy())
	mockStore.On("SetTuningOptions", "test_tune_img", "320x180", mock.Anything).Return(true)
	mockIP.On("CheckCompatibility", 400, 300, 320, 180).Return(nil).Maybe()

	fitEntered := make(chan struct{})
	releaseFit := make(chan struct{})
	mockIP.On("FitImage", mock.Anything, mock.Anything, 320, 180, mock.Anything).
		Run(func(mock.Arguments) {
			close(fitEntered)
			<-releaseFit
		}).
		Return(image.NewNRGBA(image.Rect(0, 0, 320, 180)), nil)

	wp := &Plugin{
		cfg:          cfg,
		imgProcessor: mockIP,
		Monitors:     map[int]*MonitorController{0: mc},
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go mc.Run(ctx)

	wp.dispatch(0, CmdAnchorTL)
	<-fitEntered

	// While FitImage is completely blocked on <-releaseFit, SnapshotHUDMonitors MUST return immediately!
	snapDone := make(chan []HUDMonitorSnapshot, 1)
	go func() {
		snapDone <- wp.SnapshotHUDMonitors()
	}()

	select {
	case snaps := <-snapDone:
		require.Len(t, snaps, 1)
		assert.Equal(t, 0, snaps[0].ID)
	case <-time.After(250 * time.Millisecond):
		close(releaseFit)
		t.Fatal("SnapshotHUDMonitors blocked on mc.mu while FitImage was running!")
	}

	close(releaseFit)
	mc.Commands <- CmdPauseOn
	require.Eventually(t, func() bool {
		mc.mu.RLock()
		defer mc.mu.RUnlock()
		return mc.State.Paused
	}, time.Second, 5*time.Millisecond)
	assert.Equal(t, provider.AnchorTopLeft, wp.SnapshotHUDMonitors()[0].ActiveAnchor)
}

func TestMonitorController_ReprocessWithTuning_ErrorAndFramingBranches(t *testing.T) {
	// 1. Empty CurrentImage.ID -> early return
	mc, mockStore, mockOS, mockIP, _, _, masterPath := setupTuningTestController(t, 400, 300, 320, 180, DefaultEditionPolicy())
	savedImg := mc.State.CurrentImage
	mc.State.CurrentImage = provider.Image{}
	mc.reprocessWithTuning(provider.TuningOptions{Anchor: provider.AnchorAuto})

	// 2. Missing master file on disk -> early return
	mc.State.CurrentImage = savedImg
	mockStore.On("SetTuningOptions", "test_tune_img", "320x180", mock.Anything).Return(true)
	rawMasterBytes, err := os.ReadFile(masterPath)
	require.NoError(t, err)
	require.NoError(t, os.Remove(masterPath))
	mc.reprocessWithTuning(provider.TuningOptions{Anchor: provider.AnchorTopLeft})

	// 3. Corrupt master file (imaging.Open error) -> early return
	require.NoError(t, os.WriteFile(masterPath, []byte("not-a-valid-image"), 0600))
	mc.reprocessWithTuning(provider.TuningOptions{Anchor: provider.AnchorTopLeft})

	// Restore valid master
	require.NoError(t, os.WriteFile(masterPath, rawMasterBytes, 0600))

	// 4. FitImage error -> early return
	mockIP.On("FitImage", mock.Anything, mock.Anything, 320, 180, provider.TuningOptions{Anchor: provider.AnchorTopRight}).
		Return((*image.NRGBA)(nil), errors.New("fit failed")).Once()
	mc.reprocessWithTuning(provider.TuningOptions{Anchor: provider.AnchorTopRight})

	// 5. Missing derivative path -> early return
	noDerivImg := cloneImage(savedImg)
	noDerivImg.DerivativePaths = nil
	mc.State.CurrentImage = noDerivImg
	mockIP.On("FitImage", mock.Anything, mock.Anything, 320, 180, provider.TuningOptions{Anchor: provider.AnchorAuto}).
		Return(image.NewNRGBA(image.Rect(0, 0, 320, 180)), nil).Once()
	mc.reprocessWithTuning(provider.TuningOptions{Anchor: provider.AnchorAuto})

	// 6. VirtualFramed + VirtualMatted flags, primary fallback path, SetWallpaper error, and OnWallpaperChanged callback
	jpgMaster, err := mc.fm.GetMasterPath("test_tune_img", ".jpg")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(jpgMaster, rawMasterBytes, 0600))
	primaryImg := cloneImage(savedImg)
	primaryImg.FilePath = "" // exercise default ".jpg" extension fallback
	primaryImg.DerivativePaths = map[string]string{"primary": savedImg.DerivativePaths["320x180"]}
	mc.State.CurrentImage = primaryImg
	mc.clearTuningCache()

	var cbCount atomic.Int32
	mc.OnWallpaperChanged = func(_ provider.Image, _ int) { cbCount.Add(1) }
	mockOS.ExpectedCalls = nil
	mockOS.On("SetWallpaper", mock.Anything, 0).Return(errors.New("os set error")).Once()
	mockIP.On("FitImage", mock.Anything, mock.Anything, 320, 180, provider.TuningOptions{Anchor: provider.AnchorBottomLeft}).
		Run(func(args mock.Arguments) {
			ctx := args.Get(0).(context.Context)
			*(ctx.Value(provider.VirtualFramedKey).(*bool)) = true
			*(ctx.Value(provider.VirtualMattedKey).(*bool)) = true
		}).
		Return(image.NewNRGBA(image.Rect(0, 0, 320, 180)), nil).Once()

	mc.reprocessWithTuning(provider.TuningOptions{Anchor: provider.AnchorBottomLeft})
	assert.Equal(t, int32(1), cbCount.Load())
	assert.True(t, mc.State.CurrentImage.ProcessingFlags["VirtualFramed:320x180"])
	assert.True(t, mc.State.CurrentImage.ProcessingFlags["VirtualMatted:320x180"])

	// 7. VirtualFramed=true, VirtualMatted=false clears VirtualMatted:<resKey>
	mockOS.On("SetWallpaper", mock.Anything, 0).Return(nil).Once()
	mockIP.On("FitImage", mock.Anything, mock.Anything, 320, 180, provider.TuningOptions{Anchor: provider.AnchorBottomRight}).
		Run(func(args mock.Arguments) {
			ctx := args.Get(0).(context.Context)
			*(ctx.Value(provider.VirtualFramedKey).(*bool)) = true
			*(ctx.Value(provider.VirtualMattedKey).(*bool)) = false
		}).
		Return(image.NewNRGBA(image.Rect(0, 0, 320, 180)), nil).Once()

	mc.reprocessWithTuning(provider.TuningOptions{Anchor: provider.AnchorBottomRight})
	assert.True(t, mc.State.CurrentImage.ProcessingFlags["VirtualFramed:320x180"])
	assert.False(t, mc.State.CurrentImage.ProcessingFlags["VirtualMatted:320x180"])
}

func TestApplyTuningAndWait_NeverWakesPrematurelyOnPriorAsyncTuning(t *testing.T) {
	// Proves ApplyTuningAndWait waits strictly for ITS OWN tuningRequest (optsB) rather than
	// returning prematurely when an already-in-flight async TuningChan pass (optsA) completes.
	mc, mockStore, _, mockIP, _, _, _ := setupTuningTestController(t, 400, 300, 320, 180, DefaultEditionPolicy())
	mockStore.On("SetTuningOptions", "test_tune_img", "320x180", mock.Anything).Return(true)

	optsAEntered := make(chan struct{})
	releaseOptsA := make(chan struct{})
	optsBEntered := make(chan struct{})
	releaseOptsB := make(chan struct{})

	optsA := provider.TuningOptions{Anchor: provider.AnchorTopLeft}
	optsB := provider.TuningOptions{Anchor: provider.AnchorBottomRight}

	mockIP.On("FitImage", mock.Anything, mock.Anything, 320, 180, optsA).
		Run(func(mock.Arguments) {
			close(optsAEntered)
			<-releaseOptsA
		}).
		Return(image.NewNRGBA(image.Rect(0, 0, 320, 180)), nil).Once()

	mockIP.On("FitImage", mock.Anything, mock.Anything, 320, 180, optsB).
		Run(func(mock.Arguments) {
			close(optsBEntered)
			<-releaseOptsB
		}).
		Return(image.NewNRGBA(image.Rect(0, 0, 320, 180)), nil).Once()

	mc.Start()
	defer mc.Stop()

	// 1. Start async optsA on TuningChan and wait until FitImage(optsA) is mid-flight
	mc.TuningChan <- optsA
	<-optsAEntered

	// 2. While optsA is still mid-flight, submit synchronous ApplyTuningAndWait(optsB)
	waitDone := make(chan bool, 1)
	go func() {
		waitDone <- mc.ApplyTuningAndWait(context.Background(), optsB)
	}()

	// 3. Let optsA finish while keeping optsB blocked inside FitImage(optsB):
	// ApplyTuningAndWait(optsB) MUST NOT return true prematurely when optsA completes!
	close(releaseOptsA)
	<-optsBEntered

	select {
	case res := <-waitDone:
		close(releaseOptsB)
		t.Fatalf("ApplyTuningAndWait returned %v prematurely before optsB finished!", res)
	default:
	}

	// 4. Release optsB -> ApplyTuningAndWait now completes cleanly with optsB applied
	close(releaseOptsB)
	require.True(t, <-waitDone)
	mc.mu.RLock()
	gotAnchor := mc.State.CurrentImage.GetTuning("320x180").Anchor
	mc.mu.RUnlock()
	assert.Equal(t, provider.AnchorBottomRight, gotAnchor)
}

func TestPlugin_BlockingFrameAndAnchorWait_BusyCountAndAllDisplaysConvergence(t *testing.T) {
	mc0, mockStore0, _, mockIP0, _, cfg, _ := setupTuningTestController(t, 400, 300, 320, 180, DefaultEditionPolicy())
	mc1, mockStore1, mockOS1, mockIP1, _, _, _ := setupTuningTestController(t, 400, 300, 320, 180, DefaultEditionPolicy())
	mc1.ID = 1
	mc1.Monitor.ID = 1
	mockOS1.On("SetWallpaper", mock.Anything, 1).Return(nil).Maybe()

	mockStore0.On("SetTuningOptions", "test_tune_img", "320x180", mock.Anything).Return(true)
	mockStore1.On("SetTuningOptions", "test_tune_img", "320x180", mock.Anything).Return(true)
	mockIP0.On("CheckCompatibility", mock.Anything, mock.Anything, 320, 180).Return(nil)
	mockIP1.On("CheckCompatibility", mock.Anything, mock.Anything, 320, 180).Return(nil)

	fitEntered := make(chan struct{})
	releaseFit := make(chan struct{})
	mockIP0.On("FitImage", mock.Anything, mock.Anything, 320, 180, mock.Anything).
		Run(func(mock.Arguments) {
			select {
			case <-fitEntered:
			default:
				close(fitEntered)
			}
			<-releaseFit
		}).
		Return(image.NewNRGBA(image.Rect(0, 0, 320, 180)), nil)
	mockIP1.On("FitImage", mock.Anything, mock.Anything, 320, 180, mock.Anything).
		Return(image.NewNRGBA(image.Rect(0, 0, 320, 180)), nil)

	wp := &Plugin{
		cfg:          cfg,
		imgProcessor: mockIP0,
		Monitors: map[int]*MonitorController{
			0: mc0,
			1: mc1,
		},
	}

	// Verify withDefaultTuningTimeout handles no-deadline and explicit-deadline contexts
	bgCtx, bgCancel := withDefaultTuningTimeout(context.Background())
	_, hasBgDL := bgCtx.Deadline()
	assert.True(t, hasBgDL)
	bgCancel()
	explicitCtx, explicitCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer explicitCancel()
	gotCtx, noopCancel := withDefaultTuningTimeout(explicitCtx)
	assert.Equal(t, explicitCtx, gotCtx)
	noopCancel()

	var nilWP *Plugin
	assert.False(t, nilWP.IsTuningBusy())
	assert.False(t, nilWP.ApplyTuningOptionsAndWait(context.Background(), 0, provider.TuningOptions{}))
	assert.False(t, nilWP.ToggleVirtualFrameAndWait(context.Background(), 0))
	assert.False(t, nilWP.SetCropAnchorAndWait(context.Background(), 0, provider.AnchorAuto))
	assert.NotEmpty(t, wp.ProcessingStatusText())
	assert.False(t, wp.SetCropAnchorAndWait(context.Background(), 0, provider.CropAnchor(999)))
	assert.False(t, wp.SetCropAnchorAndWait(context.Background(), 99, provider.AnchorAuto))
	assert.False(t, wp.ToggleVirtualFrameAndWait(context.Background(), 99))

	emptyWP := &Plugin{cfg: cfg, imgProcessor: mockIP0, Monitors: map[int]*MonitorController{}}
	assert.False(t, emptyWP.ToggleVirtualFrameAndWait(context.Background(), -1))
	assert.False(t, emptyWP.SetCropAnchorAndWait(context.Background(), -1, provider.AnchorAuto))

	mc0.Start()
	mc1.Start()
	defer mc0.Stop()
	defer mc1.Stop()

	// Buffer a pre-tuning command on mc0.Commands before ToggleVirtualFrameAndWait to verify preTuningCmdDrain
	mc0.Commands <- CmdPauseOn

	// 1. Single-monitor ToggleVirtualFrameAndWait raises IsTuningBusy() while mid-flight
	frameRes := make(chan bool, 1)
	go func() {
		frameRes <- wp.ToggleVirtualFrameAndWait(context.Background(), 0)
	}()
	<-fitEntered
	assert.True(t, wp.IsTuningBusy(), "IsTuningBusy must be true while reprocess is running")
	close(releaseFit)
	require.True(t, <-frameRes)
	assert.False(t, wp.IsTuningBusy(), "IsTuningBusy must clear once reprocess returns")
	mc0.mu.RLock()
	pausedAfterDrain := mc0.State.Paused
	mc0.mu.RUnlock()
	assert.True(t, pausedAfterDrain, "pre-queued command on mc.Commands must execute before tuning request")

	// 2. All-Displays (-1) ToggleVirtualFrameAndWait converges Monitor 1 ON (Monitor 0 was already ON)
	require.True(t, wp.ToggleVirtualFrameAndWait(context.Background(), -1))
	// And second All-Displays (-1) turns both OFF
	require.True(t, wp.ToggleVirtualFrameAndWait(context.Background(), -1))

	// 3. Single and All-Displays SetCropAnchorAndWait apply synchronously
	require.True(t, wp.SetCropAnchorAndWait(explicitCtx, 0, provider.AnchorTopLeft))
	require.True(t, wp.SetCropAnchorAndWait(context.Background(), -1, provider.AnchorBottomRight))

	// 4. SmartFitOff & FocusMode guards return false cleanly
	cfg.SetSmartFitMode(SmartFitOff)
	assert.False(t, wp.ToggleVirtualFrameAndWait(context.Background(), 0))
	cfg.SetSmartFitMode(SmartFitNormal)

	wp.focusModeActive.Store(true)
	assert.False(t, wp.ToggleVirtualFrameAndWait(context.Background(), 0))
	assert.False(t, wp.SetCropAnchorAndWait(context.Background(), 0, provider.AnchorAuto))
	mc0.Commands <- CmdFocusModeOn
	assert.False(t, mc0.ApplyAnchorAndWait(context.Background(), provider.AnchorAuto))
	wp.focusModeActive.Store(false)

	// 5. resizeWithContext canceled context returns nil without leaking its worker goroutine
	canceledCtx, cancelNow := context.WithCancel(context.Background())
	cancelNow()
	rz := &resizer{resampler: imaging.Lanczos}
	assert.Nil(t, rz.resizeWithContext(canceledCtx, image.NewNRGBA(image.Rect(0, 0, 1200, 1200)), 800, 600))
}

func TestSnapshotHUDMonitors_LockFreeCacheReturnsImmediatelyUnderContendedLocks(t *testing.T) {
	mc, _, _, mockIP, _, cfg, _ := setupTuningTestController(t, 400, 300, 320, 180, DefaultEditionPolicy())
	mockIP.On("CheckCompatibility", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil).Maybe()

	wp := &Plugin{
		cfg:          cfg,
		imgProcessor: mockIP,
		Monitors:     map[int]*MonitorController{0: mc},
	}

	// Seed the atomic HUD cache (same as Activate / SyncMonitors / updateTrayMenuUI)
	var nilWP *Plugin
	nilWP.refreshHUDSnapshotCache()
	wp.refreshHUDSnapshotCache()

	// Verify mc.syncState fires OnHUDStateChanged callback when store metadata updates
	syncedCh := make(chan struct{}, 1)
	mc.OnHUDStateChanged = func() {
		select {
		case syncedCh <- struct{}{}:
		default:
		}
	}
	syncStore := new(MockImageStore)
	syncStore.On("GetByID", "test_tune_img").Return(mc.State.CurrentImage, true).Once()
	mc.Store = syncStore
	mc.syncState()
	select {
	case <-syncedCh:
	case <-time.After(time.Second):
		t.Fatal("expected mc.syncState to invoke OnHUDStateChanged")
	}

	// Artificially hold BOTH mc.mu.Lock() (simulating slow Win32 COM SetWallpaper) AND
	// cfg.mu.Lock() (simulating slow JSON save/flush to disk) simultaneously!
	mc.mu.Lock()
	cfg.mu.Lock()
	defer cfg.mu.Unlock()
	defer mc.mu.Unlock()

	done := make(chan []HUDMonitorSnapshot, 1)
	go func() {
		done <- wp.SnapshotHUDMonitors()
	}()

	select {
	case snaps := <-done:
		require.Len(t, snaps, 1)
		assert.Equal(t, 0, snaps[0].ID)
		// Mutating returned slice must not corrupt the cached backing slice
		snaps[0].Paused = true
		fresh := wp.SnapshotHUDMonitors()
		require.Len(t, fresh, 1)
		assert.False(t, fresh[0].Paused)
	case <-time.After(100 * time.Millisecond):
		t.Fatal("SnapshotHUDMonitors blocked on contended mc.mu / cfg.mu instead of using lock-free atomic cache!")
	}
}

func TestRefreshImagesAndPulse_ImmediatelyRefreshesHUDSnapshotCacheOnSmartFitModeChange(t *testing.T) {
	ResetConfig()
	cfg := GetConfig(NewMockPreferences())
	cfg.SetEditionPolicy(DefaultEditionPolicy())
	cfg.SetSmartFit(true)
	cfg.SetSmartFitMode(SmartFitNormal)

	mockOS := new(MockOS)
	proc := NewSmartImageProcessor(mockOS, cfg, nil)

	// 2200x2200 square painting on a 1920x1080 landscape monitor passes Never-Upscale
	// (2200 >= 1920 && 2200 >= 1080) but exceeds SmartFitNormal crop-loss tolerance (43.8%),
	// so LockFrame is true while SmartFitNormal is active and false once switched to SmartFitOff.
	mc := &MonitorController{
		ID:       0,
		Monitor:  Monitor{ID: 0, Name: "Display 1", Primary: true, Rect: image.Rect(0, 0, 1920, 1080)},
		Commands: make(chan Command, 10),
		State: &MonitorState{
			CurrentID: "sq_painting",
			CurrentImage: provider.Image{
				ID:     "sq_painting",
				Width:  2200,
				Height: 2200,
				ProcessingFlags: map[string]bool{
					"VirtualFramed:1920x1080": true,
				},
			},
		},
	}

	releaseWait := make(chan struct{})
	mockStore := new(MockImageStore)
	mockStore.On("Sync", mock.Anything, mock.Anything, mock.Anything).Return().Once()
	mockStore.On("WaitForImages", mock.Anything).Run(func(_ mock.Arguments) {
		<-releaseWait
	}).Return(context.DeadlineExceeded).Once()

	mockPM := new(MockPluginManager)
	mockPM.On("RebuildTrayMenu").Return().Once()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	wp := &Plugin{
		ctx:                ctx,
		cfg:                cfg,
		os:                 mockOS,
		fm:                 NewFileManager(t.TempDir()),
		store:              mockStore,
		manager:            mockPM,
		imgProcessor:       proc,
		Monitors:           map[int]*MonitorController{0: mc},
		queryContexts:      make(map[string]context.Context),
		queryCancelFuncs:   make(map[string]context.CancelFunc),
		fetchingInProgress: util.NewSafeBool(),
	}

	// Seed lock-free HUD snapshot cache under SmartFitNormal -> LockFrame must be true
	wp.refreshHUDSnapshotCache()
	before := wp.SnapshotHUDMonitors()
	require.Len(t, before, 1)
	assert.True(t, before[0].FrameActive)
	assert.True(t, before[0].LockFrame, "square painting must lock unframing under SmartFitNormal")

	// User switches Smart Fit Mode to Off (or Flexibility) and clicks Apply Changes ->
	// RefreshImagesAndPulse must refresh hudSnapCache immediately after syncStoreWithConfig(),
	// BEFORE WaitForImages / CmdNext completes!
	cfg.SetSmartFitMode(SmartFitOff)
	wp.RefreshImagesAndPulse()

	select {
	case cmd := <-mc.Commands:
		assert.Equal(t, CmdUpdateShuffle, cmd)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for CmdUpdateShuffle from RefreshImagesAndPulse")
	}

	// While WaitForImages is still blocked (no CmdNext yet!), HUD cache must already reflect LockFrame=false
	afterSync := wp.SnapshotHUDMonitors()
	require.Len(t, afterSync, 1)
	assert.True(t, afterSync[0].FrameActive)
	assert.False(t, afterSync[0].LockFrame, "hudSnapCache must reflect updated SmartFitMode immediately after syncStoreWithConfig")

	close(releaseWait)
	select {
	case cmd := <-mc.Commands:
		assert.Equal(t, CmdNext, cmd)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for fallback CmdNext from RefreshImagesAndPulse")
	}
	mockStore.AssertExpectations(t)
	mockPM.AssertExpectations(t)
}

package wallpaper

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"math/rand"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/time/rate"

	"github.com/dixieflatline76/Spice/v3/asset"
	"github.com/dixieflatline76/Spice/v3/config"
	"github.com/dixieflatline76/Spice/v3/pkg/askchilli"
	"github.com/dixieflatline76/Spice/v3/pkg/i18n"
	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/dixieflatline76/Spice/v3/pkg/ui"
	"github.com/dixieflatline76/Spice/v3/pkg/ui/setting"
	"github.com/dixieflatline76/Spice/v3/util"
	"github.com/dixieflatline76/Spice/v3/util/log"
	pigo "github.com/esimov/pigo/core"
)

// OS interface defines the operating system specific operations.
type OS interface {
	GetDesktopDimension() (int, int, error)
	GetMonitors() ([]Monitor, error)
	SetWallpaper(path string, monitorID int) error
	Stat(path string) (os.FileInfo, error)
}

// ImageProcessor interface defines the image processing operations.
type ImageProcessor interface {
	DecodeImage(ctx context.Context, imgBytes []byte, contentType string) (image.Image, string, error)
	EncodeImage(ctx context.Context, img image.Image, contentType string) ([]byte, error)
	FitImage(ctx context.Context, img image.Image, targetWidth, targetHeight int, opts provider.TuningOptions) (image.Image, error)
	CheckCompatibility(imgWidth, imgHeight, targetWidth, targetHeight int) error
}

// Plugin is the main struct for the wallpaper downloader plugin.
type Plugin struct {
	os                  OS
	imgProcessor        ImageProcessor
	cfg                 *Config
	httpClient          *http.Client
	manager             ui.PluginManager
	downloadMutex       sync.RWMutex
	queryPages          map[string]*util.SafeCounter
	downloadedDir       string
	isDownloading       bool
	interrupt           *util.SafeFlag
	imgPulseOp          func()
	fitImageFlag        *util.SafeFlag
	shuffleImageFlag    *util.SafeFlag
	stopNightlyRefresh  chan struct{}
	ticker              *time.Ticker
	ctx                 context.Context
	cancel              context.CancelFunc
	downloadWaitGroup   *sync.WaitGroup
	pauseChangeCallback func(bool)
	providers           map[string]provider.ImageProvider
	favoriter           provider.Favoriter
	actionChan          chan func()
	updateCallback      func()

	// New Components
	store        StoreInterface
	fm           *FileManager
	pipeline     *Pipeline
	jobSubmitter JobSubmitter // Interface for testing

	// Configuration and State
	fetchingInProgress *util.SafeFlag
	gateSuppressed     *util.SafeFlag // Set while ActivityGate holds rotation/downloads in pause
	gate               *ActivityGate  // Decision engine for gaming/battery pausing
	focusModeActive    atomic.Bool    // Set while Focus Mode holds neutral screen across all displays
	tuningBusyCount    atomic.Int32   // Non-zero while a blocking frame/crop reprocess is actively running

	// Session State (Local Navigation)
	lastTriggeredSeenCount   int         // Anti-loop state
	lastTriggeredUsableCount int         // Usable wallpaper count at last untargeted fetch trigger
	dryFetchStreak           int         // Consecutive untargeted triggers where UsableCount failed to grow
	lastTriggerTime          time.Time   // Anti-loop cooldown state
	starvationReset          atomic.Bool // Lock-free backoff reset from CancelFetchContext / onQueryEnabled
	inFlightQueries          sync.Map    // Deduplicates concurrent per-query fetches (queryID -> struct{})
	aiPackWorkers            sync.Map    // Active background museum-pack hydration workers (queryID -> *aiPackWorker)

	// Monitors (Actor Model)
	Monitors              map[int]*MonitorController
	monMu                 sync.RWMutex                            // Protects the Monitors map itself
	shownMu               sync.Mutex                              // Protects shownImages
	shownImages           map[int]string                          // Monitor ID -> image ID currently on screen (cross-monitor de-dup)
	activeTrayMonitorID   atomic.Int64                            // Monitor under the cursor (per-screen tray platforms only)
	lastMissResync        atomic.Int64                            // UnixNano of the last cursor-miss-triggered SyncMonitors
	onMonitorCountChanged atomic.Pointer[func(int)]               // Async notification when connected display count changes
	hudSnapCache          atomic.Pointer[[]HUDMonitorSnapshot]    // Lock-free cached HUD monitor snapshots for instant summon under load
	activeSettingsMgr     atomic.Pointer[setting.SettingsManager] // Live open Preferences SettingsManager for async RefreshUI

	// Internal State
	enrichmentSignal chan int // Signal for lazy enrichment worker

	// Testable UI executor
	runOnUI func(func())

	pendingAddUrl     string
	focusProviderName string // State to focus specific provider settings

	// Context tracking for active queries
	queryContexts    map[string]context.Context
	queryCancelFuncs map[string]context.CancelFunc
	queryCancelMu    sync.Mutex

	// Ask Chilli lazy NLU engine (0 MB idle RAM until first open)
	askChilliMu     sync.Mutex
	askChilliEngine *askchilli.Engine
	askChilliCls    *askchilli.HugotClassifier
	askChilliCache  string // Optional cache root override for hermetic tests

	// Rate limiters & Engine-level circuit breakers for providers
	apiLimiters       sync.Map // string (providerID) -> *rate.Limiter
	processLimiters   sync.Map // string (providerID) -> *rate.Limiter
	cooldownOnce      sync.Once
	providerCooldowns *ProviderCooldownTracker

	// Context tracking for the overarching fetch loop
	globalFetchCtx    context.Context
	globalFetchCancel context.CancelFunc
	globalFetchMu     sync.Mutex

	// Timer Interrupt
	resetTimerCh     chan struct{}
	tickerCancel     context.CancelFunc
	inFlightMu       sync.Mutex               // leaf lock guarding inFlightSlots and recentProbedDims
	inFlightSlots    map[string]*imageJobSlot // per-image-ID serialization
	recentProbedDims map[string]probedDims    // bridges [ProcessImageJob return -> stateManagerLoop store.Add]
	lastWipeEpoch    uint64
}

var (
	wpInstance *Plugin
	wpOnce     sync.Once
)

// getPlugin returns the singleton instance of the wallpaper plugin.
func getPlugin() *Plugin {
	wpOnce.Do(func() {
		currentOS := getOS()

		baseTransport := &http.Transport{
			DialContext: (&net.Dialer{
				Timeout:   HTTPClientDialerTimeout,
				KeepAlive: HTTPClientKeepAlive,
			}).DialContext,
			ResponseHeaderTimeout: HTTPClientResponseHeaderTimeout,
			TLSHandshakeTimeout:   HTTPClientTLSHandshakeTimeout,
		}

		robustClient := &http.Client{
			Timeout: HTTPClientRequestTimeout,
			Transport: &UserAgentTransport{
				RoundTripper: baseTransport,
				UserAgent:    "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36",
			},
		}

		// Initialize pigo
		var pigoInstance *pigo.Pigo
		am := asset.NewManager()
		modelData, err := am.GetModel("facefinder")
		if err != nil {
			log.Printf("Warning: Failed to load face detection model: %v. Face Boost will be disabled.", err)
		} else {
			p := pigo.NewPigo()
			pigoInstance, err = p.Unpack(modelData)
			if err != nil {
				log.Printf("Warning: Failed to unpack face detection model: %v. Face Boost will be disabled.", err)
				pigoInstance = nil
			}
		}

		store := NewImageStore()
		store.SetOS(currentOS)

		wpInstance = &Plugin{
			os: currentOS,
			imgProcessor: NewVirtualFramer(
				NewSmartImageProcessor(
					currentOS,
					nil,
					pigoInstance,
				),
				nil,
			),
			cfg:        nil,
			httpClient: robustClient,

			downloadMutex:    sync.RWMutex{},
			queryPages:       make(map[string]*util.SafeCounter),
			downloadedDir:    "",
			interrupt:        util.NewSafeBoolWithValue(false),
			queryContexts:    make(map[string]context.Context),
			queryCancelFuncs: make(map[string]context.CancelFunc),

			imgPulseOp:         nil,
			fitImageFlag:       util.NewSafeBoolWithValue(false),
			shuffleImageFlag:   util.NewSafeBoolWithValue(false),
			stopNightlyRefresh: make(chan struct{}),
			ticker:             nil,
			downloadWaitGroup:  &sync.WaitGroup{},
			providers:          make(map[string]provider.ImageProvider),
			actionChan:         make(chan func(), 5),
			store:              store,
			fetchingInProgress: util.NewSafeBool(),
			gateSuppressed:     util.NewSafeBoolWithValue(false),
			focusProviderName:  "",
		}

		wpInstance.imgPulseOp = func() { wpInstance.SetNextWallpaper(-1, true) }
	})
	return wpInstance
}

// claimImage atomically records imageID as the image on monitorID. Unless
// force is set, it refuses (returns false, records nothing) when another
// canonicalWallpaperID strips the Favorites collection prefix so that a source
// artwork ("ArtInstituteChicago_64729") and its saved Favorites copy
// ("LocalFolder_favorite_images_ArtInstituteChicago_64729") are recognized as
// the same underlying image for multi-monitor deduplication and back-to-back rotation.
func canonicalWallpaperID(id string) string {
	trimmed := strings.TrimPrefix(id, LocalFolderProviderID+"_"+FavoritesCollection+"_")
	trimmed = strings.TrimPrefix(trimmed, "Favorites_")
	if trimmed == "" {
		return id
	}
	return trimmed
}

// monitor is already showing imageID. An empty imageID clears monitorID's
// record. Used by MonitorController.next to keep monitors that share a
// resolution bucket from showing the same wallpaper.
func (wp *Plugin) claimImage(monitorID int, imageID string, force bool) bool {
	wp.shownMu.Lock()
	defer wp.shownMu.Unlock()
	if imageID == "" {
		delete(wp.shownImages, monitorID)
		return true
	}
	if wp.shownImages == nil {
		wp.shownImages = make(map[int]string)
	}
	if !force {
		canonTarget := canonicalWallpaperID(imageID)
		for id, shown := range wp.shownImages {
			if id != monitorID && canonicalWallpaperID(shown) == canonTarget {
				return false
			}
		}
	}
	wp.shownImages[monitorID] = imageID
	return true
}

// isImageShownOnAnyMonitor reports whether imageID is currently displayed on any connected monitor.
func (wp *Plugin) isImageShownOnAnyMonitor(imageID string) bool {
	if wp == nil || imageID == "" {
		return false
	}
	canonTarget := canonicalWallpaperID(imageID)
	wp.shownMu.Lock()
	defer wp.shownMu.Unlock()
	for _, shown := range wp.shownImages {
		if shown != "" && canonicalWallpaperID(shown) == canonTarget {
			return true
		}
	}
	return false
}

// releaseImage forgets the image recorded for monitorID so other monitors may
// show it again. Called when a monitor's actor is stopped and removed.
func (wp *Plugin) releaseImage(monitorID int) {
	wp.claimImage(monitorID, "", true)
}

// IsGateSuppressed reports whether the Activity Gate is currently inhibiting
// automatic rotation and background fetches.
func (wp *Plugin) IsGateSuppressed() bool {
	return wp.gateSuppressed != nil && wp.gateSuppressed.Value()
}

func dryFetchBackoffDuration(streak int) time.Duration {
	switch {
	case streak <= 0:
		return 1 * time.Minute
	case streak == 1:
		return 5 * time.Minute
	case streak == 2:
		return 15 * time.Minute
	default:
		return 60 * time.Minute
	}
}

// RequestFetch safely triggers a background fetch if conditions are met.
// It accepts an optional providerID to restrict the fetch to a specific source.
func (wp *Plugin) RequestFetch(providerID ...string) {
	wp.downloadMutex.Lock()
	defer wp.downloadMutex.Unlock()

	targetProvider := ""
	if len(providerID) > 0 {
		targetProvider = providerID[0]
	}

	// 0. Activity Gate or Focus Mode suppression (paused for games/presentations/battery/focus mode)
	if (wp.gateSuppressed != nil && wp.gateSuppressed.Value()) || wp.IsFocusModeActive() {
		log.Debugf("Fetch skipped: ActivityGate or Focus Mode suppression active")
		return
	}

	// 1. Basic Debounce (Avoid spamming from UI or multiple monitors)
	// Targeted Responsiveness Fix: Allow Favorites fetch to proceed even during active downloads
	// (Local favorites scan is cheap and avoids "only shows after restart" bugs)
	if targetProvider != "Favorites" {
		if wp.isDownloading || (wp.fetchingInProgress != nil && wp.fetchingInProgress.Value()) {
			return
		}
	}

	seenCount := wp.store.SeenCount()
	usableCount := wp.store.UsableCount()

	// 2. Anti-Loop & Progressive Dry-Source Starvation Backoff (Only if NOT a targeted fetch)
	if targetProvider == "" {
		resetRequested := wp.starvationReset.Swap(false)
		if resetRequested || wp.lastTriggerTime.IsZero() {
			wp.dryFetchStreak = 0
		} else if usableCount > wp.lastTriggeredUsableCount {
			// Previous fetch yielded new usable wallpapers: clear dry streak and apply basic 15s burst debounce
			wp.dryFetchStreak = 0
			if seenCount <= wp.lastTriggeredSeenCount && time.Since(wp.lastTriggerTime) < 15*time.Second {
				log.Debugf("Fetch skipped: Debounce cooldown active (%v remaining).",
					(15*time.Second - time.Since(wp.lastTriggerTime)).Round(time.Second))
				return
			}
		} else {
			// Usable pool failed to grow since last trigger (starving display or dry/incompatible sources):
			// escalate cooldown progressively (1m -> 5m -> 15m -> 60m).
			cooldown := dryFetchBackoffDuration(wp.dryFetchStreak)
			elapsed := time.Since(wp.lastTriggerTime)
			if elapsed < cooldown {
				log.Debugf("Fetch skipped: Dry-source starvation backoff active (%v remaining, streak=%d, usable=%d).",
					(cooldown - elapsed).Round(time.Second), wp.dryFetchStreak, usableCount)
				return
			}
			wp.dryFetchStreak++
		}

		wp.lastTriggeredSeenCount = seenCount
		wp.lastTriggeredUsableCount = usableCount
		wp.lastTriggerTime = time.Now()
	}

	// 3. Trigger
	go wp.FetchNewImages(false, targetProvider)
}

// GetInstance returns the singleton instance of the wallpaper plugin.
func GetInstance() *Plugin {
	return getPlugin()
}

// SetUpdateCallback registers a callback that the nightly scheduler invokes
// to signal that it's time to perform an application update check.
// The callback itself is responsible for checking user preferences and
// making the actual network call.
func (wp *Plugin) SetUpdateCallback(cb func()) {
	wp.updateCallback = cb
}

// LoadPlugin initializes the wallpaper plugin and registers it with the manager.
func LoadPlugin(manager ui.PluginManager) {
	manager.Register(GetInstance())
}

// Init initializes the wallpaper plugin with the given PluginManager.
func (wp *Plugin) Init(manager ui.PluginManager) {
	wp.ctx, wp.cancel = context.WithCancel(context.Background())

	wp.manager = manager
	wp.cfg = GetConfig(manager.GetPreferences())

	wp.resetTimerCh = make(chan struct{}, 1)

	// Update processor config now that we have it
	if vf, ok := wp.imgProcessor.(*VirtualFramer); ok {
		vf.cfg = wp.cfg
		if sip, ok := vf.next.(*SmartImageProcessor); ok {
			sip.config = wp.cfg
		}
	} else if sip, ok := wp.imgProcessor.(*SmartImageProcessor); ok {
		sip.config = wp.cfg
	}

	wp.cfg.SetQueryRemovedCallback(wp.onQueryRemoved)
	wp.cfg.SetQueryDisabledCallback(wp.onQueryDisabled)
	wp.cfg.SetQueryEnabledCallback(wp.onQueryEnabled)
	wp.cfg.SetFavoritesClearedCallback(wp.ResetFavorites)
	wp.cfg.SetAICollectionRemovedCallback(wp.onAICollectionRemoved)

	wp.providers = make(map[string]provider.ImageProvider)
	for _, factory := range GetRegisteredProviders() {
		p := factory(wp.cfg, wp.httpClient)
		wp.providers[p.ID()] = p
		log.Debugf("Registered provider: %s", p.ID())

		if f, ok := p.(provider.Favoriter); ok {
			wp.favoriter = f
			log.Debugf("Detected Favoriter provider: %s", p.Name())
		}
	}

	downloadsPath := filepath.Join(config.GetWorkingDir(), strings.ToLower(pluginName)+"_downloads")
	wp.fm = NewFileManager(downloadsPath)

	cachePath := filepath.Join(downloadsPath, "image_cache_map.json")
	wp.store.SetFileManager(wp.fm, cachePath)
	wp.store.SetAsyncSave(true)
	wp.store.SetDebounceDuration(1 * time.Second)

	wp.store.SetQueryActiveFunc(func(queryID string) bool {
		if queryID == "Favorites" || queryID == FavoritesQueryID {
			return true // Favorites are always considered active
		}
		activeQs := wp.cfg.GetEffectiveActiveQueryIDs(wp.providerTypeMap())
		return activeQs[queryID]
	})
	if imgStore, ok := wp.store.(*ImageStore); ok {
		wp.wireStoreCompatibilityCheck(imgStore)
	}

	wp.loadQueryPages()

	wp.Monitors = make(map[int]*MonitorController)

	wp.enrichmentSignal = make(chan int, 1)

	log.Debugf("Wallpaper Plugin Initialized.")

	go wp.actionWorker()
	go wp.startEnrichmentWorker()
}

func (wp *Plugin) actionWorker() {
	for action := range wp.actionChan {
		action()
	}
}

func (wp *Plugin) ID() string {
	return "Wallpaper"
}

func (wp *Plugin) Name() string {
	return i18n.T("Wallpaper")
}

// ClaimStoreRatingPrompt implements ui.StoreRatingAdvisor, suppressing prompts whenever
// ActivityGate has paused background activity (fullscreen app, game, or battery saver).
func (wp *Plugin) ClaimStoreRatingPrompt(appVersion string, now time.Time) bool {
	if wp == nil || wp.cfg == nil || wp.IsGateSuppressed() {
		return false
	}
	return wp.cfg.ClaimStoreRatingPrompt(appVersion, now)
}

// CompleteStoreRatingPrompt implements ui.StoreRatingAdvisor.
func (wp *Plugin) CompleteStoreRatingPrompt(appVersion string, now time.Time, shownOrDismissed bool) {
	if wp == nil || wp.cfg == nil {
		return
	}
	wp.cfg.CompleteStoreRatingPrompt(appVersion, now, shownOrDismissed)
}

func (wp *Plugin) stopAllWorkers() {
	log.Print("Stopping all workers...")
	wp.interrupt.Set(true)
	wp.downloadMutex.Lock()
	if wp.cancel != nil {
		wp.cancel()
		wp.cancel = nil
	}
	wg := wp.downloadWaitGroup
	wp.downloadMutex.Unlock()

	if wg != nil {
		log.Print("Waiting for running downloads to stop...")
		wg.Wait()
		log.Print("All running downloads stopped.")
	}
}

// defaultPipelineWorkers computes the default background image-processing worker count
// from runtime.NumCPU() (OS logical processors / hardware threads).
// Because disintegration/imaging internally fans out across GOMAXPROCS per image,
// capping workers at min(max(2, numCPU/4), 4) (1 on single-vCPU hosts) prevents
// 8x CPU/GC oversubscription so interactive hotkey/HUD threads stay instant.
func defaultPipelineWorkers(numCPU int) int {
	if numCPU <= 1 {
		return 1
	}
	return min(max(2, numCPU/4), 4)
}

func resolvePipelineWorkers(cfg *Config, numCPU int) int {
	if cfg != nil {
		if cfg.MaxConcurrentProcessors > 0 {
			return cfg.MaxConcurrentProcessors
		}
		if cfg.Preferences != nil {
			if prefMax := cfg.GetMaxConcurrentProcessors(); prefMax > 0 {
				return prefMax
			}
		}
	}
	return defaultPipelineWorkers(numCPU)
}

// Activate starts the wallpaper rotation.
func (wp *Plugin) Activate() {
	if wp.cancel != nil {
		wp.cancel()
	}
	// Create a new context for this activation cycle
	wp.ctx, wp.cancel = context.WithCancel(context.Background())
	pipeline := NewPipeline(wp.ctx, wp.cfg, wp.store.(*ImageStore), wp.ProcessImageJob, wp.getAPILimiter, wp.getProcessLimiter)
	pipeline.SetThrottleCheck(wp.isProviderThrottled)
	// Publish the pipeline/submitter under the same lock used by the fetch goroutines that
	// read wp.jobSubmitter, so the pre-Activate nil guard is race-free.
	wp.downloadMutex.Lock()
	wp.pipeline = pipeline
	wp.jobSubmitter = pipeline
	wp.downloadMutex.Unlock()

	if wp.cfg != nil {
		wp.cfg.EnsureStoreRatingInstallRecorded(time.Now())
	}

	if err := wp.fm.EnsureDirs(); err != nil {
		log.Printf("Warning: Error ensuring directories: %v. Some features may be limited.", err)
	}

	if err := wp.store.LoadCache(); err != nil {
		log.Printf("Failed to load cache: %v", err)
	}

	// Reconcile favorite flags against live data to prevent ghost favorites
	wp.reconcileFavorites()
	wp.reconcileImageTuning()

	// Perform an initial scan to catch and delete any stranded/orphaned files
	// caused by file-locking errors or crashes during the previous session,
	// querying live store membership and preserving any recent/in-flight downloads.
	if wp.fm != nil {
		wp.fm.AsyncCleanupOrphansLive(time.Now().Add(-OrphanInFlightGrace), wp.store.Exists)
	}

	// Initialize Monitors (Actors)
	monitors, err := wp.os.GetMonitors()
	if err != nil {
		log.Printf("Failed to identify monitors: %v. Using default.", err)
		monitors = []Monitor{{ID: 0, Name: "Default", Rect: image.Rect(0, 0, 1920, 1080)}} // Fallback
	}

	wp.monMu.Lock()
	prevMonitorCount := len(wp.Monitors)
	// Stop existing monitors if re-activating
	for _, mc := range wp.Monitors {
		mc.Stop()
	}
	// Rebuild map
	wp.Monitors = make(map[int]*MonitorController)
	wp.shownMu.Lock()
	wp.shownImages = make(map[int]string) // Drop records for monitors that no longer exist
	wp.shownMu.Unlock()
	for _, m := range monitors {
		// Create actor for each monitor
		mc := NewMonitorController(m.ID, m, wp.store, wp.fm, wp.os, wp.cfg, wp.imgProcessor)
		mc.OnWallpaperChanged = func(img provider.Image, monitorID int) {
			go func() {
				if wp.cfg != nil {
					wp.cfg.RecordStoreRatingRotation()
				}
				wp.updateTrayMenuUI(img, monitorID)
			}()
		}
		mc.OnFavoriteRequest = func(img provider.Image) {
			go wp.ToggleFavorite(img) // Defensive: ensure never called under mc.mu
		}
		mc.OnFetchRequest = func() {
			go wp.RequestFetch() // Defensive: ensure never called under mc.mu
		}
		mc.OnNotifyUser = func(title, message string) {
			if wp.manager != nil {
				go wp.manager.NotifyUser(title, message)
			}
		}
		mc.IsGateSuppressed = wp.IsGateSuppressed
		mc.ClaimImage = wp.claimImage
		mc.OnHUDStateChanged = wp.refreshHUDSnapshotCache
		mc.Start()
		wp.Monitors[m.ID] = mc
		log.Printf("Monitor Actor %d started: %s %v", m.ID, m.Name, m.Rect)
	}
	wp.pauseChangeCallback = func(paused bool) {
		wp.monMu.RLock()
		ids := make([]int, 0, len(wp.Monitors))
		for id := range wp.Monitors {
			ids = append(ids, id)
		}
		wp.monMu.RUnlock()

		for _, id := range ids {
			wp.monMu.RLock()
			mc, ok := wp.Monitors[id]
			wp.monMu.RUnlock()
			if ok {
				mc.mu.RLock()
				img := mc.State.CurrentImage
				mc.mu.RUnlock()
				go wp.updateTrayMenuUI(img, id)
			}
		}
	}
	newMonitorCount := len(wp.Monitors)
	wp.refreshHUDSnapshotCacheLocked()
	wp.monMu.Unlock()
	wp.notifyMonitorCountChanged(prevMonitorCount, newMonitorCount)
	wp.focusModeActive.Store(false)
	wp.asyncPrewarmFocusModeWallpapers()

	wp.syncStoreWithConfig()
	wp.store.LoadAvoidSet(wp.cfg.GetAvoidSet())

	workers := resolvePipelineWorkers(wp.cfg, runtime.NumCPU())
	// Start Pipeline
	wp.pipeline.Start(workers)

	// Nightly scheduler now runs unconditionally to handle metadata syncs, updates, etc.
	// Actual image downloading is gated within the scheduler by GetNightlyRefresh().
	go wp.StartNightlyRefresh()

	wp.SetSmartFit(wp.cfg.GetSmartFit())

	if wp.cfg.GetChgImgOnStart() {
		go func() {
			time.Sleep(3 * time.Second)
			wp.RefreshImagesAndPulse()
		}()
	} else {
		// Reset all pages to 1 on clean activation if not pulsing
		wp.downloadMutex.Lock()
		for _, q := range wp.cfg.GetQueries() {
			wp.queryPages[q.ID] = util.NewSafeIntWithValue(1)
		}
		wp.downloadMutex.Unlock()
		// Sync Collections and then fetch
		wp.SyncProviders()
		wp.FetchNewImages(false)
	}
	wp.ChangeWallpaperFrequency(wp.cfg.GetWallpaperChangeFrequency(), false)

	// Start Activity Gate
	wp.gate = NewActivityGate(wp, nil)
	wp.gate.Start()

	// Start monitor watcher
	go wp.startMonitorWatcher()

	// Refresh tray menu to reflect discovered monitors
	log.Debugf("Activate: Requesting Tray Menu Rebuild to include discovered monitors...")
	wp.manager.RebuildTrayMenu()
}

func (wp *Plugin) Deactivate() {
	log.Print("Deactivating wallpaper plugin...")

	// Cancel the fetch context FIRST to abort any in-progress fetch cycle.
	// This must happen before stopAllWorkers() which blocks waiting for
	// downloads, giving the fetch goroutine time to send a spurious notification.
	wp.CancelFetchContext()
	wp.stopAllAIPackWorkers()
	wp.closeAskChilliEngine()

	wp.downloadMutex.Lock()
	if wp.stopNightlyRefresh != nil {
		close(wp.stopNightlyRefresh)
		wp.stopNightlyRefresh = nil
		log.Print("Nightly refresh stop signal sent and channel cleared.")
	}
	if wp.ticker != nil {
		wp.ticker.Stop()
		log.Print("Wallpaper change ticker stopped.")
	}
	if wp.cancel != nil {
		wp.cancel()
		wp.cancel = nil
	}
	wp.interrupt.Set(true)
	wp.downloadMutex.Unlock()

	wp.stopAllWorkers()

	// Stop Pipeline and clear the submitter so any fetch goroutine racing past the
	// context cancellation bails out via the nil guard instead of using a stopped pipeline.
	wp.downloadMutex.Lock()
	pipeline := wp.pipeline
	wp.jobSubmitter = nil
	wp.pipeline = nil
	wp.downloadMutex.Unlock()
	if pipeline != nil {
		pipeline.Stop()
	}
	// Note: CancelFetchContext() already called at top of Deactivate().

	// Stop Activity Gate
	if wp.gate != nil {
		wp.gate.Stop()
		wp.gate = nil
	}

	// Stop Monitors
	wp.setActiveSettingsManager(nil)
	wp.monMu.Lock() // Write lock needed for map modification if we were to delete, but here just stopping
	for _, mc := range wp.Monitors {
		mc.Stop()
	}
	wp.hudSnapCache.Store(nil)
	wp.monMu.Unlock()

	// Safely drain background file operations with bounded timeout
	if wp.fm != nil {
		wp.fm.Close()
	}

	log.Print("Wallpaper plugin deactivated.")
}

// -------------------------------------------------------------------------
//  Command & Control Shims (Legacy Interface -> Monitor Actors)
// -------------------------------------------------------------------------

// SetNextWallpaper advances the wallpaper.
func (wp *Plugin) SetNextWallpaper(monitorID int, forceImmediate bool) {
	log.Debugf("SetNextWallpaper called for monitor %d (Force immediate: %v)", monitorID, forceImmediate)

	if wp.IsFocusModeActive() {
		log.Debugf("SetNextWallpaper skipped: Focus Mode active")
		return
	}

	if forceImmediate {
		wp.resetTimer()
	}

	if !forceImmediate && wp.IsGateSuppressed() {
		log.Debugf("SetNextWallpaper skipped: ActivityGate suppression active")
		return
	}

	if monitorID != -1 {
		wp.dispatch(monitorID, CmdNext)
		return
	}

	// Global Ticker Trigger (-1)
	// Iterate and stagger
	wp.monMu.RLock()
	var ids []int
	for id := range wp.Monitors {
		ids = append(ids, id)
	}
	wp.monMu.RUnlock()

	stagger := wp.cfg.GetStaggerMonitorChanges()
	freq := wp.cfg.GetWallpaperChangeFrequency()
	duration := freq.Duration()

	cmd := CmdNextAuto
	if forceImmediate {
		cmd = CmdNext
	}

	for _, id := range ids {
		if id == 0 {
			// Primary always immediate
			wp.dispatch(id, cmd)
			continue
		}

		if !forceImmediate && stagger && duration > 0 {
			// Random delay 10-30% of interval
			pct := 0.1 + (rand.Float64() * 0.2) //nolint:gosec // Random delay for UI stagger effect, non-cryptographic
			delay := time.Duration(float64(duration) * pct)

			log.Debugf("[Stagger] Scheduling AUTOMATIC monitor %d update in %v", id, delay)

			// Capture ID for closure
			mID := id
			time.AfterFunc(delay, func() {
				log.Debugf("[Stagger] Executing staggered update for monitor %d", mID)
				wp.dispatch(mID, CmdNextAuto)
			})
		} else {
			log.Debugf("[Stagger] Executing IMMEDIATE update for monitor %d (Force: %v, StaggerCfg: %v)", id, forceImmediate, stagger)
			wp.dispatch(id, cmd)
		}
	}
}

// SetPreviousWallpaper goes back.
func (wp *Plugin) SetPreviousWallpaper(monitorID int, forceImmediate bool) {
	log.Debugf("SetPreviousWallpaper called for monitor %d (Force immediate: %v)", monitorID, forceImmediate)

	if wp.IsFocusModeActive() {
		log.Debugf("SetPreviousWallpaper skipped: Focus Mode active")
		return
	}

	if forceImmediate {
		wp.resetTimer()
	}

	wp.dispatch(monitorID, CmdPrev)
}

// DeleteCurrentImage deletes the current image on the specified monitor.
func (wp *Plugin) DeleteCurrentImage(monitorID int) {
	if wp.IsFocusModeActive() {
		return
	}
	log.Debugf("DeleteCurrentImage called for monitor %d", monitorID)
	wp.dispatch(monitorID, CmdDelete)
}

// TogglePauseMonitorAction toggles pause for a specific monitor.
func (wp *Plugin) TogglePauseMonitorAction(monitorID int) {
	if wp.IsPaused() || wp.IsFocusModeActive() {
		return
	}

	// If the Activity Gate is currently engaged, clicking Resume Play in the
	// tray releases the gate and starts the grace period.
	if wp.gate != nil && wp.gate.IsEngaged() {
		wp.gate.NotifyUserUnpaused()
		if monitorID == -1 {
			allManuallyPaused := true
			wp.monMu.RLock()
			if len(wp.Monitors) == 0 {
				allManuallyPaused = false
			}
			for _, mc := range wp.Monitors {
				mc.mu.RLock()
				paused := mc.State.Paused
				mc.mu.RUnlock()
				if !paused {
					allManuallyPaused = false
					break
				}
			}
			wp.monMu.RUnlock()
			if !allManuallyPaused {
				return
			}
		} else if !wp.IsMonitorPaused(monitorID) {
			return
		}
	}

	// Case 1: Global Toggle (sync all displays: if any display is playing -> pause all; if all are paused -> resume all)
	if monitorID == -1 {
		wp.monMu.RLock()
		targetPaused := true
		if len(wp.Monitors) > 0 {
			anyPlaying := false
			for _, mc := range wp.Monitors {
				mc.mu.RLock()
				playing := !mc.State.Paused
				mc.mu.RUnlock()
				if playing {
					anyPlaying = true
					break
				}
			}
			targetPaused = anyPlaying
		}
		wp.monMu.RUnlock()

		cmd := CmdPauseOff
		if targetPaused {
			cmd = CmdPauseOn
		}
		wp.dispatch(-1, cmd)

		msg := i18n.T("All Monitors: Resuming Play")
		if targetPaused {
			msg = i18n.T("All Monitors: Pausing Play")
		}
		wp.manager.NotifyUser(i18n.T("Wallpaper Rotation"), msg)
		return
	}

	// Case 2: Targeted Toggle
	willBePaused := !wp.IsMonitorPaused(monitorID)
	wp.dispatch(monitorID, CmdPause)

	msg := i18n.Tf("Display {{.ID}}: Resuming Play", map[string]any{"ID": monitorID + 1})
	if willBePaused {
		msg = i18n.Tf("Display {{.ID}}: Pausing Play", map[string]any{"ID": monitorID + 1})
	}
	wp.manager.NotifyUser(i18n.T("Wallpaper Rotation"), msg)
}

// IsMonitorPaused returns the current pause state of a specific monitor.
func (wp *Plugin) IsMonitorPaused(monitorID int) bool {
	wp.monMu.RLock()
	mc, ok := wp.Monitors[monitorID]
	if !ok {
		wp.monMu.RUnlock()
		return false
	}
	mc.mu.RLock()
	paused := mc.State.Paused
	mc.mu.RUnlock()
	wp.monMu.RUnlock()
	return paused
}

// GetShortcutsDisabled returns whether hotkeys are disabled.
func (wp *Plugin) GetShortcutsDisabled() bool {
	return wp.cfg.GetShortcutsDisabled()
}

// SetShortcutsDisabled sets the hotkey disabled preference.
func (wp *Plugin) SetShortcutsDisabled(disabled bool) {
	wp.cfg.SetShortcutsDisabled(disabled)
}

// GetTargetedShortcutsDisabled returns whether targeted hotkeys are disabled.
func (wp *Plugin) GetTargetedShortcutsDisabled() bool {
	return wp.cfg.GetTargetedShortcutsDisabled()
}

// SetTargetedShortcutsDisabled sets the targeted hotkey disabled preference.
func (wp *Plugin) SetTargetedShortcutsDisabled(disabled bool) {
	wp.cfg.SetTargetedShortcutsDisabled(disabled)
}

func (wp *Plugin) IsPowerHUDEnabled() bool         { return wp.cfg.IsPowerHUDEnabled() }
func (wp *Plugin) SetPowerHUDEnabled(enabled bool) { wp.cfg.SetPowerHUDEnabled(enabled) }
func (wp *Plugin) IsQuickBarShortcutEnabled() bool {
	if wp == nil {
		return true
	}
	return wp.cfg.IsQuickBarShortcutEnabled()
}
func (wp *Plugin) SetQuickBarShortcutEnabled(enabled bool) {
	if wp == nil {
		return
	}
	wp.cfg.SetQuickBarShortcutEnabled(enabled)
}
func (wp *Plugin) GetPowerHUDTimeoutSeconds() float64    { return wp.cfg.GetPowerHUDTimeoutSeconds() }
func (wp *Plugin) SetPowerHUDTimeoutSeconds(sec float64) { wp.cfg.SetPowerHUDTimeoutSeconds(sec) }
func (wp *Plugin) GetQuickBarStyleMode() QuickBarStyleMode {
	if wp == nil {
		return QuickBarStyleAuto
	}
	return wp.cfg.GetQuickBarStyleMode()
}
func (wp *Plugin) SetQuickBarStyleMode(mode QuickBarStyleMode) {
	if wp == nil {
		return
	}
	wp.cfg.SetQuickBarStyleMode(mode)
}
func (wp *Plugin) ShouldShowQuickBarLabels() bool {
	if wp == nil {
		return true
	}
	return wp.cfg.ShouldShowQuickBarLabels()
}
func (wp *Plugin) RecordQuickBarAction() {
	if wp == nil {
		return
	}
	wp.cfg.RecordQuickBarAction()
}
func (wp *Plugin) QuickBarLabels() (zones [4]string, allHint string, spaceLabel string) {
	return [4]string{
			i18n.T("SCREENS"),
			i18n.T("CROP"),
			i18n.T("CYCLE / RATE"),
			i18n.T("MODES"),
		},
		i18n.T("Press Tab or 1–2 for crop & frame"),
		i18n.T("Space")
}
func (wp *Plugin) GetStage2TriggerPreset() string       { return wp.cfg.GetStage2TriggerPreset() }
func (wp *Plugin) SetStage2TriggerPreset(preset string) { wp.cfg.SetStage2TriggerPreset(preset) }
func (wp *Plugin) IsTier1ActionEnabled(id string) bool  { return wp.cfg.IsTier1ActionEnabled(id) }
func (wp *Plugin) SetTier1ActionEnabled(id string, enabled bool) {
	wp.cfg.SetTier1ActionEnabled(id, enabled)
}
func (wp *Plugin) GetTier1DisabledActions() []string { return wp.cfg.GetTier1DisabledActions() }

// GetMonitorCount returns the number of currently active display controllers.
func (wp *Plugin) GetMonitorCount() int {
	if wp == nil {
		return 0
	}
	wp.monMu.RLock()
	n := len(wp.Monitors)
	wp.monMu.RUnlock()
	return n
}

// SetOnMonitorCountChanged registers an optional callback invoked asynchronously when Activate or
// SyncMonitors detects a change in connected display count (e.g., 0 -> 1, 1 -> 2, or 2 -> 1).
func (wp *Plugin) SetOnMonitorCountChanged(fn func(int)) {
	if wp == nil {
		return
	}
	if fn == nil {
		wp.onMonitorCountChanged.Store(nil)
		return
	}
	f := fn
	wp.onMonitorCountChanged.Store(&f)
}

func (wp *Plugin) notifyMonitorCountChanged(prevCount, newCount int) {
	if wp == nil || newCount == prevCount {
		return
	}
	if cb := wp.onMonitorCountChanged.Load(); cb != nil && *cb != nil {
		fn := *cb
		go fn(newCount)
	}
}

// OnPreferencesClosed implements ui.PreferencesCloseListener, releasing any closed Preferences SettingsManager reference.
func (wp *Plugin) OnPreferencesClosed() {
	wp.setActiveSettingsManager(nil)
}

func (wp *Plugin) setActiveSettingsManager(sm setting.SettingsManager) {
	if wp == nil {
		return
	}
	if sm == nil {
		wp.activeSettingsMgr.Store(nil)
		return
	}
	s := sm
	wp.activeSettingsMgr.Store(&s)
}

func (wp *Plugin) refreshActivePrefsUI() {
	if wp == nil {
		return
	}
	if p := wp.activeSettingsMgr.Load(); p != nil && *p != nil {
		(*p).RefreshUI()
	}
}

// resetTimer asynchronously triggers a ticker reset if a background loop is running.
func (wp *Plugin) resetTimer() {
	if wp.resetTimerCh != nil {
		select {
		case wp.resetTimerCh <- struct{}{}:
		default:
		}
	}
}

func (wp *Plugin) ChangeWallpaperFrequency(newFreq Frequency, silent bool) {
	if wp.ticker != nil && wp.cfg.GetWallpaperChangeFrequency() == newFreq {
		// Frequency hasn't changed, do not reset the ticker!
		// This prevents SyncMonitors from indefinitely delaying rotations.
		return
	}

	wp.cfg.SetWallpaperChangeFrequency(newFreq)

	wp.downloadMutex.Lock()
	defer wp.downloadMutex.Unlock()

	if wp.ticker != nil {
		wp.ticker.Stop()
	}
	if wp.tickerCancel != nil {
		wp.tickerCancel()
	}

	if newFreq != FrequencyNever {
		// Notify monitors? Generally they just react to Next commands.
		// The Plugin drives the frequency via Ticker -> SetNextWallpaper.
		duration := newFreq.Duration()
		if duration > 0 {
			wp.ticker = time.NewTicker(duration)

			var loopCtx context.Context
			if wp.ctx != nil {
				loopCtx, wp.tickerCancel = context.WithCancel(wp.ctx)
			} else {
				loopCtx, wp.tickerCancel = context.WithCancel(context.Background())
			}

			// Start ticker loop
			go func() {
				// We need to capture the current ticker to stop correctly
				currentTicker := wp.ticker
				for {
					select {
					case <-currentTicker.C:
						if wp.ticker != currentTicker {
							return
						}
						wp.SetNextWallpaper(-1, false)
					case <-wp.resetTimerCh:
						if wp.ticker != currentTicker {
							return
						}
						// Drain any concurrently delivered tick to avoid immediate double-fire
						select {
						case <-currentTicker.C:
						default:
						}
						currentTicker.Reset(duration)
					case <-loopCtx.Done():
						return
					}
				}
			}()
		}
	}

	if !silent {
		msg := fmt.Sprintf("%d %s", int(newFreq), i18n.T("Minutes"))
		if newFreq == FrequencyNever {
			msg = i18n.T("Never (Paused)")
		}
		wp.manager.NotifyUser(i18n.T("Wallpaper Change Frequency"), msg)
	}

	if wp.manager != nil {
		wp.manager.RebuildTrayMenu()
	}
}

func (wp *Plugin) GetOS() OS {
	return wp.os
}

// TriggerFavorite adds/removes the current image of a specific monitor from favorites.
func (wp *Plugin) TriggerFavorite(monitorID int) {
	if wp.IsFocusModeActive() {
		return
	}
	log.Debugf("TriggerFavorite called for monitor %d", monitorID)
	wp.dispatch(monitorID, CmdFavorite)
}

// TriggerShuffle forces a reshuffle of the wallpaper rotation deck for the target monitor(s).
// Pass -1 to reshuffle all monitors simultaneously.
func (wp *Plugin) TriggerShuffle(monitorID int) {
	if wp.IsFocusModeActive() {
		return
	}
	log.Debugf("TriggerShuffle called for monitor %d", monitorID)
	wp.dispatch(monitorID, CmdUpdateShuffle)
}

// SetTuningOptions dispatches tuning options to the target monitor controller.
func (wp *Plugin) SetTuningOptions(monitorID int, opts provider.TuningOptions) {
	log.Debugf("SetTuningOptions called for monitor %d, tuning %v", monitorID, opts)
	wp.monMu.RLock()
	mc, ok := wp.Monitors[monitorID]
	wp.monMu.RUnlock()
	if ok {
		mc.TuningChan <- opts
	}
}

// IsTuningBusy reports whether any blocking frame/crop tuning reprocess is currently active.
func (wp *Plugin) IsTuningBusy() bool {
	return wp != nil && wp.tuningBusyCount.Load() > 0
}

// ProcessingStatusText returns the localized status message displayed on the Hover Card while processing.
func (wp *Plugin) ProcessingStatusText() string {
	return i18n.T("Processing, please wait...")
}

// ApplyTuningOptionsAndWait dispatches tuning options to monitorID and waits for the actor
// to finish processing (including early error/skip paths) without mutating callbacks.
func (wp *Plugin) ApplyTuningOptionsAndWait(ctx context.Context, monitorID int, opts provider.TuningOptions) bool {
	log.Debugf("ApplyTuningOptionsAndWait called for monitor %d, tuning %v", monitorID, opts)
	if wp == nil {
		return false
	}
	wp.monMu.RLock()
	mc, ok := wp.Monitors[monitorID]
	wp.monMu.RUnlock()
	if !ok {
		return false
	}
	wp.tuningBusyCount.Add(1)
	defer wp.tuningBusyCount.Add(-1)
	applied := mc.ApplyTuningAndWait(ctx, opts)
	if wp.hudSnapCache.Load() != nil {
		wp.refreshHUDSnapshotCache()
	}
	return applied
}

// SetCropAnchor dispatches a crop-anchor command to monitorID (or -1 for all displays)
// through the serialized MonitorController command channel.
func (wp *Plugin) SetCropAnchor(monitorID int, anchor provider.CropAnchor) {
	if wp == nil || wp.IsFocusModeActive() {
		return
	}
	if anchor < provider.AnchorAuto || anchor > provider.AnchorBottomRight {
		return
	}
	wp.dispatch(monitorID, Command(anchor))
}

func withDefaultTuningTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		return context.WithTimeout(ctx, tuningApplyTimeout)
	}
	return ctx, func() {}
}

// SetCropAnchorAndWait applies a crop anchor to monitorID (or -1 for all displays)
// and blocks until every targeted monitor actor completes reprocessing.
func (wp *Plugin) SetCropAnchorAndWait(ctx context.Context, monitorID int, anchor provider.CropAnchor) bool {
	if wp == nil || wp.IsFocusModeActive() {
		return false
	}
	if anchor < provider.AnchorAuto || anchor > provider.AnchorBottomRight {
		return false
	}
	ctx, cancel := withDefaultTuningTimeout(ctx)
	defer cancel()

	wp.tuningBusyCount.Add(1)
	defer wp.tuningBusyCount.Add(-1)

	if monitorID >= 0 {
		wp.monMu.RLock()
		mc, ok := wp.Monitors[monitorID]
		wp.monMu.RUnlock()
		if !ok || mc == nil {
			return false
		}
		applied := mc.ApplyAnchorAndWait(ctx, anchor)
		if wp.hudSnapCache.Load() != nil {
			wp.refreshHUDSnapshotCache()
		}
		return applied
	}

	controllers := wp.sortedMonitorControllers()
	if len(controllers) == 0 {
		return false
	}
	var anyApplied atomic.Bool
	var wg sync.WaitGroup
	for _, mc := range controllers {
		wg.Add(1)
		go func(ctrl *MonitorController) {
			defer wg.Done()
			if ctrl.ApplyAnchorAndWait(ctx, anchor) {
				anyApplied.Store(true)
			}
		}(mc)
	}
	wg.Wait()
	if wp.hudSnapCache.Load() != nil {
		wp.refreshHUDSnapshotCache()
	}
	return anyApplied.Load()
}

func (wp *Plugin) sortedMonitorControllers() []*MonitorController {
	wp.monMu.RLock()
	controllers := make([]*MonitorController, 0, len(wp.Monitors))
	for _, mc := range wp.Monitors {
		if mc != nil {
			controllers = append(controllers, mc)
		}
	}
	wp.monMu.RUnlock()

	sort.Slice(controllers, func(i, j int) bool {
		return controllers[i].ID < controllers[j].ID
	})
	return controllers
}

func (wp *Plugin) resolveAllDisplaysFrameModeAndNotify() ([]*MonitorController, int) {
	controllers := wp.sortedMonitorControllers()
	type monFrameSnap struct {
		id         int
		imgW, imgH int
		monW, monH int
		framed     bool
	}
	snaps := make([]monFrameSnap, 0, len(controllers))
	anyUnframed := false
	for _, mc := range controllers {
		// Extract strictly scalar values and map lookups BEFORE releasing mc.mu.RLock()
		// (provider.Image contains reference maps mutated in place by reprocessWithTuning).
		mc.mu.RLock()
		imgID := mc.State.CurrentImage.ID
		imgW, imgH := mc.State.CurrentImage.Width, mc.State.CurrentImage.Height
		monW, monH := mc.Monitor.Rect.Dx(), mc.Monitor.Rect.Dy()
		var opts provider.TuningOptions
		var autoFramed bool
		if imgID != "" && monW > 0 && monH > 0 {
			resKey := fmt.Sprintf("%dx%d", monW, monH)
			opts = mc.State.CurrentImage.GetTuning(resKey)
			autoFramed = mc.State.CurrentImage.ProcessingFlags["VirtualFramed:"+resKey]
		}
		mc.mu.RUnlock()

		if imgID == "" || monW <= 0 || monH <= 0 {
			continue
		}
		framed := opts.FrameOverride == provider.FrameOverrideForceOn ||
			(opts.FrameOverride == provider.FrameOverrideInherit && autoFramed)
		if !framed {
			anyUnframed = true
		}
		snaps = append(snaps, monFrameSnap{
			id: mc.ID, imgW: imgW, imgH: imgH, monW: monW, monH: monH, framed: framed,
		})
	}

	if len(snaps) == 0 || anyUnframed {
		return controllers, 1
	}

	// Turning OFF across all displays: emit at most ONE combined refusal notification for locked monitors.
	if wp.imgProcessor != nil && wp.manager != nil {
		var lockedLabels []string
		for _, s := range snaps {
			if wp.imgProcessor.CheckCompatibility(s.imgW, s.imgH, s.monW, s.monH) != nil {
				lockedLabels = append(lockedLabels, fmt.Sprintf("%d", s.id+1))
			}
		}
		if len(lockedLabels) > 0 {
			wp.manager.NotifyUser(
				i18n.T("Virtual Museum Frame"),
				i18n.Tf("Display {{.ID}}: Frame Required (Aspect Ratio)", map[string]any{"ID": strings.Join(lockedLabels, ", ")}),
			)
		}
	}
	return controllers, -1
}

// DispatchToggleVirtualFrame dispatches a serialized frame command to monitorID
// (or -1 to converge all displays uniformly: ON if any display is unframed, OFF if all are framed)
// so rapid crop+frame toggles never race across channels.
func (wp *Plugin) DispatchToggleVirtualFrame(monitorID int) {
	if wp == nil || !wp.IsFrameToggleShortcutAllowed() || wp.IsFocusModeActive() {
		return
	}
	if wp.cfg != nil && wp.cfg.GetSmartFitMode() == SmartFitOff {
		if wp.manager != nil {
			wp.manager.NotifyUser(i18n.T("Virtual Museum Frame"), i18n.T("Enable Smart Fit to use Virtual Framing"))
		}
		return
	}
	if monitorID == -1 {
		_, mode := wp.resolveAllDisplaysFrameModeAndNotify()
		if mode > 0 {
			wp.dispatch(-1, CmdFrameOn)
		} else {
			wp.dispatch(-1, CmdFrameOff)
		}
		return
	}
	wp.dispatch(monitorID, CmdToggleFrame)
}

// ToggleVirtualFrameAndWait toggles Virtual Frame on monitorID (or -1 for uniform All Displays
// convergence) and blocks until every targeted monitor actor completes reprocessing.
func (wp *Plugin) ToggleVirtualFrameAndWait(ctx context.Context, monitorID int) bool {
	if wp == nil || !wp.IsFrameToggleShortcutAllowed() || wp.IsFocusModeActive() {
		return false
	}
	if wp.cfg != nil && wp.cfg.GetSmartFitMode() == SmartFitOff {
		if wp.manager != nil {
			wp.manager.NotifyUser(i18n.T("Virtual Museum Frame"), i18n.T("Enable Smart Fit to use Virtual Framing"))
		}
		return false
	}
	ctx, cancel := withDefaultTuningTimeout(ctx)
	defer cancel()

	wp.tuningBusyCount.Add(1)
	defer wp.tuningBusyCount.Add(-1)

	if monitorID >= 0 {
		wp.monMu.RLock()
		mc, ok := wp.Monitors[monitorID]
		wp.monMu.RUnlock()
		if !ok || mc == nil {
			return false
		}
		applied := mc.ApplyFrameModeAndWait(ctx, 0)
		if wp.hudSnapCache.Load() != nil {
			wp.refreshHUDSnapshotCache()
		}
		return applied
	}

	controllers, mode := wp.resolveAllDisplaysFrameModeAndNotify()
	if len(controllers) == 0 {
		return false
	}
	var anyApplied atomic.Bool
	var wg sync.WaitGroup
	for _, mc := range controllers {
		wg.Add(1)
		go func(ctrl *MonitorController) {
			defer wg.Done()
			if ctrl.ApplyFrameModeAndWait(ctx, mode) {
				anyApplied.Store(true)
			}
		}(mc)
	}
	wg.Wait()
	if wp.hudSnapCache.Load() != nil {
		wp.refreshHUDSnapshotCache()
	}
	return anyApplied.Load()
}

// EvictTuningCaches dispatches CmdEvictTuningCache to all monitors so decoded master buffers
// are released immediately when the quick bar closes.
func (wp *Plugin) EvictTuningCaches() {
	if wp != nil {
		wp.dispatch(-1, CmdEvictTuningCache)
	}
}

// HUDMonitorSnapshot is a lock-free snapshot of one monitor's state for the Power Shortcuts HUD.
type HUDMonitorSnapshot struct {
	ID           int
	Name         string
	Primary      bool
	Bounds       image.Rectangle
	ImageID      string
	Paused       bool
	Favorited    bool
	ActiveAnchor provider.CropAnchor
	FrameActive  bool
	LockFrame    bool
}

// SnapshotHUDMonitors returns all connected monitors sorted by ID.
// When the lock-free hudSnapCache has been seeded (by Activate / SyncMonitors / state updates),
// it returns a defensive copy with zero mutex acquisitions so hotkey summoning never stalls behind
// OS wallpaper COM IPC or config disk saves.
func (wp *Plugin) SnapshotHUDMonitors() []HUDMonitorSnapshot {
	if wp == nil {
		return nil
	}
	if cached := wp.hudSnapCache.Load(); cached != nil {
		out := make([]HUDMonitorSnapshot, len(*cached))
		copy(out, *cached)
		return out
	}
	return wp.buildHUDMonitorsSnapshot()
}

func (wp *Plugin) refreshHUDSnapshotCache() {
	if wp == nil {
		return
	}
	snaps := wp.buildHUDMonitorsSnapshot()
	wp.hudSnapCache.Store(&snaps)
}

// refreshHUDSnapshotCacheLocked snapshots wp.Monitors while the caller already holds wp.monMu.
func (wp *Plugin) refreshHUDSnapshotCacheLocked() {
	controllers := make([]*MonitorController, 0, len(wp.Monitors))
	for _, mc := range wp.Monitors {
		if mc != nil {
			controllers = append(controllers, mc)
		}
	}
	snaps := wp.buildHUDMonitorsFromControllers(controllers)
	wp.hudSnapCache.Store(&snaps)
}

func (wp *Plugin) buildHUDMonitorsSnapshot() []HUDMonitorSnapshot {
	wp.monMu.RLock()
	controllers := make([]*MonitorController, 0, len(wp.Monitors))
	for _, mc := range wp.Monitors {
		if mc != nil {
			controllers = append(controllers, mc)
		}
	}
	wp.monMu.RUnlock()
	return wp.buildHUDMonitorsFromControllers(controllers)
}

func (wp *Plugin) buildHUDMonitorsFromControllers(controllers []*MonitorController) []HUDMonitorSnapshot {
	sort.Slice(controllers, func(i, j int) bool {
		return controllers[i].ID < controllers[j].ID
	})

	snaps := make([]HUDMonitorSnapshot, 0, len(controllers))
	for _, mc := range controllers {
		mc.mu.RLock()
		mon := mc.Monitor
		paused := mc.State.Paused
		imgID := mc.State.CurrentImage.ID
		imgW, imgH := mc.State.CurrentImage.Width, mc.State.CurrentImage.Height
		favorited := mc.State.CurrentImage.IsFavorited
		monW, monH := mon.Rect.Dx(), mon.Rect.Dy()
		resKey := fmt.Sprintf("%dx%d", monW, monH)
		opts := mc.State.CurrentImage.GetTuning(resKey)
		autoFramed := mc.State.CurrentImage.ProcessingFlags["VirtualFramed:"+resKey]
		mc.mu.RUnlock()

		frameActive := opts.FrameOverride == provider.FrameOverrideForceOn ||
			(opts.FrameOverride == provider.FrameOverrideInherit && autoFramed)
		lockFrame := false
		if frameActive && wp.imgProcessor != nil && imgID != "" && monW > 0 && monH > 0 {
			if err := wp.imgProcessor.CheckCompatibility(imgW, imgH, monW, monH); err != nil {
				lockFrame = true
			}
		}

		bounds := mon.Bounds
		if bounds.Empty() {
			bounds = mon.Rect
		}
		snaps = append(snaps, HUDMonitorSnapshot{
			ID:           mc.ID,
			Name:         mon.Name,
			Primary:      mon.Primary,
			Bounds:       bounds,
			ImageID:      imgID,
			Paused:       paused,
			Favorited:    favorited,
			ActiveAnchor: opts.Anchor,
			FrameActive:  frameActive,
			LockFrame:    lockFrame,
		})
	}
	return snaps
}

func (wp *Plugin) TriggerOpenSettings() {
	if wp.manager != nil {
		wp.manager.OpenPreferences("Wallpaper")
	}
}

func (wp *Plugin) ViewCurrentImageOnWeb(monitorID int) {
	var viewURL string
	wp.monMu.RLock()
	if mc, ok := wp.Monitors[monitorID]; ok {
		mc.mu.RLock()
		viewURL = mc.State.CurrentImage.ViewURL
		mc.mu.RUnlock()
	}
	wp.monMu.RUnlock()

	if viewURL != "" {
		if u, err := url.Parse(viewURL); err == nil && wp.manager != nil {
			_ = wp.manager.OpenURL(u)
		}
	}
}

func (wp *Plugin) ToggleFavorite(img provider.Image) {
	if img.ID == "" {
		return
	}

	if wp.favoriter == nil {
		return
	}

	// Toggle logic: Provider=Favorites images are favorites by definition
	if img.IsFavorited || img.Provider == "Favorites" {
		// Remove
		if err := wp.favoriter.RemoveFavorite(img); err != nil {
			log.Printf("Failed to remove favorite: %v", err)
			return
		}
		img.IsFavorited = false

		if img.Provider == "Favorites" {
			log.Printf("ToggleFavorite: Deep deleting unfavorited local favorite %s", img.ID)
			wp.store.Remove(img.ID)
			if baseID := canonicalWallpaperID(img.ID); baseID != img.ID {
				wp.store.SetFavorited(baseID, false)
			}

			// Auto-Advance: If this image is currently active on any monitor, pulse forward.
			// DEADLOCK FIX: dispatched via `go` from toggleFavorite(), so mc.mu.RLock()
			// is safe here — we're in a separate goroutine, not the MC's goroutine.
			wp.monMu.RLock()
			for id, mc := range wp.Monitors {
				mc.mu.RLock()
				currentID := mc.State.CurrentID
				mc.mu.RUnlock()
				if currentID == img.ID {
					log.Printf("ToggleFavorite: Auto-advancing monitor %d after deep delete", id)
					go wp.SetNextWallpaper(id, true)
				}
			}
			wp.monMu.RUnlock()
		} else {
			wp.store.SetFavorited(img.ID, false)
		}
		wp.manager.NotifyUser(i18n.T("Favorites"), i18n.T("Removed from favorites."))
	} else {
		// Add
		if err := wp.favoriter.AddFavorite(img); err != nil {
			log.Printf("Failed to add favorite: %v", err)
			return
		}
		img.IsFavorited = true
		wp.store.SetFavorited(img.ID, true)
		if wp.cfg != nil {
			wp.cfg.RecordStoreRatingFavorite()
		}

		// Responsiveness Fix: Reset Favorites page counter so the new file is detected immediately
		wp.downloadMutex.Lock()
		if _, ok := wp.queryPages[FavoritesQueryID]; ok {
			wp.queryPages[FavoritesQueryID].Set(1)
		}
		wp.downloadMutex.Unlock()

		wp.manager.NotifyUser(i18n.T("Favorites"), i18n.T("Added to favorites."))
		// Targeted Responsiveness Fix: Only trigger fetch for Favorites provider.
		go wp.RequestFetch("Favorites")
	}

	// Update UI for all monitors that might have this image
	// DEADLOCK FIX: Collect IDs under lock, then update UI outside the lock.
	// updateTrayMenuUI dispatches menu refresh asynchronously to avoid deadlocks.
	var syncIDs []int
	wp.monMu.RLock()
	for id, mc := range wp.Monitors {
		mc.mu.RLock()
		currentID := mc.State.CurrentID
		mc.mu.RUnlock()
		if currentID == img.ID {
			syncIDs = append(syncIDs, id)
		}
	}
	wp.monMu.RUnlock()

	for _, id := range syncIDs {
		go wp.updateTrayMenuUI(img, id)
	}

	// Dispatch sync command outside of lock to avoid reentrancy issues
	for _, id := range syncIDs {
		wp.dispatch(id, CmdSyncState)
	}
}

// reconcileFavorites validates all IsFavorited flags in the image cache against the
// live favorites provider. This prevents "ghost favorites" where the tray menu shows
// an image as favorited even though its file was deleted from the favorites folder.
//
// NOTE: Provider=Favorites images are skipped because their store IDs
// (LocalFolder_favorite_images_*) don't match the favMap keys (bare IDs
// like Wikimedia_14921563). Their lifecycle is managed by Sync via activeQueryIDs.
func (wp *Plugin) reconcileFavorites() {
	if wp.favoriter == nil {
		return
	}
	corrected := 0
	for _, img := range wp.store.List() {
		// Skip Favorites-provider images — favMap uses a different ID namespace
		// and can never validate them. These are favorites by definition.
		if img.Provider == "Favorites" {
			continue
		}

		actual := wp.favoriter.IsFavorited(img)
		if img.IsFavorited == actual {
			continue
		}

		// Non-Favorites image with stale IsFavorited flag — correct it.
		log.Debugf("[Reconcile] %s: IsFavorited %v→%v", img.ID, img.IsFavorited, actual)
		wp.store.SetFavorited(img.ID, actual)
		corrected++
	}
	if corrected > 0 {
		log.Debugf("[Reconcile] Fixed %d stale favorite flags", corrected)
	}
}

// reconcileImageTuning seeds existing store tuning into durable Config.ImageTuning
// and synchronizes canonical source/Favorites siblings so framing or cropping one
// never leaves the other displaying a stale unframed derivative.
func (wp *Plugin) reconcileImageTuning() {
	if wp == nil || wp.store == nil || wp.cfg == nil {
		return
	}
	images := wp.store.List()
	harvested := make(map[string]map[string]provider.TuningOptions)
	for _, img := range images {
		if len(img.Tuning) == 0 {
			continue
		}
		canonID := canonicalWallpaperID(img.ID)
		if canonID == "" {
			continue
		}
		for resKey, opts := range img.Tuning {
			if isDefaultTuningOptions(opts) {
				continue
			}
			if harvested[canonID] == nil {
				harvested[canonID] = make(map[string]provider.TuningOptions)
			}
			harvested[canonID][resKey] = normalizeTuningOptions(opts)
		}
	}

	merged := wp.cfg.SeedImageTunings(harvested)
	if len(merged) == 0 {
		return
	}

	var staleIDs []string
	for _, img := range images {
		canonID := canonicalWallpaperID(img.ID)
		canonResMap, ok := merged[canonID]
		if !ok || len(canonResMap) == 0 {
			continue
		}
		needsInvalidate := false
		for resKey, wantOpts := range canonResMap {
			curOpts := normalizeTuningOptions(img.GetTuning(resKey))
			if curOpts != wantOpts {
				wp.store.SetTuningOptions(img.ID, resKey, wantOpts)
				if img.DerivativePaths[resKey] != "" {
					needsInvalidate = true
				}
				continue
			}
			if img.DerivativePaths[resKey] != "" {
				isFramed := img.ProcessingFlags["VirtualFramed:"+resKey]
				if (wantOpts.FrameOverride == provider.FrameOverrideForceOn && !isFramed) ||
					(wantOpts.FrameOverride == provider.FrameOverrideForceOff && isFramed) {
					needsInvalidate = true
				}
			}
		}
		if needsInvalidate {
			wp.store.ClearDerivatives(img.ID)
			staleIDs = append(staleIDs, img.ID)
		}
	}
	if len(staleIDs) > 0 && wp.fm != nil {
		_ = wp.fm.DeleteDerivativesBatch(staleIDs)
	}
}

func (wp *Plugin) SetSmartFit(enabled bool) {
	wp.fitImageFlag.Set(enabled)
}

func (wp *Plugin) SetStaggerMonitorChanges(enable bool) {
	wp.cfg.SetStaggerMonitorChanges(enable)
}

func (wp *Plugin) StopNightlyRefresh() {
	wp.downloadMutex.Lock()
	defer wp.downloadMutex.Unlock()
	if wp.stopNightlyRefresh != nil {
		close(wp.stopNightlyRefresh)
		wp.stopNightlyRefresh = nil
	}
}

func (wp *Plugin) ClearCache() {
	log.Println("Plugin: Clearing entire wallpaper cache...")
	wp.store.Wipe()
	log.Println("Plugin: Cache cleared. Triggering refresh...")
	go wp.RefreshImagesAndPulse()
}

// -------------------------------------------------------------------------
//  Helpers
// -------------------------------------------------------------------------

// dispatch routes commands to appropriate monitor actors.
func (wp *Plugin) dispatch(monitorID int, cmd Command) {
	wp.monMu.RLock()
	defer wp.monMu.RUnlock()

	log.Debugf("Dispatching command %v to monitor %d", cmd, monitorID)

	if monitorID == -1 {
		// ALL Monitors
		for _, mc := range wp.Monitors {
			select {
			case mc.Commands <- cmd:
				log.Debugf("Command %v sent to monitor %d buffer", cmd, mc.ID)
			default:
				log.Printf("[WARN] [Monitor %d] Command buffer full, dropping command", mc.ID)
			}
		}
	} else {
		if mc, ok := wp.Monitors[monitorID]; ok {
			select {
			case mc.Commands <- cmd:
				log.Debugf("Command %v sent to monitor %d buffer", cmd, monitorID)
			default:
				log.Printf("[WARN] [Monitor %d] Command buffer full, dropping command", monitorID)
			}
		} else {
			log.Printf("[WARN] Monitor %d not found for dispatch", monitorID)
		}
	}
}

func (wp *Plugin) IsPaused() bool {
	return wp.cfg.GetWallpaperChangeFrequency() == FrequencyNever
}

// SyncMonitors reconciles the current OS display setup with our actor list.
// If force is false, it only runs a full sync if the number of monitors has changed.
func (wp *Plugin) SyncMonitors(force bool) {
	current, err := wp.os.GetMonitors()
	if err != nil {
		log.Printf("[ERROR] DynamicSync: Failed to get monitors: %v", err)
		return
	}
	if wp.cfg != nil {
		wp.cfg.RecordKnownMonitors(current)
	}

	// Policy Decision Phase
	// We do a quick check under lock to see if we even need to proceed,
	// although the policy handles logic, we want to respect the locking model.
	wp.monMu.Lock()
	defer wp.monMu.Unlock()

	prevCount := len(wp.Monitors)
	policy := NewDefaultSyncPolicy()
	actions := policy.Evaluate(current, wp.Monitors, force)

	if len(actions) == 0 && !force {
		return
	}

	log.Printf("[Sync] Display setup analysis complete. Actions: %d", len(actions))

	changed := false
	needsFetch := false

	for _, action := range actions {
		switch action.Type {
		case SyncActionCreate:
			wp.createMonitorControllerLocked(action.Monitor, force)
			changed = true
			needsFetch = true

		case SyncActionUpdate:
			m := action.Monitor
			if mc, ok := wp.Monitors[action.MonitorID]; ok {
				log.Printf("[Sync] Resolution change for Monitor %d: %v -> %v", m.ID, mc.Monitor.Rect, m.Rect)
				mc.mu.Lock() // lock order: monMu -> mc.mu
				mc.Monitor = m
				mc.mu.Unlock()
				changed = true
				needsFetch = true
				if wp.IsFocusModeActive() {
					go wp.dispatch(m.ID, CmdFocusModeOn)
				} else {
					wp.asyncPrewarmFocusModeWallpapers()
					go wp.SetNextWallpaper(m.ID, force)
				}
			}

		case SyncActionRefresh:
			m := action.Monitor
			if mc, ok := wp.Monitors[action.MonitorID]; ok {
				log.Printf("[Sync] Metadata change for Monitor %d: bounds %v primary %v name %q", m.ID, m.Bounds, m.Primary, m.Name)
				mc.mu.Lock()
				mc.Monitor = m
				mc.mu.Unlock()
				changed = true // rebuild tray labels; no wallpaper change
			}

		case SyncActionReplace:
			m := action.Monitor
			if mc, ok := wp.Monitors[action.MonitorID]; ok {
				log.Printf("[Sync] Device behind Monitor %d changed (%s -> %s). Replacing actor.", m.ID, mc.Monitor.DevicePath, m.DevicePath)
				wp.retireMonitorLocked(mc)
			}
			wp.createMonitorControllerLocked(m, force)
			changed = true
			needsFetch = true

		case SyncActionRemove:
			id := action.MonitorID
			log.Printf("[Sync] Monitor %d removed. Stopping actor.", id)
			if mc, ok := wp.Monitors[id]; ok {
				wp.retireMonitorLocked(mc)
				changed = true
			}
		}
	}

	if needsFetch {
		go wp.RequestFetch()
	}

	// Always Refresh UI for active monitors if anything changed or forced
	// (Original logic ran this force loop always if changed or forced)
	if changed || force {
		wp.refreshHUDSnapshotCacheLocked()
		for id, mc := range wp.Monitors {
			mc.mu.RLock()
			img := mc.State.CurrentImage
			mc.mu.RUnlock()
			go wp.updateTrayMenuUI(img, id)
		}
	}

	if changed {
		log.Print("[Sync] Display setup synchronized. Triggering Tray Rebuild.")
		if wp.manager != nil {
			wp.manager.RebuildTrayMenu()
		}
	}

	wp.notifyMonitorCountChanged(prevCount, len(wp.Monitors))
}

// retireMonitorLocked stops mc, removes it from wp.Monitors and releases its
// claimed image. Stop() does not wait for the actor to exit, so ClaimImage is
// cleared under mc.mu first: a next() still in flight finishes before the
// release, and the stopped actor can't record a claim afterwards.
// Caller must hold wp.monMu (write).
func (wp *Plugin) retireMonitorLocked(mc *MonitorController) {
	mc.Stop()
	mc.mu.Lock()
	mc.ClaimImage = nil
	mc.mu.Unlock()
	delete(wp.Monitors, mc.ID)
	wp.releaseImage(mc.ID)
}

// createMonitorControllerLocked creates, wires, and starts a controller.
// Caller must hold wp.monMu (write).
func (wp *Plugin) createMonitorControllerLocked(m Monitor, force bool) {
	log.Printf("[Sync] New Monitor detected: %d (%s) at %v", m.ID, m.Name, m.Rect)
	mc := NewMonitorController(m.ID, m, wp.store, wp.fm, wp.os, wp.cfg, wp.imgProcessor)
	mc.OnWallpaperChanged = func(img provider.Image, monitorID int) {
		go wp.updateTrayMenuUI(img, monitorID)
	}
	mc.OnFavoriteRequest = func(img provider.Image) {
		go wp.ToggleFavorite(img) // Defensive: ensure never called under mc.mu
	}
	mc.OnFetchRequest = func() {
		go wp.RequestFetch() // Defensive: ensure never called under mc.mu
	}
	mc.OnNotifyUser = func(title, message string) {
		if wp.manager != nil {
			go wp.manager.NotifyUser(title, message)
		}
	}
	mc.IsGateSuppressed = wp.IsGateSuppressed
	mc.ClaimImage = wp.claimImage
	mc.OnHUDStateChanged = wp.refreshHUDSnapshotCache
	mc.Start()
	wp.Monitors[m.ID] = mc
	if wp.IsFocusModeActive() {
		go wp.dispatch(m.ID, CmdFocusModeOn)
	} else {
		wp.asyncPrewarmFocusModeWallpapers()
		go wp.SetNextWallpaper(m.ID, force)
	}
}

// syncMonitorsLocked is removed as it is now integrated into SyncMonitors with Policy.

func (wp *Plugin) trayOS() (TrayCapableOS, bool) {
	tc, ok := wp.os.(TrayCapableOS)
	if !ok || !tc.HasPerScreenTray() {
		return nil, false
	}
	return tc, true
}

func (wp *Plugin) hasPerScreenTray() bool {
	_, ok := wp.trayOS()
	return ok
}

// cursorMonitorID returns the monitor under the cursor on per-screen tray
// platforms. Returns ok=false on single-tray platforms or with < 2 monitors
// (nothing to disambiguate, so no cursor query at all).
func (wp *Plugin) cursorMonitorID() (int, bool) {
	tc, ok := wp.trayOS()
	if !ok {
		return 0, false
	}
	wp.monMu.RLock()
	monitors := make([]Monitor, 0, len(wp.Monitors))
	for _, mc := range wp.Monitors {
		monitors = append(monitors, mc.Monitor) // safe: writers hold monMu
	}
	wp.monMu.RUnlock()
	if len(monitors) < 2 {
		return 0, false
	}
	pt, ok := tc.GetCursorPosition()
	if !ok {
		return 0, false
	}
	id, hit := MonitorAtPoint(pt, monitors)
	if !hit {
		wp.requestMissResync()
	}
	return id, true
}

// ActiveMonitorBounds returns the desktop bounds of the currently active monitor
// (the monitor under the cursor on per-screen tray platforms, or the primary monitor).
func (wp *Plugin) ActiveMonitorBounds() image.Rectangle {
	targetID := int(wp.activeTrayMonitorID.Load())
	if id, ok := wp.cursorMonitorID(); ok {
		targetID = id
	}

	wp.monMu.RLock()
	defer wp.monMu.RUnlock()

	if mc, ok := wp.Monitors[targetID]; ok && !mc.Monitor.Bounds.Empty() {
		return mc.Monitor.Bounds
	}
	if mc, ok := wp.Monitors[0]; ok && !mc.Monitor.Bounds.Empty() {
		return mc.Monitor.Bounds
	}
	for _, mc := range wp.Monitors {
		if !mc.Monitor.Bounds.Empty() {
			return mc.Monitor.Bounds
		}
	}
	return image.Rectangle{}
}

// MonitorDisplayLabel returns the canonical user-facing display label for monitorID
// (e.g. "Display 1 (U34G2G1)"), falling back to "Display N" if the monitor is not found.
func (wp *Plugin) MonitorDisplayLabel(monitorID int) string {
	wp.monMu.RLock()
	mc, ok := wp.Monitors[monitorID]
	var mon Monitor
	if ok {
		mon = mc.Monitor
	}
	wp.monMu.RUnlock()
	mon.ID = monitorID
	return mon.DisplayLabel()
}

// getConnectedMonitorsSnapshot returns a sorted snapshot of currently connected monitors,
// preferring live MonitorControllers when active and falling back to wp.os.GetMonitors().
func (wp *Plugin) getConnectedMonitorsSnapshot() []Monitor {
	wp.monMu.RLock()
	if len(wp.Monitors) > 0 {
		out := make([]Monitor, 0, len(wp.Monitors))
		for _, mc := range wp.Monitors {
			out = append(out, mc.Monitor)
		}
		wp.monMu.RUnlock()
		sort.Slice(out, func(i, j int) bool {
			return out[i].ID < out[j].ID
		})
		return out
	}
	wp.monMu.RUnlock()

	if wp.os == nil {
		return nil
	}
	monitors, err := wp.os.GetMonitors()
	if err != nil {
		return nil
	}
	if wp.cfg != nil && len(monitors) > 0 {
		wp.cfg.RecordKnownMonitors(monitors)
	}
	return monitors
}

// hasConnectedTargetMonitor reports whether at least one connected monitor matches targetMonitors.
// Empty targetMonitors ("All Displays") always returns true.
func (wp *Plugin) hasConnectedTargetMonitor(targetMonitors []string) bool {
	if len(targetMonitors) == 0 {
		return true
	}
	connected := wp.getConnectedMonitorsSnapshot()
	if len(connected) == 0 {
		return false
	}
	targetSet := make(map[string]bool, len(targetMonitors))
	for _, t := range targetMonitors {
		if s := strings.TrimSpace(t); s != "" {
			targetSet[s] = true
		}
	}
	for _, m := range connected {
		if targetSet[m.DeviceKey()] {
			return true
		}
	}
	return false
}

// requestMissResync triggers SyncMonitors (at most every 5s) when the cursor is
// outside every known monitor, i.e. the display arrangement changed.
func (wp *Plugin) requestMissResync() {
	now := time.Now().UnixNano()
	last := wp.lastMissResync.Load()
	if now-last < int64(5*time.Second) || !wp.lastMissResync.CompareAndSwap(last, now) {
		return
	}
	go wp.SyncMonitors(false)
}

// syncActiveTrayMonitor updates activeTrayMonitorID and rebuilds the tray menu
// immediately if the cursor moved to a different monitor. Returns true on change.
func (wp *Plugin) syncActiveTrayMonitor() bool {
	cur, ok := wp.cursorMonitorID()
	if !ok {
		return false
	}
	if wp.activeTrayMonitorID.Swap(int64(cur)) == int64(cur) {
		return false
	}
	if wp.manager != nil {
		wp.manager.RebuildTrayMenuImmediate()
	}
	return true
}

func (wp *Plugin) startMonitorWatcher() {
	ticker := time.NewTicker(90 * time.Second)
	defer ticker.Stop()

	// Cursor polling only on per-screen tray platforms. A nil channel blocks
	// forever, so Windows/Linux pay nothing. cursorMonitorID itself returns
	// early with < 2 monitors, so single-display Macs only pay a map length check.
	var cursorC <-chan time.Time
	if wp.hasPerScreenTray() {
		ct := time.NewTicker(100 * time.Millisecond)
		defer ct.Stop()
		cursorC = ct.C
	}

	for {
		select {
		case <-wp.ctx.Done():
			log.Debug("[Sync] Stopping monitor watcher (Context Cancelled)")
			return
		case <-ticker.C:
			wp.SyncMonitors(false)
		case <-cursorC:
			wp.syncActiveTrayMonitor()
		}
	}
}

func (wp *Plugin) updateTrayMenuUI(_ provider.Image, _ int) {
	go wp.refreshHUDSnapshotCache()
	if wp.manager != nil {
		wp.manager.RefreshTrayMenu()
	}
}

// loadQueryPages reads the persistent query pagination state from disk.
func (wp *Plugin) loadQueryPages() {
	pagesPath := filepath.Join(config.GetWorkingDir(), strings.ToLower(pluginName)+"_downloads", "query_pages.json")
	data, err := os.ReadFile(pagesPath)
	if err != nil {
		if !os.IsNotExist(err) {
			log.Printf("[ERROR] Failed to read query pages: %v", err)
		}
		return
	}

	var savedPages map[string]int
	if err := json.Unmarshal(data, &savedPages); err != nil {
		log.Printf("[ERROR] Failed to parse query pages JSON: %v", err)
		return
	}

	wp.downloadMutex.Lock()
	defer wp.downloadMutex.Unlock()
	for qID, val := range savedPages {
		wp.queryPages[qID] = util.NewSafeIntWithValue(val)
	}
	log.Debugf("Loaded %d query page states from disk", len(savedPages))
}

// saveQueryPages synchronizes the memory map to the disk cache.
func (wp *Plugin) saveQueryPages() {
	wp.downloadMutex.RLock()
	snap := make(map[string]int, len(wp.queryPages))
	for k, v := range wp.queryPages {
		snap[k] = v.Value()
	}
	wp.downloadMutex.RUnlock()

	data, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		log.Printf("[ERROR] Failed to marshal query pages: %v", err)
		return
	}

	pagesPath := filepath.Join(config.GetWorkingDir(), strings.ToLower(pluginName)+"_downloads", "query_pages.json")
	if err := os.WriteFile(pagesPath, data, 0600); err != nil {
		log.Printf("[ERROR] Failed to write query_pages.json: %v", err)
	}
}

func (wp *Plugin) onQueryRemoved(queryID string) {
	log.Debugf("Plugin: Query %s removed. Clearing...", queryID)
	wp.CancelQueryContext(queryID)
	wp.store.RemoveByQueryID(queryID)
	wp.downloadMutex.Lock()
	delete(wp.queryPages, queryID)
	wp.downloadMutex.Unlock()
}

func (wp *Plugin) onQueryDisabled(queryID string) {
	log.Debugf("[Plugin] Query %s disabled. Clearing from cache/rotation...", queryID)
	wp.CancelQueryContext(queryID)
	wp.store.RemoveByQueryID(queryID)

	// DO NOT delete wp.queryPages[queryID] here so that if the query is re-enabled,
	// it resumes from the next page instead of restarting at Page 1 forever.

	// Abort any currently blocked fetch loops so they don't stall new queries
	wp.CancelFetchContext()

	// Trigger fetch to ensure store is replenished from other active sources (including Favorites)
	go wp.RequestFetch()
}

func (wp *Plugin) onQueryEnabled(queryID string) {
	log.Debugf("[Plugin] Query %s enabled. Triggering targeted single-query fetch...", queryID)
	wp.starvationReset.Store(true)
	go wp.FetchQueryByID(queryID)
}

func (wp *Plugin) ResetFavorites() {
	log.Debugf("[Plugin] Resetting all favorites in store...")
	wp.store.ResetFavorites()

	// Ghost entries removal: Prune images from the store that belong to the Favorites provider
	// so they don't remain as "dead" icons in the library view after clearing.
	wp.store.RemoveByQueryID(FavoritesQueryID)

	wp.manager.NotifyUser(i18n.T("Favorites"), i18n.T("All favorites cleared."))
	go wp.RequestFetch("Favorites")
}

// syncStoreWithConfig reconciles the image store with the current configuration.
// It handles query activation, cache sizing, and derivative invalidation for processing modes.
func (wp *Plugin) wireStoreCompatibilityCheck(imgStore *ImageStore) {
	if imgStore == nil {
		return
	}
	imgStore.SetDerivativeCompatibleFunc(func(img provider.Image, resW, resH int) bool {
		resKey := fmt.Sprintf("%dx%d", resW, resH)
		if img.GetTuning(resKey).FrameOverride != provider.FrameOverrideInherit {
			return true
		}
		return wp.isCompatibleWithMonitor(framingProviderForImage(img), img.Width, img.Height, resW, resH) == nil
	})
	imgStore.SetRotationBalanceModeFunc(func() RotationBalanceMode {
		if wp.cfg == nil {
			return RotationBalanceSource
		}
		return wp.cfg.GetRotationBalanceMode()
	})
	imgStore.SetOnScreenIDFunc(wp.isImageShownOnAnyMonitor)
}

func (wp *Plugin) providerTypeMap() map[string]provider.ProviderType {
	if wp == nil || len(wp.providers) == 0 {
		return nil
	}
	types := make(map[string]provider.ProviderType, len(wp.providers))
	for id, p := range wp.providers {
		if p != nil {
			types[id] = p.Type()
		}
	}
	return types
}

func (wp *Plugin) syncStoreWithConfig() {
	wp.store.Sync(int(wp.cfg.GetCacheSize().Size()), wp.cfg.BuildProcessingFlags(), wp.cfg.GetEffectiveActiveQueryIDs(wp.providerTypeMap()))
}

func (wp *Plugin) GetProviderTitle(providerID string) string {
	if p, ok := wp.providers[providerID]; ok {
		return p.Title()
	}
	return providerID
}

func (wp *Plugin) startEnrichmentWorker() {
	for range wp.enrichmentSignal {
		// Stub: Process enrichment queues
	}
}

// StartNightlyRefresh shim if not in scheduler.go (It should be in scheduler.go according to lints)
// We call wp.StartNightlyRefresh() which is defined in scheduler.go
// So we don't define it here.

// OpenAddCollectionUI parses the given URL and opens the settings panel to add it as a query.
func (wp *Plugin) OpenAddCollectionUI(testURL string) error {
	names := make([]string, 0, len(wp.providers))
	for name := range wp.providers {
		names = append(names, name)
	}
	sort.Strings(names)

	for _, name := range names {
		p := wp.providers[name]
		if p == nil || !p.SupportsUserQueries() {
			continue
		}
		result, err := p.ParseURL(testURL)
		if err == nil && result != "" {
			if wp.cfg != nil && !wp.cfg.GetEditionPolicy().IsProviderAllowed(name) {
				wp.pendingAddUrl = ""
				wp.focusProviderName = name
				if wp.manager != nil {
					wp.manager.OpenPreferences("Wallpaper")
				}
				return nil
			}
			wp.pendingAddUrl = testURL
			wp.focusProviderName = name
			if wp.manager != nil {
				wp.manager.OpenPreferences("Wallpaper")
			}
			return nil
		}
	}
	return fmt.Errorf("no provider found that can handle this URL")
}

// GetOrCreateQueryContext allocates or returns an existing active context for a specific query.
func (wp *Plugin) GetOrCreateQueryContext(queryID string) context.Context {
	wp.queryCancelMu.Lock()
	defer wp.queryCancelMu.Unlock()

	// Check for a currently active context to prevent pagination fetches from aborting in-flight downloads
	if wp.queryCancelFuncs == nil {
		wp.queryCancelFuncs = make(map[string]context.CancelFunc)
		wp.queryContexts = make(map[string]context.Context)
	} else if ctx, exists := wp.queryContexts[queryID]; exists {
		if ctx.Err() == nil {
			return ctx
		}
	}

	// Tie to application background context so global stopping still works
	parent := wp.ctx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	wp.queryContexts[queryID] = ctx
	wp.queryCancelFuncs[queryID] = cancel
	return ctx
}

// CancelQueryContext fires the cancellation function for a specific query, aborting in-flight fetches.
func (wp *Plugin) CancelQueryContext(queryID string) {
	wp.queryCancelMu.Lock()
	defer wp.queryCancelMu.Unlock()

	if cancel, exists := wp.queryCancelFuncs[queryID]; exists {
		log.Debugf("[Context] Cancelling inflight tasks for query %s", queryID)
		cancel()
		delete(wp.queryCancelFuncs, queryID)
		if wp.queryContexts != nil {
			delete(wp.queryContexts, queryID)
		}
	}
}

// GetFetchContext returns the active cancellable context for the current fetch epoch,
// allocating a fresh context only if none exists yet or the previous epoch was cancelled.
// This allows targeted fetches (e.g. Favorites) and secondary starvation fetches to join
// the active epoch without aborting in-flight downloads or derivative heals, while still
// aborting immediately when CancelFetchContext is called (Apply, Clear Cache, Deactivate).
func (wp *Plugin) GetFetchContext() context.Context {
	wp.globalFetchMu.Lock()
	defer wp.globalFetchMu.Unlock()

	if wp.globalFetchCtx != nil && wp.globalFetchCtx.Err() == nil {
		return wp.globalFetchCtx
	}

	parent := wp.ctx
	if parent == nil {
		parent = context.Background()
	}

	ctx, cancel := context.WithCancel(parent)
	wp.globalFetchCtx = ctx
	wp.globalFetchCancel = cancel
	return ctx
}

// StartFetchContext allocates a new cancellable context for the overarching FetchNewImages cycle.
// It explicitly cancels any previous stalled fetch loops.
func (wp *Plugin) StartFetchContext() context.Context {
	wp.globalFetchMu.Lock()
	defer wp.globalFetchMu.Unlock()

	if wp.globalFetchCancel != nil {
		wp.globalFetchCancel()
	}

	// Tie to application lifecycle if available
	parent := wp.ctx
	if parent == nil {
		parent = context.Background()
	}

	ctx, cancel := context.WithCancel(parent)
	wp.globalFetchCtx = ctx
	wp.globalFetchCancel = cancel
	return ctx
}

// CancelFetchContext triggers an abort for the overarching FetchNewImages loop, freeing it.
func (wp *Plugin) CancelFetchContext() {
	wp.starvationReset.Store(true)
	wp.globalFetchMu.Lock()
	defer wp.globalFetchMu.Unlock()

	if wp.globalFetchCancel != nil {
		wp.globalFetchCancel()
	}
}

// getAPILimiter returns the API rate limiter for a specific provider, if configured via the PacedProvider interface.
func (wp *Plugin) getAPILimiter(p provider.ImageProvider) *rate.Limiter {
	if paced, ok := p.(provider.PacedProvider); ok {
		if val, exists := wp.apiLimiters.Load(p.ID()); exists {
			return val.(*rate.Limiter)
		}
		duration := paced.GetAPIPacing()
		if duration > 0 {
			limiter := rate.NewLimiter(rate.Every(duration), 1)
			wp.apiLimiters.Store(p.ID(), limiter)
			return limiter
		}
	}
	return nil
}

// getProcessLimiter returns the image download/enrichment limiter for a specific provider, if configured.
func (wp *Plugin) getProcessLimiter(p provider.ImageProvider) *rate.Limiter {
	if paced, ok := p.(provider.PacedProvider); ok {
		if val, exists := wp.processLimiters.Load(p.ID()); exists {
			return val.(*rate.Limiter)
		}
		duration := paced.GetProcessPacing()
		if duration > 0 {
			limiter := rate.NewLimiter(rate.Every(duration), 1)
			wp.processLimiters.Store(p.ID(), limiter)
			return limiter
		}
	}
	return nil
}

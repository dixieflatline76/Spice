package wallpaper

import (
	"context"
	"fmt"
	"image"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/disintegration/imaging"
	"github.com/dixieflatline76/Spice/v3/pkg/i18n"
	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/dixieflatline76/Spice/v3/util/log"
)

// Command constants for the Actor loop
type Command int

const (
	CmdNext Command = iota
	CmdPrev
	CmdDelete
	CmdBlock
	CmdFavorite
	CmdUpdateShuffle
	CmdSyncState
	CmdPause
	CmdNextAuto
	CmdPauseOn
	CmdPauseOff

	// Tuning Commands
	CmdTuningStart
	CmdTuningEnd

	// Focus Mode Commands
	CmdFocusModeOn
	CmdFocusModeOff

	// Serialized Virtual Frame Commands & Tuning Cache Eviction
	CmdToggleFrame
	CmdFrameOn
	CmdFrameOff
	CmdEvictTuningCache

	// Legacy Anchor commands
	CmdAnchorAuto Command = 200
	CmdAnchorTL   Command = 201
	CmdAnchorTC   Command = 202
	CmdAnchorTR   Command = 203
	CmdAnchorML   Command = 204
	CmdAnchorMC   Command = 205
	CmdAnchorMR   Command = 206
	CmdAnchorBL   Command = 207
	CmdAnchorBC   Command = 208
	CmdAnchorBR   Command = 209
)

// StoreInterface defines the subset of ImageStore methods needed by the controller.
type StoreInterface interface {
	Count() int
	UsableCount() int
	Get(index int) (provider.Image, bool)
	GetByID(id string) (provider.Image, bool)
	Exists(id string) bool
	Remove(id string) (provider.Image, bool)
	SetFavorited(id string, favorited bool) bool
	SetTuningOptions(id string, resKey string, opts provider.TuningOptions) bool
	SetDerivativePath(id string, resKey string, path string) bool
	ClearDerivatives(id string) bool
	Add(img provider.Image) bool
	Clear()
	MarkSeen(filePath string)
	SeenCount() int
	GetIDsForResolution(resolution string) []string
	GetBucketSize(resolution string) int
	GetUpdateChannel() <-chan struct{}

	// Administrative and Batch Operations
	Sync(limit int, targetFlags map[string]bool, activeQueryIDs map[string]bool)
	GetKnownIDs() map[string]bool
	SetFileManager(fm *FileManager, cacheFile string)
	SetAsyncSave(enabled bool)
	SetDebounceDuration(d time.Duration)
	SetQueryActiveFunc(fn func(string) bool)
	LoadCache() error
	LoadAvoidSet(avoidSet map[string]bool)
	Wipe()
	RemoveByQueryID(queryID string)
	ResetFavorites()
	List() []provider.Image
	WaitForImages(ctx context.Context) error
}

// MonitorState holds the persistence/cursor state for a single monitor.
type MonitorState struct {
	CurrentID        string
	History          []string
	RandomPos        int
	ShuffleIDs       []string // Each monitor tracks its own IDs for its resolution
	CurrentImage     provider.Image
	WaitingForImages bool
	Paused           bool
	FocusMode        bool
	TuningInProgress bool
	ManualRecovery   bool // True if WaitingForImages was triggered by a manual request
	// DuplicateFallback is true when the current image is also shown on another
	// monitor because nothing else was available; the next store update retries.
	DuplicateFallback bool
	// CyclePrefetchTriggered ensures the >80% cycle-progress pre-fetch fires only
	// once per shuffle cycle instead of repeating on every remaining tick.
	CyclePrefetchTriggered bool
}

type showImageRequest struct {
	id   string
	done chan bool
}

type tuningReqKind uint8

const (
	tuningReqExplicit tuningReqKind = iota
	tuningReqFrameMode
	tuningReqAnchor
)

type tuningRequest struct {
	kind      tuningReqKind
	opts      provider.TuningOptions
	frameMode int
	anchor    provider.CropAnchor
	done      chan bool
}

// MonitorController is an Actor that manages one specific monitor.
// It receives commands via a channel and processes them sequentially.
type MonitorController struct {
	mu sync.RWMutex

	ID                 int
	Monitor            Monitor
	Commands           chan Command
	TuningChan         chan provider.TuningOptions
	tuningReqChan      chan tuningRequest
	ShowQueryChan      chan string
	ShowImageChan      chan showImageRequest
	State              *MonitorState
	Store              StoreInterface
	fm                 *FileManager
	os                 OS
	cfg                *Config
	processor          ImageProcessor
	cancel             context.CancelFunc
	isRunning          bool
	actorDone          chan struct{}
	OnWallpaperChanged func(img provider.Image, monitorID int)
	OnHUDStateChanged  func()
	OnFavoriteRequest  func(img provider.Image)
	OnFetchRequest     func()
	OnNotifyUser       func(title, message string)
	IsGateSuppressed   func() bool
	// ClaimImage atomically records imageID as shown on monitorID. Unless force
	// is set, it returns false (and records nothing) when another monitor is
	// already showing imageID. An empty imageID clears the monitor's record.
	// Nil disables cross-monitor de-duplication.
	ClaimImage           func(monitorID int, imageID string, force bool) bool
	pendingUpdate        bool   // Flag to indicate Store content has changed
	pendingShowQueryID   string // Actor-owned query ID awaiting immediate display on next store update
	lastQueryFilterEpoch uint64 // Last observed Config.GetQueryFilterEpoch()
	actorLocked          bool   // True strictly while mc.Run() holds mc.mu.Lock()

	// Lossless 1-entry decoded master cache for rapid tuning/crop nudges (<= 24 MP only, guarded by mc.mu)
	tuningCacheID          string
	tuningCacheImg         image.Image
	tuningCacheAt          time.Time
	tuningCacheTTLOverride time.Duration
}

const (
	maxTuningCachePixels = 24_000_000 // ~96 MB max temporary RGBA; giant 8K-12K museum masters skip cache
	tuningCacheTTL       = 10 * time.Second
)

func shouldCacheTuningMaster(w, h int) bool {
	if w <= 0 || h <= 0 {
		return false
	}
	return int64(w)*int64(h) <= maxTuningCachePixels
}

func (mc *MonitorController) effectiveTuningCacheTTL() time.Duration {
	if mc.tuningCacheTTLOverride > 0 {
		return mc.tuningCacheTTLOverride
	}
	return tuningCacheTTL
}

func (mc *MonitorController) clearTuningCache() {
	mc.tuningCacheID = ""
	mc.tuningCacheImg = nil
	mc.tuningCacheAt = time.Time{}
}

func (mc *MonitorController) evictExpiredTuningCache(now time.Time) {
	if mc.tuningCacheImg != nil && !mc.tuningCacheAt.IsZero() && now.Sub(mc.tuningCacheAt) >= mc.effectiveTuningCacheTTL() {
		mc.clearTuningCache()
	}
}

func (mc *MonitorController) notifyUserAsync(title, message string) {
	if fn := mc.OnNotifyUser; fn != nil {
		go fn(title, message)
	}
}

// ApplyTuningAndWait submits a dedicated tuningRequest to the monitor actor and blocks until
// THIS request finishes (including early error/skip/FocusMode paths), or ctx/actor terminates.
// Returns true only when the tuned derivative was actually rendered and applied to the OS desktop.
func (mc *MonitorController) ApplyTuningAndWait(ctx context.Context, opts provider.TuningOptions) bool {
	return mc.submitTuningRequestAndWait(ctx, tuningRequest{
		kind: tuningReqExplicit,
		opts: opts,
	})
}

// ApplyFrameModeAndWait toggles (mode=0) or forces (mode=1 on, mode=-1 off) Virtual Frame on the
// monitor actor and blocks until reprocessing finishes or refuses.
func (mc *MonitorController) ApplyFrameModeAndWait(ctx context.Context, mode int) bool {
	return mc.submitTuningRequestAndWait(ctx, tuningRequest{
		kind:      tuningReqFrameMode,
		frameMode: mode,
	})
}

// ApplyAnchorAndWait applies a crop anchor on the monitor actor and blocks until reprocessing finishes.
func (mc *MonitorController) ApplyAnchorAndWait(ctx context.Context, anchor provider.CropAnchor) bool {
	return mc.submitTuningRequestAndWait(ctx, tuningRequest{
		kind:   tuningReqAnchor,
		anchor: anchor,
	})
}

func (mc *MonitorController) submitTuningRequestAndWait(ctx context.Context, req tuningRequest) bool {
	if mc == nil || mc.tuningReqChan == nil {
		return false
	}
	if ctx == nil {
		ctx = context.Background()
	}
	mc.mu.RLock()
	running := mc.isRunning
	stopped := mc.actorDone
	mc.mu.RUnlock()
	if !running {
		return false
	}

	req.done = make(chan bool, 1)

	select {
	case mc.tuningReqChan <- req:
	case <-ctx.Done():
		return false
	case <-stopped:
		return false
	}

	select {
	case applied := <-req.done:
		return applied
	case <-ctx.Done():
		return false
	case <-stopped:
		return false
	}
}

// NewMonitorController creates a new actor for managing a specific monitor's state.
func NewMonitorController(id int, m Monitor, store StoreInterface, fm *FileManager, os OS, cfg *Config, processor ImageProcessor) *MonitorController {
	paused := false
	var initEpoch uint64
	if cfg != nil {
		paused = cfg.IsMonitorPaused(m.DevicePath)
		initEpoch = cfg.GetQueryFilterEpoch()
	}

	return &MonitorController{
		ID:                   id,
		Monitor:              m,
		Commands:             make(chan Command, 50),
		TuningChan:           make(chan provider.TuningOptions, 50), // Buffer slightly more to prevent blocking during bursts
		tuningReqChan:        make(chan tuningRequest, 8),
		ShowQueryChan:        make(chan string, 16),
		ShowImageChan:        make(chan showImageRequest, 8),
		Store:                store,
		fm:                   fm,
		os:                   os,
		cfg:                  cfg,
		processor:            processor,
		lastQueryFilterEpoch: initEpoch,
		State: &MonitorState{
			CurrentID:  "",
			History:    make([]string, 0),
			RandomPos:  0,
			ShuffleIDs: make([]string, 0),
			Paused:     paused,
		},
	}
}

// RequestShowQueryWhenReady arms the monitor actor to display the first eligible
// wallpaper from queryID (immediately if cached, or upon the next store update).
func (mc *MonitorController) RequestShowQueryWhenReady(queryID string) {
	if mc == nil || mc.ShowQueryChan == nil {
		return
	}
	select {
	case mc.ShowQueryChan <- queryID:
		return
	default:
		select {
		case <-mc.ShowQueryChan:
		default:
		}
		select {
		case mc.ShowQueryChan <- queryID:
		default:
		}
	}
}

func (mc *MonitorController) handleShowQuerySignal(queryID string) {
	for {
		select {
		case newer := <-mc.ShowQueryChan:
			queryID = newer
		default:
			mc.mu.Lock()
			if mc.State.FocusMode {
				mc.pendingShowQueryID = ""
				mc.mu.Unlock()
				return
			}
			mc.pendingShowQueryID = strings.TrimSpace(queryID)
			if mc.pendingShowQueryID != "" {
				mc.tryShowPendingQueryLocked()
			}
			mc.mu.Unlock()
			return
		}
	}
}

// tryShowPendingQueryLocked attempts to apply an eligible unclaimed wallpaper from
// pendingShowQueryID. Must only be called inside mc.Run() while holding mc.mu.Lock().
func (mc *MonitorController) tryShowPendingQueryLocked() bool {
	if mc.pendingShowQueryID == "" || mc.State.FocusMode || mc.Store == nil {
		return false
	}
	if mc.cfg != nil {
		q, ok := mc.cfg.GetQuery(mc.pendingShowQueryID)
		if !ok || !q.Active {
			mc.pendingShowQueryID = ""
			return false
		}
	}
	resKey := fmt.Sprintf("%dx%d", mc.Monitor.Rect.Dx(), mc.Monitor.Rect.Dy())
	eligible := mc.getEligibleBucketIDs(resKey)
	for _, id := range eligible {
		img, ok := mc.Store.GetByID(id)
		if !ok || img.SourceQueryID != mc.pendingShowQueryID {
			continue
		}
		if id == mc.State.CurrentID {
			mc.pendingShowQueryID = ""
			return true
		}
		if mc.ClaimImage != nil && !mc.ClaimImage(mc.ID, id, false) {
			continue
		}
		if mc.showImage(id, img) {
			mc.pendingShowQueryID = ""
			mc.State.WaitingForImages = false
			mc.State.ManualRecovery = false
			mc.State.DuplicateFallback = false
			return true
		}
	}
	return false
}

// RequestShowImageNow asks the monitor actor to immediately display imageID from Store.
// When mc.Run() is active, execution is serialized on the actor goroutine; returns true if applied.
func (mc *MonitorController) RequestShowImageNow(ctx context.Context, imageID string) bool {
	if mc == nil || strings.TrimSpace(imageID) == "" {
		return false
	}
	if ctx == nil {
		ctx = context.Background()
	}
	mc.mu.RLock()
	running := mc.isRunning
	stopped := mc.actorDone
	mc.mu.RUnlock()
	if !running || mc.ShowImageChan == nil {
		return mc.applyShowImageRequest(imageID)
	}
	req := showImageRequest{
		id:   strings.TrimSpace(imageID),
		done: make(chan bool, 1),
	}
	select {
	case mc.ShowImageChan <- req:
	case <-ctx.Done():
		return false
	case <-stopped:
		return false
	}
	select {
	case applied := <-req.done:
		return applied
	case <-ctx.Done():
		return false
	case <-stopped:
		return false
	}
}

func (mc *MonitorController) applyShowImageRequest(imageID string) bool {
	mc.mu.Lock()
	mc.actorLocked = true
	defer func() {
		mc.actorLocked = false
		mc.mu.Unlock()
	}()
	id := strings.TrimSpace(imageID)
	if id == "" || mc.State.FocusMode || mc.Store == nil {
		return false
	}
	img, exists := mc.Store.GetByID(id)
	if !exists {
		return false
	}
	if mc.ClaimImage != nil {
		mc.ClaimImage(mc.ID, id, true)
	}
	if mc.showImage(id, img) {
		mc.pendingShowQueryID = ""
		mc.State.WaitingForImages = false
		mc.State.ManualRecovery = false
		mc.State.DuplicateFallback = false
		return true
	}
	return false
}

func (mc *MonitorController) handleShowImageRequest(req showImageRequest) {
	applied := mc.applyShowImageRequest(req.id)
	if req.done != nil {
		select {
		case req.done <- applied:
		default:
		}
	}
}

// Start launches the actor loop.
func (mc *MonitorController) Start() {
	mc.mu.Lock()
	if mc.isRunning {
		mc.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	mc.cancel = cancel
	mc.isRunning = true
	done := make(chan struct{})
	mc.actorDone = done
	mc.mu.Unlock()
	go func() {
		defer close(done)
		mc.Run(ctx)
	}()
}

// Stop sends a signal to terminate the actor loop.
func (mc *MonitorController) Stop() {
	mc.mu.Lock()
	wasRunning := mc.isRunning
	if mc.cancel != nil {
		mc.cancel()
		mc.cancel = nil
	}
	mc.isRunning = false
	if !wasRunning {
		mc.clearTuningCache()
	}
	mc.mu.Unlock()
}

// Run starts the monitor controller's actor loop.
func (mc *MonitorController) Run(ctx context.Context) {
	log.Debugf("[Monitor %d] Controller started", mc.ID)
	defer func() {
		mc.mu.Lock()
		mc.clearTuningCache()
		mc.mu.Unlock()
	}()

	// Initial update channel
	updateCh := mc.Store.GetUpdateChannel()
	var deferredCmd *Command
	commandsOpen := true

	var cacheEvictTimer *time.Timer
	var cacheEvictCh <-chan time.Time
	defer func() {
		if cacheEvictTimer != nil {
			cacheEvictTimer.Stop()
		}
	}()

	syncCacheEvictTimer := func() {
		mc.mu.RLock()
		hasCache := mc.tuningCacheImg != nil && !mc.tuningCacheAt.IsZero()
		cachedAt := mc.tuningCacheAt
		ttl := mc.effectiveTuningCacheTTL()
		mc.mu.RUnlock()

		if !hasCache {
			if cacheEvictTimer != nil {
				if !cacheEvictTimer.Stop() {
					select {
					case <-cacheEvictTimer.C:
					default:
					}
				}
			}
			cacheEvictCh = nil
			return
		}
		wait := ttl - time.Since(cachedAt)
		if wait < time.Millisecond {
			wait = time.Millisecond
		}
		if cacheEvictTimer == nil {
			cacheEvictTimer = time.NewTimer(wait)
		} else {
			if !cacheEvictTimer.Stop() {
				select {
				case <-cacheEvictTimer.C:
				default:
				}
			}
			cacheEvictTimer.Reset(wait)
		}
		cacheEvictCh = cacheEvictTimer.C
	}

	processCmd := func(cmd Command) {
		extraSkips := 0
		if cmd == CmdNext && commandsOpen {
		drainLoop:
			for {
				select {
				case nextQueued, ok := <-mc.Commands:
					if !ok {
						commandsOpen = false
						break drainLoop
					}
					if nextQueued == CmdNext {
						extraSkips++
					} else {
						c := nextQueued
						deferredCmd = &c
						break drainLoop
					}
				default:
					break drainLoop
				}
			}
		} else if cmd >= CmdAnchorAuto && cmd <= CmdAnchorBR && commandsOpen {
		anchorDrainLoop:
			for {
				select {
				case nextQueued, ok := <-mc.Commands:
					if !ok {
						commandsOpen = false
						break anchorDrainLoop
					}
					if nextQueued >= CmdAnchorAuto && nextQueued <= CmdAnchorBR {
						cmd = nextQueued // Latest anchor wins
					} else {
						c := nextQueued
						deferredCmd = &c // Preserve following non-anchor command (e.g. CmdToggleFrame, CmdPauseOn)
						break anchorDrainLoop
					}
				default:
					break anchorDrainLoop
				}
			}
		}

		mc.mu.Lock()
		mc.actorLocked = true
		if !mc.State.FocusMode && extraSkips > 0 && len(mc.State.ShuffleIDs) > 0 {
			mc.State.RandomPos = (mc.State.RandomPos + extraSkips) % len(mc.State.ShuffleIDs)
			log.Debugf("[Monitor %d] Coalesced %d queued CmdNext burst presses", mc.ID, extraSkips)
		}
		mc.handleCommand(cmd)
		mc.actorLocked = false
		mc.mu.Unlock()
		syncCacheEvictTimer()
	}

	var commandsCh <-chan Command = mc.Commands

	for {
		if !commandsOpen {
			commandsCh = nil
		}
		if deferredCmd != nil {
			select {
			case <-ctx.Done():
				log.Debugf("[Monitor %d] Stopping controller", mc.ID)
				return
			default:
			}
			cmd := *deferredCmd
			deferredCmd = nil
			processCmd(cmd)
			continue
		}

		select {
		case <-ctx.Done():
			log.Debugf("[Monitor %d] Stopping controller", mc.ID)
			return
		case <-updateCh:
			// Refresh channel immediately for next event (broadcast pattern)
			updateCh = mc.Store.GetUpdateChannel()
			mc.mu.Lock()
			mc.pendingUpdate = true
			appliedPending := mc.pendingShowQueryID != "" && !mc.State.FocusMode && mc.tryShowPendingQueryLocked()
			if !appliedPending && !mc.State.FocusMode {
				if mc.State.WaitingForImages {
					log.Debugf("[Monitor %d] Store updated while starving. Retrying next(manual=%v)...", mc.ID, mc.State.ManualRecovery)
					mc.next(mc.State.ManualRecovery)
				} else if mc.State.DuplicateFallback {
					// Automatic (manual=false) so a paused or gate-suppressed monitor stays put.
					log.Debugf("[Monitor %d] Store updated while showing a duplicate. Retrying next...", mc.ID)
					mc.next(false)
				}
			}
			mc.mu.Unlock()
		case queryID, ok := <-mc.ShowQueryChan:
			if !ok {
				return
			}
			mc.handleShowQuerySignal(queryID)
		case req, ok := <-mc.ShowImageChan:
			if !ok {
				return
			}
			mc.handleShowImageRequest(req)
		case cmd, ok := <-commandsCh:
			if !ok {
				log.Debugf("[Monitor %d] Commands channel closed; stopping controller", mc.ID)
				return
			}
			processCmd(cmd)
		case req, ok := <-mc.tuningReqChan:
			if !ok {
				return
			}
			// Drain any already-buffered commands first so an immediately preceding
			// Next/Prev on mc.Commands always transitions CurrentImage before tuning runs.
		preTuningCmdDrain:
			for commandsOpen || deferredCmd != nil {
				if deferredCmd != nil {
					cmd := *deferredCmd
					deferredCmd = nil
					processCmd(cmd)
					continue
				}
				select {
				case cmd, ok2 := <-mc.Commands:
					if !ok2 {
						commandsOpen = false
						break preTuningCmdDrain
					}
					processCmd(cmd)
				default:
					break preTuningCmdDrain
				}
			}
			mc.mu.Lock()
			mc.actorLocked = true
			applied := mc.executeTuningRequestLocked(req)
			mc.actorLocked = false
			mc.mu.Unlock()
			if req.done != nil {
				req.done <- applied
			}
			syncCacheEvictTimer()
		case tuning, ok := <-mc.TuningChan:
			if !ok {
				return
			}
		tuningDrainLoop:
			for {
				select {
				case newer, ok2 := <-mc.TuningChan:
					if !ok2 {
						break tuningDrainLoop
					}
					tuning = newer
				default:
					break tuningDrainLoop
				}
			}
			mc.mu.Lock()
			mc.actorLocked = true
			if !mc.State.FocusMode {
				mc.reprocessWithTuning(tuning)
			}
			mc.actorLocked = false
			mc.mu.Unlock()
			syncCacheEvictTimer()
		case <-cacheEvictCh:
			cacheEvictCh = nil
			mc.mu.Lock()
			mc.evictExpiredTuningCache(time.Now())
			mc.mu.Unlock()
			syncCacheEvictTimer()
		}
	}
}

func (mc *MonitorController) handleCommand(cmd Command) {
	log.Debugf("[Monitor %d] Actor received command %v (Pending: %d)", mc.ID, cmd, len(mc.Commands))

	switch cmd {
	case CmdFocusModeOn:
		mc.pendingShowQueryID = ""
		mc.enterFocusMode()
		return
	case CmdFocusModeOff:
		mc.exitFocusMode()
		return
	}

	// Legacy Anchor commands (200-209)
	if cmd >= CmdAnchorAuto && cmd <= CmdAnchorBR {
		mc.applyCropAnchorLocked(provider.CropAnchor(cmd))
		return
	}

	switch cmd {
	case CmdNext:
		mc.pendingShowQueryID = ""
		if !mc.State.FocusMode {
			mc.next(true)
		}
	case CmdNextAuto:
		if !mc.State.FocusMode {
			mc.next(false)
		}
	case CmdPrev:
		mc.pendingShowQueryID = ""
		if !mc.State.FocusMode {
			mc.prev()
		}
	case CmdDelete:
		mc.pendingShowQueryID = ""
		if !mc.State.FocusMode {
			mc.deleteCurrent()
		}
	case CmdBlock:
		mc.pendingShowQueryID = ""
	case CmdFavorite:
		if !mc.State.FocusMode {
			mc.toggleFavorite()
		}
	case CmdUpdateShuffle:
		mc.updateShuffle()
	case CmdSyncState:
		mc.syncState()
	case CmdPause:
		mc.setPaused(!mc.State.Paused)
	case CmdPauseOn:
		mc.setPaused(true)
	case CmdPauseOff:
		mc.setPaused(false)
	case CmdTuningStart:
		mc.State.TuningInProgress = true
	case CmdTuningEnd:
		mc.State.TuningInProgress = false
		mc.clearTuningCache()
	case CmdEvictTuningCache:
		mc.clearTuningCache()
	case CmdToggleFrame:
		mc.setVirtualFrameModeLocked(0)
	case CmdFrameOn:
		mc.setVirtualFrameModeLocked(1)
	case CmdFrameOff:
		mc.setVirtualFrameModeLocked(-1)
	}
}

func (mc *MonitorController) executeTuningRequestLocked(req tuningRequest) bool {
	if mc.State.FocusMode {
		return false
	}
	switch req.kind {
	case tuningReqFrameMode:
		return mc.setVirtualFrameModeLocked(req.frameMode)
	case tuningReqAnchor:
		return mc.applyCropAnchorLocked(req.anchor)
	default:
		return mc.reprocessWithTuning(req.opts)
	}
}

func (mc *MonitorController) applyCropAnchorLocked(anchor provider.CropAnchor) bool {
	if mc.State.FocusMode || anchor < provider.AnchorAuto || anchor > provider.AnchorBottomRight {
		return false
	}
	img := mc.State.CurrentImage
	if img.ID == "" {
		return false
	}
	resKey := fmt.Sprintf("%dx%d", mc.Monitor.Rect.Dx(), mc.Monitor.Rect.Dy())
	opts := img.GetTuning(resKey)
	opts.Anchor = anchor
	return mc.reprocessWithTuning(opts)
}

func (mc *MonitorController) setVirtualFrameModeLocked(mode int) bool {
	if mc.State.FocusMode {
		return false
	}
	if mc.cfg != nil {
		if !mc.cfg.GetEditionPolicy().IsFrameToggleShortcutAllowed() {
			return false
		}
		if mc.cfg.GetSmartFitMode() == SmartFitOff {
			mc.notifyUserAsync(i18n.T("Virtual Museum Frame"), i18n.T("Enable Smart Fit to use Virtual Framing"))
			return false
		}
	}
	img := mc.State.CurrentImage
	monW, monH := mc.Monitor.Rect.Dx(), mc.Monitor.Rect.Dy()
	if img.ID == "" || monW <= 0 || monH <= 0 {
		return false
	}

	resKey := fmt.Sprintf("%dx%d", monW, monH)
	opts := img.GetTuning(resKey)
	autoFramed := img.ProcessingFlags["VirtualFramed:"+resKey]
	currentlyFramed := opts.FrameOverride == provider.FrameOverrideForceOn ||
		(opts.FrameOverride == provider.FrameOverrideInherit && autoFramed)

	var wantOn bool
	switch {
	case mode > 0:
		if currentlyFramed {
			return false
		}
		wantOn = true
	case mode < 0:
		if !currentlyFramed {
			return false
		}
		wantOn = false
	default:
		wantOn = !currentlyFramed
	}

	if !wantOn {
		if mc.processor != nil {
			if err := mc.processor.CheckCompatibility(img.Width, img.Height, monW, monH); err != nil {
				log.Debugf("[Monitor %d] Frame toggle OFF refused (aspect locked): %v", mc.ID, err)
				// Single-monitor toggle (mode == 0) notifies directly; All-Displays CmdFrameOff (mode < 0)
				// emits a single combined notification in DispatchToggleVirtualFrame(-1).
				if mode == 0 {
					mc.notifyUserAsync(
						i18n.T("Virtual Museum Frame"),
						i18n.Tf("Display {{.ID}}: Frame Required (Aspect Ratio)", map[string]any{"ID": mc.ID + 1}),
					)
				}
				return false
			}
		}
		opts.FrameOverride = provider.FrameOverrideForceOff
	} else {
		opts.FrameOverride = provider.FrameOverrideForceOn
	}
	return mc.reprocessWithTuning(opts)
}

func (mc *MonitorController) enterFocusMode() {
	mc.State.FocusMode = true
	mc.clearTuningCache()
	focusPath, err := ensureFocusModeImageFile(mc.fm, mc.Monitor.Rect.Dx(), mc.Monitor.Rect.Dy())
	if err != nil {
		log.Printf("[ERROR] [Monitor %d] Failed to prepare Focus Mode wallpaper: %v", mc.ID, err)
		return
	}
	if err := mc.os.SetWallpaper(focusPath, mc.ID); err != nil {
		log.Printf("[ERROR] [Monitor %d] Failed to set Focus Mode wallpaper: %v", mc.ID, err)
	}
}

func (mc *MonitorController) exitFocusMode() {
	if !mc.State.FocusMode {
		return
	}
	mc.State.FocusMode = false
	if mc.State.CurrentImage.ID != "" {
		if mc.applyImage(mc.State.CurrentImage) {
			return
		}
	}
	mc.next(true)
}

func (mc *MonitorController) setPaused(paused bool) {
	if mc.State.Paused == paused {
		return
	}
	mc.State.Paused = paused
	if mc.cfg != nil {
		mc.cfg.SetMonitorPaused(mc.Monitor.DevicePath, mc.State.Paused)
	}
	log.Printf("[Monitor %d] Pause set to %v", mc.ID, mc.State.Paused)
	if mc.OnWallpaperChanged != nil {
		mc.OnWallpaperChanged(mc.State.CurrentImage, mc.ID)
	}
}

func (mc *MonitorController) next(manual bool) {
	if mc.State.FocusMode {
		log.Debugf("[Monitor %d] Skipping Next while Focus Mode is active", mc.ID)
		return
	}
	if !manual && (mc.State.Paused || mc.State.TuningInProgress || (mc.IsGateSuppressed != nil && mc.IsGateSuppressed())) {
		log.Debugf("[Monitor %d] Skipping automatic Next (Monitor is paused, tuning, or gate-suppressed)", mc.ID)
		return
	}
	width, height := mc.Monitor.Rect.Dx(), mc.Monitor.Rect.Dy()
	resKey := fmt.Sprintf("%dx%d", width, height)

	// 1. Get/Refresh Bucket (filtered by per-display query targeting when configured)
	bucketIDs := mc.getEligibleBucketIDs(resKey)
	if len(bucketIDs) == 0 {
		if mc.OnFetchRequest != nil {
			mc.OnFetchRequest()
		}
		log.Printf("[Monitor %d] No images found for resolution %s. Waiting for fetch...", mc.ID, resKey)
		mc.State.WaitingForImages = true
		mc.State.ManualRecovery = manual
		return
	}
	mc.State.WaitingForImages = false
	mc.State.ManualRecovery = false

	// 2. Reconcile Shuffle with Bucket BEFORE evaluating prefetch runway.
	// Incremental strategy: when the pool grows or swaps entries at cache cap,
	// scatter new images into the unplayed portion of the deck while preserving
	// played items. Full rebuilds only happen on deck exhaustion or pure shrinkage.
	var currentEpoch uint64
	if mc.cfg != nil {
		currentEpoch = mc.cfg.GetQueryFilterEpoch()
	}
	filterChanged := currentEpoch != mc.lastQueryFilterEpoch
	mc.lastQueryFilterEpoch = currentEpoch

	if len(mc.State.ShuffleIDs) != len(bucketIDs) || mc.pendingUpdate || filterChanged {
		mc.reconcileShuffle(bucketIDs)
	}
	mc.pendingUpdate = false // Always consume the pending update

	// 3. Starvation & Cycle Runway Prefetch Check
	// Trigger fetch if bucket is starving (< 5), OR once per cycle when both:
	//   - >= 80% of the current shuffled deck has been played, AND
	//   - <= MaxUnplayedBeforePrefetch (20) unplayed images remain.
	// Never reset CyclePrefetchTriggered mid-cycle when growShuffle expands the deck.
	shouldFetch := false
	if len(bucketIDs) < BucketStarvationThreshold {
		shouldFetch = true
	} else if total := len(mc.State.ShuffleIDs); total > 0 && !mc.State.CyclePrefetchTriggered {
		unplayed := total - mc.State.RandomPos
		if float64(mc.State.RandomPos) >= float64(total)*PrcntSeenTillDownload && unplayed <= MaxUnplayedBeforePrefetch {
			mc.State.CyclePrefetchTriggered = true
			shouldFetch = true
		}
	}

	if shouldFetch && mc.OnFetchRequest != nil {
		mc.OnFetchRequest()
	}

	// 4. Pick Next (with Skip/Retry Logic for Blocked/Missing images)
	// Images currently shown on another monitor are skipped so that monitors
	// sharing a resolution bucket don't display the same wallpaper. If every
	// candidate is already on screen elsewhere (e.g. cold start with a single
	// downloaded image), fall back to the first valid such candidate and retry
	// once the store grows.
	type candidate struct {
		id  string
		img provider.Image
	}
	var duplicateFallbacks []candidate
	sameImageCandidate := false

	for attempts := 0; attempts < len(mc.State.ShuffleIDs); attempts++ {
		if mc.State.RandomPos >= len(mc.State.ShuffleIDs) {
			mc.State.RandomPos = 0
			mc.rebuildShuffle(bucketIDs) // reshuffle when exhausted
		}

		nextID := mc.State.ShuffleIDs[mc.State.RandomPos]
		mc.State.RandomPos = (mc.State.RandomPos + 1) % len(mc.State.ShuffleIDs)
		if mc.State.RandomPos == 0 {
			mc.State.CyclePrefetchTriggered = false
		}

		// Layer 2 Defense: Check AvoidSet (Block List)
		if mc.cfg != nil && mc.cfg.InAvoidSet(nextID) {
			log.Debugf("[Monitor %d] Skipping blocked image during rotation: %s", mc.ID, nextID)
			continue
		}

		img, ok := mc.Store.GetByID(nextID)
		if !ok {
			log.Debugf("[Monitor %d] Skipping image missing from store (likely recently deleted): %s", mc.ID, nextID)
			continue
		}
		if mc.cfg != nil && mc.cfg.IsImageAvoided(img) {
			log.Debugf("[Monitor %d] Skipping blocked upstream image during rotation: %s (source: %s)", mc.ID, nextID, img.SourceID)
			continue
		}

		if mc.ClaimImage != nil && !mc.ClaimImage(mc.ID, nextID, false) {
			log.Debugf("[Monitor %d] Skipping image shown on another monitor: %s", mc.ID, nextID)
			duplicateFallbacks = append(duplicateFallbacks, candidate{id: nextID, img: img})
			continue
		}

		if mc.State.CurrentImage.ID != "" && canonicalWallpaperID(nextID) == canonicalWallpaperID(mc.State.CurrentImage.ID) {
			log.Debugf("[Monitor %d] Deferring image already on screen: %s", mc.ID, nextID)
			sameImageCandidate = true
			continue
		}

		if mc.showImage(nextID, img) {
			mc.State.DuplicateFallback = false
			return // Successfully found and applied an image
		}
	}

	if sameImageCandidate {
		log.Debugf("[Monitor %d] Only the image already on screen is available (%s). Keeping current wallpaper.", mc.ID, mc.State.CurrentImage.ID)
		mc.State.DuplicateFallback = false
		return
	}

	if len(duplicateFallbacks) > 0 {
		// Store updates fire for every new image, including ones that only fit
		// other monitors. If we're already showing a valid duplicate, keep it
		// rather than re-applying it (or flip-flopping between duplicates).
		// CurrentImage is only set once an image is actually applied, so a
		// duplicate whose file turned out to be missing doesn't count.
		if !manual && mc.State.DuplicateFallback && mc.State.CurrentImage.ID != "" && mc.State.CurrentImage.ID == mc.State.CurrentID {
			if _, ok := mc.Store.GetByID(mc.State.CurrentID); ok {
				log.Debugf("[Monitor %d] No distinct image yet. Keeping current duplicate.", mc.ID)
				return
			}
		}
		log.Printf("[Monitor %d] Only images already shown on other monitors are available. Showing duplicate until more images arrive.", mc.ID)
		for _, fb := range duplicateFallbacks {
			mc.ClaimImage(mc.ID, fb.id, true)
			mc.State.DuplicateFallback = true
			if mc.showImage(fb.id, fb.img) {
				return
			}
		}
		return
	}

	log.Printf("[Monitor %d] All images in shuffle list are blocked or missing. Waiting for fetch...", mc.ID)
	mc.State.WaitingForImages = true
	mc.State.ManualRecovery = manual
}

// showImage applies img and, if successful, records id as the current image for this monitor.
func (mc *MonitorController) showImage(id string, img provider.Image) bool {
	if !mc.applyImage(img) {
		return false
	}

	mc.State.CurrentID = id
	mc.State.History = append(mc.State.History, id)

	// Cap History (Resource Management)
	if len(mc.State.History) > 100 {
		mc.State.History = mc.State.History[1:]
	}

	return true
}

// reconcileShuffle updates ShuffleIDs to match bucketIDs without resetting RandomPos
// whenever new images arrive (including at the cache size cap when old images are evicted).
func (mc *MonitorController) reconcileShuffle(bucketIDs []string) {
	if len(mc.State.ShuffleIDs) == 0 {
		log.Debugf("[Monitor %d] Shuffle full rebuild (Bucket: %d, Current: 0).", mc.ID, len(bucketIDs))
		mc.rebuildShuffle(bucketIDs)
		return
	}

	bucketSet := make(map[string]bool, len(bucketIDs))
	for _, id := range bucketIDs {
		bucketSet[id] = true
	}

	existing := make(map[string]bool, len(mc.State.ShuffleIDs))
	removed := 0
	for _, id := range mc.State.ShuffleIDs {
		existing[id] = true
		if !bucketSet[id] {
			removed++
		}
	}

	var newIDs []string
	for _, id := range bucketIDs {
		if !existing[id] {
			newIDs = append(newIDs, id)
		}
	}

	switch {
	case removed == 0 && len(newIDs) == 0:
		return
	case removed == 0 && len(newIDs) > 0:
		mc.growShuffle(bucketIDs)
	case removed > 0 && len(newIDs) == 0:
		log.Debugf("[Monitor %d] Shuffle full rebuild (Bucket: %d, Current: %d).", mc.ID, len(bucketIDs), len(mc.State.ShuffleIDs))
		mc.rebuildShuffle(bucketIDs)
	default:
		pos := mc.State.RandomPos
		if pos > len(mc.State.ShuffleIDs) {
			pos = len(mc.State.ShuffleIDs)
		}
		seen := make(map[string]bool, len(bucketIDs))
		played := make([]string, 0, pos)
		for _, id := range mc.State.ShuffleIDs[:pos] {
			if bucketSet[id] && !seen[id] {
				seen[id] = true
				played = append(played, id)
			}
		}
		unplayed := make([]string, 0, len(mc.State.ShuffleIDs)-pos)
		for _, id := range mc.State.ShuffleIDs[pos:] {
			if bucketSet[id] && !seen[id] {
				seen[id] = true
				unplayed = append(unplayed, id)
			}
		}
		toAdd := make([]string, 0, len(newIDs))
		for _, id := range newIDs {
			if !seen[id] {
				seen[id] = true
				toAdd = append(toAdd, id)
			}
		}
		merged := insertRandomlyIntoUnplayed(unplayed, toAdd)
		mc.State.RandomPos = len(played)
		mc.State.ShuffleIDs = append(played, merged...)
		log.Debugf("[Monitor %d] Incremental swap shuffle: pruned %d evicted, inserted %d new images (Pos: %d, Total: %d)",
			mc.ID, removed, len(newIDs), mc.State.RandomPos, len(mc.State.ShuffleIDs))
	}
}

// rebuildShuffle performs a full shuffle of all IDs and resets position to 0.
// Used on: initial build, deck exhaustion, pool shrinkage.
func (mc *MonitorController) resolveRotationGroupsForShuffle(ids []string, mode RotationBalanceMode) map[string]string {
	if len(ids) <= 1 || mode == RotationBalanceUnweighted {
		return nil
	}
	if mc.Store != nil {
		if gs, ok := mc.Store.(interface {
			RotationGroupsForIDs([]string, RotationBalanceMode) map[string]string
		}); ok {
			return gs.RotationGroupsForIDs(ids, mode)
		}
		if mode == RotationBalanceSource {
			if ps, ok := mc.Store.(interface {
				ProvidersForIDs([]string) map[string]string
			}); ok {
				return ps.ProvidersForIDs(ids)
			}
		}
		if mode == RotationBalanceQuery {
			out := make(map[string]string, len(ids))
			for _, id := range ids {
				if img, ok := mc.Store.GetByID(id); ok {
					out[id] = effectiveImageRotationGroupKey(img, RotationBalanceQuery)
				} else {
					out[id] = inferProviderFromID(id)
				}
			}
			return out
		}
	}
	out := make(map[string]string, len(ids))
	for _, id := range ids {
		out[id] = inferProviderFromID(id)
	}
	return out
}

func buildProviderBalancedDeck(ids []string, provByID map[string]string) []string {
	n := len(ids)
	if n <= 1 {
		out := make([]string, n)
		copy(out, ids)
		return out
	}

	groups := make(map[string][]string)
	provs := make([]string, 0, 8)
	maxLen := 0
	for _, id := range ids {
		p := provByID[id]
		if _, exists := groups[p]; !exists {
			provs = append(provs, p)
		}
		groups[p] = append(groups[p], id)
		if len(groups[p]) > maxLen {
			maxLen = len(groups[p])
		}
	}

	if len(provs) <= 1 {
		shuffled := make([]string, n)
		copy(shuffled, ids)
		rand.Shuffle(n, func(i, j int) {
			shuffled[i], shuffled[j] = shuffled[j], shuffled[i]
		})
		return shuffled
	}

	for _, p := range provs {
		g := groups[p]
		rand.Shuffle(len(g), func(i, j int) {
			g[i], g[j] = g[j], g[i]
		})
	}

	type roundItem struct {
		prov string
		id   string
	}
	deck := make([]string, 0, n)
	lastProv := ""
	round := make([]roundItem, 0, len(provs))

	for r := 0; r < maxLen; r++ {
		round = round[:0]
		for _, p := range provs {
			if r < len(groups[p]) {
				round = append(round, roundItem{prov: p, id: groups[p][r]})
			}
		}
		rand.Shuffle(len(round), func(i, j int) {
			round[i], round[j] = round[j], round[i]
		})
		if len(round) > 1 && len(deck) > 0 && round[0].prov == lastProv {
			for k := 1; k < len(round); k++ {
				if round[k].prov != lastProv {
					round[0], round[k] = round[k], round[0]
					break
				}
			}
		}
		for _, item := range round {
			deck = append(deck, item.id)
		}
		lastProv = round[len(round)-1].prov
	}
	return deck
}

func (mc *MonitorController) rebuildShuffle(ids []string) {
	mode := RotationBalanceSource
	if mc.cfg != nil {
		mode = mc.cfg.GetRotationBalanceMode()
	}
	mc.State.ShuffleIDs = buildProviderBalancedDeck(ids, mc.resolveRotationGroupsForShuffle(ids, mode))
	mc.State.RandomPos = 0
	mc.State.CyclePrefetchTriggered = false
}

// insertRandomlyIntoUnplayed scatters newIDs into unplayed at uniformly random
// positions while preserving the exact relative subsequence order of existing
// unplayed items.
func insertRandomlyIntoUnplayed(unplayed, newIDs []string) []string {
	res := make([]string, len(unplayed), len(unplayed)+len(newIDs))
	copy(res, unplayed)
	if len(newIDs) == 0 {
		return res
	}

	toInsert := make([]string, len(newIDs))
	copy(toInsert, newIDs)
	rand.Shuffle(len(toInsert), func(i, j int) {
		toInsert[i], toInsert[j] = toInsert[j], toInsert[i]
	})

	for _, id := range toInsert {
		//nolint:gosec // intentional weak rand for non-cryptographic wallpaper shuffle
		idx := rand.Intn(len(res) + 1)
		res = append(res, "")
		copy(res[idx+1:], res[idx:])
		res[idx] = id
	}
	return res
}

// growShuffle incrementally inserts newly arrived images into the unplayed
// portion of the deck. This preserves both the current playback position and
// the relative order of existing unplayed items while preventing provider clustering.
func (mc *MonitorController) growShuffle(bucketIDs []string) {
	// Build set of IDs already in the shuffle deck
	existing := make(map[string]bool, len(mc.State.ShuffleIDs))
	for _, id := range mc.State.ShuffleIDs {
		existing[id] = true
	}

	// Collect new IDs not yet in the deck
	var newIDs []string
	for _, id := range bucketIDs {
		if !existing[id] {
			newIDs = append(newIDs, id)
		}
	}

	if len(newIDs) == 0 {
		return
	}

	pos := mc.State.RandomPos
	if pos > len(mc.State.ShuffleIDs) {
		pos = len(mc.State.ShuffleIDs)
	}
	played := mc.State.ShuffleIDs[:pos]
	unplayed := mc.State.ShuffleIDs[pos:]

	merged := insertRandomlyIntoUnplayed(unplayed, newIDs)
	nextDeck := make([]string, 0, len(played)+len(merged))
	nextDeck = append(nextDeck, played...)
	nextDeck = append(nextDeck, merged...)
	mc.State.ShuffleIDs = nextDeck

	log.Debugf("[Monitor %d] Incremental shuffle: inserted %d new images into unplayed deck (Pos: %d, Total: %d)",
		mc.ID, len(newIDs), mc.State.RandomPos, len(mc.State.ShuffleIDs))
}

func (mc *MonitorController) getEligibleBucketIDs(resKey string) []string {
	rawIDs := mc.Store.GetIDsForResolution(resKey)
	if len(rawIDs) == 0 || mc.cfg == nil {
		return rawIDs
	}
	monKey := mc.Monitor.DeviceKey()
	scoped, disallowed := mc.cfg.DisallowedQueriesForMonitor(monKey)
	if !scoped || len(disallowed) == 0 {
		return rawIDs
	}
	if qf, ok := mc.Store.(interface {
		FilterIDsExcludingQueries(ids []string, disallowed map[string]bool) []string
	}); ok {
		return qf.FilterIDsExcludingQueries(rawIDs, disallowed)
	}
	eligible := make([]string, 0, len(rawIDs))
	for _, id := range rawIDs {
		img, ok := mc.Store.GetByID(id)
		if !ok || !disallowed[img.SourceQueryID] {
			eligible = append(eligible, id)
		}
	}
	return eligible
}

func (mc *MonitorController) updateShuffle() {
	log.Debugf("[Monitor %d] Updating shuffle state...", mc.ID)
	width, height := mc.Monitor.Rect.Dx(), mc.Monitor.Rect.Dy()
	resKey := fmt.Sprintf("%dx%d", width, height)

	// Get current active bucket (filtered by per-display query targeting)
	bucketIDs := mc.getEligibleBucketIDs(resKey)

	// Rebuild shuffle with new config state and synchronize filter/update tracking
	// so the next manual/automatic rotation skips redundant O(N) reconcileShuffle scans.
	mc.rebuildShuffle(bucketIDs)
	mc.pendingUpdate = false
	if mc.cfg != nil {
		mc.lastQueryFilterEpoch = mc.cfg.GetQueryFilterEpoch()
	}

	// Note: We do NOT force a wallpaper change here (CmdNext) to avoid jarring the user.
	// The next automatic or manual change will pick from the new order.
}

func (mc *MonitorController) prev() {
	if len(mc.State.History) <= 1 {
		return // Nothing to go back to
	}
	// Pop current
	mc.State.History = mc.State.History[:len(mc.State.History)-1]
	// Current is now last element
	prevID := mc.State.History[len(mc.State.History)-1]
	mc.State.CurrentID = prevID

	// BACKTRACKING FIX:
	// We must also step back in our shuffle list (RandomPos) so that the next "Next"
	// call returns us to where we were, rather than skipping ahead.
	// We use modulo arithmetic to handle wrapping safely, though typically
	// prev() implies we have history.
	// RandomPos points to the *next* item to be shown.
	// So if we go back, we decrement it.
	if len(mc.State.ShuffleIDs) > 0 {
		mc.State.RandomPos--
		if mc.State.RandomPos < 0 {
			mc.State.RandomPos = len(mc.State.ShuffleIDs) - 1
			mc.State.CyclePrefetchTriggered = true
		}
	}

	if img, ok := mc.Store.GetByID(prevID); ok {
		mc.applyImage(img)
	}
}

func (mc *MonitorController) deleteCurrent() {
	img := mc.State.CurrentImage
	if img.ID == "" {
		return
	}
	mc.clearTuningCache()
	log.Printf("[Monitor %d] Deleting image %s", mc.ID, img.ID)
	// 1. Mark as blocked/deleted in store
	mc.Store.Remove(img.ID)
	// 2. Add to avoid set (including upstream SourceID provenance when present)
	if mc.cfg != nil {
		mc.cfg.AddToAvoidSet(img.ID)
		if srcID := img.EffectiveSourceID(); srcID != "" && srcID != img.ID {
			mc.cfg.AddToAvoidSet(srcID)
		}
	}

	// 3. Move to next
	mc.next(true)
}

func (mc *MonitorController) toggleFavorite() {
	img := mc.State.CurrentImage
	if img.ID == "" {
		return
	}
	if mc.OnFavoriteRequest != nil {
		// CRITICAL: Run outside mc.mu.Lock() scope via goroutine.
		// ToggleFavorite iterates all monitors and acquires mc.mu.RLock(),
		// which would deadlock if called synchronously (same goroutine holds mc.mu.Lock).
		go mc.OnFavoriteRequest(img)
	}
}

func (mc *MonitorController) syncState() {
	log.Debugf("[Monitor %d] Syncing state from store...", mc.ID)
	if mc.State.CurrentID == "" {
		return
	}

	if img, ok := mc.Store.GetByID(mc.State.CurrentID); ok {
		log.Debugf("[Monitor %d] Metadata updated for %s (Favorited: %v)", mc.ID, img.ID, img.IsFavorited)
		mc.State.CurrentImage = img
		if mc.OnHUDStateChanged != nil {
			go mc.OnHUDStateChanged()
		}
	}
}

func (mc *MonitorController) applyImage(img provider.Image) bool {
	if mc.tuningCacheID != "" && mc.tuningCacheID != img.ID {
		mc.clearTuningCache()
	}
	// Determine resolution-specific path
	path := img.FilePath
	if len(img.DerivativePaths) > 0 {
		// Try to find exact match for this monitor's resolution
		resKey := fmt.Sprintf("%dx%d", mc.Monitor.Rect.Dx(), mc.Monitor.Rect.Dy())
		if p, ok := img.DerivativePaths[resKey]; ok {
			path = p
			log.Debugf("[Monitor %d] Found exact resolution match: %s", mc.ID, resKey)
		} else if p, ok := img.DerivativePaths["primary"]; ok {
			path = p
			log.Debugf("[Monitor %d] Using primary fallback path", mc.ID)
		}
	}

	if path == "" {
		log.Printf("[ERROR] [Monitor %d] Cannot apply image %s: Path is empty (Derivatives: %v)", mc.ID, img.ID, img.DerivativePaths)
		if mc.ClaimImage != nil {
			mc.ClaimImage(mc.ID, mc.State.CurrentImage.ID, true)
		}
		return false
	}

	// Check if file physically exists before calling OS to avoid generic errors
	if _, err := mc.os.Stat(path); err != nil {
		if os.IsNotExist(err) {
			log.Printf("[Monitor %d] ERROR: Wallpaper file missing: %s. Metadata is stale. Requesting refetch...", mc.ID, path)
			// Clear local metadata that is proven stale so it's not chosen again
			mc.Store.ClearDerivatives(img.ID)
			if mc.OnFetchRequest != nil {
				mc.OnFetchRequest()
			}
		} else {
			log.Printf("[Monitor %d] ERROR: Cannot stat wallpaper file %s: %v", mc.ID, path, err)
		}
		// next() may already have claimed img.ID; point the record back at
		// what is actually still on screen.
		if mc.ClaimImage != nil {
			mc.ClaimImage(mc.ID, mc.State.CurrentImage.ID, true)
		}
		return false
	}

	// Keep the cross-monitor record current for every path that applies an
	// image (Prev, favorites, re-tuning), not just next().
	prev := mc.State.CurrentImage
	if mc.ClaimImage != nil && img.ID != "" {
		mc.ClaimImage(mc.ID, img.ID, true)
	}

	mc.State.CurrentImage = img
	mc.State.CurrentImage.FilePath = path // Ensure state reflects actual file used

	setStart := time.Now()
	log.Printf("[Monitor %d] Setting wallpaper: %s", mc.ID, path)
	if err := mc.os.SetWallpaper(path, mc.ID); err != nil {
		log.Printf("[ERROR] [Monitor %d] Failed to set wallpaper: %v", mc.ID, err)
		// The previous image is still on screen. Keep CurrentImage and the
		// cross-monitor record pointing at it, so a failed duplicate is
		// retried and other monitors aren't kept away from an unshown image.
		mc.State.CurrentImage = prev
		if mc.ClaimImage != nil {
			mc.ClaimImage(mc.ID, prev.ID, true)
		}
		return false
	}
	log.Debugf("[Monitor %d] OS SetWallpaper completed in %dms", mc.ID, time.Since(setStart).Milliseconds())
	mc.Store.MarkSeen(path)

	if mc.OnWallpaperChanged != nil {
		log.Debugf("[Monitor %d] Triggering async UI refresh for %s", mc.ID, path)
		mc.OnWallpaperChanged(img, mc.ID)
	}
	return true
}

// reprocessWithTuning updates the tuning options on the current image, re-runs FitImage,
// and sets the resulting derivative as the wallpaper.
// When invoked from mc.Run() (mc.actorLocked == true), it snapshots deep-copied state under mc.mu,
// releases mc.mu across heavy image decode / FitImage / disk I/O / OS SetWallpaper so concurrent
// readers (SnapshotHUDMonitors, tray menu, MCP) never stall, and re-acquires mc.mu to commit results.
func (mc *MonitorController) reprocessWithTuning(opts provider.TuningOptions) bool {
	img := cloneImage(mc.State.CurrentImage)
	if img.ID == "" {
		log.Printf("[Monitor %d] Cannot reprocess tuning: no current image", mc.ID)
		return false
	}

	log.Printf("[Monitor %d] Reprocessing with tuning %v for image %s", mc.ID, opts, img.ID)

	width, height := mc.Monitor.Rect.Dx(), mc.Monitor.Rect.Dy()
	resKey := fmt.Sprintf("%dx%d", width, height)

	// 1. Prepare updated tuning on our private image clone without mutating mc.State.CurrentImage
	// prematurely before FitImage / Save / SetWallpaper actually finish applying it.
	if img.Tuning == nil {
		img.Tuning = make(map[string]provider.TuningOptions)
	}
	defaultOpts := provider.TuningOptions{Anchor: provider.AnchorAuto}
	if opts == defaultOpts {
		delete(img.Tuning, resKey)
	} else {
		img.Tuning[resKey] = opts
	}

	now := time.Now()
	mc.evictExpiredTuningCache(now)
	var srcImg image.Image
	if mc.tuningCacheImg != nil && mc.tuningCacheID == img.ID {
		srcImg = mc.tuningCacheImg
		mc.tuningCacheAt = now
	}

	canUnlock := mc.actorLocked
	reLocked := false
	relock := func() {
		if canUnlock && !reLocked {
			mc.mu.Lock()
			mc.actorLocked = true
			reLocked = true
		}
	}
	if canUnlock {
		mc.actorLocked = false
		mc.mu.Unlock()
		defer relock()
	}

	mc.Store.SetTuningOptions(img.ID, resKey, opts)
	if mc.cfg != nil {
		mc.cfg.SetImageTuning(img.ID, resKey, opts)
	}

	// 2. Open and decode master when not already in the <= 24 MP lossless cache
	decodedFromDisk := false
	if srcImg == nil {
		masterPath, err := mc.resolveTuningMasterPath(img, resKey)
		if err != nil {
			log.Printf("[ERROR] [Monitor %d] Master file missing for %s: %v", mc.ID, img.ID, err)
			if mc.OnFetchRequest != nil {
				mc.OnFetchRequest()
			}
			return false
		}

		var openErr error
		srcImg, openErr = imaging.Open(masterPath)
		if openErr != nil {
			log.Printf("[ERROR] [Monitor %d] Failed to open master: %v", mc.ID, openErr)
			return false
		}
		decodedFromDisk = true
	}

	// 3. Re-run FitImage with new tuning (outside mc.mu when running in actor loop)
	ctx := context.Background()
	virtualFramed := false
	virtualMatted := false
	ctx = context.WithValue(ctx, provider.VirtualFramedKey, &virtualFramed)
	ctx = context.WithValue(ctx, provider.VirtualMattedKey, &virtualMatted)
	ctx = context.WithValue(ctx, provider.ProviderIDKey, framingProviderForImage(img))

	processedImg, err := mc.processor.FitImage(ctx, srcImg, width, height, opts)
	if err != nil {
		log.Printf("[ERROR] [Monitor %d] FitImage failed with tuning %v: %v", mc.ID, opts, err)
		return false
	}

	// Keep the UI sync state fresh by tracking if VirtualFramer actually framed/matted it
	if img.ProcessingFlags == nil {
		img.ProcessingFlags = make(map[string]bool)
	}
	if virtualFramed {
		img.ProcessingFlags["VirtualFramed:"+resKey] = true
		if virtualMatted {
			img.ProcessingFlags["VirtualMatted:"+resKey] = true
		} else {
			delete(img.ProcessingFlags, "VirtualMatted:"+resKey)
		}
	} else {
		delete(img.ProcessingFlags, "VirtualFramed:"+resKey)
		delete(img.ProcessingFlags, "VirtualMatted:"+resKey)
	}
	if flagStore, ok := mc.Store.(interface {
		SetVirtualFramingFlags(id string, resKey string, framed, matted bool) bool
	}); ok {
		flagStore.SetVirtualFramingFlags(img.ID, resKey, virtualFramed, virtualMatted)
	}

	// 4. Determine derivative path and overwrite in-place preserving format
	// (.png stays lossless .png; .jpg/.jpeg stays Q95 .jpg/.jpeg).
	derivPath := ""
	if p, ok := img.DerivativePaths[resKey]; ok && p != "" {
		derivPath = p
	} else if p, ok := img.DerivativePaths["primary"]; ok && p != "" {
		derivPath = p
	}
	if derivPath == "" {
		log.Printf("[ERROR] [Monitor %d] No derivative path found for %s", mc.ID, resKey)
		return false
	}

	// Remove old derivative before writing new one (and write via saveImageAtomic)
	// so macOS/APFS always allocates a new filesystem inode and bypasses file-level caching.
	_ = os.Remove(derivPath)

	if err := saveImageAtomic(context.Background(), processedImg, derivPath); err != nil {
		log.Printf("[ERROR] [Monitor %d] Failed to save derivative: %v", mc.ID, err)
		return false
	}
	now = time.Now()
	_ = os.Chtimes(derivPath, now, now)

	// Keep any canonical Favorites/source sibling derivative on disk pixel-synchronized
	// from this single FitImage render so switching sources never shows a stale unframed copy.
	if sibStore, ok := mc.Store.(interface {
		GetCanonicalSiblingDerivativePaths(id, resKey, excludePath string) []string
	}); ok {
		for _, sibPath := range sibStore.GetCanonicalSiblingDerivativePaths(img.ID, resKey, derivPath) {
			if strings.EqualFold(filepath.Ext(sibPath), filepath.Ext(derivPath)) {
				_ = os.Remove(sibPath)
				if err := saveImageAtomic(context.Background(), processedImg, sibPath); err == nil {
					_ = os.Chtimes(sibPath, now, now)
				}
			}
		}
	}

	// 5. Set wallpaper (still serialized on mc.Run()'s single actor goroutine)
	setOK := true
	if err := mc.os.SetWallpaper(derivPath, mc.ID); err != nil {
		log.Printf("[ERROR] [Monitor %d] Failed to set wallpaper: %v", mc.ID, err)
		setOK = false
	}

	// 6. Re-acquire mc.mu to commit lossless tuning cache and final CurrentImage metadata
	// only if the monitor hasn't transitioned to a different image or FocusMode while unlocked.
	relock()
	if mc.State.FocusMode || mc.State.CurrentImage.ID != img.ID {
		return setOK
	}
	if decodedFromDisk && srcImg != nil {
		b := srcImg.Bounds()
		if shouldCacheTuningMaster(b.Dx(), b.Dy()) {
			mc.tuningCacheID = img.ID
			mc.tuningCacheImg = srcImg
			mc.tuningCacheAt = time.Now()
		} else {
			mc.clearTuningCache()
		}
	}
	mc.State.CurrentImage = cloneImage(img)

	// 7. Refresh tray menu
	if mc.OnWallpaperChanged != nil {
		mc.OnWallpaperChanged(img, mc.ID)
	}
	return setOK
}

func (mc *MonitorController) resolveTuningMasterPath(img provider.Image, resKey string) (string, error) {
	if mc.fm != nil {
		if masterPath, err := mc.fm.ResolveMasterPath(img.ID); err == nil {
			return masterPath, nil
		}
	}
	if img.FilePath != "" &&
		img.FilePath != img.DerivativePaths[resKey] &&
		img.FilePath != img.DerivativePaths["primary"] &&
		fileExistsRegular(img.FilePath) {
		return img.FilePath, nil
	}
	return "", os.ErrNotExist
}

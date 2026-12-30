package controller

import (
	"image"
	"sync"
	"time"

	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/core/hudrender"
	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/core/keymap"
	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/core/minimap"
	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/native"
)

const (
	DefaultIdleTimeout     = 3500 * time.Millisecond
	countdownTickStep      = 100 * time.Millisecond
	externalBusyPollStep   = 50 * time.Millisecond
	pendingImageSyncWindow = 1500 * time.Millisecond
)

type pendingImageTransition struct {
	prevImageID string
	deadline    time.Time
}

// Controller is the pure-Go state machine coordinating Quick Bar (Stage 2) HUD sessions,
// multi-display ALL -> #1 -> #2 -> ALL targeting, optimistic state updates, and countdown lifecycle.
type Controller struct {
	mu          sync.Mutex
	host        native.HostAdapter
	wp          native.WallpaperPort
	clock       native.Clock
	idleTimeout time.Duration

	active           bool
	processing       bool
	vm               native.HUDViewModel
	monitors         []native.MonitorSnapshot
	pendingImageSync map[int]pendingImageTransition
	openedAt         time.Time
	deadline         time.Time
	tickTimer        native.Timer
	sessionID        uint64
}

// New constructs a Controller wired strictly to pure-Go ports.
func New(host native.HostAdapter, wp native.WallpaperPort, clk native.Clock) *Controller {
	if clk == nil {
		clk = native.RealClock{}
	}
	return &Controller{
		host:        host,
		wp:          wp,
		clock:       clk,
		idleTimeout: DefaultIdleTimeout,
	}
}

// SetIdleTimeout updates the Quick Bar HUD idle auto-close timeout.
// Non-positive values reset to DefaultIdleTimeout.
func (c *Controller) SetIdleTimeout(d time.Duration) {
	if d <= 0 {
		d = DefaultIdleTimeout
	}
	c.mu.Lock()
	c.idleTimeout = d
	c.mu.Unlock()
}

func (c *Controller) processingStatusText() string {
	if c.wp != nil {
		if txt := c.wp.ProcessingStatusText(); txt != "" {
			return txt
		}
	}
	return hudrender.DefaultProcessingFallback
}

func defaultTargetForMonitors(snaps []native.MonitorSnapshot) int {
	if len(snaps) == 1 {
		return snaps[0].ID
	}
	return -1
}

func (c *Controller) isAllDisplaysMultiLocked() bool {
	return len(c.monitors) > 1 && c.vm.TargetID == -1
}

func (c *Controller) isTargetFrameLockedLocked(target int) bool {
	for _, m := range c.monitors {
		if m.ID == target {
			return m.FrameActive && m.LockFrame
		}
	}
	return false
}

func buildMiniMapRects(snaps []native.MonitorSnapshot) []minimap.NormRect {
	mmInputs := make([]minimap.DisplayBounds, len(snaps))
	for i, s := range snaps {
		mmInputs[i] = minimap.DisplayBounds{ID: s.ID, Rect: s.Bounds}
	}
	return minimap.Normalize(mmInputs, hudrender.MiniMapWidth, hudrender.MiniMapHeight, 3)
}

func (c *Controller) executeOpenSessionBlockingTuningLocked(target int, isFrame bool, anchor int, statusTxt string) {
	if c.tickTimer != nil {
		c.tickTimer.Stop()
		c.tickTimer = nil
	}
	c.processing = true
	c.vm.OutOfRangeBump = false
	c.vm.Processing = true
	c.vm.StatusText = statusTxt
	c.vm.IdleFraction = 1.0
	sid := c.sessionID
	vmBusy := c.snapshotVMLocked()
	host := c.host
	wp := c.wp
	c.mu.Unlock()

	if host != nil {
		_ = host.UpdateHUD(vmBusy)
	}

	applied := false
	if wp != nil {
		if isFrame {
			applied = wp.ToggleVirtualFrameAndWait(target)
		} else {
			applied = wp.SetCropAnchorAndWait(target, anchor)
		}
	}

	c.mu.Lock()
	if !c.active || c.sessionID != sid {
		c.processing = false
		c.mu.Unlock()
		return
	}
	c.processing = false
	c.vm.Processing = false
	c.vm.StatusText = ""
	if applied {
		if wp != nil {
			wp.RecordQuickBarAction()
		}
		if isFrame {
			c.applyOptimisticActionLocked(keymap.ActionFrame, target)
		} else {
			c.applyOptimisticAnchorLocked(target, anchor)
		}
	}
	vmDone := c.resetTimerLocked()
	c.mu.Unlock()

	if host != nil {
		_ = host.UpdateHUD(vmDone)
	}
}

// OnStage2Trigger toggles the stationary cursor-monitor Quick Bar HUD pill open or closed.
// On 2+ displays, the pill opens targeting ALL (-1); on 1 display, it opens targeting #1.
// If the HUD is already open on another display and the user moved their pointer to a different
// monitor before summoning, it seamlessly relocates the HUD onto the pointer's current display.
// If an external blocking tuning operation is already running when summoned, the HUD opens in
// its "Processing, please wait..." mode and transitions to interactive once processing finishes.
func (c *Controller) OnStage2Trigger() {
	c.mu.Lock()
	if c.processing {
		c.mu.Unlock()
		return
	}
	wp := c.wp
	host := c.host
	if c.active {
		if len(c.monitors) <= 1 || host == nil {
			c.closeLocked()
			c.mu.Unlock()
			return
		}
		prevSpawnID := c.vm.SpawnMonitorID
		prevSid := c.sessionID
		monitorsCopy := append([]native.MonitorSnapshot(nil), c.monitors...)
		c.mu.Unlock()

		cursor, hasCursor, rawLabels := host.CursorAndGridLabels()
		focusActive := wp != nil && wp.IsFocusModeActive()
		newSpawnID, newSpawnBounds := resolveCursorMonitor(cursor, hasCursor, monitorsCopy)

		c.mu.Lock()
		if c.processing || !c.active || c.sessionID != prevSid {
			c.mu.Unlock()
			return
		}
		if newSpawnID == prevSpawnID {
			c.closeLocked()
			c.mu.Unlock()
			return
		}
		c.vm.SpawnMonitorID = newSpawnID
		c.vm.SpawnBounds = newSpawnBounds
		c.vm.TargetID = defaultTargetForMonitors(c.monitors)
		c.vm.FocusModeActive = focusActive
		c.vm.OutOfRangeBump = false
		c.vm.GridLabels = keymap.SanitizeGridLabels(rawLabels)
		c.syncViewModelForTargetLocked()
		vmCopy := c.resetTimerLocked()
		sid := c.sessionID
		c.mu.Unlock()

		if err := host.ArmStage2AndShowHUD(vmCopy); err != nil {
			c.mu.Lock()
			if c.sessionID == sid && c.active {
				c.closeLocked()
			}
			c.mu.Unlock()
		}
		return
	}
	c.mu.Unlock()

	if wp == nil || host == nil {
		return
	}
	// Snapshot engine/OS/UI state outside Controller.mu so c.mu never nests over
	// wp.monMu, mc.mu, Win32 layout queries, or Fyne theme reads.
	snaps := wp.SnapshotHUDMonitors()
	if len(snaps) == 0 {
		return
	}
	cursor, hasCursor, rawLabels := host.CursorAndGridLabels()
	darkTheme := wp.IsDarkTheme()
	focusActive := wp.IsFocusModeActive()
	askChilliAllowed := wp.IsAskChilliAllowed()
	showLabels := wp.ShouldShowQuickBarLabels()
	zoneHeaders, allHint, spaceLbl := wp.QuickBarLabels()
	externalBusy := wp.IsTuningBusy()
	statusTxt := ""
	if externalBusy {
		statusTxt = c.processingStatusText()
	}
	spawnID, spawnBounds := resolveCursorMonitor(cursor, hasCursor, snaps)

	c.mu.Lock()
	if c.processing {
		c.mu.Unlock()
		return
	}
	if c.active {
		c.closeLocked()
		c.mu.Unlock()
		return
	}

	now := c.clock.Now()
	c.sessionID++
	c.active = true
	c.processing = externalBusy
	c.monitors = snaps
	clear(c.pendingImageSync)
	c.openedAt = now
	c.deadline = now.Add(c.idleTimeout)
	c.vm = native.HUDViewModel{
		Visible:          true,
		DarkTheme:        darkTheme,
		FocusModeActive:  focusActive,
		AskChilliAllowed: askChilliAllowed,
		ShowZoneLabels:   showLabels,
		ZoneHeaders:      zoneHeaders,
		AllDisplaysHint:  allHint,
		SpaceLabel:       spaceLbl,
		SpawnMonitorID:   spawnID,
		SpawnBounds:      spawnBounds,
		TargetID:         defaultTargetForMonitors(snaps),
		Monitors:         append([]native.MonitorSnapshot(nil), snaps...),
		MiniMapRects:     buildMiniMapRects(snaps),
		GridLabels:       keymap.SanitizeGridLabels(rawLabels),
		Processing:       externalBusy,
		StatusText:       statusTxt,
		IdleFraction:     1.0,
		IdleRemaining:    c.idleTimeout,
	}
	c.syncViewModelForTargetLocked()
	vmCopy := c.snapshotVMLocked()
	sid := c.sessionID
	if externalBusy {
		c.scheduleExternalBusyPollLocked(sid)
	} else {
		c.scheduleTickLocked(sid)
	}
	c.mu.Unlock()

	if err := host.ArmStage2AndShowHUD(vmCopy); err != nil {
		c.mu.Lock()
		if c.sessionID == sid {
			c.processing = false
			c.vm.Processing = false
			c.vm.StatusText = ""
			if c.active {
				c.closeLocked()
			}
		}
		c.mu.Unlock()
	}
}

func (c *Controller) scheduleExternalBusyPollLocked(sid uint64) {
	if c.tickTimer != nil {
		c.tickTimer.Stop()
	}
	c.tickTimer = c.clock.AfterFunc(externalBusyPollStep, func() {
		c.onExternalBusyPoll(sid)
	})
}

func (c *Controller) onExternalBusyPoll(sid uint64) {
	c.mu.Lock()
	if !c.active || !c.processing || c.sessionID != sid {
		c.mu.Unlock()
		return
	}
	wp := c.wp
	host := c.host
	c.mu.Unlock()

	if wp != nil && wp.IsTuningBusy() {
		c.mu.Lock()
		if c.active && c.processing && c.sessionID == sid {
			c.scheduleExternalBusyPollLocked(sid)
		}
		c.mu.Unlock()
		return
	}

	var freshSnaps []native.MonitorSnapshot
	var focusActive bool
	if wp != nil {
		freshSnaps = wp.SnapshotHUDMonitors()
		focusActive = wp.IsFocusModeActive()
	}

	c.mu.Lock()
	if !c.active || !c.processing || c.sessionID != sid {
		c.mu.Unlock()
		return
	}
	if len(freshSnaps) > 0 {
		c.monitors = freshSnaps
		c.vm.MiniMapRects = buildMiniMapRects(freshSnaps)
		c.clampTargetsLocked()
	}
	c.vm.FocusModeActive = focusActive
	c.processing = false
	c.vm.Processing = false
	c.vm.StatusText = ""
	c.syncViewModelForTargetLocked()
	vmDone := c.resetTimerLocked()
	c.mu.Unlock()

	if host != nil {
		_ = host.UpdateHUD(vmDone)
	}
}

// OnStage2Key handles a single key press while the Quick Bar HUD is active.
func (c *Controller) OnStage2Key(key keymap.PhysicalKey) {
	c.mu.Lock()
	if !c.active || c.processing {
		c.mu.Unlock()
		return
	}
	if len(c.pendingImageSync) > 0 && c.wp != nil {
		sid := c.sessionID
		wp := c.wp
		c.mu.Unlock()

		freshSnaps := wp.SnapshotHUDMonitors()

		c.mu.Lock()
		if !c.active || c.processing || c.sessionID != sid {
			c.mu.Unlock()
			return
		}
		c.reconcilePendingImageSyncLocked(freshSnaps, c.clock.Now())
	}
	if c.wp != nil && c.wp.IsTuningBusy() {
		c.mu.Unlock()
		return
	}

	c.vm.OutOfRangeBump = false
	target := c.vm.TargetID

	// 1. Target switching (Tab / Shift+Tab / 0..9)
	switch key {
	case keymap.KeyTab:
		c.cycleTargetLocked(+1)
		vmCopy := c.resetTimerLocked()
		c.mu.Unlock()
		if c.host != nil {
			_ = c.host.UpdateHUD(vmCopy)
		}
		return
	case keymap.KeyShiftTab:
		c.cycleTargetLocked(-1)
		vmCopy := c.resetTimerLocked()
		c.mu.Unlock()
		if c.host != nil {
			_ = c.host.UpdateHUD(vmCopy)
		}
		return
	}

	if d, isDigit := keymap.DigitForKey(key); isDigit {
		if d == 0 {
			c.vm.TargetID = defaultTargetForMonitors(c.monitors)
		} else if d <= len(c.monitors) {
			c.vm.TargetID = c.monitors[d-1].ID
		} else {
			c.vm.OutOfRangeBump = true
		}
		c.syncViewModelForTargetLocked()
		vmCopy := c.resetTimerLocked()
		c.mu.Unlock()
		if c.host != nil {
			_ = c.host.UpdateHUD(vmCopy)
		}
		return
	}

	// 2. Positional 3x3 Crop Anchor + Auto (G) — silently disabled on ALL (2+ displays)
	if anchor, isCrop := keymap.CropAnchorForKey(key); isCrop {
		if c.isAllDisplaysMultiLocked() {
			c.mu.Unlock()
			return
		}
		focusActive := c.wp == nil || c.wp.IsFocusModeActive()
		if focusActive {
			vmCopy := c.resetTimerLocked()
			host := c.host
			c.mu.Unlock()
			if host != nil {
				_ = host.UpdateHUD(vmCopy)
			}
			return
		}
		statusTxt := c.processingStatusText()
		c.executeOpenSessionBlockingTuningLocked(target, false, anchor, statusTxt)
		return
	}

	// 3. Action keys (repeatable vs one-shot exit)
	action, exits := keymap.Stage2ActionForKey(key)
	if action == keymap.ActionNone {
		c.mu.Unlock()
		return
	}

	if action == keymap.ActionCommitClose {
		c.closeLocked()
		c.mu.Unlock()
		return
	}

	if action == keymap.ActionAskChilli {
		spawnBounds := c.vm.SpawnBounds
		wp := c.wp
		c.closeLocked()
		c.mu.Unlock()
		if wp != nil && wp.IsAskChilliAllowed() {
			wp.RecordQuickBarAction()
			wp.TriggerAskChilli(target, spawnBounds)
		}
		return
	}

	// Per-wallpaper actions are silently disabled (no red flash, no close) on ALL (2+ displays)
	if c.isAllDisplaysMultiLocked() {
		switch action {
		case keymap.ActionFrame, keymap.ActionFavorite, keymap.ActionBlock, keymap.ActionInfo:
			c.mu.Unlock()
			return
		}
	}

	if exits {
		wp := c.wp
		c.closeLocked()
		c.mu.Unlock()
		if wp != nil {
			wp.RecordQuickBarAction()
		}
		c.dispatchAction(action, target)
		return
	}

	if action == keymap.ActionFrame {
		if c.wp == nil || c.wp.IsFocusModeActive() || !c.wp.IsFrameToggleAllowed() {
			vmCopy := c.resetTimerLocked()
			host := c.host
			c.mu.Unlock()
			if host != nil {
				_ = host.UpdateHUD(vmCopy)
			}
			return
		}
		if c.isTargetFrameLockedLocked(target) {
			vmCopy := c.resetTimerLocked()
			host := c.host
			wp := c.wp
			c.mu.Unlock()
			wp.DispatchToggleVirtualFrame(target)
			if host != nil {
				_ = host.UpdateHUD(vmCopy)
			}
			return
		}
		statusTxt := c.processingStatusText()
		c.executeOpenSessionBlockingTuningLocked(target, true, 0, statusTxt)
		return
	}

	if action == keymap.ActionSync {
		sid := c.sessionID
		wp := c.wp
		host := c.host
		c.mu.Unlock()

		if wp != nil {
			wp.RecordQuickBarAction()
			wp.SyncMonitors()
			freshSnaps := wp.SnapshotHUDMonitors()
			focusActive := wp.IsFocusModeActive()
			c.mu.Lock()
			if !c.active || c.processing || c.sessionID != sid {
				c.mu.Unlock()
				return
			}
			if len(freshSnaps) == 0 {
				c.closeLocked()
				c.mu.Unlock()
				return
			}
			c.monitors = freshSnaps
			clear(c.pendingImageSync)
			c.vm.FocusModeActive = focusActive
			c.vm.MiniMapRects = buildMiniMapRects(freshSnaps)
			c.clampTargetsLocked()
			c.syncViewModelForTargetLocked()
			vmCopy := c.resetTimerLocked()
			c.mu.Unlock()
			if host != nil {
				_ = host.UpdateHUD(vmCopy)
			}
		}
		return
	}

	// Repeatable in-pill action: unlock immediately, dispatch wallpaper transition FIRST
	// with zero GDI/HUD wait, and refresh the optimistic HUD pill outside c.mu.
	wp := c.wp
	c.applyOptimisticActionLocked(action, target)
	vmCopy := c.resetTimerLocked()
	c.mu.Unlock()

	if wp != nil {
		wp.RecordQuickBarAction()
	}
	c.dispatchAction(action, target)
	if c.host != nil {
		_ = c.host.UpdateHUD(vmCopy)
	}
}

// OnOutsideClick dismisses the HUD immediately when the user clicks outside the pill.
func (c *Controller) OnOutsideClick() {
	c.mu.Lock()
	if c.active && !c.processing {
		c.closeLocked()
	}
	c.mu.Unlock()
}

// OnAppFocusChanged dismisses the HUD immediately on Alt+Tab / Cmd+Tab.
func (c *Controller) OnAppFocusChanged() {
	c.mu.Lock()
	if c.active && !c.processing {
		c.closeLocked()
	}
	c.mu.Unlock()
}

// Close forcefully disarms Stage 2 (used on service shutdown).
func (c *Controller) Close() {
	c.mu.Lock()
	c.sessionID++
	c.processing = false
	c.vm.Processing = false
	c.vm.StatusText = ""
	if c.active {
		c.closeLocked()
	}
	c.mu.Unlock()
}

func (c *Controller) dispatchAction(action keymap.ActionID, target int) {
	if c.wp == nil {
		return
	}
	focusActive := c.wp.IsFocusModeActive()

	switch action {
	case keymap.ActionFocusMode:
		if c.wp.IsFocusModeAllowed() {
			c.wp.ToggleFocusMode()
		}
	case keymap.ActionPreferences:
		c.wp.OpenSettings()
	case keymap.ActionNext:
		if !focusActive {
			c.wp.SetNextWallpaper(target)
		}
	case keymap.ActionPrev:
		if !focusActive {
			c.wp.SetPreviousWallpaper(target)
		}
	case keymap.ActionFavorite:
		if !focusActive {
			c.wp.TriggerFavorite(target)
		}
	case keymap.ActionBlock:
		if !focusActive {
			c.wp.DeleteCurrentImage(target)
		}
	case keymap.ActionPause:
		if !focusActive {
			c.wp.TogglePauseMonitor(target)
		}
	case keymap.ActionShuffle:
		if !focusActive {
			c.wp.TriggerShuffle(target)
		}
	case keymap.ActionInfo:
		if !focusActive && target >= 0 {
			c.wp.ViewCurrentImageOnWeb(target)
		}
	}
}

func (c *Controller) clampTargetsLocked() {
	if len(c.monitors) == 0 {
		return
	}
	spawnFound := false
	for _, m := range c.monitors {
		if m.ID == c.vm.SpawnMonitorID {
			c.vm.SpawnBounds = m.Bounds
			spawnFound = true
			break
		}
	}
	if !spawnFound {
		c.vm.SpawnMonitorID = c.monitors[0].ID
		c.vm.SpawnBounds = c.monitors[0].Bounds
	}

	if len(c.monitors) == 1 {
		c.vm.TargetID = c.monitors[0].ID
		return
	}
	if c.vm.TargetID < 0 {
		return
	}
	for _, m := range c.monitors {
		if m.ID == c.vm.TargetID {
			return
		}
	}
	c.vm.TargetID = -1
}

func (c *Controller) cycleTargetLocked(delta int) {
	n := len(c.monitors)
	if n <= 1 {
		return
	}
	// Ring: [ALL (-1), monitor[0], monitor[1], ..., monitor[n-1]]
	ringLen := n + 1
	pos := 0
	if c.vm.TargetID >= 0 {
		for i, m := range c.monitors {
			if m.ID == c.vm.TargetID {
				pos = i + 1
				break
			}
		}
	}
	nextPos := (pos + delta + ringLen) % ringLen
	if nextPos == 0 {
		c.vm.TargetID = -1
	} else {
		c.vm.TargetID = c.monitors[nextPos-1].ID
	}
	c.syncViewModelForTargetLocked()
}

func (c *Controller) applyOptimisticAnchorLocked(target, anchor int) {
	for i := range c.monitors {
		if c.monitors[i].ID == target {
			c.monitors[i].ActiveAnchor = anchor
		}
	}
	c.syncViewModelForTargetLocked()
}

func (c *Controller) applyOptimisticActionLocked(action keymap.ActionID, target int) {
	if c.wp != nil && c.wp.IsFocusModeActive() {
		return
	}

	// Compute converged All-Displays pause target to match engine behavior (uniform ON if any OFF, else all OFF)
	targetPausedOn := false
	if target == -1 {
		for _, m := range c.monitors {
			if !m.Paused {
				targetPausedOn = true
			}
		}
	}

	for i := range c.monitors {
		if target != -1 && c.monitors[i].ID != target {
			continue
		}
		switch action {
		case keymap.ActionFrame:
			if c.wp != nil && !c.wp.IsFrameToggleAllowed() {
				continue
			}
			wantOn := !c.monitors[i].FrameActive
			if !wantOn && c.monitors[i].FrameActive && c.monitors[i].LockFrame {
				continue
			}
			c.monitors[i].FrameActive = wantOn
		case keymap.ActionPause:
			if target == -1 {
				c.monitors[i].Paused = targetPausedOn
			} else {
				c.monitors[i].Paused = !c.monitors[i].Paused
			}
		case keymap.ActionFavorite:
			c.monitors[i].Favorited = !c.monitors[i].Favorited
		case keymap.ActionNext, keymap.ActionPrev, keymap.ActionBlock:
			if c.pendingImageSync == nil {
				c.pendingImageSync = make(map[int]pendingImageTransition)
			}
			c.pendingImageSync[c.monitors[i].ID] = pendingImageTransition{
				prevImageID: c.monitors[i].ImageID,
				deadline:    c.clock.Now().Add(pendingImageSyncWindow),
			}
			c.monitors[i].ActiveAnchor = keymap.AnchorAuto
			c.monitors[i].Favorited = false
			c.monitors[i].FrameActive = false
			c.monitors[i].LockFrame = false
		}
	}
	c.syncViewModelForTargetLocked()
}

func (c *Controller) reconcilePendingImageSyncLocked(freshSnaps []native.MonitorSnapshot, now time.Time) bool {
	if len(c.pendingImageSync) == 0 {
		return false
	}
	changed := false
	for monID, pend := range c.pendingImageSync {
		var fm native.MonitorSnapshot
		found := false
		for _, s := range freshSnaps {
			if s.ID == monID {
				fm = s
				found = true
				break
			}
		}
		if !found {
			delete(c.pendingImageSync, monID)
			continue
		}
		transitioned := fm.ImageID != "" && fm.ImageID != pend.prevImageID
		expired := !now.Before(pend.deadline)
		if !transitioned && !expired {
			continue
		}
		delete(c.pendingImageSync, monID)
		if fm.ImageID == "" {
			continue
		}
		for i := range c.monitors {
			if c.monitors[i].ID == monID {
				c.monitors[i].ImageID = fm.ImageID
				c.monitors[i].Favorited = fm.Favorited
				c.monitors[i].ActiveAnchor = fm.ActiveAnchor
				c.monitors[i].FrameActive = fm.FrameActive
				c.monitors[i].LockFrame = fm.LockFrame
				changed = true
				break
			}
		}
	}
	if changed {
		c.syncViewModelForTargetLocked()
	}
	return changed
}

func (c *Controller) syncViewModelForTargetLocked() {
	c.vm.Monitors = append(c.vm.Monitors[:0], c.monitors...)
	c.vm.PerImageControlsDisabled = c.isAllDisplaysMultiLocked()
	if c.vm.TargetID == -1 {
		allPaused := len(c.monitors) > 0
		for _, m := range c.monitors {
			if !m.Paused {
				allPaused = false
				break
			}
		}
		c.vm.ActiveAnchor = -1
		c.vm.Paused = allPaused
		c.vm.Favorited = false
		c.vm.FrameActive = false
		return
	}
	for _, m := range c.monitors {
		if m.ID == c.vm.TargetID {
			c.vm.ActiveAnchor = m.ActiveAnchor
			c.vm.Paused = m.Paused
			c.vm.Favorited = m.Favorited
			c.vm.FrameActive = m.FrameActive
			return
		}
	}
}

func (c *Controller) snapshotVMLocked() native.HUDViewModel {
	vmCopy := c.vm
	if len(c.vm.Monitors) > 0 {
		vmCopy.Monitors = append([]native.MonitorSnapshot(nil), c.vm.Monitors...)
	}
	if len(c.vm.MiniMapRects) > 0 {
		vmCopy.MiniMapRects = append([]minimap.NormRect(nil), c.vm.MiniMapRects...)
	}
	return vmCopy
}

func (c *Controller) resetTimerLocked() native.HUDViewModel {
	now := c.clock.Now()
	c.deadline = now.Add(c.idleTimeout)
	c.vm.IdleFraction = 1.0
	c.vm.IdleRemaining = c.idleTimeout
	c.scheduleTickLocked(c.sessionID)
	return c.snapshotVMLocked()
}

func (c *Controller) scheduleTickLocked(sid uint64) {
	if c.tickTimer != nil {
		c.tickTimer.Stop()
	}
	c.tickTimer = c.clock.AfterFunc(countdownTickStep, func() {
		c.onCountdownTick(sid)
	})
}

func (c *Controller) onCountdownTick(sid uint64) {
	c.mu.Lock()
	if !c.active || c.processing || c.sessionID != sid {
		c.mu.Unlock()
		return
	}
	needSync := len(c.pendingImageSync) > 0
	wp := c.wp
	c.mu.Unlock()

	var freshSnaps []native.MonitorSnapshot
	if needSync && wp != nil {
		freshSnaps = wp.SnapshotHUDMonitors()
	}

	c.mu.Lock()
	if !c.active || c.processing || c.sessionID != sid {
		c.mu.Unlock()
		return
	}
	now := c.clock.Now()
	rem := c.deadline.Sub(now)
	if rem <= 0 {
		c.closeLocked()
		c.mu.Unlock()
		return
	}
	if needSync {
		c.reconcilePendingImageSyncLocked(freshSnaps, now)
	}
	c.vm.IdleRemaining = rem
	c.vm.IdleFraction = float64(rem) / float64(c.idleTimeout)
	vmCopy := c.snapshotVMLocked()
	c.scheduleTickLocked(sid)
	c.mu.Unlock()

	if c.host != nil {
		_ = c.host.UpdateHUD(vmCopy)
	}
}

func (c *Controller) closeLocked() {
	if c.tickTimer != nil {
		c.tickTimer.Stop()
		c.tickTimer = nil
	}
	clear(c.pendingImageSync)
	c.active = false
	c.vm.Visible = false
	if c.host != nil {
		_ = c.host.DisarmStage2AndHideHUD()
	}
	if wp := c.wp; wp != nil {
		go wp.EvictTuningCaches()
	}
}

func resolveCursorMonitor(cursor image.Point, hasCursor bool, snaps []native.MonitorSnapshot) (int, image.Rectangle) {
	if hasCursor {
		for _, s := range snaps {
			if cursor.In(s.Bounds) {
				return s.ID, s.Bounds
			}
		}
	}
	for _, s := range snaps {
		if s.Primary {
			return s.ID, s.Bounds
		}
	}
	return snaps[0].ID, snaps[0].Bounds
}

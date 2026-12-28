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
	DefaultIdleTimeout = 3500 * time.Millisecond
	countdownTickStep  = 100 * time.Millisecond
)

// Controller is the pure-Go state machine coordinating Stage 1 actions, Stage 2 HUD sessions,
// optimistic per-display state updates, and countdown timer lifecycle.
type Controller struct {
	mu          sync.Mutex
	host        native.HostAdapter
	wp          native.WallpaperPort
	clock       native.Clock
	idleTimeout time.Duration

	active     bool
	processing bool
	vm         native.HUDViewModel
	monitors   []native.MonitorSnapshot
	openedAt   time.Time
	deadline   time.Time
	tickTimer  native.Timer
	sessionID  uint64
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

// SetIdleTimeout updates the Stage 2 HUD idle auto-close timeout.
// Non-positive values reset to DefaultIdleTimeout.
func (c *Controller) SetIdleTimeout(d time.Duration) {
	if d <= 0 {
		d = DefaultIdleTimeout
	}
	c.mu.Lock()
	c.idleTimeout = d
	c.mu.Unlock()
}

// OnStage1Action dispatches an all-displays (or single-monitor) Stage 1 chord immediately.
// Per-image curation/framing chords (Favorite, Block, Frame) are strictly single-display:
// they target the sole connected display when len(monitors) == 1 and no-op otherwise.
// When Stage 2 is already open, one-shot exit actions dismiss the HUD while repeatable actions
// keep the HUD's optimistic badges and idle timer synchronized.
func (c *Controller) OnStage1Action(action keymap.ActionID) {
	if c.wp == nil {
		return
	}
	c.mu.Lock()
	busy := c.processing
	c.mu.Unlock()
	if busy || c.wp.IsTuningBusy() {
		return
	}

	target := -1
	var stage1Snaps []native.MonitorSnapshot
	switch action {
	case keymap.ActionFavorite, keymap.ActionBlock, keymap.ActionFrame:
		stage1Snaps = c.wp.SnapshotHUDMonitors()
		if len(stage1Snaps) != 1 {
			return
		}
		target = stage1Snaps[0].ID
	}

	if action == keymap.ActionFrame {
		c.handleStage1FrameAction(target, stage1Snaps)
		return
	}

	var hudUpdate *native.HUDViewModel
	c.mu.Lock()
	if c.processing {
		c.mu.Unlock()
		return
	}
	if c.active {
		switch action {
		case keymap.ActionFocusMode, keymap.ActionPreferences, keymap.ActionInfo:
			c.closeLocked()
		default:
			c.applyOptimisticActionLocked(action, target)
			vmCopy := c.resetTimerLocked()
			hudUpdate = &vmCopy
		}
	}
	host := c.host
	c.mu.Unlock()

	c.dispatchAction(action, target)
	if hudUpdate != nil && host != nil {
		_ = host.UpdateHUD(*hudUpdate)
	}
}

func (c *Controller) processingStatusText() string {
	if c.wp != nil {
		if txt := c.wp.ProcessingStatusText(); txt != "" {
			return txt
		}
	}
	return hudrender.DefaultProcessingFallback
}

func (c *Controller) willAnyMonitorToggleFrameLocked(target int) bool {
	if target == -1 {
		for _, m := range c.monitors {
			if !m.FrameActive {
				return true
			}
		}
		for _, m := range c.monitors {
			if !m.LockFrame {
				return true
			}
		}
		return false
	}
	for _, m := range c.monitors {
		if m.ID == target {
			return !m.FrameActive || !m.LockFrame
		}
	}
	return false
}

func (c *Controller) handleStage1FrameAction(target int, snaps []native.MonitorSnapshot) {
	if c.wp == nil || c.wp.IsFocusModeActive() || !c.wp.IsFrameToggleAllowed() {
		return
	}
	if len(snaps) == 1 && snaps[0].FrameActive && snaps[0].LockFrame {
		c.wp.DispatchToggleVirtualFrame(target)
		return
	}

	statusTxt := c.processingStatusText()

	c.mu.Lock()
	if c.processing {
		c.mu.Unlock()
		return
	}
	if c.active {
		c.executeOpenSessionBlockingTuningLocked(target, true, 0, statusTxt)
		return
	}
	host := c.host
	wp := c.wp
	c.mu.Unlock()

	// Closed-HUD Stage 1 Frame shortcut (single-display): pop the single Hover Card in
	// grayed-out "Processing, please wait..." mode and auto-dismiss once finished.
	var cursor image.Point
	var hasCursor bool
	var rawLabels [9]string
	if host != nil {
		cursor, hasCursor, rawLabels = host.CursorAndGridLabels()
	}
	darkTheme := wp.IsDarkTheme()
	spawnID, spawnBounds := resolveCursorMonitor(cursor, hasCursor, snaps)
	mmInputs := make([]minimap.DisplayBounds, len(snaps))
	for i, s := range snaps {
		mmInputs[i] = minimap.DisplayBounds{ID: s.ID, Rect: s.Bounds}
	}

	c.mu.Lock()
	if c.processing {
		c.mu.Unlock()
		return
	}
	if c.active {
		c.executeOpenSessionBlockingTuningLocked(target, true, 0, statusTxt)
		return
	}
	now := c.clock.Now()
	c.sessionID++
	sid := c.sessionID
	c.active = true
	c.processing = true
	c.monitors = snaps
	c.openedAt = now
	c.deadline = now.Add(c.idleTimeout)
	c.vm = native.HUDViewModel{
		Visible:        true,
		DarkTheme:      darkTheme,
		SpawnMonitorID: spawnID,
		SpawnBounds:    spawnBounds,
		TargetID:       target,
		Monitors:       append([]native.MonitorSnapshot(nil), snaps...),
		MiniMapRects:   minimap.Normalize(mmInputs, hudrender.MiniMapWidth, hudrender.MiniMapHeight, 3),
		GridLabels:     keymap.SanitizeGridLabels(rawLabels),
		Processing:     true,
		StatusText:     statusTxt,
		IdleFraction:   1.0,
		IdleRemaining:  c.idleTimeout,
	}
	c.syncViewModelForTargetLocked()
	vmBusy := c.snapshotVMLocked()
	c.mu.Unlock()

	if host != nil {
		if err := host.ArmStage2AndShowHUD(vmBusy); err != nil {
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
			return
		}
	}

	_ = wp.ToggleVirtualFrameAndWait(target)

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

// OnStage2Trigger toggles the stationary cursor-monitor Stage 2 HUD pill open or closed.
// If the HUD is already open on another display and the user moved their pointer to a different
// monitor before summoning, it seamlessly relocates the HUD onto the pointer's current display.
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
		c.vm.TargetID = newSpawnID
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

	if wp == nil || host == nil || wp.IsTuningBusy() {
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
	spawnID, spawnBounds := resolveCursorMonitor(cursor, hasCursor, snaps)

	mmInputs := make([]minimap.DisplayBounds, len(snaps))
	for i, s := range snaps {
		mmInputs[i] = minimap.DisplayBounds{ID: s.ID, Rect: s.Bounds}
	}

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
	c.monitors = snaps
	c.openedAt = now
	c.deadline = now.Add(c.idleTimeout)
	c.vm = native.HUDViewModel{
		Visible:        true,
		DarkTheme:      darkTheme,
		SpawnMonitorID: spawnID,
		SpawnBounds:    spawnBounds,
		TargetID:       spawnID,
		Monitors:       append([]native.MonitorSnapshot(nil), snaps...),
		MiniMapRects:   minimap.Normalize(mmInputs, hudrender.MiniMapWidth, hudrender.MiniMapHeight, 3),
		GridLabels:     keymap.SanitizeGridLabels(rawLabels),
		IdleFraction:   1.0,
		IdleRemaining:  c.idleTimeout,
	}
	c.syncViewModelForTargetLocked()
	vmCopy := c.snapshotVMLocked()
	sid := c.sessionID
	c.scheduleTickLocked(sid)
	c.mu.Unlock()

	if err := host.ArmStage2AndShowHUD(vmCopy); err != nil {
		c.mu.Lock()
		if c.sessionID == sid && c.active {
			c.closeLocked()
		}
		c.mu.Unlock()
	}
}

// OnStage2Key handles a single key press while Stage 2 HUD is active.
func (c *Controller) OnStage2Key(key keymap.PhysicalKey) {
	c.mu.Lock()
	if !c.active || c.processing {
		c.mu.Unlock()
		return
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
			c.vm.TargetID = -1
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

	// 2. Positional 3x3 Crop Anchor + Auto (G)
	if anchor, isCrop := keymap.CropAnchorForKey(key); isCrop {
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

	if exits {
		c.closeLocked()
		c.mu.Unlock()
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
		if !c.willAnyMonitorToggleFrameLocked(target) {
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

	// Repeatable in-pill action: unlock immediately, dispatch wallpaper transition FIRST
	// with zero GDI/HUD wait, and refresh the optimistic HUD pill outside c.mu.
	c.applyOptimisticActionLocked(action, target)
	vmCopy := c.resetTimerLocked()
	c.mu.Unlock()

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
	case keymap.ActionSync:
		c.wp.SyncMonitors()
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
	case keymap.ActionFrame:
		if !focusActive && c.wp.IsFrameToggleAllowed() {
			c.wp.DispatchToggleVirtualFrame(target)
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
		if !focusActive {
			infoTarget := target
			if infoTarget < 0 {
				infoTarget = 0
			}
			c.wp.ViewCurrentImageOnWeb(infoTarget)
		}
	}
}

func (c *Controller) cycleTargetLocked(delta int) {
	n := len(c.monitors)
	if n == 0 {
		return
	}
	idx := 0
	if c.vm.TargetID >= 0 {
		for i, m := range c.monitors {
			if m.ID == c.vm.TargetID {
				idx = (i + delta + n) % n
				break
			}
		}
	}
	c.vm.TargetID = c.monitors[idx].ID
	c.syncViewModelForTargetLocked()
}

func (c *Controller) applyOptimisticAnchorLocked(target, anchor int) {
	for i := range c.monitors {
		if target == -1 || c.monitors[i].ID == target {
			c.monitors[i].ActiveAnchor = anchor
		}
	}
	c.syncViewModelForTargetLocked()
}

func (c *Controller) applyOptimisticActionLocked(action keymap.ActionID, target int) {
	if c.wp != nil && c.wp.IsFocusModeActive() {
		return
	}

	// Compute converged All-Displays targets to match engine behavior (uniform ON if any OFF, else all OFF)
	targetFrameOn := false
	targetPausedOn := false
	if target == -1 {
		for _, m := range c.monitors {
			if !m.FrameActive {
				targetFrameOn = true
			}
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
			if target == -1 {
				wantOn = targetFrameOn
			}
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
			c.monitors[i].ActiveAnchor = keymap.AnchorAuto
			c.monitors[i].Favorited = false
			c.monitors[i].LockFrame = false
		}
	}
	c.syncViewModelForTargetLocked()
}

func (c *Controller) syncViewModelForTargetLocked() {
	c.vm.Monitors = append(c.vm.Monitors[:0], c.monitors...)
	if c.vm.TargetID == -1 {
		// Aggregate view when All Displays is selected
		anyPaused, anyFav, anyFrame := false, false, false
		anchor := keymap.AnchorAuto
		for i, m := range c.monitors {
			if i == 0 {
				anchor = m.ActiveAnchor
			}
			if m.Paused {
				anyPaused = true
			}
			if m.Favorited {
				anyFav = true
			}
			if m.FrameActive {
				anyFrame = true
			}
		}
		c.vm.ActiveAnchor = anchor
		c.vm.Paused = anyPaused
		c.vm.Favorited = anyFav
		c.vm.FrameActive = anyFrame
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
	rem := c.deadline.Sub(c.clock.Now())
	if rem <= 0 {
		c.closeLocked()
		c.mu.Unlock()
		return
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

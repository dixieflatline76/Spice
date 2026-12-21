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

	active    bool
	vm        native.HUDViewModel
	monitors  []native.MonitorSnapshot
	openedAt  time.Time
	deadline  time.Time
	tickTimer native.Timer
	sessionID uint64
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
func (c *Controller) OnStage1Action(action keymap.ActionID) {
	if c.wp == nil {
		return
	}
	switch action {
	case keymap.ActionFavorite, keymap.ActionBlock, keymap.ActionFrame:
		snaps := c.wp.SnapshotHUDMonitors()
		if len(snaps) != 1 {
			return
		}
		c.dispatchAction(action, snaps[0].ID)
		return
	}
	c.dispatchAction(action, -1)
}

// OnStage2Trigger toggles the stationary cursor-monitor Stage 2 HUD pill open or closed.
func (c *Controller) OnStage2Trigger() {
	c.mu.Lock()
	if c.active {
		c.closeLocked()
		c.mu.Unlock()
		return
	}

	if c.wp == nil || c.host == nil {
		c.mu.Unlock()
		return
	}
	snaps := c.wp.SnapshotHUDMonitors()
	if len(snaps) == 0 {
		c.mu.Unlock()
		return
	}
	cursor, hasCursor, rawLabels := c.host.CursorAndGridLabels()
	spawnID, spawnBounds := resolveCursorMonitor(cursor, hasCursor, snaps)

	mmInputs := make([]minimap.DisplayBounds, len(snaps))
	for i, s := range snaps {
		mmInputs[i] = minimap.DisplayBounds{ID: s.ID, Rect: s.Bounds}
	}

	now := c.clock.Now()
	c.sessionID++
	c.active = true
	c.monitors = snaps
	c.openedAt = now
	c.deadline = now.Add(c.idleTimeout)
	c.vm = native.HUDViewModel{
		Visible:        true,
		DarkTheme:      c.wp.IsDarkTheme(),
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
	vmCopy := c.vm
	sid := c.sessionID
	c.scheduleTickLocked(sid)
	c.mu.Unlock()

	if err := c.host.ArmStage2AndShowHUD(vmCopy); err != nil {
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
	if !c.active {
		c.mu.Unlock()
		return
	}

	c.vm.OutOfRangeBump = false
	target := c.vm.TargetID

	// 1. Target switching (Tab / Shift+Tab / 0..9)
	switch key {
	case keymap.KeyTab:
		c.cycleTargetLocked(+1)
		c.resetTimerAndUpdateLocked()
		c.mu.Unlock()
		return
	case keymap.KeyShiftTab:
		c.cycleTargetLocked(-1)
		c.resetTimerAndUpdateLocked()
		c.mu.Unlock()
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
		c.resetTimerAndUpdateLocked()
		c.mu.Unlock()
		return
	}

	// 2. Positional 3x3 Crop Anchor + Auto (G)
	if anchor, isCrop := keymap.CropAnchorForKey(key); isCrop {
		focusActive := c.wp != nil && c.wp.IsFocusModeActive()
		if !focusActive {
			c.applyOptimisticAnchorLocked(target, anchor)
		}
		c.resetTimerAndUpdateLocked()
		c.mu.Unlock()
		if !focusActive && c.wp != nil {
			c.wp.SetCropAnchor(target, anchor)
		}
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

	// Repeatable in-pill action: apply optimistic visual badge update + dispatch
	c.applyOptimisticActionLocked(action, target)
	c.resetTimerAndUpdateLocked()
	c.mu.Unlock()

	c.dispatchAction(action, target)
}

// OnOutsideClick dismisses the HUD immediately when the user clicks outside the pill.
func (c *Controller) OnOutsideClick() {
	c.mu.Lock()
	if c.active {
		c.closeLocked()
	}
	c.mu.Unlock()
}

// OnAppFocusChanged dismisses the HUD immediately on Alt+Tab / Cmd+Tab.
func (c *Controller) OnAppFocusChanged() {
	c.mu.Lock()
	if c.active {
		c.closeLocked()
	}
	c.mu.Unlock()
}

// Close forcefully disarms Stage 2 (used on service shutdown).
func (c *Controller) Close() {
	c.mu.Lock()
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

func (c *Controller) resetTimerAndUpdateLocked() {
	now := c.clock.Now()
	c.deadline = now.Add(c.idleTimeout)
	c.vm.IdleFraction = 1.0
	c.vm.IdleRemaining = c.idleTimeout
	c.scheduleTickLocked(c.sessionID)
	vmCopy := c.vm
	if c.host != nil {
		_ = c.host.UpdateHUD(vmCopy)
	}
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
	if !c.active || c.sessionID != sid {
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
	vmCopy := c.vm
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

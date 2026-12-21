//go:build windows || (darwin && cgo) || linux

package hotkey

import (
	"math"
	"runtime"
	"sync"
	"time"

	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/adapters"
	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/core/keymap"
	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/native"
	"github.com/dixieflatline76/Spice/v3/pkg/ui"
	"github.com/dixieflatline76/Spice/v3/pkg/wallpaper"
	"github.com/dixieflatline76/Spice/v3/util/log"
)

// activeConfigSource is the narrow read/exec contract satisfied by *wallpaper.Plugin.
type activeConfigSource interface {
	adapters.WallpaperEngine
	GetShortcutsDisabled() bool
	IsPowerHUDEnabled() bool
	GetStage2TriggerPreset() string
	GetTier1DisabledActions() []string
	GetPowerHUDTimeoutSeconds() float64
	GetMonitorCount() int
	SetOnMonitorCountChanged(fn func(int))
}

func defaultConfigSource() activeConfigSource {
	wp := wallpaper.GetInstance()
	if wp == nil {
		return nil
	}
	return wp
}

var (
	// schedMu is a strictly leaf lock guarding ONLY reloadTimer, reloadSeq, and listenerDebounce.
	// StartListeners (called on the Fyne/Cocoa main thread during Preferences Apply) acquires ONLY
	// schedMu for nanoseconds and NEVER touches svcMu, preventing lock-order deadlocks when a
	// background reload holds svcMu while waiting on dispatch_sync(main_queue).
	schedMu          sync.Mutex
	reloadTimer      *time.Timer
	reloadSeq        uint64
	listenerDebounce = 60 * time.Millisecond

	// svcMu serializes background service lifecycle (activeSvc, getConfigSource, makeHostAdapter).
	// Never acquire svcMu while holding schedMu, and never acquire svcMu inside StartListeners.
	svcMu           sync.Mutex
	activeSvc       *Service
	getConfigSource = defaultConfigSource
	makeHostAdapter = newPlatformHost
)

// StartListeners schedules a debounced, panic-guarded background reload of Power Shortcuts.
// Acquiring only the leaf schedMu keeps Fyne/Cocoa main-thread Apply callbacks 100% deadlock-free
// even if a previous background reload is mid-flight inside dispatch_sync(main_queue).
func StartListeners(mgr ui.PluginManager) {
	schedMu.Lock()
	reloadSeq++
	seq := reloadSeq
	if reloadTimer != nil {
		reloadTimer.Stop()
	}
	delay := listenerDebounce
	reloadTimer = time.AfterFunc(delay, func() {
		runScheduledReload(seq, mgr)
	})
	schedMu.Unlock()
}

func claimReloadSeq(seq uint64) bool {
	schedMu.Lock()
	defer schedMu.Unlock()
	if seq != reloadSeq {
		return false
	}
	reloadTimer = nil
	return true
}

func runScheduledReload(seq uint64, mgr ui.PluginManager) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("[Hotkey] Recovered from panic during shortcut reload: %v", r)
		}
	}()

	svcMu.Lock()
	defer svcMu.Unlock()

	if !claimReloadSeq(seq) {
		return
	}
	applyActiveListenersLocked(mgr)
}

func applyActiveListenersLocked(mgr ui.PluginManager) {
	src := getConfigSource()
	if src == nil {
		return
	}

	if src.GetShortcutsDisabled() {
		src.SetOnMonitorCountChanged(nil)
		if activeSvc != nil {
			_ = activeSvc.Stop()
		}
		log.Printf("[Hotkey] Global shortcuts are disabled in preferences.")
		return
	}

	if activeSvc == nil {
		var theme adapters.ThemeReader
		if tr, ok := mgr.(adapters.ThemeReader); ok {
			theme = tr
		}
		exec := adapters.NewWallpaperExecutor(src, theme)
		activeSvc = NewService(makeHostAdapter(), exec, native.RealClock{})
	}
	src.SetOnMonitorCountChanged(func(int) {
		StartListeners(mgr)
	})

	disabled := make(map[keymap.ActionID]bool)
	for _, id := range src.GetTier1DisabledActions() {
		// Legacy "frame" toggle was removed from Preferences; Frame is now strictly single-display.
		if id == string(keymap.ActionFrame) {
			continue
		}
		disabled[keymap.ActionID(id)] = true
	}

	timeoutMs := math.Round(src.GetPowerHUDTimeoutSeconds() * 1000)
	cfg := ServiceConfig{
		OSName:             runtime.GOOS,
		ShortcutsDisabled:  false,
		PowerHUDEnabled:    src.IsPowerHUDEnabled(),
		Stage2TriggerID:    keymap.Stage2TriggerID(src.GetStage2TriggerPreset()),
		DisabledStage1:     disabled,
		FocusModeAllowed:   src.IsFocusModeAllowed(),
		FrameToggleAllowed: src.IsFrameToggleShortcutAllowed(),
		SingleDisplay:      src.GetMonitorCount() == 1,
		IdleTimeout:        time.Duration(timeoutMs) * time.Millisecond,
	}

	if _, err := activeSvc.ApplyConfig(cfg); err != nil {
		log.Printf("[Hotkey] Failed to apply shortcut configuration: %v", err)
	}
}

// StopListeners cancels any pending reload, cleanly disarms all OS shortcut hooks, and hides any open HUD.
func StopListeners() {
	schedMu.Lock()
	reloadSeq++
	if reloadTimer != nil {
		reloadTimer.Stop()
		reloadTimer = nil
	}
	schedMu.Unlock()

	svcMu.Lock()
	defer svcMu.Unlock()

	if src := getConfigSource(); src != nil {
		src.SetOnMonitorCountChanged(nil)
	}

	if activeSvc != nil {
		if err := activeSvc.Stop(); err != nil {
			log.Debugf("[Hotkey] Failed to stop hotkey service: %v", err)
		}
		activeSvc = nil
	}
}

// HasAccessibility reports true because v3.1 Power Shortcuts requires zero macOS Accessibility permissions.
func HasAccessibility() bool {
	return true
}

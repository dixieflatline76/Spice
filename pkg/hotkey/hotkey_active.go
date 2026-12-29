//go:build windows || darwin || linux

package hotkey

import (
	"math"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/adapters"
	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/core/keymap"
	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/native"
	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/native/fakehost"
	"github.com/dixieflatline76/Spice/v3/pkg/ui"
	"github.com/dixieflatline76/Spice/v3/pkg/wallpaper"
	"github.com/dixieflatline76/Spice/v3/util/log"
)

// activeConfigSource is the narrow read/exec contract satisfied by *wallpaper.Plugin.
type activeConfigSource interface {
	adapters.WallpaperEngine
	IsQuickBarShortcutEnabled() bool
	GetStage2TriggerPreset() string
	GetPowerHUDTimeoutSeconds() float64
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

func init() {
	initHostAdapterForEnvironment(testing.Testing())
}

// initHostAdapterForEnvironment swaps makeHostAdapter to an in-memory FakeHost
// whenever linked into a `go test` binary (`testing.Testing() == true`), ensuring
// cross-package tests (such as Fyne UI preference Apply tests) never hijack live
// OS hotkeys on Windows or block forever inside dispatch_sync(dispatch_get_main_queue())
// on headless macOS test binaries where no Cocoa NSApplication run loop is pumping.
func initHostAdapterForEnvironment(isTesting bool) {
	if isTesting {
		makeHostAdapter = func() native.HostAdapter {
			return fakehost.NewFakeHost()
		}
		return
	}
	makeHostAdapter = newPlatformHost
}

// StartListeners schedules a debounced, panic-guarded background reload of the Quick Bar shortcut.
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

	if !src.IsQuickBarShortcutEnabled() {
		if activeSvc != nil {
			_ = activeSvc.Stop()
		}
		log.Printf("[Hotkey] Quick bar shortcut is disabled in preferences.")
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

	timeoutMs := math.Round(src.GetPowerHUDTimeoutSeconds() * 1000)
	cfg := ServiceConfig{
		OSName:          runtime.GOOS,
		QuickBarEnabled: true,
		Stage2TriggerID: keymap.Stage2TriggerID(src.GetStage2TriggerPreset()),
		IdleTimeout:     time.Duration(timeoutMs) * time.Millisecond,
	}

	if err := activeSvc.ApplyConfig(cfg); err != nil {
		log.Printf("[Hotkey] Failed to apply shortcut configuration: %v", err)
	}
}

// StopListeners cancels any pending reload, cleanly disarms OS shortcut hooks, and hides any open HUD.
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

	if activeSvc != nil {
		if err := activeSvc.Stop(); err != nil {
			log.Debugf("[Hotkey] Failed to stop hotkey service: %v", err)
		}
		activeSvc = nil
	}
}

// HasAccessibility reports true because Spice Quick Bar shortcuts require zero macOS Accessibility permissions.
func HasAccessibility() bool {
	return true
}

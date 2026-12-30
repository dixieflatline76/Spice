package ui

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	"github.com/disintegration/imaging"
	"github.com/dixieflatline76/Spice/v3/asset"
	"github.com/dixieflatline76/Spice/v3/config"
	"github.com/dixieflatline76/Spice/v3/pkg/api"
	"github.com/dixieflatline76/Spice/v3/pkg/hotkey"
	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/core/keymap"
	"github.com/dixieflatline76/Spice/v3/pkg/i18n"
	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/dixieflatline76/Spice/v3/pkg/sysinfo"
	"github.com/dixieflatline76/Spice/v3/pkg/ui"
	"github.com/dixieflatline76/Spice/v3/pkg/ui/schema"
	"github.com/dixieflatline76/Spice/v3/pkg/ui/setting"
	"github.com/dixieflatline76/Spice/v3/pkg/wallpaper"
	"github.com/dixieflatline76/Spice/v3/util"
	utilLog "github.com/dixieflatline76/Spice/v3/util/log"
)

// SpiceApp represents the application
type SpiceApp struct {
	fyne.App
	assetMgr          *asset.Manager
	trayMenu          *fyne.Menu
	splash            fyne.Window   // Splash window for initial setup
	notifiers         []ui.Notifier // List of notifiers to activate
	plugins           []ui.Plugin   // List of plugins to activate
	os                OS            // Operating system interface
	appConfig         *config.AppConfig
	prefsWindow       fyne.Window        // Singleton preferences window
	prefsTabs         *container.AppTabs // Reference to the main tabs in preferences
	tabItems          map[string]*container.TabItem
	appSubTabIdx      int // Persists selected leading sub-tab inside Preferences -> App across rebuilds
	trayMu            sync.Mutex
	trayDebounce      *time.Timer
	trayIconSet       bool
	lazyTraySync      atomic.Bool
	trayDirty         atomic.Bool
	trayLocked        atomic.Bool
	pendingUpdateItem *fyne.MenuItem
	winLifecycleMu    sync.Mutex
	winLifecycle      *windowLifecycleTracker
	askChilliMu       sync.Mutex
	askChilliOverlay  *askChilliOverlayController
	tuneSeq           atomic.Uint64
	darkThemeCached   atomic.Bool
	darkThemeInit     atomic.Bool
}

func (sa *SpiceApp) lifecycleTracker() *windowLifecycleTracker {
	if sa == nil {
		return nil
	}
	sa.winLifecycleMu.Lock()
	defer sa.winLifecycleMu.Unlock()
	if sa.winLifecycle == nil {
		var toFg, toBg func()
		if sa.os != nil {
			osRef := sa.os
			toFg = osRef.TransformToForeground
			toBg = osRef.TransformToBackground
		}
		var dispatch func(func())
		if sa.App != nil {
			dispatch = fyne.Do
		}
		sa.winLifecycle = newWindowLifecycleTracker(
			defaultBackgroundTransitionDelay,
			toFg,
			toBg,
			dispatch,
		)
	}
	return sa.winLifecycle
}

func (sa *SpiceApp) beginForegroundWindow(token string) {
	if t := sa.lifecycleTracker(); t != nil {
		t.open(token)
	}
}

func (sa *SpiceApp) endForegroundWindow(token string) {
	if sa != nil && token == "prefs" {
		for _, plugin := range sa.plugins {
			if l, ok := plugin.(ui.PreferencesCloseListener); ok {
				l.OnPreferencesClosed()
			}
		}
	}
	if t := sa.lifecycleTracker(); t != nil {
		t.close(token)
	}
}

func (sa *SpiceApp) ensureBackgroundIfIdle() {
	if t := sa.lifecycleTracker(); t != nil {
		t.ensureBackgroundIfIdle()
	}
}

// OS interface defines methods for transforming the application state
// to foreground or background. This is useful for managing the application
// behavior on different operating systems, such as macOS where background apps
// do not show a Dock icon.
type OS interface {
	// TransformToForeground changes the application to be a regular app with a Dock icon.
	TransformToForeground()
	// TransformToBackground changes the application to be a background-only app.
	TransformToBackground()
	// SetupLifecycle sets up OS-specific lifecycle hooks.
	// This is where Chrome OS "fake tray" logic resides.
	SetupLifecycle(app fyne.App, sa *SpiceApp)
	// SetTrayTooltip sets the system tray hover tooltip where supported by the OS.
	SetTrayTooltip(tooltip string)
}

var (
	saInstance *SpiceApp // Singleton instance of the application
	saOnce     sync.Once // Ensures the singleton is created only once
)

// GetPluginManager returns the singleton instance of the application as a UIPluginManager
func GetPluginManager() ui.PluginManager {
	return getInstance()
}

// Register registers a plugin with the application
func (sa *SpiceApp) Register(plugin ui.Plugin) {
	sa.plugins = append(sa.plugins, plugin)
	plugin.Init(sa)
}

// Deregister deregisters a plugin from the application
func (sa *SpiceApp) Deregister(plugin ui.Plugin) {
	// Implementation for deregistering a plugin
	for i, p := range sa.plugins {
		if p == plugin {
			sa.plugins = append(sa.plugins[:i], sa.plugins[i+1:]...)
			break
		}
	}
}

// OpenPreferences opens the preferences window
func (sa *SpiceApp) OpenPreferences(tab string) {
	// Must execute on Fyne's main thread, as this can be called from background goroutines
	// (e.g. the local API HTTP server triggered by the browser extension)
	// macOS explicitly forbids window creation from background threads.
	if sa.App != nil {
		fyne.Do(func() {
			sa.CreatePreferencesWindow(tab)
		})
	} else {
		// Fallback for tests or extreme edge cases before app is fully initialized
		sa.CreatePreferencesWindow(tab)
	}
}

// ... (Lines 91-348 unrelated mostly, but Line 176 calls CreatePreferencesWindow)

// Let's target ONLY `OpenPreferences` first (lines 87-89).
// Then `CreateTrayMenu` call site.
// Then `CreatePreferencesWindow` definition.

// GetPreferences returns the preferences for the application
func (sa *SpiceApp) GetPreferences() fyne.Preferences {
	return sa.Preferences()
}

// GetAssetManager returns the asset manager
func (sa *SpiceApp) GetAssetManager() *asset.Manager {
	return sa.assetMgr
}

// RegisterNotifier registers a notifier with the application
func (sa *SpiceApp) RegisterNotifier(notifier ui.Notifier) {
	sa.notifiers = append(sa.notifiers, notifier)
}

// GetApplication returns the singleton instance of the application
func GetApplication() ui.App {
	return getInstance()
}

// GetInstance returns the singleton instance of the application
func getInstance() *SpiceApp {
	// Create a new instance of the application if it doesn't exist
	saOnce.Do(func() {
		fmt.Fprintln(os.Stderr, "[Spice] getInstance: starting")

		// Initialize the wallpaper service for right OS
		currentOS := getOS()
		fmt.Fprintln(os.Stderr, "[Spice] getInstance: OS interface created")

		a := app.NewWithID(config.AppName)
		fmt.Fprintln(os.Stderr, "[Spice] getInstance: Fyne app created")

		if _, ok := a.(desktop.App); ok {
			fmt.Fprintln(os.Stderr, "[Spice] getInstance: desktop.App confirmed")

			saInstance = &SpiceApp{
				App:      a,
				assetMgr: asset.NewManager(),
				trayMenu: fyne.NewMenu(""),
				notifiers: []ui.Notifier{func(title, message string) {
					a.SendNotification(fyne.NewNotification(title, message))
				}},
				plugins:  []ui.Plugin{},
				os:       currentOS,
				tabItems: make(map[string]*container.TabItem),
			}
			saInstance.appConfig = config.NewAppConfig(saInstance.Preferences())
			fmt.Fprintln(os.Stderr, "[Spice] getInstance: app config loaded")

			// Apply saved debug logging preference
			if saInstance.appConfig.GetDebugLoggingEnabled() {
				utilLog.SetDebugEnabled(true)
			}

			// Apply saved language preference
			i18n.SetLanguage(saInstance.appConfig.GetLanguage())

			// Apply saved theme
			currentTheme := saInstance.appConfig.GetTheme()
			switch currentTheme {
			case "Dark":
				saInstance.Settings().SetTheme(&forcedVariantTheme{Theme: theme.DefaultTheme(), variant: theme.VariantDark})
			case "Light":
				saInstance.Settings().SetTheme(&forcedVariantTheme{Theme: theme.DefaultTheme(), variant: theme.VariantLight})
			default:
				saInstance.Settings().SetTheme(&spiceTheme{Theme: theme.DefaultTheme()})
			}
			saInstance.syncDarkThemeCache()
			saInstance.Settings().AddListener(func(fyne.Settings) {
				saInstance.syncDarkThemeCache()
			})
			fmt.Fprintln(os.Stderr, "[Spice] getInstance: theme applied")

			saInstance.verifyEULA()
			fmt.Fprintln(os.Stderr, "[Spice] getInstance: EULA verified")

			// Setup OS-specific lifecycle hooks (e.g. Chrome OS Pseudo-Tray)
			saInstance.os.SetupLifecycle(saInstance.App, saInstance)

			// Common Lifecycle: Sync Monitors on return to foreground (e.g. Settings opened)
			saInstance.Lifecycle().SetOnEnteredForeground(func() {
				utilLog.Debug("App entered foreground - synchronizing monitors...")
				wp := wallpaper.GetInstance()
				if wp != nil {
					// Run off the UI thread so foreground transitions never stall window creation
					go wp.SyncMonitors(false)
				}
			})
			fmt.Fprintln(os.Stderr, "[Spice] getInstance: lifecycle hooks set")
		} else {
			fmt.Fprintln(os.Stderr, "[Spice] getInstance: FATAL — not a desktop.App")
			utilLog.Fatal("Spice not supported on this platform")
		}
	})
	return saInstance
}

// NotifyUser sends a notification to the user via all registered notifiers
func (sa *SpiceApp) NotifyUser(title, message string) {
	// Check if notifications are enabled
	if !sa.appConfig.GetAppNotificationsEnabled() {
		return
	}

	for _, notify := range sa.notifiers {
		notify(title, message)
	}
}

// CreateTrayMenu creates the tray menu for the application
func (sa *SpiceApp) CreateTrayMenu() {
	defer func() {
		if r := recover(); r != nil {
			utilLog.Printf("ERROR: PANIC in CreateTrayMenu: %v", r)
		}
	}()
	utilLog.Debug("CreateTrayMenu: Starting...")
	desk, ok := sa.App.(desktop.App)
	if !ok {
		return
	}
	sa.trayLocked.Store(false)
	sa.trayDirty.Store(false)

	items := []*fyne.MenuItem{}
	for i, plugin := range sa.plugins {
		utilLog.Debugf("CreateTrayMenu: Processing plugin %s...", plugin.Name())
		menuSchema := plugin.CreateTrayMenu()
		if menuSchema != nil {
			pluginItems := sa.renderMenuSchema(menuSchema)
			if i == 0 {
				items = append(items, pluginItems...)
			} else {
				pluginSubmenu := fyne.NewMenuItem(plugin.Name(), nil)
				pluginSubmenu.ChildMenu = fyne.NewMenu(plugin.Name(), pluginItems...)
				items = append(items, pluginSubmenu)
			}
		}
	}

	items = append(items, fyne.NewMenuItemSeparator())
	items = append(items, sa.CreateMenuItem(i18n.T("Preferences"), func() {
		sa.CreatePreferencesWindow("")
	}, "prefs.png"))

	items = append(items, fyne.NewMenuItemSeparator())
	items = append(items, sa.CreateMenuItem(i18n.T("Help"), func() {
		u, _ := url.Parse("https://spicebox.dev/support.html")
		if u != nil {
			_ = sa.OpenURL(u)
		}
	}, "help.png"))
	sa.trayMu.Lock()
	updItem := sa.pendingUpdateItem
	sa.trayMu.Unlock()
	if updItem != nil {
		items = append(items, updItem)
	}
	if config.IsStoreDistribution() {
		items = append(items, sa.CreateMenuItem(i18n.T("Rate Spice"), func() {
			sa.openManualStoreReview()
		}, "rate.png"))
	}
	items = append(items, sa.CreateMenuItem(i18n.T("About Spice"), func() {
		sa.CreateAboutSplash()
	}, "tray.png"))

	quitItem := sa.CreateMenuItem(i18n.T("Quit"), func() {
		sa.os.TransformToForeground()     // Ensure the app is in the foreground before quitting
		time.Sleep(50 * time.Millisecond) // Small delay to ensure the OS processes the state change
		sa.deactivateAllPlugins()         // Deactivate all plugins before quitting
		time.Sleep(2 * time.Second)       // Small delay to ensure plugins are deactivate
		utilLog.Println("Quitting Spice application")
		sa.Quit()
	}, "quit.png")
	quitItem.IsQuit = true
	items = append(items, fyne.NewMenuItemSeparator(), quitItem)

	sa.trayMenu = fyne.NewMenu("", items...)
	if !sa.trayIconSet {
		trayIcon, err := sa.assetMgr.GetIcon("tray.png")
		if err != nil {
			utilLog.Printf("ERROR: Failed to load tray icon: %v", err)
		} else if trayIcon != nil {
			sa.SetIcon(trayIcon)
		}

		utilLog.Debug("Calling desk.SetSystemTrayMenu...")
		desk.SetSystemTrayMenu(sa.trayMenu)
		utilLog.Debug("desk.SetSystemTrayMenu finished.")

		if trayIcon != nil {
			utilLog.Debug("Calling desk.SetSystemTrayIcon...")
			desk.SetSystemTrayIcon(trayIcon)
			utilLog.Debug("desk.SetSystemTrayIcon finished.")
			if sa.os != nil {
				sa.os.SetTrayTooltip("Spice Wallpaper Manager")
			}
			sa.trayIconSet = true
		} else {
			utilLog.Debug("Skipping desk.SetSystemTrayIcon (icon is nil)")
		}
	} else {
		trayStart := time.Now()
		utilLog.Debug("Calling desk.SetSystemTrayMenu...")
		desk.SetSystemTrayMenu(sa.trayMenu)
		utilLog.Debugf("desk.SetSystemTrayMenu finished in %dms.", time.Since(trayStart).Milliseconds())
	}
	utilLog.Debug("System Tray Menu and Icon setup process completed.")
}

func (sa *SpiceApp) renderMenuSchema(m *schema.MenuSchema) []*fyne.MenuItem {
	if m == nil {
		return nil
	}
	var items []*fyne.MenuItem
	for _, item := range m.Items {
		if item.IsSeparator {
			items = append(items, fyne.NewMenuItemSeparator())
			continue
		}
		assetIcon := item.IconName
		if len(item.IconBytes) > 0 {
			assetIcon = ""
		}
		var mi *fyne.MenuItem
		if item.SubMenu != nil {
			subItems := sa.renderMenuSchema(item.SubMenu)
			mi = sa.CreateMenuItem(item.Label, item.Action, assetIcon)
			if len(item.IconBytes) > 0 {
				mi.Icon = fyne.NewStaticResource(item.IconName, item.IconBytes)
			}
			mi.ChildMenu = fyne.NewMenu(item.Label, subItems...)
		} else {
			mi = sa.CreateMenuItem(item.Label, item.Action, assetIcon)
			if len(item.IconBytes) > 0 {
				mi.Icon = fyne.NewStaticResource(item.IconName, item.IconBytes)
			}
			if item.IsChecked {
				mi.Checked = true
			}
			if item.IsDisabled {
				mi.Disabled = true
			}
		}
		items = append(items, mi)
	}
	return items
}

// LockTrayMenu replaces the system tray with a minimal locked menu during tuning
func (sa *SpiceApp) LockTrayMenu(activeWindow fyne.Window) {
	desk, ok := sa.App.(desktop.App)
	if !ok {
		return
	}

	items := []*fyne.MenuItem{}

	disabledItem := sa.CreateMenuItem(i18n.T("Controls Disabled"), nil, "")
	disabledItem.Disabled = true
	items = append(items, disabledItem)

	items = append(items, sa.CreateMenuItem(i18n.T("Close Tuning to Resume"), func() {
		if activeWindow != nil {
			activeWindow.RequestFocus()
		}
	}, ""))

	items = append(items, fyne.NewMenuItemSeparator())
	items = append(items, sa.CreateMenuItem(i18n.T("Help"), func() {
		u, _ := url.Parse("https://spicebox.dev/support.html")
		if u != nil {
			_ = sa.OpenURL(u)
		}
	}, "help.png"))
	sa.trayMu.Lock()
	updItem := sa.pendingUpdateItem
	sa.trayMu.Unlock()
	if updItem != nil {
		items = append(items, updItem)
	}
	if config.IsStoreDistribution() {
		items = append(items, sa.CreateMenuItem(i18n.T("Rate Spice"), func() {
			sa.openManualStoreReview()
		}, "rate.png"))
	}
	items = append(items, sa.CreateMenuItem(i18n.T("About Spice"), func() {
		sa.CreateAboutSplash()
	}, "tray.png"))

	quitItem := sa.CreateMenuItem(i18n.T("Quit"), func() {
		sa.os.TransformToForeground()
		time.Sleep(50 * time.Millisecond)
		sa.deactivateAllPlugins()
		time.Sleep(2 * time.Second)
		sa.Quit()
	}, "quit.png")
	quitItem.IsQuit = true
	items = append(items, fyne.NewMenuItemSeparator(), quitItem)

	sa.trayMu.Lock()
	if sa.trayDebounce != nil {
		sa.trayDebounce.Stop()
		sa.trayDebounce = nil
	}
	sa.trayMu.Unlock()
	sa.trayLocked.Store(true)

	menu := fyne.NewMenu("", items...)
	desk.SetSystemTrayMenu(menu)
}

func (sa *SpiceApp) enableLazyTraySync() {
	sa.lazyTraySync.Store(true)
}

func (sa *SpiceApp) flushLazyTrayMenu() {
	if sa.trayLocked.Load() {
		return
	}
	if sa.trayDirty.CompareAndSwap(true, false) {
		sa.CreateTrayMenu()
	}
}

// UnlockTrayMenu clears any active tuning lock and restores the live tray menu.
func (sa *SpiceApp) UnlockTrayMenu() {
	sa.trayLocked.Store(false)
	if sa.lazyTraySync.Load() && sa.trayIconSet {
		sa.trayDirty.Store(true)
		return
	}
	sa.CreateTrayMenu()
}

// DeactivateAllPlugins deactivates all plugins in the application
func (sa *SpiceApp) deactivateAllPlugins() {
	sa.closeAskChilliOverlay()
	// Deactivate all plugins
	for _, plugin := range sa.plugins {
		plugin.Deactivate()
		utilLog.Printf("Deactivated plugin: %s", plugin.Name())
	}
}

// CreateMenuItem creates a menu item with the given label, action, and icon.
// Fyne's desktop systray driver already dispatches MenuItem.Action onto the
// main goroutine via runOnMain, so action is passed directly without re-queueing
// through fyne.Do.
func (sa *SpiceApp) CreateMenuItem(label string, action func(), iconName string) *fyne.MenuItem {
	mi := fyne.NewMenuItem(label, action)
	if iconName == "" {
		return mi
	}
	icon, err := sa.assetMgr.GetIcon(iconName)
	if err != nil {
		utilLog.Printf("Failed to load icon: %v", err)
		return mi
	}
	mi.Icon = icon
	return mi
}

// CreateToggleMenuItem creates a toggle menu item with the given label, action, icon, and checked state
func (sa *SpiceApp) CreateToggleMenuItem(label string, action func(bool), iconName string, checked bool) *fyne.MenuItem {

	mi := fyne.NewMenuItem("", nil)

	if checked {
		mi.Label = fmt.Sprintf("%s ✔", label)
	} else {
		mi.Label = label
	}

	if iconName != "" {
		icon, err := sa.assetMgr.GetIcon(iconName)
		if err != nil {
			utilLog.Printf("Failed to load icon: %v", err)
			return mi
		}
		mi.Icon = icon
	}
	mi.Checked = checked
	mi.Action = func() {
		newChecked := !mi.Checked
		if newChecked {
			mi.Label = fmt.Sprintf("%s ✔", label)
		} else {
			mi.Label = label
		}
		mi.Checked = newChecked
		if action != nil {
			action(newChecked)
		}
		sa.trayMenu.Refresh()
	}

	return mi
}

// CreateSplashScreen creates a splash screen for the application
func (sa *SpiceApp) CreateSplashScreen(seconds int) {
	// Guard: skip splash if OpenGL is unavailable (Fyne GLFW would crash).
	if !sysinfo.CanCreateWindows() {
		utilLog.Println("OpenGL unavailable — skipping splash screen")
		sa.ensureBackgroundIfIdle()
		return
	}

	defer func() {
		if r := recover(); r != nil {
			sa.endForegroundWindow("splash")
			errStr := fmt.Sprintf("%v", r)
			utilLog.Printf("Recovered from splash screen creation panic: %v", errStr)
			if strings.Contains(strings.ToLower(errStr), "apiunavailable") || strings.Contains(strings.ToLower(errStr), "wgl") || strings.Contains(strings.ToLower(errStr), "opengl") {
				ShowNativeFallbackAlert(i18n.T("Graphics Error"), i18n.T("Spice requires OpenGL 2.0+ or hardware acceleration to show windows. The application will continue to run in the background. Please try rebooting your machine to restore graphics functionality."))
			}
		}
	}()

	if sa.splash == nil {
		// Create a splash screen with the application icon
		drv, ok := sa.Driver().(desktop.Driver)
		if !ok {
			utilLog.Println("Splash screen not supported")
			return // Splash screen not supported
		}

		splashWindow := drv.CreateSplashWindow()
		if splashWindow == nil {
			utilLog.Println("Failed to create splash window (driver returned nil)")
			ShowNativeFallbackAlert(i18n.T("Graphics Error"), i18n.T("Spice requires OpenGL 2.0+ or hardware acceleration to show windows. The application will continue to run in the background. Please try rebooting your machine to restore graphics functionality."))
			return
		}

		// Load the splash image
		splashImg, err := sa.assetMgr.GetImage("splash.png")
		if err != nil {
			utilLog.Fatalf("Failed to load splash image: %v", err)
		}

		// Create an image canvas object layered with the version (+ Lite badge when applicable)
		img := canvas.NewImageFromImage(splashImg)
		img.FillMode = canvas.ImageFillContain
		img.ScaleMode = canvas.ImageScaleSmooth
		content := container.NewStack(img, buildSplashOverlay(config.AppVersion, config.IsLite()))

		// Set the splash window content and show it
		splashWindow.SetContent(content)
		splashWindow.Resize(fyne.NewSize(300, 300))
		splashWindow.CenterOnScreen()
		sa.splash = splashWindow
	}

	// Show the splash screen immediately after creation
	sa.beginForegroundWindow("splash")
	sa.splash.Show()

	// Hide the splash screen after the animation loop
	// CRITICAL: We must NOT sleep on the main thread (fyne.Do), or the UI freezes and GIF won't animate.
	go func() {
		duration := time.Duration(seconds) * time.Second
		time.Sleep(duration)
		fyne.Do(func() {
			if sa.splash != nil {
				sa.splash.Hide() // Close the splash window
				sa.splash = nil
			}
			sa.endForegroundWindow("splash") // Transform the app to background state once idle
		})
	}()
}

// CreatePreferencesWindow creates and displays the preferences window.
// If the window is already open, it brings it to the front.
func (sa *SpiceApp) CreatePreferencesWindow(initialTab string) {
	// Guard: skip if OpenGL is unavailable (Fyne GLFW would crash process)
	if !sysinfo.CanCreateWindows() {
		utilLog.Println("OpenGL unavailable — preferences window cannot be created")
		ShowNativeFallbackAlert(i18n.T("Graphics Error"), i18n.T("Spice requires OpenGL 2.0+ or hardware acceleration to show windows. The application will continue to run in the background. Please try rebooting your machine to restore graphics functionality."))
		return
	}

	prefsStart := time.Now()
	monBounds := activeMonitorBounds()
	sa.beginForegroundWindow("prefs")

	// If window already exists, just show it and switch tab if requested
	if sa.prefsWindow != nil {
		sa.RebuildPreferencesContent(initialTab) // Rebuild to pick up any new pendingAddUrls
		if initialTab != "" && sa.tabItems != nil {
			if item, ok := sa.tabItems[initialTab]; ok {
				sa.prefsTabs.Select(item)
			}
		}
		centerWindowOnMonitor(sa.prefsWindow, monBounds)
		sa.prefsWindow.Show()
		sa.prefsWindow.RequestFocus()
		utilLog.Debugf("CreatePreferencesWindow (existing): finished in %dms", time.Since(prefsStart).Milliseconds())
		if initialTab == "" {
			pw := sa.prefsWindow
			sa.scheduleStoreReviewForWindow(pw, func() bool { return sa.prefsWindow == pw })
		}
		return
	}

	// Create a new window for the preferences
	var prefsWindow fyne.Window
	func() {
		defer func() {
			if r := recover(); r != nil {
				errStr := fmt.Sprintf("%v", r)
				utilLog.Printf("Recovered from preferences window creation panic: %v", errStr)
				if strings.Contains(strings.ToLower(errStr), "apiunavailable") || strings.Contains(strings.ToLower(errStr), "wgl") || strings.Contains(strings.ToLower(errStr), "opengl") {
					ShowNativeFallbackAlert(i18n.T("Graphics Error"), i18n.T("Spice requires OpenGL 2.0+ or hardware acceleration to show windows. The application will continue to run in the background. Please try rebooting your machine to restore graphics functionality."))
				}
			}
		}()
		prefsWindow = sa.NewWindow(fmt.Sprintf("%s %s", config.AppName, i18n.T("Preferences")))
	}()

	if prefsWindow == nil {
		sa.endForegroundWindow("prefs")
		utilLog.Println("Preferences window creation failed (returned nil or recovered)")
		ShowNativeFallbackAlert(i18n.T("Graphics Error"), i18n.T("Spice requires OpenGL 2.0+ or hardware acceleration to show windows. The application will continue to run in the background. Please try rebooting your machine to restore graphics functionality."))
		return
	}

	// Wrap the entire window setup in recovery — Fyne can return a non-nil but broken
	// window when OpenGL is unavailable (e.g. Remote Desktop). The actual crash often
	// happens at Show() or Content().MinSize(), not at NewWindow().
	func() {
		defer func() {
			if r := recover(); r != nil {
				utilLog.Printf("Recovered from preferences window setup panic: %v", r)
				ShowNativeFallbackAlert(i18n.T("Graphics Error"), i18n.T("Spice requires OpenGL 2.0+ or hardware acceleration to show windows. The application will continue to run in the background. Please try rebooting your machine to restore graphics functionality."))
				// Clean up the broken window reference
				sa.prefsWindow = nil
				sa.prefsTabs = nil
				sa.endForegroundWindow("prefs")
			}
		}()

		sa.prefsWindow = prefsWindow // Store reference

		// Build and bind the UI contents first, so the layout engine knows existing elements.
		// Dialogs requested while building (e.g. the browser extension's Add Query dialog) are
		// queued until the window has its real size; see showQueuedDialogs below.
		rebuildStart := time.Now()
		sm := sa.rebuildPreferencesContent(initialTab, true)
		rebuildDur := time.Since(rebuildStart)

		// Fyne is notoriously stubborn about window minimum sizes.
		// Since UI scales dynamically, we cannot rely on hardcoded logical or physical sizes.
		// We read the layout engine's absolute Minimum Size for this content:
		minSizeStart := time.Now()
		minSize := prefsWindow.Content().MinSize()
		minSizeDur := time.Since(minSizeStart)

		// The user concluded that ~700 logical pixels at 175% Windows scaling was the perfect physical width.
		// 700 * 1.75 = 1225 physical pixels.
		// To prevent the window from being "microscopic" when Windows is set to 100% scaling,
		// we calculate the required Fyne logical width to maintain a ~1225px physical footprint on screen.
		osScale := sysinfo.GetOSDisplayScale()
		if osScale <= 0 {
			osScale = 1.0
		}

		targetWidth := float32(1225) / osScale

		// Protect against Fyne's layout engine crushing the form fields if the text size demands more space.
		if targetWidth < minSize.Width*1.25 {
			targetWidth = minSize.Width * 1.25
		}

		// Derive height from actual screen height so it's always proportional to the display,
		// regardless of scaling factor. Target 85% of logical screen height.
		var logicalScreenHeight float32
		if !monBounds.Empty() && runtime.GOOS == "darwin" {
			logicalScreenHeight = float32(monBounds.Dy())
		} else if _, physHeight, err := sysinfo.GetScreenDimensions(); err == nil {
			logicalScreenHeight = float32(physHeight) / osScale
		}
		targetHeight := targetWidth * 1.0 // Default: square (fallback if screen detection fails)

		if logicalScreenHeight > 0 {
			targetHeight = logicalScreenHeight * 0.85

			// Don't let the window be taller than it is wide
			if targetHeight > targetWidth {
				targetHeight = targetWidth
			}
		}
		prefsWindow.SetOnClosed(func() {
			sa.prefsWindow = nil // Clear reference on close
			sa.prefsTabs = nil   // Clear tabs reference
			sa.endForegroundWindow("prefs")
		})

		// Now that targetWidth and targetHeight are guaranteed to be >= MinSize,
		// we can safely call Resize before Show. This ensures macOS and Wayland
		// allocate the correct framebuffer size before the first paint, preventing
		// viewport clipping and the need for manual resizing/refresh hacks.
		showStart := time.Now()
		prefsWindow.Resize(fyne.NewSize(targetWidth, targetHeight))
		centerWindowOnMonitor(prefsWindow, monBounds)
		prefsWindow.Show()
		utilLog.Debugf("CreatePreferencesWindow: rebuild=%dms minSize=%dms show=%dms total=%dms",
			rebuildDur.Milliseconds(), minSizeDur.Milliseconds(), time.Since(showStart).Milliseconds(), time.Since(prefsStart).Milliseconds())

		// Only now does the window have its real size. A dialog shown earlier would be
		// permanently clamped by Fyne to the tiny pre-Show canvas (narrow Add Query popup).
		if sm != nil {
			sm.showQueuedDialogs()
		}
		sa.maybeShowFirstLaunchLiteNotice(prefsWindow)
		if initialTab == "" {
			pw := prefsWindow
			sa.scheduleStoreReviewForWindow(pw, func() bool { return sa.prefsWindow == pw })
		}
	}()
}

// RebuildPreferencesContent rebuilds the content of the preferences window.
// This allows refreshing the UI (e.g. to show "Add Query" dialogs) even if the window is already open.
func (sa *SpiceApp) RebuildPreferencesContent(initialTab string) {
	sa.rebuildPreferencesContent(initialTab, false)
}

// rebuildPreferencesContent rebuilds the preferences content. When queueDialogs is true (brand-new,
// not-yet-shown window), dialogs requested during the build are held until the caller invokes
// showQueuedDialogs() on the returned SettingsManager after the window has been sized and shown.
func (sa *SpiceApp) rebuildPreferencesContent(initialTab string, queueDialogs bool) *SettingsManager {
	if sa.prefsWindow == nil {
		return nil
	}

	pw := sa.prefsWindow
	sm := NewSettingsManager(pw)
	sm.(*SettingsManager).queueDialogs = queueDialogs
	sm.RegisterOnSettingsSaved(func() {
		sa.RebuildTrayMenu()
		sa.scheduleStoreReviewForWindow(pw, func() bool { return sa.prefsWindow == pw })
	})

	// --- General Tab ---
	// Theme Selection
	themeOptions := []string{i18n.T("System"), i18n.T("Dark"), i18n.T("Light")}
	currentTheme := sa.appConfig.GetTheme()
	initialThemeIndex := 0
	for i, t := range themeOptions {
		if t == currentTheme {
			initialThemeIndex = i
			break
		}
	}

	// Stage 2 Power HUD trigger presets (platform-aware: Left Ctrl+Alt tap on Windows, Option+Tab on macOS)
	stage2Presets := keymap.Stage2TriggerPresets(runtime.GOOS)
	stage2Options := make([]string, len(stage2Presets))
	savedTrigger := keymap.NormalizeStage2Trigger(runtime.GOOS, keymap.Stage2TriggerID(wallpaper.GetInstance().GetStage2TriggerPreset()))
	initialTriggerIdx := 0
	for i, p := range stage2Presets {
		stage2Options[i] = stage2TriggerLabel(p.ID)
		if p.ID == savedTrigger {
			initialTriggerIdx = i
		}
	}

	// Language Selection
	langOptions := i18n.GetLanguageNames()
	langDisplayOptions := i18n.GetLanguageNames()
	langDisplayOptions[0] = i18n.T("System Default")
	currentLang := sa.appConfig.GetLanguage()
	initialLangIndex := 0
	for idx, l := range langOptions {
		if l == currentLang {
			initialLangIndex = idx
			break
		}
	}

	generalContainer := sm.RenderTabs(sa.buildAppPrefsTabsSchema(sm, themeOptions, initialThemeIndex, stage2Presets, stage2Options, initialTriggerIdx, langOptions, langDisplayOptions, initialLangIndex))

	// Initialize/Reset tab mapping
	sa.tabItems = make(map[string]*container.TabItem)

	generalTabItem := container.NewTabItem(i18n.T("App"), generalContainer)
	sa.tabItems["App"] = generalTabItem

	// --- Plugin Tabs ---
	var pluginTabItems []*container.TabItem
	for _, plugin := range sa.plugins {
		// Create a tab for each plugin
		prefsSchema := plugin.CreatePrefsSchema(sm)
		if prefsSchema != nil {
			pluginContainer := sm.RenderTabs(*prefsSchema)
			item := container.NewTabItem(plugin.Name(), pluginContainer)
			sa.tabItems[plugin.ID()] = item
			pluginTabItems = append(pluginTabItems, item)
		}
	}

	// Combine all tabs
	tabs := container.NewAppTabs(generalTabItem)
	sa.prefsTabs = tabs // Store reference for dynamic switching
	for _, item := range pluginTabItems {
		tabs.Append(item)
	}

	// Select the initial tab if specified
	if initialTab != "" {
		if item, ok := sa.tabItems[initialTab]; ok {
			tabs.Select(item)
		}
	}

	closeButton := widget.NewButton(i18n.T("Close"), func() {
		sa.prefsWindow.Close()
	})

	// Layout: Tabs take up the main space, Apply/Close buttons at the bottom
	prefsWindowLayout := container.NewBorder(nil, container.NewVBox(sm.GetApplySettingsButton(), container.NewHBox(layout.NewSpacer(), closeButton)), nil, nil, tabs)

	// Wrap in a minSizeOverride so Fyne doesn't enforce the full content height
	// as the window's minimum size. Without this, Fyne silently ignores Resize()
	// when the content's MinSize exceeds the target (e.g., accordion panels at 1352px
	// on a 1440px screen at 100% scaling).
	sa.prefsWindow.SetContent(newMinSizeContainer(prefsWindowLayout))
	sm.GetCheckAndEnableApplyFunc()() // Trigger initial UI dependency refresh
	return sm.(*SettingsManager)
}

// minSizeContainer wraps a CanvasObject and overrides its MinSize to prevent
// Fyne from enforcing the child's full content height as the window minimum.
// The child is still laid out at the full available size.
type minSizeContainer struct {
	widget.BaseWidget
	content fyne.CanvasObject
}

func newMinSizeContainer(content fyne.CanvasObject) *minSizeContainer {
	c := &minSizeContainer{content: content}
	c.ExtendBaseWidget(c)
	return c
}

func (m *minSizeContainer) CreateRenderer() fyne.WidgetRenderer {
	return &minSizeRenderer{content: m.content}
}

type minSizeRenderer struct {
	content fyne.CanvasObject
}

func (r *minSizeRenderer) Layout(size fyne.Size) {
	r.content.Resize(size)
	r.content.Move(fyne.NewPos(0, 0))
}

func (r *minSizeRenderer) MinSize() fyne.Size {
	// Report the content's width but a small height, so the window
	// can be resized shorter than the content's natural height.
	return fyne.NewSize(r.content.MinSize().Width, 100)
}

func (r *minSizeRenderer) Refresh() {
	r.content.Refresh()
}

func (r *minSizeRenderer) Objects() []fyne.CanvasObject {
	return []fyne.CanvasObject{r.content}
}

func (r *minSizeRenderer) Destroy() {}

// spiceTheme wraps any Fyne theme to apply the Spice brand accent color.
type spiceTheme struct {
	fyne.Theme
}

func (t *spiceTheme) Color(name fyne.ThemeColorName, variant fyne.ThemeVariant) color.Color {
	if name == theme.ColorNamePrimary {
		return color.NRGBA{R: 0xFF, G: 0x98, B: 0x00, A: 255} // Spice warm amber
	}
	return t.Theme.Color(name, variant)
}

// forcedVariantTheme forces a specific variant (Dark or Light) and applies the Spice accent.
type forcedVariantTheme struct {
	fyne.Theme
	variant fyne.ThemeVariant
}

func (t *forcedVariantTheme) Color(name fyne.ThemeColorName, _ fyne.ThemeVariant) color.Color {
	if name == theme.ColorNamePrimary {
		return color.NRGBA{R: 0xFF, G: 0x98, B: 0x00, A: 255} // Spice warm amber
	}
	return t.Theme.Color(name, t.variant)
}

// Start activates all plugins and runs the Fyne application
func (sa *SpiceApp) Start() {

	// Create the tray menu
	saInstance.CreateTrayMenu()
	if !config.IsStoreDistribution() {
		go sa.StartStartupUpdateCheck()
	}

	// Activate all plugins, then arm shortcut listeners once initial monitors are discovered
	go func() {
		time.Sleep(500 * time.Millisecond) // Wait for the tray menu to be created and the ui to be ready
		for _, plugin := range sa.plugins {
			plugin.Activate()
			utilLog.Printf("Activated plugin: %s", plugin.Name())
		}
		hotkey.StartListeners(sa)
	}()

	// Run the Fyne application
	sa.Run()
}

func shouldAllowGitHubUpdateCheck(isStoreDistribution, prefEnabled bool) bool {
	return !isStoreDistribution && prefEnabled
}

// StartStartupUpdateCheck performs a one-time check for updates on startup,
// and registers the callback for the nightly background check.
func (sa *SpiceApp) StartStartupUpdateCheck() {
	if config.IsStoreDistribution() {
		return
	}
	// Register a self-contained callback that the nightly scheduler invokes.
	// It owns the full lifecycle: preference check → network call → tray update.
	if plugin := wallpaper.GetInstance(); plugin != nil {
		plugin.SetUpdateCallback(func() {
			if !shouldAllowGitHubUpdateCheck(config.IsStoreDistribution(), sa.appConfig.GetUpdateCheckEnabled()) {
				utilLog.Print("Nightly update check skipped: disabled by user.")
				return
			}
			utilLog.Print("Nightly Maintenance: Checking for application updates...")
			updateInfo, err := util.CheckForUpdates(nil)
			if err != nil {
				utilLog.Printf("Nightly Maintenance: Update check failed: %v", err)
				return
			}
			sa.updateTrayMenu(updateInfo)
		})
	}

	// Perform the initial check after a short delay
	time.Sleep(1 * time.Minute)
	if !shouldAllowGitHubUpdateCheck(config.IsStoreDistribution(), sa.appConfig.GetUpdateCheckEnabled()) {
		utilLog.Print("Startup update check disabled by user.")
		return
	}
	utilLog.Print("Checking for application updates on startup...")
	updateInfo, err := util.CheckForUpdates(nil)
	if err != nil {
		utilLog.Printf("Update check failed: %v", err)
		return
	}
	sa.updateTrayMenu(updateInfo)
}

// updateTrayMenu adds or removes the "Update Available" menu item based on check results.
func (sa *SpiceApp) updateTrayMenu(info *util.CheckForUpdatesResult) {
	fyne.Do(func() {
		// First, create a new slice of items that excludes any previous update item.
		newItems := make([]*fyne.MenuItem, 0)
		for _, item := range sa.trayMenu.Items {
			if !strings.HasPrefix(item.Label, updateMenuItemPrefix) {
				newItems = append(newItems, item)
			}
		}
		sa.trayMenu.Items = newItems

		// If no update is available, we're done.
		if !info.UpdateAvailable {
			sa.trayMenu.Refresh()
			return
		}

		// If an update IS available, create the new menu item.
		releaseURL, err := url.Parse(info.ReleaseURL)
		if err != nil {
			utilLog.Printf("Could not parse release URL for update menu item: %v", err)
			return
		}
		utilLog.Printf("New version available: %s", info.LatestVersion)

		updateItem := sa.CreateMenuItem(
			fmt.Sprintf("%s%s", updateMenuItemPrefix, info.LatestVersion),
			func() {
				if err := sa.OpenURL(releaseURL); err != nil {
					utilLog.Printf("Failed to open release URL: %v", err)
				}
			},
			"download.png",
		)

		sa.trayMu.Lock()
		sa.pendingUpdateItem = updateItem
		sa.trayMu.Unlock()

		// Notify user of new version available
		sa.NotifyUser(i18n.T("Spice: Update Available"), i18n.Tf("Click the tray icon to download version {{.Version}}.", map[string]any{"Version": info.LatestVersion}))

		sa.RefreshTrayMenu()
	})
}

// RefreshTrayMenu triggers a full rebuild of the tray menu structure.
// We use RebuildTrayMenu (debounced) instead of a simple Refresh() to ensure
// the system tray driver cleanly replaces the menu items, preventing duplicates
// on platforms like Windows when labels change.
func (sa *SpiceApp) RefreshTrayMenu() {
	sa.RebuildTrayMenu()
}

// RebuildTrayMenu rebuilds the tray menu list from scratch with debouncing.
func (sa *SpiceApp) RebuildTrayMenu() {
	sa.trayMu.Lock()
	if sa.trayDebounce != nil {
		sa.trayDebounce.Stop()
		sa.trayDebounce = nil
	}
	if sa.trayLocked.Load() {
		sa.trayDirty.Store(true)
		sa.trayMu.Unlock()
		return
	}
	if sa.lazyTraySync.Load() && sa.trayIconSet {
		sa.trayDirty.Store(true)
		sa.trayMu.Unlock()
		return
	}

	sa.trayDebounce = time.AfterFunc(300*time.Millisecond, func() {
		if sa.trayLocked.Load() {
			sa.trayDirty.Store(true)
			return
		}
		fyne.Do(func() {
			if sa.trayLocked.Load() {
				sa.trayDirty.Store(true)
				return
			}
			sa.CreateTrayMenu()
		})
	})
	sa.trayMu.Unlock()
}

// RebuildTrayMenuImmediate cancels any pending debounced rebuild and rebuilds now.
// Used on macOS when the cursor crosses displays, so the menu is already correct
// before the user clicks the tray icon on the new display.
func (sa *SpiceApp) RebuildTrayMenuImmediate() {
	sa.trayMu.Lock()
	if sa.trayDebounce != nil {
		sa.trayDebounce.Stop()
		sa.trayDebounce = nil
	}
	sa.trayMu.Unlock()
	if sa.trayLocked.Load() {
		sa.trayDirty.Store(true)
		return
	}
	fyne.Do(func() {
		if sa.trayLocked.Load() {
			sa.trayDirty.Store(true)
			return
		}
		sa.CreateTrayMenu()
	})
}

// decodeGifToFrames decodes a GIF and pre-renders each frame onto a canvas
// handling disposal methods to prevent artifacts.
func decodeGifToFrames(data []byte) ([]image.Image, []time.Duration, error) {
	g, err := gif.DecodeAll(bytes.NewReader(data))
	if err != nil {
		return nil, nil, err
	}

	width, height := g.Config.Width, g.Config.Height
	numFrames := len(g.Image)
	frames := make([]image.Image, numFrames)
	delays := make([]time.Duration, numFrames)

	// Canvas to draw on (accumulates frames)
	canvasImg := image.NewRGBA(image.Rect(0, 0, width, height))

	for i, frame := range g.Image {
		// Handle disposal of previous frame
		// Disposal limits:
		// 1: Do not dispose (Keep) -> Default behavior of drawing over
		// 2: Restore to background -> Clear the area of the previous frame
		// 3: Restore to previous -> Not supported by standard image/draw efficiently, but rare.
		//    We approximated by handling 2.
		// Note: We process disposal BEFORE drawing current frame (Wait, spec says disposal happens AFTER display)
		// Actually, in a loop:
		// 1. Compose current frame onto canvas
		// 2. Save canvas as "Display Frame"
		// 3. Apply disposal to canvas for NEXT iteration

		// Standard "draw over"
		draw.Draw(canvasImg, frame.Bounds(), frame, frame.Bounds().Min, draw.Over)

		// Save a copy for display
		// We must copy because canvasImg will change
		displayFrame := image.NewRGBA(canvasImg.Bounds())
		draw.Draw(displayFrame, canvasImg.Bounds(), canvasImg, image.Point{}, draw.Src)
		frames[i] = displayFrame

		// Calculate delay
		delay := time.Duration(g.Delay[i]) * 10 * time.Millisecond
		if delay == 0 {
			delay = 100 * time.Millisecond
		}
		delays[i] = delay

		// Handle Disposal for NEXT frame
		disposal := g.Disposal[i]
		if disposal == 2 { // Restore to background
			// Clear the *current frame's* bounds from the canvas
			draw.Draw(canvasImg, frame.Bounds(), image.Transparent, image.Point{}, draw.Src)
		}
	}

	return frames, delays, nil
}

// CreateAboutSplash creates an animated splash screen for the "About" dialog.
func (sa *SpiceApp) CreateAboutSplash() {
	defer func() {
		if r := recover(); r != nil {
			errStr := fmt.Sprintf("%v", r)
			utilLog.Printf("ERROR: PANIC in CreateAboutSplash (likely stale GLFW context): %v", errStr)
			if strings.Contains(strings.ToLower(errStr), "apiunavailable") || strings.Contains(strings.ToLower(errStr), "wgl") || strings.Contains(strings.ToLower(errStr), "opengl") {
				ShowNativeFallbackAlert(i18n.T("Graphics Error"), i18n.T("Spice requires OpenGL 2.0+ or hardware acceleration to show windows. The application will continue to run in the background. Please try rebooting your machine to restore graphics functionality."))
			}
		}
	}()
	if sa.splash != nil {
		return // Already showing
	}

	// Use the driver's native splash window creation
	drv, ok := sa.Driver().(desktop.Driver)
	if !ok {
		return // Not supported on this platform
	}
	splashWindow := drv.CreateSplashWindow()

	// Load the raw GIF data
	gifData, err := sa.assetMgr.GetRawImage("about_splash.gif")
	if err != nil {
		utilLog.Printf("Failed to load about_splash.gif: %v", err)
		return
	}

	// Pre-render frames to fix artifacts
	frames, delays, err := decodeGifToFrames(gifData)
	if err != nil {
		utilLog.Printf("Failed to decode GIF: %v", err)
		return
	}

	// Create initial image canvas
	img := canvas.NewImageFromImage(frames[0])
	img.FillMode = canvas.ImageFillContain
	img.ScaleMode = canvas.ImageScaleSmooth

	// Layout: Layer the version (+ Lite badge when applicable) over the image
	content := container.NewStack(img, buildSplashOverlay(config.AppVersion, config.IsLite()))

	splashWindow.SetContent(content)
	splashWindow.Resize(fyne.NewSize(300, 300)) // Scaled to 300px (Original)
	centerWindowOnMonitor(splashWindow, activeMonitorBounds())
	sa.splash = splashWindow
	sa.beginForegroundWindow("about")
	sa.splash.Show()

	// Start manual animation loop with pre-rendered frames
	go func() {
		defer func() {
			fyne.Do(func() {
				if sa.splash != nil {
					sa.splash.Hide()
					sa.splash = nil
				}
				sa.endForegroundWindow("about")
			})
		}()

		// One full cycle
		for i, frame := range frames {
			// Check if closed externally
			if sa.splash == nil {
				return
			}

			// Update frame
			currentFrame := frame
			fyne.Do(func() {
				img.Image = currentFrame
				img.Refresh()
			})

			time.Sleep(delays[i])
		}
	}()
}

// mcpAccessModeLabel maps an api.MCPAccessMode to its localized user-facing dropdown label
// using static i18n.T literals so gen_i18n validates every locale.
func mcpAccessModeLabel(mode api.MCPAccessMode) string {
	switch api.NormalizeMCPAccessMode(string(mode)) {
	case api.MCPAccessLocalhost:
		return i18n.T("This Machine Only (127.0.0.1)")
	case api.MCPAccessLAN:
		return i18n.T("Local Network (0.0.0.0)")
	default:
		return i18n.T("Disabled")
	}
}

func (sa *SpiceApp) activePreferencesTabID() string {
	activeID := "App"
	if sa == nil || sa.prefsTabs == nil {
		return activeID
	}
	selected := sa.prefsTabs.Selected()
	for id, item := range sa.tabItems {
		if item == selected {
			return id
		}
	}
	return activeID
}

func (sa *SpiceApp) reportMCPBindError(err error) {
	if sa == nil || err == nil {
		return
	}
	msg := i18n.T("Error: ") + err.Error()
	if sa.App != nil {
		sa.NotifyUser(i18n.T("AI & MCP Server"), msg)
	}
	fyne.Do(func() {
		if sa.prefsWindow != nil {
			dialog.ShowError(err, sa.prefsWindow)
		}
	})
}

func (sa *SpiceApp) buildAppPrefsTabsSchema(
	sm setting.SettingsManager,
	themeOptions []string,
	initialThemeIndex int,
	stage2Presets []keymap.Stage2TriggerPreset,
	stage2Options []string,
	initialTriggerIdx int,
	langOptions []string,
	langDisplayOptions []string,
	initialLangIndex int,
) schema.TabsSchema {
	generalPanel := &schema.PanelSchema{
		Sections: []schema.SectionSchema{
			{
				Title:       i18n.T("Appearance & Language"),
				Description: i18n.T("Choose your theme and display language."),
				Items: []schema.ItemSchema{
					schema.SelectItem{
						Name:         "theme",
						Options:      themeOptions,
						InitialValue: initialThemeIndex,
						Label:        i18n.T("Theme:"),
						Help:         i18n.T("Select the application theme."),
						ApplyFunc: func(val interface{}) {
							selectedIndex := val.(int)
							if selectedIndex < 0 || selectedIndex >= len(themeOptions) {
								return
							}
							selectedTheme := themeOptions[selectedIndex]
							sa.appConfig.SetTheme(selectedTheme)

							switch selectedTheme {
							case "Dark":
								sa.Settings().SetTheme(&forcedVariantTheme{Theme: theme.DefaultTheme(), variant: theme.VariantDark})
							case "Light":
								sa.Settings().SetTheme(&forcedVariantTheme{Theme: theme.DefaultTheme(), variant: theme.VariantLight})
							default:
								sa.Settings().SetTheme(&spiceTheme{Theme: theme.DefaultTheme()})
							}
							sa.syncDarkThemeCache()
						},
					},
					schema.SelectItem{
						Name:         "language",
						Options:      langDisplayOptions,
						InitialValue: initialLangIndex,
						Label:        i18n.T("Language:"),
						Help:         i18n.T("Select the application language. Restart may be required for full effect."),
						NeedsRefresh: true,
						ApplyFunc: func(val interface{}) {
							selectedIndex := val.(int)
							if selectedIndex < 0 || selectedIndex >= len(langOptions) {
								return
							}
							selectedLang := langOptions[selectedIndex]
							sa.appConfig.SetLanguage(selectedLang)
							i18n.SetLanguage(selectedLang)

							if srv := api.GetServer(); srv != nil {
								if err := srv.BroadcastLanguage(i18n.GetLanguage()); err != nil {
									utilLog.Printf("Failed to broadcast language change to extensions: %v", err)
								}
							}

							sa.RebuildPreferencesContent(sa.activePreferencesTabID())
							sa.RebuildTrayMenu()
						},
					},
				},
			},
			{
				Title:       i18n.T("Startup & System"),
				Description: i18n.T("Configure login startup, notifications, updates, and diagnostics."),
				Items: []schema.ItemSchema{
					schema.ButtonItem{
						Name:       "manageWindowsStartup",
						Label:      i18n.T("Start with Windows:"),
						Help:       i18n.T("Spice registers itself to start with Windows. Click to open Windows Settings to enable or disable this feature."),
						ButtonText: i18n.T("Manage in Windows Settings"),
						OnPressed: func() {
							u, _ := url.Parse("ms-settings:startupapps")
							if u != nil {
								_ = sa.OpenURL(u)
							}
						},
						VisibleIf: func() bool {
							return runtime.GOOS == "windows"
						},
					},
					schema.ButtonItem{
						Name:       "manageMacStartup",
						Label:      i18n.T("Start at Login:"),
						Help:       i18n.T("Click to open macOS System Settings to add or remove Spice from your Login Items."),
						ButtonText: i18n.T("Manage in macOS Settings"),
						OnPressed: func() {
							_ = exec.Command("open", "x-apple.systempreferences:com.apple.LoginItems-Settings.extension").Start()
						},
						VisibleIf: func() bool {
							return runtime.GOOS == "darwin"
						},
					},
					schema.BoolItem{
						Name:         "enableNotifications",
						InitialValue: sa.appConfig.GetAppNotificationsEnabled(),
						Label:        i18n.T("Enable System Notifications:"),
						Help:         i18n.T("Enable or disable system notifications from Spice."),
						ApplyFunc: func(b bool) {
							sa.appConfig.SetAppNotificationsEnabled(b)
						},
					},
					schema.BoolItem{
						Name:         "enableUpdateCheck",
						InitialValue: sa.appConfig.GetUpdateCheckEnabled(),
						Label:        i18n.T("Enable New Version Check:"),
						Help:         i18n.T("Automatically check for new versions of Spice on startup."),
						ApplyFunc: func(b bool) {
							sa.appConfig.SetUpdateCheckEnabled(b)
						},
						VisibleIf: func() bool { return !config.IsStoreDistribution() },
					},
					schema.BoolItem{
						Name:         "enableDebugLogging",
						InitialValue: sa.appConfig.GetDebugLoggingEnabled(),
						Label:        i18n.T("Enable Debug Logging:"),
						Help:         i18n.T("Write verbose debug entries to the log file. Useful for troubleshooting."),
						ApplyFunc: func(b bool) {
							sa.appConfig.SetDebugLoggingEnabled(b)
							utilLog.SetDebugEnabled(b)
						},
					},
				},
			},
		},
	}

	legendItems := []schema.ItemSchema{
		shortcutLegendRow("Tab / Shift+Tab / 0–9", i18n.T("Cycle target (ALL → #1 → #2) or jump directly (0 = ALL)"), true),
		shortcutLegendRow("← / →  (V / B)", i18n.T("Previous / Next wallpaper (ALL or targeted display)"), true),
		shortcutLegendRow("P / R", i18n.T("Pause or resume rotation / Shuffle deck (ALL or targeted display)"), true),
		shortcutLegendRow("↑ / ↓", i18n.T("Favorite or unfavorite / Delete & block image (targeted display)"), true),
		shortcutLegendRow("Q W E / A S D / Z X C, G", i18n.T("9-way crop anchor grid and Auto smart crop (targeted display)"), true),
		shortcutLegendRow("F (M) / I", i18n.T("Toggle virtual gallery frame / Open image source in browser (targeted display)"), true),
	}
	if wp := wallpaper.GetInstance(); wp != nil && wp.IsAskChilliAllowed() {
		legendItems = append(legendItems,
			shortcutLegendRow("Space", i18n.T("Ask Chilli — find wallpapers or control displays by typing"), true),
			shortcutLegendRow("H / O / Esc", i18n.T("Toggle Focus Mode / Open Preferences / Close quick bar"), false),
		)
	} else {
		legendItems = append(legendItems,
			shortcutLegendRow("H / O / Space, Esc", i18n.T("Toggle Focus Mode / Open Preferences / Close quick bar"), false),
		)
	}
	legendItems = append(legendItems, schema.HyperlinkItem{
		ID:   "shortcutsLink",
		Text: i18n.T("View all shortcuts →"),
		URL:  "https://github.com/dixieflatline76/Spice/blob/main/docs/user_guide.md#keyboard-shortcuts",
	})

	shortcutsPanel := &schema.PanelSchema{
		Sections: []schema.SectionSchema{
			{
				Title:       i18n.T("Keyboard Shortcuts & Quick Bar"),
				Description: i18n.T("Configure the floating quick bar shortcut for all-display and per-display wallpaper control."),
				Items: []schema.ItemSchema{
					schema.BoolItem{
						Name:         "enableQuickBar",
						InitialValue: wallpaper.GetInstance().IsQuickBarShortcutEnabled(),
						Label:        i18n.T("Enable quick bar shortcut:"),
						Help:         i18n.T("Summon a floating quick bar on the monitor under your pointer to control all displays, target individual screens, or adjust the 9-way crop grid."),
						ApplyFunc: func(val bool) {
							wallpaper.GetInstance().SetQuickBarShortcutEnabled(val)
							hotkey.StartListeners(sa)
						},
					},
					schema.SelectItem{
						Name:         "stage2TriggerPreset",
						Options:      stage2Options,
						InitialValue: initialTriggerIdx,
						Label:        i18n.T("Quick bar trigger:"),
						Help:         i18n.T("Choose how to summon the floating per-display quick bar."),
						ApplyFunc: func(val interface{}) {
							idx := val.(int)
							if idx < 0 || idx >= len(stage2Presets) {
								return
							}
							wallpaper.GetInstance().SetStage2TriggerPreset(string(stage2Presets[idx].ID))
							hotkey.StartListeners(sa)
						},
						EnabledIf: func() bool {
							v := sm.GetValue("enableQuickBar")
							return v == nil || v.(bool)
						},
					},
					schema.SliderItem{
						Name:         "powerHUDTimeout",
						Label:        i18n.T("Quick bar auto-close delay (sec):"),
						Help:         i18n.T("Seconds before the floating quick bar closes automatically when idle."),
						Min:          wallpaper.MinPowerHUDTimeoutSeconds,
						Max:          wallpaper.MaxPowerHUDTimeoutSeconds,
						Step:         wallpaper.PowerHUDTimeoutStepSeconds,
						Format:       "%.1fs",
						InitialValue: wallpaper.GetInstance().GetPowerHUDTimeoutSeconds(),
						ApplyFunc: func(val float64) {
							wallpaper.GetInstance().SetPowerHUDTimeoutSeconds(val)
							hotkey.StartListeners(sa)
						},
						EnabledIf: func() bool {
							v := sm.GetValue("enableQuickBar")
							return v == nil || v.(bool)
						},
					},
					schema.SelectItem{
						Name:         "quickBarStyle",
						Options:      wallpaper.GetQuickBarStyleOptions(),
						InitialValue: int(wallpaper.GetInstance().GetQuickBarStyleMode()),
						Label:        i18n.T("Quick bar style:"),
						Help:         i18n.T("Show helper labels on the floating quick bar while learning shortcuts, or keep it compact."),
						ApplyFunc: func(val interface{}) {
							wallpaper.GetInstance().SetQuickBarStyleMode(wallpaper.QuickBarStyleMode(val.(int)))
						},
						EnabledIf: func() bool {
							v := sm.GetValue("enableQuickBar")
							return v == nil || v.(bool)
						},
					},
				},
			},
			{
				Title:       i18n.T("Quick Bar Key Reference"),
				Description: i18n.T("Once summoned, tap single keys to control all displays or a targeted screen:"),
				Compact:     true,
				Items:       legendItems,
			},
		},
	}

	subTabs := []schema.TabItemSchema{
		{
			Title:    i18n.T("General"),
			IconName: "settings",
			Panel:    generalPanel,
		},
		{
			Title:    i18n.T("Shortcuts"),
			IconName: "grid",
			Panel:    shortcutsPanel,
		},
	}

	if wp := wallpaper.GetInstance(); wp != nil {
		if mcpSection := sa.buildMCPPreferencesSection(sm, wp, wp.IsMCPAllowed(), api.DetectPrimaryLANIPv4()); mcpSection != nil {
			subTabs = append(subTabs, schema.TabItemSchema{
				Title:    i18n.T("AI & MCP"),
				IconName: "computer",
				Panel: &schema.PanelSchema{
					Sections: []schema.SectionSchema{*mcpSection},
				},
			})
		}
	}

	selectedIdx := sa.appSubTabIdx
	if selectedIdx < 0 || selectedIdx >= len(subTabs) {
		selectedIdx = 0
		sa.appSubTabIdx = 0
	}

	return schema.TabsSchema{
		Location: schema.TabLocationLeading,
		Selected: selectedIdx,
		OnSelected: func(idx int) {
			sa.appSubTabIdx = idx
		},
		Items: subTabs,
	}
}

func (sa *SpiceApp) buildMCPPreferencesSection(sm setting.SettingsManager, wp *wallpaper.Plugin, mcpAllowed bool, detectedLANIP string) *schema.SectionSchema {
	if wp == nil || !mcpAllowed {
		return nil
	}

	mcpModes := []api.MCPAccessMode{
		api.MCPAccessDisabled,
		api.MCPAccessLocalhost,
		api.MCPAccessLAN,
	}
	mcpModeOptions := make([]string, len(mcpModes))
	savedMode := wp.GetMCPAccessMode()
	initialModeIdx := 0
	for i, m := range mcpModes {
		mcpModeOptions[i] = mcpAccessModeLabel(m)
		if m == savedMode {
			initialModeIdx = i
		}
	}

	savedPort := wp.GetMCPPort()
	localURL, lanURL, hasLANIP := api.FormatMCPEndpointURLs(savedPort, detectedLANIP)

	selectedMCPMode := func() api.MCPAccessMode {
		if val := sm.GetValue("mcpAccessMode"); val != nil {
			if idx, ok := val.(int); ok && idx >= 0 && idx < len(mcpModes) {
				return mcpModes[idx]
			}
		}
		return wp.GetMCPAccessMode()
	}

	liveMCPPort := func() int {
		if val := sm.GetValue("mcpPort"); val != nil {
			if raw, ok := val.(string); ok {
				if p, kind := api.ParseAndValidateMCPPort(raw); kind == api.MCPPortOK {
					return p
				}
			}
		}
		return wp.GetMCPPort()
	}

	copyToClipboard := func(text string) {
		if sa != nil && sa.App != nil {
			if cb := sa.Clipboard(); cb != nil {
				cb.SetContent(text)
			}
		}
	}

	var mcpDirtyApplied bool
	var mcpPortDirtyApplied bool
	sm.RegisterOnSettingsSaved(func() {
		if !mcpDirtyApplied {
			return
		}
		portChanged := mcpPortDirtyApplied
		mcpDirtyApplied = false
		mcpPortDirtyApplied = false
		if srv := api.GetServer(); srv != nil {
			srv.ApplyMCPConfigAsync(wp.GetMCPAccessMode(), wp.GetMCPPort(), sa.reportMCPBindError)
		}
		if portChanged && sa.prefsWindow != nil && sa.prefsTabs != nil {
			sa.RebuildPreferencesContent(sa.activePreferencesTabID())
		}
	})

	lanHelpText := i18n.Tf("LAN endpoint: {{.LANURL}} (or {{.LocalURL}} on this machine; Transport: Streamable HTTP).\nPaste the LAN URL into OpenWebUI, AnythingLLM, or llama.cpp on your local server. Approve any OS firewall prompt after clicking Apply Changes; enable only on trusted private networks.", map[string]any{
		"LANURL":   lanURL,
		"LocalURL": localURL,
	})
	if !hasLANIP {
		lanHelpText = i18n.Tf("LAN endpoint: {{.LANURL}} (no active private IPv4 detected right now; {{.LocalURL}} works on this machine).\nConnect to Wi-Fi or Ethernet and reopen Preferences to copy your LAN IP. Enable only on trusted private networks.", map[string]any{
			"LANURL":   lanURL,
			"LocalURL": localURL,
		})
	}

	return &schema.SectionSchema{
		Title:       i18n.T("AI & MCP Server"),
		Description: i18n.T("Connect MCP-compatible AI assistants (OpenWebUI, AnythingLLM, llama.cpp, Claude Desktop, Cursor) to inspect displays, preview wallpapers, control rotation, and add collections in plain language."),
		Items: []schema.ItemSchema{
			schema.SelectItem{
				Name:         "mcpAccessMode",
				Options:      mcpModeOptions,
				InitialValue: initialModeIdx,
				Label:        i18n.T("MCP server access:"),
				Help:         i18n.T("Choose whether AI assistants can connect from this computer only, from other devices on your private local network, or keep the MCP endpoint turned off."),
				ApplyFunc: func(val interface{}) {
					idx, ok := val.(int)
					if !ok || idx < 0 || idx >= len(mcpModes) {
						return
					}
					wp.SetMCPAccessMode(mcpModes[idx])
					mcpDirtyApplied = true
				},
			},
			schema.TextItem{
				Name:         "mcpPort",
				Label:        i18n.T("MCP port:"),
				PlaceHolder:  strconv.Itoa(api.DefaultMCPPort),
				InitialValue: strconv.Itoa(savedPort),
				IsNumeric:    true,
				Help:         i18n.T("TCP port for the MCP server (1024-65535). Leave as 49453 or clear to use the default port."),
				Validator: func(s string) error {
					_, kind := api.ParseAndValidateMCPPort(s)
					switch kind {
					case api.MCPPortErrReservedBridge:
						return errors.New(i18n.T("Port 49452 is reserved for Spice's local browser extension"))
					case api.MCPPortErrRange:
						return errors.New(i18n.T("Port must be between 1024 and 65535"))
					default:
						return nil
					}
				},
				ApplyFunc: func(val string) {
					p, kind := api.ParseAndValidateMCPPort(val)
					if kind != api.MCPPortOK {
						return
					}
					wp.SetMCPPort(p)
					mcpDirtyApplied = true
					mcpPortDirtyApplied = true
				},
				VisibleIf: func() bool {
					return selectedMCPMode() != api.MCPAccessDisabled
				},
			},
			schema.ButtonItem{
				Name:       "copyMCPLocalURL",
				Label:      i18n.T("Local MCP endpoint:"),
				ButtonText: i18n.T("Copy Local URL"),
				Help: i18n.Tf("Endpoint: {{.URL}} (Transport: Streamable HTTP).\nPaste this URL into an MCP client running on this computer, then click Apply Changes.", map[string]any{
					"URL": localURL,
				}),
				OnPressed: func() {
					urlNow, _, _ := api.FormatMCPEndpointURLs(liveMCPPort(), detectedLANIP)
					copyToClipboard(urlNow)
				},
				VisibleIf: func() bool {
					return selectedMCPMode() == api.MCPAccessLocalhost
				},
			},
			schema.ButtonItem{
				Name:       "copyMCPLANURL",
				Label:      i18n.T("Network MCP endpoint:"),
				ButtonText: i18n.T("Copy Network URL"),
				Help:       lanHelpText,
				OnPressed: func() {
					_, lanNow, okLAN := api.FormatMCPEndpointURLs(liveMCPPort(), detectedLANIP)
					if okLAN {
						copyToClipboard(lanNow)
					}
				},
				EnabledIf: func() bool {
					return hasLANIP
				},
				VisibleIf: func() bool {
					return selectedMCPMode() == api.MCPAccessLAN
				},
			},
			schema.HyperlinkItem{
				ID:   "mcpSetupGuideLink",
				Text: i18n.T("View MCP setup guide →"),
				URL:  "https://github.com/dixieflatline76/Spice/blob/main/docs/user_guide.md#model-context-protocol-mcp-server",
			},
		},
	}
}

func shortcutLegendRow(keys, desc string, showSep bool) schema.HorizontalRowItem {
	return schema.HorizontalRowItem{
		ShowSeparator: showSep,
		Items: []schema.ItemSchema{
			schema.LabelItem{Text: keys, IsTitle: true},
			schema.LabelItem{Text: desc},
		},
	}
}

// stage2TriggerLabel maps a Stage2TriggerID to its localized user-facing dropdown label
// using static i18n.T literals so gen_i18n validates every locale.
func stage2TriggerLabel(id keymap.Stage2TriggerID) string {
	switch id {
	case keymap.TriggerOptionTab:
		return i18n.T("Option + Tab (⌥⇥)")
	case keymap.TriggerCtrlOptSpace:
		return i18n.T("Control + Option + Space (⌃⌥Space)")
	case keymap.TriggerCtrlCmdBackslash:
		return i18n.T("Control + Command + \\ (⌃⌘\\)")
	case keymap.TriggerLeftModsTap:
		return i18n.T("Tap Left Ctrl + Left Alt")
	case keymap.TriggerCtrlAltBackslash:
		return i18n.T("Ctrl + Alt + \\")
	case keymap.TriggerCtrlAltSpace:
		return i18n.T("Ctrl + Alt + Space")
	default:
		return string(id)
	}
}

func (sa *SpiceApp) syncDarkThemeCache() {
	if sa == nil || sa.App == nil || fyne.CurrentApp() == nil {
		return
	}
	sa.darkThemeCached.Store(anchorIsDarkTheme())
	sa.darkThemeInit.Store(true)
}

// IsDarkTheme reports whether Spice is currently rendering in Dark mode
// (implements pkg/hotkey/adapters.ThemeReader without coupling core/hudrender to Fyne).
// Uses a lock-free atomic cache once initialized so hotkey HUD summons never contend on Fyne locks.
func (sa *SpiceApp) IsDarkTheme() bool {
	if sa == nil || sa.App == nil || fyne.CurrentApp() == nil {
		return true
	}
	if sa.darkThemeInit.Load() {
		return sa.darkThemeCached.Load()
	}
	dark := anchorIsDarkTheme()
	sa.darkThemeCached.Store(dark)
	sa.darkThemeInit.Store(true)
	return dark
}

// Anchor popup shared palette — theme-aware highlight colors.
// Active amber is consistent across themes; inactive/text adapt for readability.
func anchorIsDarkTheme() bool {
	settings := fyne.CurrentApp().Settings()
	// Check if Spice has forced a specific theme variant
	if ft, ok := settings.Theme().(*forcedVariantTheme); ok {
		return ft.variant == theme.VariantDark
	}
	// Fall back to system theme
	return settings.ThemeVariant() == theme.VariantDark
}

func anchorCellInactiveColor() color.NRGBA {
	if anchorIsDarkTheme() {
		return color.NRGBA{R: 50, G: 50, B: 58, A: 255} // dark slate
	}
	return color.NRGBA{R: 220, G: 220, B: 225, A: 255} // light gray
}

func anchorCellActiveColor() color.NRGBA {
	return color.NRGBA{R: 0xFF, G: 0x98, B: 0x00, A: 255} // warm amber (both themes)
}

func anchorTextActiveColor() color.NRGBA {
	return color.NRGBA{R: 30, G: 30, B: 35, A: 255} // dark text on amber (both themes)
}

func anchorTextInactiveColor() color.NRGBA {
	if anchorIsDarkTheme() {
		return color.NRGBA{R: 200, G: 200, B: 210, A: 255} // light text on dark
	}
	return color.NRGBA{R: 50, G: 50, B: 58, A: 255} // dark text on light
}

func anchorHeaderColor() color.NRGBA {
	if anchorIsDarkTheme() {
		return color.NRGBA{R: 220, G: 220, B: 225, A: 255}
	}
	return color.NRGBA{R: 40, G: 40, B: 45, A: 255}
}

func anchorDescColor() color.NRGBA {
	if anchorIsDarkTheme() {
		return color.NRGBA{R: 120, G: 120, B: 130, A: 255}
	}
	return color.NRGBA{R: 100, G: 100, B: 110, A: 255}
}

func anchorMonitorColor() color.NRGBA {
	if anchorIsDarkTheme() {
		return color.NRGBA{R: 150, G: 150, B: 160, A: 255}
	}
	return color.NRGBA{R: 70, G: 70, B: 80, A: 255}
}

// anchorCell is a tappable canvas-based grid cell for the anchor popup.
// It renders a colored rectangle background with a centered pixel art icon.
type anchorCell struct {
	widget.BaseWidget
	active   bool
	disabled bool
	icon     image.Image
	onTapped func()
	bg       *canvas.Rectangle
	img      *canvas.Image
}

func newAnchorCell(icon image.Image, active bool, disabled bool, onTapped func()) *anchorCell {
	c := &anchorCell{
		icon:     icon,
		active:   active,
		disabled: disabled,
		onTapped: onTapped,
	}
	c.ExtendBaseWidget(c)
	return c
}

func (c *anchorCell) Tapped(_ *fyne.PointEvent) {
	if c.disabled {
		return
	}
	if c.onTapped != nil {
		c.onTapped()
	}
}

func (c *anchorCell) CreateRenderer() fyne.WidgetRenderer {
	bgColor := anchorCellInactiveColor()
	if c.active {
		bgColor = anchorCellActiveColor()
	}
	if c.disabled {
		bgColor.A = 80
	}

	c.bg = canvas.NewRectangle(bgColor)
	c.bg.CornerRadius = 6

	c.img = canvas.NewImageFromImage(c.icon)
	c.img.FillMode = canvas.ImageFillContain
	c.img.ScaleMode = canvas.ImageScalePixels // Preserve pixel art crispness
	if c.disabled {
		c.img.Translucency = 0.6
	}

	return &anchorCellRenderer{
		cell:    c,
		objects: []fyne.CanvasObject{c.bg, c.img},
	}
}

type anchorCellRenderer struct {
	cell    *anchorCell
	objects []fyne.CanvasObject
}

func (r *anchorCellRenderer) Layout(size fyne.Size) {
	r.cell.bg.Resize(size)
	r.cell.bg.Move(fyne.NewPos(0, 0))

	// Center the icon with padding inside the cell
	pad := float32(8)
	iconSize := fyne.NewSize(size.Width-pad*2, size.Height-pad*2)
	r.cell.img.Resize(iconSize)
	r.cell.img.Move(fyne.NewPos(pad, pad))
}

func (r *anchorCellRenderer) MinSize() fyne.Size {
	return fyne.NewSize(64, 56)
}

func (r *anchorCellRenderer) Refresh() {
	bgColor := anchorCellInactiveColor()
	if r.cell.active {
		bgColor = anchorCellActiveColor()
	}
	if r.cell.disabled {
		bgColor.A = 80
	}
	r.cell.bg.FillColor = bgColor
	r.cell.bg.Refresh()

	if r.cell.disabled {
		r.cell.img.Translucency = 0.6
	} else {
		r.cell.img.Translucency = 0.0
	}
	r.cell.img.Refresh()
}

func (r *anchorCellRenderer) Destroy() {}

func (r *anchorCellRenderer) Objects() []fyne.CanvasObject {
	return r.objects
}

// tappableContainer is a simple tappable wrapper for any content.
type tappableContainer struct {
	widget.BaseWidget
	onTapped func()
	content  fyne.CanvasObject
}

func newTappableContainer(onTapped func(), content fyne.CanvasObject) *tappableContainer {
	t := &tappableContainer{onTapped: onTapped, content: content}
	t.ExtendBaseWidget(t)
	return t
}

func (t *tappableContainer) Tapped(_ *fyne.PointEvent) {
	if t.onTapped != nil {
		t.onTapped()
	}
}

func (t *tappableContainer) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(t.content)
}

// loadAnchorIcons derives all 9 directional icons from the existing next.png asset
// via imaging transforms. For center, a clean crosshair is drawn programmatically.
func (sa *SpiceApp) loadAnchorIcons(size int) [9]image.Image {
	var icons [9]image.Image

	// Load the existing next.png icon (glossy red arrow pointing →)
	res, err := sa.assetMgr.GetIcon("next.png")
	if err != nil {
		utilLog.Printf("[WARN] Failed to load next.png for anchor icons: %v", err)
		return icons
	}

	baseImg, _, err := image.Decode(bytes.NewReader(res.Content()))
	if err != nil {
		utilLog.Printf("[WARN] Failed to decode next.png: %v", err)
		return icons
	}

	// Resize to target size for crisp display
	arrow := imaging.Resize(baseImg, size, size, imaging.Lanczos)

	// Grid layout:  ↖(0)  ↑(1)  ↗(2)
	//               ←(3)  ●(4)  →(5)
	//               ↙(6)  ↓(7)  ↘(8)

	// Cardinal directions from the → base
	icons[5] = arrow                    // → = original
	icons[3] = imaging.FlipH(arrow)     // ← = flip horizontal
	icons[1] = imaging.Rotate90(arrow)  // ↑ = rotate 90° CCW
	icons[7] = imaging.Rotate270(arrow) // ↓ = rotate 90° CW

	// Diagonal directions: rotate the base arrow 45°
	diag := imaging.Rotate(arrow, 45, color.Transparent)
	// Rotate produces a larger canvas; crop back to size
	diag = imaging.CropCenter(diag, size, size)
	icons[2] = diag                               // ↗ = 45° CCW
	icons[0] = imaging.FlipH(diag)                // ↖ = flip horizontal
	icons[8] = imaging.FlipV(diag)                // ↘ = flip vertical
	icons[6] = imaging.FlipH(imaging.FlipV(diag)) // ↙ = flip both

	// Center: draw a clean crosshair programmatically
	icons[4] = drawCrosshair(size, color.NRGBA{R: 220, G: 60, B: 40, A: 255})

	return icons
}

// drawCrosshair renders a simple crosshair/target icon with real alpha transparency.
func drawCrosshair(size int, col color.NRGBA) image.Image {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	cx, cy := size/2, size/2
	radius := size * 3 / 8
	thickness := max(size/12, 2)
	dotRadius := max(size/10, 2)

	// Draw circle outline
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			dx := x - cx
			dy := y - cy
			dist := dx*dx + dy*dy
			outer := radius * radius
			inner := (radius - thickness) * (radius - thickness)
			if dist <= outer && dist >= inner {
				img.SetNRGBA(x, y, col)
			}
		}
	}

	// Draw center dot
	for y := cy - dotRadius; y <= cy+dotRadius; y++ {
		for x := cx - dotRadius; x <= cx+dotRadius; x++ {
			dx := x - cx
			dy := y - cy
			if dx*dx+dy*dy <= dotRadius*dotRadius {
				img.SetNRGBA(x, y, col)
			}
		}
	}

	return img
}

// ShowAnchorPopup displays the 3×3 crop anchor selection popup.
// This is the ADAPTER implementation — it owns window lifecycle and OpenGL recovery.
// The window stays open after selection, showing a processing overlay and redrawing
// with the updated active anchor when reprocessing completes.
// ShowTuneImagePopup displays the popup for tuning images.
func (sa *SpiceApp) ShowTuneImagePopup(monitorID int, displayLabel string, monitorBounds image.Rectangle, currentOpts provider.TuningOptions, effectiveOpts provider.TuningOptions, labels [9]string, values [9]provider.CropAnchor, lockFrame bool, onSelect func(opts provider.TuningOptions, onDone func()), onClose func()) {
	// Guard: skip if OpenGL is unavailable.
	if !sysinfo.CanCreateWindows() {
		utilLog.Println("OpenGL unavailable — anchor popup cannot be created")
		ShowNativeFallbackAlert(i18n.T("Graphics Error"), i18n.T("Spice requires OpenGL 2.0+ or hardware acceleration to show windows. The application will continue to run in the background. Please try rebooting your machine to restore graphics functionality."))
		return
	}

	tuneToken := fmt.Sprintf("tune-%d", sa.tuneSeq.Add(1))
	sa.beginForegroundWindow(tuneToken)

	if displayLabel == "" {
		displayLabel = fmt.Sprintf("%s %d", i18n.T("Display"), monitorID+1)
	}
	title := fmt.Sprintf("%s — %s", i18n.T("Tune Image"), displayLabel)

	// Create window with OpenGL panic recovery (matches CreatePreferencesWindow pattern)
	var w fyne.Window
	func() {
		defer func() {
			if r := recover(); r != nil {
				errStr := fmt.Sprintf("%v", r)
				utilLog.Printf("Recovered from anchor popup window creation panic: %v", errStr)
				if strings.Contains(strings.ToLower(errStr), "apiunavailable") || strings.Contains(strings.ToLower(errStr), "wgl") || strings.Contains(strings.ToLower(errStr), "opengl") {
					ShowNativeFallbackAlert(i18n.T("Graphics Error"), i18n.T("Spice requires OpenGL 2.0+ or hardware acceleration to show windows. The application will continue to run in the background. Please try rebooting your machine to restore graphics functionality."))
				}
			}
		}()
		w = sa.NewWindow(title)
	}()

	if w == nil {
		sa.endForegroundWindow(tuneToken)
		utilLog.Println("Anchor popup window creation failed (returned nil or recovered)")
		return
	}

	w.SetFixedSize(true)
	sa.LockTrayMenu(w)

	// -- Load icons from existing next.png asset --
	icons := sa.loadAnchorIcons(48)

	// -- Shared state --
	activeOpts := effectiveOpts
	processing := false
	var tuneOpen atomic.Bool
	tuneOpen.Store(true)

	// -- Mutable content container (swapped between grid and overlay) --
	contentStack := container.NewStack()

	// -- Build the interactive grid content --
	var buildContent func()
	buildContent = func() {
		// -- Header --
		headerText := canvas.NewText(i18n.T("Crop Anchor"), anchorHeaderColor())
		headerText.TextSize = 16
		headerText.TextStyle = fyne.TextStyle{Bold: true}
		headerText.Alignment = fyne.TextAlignCenter

		// -- Description label --
		descText := canvas.NewText(i18n.T("Anchor Description"), anchorDescColor())
		descText.TextSize = 11
		descText.Alignment = fyne.TextAlignCenter

		// -- Monitor label --
		monitorText := canvas.NewText(
			displayLabel,
			anchorMonitorColor(),
		)
		monitorText.TextSize = 11
		monitorText.TextStyle = fyne.TextStyle{Bold: true}
		monitorText.Alignment = fyne.TextAlignCenter

		isFramed := activeOpts.FrameOverride == provider.FrameOverrideForceOn

		// -- 3×3 grid of icon cells --
		gridContainer := container.NewGridWithColumns(3)
		for i := 0; i < 9; i++ {
			idx := i
			anchor := values[idx]
			isActive := anchor == activeOpts.Anchor && !isFramed

			cell := newAnchorCell(icons[idx], isActive, isFramed, func() {
				if processing {
					return // Ignore clicks while processing
				}
				processing = true

				// Show processing overlay
				fyne.Do(func() {
					overlayText := canvas.NewText(i18n.T("Applying..."), color.NRGBA{R: 240, G: 240, B: 245, A: 255})
					overlayText.TextSize = 14
					overlayText.TextStyle = fyne.TextStyle{Bold: true}
					overlayText.Alignment = fyne.TextAlignCenter

					// Semi-transparent dark overlay
					overlayBg := canvas.NewRectangle(color.NRGBA{R: 30, G: 30, B: 35, A: 200})

					overlay := container.NewStack(
						overlayBg,
						container.NewCenter(overlayText),
					)
					contentStack.Objects = []fyne.CanvasObject{overlay}
					contentStack.Refresh()
				})

				// Update local state first
				activeOpts.Anchor = anchor

				// Dispatch anchor change with done callback
				onSelect(activeOpts, func() {
					processing = false
					// Redraw grid on UI thread with new active state
					fyne.Do(func() {
						buildContent()
					})
					sa.scheduleStoreReviewForWindow(w, tuneOpen.Load)
				})
			})
			gridContainer.Add(cell)
		}

		// -- Auto button (custom tappable — uses exact same highlight color as grid cells) --
		autoActive := (activeOpts.Anchor == provider.AnchorAuto || activeOpts.Anchor == 0) && !isFramed
		autoBgColor := anchorCellInactiveColor()
		autoTextColor := anchorTextInactiveColor()
		if isFramed {
			autoBgColor.A = 80
			autoTextColor.A = 80
		} else if autoActive {
			autoBgColor = anchorCellActiveColor()
			autoTextColor = anchorTextActiveColor()
		}

		autoBg := canvas.NewRectangle(autoBgColor)
		autoBg.CornerRadius = 6
		autoLabel := canvas.NewText(i18n.T("Auto"), autoTextColor)
		autoLabel.TextSize = 14
		autoLabel.TextStyle = fyne.TextStyle{Bold: true}
		autoLabel.Alignment = fyne.TextAlignCenter

		autoBtn := container.NewStack(autoBg, container.NewPadded(container.NewCenter(autoLabel)))

		autoTap := newTappableContainer(func() {
			if isFramed || processing {
				return
			}
			processing = true

			fyne.Do(func() {
				overlayText := canvas.NewText(i18n.T("Applying..."), color.NRGBA{R: 240, G: 240, B: 245, A: 255})
				overlayText.TextSize = 14
				overlayText.TextStyle = fyne.TextStyle{Bold: true}
				overlayText.Alignment = fyne.TextAlignCenter

				overlayBg := canvas.NewRectangle(color.NRGBA{R: 30, G: 30, B: 35, A: 200})

				overlay := container.NewStack(
					overlayBg,
					container.NewCenter(overlayText),
				)
				contentStack.Objects = []fyne.CanvasObject{overlay}
				contentStack.Refresh()
			})

			activeOpts.Anchor = provider.AnchorAuto
			onSelect(activeOpts, func() {
				processing = false
				fyne.Do(func() {
					buildContent()
				})
				sa.scheduleStoreReviewForWindow(w, tuneOpen.Load)
			})
		}, autoBtn)

		// -- Separator line --
		frameSep := canvas.NewRectangle(color.NRGBA{R: 70, G: 70, B: 80, A: 255})
		frameSep.SetMinSize(fyne.NewSize(0, 1))

		// -- Header --
		frameHeader := canvas.NewText(i18n.T("Virtual Museum Frame"), anchorHeaderColor())
		frameHeader.TextSize = 16
		frameHeader.TextStyle = fyne.TextStyle{Bold: true}
		frameHeader.Alignment = fyne.TextAlignCenter

		frameDesc := canvas.NewText(i18n.T("Display the entire uncropped image on a generated background"), anchorDescColor())
		frameDesc.TextSize = 11
		frameDesc.Alignment = fyne.TextAlignCenter

		// -- Framing Controls --
		frameGroup := container.NewVBox(
			container.NewPadded(frameSep),
			container.NewCenter(frameHeader),
			container.NewCenter(frameDesc),
		)

		triggerApply := func() {
			if processing {
				return
			}
			processing = true
			fyne.Do(func() {
				overlayText := canvas.NewText(i18n.T("Applying..."), color.NRGBA{R: 240, G: 240, B: 245, A: 255})
				overlayText.TextSize = 14
				overlayText.TextStyle = fyne.TextStyle{Bold: true}
				overlayText.Alignment = fyne.TextAlignCenter
				overlayBg := canvas.NewRectangle(color.NRGBA{R: 30, G: 30, B: 35, A: 200})
				overlay := container.NewStack(overlayBg, container.NewCenter(overlayText))
				contentStack.Objects = []fyne.CanvasObject{overlay}
				contentStack.Refresh()
			})
			onSelect(activeOpts, func() {
				processing = false
				fyne.Do(func() { buildContent() })
				sa.scheduleStoreReviewForWindow(w, tuneOpen.Load)
			})
		}

		frameToggle := widget.NewCheck("Enable Frame", nil)
		sizeLabel := widget.NewLabel("Frame Size (%):")
		sizeSlider := widget.NewSlider(50, 90)
		mattingToggle := widget.NewCheck("Paper Matting", nil)
		wallColorLabel := widget.NewLabel("Wall Color:")
		wallColorSelect := widget.NewSelect([]string{"Algorithmic", "Neutral"}, nil)

		// Setup initial state FIRST (before attaching callbacks that trigger backend sync)
		frameToggle.SetChecked(activeOpts.FrameOverride == provider.FrameOverrideForceOn)
		if lockFrame {
			frameToggle.Disable()
		}
		mattingToggle.SetChecked(activeOpts.Matting == provider.MattingOverrideOn)

		if activeOpts.WallColor == provider.WallColorOverrideAlgorithmic {
			wallColorSelect.SetSelected("Algorithmic")
		} else {
			wallColorSelect.SetSelected("Neutral")
		}

		sizeSlider.Step = 1
		sizeSlider.SetValue(activeOpts.FrameSize * 100)
		sizeLabel.SetText(fmt.Sprintf("Frame Size (%d%%):", int(sizeSlider.Value)))

		// Now attach the callbacks
		mattingToggle.OnChanged = func(checked bool) {
			if checked {
				activeOpts.Matting = provider.MattingOverrideOn
			} else {
				activeOpts.Matting = provider.MattingOverrideOff
			}
			triggerApply()
		}

		wallColorSelect.OnChanged = func(s string) {
			if s == "Algorithmic" {
				activeOpts.WallColor = provider.WallColorOverrideAlgorithmic
			} else {
				activeOpts.WallColor = provider.WallColorOverrideNeutral
			}
			triggerApply()
		}

		sizeSlider.OnChanged = func(val float64) {
			sizeLabel.SetText(fmt.Sprintf("Frame Size (%d%%):", int(val)))
			activeOpts.FrameSize = val / 100.0
		}
		sizeSlider.OnChangeEnded = func(val float64) {
			activeOpts.FrameSize = val / 100.0
			triggerApply()
		}

		// Dependency logic: Only enable size/matting/color if frame is toggled on
		updateDependencies := func() {
			if frameToggle.Checked {
				sizeSlider.Enable()
				mattingToggle.Enable()
				wallColorSelect.Enable()
			} else {
				sizeSlider.Disable()
				mattingToggle.Disable()
				wallColorSelect.Disable()
			}
		}

		frameToggle.OnChanged = func(checked bool) {
			if checked {
				activeOpts.FrameOverride = provider.FrameOverrideForceOn
				activeOpts.Anchor = provider.AnchorAuto
				if currentOpts.Matting == provider.MattingOverrideInherit {
					activeOpts.Matting = provider.MattingOverrideInherit
				}
			} else {
				activeOpts.FrameOverride = provider.FrameOverrideForceOff
			}
			updateDependencies()
			triggerApply()
		}

		updateDependencies() // Run once initially

		frameGroup.Add(frameToggle)
		frameGroup.Add(sizeLabel)
		frameGroup.Add(sizeSlider)
		frameGroup.Add(mattingToggle)
		frameGroup.Add(wallColorLabel)
		frameGroup.Add(wallColorSelect)

		// -- Separator line --
		separator := canvas.NewRectangle(color.NRGBA{R: 70, G: 70, B: 80, A: 255})
		separator.SetMinSize(fyne.NewSize(0, 1))
		separator2 := canvas.NewRectangle(color.NRGBA{R: 70, G: 70, B: 80, A: 255})
		separator2.SetMinSize(fyne.NewSize(0, 1))

		// -- Close button (same styling as Auto for consistency) --
		closeBg := canvas.NewRectangle(anchorCellInactiveColor())
		closeBg.CornerRadius = 6
		closeLabel := canvas.NewText(i18n.T("Close"), anchorTextInactiveColor())
		closeLabel.TextSize = 14
		closeLabel.TextStyle = fyne.TextStyle{Bold: true}
		closeLabel.Alignment = fyne.TextAlignCenter

		closeBtnContent := container.NewStack(closeBg, container.NewPadded(container.NewCenter(closeLabel)))
		closeTap := newTappableContainer(func() {
			w.Close()
		}, closeBtnContent)

		// -- Assemble layout --
		content := container.NewVBox(
			container.NewCenter(headerText),
			container.NewCenter(descText),
			layout.NewSpacer(),
			container.NewCenter(monitorText),
			gridContainer,
			layout.NewSpacer(),
			separator,
			autoTap,
			layout.NewSpacer(),
			separator,
			frameGroup,
			separator2,
			closeTap,
		)

		contentStack.Objects = []fyne.CanvasObject{content}
		contentStack.Refresh()
	}

	// Initial build
	buildContent()

	w.SetContent(container.NewPadded(contentStack))

	// Size to content — no dead space
	minSize := contentStack.MinSize()
	w.Resize(fyne.NewSize(minSize.Width+32, minSize.Height+24))
	centerWindowOnMonitor(w, monitorBounds)

	w.SetOnClosed(func() {
		tuneOpen.Store(false)
		sa.endForegroundWindow(tuneToken)
		if onClose != nil {
			onClose()
		}
		sa.UnlockTrayMenu()
	})

	w.Show()
}

// activeMonitorBounds returns the desktop bounds of the currently active display
// (the display under the cursor on macOS, or the primary display).
func activeMonitorBounds() image.Rectangle {
	if wp := wallpaper.GetInstance(); wp != nil {
		return wp.ActiveMonitorBounds()
	}
	return image.Rectangle{}
}

// centerWindowOnMonitor seeds the window's native position inside the target
// monitor before calling CenterOnScreen.
//
// Why +64,+64:
//  1. Fyne 2.8's GLFW driver (window_desktop.go:854-866) treats xpos==0 && ypos==0
//     as "unpositioned". The offset guarantees non-zero coords even for a monitor at (0,0).
//  2. getMonitorForWindow (window_desktop.go:332-354) picks the monitor containing
//     (xpos+width/2, ypos+height/2); doCenterOnScreen then centers on that monitor
//     and detectScale uses that monitor's DPI.
//
// monitorBounds must be in native window units (Monitor.Bounds). Ignored on Wayland.
func centerWindowOnMonitor(w fyne.Window, monitorBounds image.Rectangle) {
	if dw, ok := w.(desktop.Window); ok && !monitorBounds.Empty() {
		dw.RequestPosition(monitorBounds.Min.X+64, monitorBounds.Min.Y+64)
	}
	w.CenterOnScreen()
}

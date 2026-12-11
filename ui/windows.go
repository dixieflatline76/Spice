//go:build windows
// +build windows

package ui

import (
	"fyne.io/fyne/v2"
	"fyne.io/systray"
)

// implements the OS interface for Windows.
type windowsOS struct{}

// TransformToForeground changes the application to be a regular app with a Dock icon.
func (w *windowsOS) TransformToForeground() {
	// no-op for Windows, as it does not have a Dock like macOS.
}

// TransformToBackground changes the application to be a background-only app.
func (w *windowsOS) TransformToBackground() {
	// no-op for Windows, as it does not have a Dock like macOS.
}

// getOS returns a new instance of the windowsOS struct.
func getOS() OS {
	return &windowsOS{}
}

// SetupLifecycle sets up OS-specific lifecycle hooks.
func (w *windowsOS) SetupLifecycle(_ fyne.App, sa *SpiceApp) {
	if sa != nil {
		sa.enableLazyTraySync()
		systray.SetBeforeMenuOpen(sa.flushLazyTrayMenu)
	}
}

// SetTrayTooltip sets the native Windows system tray hover tooltip.
func (w *windowsOS) SetTrayTooltip(tooltip string) {
	systray.SetTooltip(tooltip)
}

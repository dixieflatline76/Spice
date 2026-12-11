//go:build linux

package hotkey

import (
	"github.com/dixieflatline76/Spice/v2/pkg/ui"
	"github.com/dixieflatline76/Spice/v2/util/log"
)

// HasAccessibility reports whether global hotkey accessibility permission is active.
func HasAccessibility() bool {
	return false
}

// StartListeners is a stub for platforms/configurations where hotkeys are disabled.
func StartListeners(mgr ui.PluginManager) {
	log.Println("Global hotkeys are currently disabled on Linux.")
}

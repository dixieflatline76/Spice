//go:build darwin && !cgo

package hotkey

import (
	"github.com/dixieflatline76/Spice/v2/pkg/ui"
)

// HasAccessibility reports false when cgo is disabled on darwin (e.g. cross-OS gopls views).
func HasAccessibility() bool {
	return false
}

// StartListeners is a no-op stub when cgo is disabled on darwin.
func StartListeners(_ ui.PluginManager) {}

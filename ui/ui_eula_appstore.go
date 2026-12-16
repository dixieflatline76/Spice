//go:build appstore

package ui

import (
	"github.com/dixieflatline76/Spice/v3/util"
	utilLog "github.com/dixieflatline76/Spice/v3/util/log"
)

// verifyEULA checks if the End User License Agreement has been accepted.
// For App Store builds, we auto-accept the EULA and SKIP all window creation (Splash/EULA)
// to ensure a "Headless-First" launch that avoids OpenGL initialization crashes in review VMs.
// macOS Dock icon hiding after GLFW init is handled centrally on the main thread by
// darwinOS.SetupLifecycle -> sa.ensureBackgroundIfIdle().
func (sa *SpiceApp) verifyEULA() {
	utilLog.Print("App Store Build Detected: Auto-accepting EULA and skipping launch windows.")

	// Mark the EULA as accepted if it hasn't been already
	if !util.HasAcceptedEULA(sa.Preferences()) {
		util.MarkEULAAccepted(sa.Preferences())
	}
}

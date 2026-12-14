package config

import "runtime"

const (
	// MacAppStoreURL opens the Spice Wallpaper Manager listing directly in the macOS App Store app.
	MacAppStoreURL = "macappstores://apps.apple.com/app/id6760980759"
	// MicrosoftStoreURL opens the Spice Wallpaper Manager listing directly in the Microsoft Store app.
	MicrosoftStoreURL = "ms-windows-store://pdp/?productid=9NPBQ3C91WPF"
	// WebsiteUpgradeURL is the fallback product page URL on unsupported platforms.
	WebsiteUpgradeURL = "https://spicebox.dev"
)

// StoreUpgradeURL returns the native Store listing URL for the current OS.
func StoreUpgradeURL() string {
	return StoreUpgradeURLForOS(runtime.GOOS)
}

// StoreUpgradeURLForOS returns the native Store listing URL for the given GOOS.
func StoreUpgradeURLForOS(goos string) string {
	switch goos {
	case "darwin":
		return MacAppStoreURL
	case "windows":
		return MicrosoftStoreURL
	default:
		return WebsiteUpgradeURL
	}
}

package ui

import (
	"time"

	"github.com/dixieflatline76/Spice/v3/pkg/ui/schema"
	"github.com/dixieflatline76/Spice/v3/pkg/ui/setting"
)

// Plugin is the interface that must be implemented by all plugins.
type Plugin interface {
	ID() string                                                   // ID returns a stable, non-localized provider ID.
	Name() string                                                 // Name returns the localized provider name.
	Activate()                                                    // Called to activate the plugin.
	Deactivate()                                                  // Called to deactivate the plugin.
	CreateTrayMenu() *schema.MenuSchema                           // Returns menu items to add to the tray.
	CreatePrefsSchema(setting.SettingsManager) *schema.TabsSchema // Returns declarative preferences tabs.
	Init(PluginManager)                                           // Injects the preferences.
}

// StoreRatingAdvisor is an optional capability interface implemented by plugins that track
// user-engagement milestones for polite, non-intrusive App Store rating prompts.
type StoreRatingAdvisor interface {
	// ClaimStoreRatingPrompt checks whether the user has met engagement milestones and cooldowns,
	// atomically reserving a prompt attempt so concurrent UI events cannot double-prompt.
	ClaimStoreRatingPrompt(appVersion string, now time.Time) bool
	// CompleteStoreRatingPrompt records the outcome of a native OS rating prompt.
	// When shownOrDismissed is true, the user is marked prompted for appVersion;
	// when false (e.g. transient network/window failure), only the 24h retry backoff applies.
	CompleteStoreRatingPrompt(appVersion string, now time.Time, shownOrDismissed bool)
}

// PreferencesCloseListener is an optional capability interface implemented by plugins
// that release live SettingsManager references when the Preferences window closes.
type PreferencesCloseListener interface {
	OnPreferencesClosed()
}

// Notifier is a function that notifies the user.
type Notifier func(title, message string)

package wallpaper

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"path/filepath"
	"time"
)

// pluginName is the name of the wallpaper plugin
const pluginName = "wallpaper"

// Preference keys for wallpaper
const (
	pluginPrefix                     = pluginName + "_"
	SmartFitPrefKey                  = pluginPrefix + "smart_fit_key"                   // SmartFitPrefKey is used to set and retrieve the boolean flag for wallpaper smart fit
	SmartFitModePrefKey              = pluginPrefix + "smart_fit_mode_key"              // SmartFitModePrefKey is used to set and retrieve the int smart fit mode
	CacheSizePrefKey                 = pluginPrefix + "cache_size_key"                  // WallpaperCacheSizePrefKey is used to set and retrieve the int wallpaper cache size
	WallpaperChgFreqPrefKey          = pluginPrefix + "wallpaper_chg_freq_key"          // Legacy enum key
	WallpaperChgFreqMinsPrefKey      = pluginPrefix + "wallpaper_chg_freq_mins_key"     // New key for raw minutes
	ImgShufflePrefKey                = pluginPrefix + "img_shuffle_key"                 // ImgShufflePrefKey is used to set and retrieve the boolean flag for wallpaper image shuffle
	RotationBalancePrefKey           = pluginPrefix + "rotation_balance_key"            // int RotationBalanceMode (0=Source, 1=Collection/Query, 2=CombinedPool)
	ChgImgOnStartPrefKey             = pluginPrefix + "chg_img_on_start_key"            // ChgImgOnStartPrefKey is used to set and retrieve the boolean flag for changing wallpaper on startup
	NightlyRefreshPrefKey            = pluginPrefix + "nightly_refresh_key"             // NightlyRefreshPrefKey is used to set and retrieve the boolean flag for nightly refresh
	FaceBoostPrefKey                 = pluginPrefix + "face_boost_key"                  // FaceBoostPrefKey is used to set and retrieve the boolean flag for face boost
	FaceCropPrefKey                  = pluginPrefix + "face_crop_key"                   // FaceCropPrefKey is used to set and retrieve the boolean flag for face crop
	StaggerMonitorChangesPrefKey     = pluginPrefix + "stagger_changes_key"             // StaggerMonitorChangesPrefKey is used to set and retrieve the boolean flag for staggering wallpaper changes
	ShortcutsDisabledPrefKey         = pluginPrefix + "shortcuts_disabled_key"          // ShortcutsDisabledPrefKey is used to set and retrieve the boolean flag for disabling hotkeys
	TargetedShortcutsDisabledPrefKey = pluginPrefix + "targeted_shortcuts_disabled_key" // TargetedShortcutsDisabledPrefKey is used to set and retrieve the boolean flag for disabling targeted hotkeys
	QuickBarUseCountPrefKey          = pluginPrefix + "quick_bar_use_count_key"         // Scalar int count of completed Quick Bar actions for auto-hiding helper labels
	LogLevelPrefKey                  = pluginPrefix + "log_level_key"
	MaxConcurrentProcessorsPrefKey   = pluginPrefix + "max_concurrent_processors_key"

	// Activity Gate keys (Milestone 3.0 Engine Intelligence)
	PauseWhenBusyPrefKey     = pluginPrefix + "pause_when_busy_key"     // bool, default true
	BatterySaverPrefKey      = pluginPrefix + "battery_saver_key"       // bool, default true
	BatterySaverLevelPrefKey = pluginPrefix + "battery_saver_level_key" // int index (0=10%, 1=15%, 2=20%, 3=25%), default 2 (20%)
	GameModePrefKey          = pluginPrefix + "game_mode_key"           // bool manual toggle, default false
	GateGameProcessesPrefKey = pluginPrefix + "gate_game_processes_key" // string comma-separated allowlist, default ""
	GateGraceMinutesPrefKey  = pluginPrefix + "gate_grace_key"          // int minutes to ignore busy after manual unpause, default 2

	// Store Rating milestone & cooldown keys (Store builds only at UI prompt time)
	StoreRatingInstallUnixPrefKey      = pluginPrefix + "store_rating_install_unix_key"
	StoreRatingRotationsPrefKey        = pluginPrefix + "store_rating_rotations_key"
	StoreRatingFavoritesPrefKey        = pluginPrefix + "store_rating_favorites_key"
	StoreRatingPromptedVersionPrefKey  = pluginPrefix + "store_rating_prompted_version_key"
	StoreRatingLastPromptedUnixPrefKey = pluginPrefix + "store_rating_last_prompted_unix_key"
	StoreRatingLastAttemptUnixPrefKey  = pluginPrefix + "store_rating_last_attempt_unix_key"

	// Provider keys (Shared)
	WallhavenConfigPrefKey          = "wallhaven_image_queries"
	WallhavenSyncEnabledPrefKey     = pluginPrefix + "wallhaven_sync_enabled_key"
	WallhavenUsernamePrefKey        = pluginPrefix + "wallhaven_username_key"
	WallhavenAPIKeyPrefKey          = "wallhaven_api_key" //nolint:gosec // Preference key, not a secret
	GooglePhotosTokenPrefKey        = "google_photos_access_token"
	GooglePhotosRefreshTokenPrefKey = "google_photos_refresh_token"
	GooglePhotosTokenExpiryPrefKey  = "google_photos_token_expiry"
	WikimediaAccessTokenPrefKey     = "wikimedia_access_token"  //nolint:gosec // Preference key, not a secret
	WikimediaRefreshTokenPrefKey    = "wikimedia_refresh_token" //nolint:gosec // Preference key, not a secret
	WikimediaTokenExpiryPrefKey     = "wikimedia_token_expiry"
	PexelsAPIKeyPrefKey             = "pexels_api_key"    //nolint:gosec // Preference key, not a secret
	PexelsAPIKeyRegexp              = `^[a-zA-Z0-9]{56}$` //nolint:gosec // Valid regex, not a secret
	PexelsURLRegexp                 = `^https?://(?:www\.|api\.)?pexels\.com/(?:[a-z]{2}(?:-[a-zA-Z]{2,4})?/)?(?:search/[^/?#]+.*|search/?\?(?:[^#]*&)?(?:q|query)=[^&#]+.*|collections/[^/?#]+.*|v1/.+)$`
	PexelsDescRegexp                = `^[a-zA-Z0-9\s]{5,50}$`
	PexelsAPISearchURL              = "https://api.pexels.com/v1/search"
	PexelsAPICollectionURL          = "https://api.pexels.com/v1/collections/%s"

	WikimediaTokenPrefKey = "wikimedia_personal_token" //nolint:gosec // Preference key, not a secret
)

// URLType indicates the type of image source (Search or Collection).
type URLType int

const (
	// Unknown type represents a web URL pattern not recognized nor supported by this application.
	Unknown URLType = iota
	// Search type represents a web search query url pattern.
	Search
	// Favorites type represents a web favorites url pattern.
	Favorites
)

func (qt URLType) String() string {
	switch qt {
	case Search:
		return "Search"
	case Favorites:
		return "Favorites"
	default:
		return "Unknown"
	}
}

// Internal constants
const (
	// Cache Directory Segments
	// Structure: FittedRootDir / [Quality|Flexibility] / [Standard|FaceBoost|FaceCrop]
	FittedRootDir = "fitted"
	// DerivativeExt is the lossless default extension for .png masters, Focus Mode canvases,
	// and extensionless fallbacks (never downgrade lossless .png masters to .jpg).
	DerivativeExt = ".png"

	// Mode Segments
	QualityDir     = "quality"
	FlexibilityDir = "flexibility"

	// Type Segments
	StandardDir               = "standard"
	FaceBoostDir              = "faceboost"
	FaceCropDir               = "facecrop"
	PrcntSeenTillDownload     = 0.8
	MaxUnplayedBeforePrefetch = 20 // Cap unplayed runway before 80% prefetch fires on large decks
	MinSeenImagesForDownload  = 5
	MinLocalImageBeforePulse  = 1
	BucketStarvationThreshold = 5 // Trigger fetch if bucket size falls below this
	MaxImageWaitRetry         = 10
	ImageWaitRetryDelay       = 1 * time.Second
	MaxDescLength             = 50
	MaxURLLength              = 255
	MaxFavoritesLimit         = 200
	MaxIncompatibleTombstones = 500         // Separate FIFO cap for 0-file incompatible:* rejection tombstones
	FavoritesNamespace        = "favorites" // API Namespace
	FavoritesCollection       = "favorite_images"
	FavoritesQueryID          = "favorites://" + FavoritesCollection
	EphemeralMCPQueryID       = "mcp://oneshot" // One-shot MCP display image (excluded from shuffle decks; kept while on screen)
	LocalFolderNamespace      = "local_folders" // API Namespace for user-selected local folders
	LocalFolderProviderID     = "LocalFolder"   // Stable provider ID
)

// HashFolderPath generates a short, URL-safe hash for a folder path to use as a collectionID.
func HashFolderPath(folderPath string) string {
	h := sha256.Sum256([]byte(filepath.Clean(folderPath)))
	return hex.EncodeToString(h[:8]) // 16 hex chars — unique enough, URL-safe
}

// Frequency represents the frequency of a service
type Frequency int

// Frequency constants
const (
	FrequencyNever     Frequency = 0
	Frequency1Minute   Frequency = 1
	Frequency5Minutes  Frequency = 5
	Frequency15Minutes Frequency = 15
	Frequency30Minutes Frequency = 30
	FrequencyHourly    Frequency = 60
	Frequency3Hours    Frequency = 180
	Frequency6Hours    Frequency = 360
	FrequencyDaily     Frequency = 1440
)

// Duration returns the time.Duration of a Frequency.
// 0 (FrequencyNever) returns an infinitely long duration.
func (f Frequency) Duration() time.Duration {
	if f <= FrequencyNever {
		return time.Duration(math.MaxInt64)
	}
	return time.Duration(f) * time.Minute
}

// CacheSize represents the predefined cache sizes (in number of images).
type CacheSize int

// CacheSize constants
const (
	_                CacheSize = iota // 0 (formerly CacheNone)
	Cache100Images                    // 1
	_                                 // 2 (formerly Cache200Images)
	Cache300Images                    // 3
	Cache500Images                    // 4
	Cache1000Images                   // 5
	Cache5000Images                   // 6
	Cache10000Images                  // 7
)

// CacheSizeValues maps CacheSize to its integer representation.
var CacheSizeValues = map[CacheSize]int{
	Cache100Images:   100,
	Cache300Images:   300,
	Cache500Images:   500,
	Cache1000Images:  1000,
	Cache5000Images:  5000,
	Cache10000Images: 10000,
}

// String returns the string representation of a CacheSize.
func (cs CacheSize) String() string {
	switch cs {
	case Cache100Images:
		return "100"
	case Cache300Images:
		return "300"
	case Cache500Images:
		return "500"
	case Cache1000Images:
		return "1000"
	case Cache5000Images:
		return "5000"
	case Cache10000Images:
		return "10000"
	default:
		return "Unknown"
	}
}

// Size returns the integer value of a CacheSize.
func (cs CacheSize) Size() int {
	return CacheSizeValues[cs]
}

// GetCacheSizes returns a list of all available cache sizes AS fmt.Stringer.
func GetCacheSizes() []fmt.Stringer {
	cacheSizes := []CacheSize{
		Cache100Images,
		Cache300Images,
		Cache500Images,
		Cache1000Images,
		Cache5000Images,
		Cache10000Images,
	}
	stringers := make([]fmt.Stringer, len(cacheSizes))
	for i, cs := range cacheSizes {
		stringers[i] = cs // Assign to the interface type
	}
	return stringers
}

// NetworkTimeouts defines the standard durations for various network operations.
const (
	// HTTPClientRequestTimeout is the total time limit for a single HTTP request,
	// including connection, redirects, and reading the response body.
	HTTPClientRequestTimeout = 60 * time.Second

	// HTTPClientDialerTimeout is the timeout for establishing a TCP connection.
	// This is the most critical timeout for handling network issues after sleep.
	HTTPClientDialerTimeout = 15 * time.Second

	// HTTPClientTLSHandshakeTimeout is the time limit for the TLS handshake for HTTPS.
	// This is the time limit for the TLS handshake for HTTPS.
	HTTPClientTLSHandshakeTimeout = 10 * time.Second

	// HTTPClientResponseHeaderTimeout is the time limit for receiving response headers
	// from the server after the request has been successfully sent.
	HTTPClientResponseHeaderTimeout = 15 * time.Second

	// HTTPClientKeepAlive is the duration for TCP keep-alive probes. This helps
	// maintain long-lived connections efficiently.
	HTTPClientKeepAlive = 30 * time.Second

	// NetworkConnectivityCheckTimeout is a short timeout used specifically for
	// the initial, lightweight network availability check.
	NetworkConnectivityCheckTimeout = 4 * time.Second

	// URLValidationTimeout is used when checking if a user-provided URL is valid.
	URLValidationTimeout = 15 * time.Second
)

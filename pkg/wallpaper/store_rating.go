package wallpaper

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Store rating engagement thresholds and anti-nag cooldowns.
const (
	StoreRatingMinInstallAge   = 72 * time.Hour      // Wait at least 3 days after install/first launch
	StoreRatingMinRotations    = 25                  // Proven steady rotation use
	StoreRatingMinFavorites    = 2                   // Or at least 2 explicit favorites
	StoreRatingVersionCooldown = 90 * 24 * time.Hour // Minimum 90 days between prompts even across major/minor upgrades
	StoreRatingRetryCooldown   = 24 * time.Hour      // Backoff if native OS dialog failed transiently (e.g. offline)
)

// normalizeMajorMinorVersion extracts a canonical "major.minor" key (e.g. "v2.9.1" -> "2.9", "3" -> "3.0")
// so patch releases never re-prompt users who already saw the prompt on that release series.
// Returns "" for empty or non-semver development version strings.
func normalizeMajorMinorVersion(ver string) string {
	s := strings.TrimSpace(ver)
	s = strings.TrimPrefix(strings.TrimPrefix(s, "v"), "V")
	if idx := strings.IndexAny(s, "-+"); idx >= 0 {
		s = s[:idx]
	}
	if s == "" {
		return ""
	}
	parts := strings.Split(s, ".")
	major, err := strconv.Atoi(parts[0])
	if err != nil || major < 0 {
		return ""
	}
	minor := 0
	if len(parts) >= 2 {
		m, err := strconv.Atoi(parts[1])
		if err != nil || m < 0 {
			return ""
		}
		minor = m
	}
	return fmt.Sprintf("%d.%d", major, minor)
}

func parseUnixPref(p Preferences, key string) int64 {
	if p == nil {
		return 0
	}
	raw := strings.TrimSpace(p.StringWithFallback(key, ""))
	if raw == "" {
		return 0
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || v <= 0 {
		return 0
	}
	return v
}

// EnsureStoreRatingInstallRecorded records the initial launch timestamp once if not already set.
func (c *Config) EnsureStoreRatingInstallRecorded(now time.Time) {
	if c == nil || c.Preferences == nil || now.IsZero() {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	if parseUnixPref(c.Preferences, StoreRatingInstallUnixPrefKey) == 0 {
		c.SetString(StoreRatingInstallUnixPrefKey, strconv.FormatInt(now.Unix(), 10))
	}
	if persisted := int64(c.IntWithFallback(StoreRatingRotationsPrefKey, 0)); persisted > c.ratingRotations.Load() {
		c.ratingRotations.Store(persisted)
	}
}

// RecordStoreRatingRotation increments the Store rating rotation counter in O(1) lock-free time.
// Once StoreRatingMinRotations is reached, it becomes a single read-only atomic load with zero
// mutex acquisition and zero preference disk writes on steady-state rotations.
func (c *Config) RecordStoreRatingRotation() {
	if c == nil || c.Preferences == nil {
		return
	}
	if c.ratingRotations.Load() >= StoreRatingMinRotations {
		return
	}
	next := c.ratingRotations.Add(1)
	if next <= StoreRatingMinRotations {
		c.mu.Lock()
		if cur := c.IntWithFallback(StoreRatingRotationsPrefKey, 0); int(next) > cur {
			c.SetInt(StoreRatingRotationsPrefKey, int(next))
		}
		c.mu.Unlock()
	}
}

// RecordStoreRatingFavorite increments the positive favorite milestone counter.
func (c *Config) RecordStoreRatingFavorite() {
	if c == nil || c.Preferences == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	cur := c.IntWithFallback(StoreRatingFavoritesPrefKey, 0)
	if cur < 1000 {
		c.SetInt(StoreRatingFavoritesPrefKey, cur+1)
	}
}

// ClaimStoreRatingPrompt atomically evaluates all engagement milestones and anti-nag cooldowns,
// stamping a 24-hour attempt reservation before returning true so concurrent UI actions cannot double-prompt.
func (c *Config) ClaimStoreRatingPrompt(appVersion string, now time.Time) bool {
	if c == nil || c.Preferences == nil || now.IsZero() {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	installUnix := parseUnixPref(c.Preferences, StoreRatingInstallUnixPrefKey)
	if installUnix == 0 {
		c.SetString(StoreRatingInstallUnixPrefKey, strconv.FormatInt(now.Unix(), 10))
		return false
	}
	if now.Sub(time.Unix(installUnix, 0)) < StoreRatingMinInstallAge {
		return false
	}

	rotations := max(int(c.ratingRotations.Load()), c.IntWithFallback(StoreRatingRotationsPrefKey, 0))
	favorites := c.IntWithFallback(StoreRatingFavoritesPrefKey, 0)
	if rotations < StoreRatingMinRotations && favorites < StoreRatingMinFavorites {
		return false
	}

	if targetVer := normalizeMajorMinorVersion(appVersion); targetVer != "" {
		if c.StringWithFallback(StoreRatingPromptedVersionPrefKey, "") == targetVer {
			return false
		}
	}

	if lastPrompted := parseUnixPref(c.Preferences, StoreRatingLastPromptedUnixPrefKey); lastPrompted > 0 {
		if now.Sub(time.Unix(lastPrompted, 0)) < StoreRatingVersionCooldown {
			return false
		}
	}

	if lastAttempt := parseUnixPref(c.Preferences, StoreRatingLastAttemptUnixPrefKey); lastAttempt > 0 {
		if now.Sub(time.Unix(lastAttempt, 0)) < StoreRatingRetryCooldown {
			return false
		}
	}

	c.SetString(StoreRatingLastAttemptUnixPrefKey, strconv.FormatInt(now.Unix(), 10))
	return true
}

// CompleteStoreRatingPrompt persists the result of a Store rating prompt attempt.
// Only when shownOrDismissed is true do we mark the release series as prompted; transient
// OS/network failures leave the version eligible after the 24-hour retry cooldown.
func (c *Config) CompleteStoreRatingPrompt(appVersion string, now time.Time, shownOrDismissed bool) {
	if c == nil || c.Preferences == nil || now.IsZero() {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	unixStr := strconv.FormatInt(now.Unix(), 10)
	c.SetString(StoreRatingLastAttemptUnixPrefKey, unixStr)
	if !shownOrDismissed {
		return
	}
	c.SetString(StoreRatingLastPromptedUnixPrefKey, unixStr)
	if targetVer := normalizeMajorMinorVersion(appVersion); targetVer != "" {
		c.SetString(StoreRatingPromptedVersionPrefKey, targetVer)
	}
}

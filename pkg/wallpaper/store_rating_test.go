package wallpaper

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dixieflatline76/Spice/v2/util"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNormalizeMajorMinorVersion(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{in: "v2.9.0", want: "2.9"},
		{in: "2.9.1", want: "2.9"},
		{in: "V2.10.3-beta.1+build4", want: "2.10"},
		{in: "3", want: "3.0"},
		{in: "", want: ""},
		{in: "dev", want: ""},
		{in: "vX.Y", want: ""},
		{in: "v2.bad", want: ""},
		{in: "v-1.2", want: ""},
		{in: "v2.-3", want: ""},
	}
	for _, tc := range tests {
		assert.Equal(t, tc.want, normalizeMajorMinorVersion(tc.in), "input=%q", tc.in)
	}
}

func TestStoreRating_NilAndCorruptPreferenceSafety(t *testing.T) {
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)

	var nilCfg *Config
	nilCfg.EnsureStoreRatingInstallRecorded(now)
	nilCfg.RecordStoreRatingRotation()
	nilCfg.RecordStoreRatingFavorite()
	assert.False(t, nilCfg.ClaimStoreRatingPrompt("v2.9.0", now))
	nilCfg.CompleteStoreRatingPrompt("v2.9.0", now, true)

	assert.Equal(t, int64(0), parseUnixPref(nil, StoreRatingInstallUnixPrefKey))

	prefs := NewMockPreferences()
	prefs.SetString(StoreRatingInstallUnixPrefKey, "not-a-unix-ts")
	prefs.SetInt(StoreRatingRotationsPrefKey, 30)

	cfg := &Config{Preferences: prefs}
	cfg.EnsureStoreRatingInstallRecorded(time.Time{}) // zero-time no-op
	cfg.EnsureStoreRatingInstallRecorded(now)         // overwrites corrupt unix ts & syncs persisted rotations=30

	// First claim right at install timestamp fails (< 72h), auto-seeding if missing.
	assert.False(t, cfg.ClaimStoreRatingPrompt("v2.9.0", now))

	// If install timestamp was cleared completely, ClaimStoreRatingPrompt stamps it and returns false.
	prefs.SetString(StoreRatingInstallUnixPrefKey, "")
	assert.False(t, cfg.ClaimStoreRatingPrompt("v2.9.0", now))
}

func TestStoreRating_InstallAgeAndEngagementMilestones(t *testing.T) {
	t0 := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)

	t.Run("rejects before 72h even with high engagement", func(t *testing.T) {
		cfg := &Config{Preferences: NewMockPreferences()}
		cfg.EnsureStoreRatingInstallRecorded(t0)
		for i := 0; i < 40; i++ {
			cfg.RecordStoreRatingRotation()
		}
		cfg.RecordStoreRatingFavorite()
		cfg.RecordStoreRatingFavorite()

		assert.False(t, cfg.ClaimStoreRatingPrompt("v2.9.0", t0.Add(71*time.Hour)))
	})

	t.Run("rejects after 72h when below both rotation and favorite thresholds", func(t *testing.T) {
		cfg := &Config{Preferences: NewMockPreferences()}
		cfg.EnsureStoreRatingInstallRecorded(t0)
		for i := 0; i < StoreRatingMinRotations-1; i++ {
			cfg.RecordStoreRatingRotation()
		}
		cfg.RecordStoreRatingFavorite() // 1 < 2

		assert.False(t, cfg.ClaimStoreRatingPrompt("v2.9.0", t0.Add(73*time.Hour)))
	})

	t.Run("allows after 72h once rotation threshold reached", func(t *testing.T) {
		cfg := &Config{Preferences: NewMockPreferences()}
		cfg.EnsureStoreRatingInstallRecorded(t0)
		for i := 0; i < StoreRatingMinRotations; i++ {
			cfg.RecordStoreRatingRotation()
		}

		assert.True(t, cfg.ClaimStoreRatingPrompt("v2.9.0", t0.Add(72*time.Hour)))
	})

	t.Run("allows after 72h once favorite threshold reached", func(t *testing.T) {
		cfg := &Config{Preferences: NewMockPreferences()}
		cfg.EnsureStoreRatingInstallRecorded(t0)
		for i := 0; i < StoreRatingMinFavorites; i++ {
			cfg.RecordStoreRatingFavorite()
		}

		assert.True(t, cfg.ClaimStoreRatingPrompt("v2.9.0", t0.Add(72*time.Hour)))
	})
}

func TestStoreRating_AtomicClaimTransientRetryAndVersionCooldowns(t *testing.T) {
	t0 := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	cfg := &Config{Preferences: NewMockPreferences()}
	cfg.EnsureStoreRatingInstallRecorded(t0)
	for i := 0; i < StoreRatingMinRotations; i++ {
		cfg.RecordStoreRatingRotation()
	}

	tEligible := t0.Add(75 * time.Hour)

	// 16 concurrent callers: strictly 1 must win the claim.
	var wins atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if cfg.ClaimStoreRatingPrompt("v2.9.0", tEligible) {
				wins.Add(1)
			}
		}()
	}
	wg.Wait()
	require.Equal(t, int32(1), wins.Load(), "strictly one concurrent caller may claim the rating prompt")

	// Simulate transient OS/network failure (shownOrDismissed = false):
	// Should NOT burn v2.9, but must enforce 24h retry cooldown.
	cfg.CompleteStoreRatingPrompt("v2.9.0", tEligible, false)
	assert.False(t, cfg.ClaimStoreRatingPrompt("v2.9.0", tEligible.Add(23*time.Hour)), "must respect 24h retry backoff")

	tRetry := tEligible.Add(25 * time.Hour)
	require.True(t, cfg.ClaimStoreRatingPrompt("v2.9.0", tRetry), "must retry after 24h when previous attempt never displayed")

	// Simulate prompt actually shown/dismissed (shownOrDismissed = true):
	cfg.CompleteStoreRatingPrompt("v2.9.0", tRetry, true)

	// Same major.minor (including patch v2.9.5) must never prompt again, even 180 days later.
	assert.False(t, cfg.ClaimStoreRatingPrompt("v2.9.0", tRetry.Add(180*24*time.Hour)))
	assert.False(t, cfg.ClaimStoreRatingPrompt("v2.9.5", tRetry.Add(180*24*time.Hour)))

	// New minor release v2.10.0 within 90 days must still hold off.
	assert.False(t, cfg.ClaimStoreRatingPrompt("v2.10.0", tRetry.Add(60*24*time.Hour)))

	// New minor release v2.10.0 after 90+ days is eligible again.
	assert.True(t, cfg.ClaimStoreRatingPrompt("v2.10.0", tRetry.Add(91*24*time.Hour)))
}

func TestStoreRating_RotationHotPathStopsWritingPastThreshold(t *testing.T) {
	prefs := NewMockPreferences()
	cfg := &Config{Preferences: prefs}

	for i := 0; i < 200; i++ {
		cfg.RecordStoreRatingRotation()
	}

	assert.Equal(t, StoreRatingMinRotations, prefs.IntWithFallback(StoreRatingRotationsPrefKey, 0))
}

func TestPlugin_ClaimStoreRatingPrompt_RespectsActivityGateSuppression(t *testing.T) {
	t0 := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	cfg := &Config{Preferences: NewMockPreferences()}
	cfg.EnsureStoreRatingInstallRecorded(t0)
	cfg.RecordStoreRatingFavorite()
	cfg.RecordStoreRatingFavorite()

	wp := &Plugin{
		cfg:            cfg,
		gateSuppressed: util.NewSafeBool(),
	}
	wp.gateSuppressed.Set(true)

	tEligible := t0.Add(80 * time.Hour)
	assert.False(t, wp.ClaimStoreRatingPrompt("v2.9.0", tEligible), "must never claim rating prompt while ActivityGate is suppressed")

	// Once gate lifts, claim succeeds immediately (was not burned while suppressed).
	wp.gateSuppressed.Set(false)
	assert.True(t, wp.ClaimStoreRatingPrompt("v2.9.0", tEligible))

	wp.CompleteStoreRatingPrompt("v2.9.0", tEligible, true)
	assert.False(t, wp.ClaimStoreRatingPrompt("v2.9.1", tEligible.Add(48*time.Hour)))

	var nilPlugin *Plugin
	assert.False(t, nilPlugin.ClaimStoreRatingPrompt("v2.9.0", tEligible))
	nilPlugin.CompleteStoreRatingPrompt("v2.9.0", tEligible, true)
}

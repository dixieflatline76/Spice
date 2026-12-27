package wallpaper

import (
	"errors"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/zalando/go-keyring"
)

func TestConfig_SecretCachingAndMutation(t *testing.T) {
	keyring.MockInit()
	t.Cleanup(keyring.MockInit)
	ResetConfig()
	t.Cleanup(ResetConfig)

	cfg := newConfig(NewMockPreferences(), EditionPolicy{Lite: false})

	// Cold misses on unset secrets should return "" and populate the negative cache.
	assert.Equal(t, "", cfg.GetWallhavenAPIKey())
	assert.Equal(t, "", cfg.GetPexelsAPIKey())
	assert.Equal(t, "", cfg.GetWikimediaPersonalToken())
	assert.Equal(t, "", cfg.GetWikimediaToken())
	assert.Equal(t, "", cfg.GetWikimediaRefreshToken())
	assert.Equal(t, "", cfg.GetGooglePhotosToken())
	assert.Equal(t, "", cfg.GetGooglePhotosRefreshToken())

	// Directly mutating the underlying mock keyring behind Config's back must NOT bypass the cache,
	// proving subsequent Get* calls hit in-memory cache rather than invoking OS keyring/security CLI.
	require.NoError(t, keyring.Set(PexelsAPIKeyPrefKey, cfg.userid, "out-of-band-pexels"))
	assert.Equal(t, "", cfg.GetPexelsAPIKey(), "negative cache must prevent repeated OS keyring lookups")

	// Set* methods must write through to both keyring and cache.
	cfg.SetWallhavenAPIKey("wh-key-1")
	cfg.SetPexelsAPIKey("px-key-1")
	cfg.SetWikimediaPersonalToken("wm-pat-1")
	cfg.SetWikimediaToken("wm-tok-1")
	cfg.SetWikimediaRefreshToken("wm-ref-1")
	cfg.SetGooglePhotosToken("gp-tok-1")
	cfg.SetGooglePhotosRefreshToken("gp-ref-1")

	assert.Equal(t, "wh-key-1", cfg.GetWallhavenAPIKey())
	assert.Equal(t, "px-key-1", cfg.GetPexelsAPIKey())
	assert.Equal(t, "wm-pat-1", cfg.GetWikimediaPersonalToken())
	assert.Equal(t, "wm-tok-1", cfg.GetWikimediaToken())
	assert.Equal(t, "wm-ref-1", cfg.GetWikimediaRefreshToken())
	assert.Equal(t, "gp-tok-1", cfg.GetGooglePhotosToken())
	assert.Equal(t, "gp-ref-1", cfg.GetGooglePhotosRefreshToken())

	// A fresh Config instance (simulating restart) must read the persisted keyring values.
	cfgReloaded := newConfig(NewMockPreferences(), EditionPolicy{Lite: false})
	assert.Equal(t, "wh-key-1", cfgReloaded.GetWallhavenAPIKey())
	assert.Equal(t, "px-key-1", cfgReloaded.GetPexelsAPIKey())
	assert.Equal(t, "wm-pat-1", cfgReloaded.GetWikimediaPersonalToken())
	assert.Equal(t, "wm-tok-1", cfgReloaded.GetWikimediaToken())
	assert.Equal(t, "wm-ref-1", cfgReloaded.GetWikimediaRefreshToken())
	assert.Equal(t, "gp-tok-1", cfgReloaded.GetGooglePhotosToken())
	assert.Equal(t, "gp-ref-1", cfgReloaded.GetGooglePhotosRefreshToken())

	// Clearing deleteOnEmpty secrets (Wikimedia tokens) deletes from keyring and caches "".
	cfg.SetWikimediaPersonalToken("")
	cfg.SetWikimediaToken("")
	cfg.SetWikimediaRefreshToken("")
	assert.Equal(t, "", cfg.GetWikimediaPersonalToken())
	assert.Equal(t, "", cfg.GetWikimediaToken())
	assert.Equal(t, "", cfg.GetWikimediaRefreshToken())

	_, err := keyring.Get(WikimediaTokenPrefKey, cfg.userid)
	assert.ErrorIs(t, err, keyring.ErrNotFound)
	_, err = keyring.Get(WikimediaAccessTokenPrefKey, cfg.userid)
	assert.ErrorIs(t, err, keyring.ErrNotFound)
	_, err = keyring.Get(WikimediaRefreshTokenPrefKey, cfg.userid)
	assert.ErrorIs(t, err, keyring.ErrNotFound)

	// Lite edition must suppress Wallhaven API key without clearing the cached Full value.
	cfg.SetEditionPolicy(EditionPolicy{Lite: true})
	assert.Equal(t, "", cfg.GetWallhavenAPIKey())
	cfg.SetEditionPolicy(EditionPolicy{Lite: false})
	assert.Equal(t, "wh-key-1", cfg.GetWallhavenAPIKey())
}

func TestConfig_SecretTransientErrorAndConcurrency(t *testing.T) {
	keyring.MockInitWithError(errors.New("keychain locked"))
	t.Cleanup(keyring.MockInit)
	cfg := newConfig(NewMockPreferences(), EditionPolicy{Lite: false})

	// Non-ErrNotFound error must return "" without poisoning the cache.
	assert.Equal(t, "", cfg.GetPexelsAPIKey())
	cfg.SetPexelsAPIKey("will-fail")
	assert.Equal(t, "", cfg.GetPexelsAPIKey())

	// Once keyring recovers, Get* should succeed on retry.
	keyring.MockInit()
	require.NoError(t, keyring.Set(PexelsAPIKeyPrefKey, cfg.userid, "recovered-key"))
	assert.Equal(t, "recovered-key", cfg.GetPexelsAPIKey())

	// Race-free concurrent reads and writes across keys.
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				if id%2 == 0 {
					cfg.SetWallhavenAPIKey("concurrent-wh")
					cfg.SetGooglePhotosToken("concurrent-gp")
				} else {
					_ = cfg.GetWallhavenAPIKey()
					_ = cfg.GetGooglePhotosToken()
				}
			}
		}(i)
	}
	wg.Wait()
	assert.Equal(t, "concurrent-wh", cfg.GetWallhavenAPIKey())
	assert.Equal(t, "concurrent-gp", cfg.GetGooglePhotosToken())
}

func TestConfig_InitKeyringForEnvironment_HermeticUnderGoTest(t *testing.T) {
	t.Cleanup(keyring.MockInit)

	// Under `go test`, testing.Testing() is true and package init() must already
	// have engaged the in-memory mock keyring.
	require.True(t, testing.Testing())

	initKeyringForEnvironment(true)
	require.NoError(t, keyring.Set(PexelsAPIKeyPrefKey, "hermetic-test-uid", "sentinel-secret"))

	// Production `go build` path (isTesting == false) must be a pure no-op and
	// leave the active keyring provider untouched.
	initKeyringForEnvironment(false)
	got, err := keyring.Get(PexelsAPIKeyPrefKey, "hermetic-test-uid")
	require.NoError(t, err)
	assert.Equal(t, "sentinel-secret", got)

	// Test binary path (isTesting == true) must swap to a fresh in-memory mock,
	// guaranteeing zero leakage to or from the host OS keychain.
	initKeyringForEnvironment(true)
	_, err = keyring.Get(PexelsAPIKeyPrefKey, "hermetic-test-uid")
	assert.ErrorIs(t, err, keyring.ErrNotFound)
}

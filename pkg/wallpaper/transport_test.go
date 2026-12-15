package wallpaper

import (
	"bytes"
	"io"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type captureRoundTripper struct {
	lastUA string
}

func (c *captureRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	c.lastUA = req.Header.Get("User-Agent")
	return &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(bytes.NewReader(nil)),
	}, nil
}

func TestUserAgentTransport_PreservesExplicitProviderUserAgent(t *testing.T) {
	capRT := &captureRoundTripper{}
	tr := &UserAgentTransport{
		RoundTripper: capRT,
		UserAgent:    "Mozilla/5.0 (Fallback Browser UA)",
	}

	// 1. Unset User-Agent receives fallback browser User-Agent without mutating original request
	reqDefault, err := http.NewRequest(http.MethodGet, "https://wallhaven.cc/api/v1/search", nil)
	require.NoError(t, err)
	resp, err := tr.RoundTrip(reqDefault)
	require.NoError(t, err)
	_ = resp.Body.Close()
	assert.Equal(t, "Mozilla/5.0 (Fallback Browser UA)", capRT.lastUA)
	assert.Empty(t, reqDefault.Header.Get("User-Agent"), "Original request headers must not be mutated")

	// 2. Explicit Wikimedia policy User-Agent must be preserved verbatim (prevents Wikimedia HTTP 429)
	const wikimediaUA = "Spice-Wallpaper-App/1.0 (https://github.com/dixieflatline76/Spice; contact@dixieflatline.com)"
	reqWiki, err := http.NewRequest(http.MethodGet, "https://commons.wikimedia.org/w/api.php", nil)
	require.NoError(t, err)
	reqWiki.Header.Set("User-Agent", wikimediaUA)
	resp2, err := tr.RoundTrip(reqWiki)
	require.NoError(t, err)
	_ = resp2.Body.Close()
	assert.Equal(t, wikimediaUA, capRT.lastUA)
}

func TestImageStore_SetVirtualFramingFlags(t *testing.T) {
	tmpDir := t.TempDir()
	fm := NewFileManager(tmpDir)
	require.NoError(t, fm.EnsureDirs())

	store := NewImageStore()
	store.SetAsyncSave(false)
	store.SetFileManager(fm, filepath.Join(tmpDir, "cache.json"))

	assert.False(t, store.SetVirtualFramingFlags("missing_id", "3440x1440", true, true))

	require.True(t, store.Add(provider.Image{
		ID:       "Rijksmuseum_1",
		Provider: "Rijksmuseum",
		Width:    4000,
		Height:   3200,
	}))

	// Framed + Matted
	require.True(t, store.SetVirtualFramingFlags("Rijksmuseum_1", "3440x1440", true, true))
	got, ok := store.GetByID("Rijksmuseum_1")
	require.True(t, ok)
	assert.True(t, got.ProcessingFlags["VirtualFramed:3440x1440"])
	assert.True(t, got.ProcessingFlags["VirtualMatted:3440x1440"])

	// Framed + Unmatted (canvas style)
	require.True(t, store.SetVirtualFramingFlags("Rijksmuseum_1", "3440x1440", true, false))
	got, ok = store.GetByID("Rijksmuseum_1")
	require.True(t, ok)
	assert.True(t, got.ProcessingFlags["VirtualFramed:3440x1440"])
	assert.False(t, got.ProcessingFlags["VirtualMatted:3440x1440"])

	// Unframed clears both
	require.True(t, store.SetVirtualFramingFlags("Rijksmuseum_1", "3440x1440", false, false))
	got, ok = store.GetByID("Rijksmuseum_1")
	require.True(t, ok)
	assert.False(t, got.ProcessingFlags["VirtualFramed:3440x1440"])
	assert.False(t, got.ProcessingFlags["VirtualMatted:3440x1440"])
}

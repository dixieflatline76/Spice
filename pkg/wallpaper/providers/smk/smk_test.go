package smk

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/dixieflatline76/Spice/v2/docs/collections"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseURL(t *testing.T) {
	p := &Provider{}

	tests := []struct {
		name    string
		url     string
		wantErr bool
	}{
		{
			name:    "Any URL",
			url:     "https://www.smk.dk/en/",
			wantErr: true, // we don't support arbitrary URLs yet since everything is curated
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := p.ParseURL(tt.url)
			if tt.wantErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestWithResolution(t *testing.T) {
	p := &Provider{}

	tests := []struct {
		name     string
		url      string
		width    int
		height   int
		expected string
	}{
		{
			name:     "IIIF Full Region",
			url:      "https://iip.smk.dk/iiif/jp2/KMS1621.tif.jp2/full/!2048,2048/0/default.jpg",
			width:    1920,
			height:   1080,
			expected: "https://iip.smk.dk/iiif/jp2/KMS1621.tif.jp2/full/!1920,1080/0/default.jpg",
		},
		{
			name:     "Non IIIF URL",
			url:      "https://example.com/image.jpg",
			width:    1920,
			height:   1080,
			expected: "https://example.com/image.jpg", // unchanged
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := p.WithResolution(tt.url, tt.width, tt.height)
			assert.Equal(t, tt.expected, got)
		})
	}
}

func TestFetchArtworkDetails_SkipsThumbnailOnlyAndPopulatesIIIFAndDimensions(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Query().Get("object_number") {
		case "KMS317":
			// Exact KMS317 API payload shape: no IIIF scan, both native & thumbnail point to /api/v1/thumbnail/
			_, _ = w.Write([]byte(`{"items":[{
				"titles":[{"title":"Prospekt af byen Arnhem","language":"dansk"}],
				"artist":["Jan Josefsz van Goyen"],
				"image_width":1600,
				"image_height":1072,
				"image_iiif_id":"",
				"image_thumbnail":"https://api.smk.dk/api/v1/thumbnail/394a0fb5-bfa0-4e19-b512-f3d54853da3e.jpg",
				"image_native":"https://api.smk.dk/api/v1/thumbnail/394a0fb5-bfa0-4e19-b512-f3d54853da3e.jpg",
				"frontend_url":"https://open.smk.dk/artwork/image/KMS317"
			}]}`))
		case "KMS1":
			_, _ = w.Write([]byte(`{"items":[{
				"titles":[{"title":"Landscape","language":"en"}],
				"artist":["Master Artist"],
				"image_width":7174,
				"image_height":5536,
				"image_iiif_id":"https://iip.smk.dk/iiif/jp2/9g54xm869_KMS1-cropped.tif.jp2",
				"image_thumbnail":"https://iip-thumb.smk.dk/iiif/jp2/9g54xm869_KMS1-cropped.tif.jp2/full/!1024,/0/default.jpg",
				"image_native":"https://api.smk.dk/api/v1/download/slow-proxy/KMS1.jpg",
				"frontend_url":"https://open.smk.dk/artwork/image/KMS1"
			}]}`))
		}
	}))
	defer ts.Close()

	client := &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			u, _ := req.URL.Parse(ts.URL + req.URL.RequestURI())
			req.URL = u
			return http.DefaultTransport.RoundTrip(req)
		}),
	}
	p := NewProvider(nil, client)

	// 1. KMS317 thumbnail-only record must be skipped completely at top of funnel
	kms317, err := p.fetchArtworkDetails(context.Background(), "KMS317")
	require.NoError(t, err)
	assert.Nil(t, kms317, "Thumbnail-only SMK records without high-res IIIF/download master must be skipped")

	// 2. KMS1 high-res IIIF record must populate Width/Height and fast IIIF master URL
	kms1, err := p.fetchArtworkDetails(context.Background(), "KMS1")
	require.NoError(t, err)
	require.NotNil(t, kms1)
	assert.Equal(t, 7174, kms1.Width)
	assert.Equal(t, 5536, kms1.Height)
	assert.Contains(t, kms1.Path, "https://iip.smk.dk/iiif/jp2/9g54xm869_KMS1-cropped.tif.jp2/full/")

	// 3. Curated smk.json must not contain known thumbnail-only IDs KMS317 or DEP42
	smkBytes, err := collections.FS.ReadFile("smk.json")
	require.NoError(t, err)
	rawSMK := string(smkBytes)
	assert.NotContains(t, rawSMK, `"KMS317"`)
	assert.NotContains(t, rawSMK, `"DEP42"`)
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }


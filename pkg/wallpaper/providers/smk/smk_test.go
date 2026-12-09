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

func TestSMK_PolicyFreeAdapterLeavesRejectionToEngine(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Query().Get("object_number") {
		case "KMS317":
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
				"image_native":"https://api.smk.dk/api/v1/download/native-url/KMS1.jpg",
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

	// 1. SMK is a policy-free catalog adapter: it returns KMS317 unfiltered with its raw URL
	// and dimension metadata so the Engine decides whether it fits connected displays (e.g.
	// rejected at Gate 0 on 3440x1440, usable without upscaling on 1366x768).
	kms317, err := p.fetchArtworkDetails(context.Background(), "KMS317")
	require.NoError(t, err)
	require.NotNil(t, kms317, "Provider must remain policy-free and leave resolution rejection to the Engine")
	assert.Equal(t, 1600, kms317.Width)
	assert.Equal(t, 1072, kms317.Height)
	assert.Equal(t, "https://api.smk.dk/api/v1/thumbnail/394a0fb5-bfa0-4e19-b512-f3d54853da3e.jpg", kms317.Path)

	// 2. KMS1 uses original ImageNative chain without rewriting URLs in the provider
	kms1, err := p.fetchArtworkDetails(context.Background(), "KMS1")
	require.NoError(t, err)
	require.NotNil(t, kms1)
	assert.Equal(t, 7174, kms1.Width)
	assert.Equal(t, 5536, kms1.Height)
	assert.Equal(t, "https://api.smk.dk/api/v1/download/native-url/KMS1.jpg", kms1.Path)

	// 3. Curated smk.json retains KMS317 and DEP42 (no monitor-specific manifest pruning)
	smkBytes, err := collections.FS.ReadFile("smk.json")
	require.NoError(t, err)
	rawSMK := string(smkBytes)
	assert.Contains(t, rawSMK, `"KMS317"`)
	assert.Contains(t, rawSMK, `"DEP42"`)
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }


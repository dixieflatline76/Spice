package smk

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/dixieflatline76/Spice/v3/docs/collections"
	"github.com/dixieflatline76/Spice/v3/pkg/provider"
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

	// 2. KMS1 prefers direct unscaled IIIF master URL when image_iiif_id is present (bypassing slow /api/v1/download/ proxy)
	kms1, err := p.fetchArtworkDetails(context.Background(), "KMS1")
	require.NoError(t, err)
	require.NotNil(t, kms1)
	assert.Equal(t, 7174, kms1.Width)
	assert.Equal(t, 5536, kms1.Height)
	assert.Equal(t, "https://iip.smk.dk/iiif/jp2/9g54xm869_KMS1-cropped.tif.jp2/full/max/0/default.jpg", kms1.Path)

	// 3. Provider implements PacedProvider so Dispatcher paces SMK requests fairly
	var paced provider.PacedProvider = p
	assert.Greater(t, paced.GetAPIPacing().Milliseconds(), int64(0))
	assert.Greater(t, paced.GetProcessPacing().Milliseconds(), int64(0))

	// 4. Curated smk.json retains KMS317 and DEP42 (no monitor-specific manifest pruning)
	smkBytes, err := collections.FS.ReadFile("smk.json")
	require.NoError(t, err)
	rawSMK := string(smkBytes)
	assert.Contains(t, rawSMK, `"KMS317"`)
	assert.Contains(t, rawSMK, `"DEP42"`)
}

func TestSMK_FetchImages_PageBatchAndConsecutiveFailurePropagation(t *testing.T) {
	var failHits atomic.Int32
	failSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		failHits.Add(1)
		w.WriteHeader(http.StatusGatewayTimeout)
	}))
	defer failSrv.Close()

	failClient := &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			u, _ := req.URL.Parse(failSrv.URL + req.URL.RequestURI())
			req.URL = u
			return http.DefaultTransport.RoundTrip(req)
		}),
	}
	failProv := NewProvider(nil, failClient)
	imgs, err := failProv.FetchImages(context.Background(), CollectionHighlights, 1)
	require.Error(t, err, "SMK FetchImages must propagate upstream failure instead of returning (nil, nil)")
	assert.Empty(t, imgs)
	assert.Equal(t, int32(3), failHits.Load(), "SMK FetchImages must abort early after 3 consecutive upstream errors")

	var okHits atomic.Int32
	okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		okHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"items":[{"titles":[{"title":"Work","language":"en"}],"artist":["Artist"],"image_width":4000,"image_height":3000,"image_iiif_id":"https://iip.smk.dk/iiif/jp2/work.tif.jp2"}]}`))
	}))
	defer okSrv.Close()

	okClient := &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			u, _ := req.URL.Parse(okSrv.URL + req.URL.RequestURI())
			req.URL = u
			return http.DefaultTransport.RoundTrip(req)
		}),
	}
	okProv := NewProvider(nil, okClient)
	page1, err := okProv.FetchImages(context.Background(), CollectionHighlights, 1)
	require.NoError(t, err)
	assert.Len(t, page1, 15, "SMK page size should be capped at 15 items per page")

	// Out-of-range page returns nil, nil
	pageOut, err := okProv.FetchImages(context.Background(), CollectionHighlights, 9999)
	require.NoError(t, err)
	assert.Nil(t, pageOut)

	// Canceled context returns ctx.Err()
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = okProv.FetchImages(canceledCtx, CollectionHighlights, 1)
	assert.ErrorIs(t, err, context.Canceled)
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestFetchArtworkDetails_TitleArtistYearAndTechniques(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Query().Get("object_number") {
		case "KMS1":
			_, _ = w.Write([]byte(`{"items":[{
				"titles":[{"title":"Dansk Titel","language":"da"},{"title":"View of Copenhagen","language":"en"}],
				"artist":["Christen Købke"],
				"production_date":[{"period":"1835"}],
				"techniques":["Oil on canvas","Glaze"],
				"image_iiif_id":"https://iip.smk.dk/iiif/jp2/kms1.tif.jp2/",
				"image_width":4000,"image_height":3000,
				"frontend_url":"https://open.smk.dk/artwork/image/KMS1"
			}]}`))
		case "KMS_NATIVE":
			_, _ = w.Write([]byte(`{"items":[{
				"titles":[{"title":"Native Work","language":"da"}],
				"image_native":"https://example.com/native.jpg"
			}]}`))
		case "KMS_THUMB":
			_, _ = w.Write([]byte(`{"items":[{
				"image_thumbnail":"https://example.com/thumb.jpg"
			}]}`))
		case "KMS_NOIMG":
			_, _ = w.Write([]byte(`{"items":[{}]}`))
		case "KMS_EMPTY":
			_, _ = w.Write([]byte(`{"items":[]}`))
		case "KMS_BADJSON":
			_, _ = w.Write([]byte(`{invalid`))
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer srv.Close()

	client := &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			u, _ := req.URL.Parse(srv.URL + req.URL.RequestURI())
			req.URL = u
			return http.DefaultTransport.RoundTrip(req)
		}),
	}
	p := NewProvider(nil, client)

	img, err := p.fetchArtworkDetails(context.Background(), "KMS1")
	require.NoError(t, err)
	require.NotNil(t, img)
	assert.Equal(t, "View of Copenhagen", img.Title)
	assert.Equal(t, "Christen Købke", img.Artist)
	assert.Equal(t, "1835", img.Year)
	assert.Equal(t, "Oil on canvas, Glaze", img.Description)
	assert.Equal(t, "View of Copenhagen, Christen Købke", img.Attribution)

	imgNative, err := p.fetchArtworkDetails(context.Background(), "KMS_NATIVE")
	require.NoError(t, err)
	assert.Equal(t, "https://example.com/native.jpg", imgNative.Path)
	assert.Equal(t, "https://open.smk.dk/artwork/image/KMS_NATIVE", imgNative.ViewURL)

	imgThumb, err := p.fetchArtworkDetails(context.Background(), "KMS_THUMB")
	require.NoError(t, err)
	assert.Equal(t, "https://example.com/thumb.jpg", imgThumb.Path)
	assert.Empty(t, imgThumb.Title, "Missing SMK titles must leave Title empty instead of 'Unknown'")
	assert.Equal(t, "Unknown, Unknown", imgThumb.Attribution)

	imgNoImg, err := p.fetchArtworkDetails(context.Background(), "KMS_NOIMG")
	require.NoError(t, err)
	assert.Nil(t, imgNoImg)

	_, err = p.fetchArtworkDetails(context.Background(), "KMS_EMPTY")
	assert.Error(t, err)
	_, err = p.fetchArtworkDetails(context.Background(), "KMS_BADJSON")
	assert.Error(t, err)
	_, err = p.fetchArtworkDetails(context.Background(), "KMS_500")
	assert.Error(t, err)
}

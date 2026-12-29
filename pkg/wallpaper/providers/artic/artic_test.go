package artic

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseURL(t *testing.T) {
	p := &Provider{} // We'll implement this soon

	tests := []struct {
		name    string
		url     string
		want    string
		wantErr bool
	}{
		{
			name: "Direct Artwork URL",
			url:  "https://www.artic.edu/artworks/27992/a-sunday-on-la-grande-jatte-1884",
			want: "object:27992",
		},
		{
			name: "Direct Artwork URL Simple",
			url:  "https://www.artic.edu/artworks/111628",
			want: "object:111628",
		},
		{
			name:    "Invalid Domain",
			url:     "https://example.com/artworks/27992",
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := p.ParseURL(tt.url)
			if tt.wantErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
				assert.Equal(t, tt.want, got)
			}
		})
	}
}

func TestGetIIIFURL_UsesAllowlistedWidthSyntax(t *testing.T) {
	imageID := "e9667990-97ee-173f-29f9-55d9aff5d918"

	// AIC's Cantaloupe IIIF allowlist rejects !W,H bounding boxes (e.g. !4096,4096 -> HTTP 403)
	// and serves width-only allowlisted tiers up to 3000,.
	got := getIIIFWidthURL(imageID, AICMasterIIIFWidth)
	expected := "https://www.artic.edu/iiif/2/e9667990-97ee-173f-29f9-55d9aff5d918/full/3000,/0/default.jpg"
	assert.Equal(t, expected, got)

	// High-res landscape (nativeH >= 3000) upgrades to ",3000" for 4K/ultrawide resolution (> 3000px wide)
	uLand, wLand, hLand := buildAICMasterIIIF(imageID, 9310, 6237)
	assert.Equal(t, "https://www.artic.edu/iiif/2/e9667990-97ee-173f-29f9-55d9aff5d918/full/,3000/0/default.jpg", uLand)
	assert.Equal(t, 4478, wLand)
	assert.Equal(t, 3000, hLand)
	assert.Equal(t, "https://www.artic.edu/iiif/2/e9667990-97ee-173f-29f9-55d9aff5d918/full/843,/0/default.jpg", scaleIIIFThumbnail(uLand, AICThumbnailIIIFWidth))

	// Extreme panoramic scroll exceeding maxArea falls back safely to "3000,"
	uScroll, wScroll, hScroll := buildAICMasterIIIF(imageID, 80000, 3000)
	assert.Equal(t, expected, uScroll)
	assert.Equal(t, 3000, wScroll)
	assert.Equal(t, 113, hScroll)

	// Landscape with nativeH < 3000 (where ",3000" would 403) stays on "3000,"
	uWideLowH, wWideLowH, hWideLowH := buildAICMasterIIIF(imageID, 4000, 2000)
	assert.Equal(t, expected, uWideLowH)
	assert.Equal(t, 3000, wWideLowH)
	assert.Equal(t, 1500, hWideLowH)

	// Portrait > 3000 stays on "3000," (AIC clamps max height to 3000)
	uPort, wPort, hPort := buildAICMasterIIIF(imageID, 19848, 24629)
	assert.Equal(t, expected, uPort)
	assert.Equal(t, 2418, wPort)
	assert.Equal(t, 3000, hPort)

	// Thin vertical ribbon exercises scaledW < 1 clamp
	_, wThinV, hThinV := buildAICMasterIIIF(imageID, 1, 10000000)
	assert.Equal(t, 1, wThinV)
	assert.Equal(t, 3000, hThinV)

	// Thin horizontal ribbon exercises scaledH < 1 clamp
	_, wThinH, hThinH := buildAICMasterIIIF(imageID, 10000000, 1)
	assert.Equal(t, 3000, wThinH)
	assert.Equal(t, 1, hThinH)

	// Smaller artwork <= 3000 on both axes preserves exact native dimensions
	uSmall, wSmall, hSmall := buildAICMasterIIIF(imageID, 1817, 2250)
	assert.Equal(t, expected, uSmall)
	assert.Equal(t, 1817, wSmall)
	assert.Equal(t, 2250, hSmall)

	// Unknown dimensions (0x0) falls back to "3000," with 0x0
	uZero, wZero, hZero := buildAICMasterIIIF(imageID, 0, 0)
	assert.Equal(t, expected, uZero)
	assert.Equal(t, 0, wZero)
	assert.Equal(t, 0, hZero)
}

type mockRoundTripper struct{}

func (m *mockRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	// Add random delay to simulate concurrent jitter
	time.Sleep(time.Duration(rand.Intn(50)) * time.Millisecond) //nolint:gosec // G404: non-security test jitter

	// Extract ID from URL
	// https://api.artic.edu/api/v1/artworks/123?fields=...
	parts := strings.Split(req.URL.Path, "/")
	idStr := strings.Split(parts[len(parts)-1], "?")[0]

	body := fmt.Sprintf(`{
		"data": {
			"id": %s,
			"title": "Mock Artwork %s",
			"image_id": "img-%s"
		}
	}`, idStr, idStr, idStr)

	return &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(bytes.NewBufferString(body)),
	}, nil
}

func TestFetchImages_SequentialOrder(t *testing.T) {
	p := &Provider{
		httpClient: &http.Client{
			Transport: &mockRoundTripper{},
		},
		idCache: make(map[string][]int),
	}

	// Use real key from artic.json that has known IDs
	images, err := p.FetchImages(context.Background(), "artic_impressionism", 1)
	assert.NoError(t, err)

	// In artic_impressionism we have 30 IDs, so pageSize 10 will return 10
	assert.Len(t, images, 10)

	// Just check the first few to ensure sequential order is maintained and allowlisted 3000, URLs are used
	expectedPrefix := []string{"28560", "20684", "14655"}
	for i, exp := range expectedPrefix {
		assert.Equal(t, exp, images[i].ID)
		assert.Equal(t, fmt.Sprintf("https://www.artic.edu/iiif/2/img-%s/full/3000,/0/default.jpg", exp), images[i].Path)
	}
}

func TestFetchThumbnails_TDD(t *testing.T) {
	p := &Provider{
		httpClient: &http.Client{
			Transport: &mockRoundTripper{},
		},
	}

	ids := []string{"123", "456"}
	thumbnails, err := p.FetchThumbnails(context.Background(), ids)
	assert.NoError(t, err)

	assert.Len(t, thumbnails, 2)
	assert.Equal(t, "123", thumbnails[0].ID)
	assert.Equal(t, "https://www.artic.edu/iiif/2/img-123/full/843,/0/default.jpg", thumbnails[0].URL)
	assert.Equal(t, "https://www.artic.edu/artworks/123", thumbnails[0].ViewURL)

	assert.Equal(t, "456", thumbnails[1].ID)
	assert.Equal(t, "https://www.artic.edu/iiif/2/img-456/full/843,/0/default.jpg", thumbnails[1].URL)
	assert.Equal(t, "https://www.artic.edu/artworks/456", thumbnails[1].ViewURL)
}

type failingAICRoundTripper struct {
	hits atomic.Int32
}

func (f *failingAICRoundTripper) RoundTrip(_ *http.Request) (*http.Response, error) {
	f.hits.Add(1)
	return &http.Response{
		StatusCode: http.StatusServiceUnavailable,
		Status:     "503 Service Unavailable",
		Body:       io.NopCloser(bytes.NewBufferString("unavailable")),
	}, nil
}

func TestFetchImages_ConsecutiveErrorsAbortAndReturnBatchError(t *testing.T) {
	rt := &failingAICRoundTripper{}
	p := &Provider{
		httpClient: &http.Client{Transport: rt},
		idCache:    make(map[string][]int),
	}

	imgs, err := p.FetchImages(context.Background(), "artic_impressionism", 1)
	assert.Nil(t, imgs)
	require.Error(t, err)
	assert.Equal(t, int32(3), rt.hits.Load())

	var batchErr *provider.UpstreamBatchError
	require.True(t, errors.As(err, &batchErr))
	assert.Equal(t, 3, batchErr.Count)

	// Out-of-range page returns nil, nil
	imgs, err = p.FetchImages(context.Background(), "artic_impressionism", 9999)
	assert.NoError(t, err)
	assert.Nil(t, imgs)

	// Canceled context before fetch returns ctx.Err()
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = p.FetchImages(canceledCtx, "artic_impressionism", 1)
	assert.ErrorIs(t, err, context.Canceled)
}

type aicDetailsRoundTripper struct {
	fn func(*http.Request) (*http.Response, error)
}

func (r aicDetailsRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	return r.fn(req)
}

func TestFetchArtworkDetails_DateAndDescription(t *testing.T) {
	var seenFields string
	p := &Provider{
		httpClient: &http.Client{
			Transport: aicDetailsRoundTripper{fn: func(req *http.Request) (*http.Response, error) {
				seenFields = req.URL.Query().Get("fields")
				switch {
				case strings.Contains(req.URL.Path, "/artworks/101"):
					return &http.Response{
						StatusCode: http.StatusOK,
						Body: io.NopCloser(bytes.NewBufferString(`{
							"data": {
								"id": 101,
								"title": "A Sunday on La Grande Jatte",
								"artist_display": "Georges Seurat\nFrench, 1859-1891",
								"date_display": "1884/86",
								"short_description": "<p>Masterpiece of <i>pointillism</i>.</p>",
								"medium_display": "Oil on canvas",
								"image_id": "img-101",
								"thumbnail": {"width": 4000, "height": 2700}
							}
						}`)),
					}, nil
				case strings.Contains(req.URL.Path, "/artworks/102"):
					return &http.Response{
						StatusCode: http.StatusOK,
						Body: io.NopCloser(bytes.NewBufferString(`{
							"data": {
								"id": 102,
								"title": "Medium Only Work",
								"artist_display": "Artist B",
								"date_display": "1901",
								"medium_display": "Watercolor on paper",
								"image_id": "img-102"
							}
						}`)),
					}, nil
				case strings.Contains(req.URL.Path, "/artworks/103"):
					return &http.Response{
						StatusCode: http.StatusOK,
						Body: io.NopCloser(bytes.NewBufferString(`{
							"data": {
								"id": 103,
								"title": "Short Desc Only",
								"short_description": "Painted in Arles.",
								"image_id": "img-103"
							}
						}`)),
					}, nil
				case strings.Contains(req.URL.Path, "/artworks/104"):
					return &http.Response{
						StatusCode: http.StatusOK,
						Body:       io.NopCloser(bytes.NewBufferString(`{"data":{"id":104,"image_id":""}}`)),
					}, nil
				case strings.Contains(req.URL.Path, "/artworks/105"):
					return &http.Response{
						StatusCode: http.StatusOK,
						Body:       io.NopCloser(bytes.NewBufferString(`{invalid`)),
					}, nil
				default:
					return &http.Response{
						StatusCode: http.StatusInternalServerError,
						Body:       io.NopCloser(bytes.NewBufferString("err")),
					}, nil
				}
			}},
		},
	}

	img, err := p.fetchArtworkDetails(context.Background(), 101)
	require.NoError(t, err)
	require.NotNil(t, img)
	assert.Contains(t, seenFields, "date_display")
	assert.Contains(t, seenFields, "short_description")
	assert.Contains(t, seenFields, "medium_display")
	assert.Equal(t, "Georges Seurat, French, 1859-1891", img.Artist)
	assert.Equal(t, "Georges Seurat\nFrench, 1859-1891", img.Attribution)
	assert.Equal(t, "1884/86", img.Year)
	assert.Equal(t, "Masterpiece of pointillism. (Oil on canvas)", img.Description)

	imgMed, err := p.fetchArtworkDetails(context.Background(), 102)
	require.NoError(t, err)
	assert.Equal(t, "Watercolor on paper", imgMed.Description)

	imgDesc, err := p.fetchArtworkDetails(context.Background(), 103)
	require.NoError(t, err)
	assert.Equal(t, "Painted in Arles.", imgDesc.Description)

	imgNoID, err := p.fetchArtworkDetails(context.Background(), 104)
	require.NoError(t, err)
	assert.Nil(t, imgNoID)

	_, err = p.fetchArtworkDetails(context.Background(), 105)
	assert.Error(t, err)

	_, err = p.fetchArtworkDetails(context.Background(), 500)
	assert.Error(t, err)
}

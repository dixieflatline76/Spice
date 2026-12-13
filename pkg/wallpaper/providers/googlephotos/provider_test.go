package googlephotos

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/dixieflatline76/Spice/v2/pkg/provider"
	"github.com/dixieflatline76/Spice/v2/pkg/wallpaper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestProvider_Basics(t *testing.T) {
	cfg := &wallpaper.Config{}
	client := &http.Client{}
	p := NewProvider(cfg, client)

	assert.Equal(t, "GooglePhotos", p.ID())
	assert.Equal(t, "Google Photos", p.Name())
	assert.Equal(t, "https://photos.google.com", p.HomeURL())
}

func TestProvider_ParseURL(t *testing.T) {
	cfg := &wallpaper.Config{}
	client := &http.Client{}
	p := NewProvider(cfg, client)

	tests := []struct {
		name    string
		input   string
		want    string
		wantErr bool
	}{
		{
			name:    "Valid URL",
			input:   "googlephotos://some-guid-123",
			want:    "googlephotos://some-guid-123",
			wantErr: false,
		},
		{
			name:    "Invalid Scheme",
			input:   "http://google.com",
			wantErr: true,
		},
		{
			name:    "Invalid URL format",
			input:   "://broken",
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := p.ParseURL(tt.input)
			if (err != nil) != tt.wantErr {
				t.Errorf("ParseURL() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if !tt.wantErr && got != tt.want {
				t.Errorf("ParseURL() got = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestProvider_EnrichImage(t *testing.T) {
	cfg := &wallpaper.Config{}
	client := &http.Client{}
	p := NewProvider(cfg, client)

	// EnrichImage currently does nothing, but good to ensure it doesn't error
	img, err := p.EnrichImage(context.Background(), provider.Image{}) // Mock helper? No, just provider.Image
	assert.NoError(t, err)
	assert.Empty(t, img.ID)
}

func TestProvider_FetchImages_NamespacesLocalListingIDsWithoutDoublePrefix(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/local/google_photos/album-guid-1/images", r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[
			{"id": "LocalFolder_album-guid-1_001_PXL", "url": "http://127.0.0.1/a.jpg", "attribution": "Winter Cruise"},
			{"id": "GooglePhotos_LocalFolder_album-guid-1_002_PXL", "url": "http://127.0.0.1/b.jpg", "attribution": "Winter Cruise"}
		]`))
	}))
	defer srv.Close()

	parsed, err := url.Parse(srv.URL)
	require.NoError(t, err)

	p := NewProvider(&wallpaper.Config{}, srv.Client())
	p.apiHost = parsed.Host

	imgs, err := p.FetchImages(context.Background(), "googlephotos://album-guid-1", 1)
	require.NoError(t, err)
	require.Len(t, imgs, 2)
	assert.Equal(t, "GooglePhotos_LocalFolder_album-guid-1_001_PXL", imgs[0].ID,
		"GooglePhotos must namespace LocalFolder_* IDs with GooglePhotos_ so startup migration never creates duplicate IDs")
	assert.Equal(t, "GooglePhotos_LocalFolder_album-guid-1_002_PXL", imgs[1].ID,
		"Already-namespaced GooglePhotos_* IDs must not be double-prefixed")
}

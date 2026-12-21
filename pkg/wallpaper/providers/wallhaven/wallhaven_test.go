package wallhaven

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/dixieflatline76/Spice/v3/pkg/wallpaper"
	"github.com/stretchr/testify/assert"
)

func TestProvider_EnrichImage(t *testing.T) {
	// Setup mock server
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Check URL
		if r.URL.Path != "/api/v1/w/test_id" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		// Return mock response
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"data": {
				"uploader": {
					"username": "TestUser"
				}
			}
		}`))
	}))
	defer ts.Close()

	client := &http.Client{
		Transport: &mockTransport{
			RoundTripFunc: func(req *http.Request) (*http.Response, error) {
				// Redirect to mock server
				u, _ := req.URL.Parse(ts.URL)
				req.URL.Scheme = u.Scheme
				req.URL.Host = u.Host
				return http.DefaultTransport.RoundTrip(req)
			},
		},
	}

	proc := &Provider{
		httpClient: client,
		cfg:        &wallpaper.Config{},
	}

	// Test case
	img := provider.Image{ID: "test_id", Attribution: ""}
	enriched, err := proc.EnrichImage(context.Background(), img)

	assert.NoError(t, err)
	assert.Equal(t, "TestUser", enriched.Attribution)

	// Test case: Already has attribution
	img2 := provider.Image{ID: "test_id_2", Attribution: "Existing"}
	enriched2, err := proc.EnrichImage(context.Background(), img2)
	assert.NoError(t, err)
	assert.Equal(t, "Existing", enriched2.Attribution)

	// Test case: API Error (Non-200)
	tsError := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer tsError.Close()

	clientError := &http.Client{
		Transport: &mockTransport{
			RoundTripFunc: func(req *http.Request) (*http.Response, error) {
				u, _ := req.URL.Parse(tsError.URL)
				req.URL.Scheme = u.Scheme
				req.URL.Host = u.Host
				return http.DefaultTransport.RoundTrip(req)
			},
		},
	}
	providerError := &Provider{httpClient: clientError, cfg: &wallpaper.Config{}}

	img3 := provider.Image{ID: "error_id", Attribution: ""}
	enriched3, err := providerError.EnrichImage(context.Background(), img3)
	assert.NoError(t, err) // Should not error, just return original
	assert.Equal(t, "", enriched3.Attribution)

	// Test case: Malformed JSON
	tsBadJSON := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{invalid_json`))
	}))
	defer tsBadJSON.Close()

	clientBadJSON := &http.Client{
		Transport: &mockTransport{
			RoundTripFunc: func(req *http.Request) (*http.Response, error) {
				u, _ := req.URL.Parse(tsBadJSON.URL)
				req.URL.Scheme = u.Scheme
				req.URL.Host = u.Host
				return http.DefaultTransport.RoundTrip(req)
			},
		},
	}
	providerBadJSON := &Provider{httpClient: clientBadJSON, cfg: &wallpaper.Config{}}

	img4 := provider.Image{ID: "bad_json_id", Attribution: ""}
	enriched4, err := providerBadJSON.EnrichImage(context.Background(), img4)
	assert.Error(t, err) // Should error on decode failure
	assert.Contains(t, err.Error(), "failed to decode")
	assert.Equal(t, "", enriched4.Attribution)
}

func TestProvider_WithResolution(t *testing.T) {
	p := &Provider{}
	width, height := 1920, 1080

	tests := []struct {
		name     string
		inputURL string
		expected string
	}{
		{
			name:     "No existing resolution params",
			inputURL: "https://wallhaven.cc/api/v1/search?q=anime",
			expected: "https://wallhaven.cc/api/v1/search?atleast=1920x1080&q=anime",
		},
		{
			name:     "Existing atleast param",
			inputURL: "https://wallhaven.cc/api/v1/search?q=anime&atleast=2560x1440",
			expected: "https://wallhaven.cc/api/v1/search?q=anime&atleast=2560x1440",
		},
		{
			name:     "Existing resolutions param",
			inputURL: "https://wallhaven.cc/api/v1/search?q=anime&resolutions=1920x1080",
			expected: "https://wallhaven.cc/api/v1/search?q=anime&resolutions=1920x1080",
		},
		{
			name:     "Existing ratios param",
			inputURL: "https://wallhaven.cc/api/v1/search?q=anime&ratios=16x9",
			expected: "https://wallhaven.cc/api/v1/search?q=anime&ratios=16x9",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := p.WithResolution(tt.inputURL, width, height)
			assert.Equal(t, tt.expected, got)
		})
	}
}

func TestProvider_ParseURL(t *testing.T) {
	p := &Provider{}

	tests := []struct {
		name      string
		input     string
		want      string
		wantErr   bool
		errSubstr string
	}{
		{
			name:  "User Favorites URL",
			input: "https://wallhaven.cc/user/TestUser/favorites/123",
			want:  "https://wallhaven.cc/api/v1/collections/TestUser/123",
		},
		{
			name:  "Search URL Simple",
			input: "https://wallhaven.cc/search",
			want:  "https://wallhaven.cc/api/v1/search",
		},

		// Main Categories
		{
			name:  "Main Category - Latest",
			input: "https://wallhaven.cc/latest",
			want:  "https://wallhaven.cc/api/v1/search?order=desc&sorting=date_added",
		},
		{
			name:  "Main Category - Toplist",
			input: "https://wallhaven.cc/toplist",
			want:  "https://wallhaven.cc/api/v1/search?order=desc&sorting=toplist&topRange=1M",
		},
		{
			name:  "Main Category - Hot",
			input: "https://wallhaven.cc/hot",
			want:  "https://wallhaven.cc/api/v1/search?order=desc&sorting=hot",
		},
		{
			name:  "Main Category - Random",
			input: "https://wallhaven.cc/random?seed=123",
			want:  "https://wallhaven.cc/api/v1/search?order=desc&sorting=random",
		},
		{
			name:  "Main Category - Random (No Seed)",
			input: "https://wallhaven.cc/random",
			want:  "https://wallhaven.cc/api/v1/search?order=desc&sorting=random",
		},

		// Standard Search
		{
			name:  "Search URL With Query",
			input: "https://wallhaven.cc/search?q=anime",
			want:  "https://wallhaven.cc/api/v1/search?q=anime",
		},
		{
			name:  "API Collection URL (Pass-through)",
			input: "https://wallhaven.cc/api/v1/collections/TestUser/123",
			want:  "https://wallhaven.cc/api/v1/collections/TestUser/123",
		},
		{
			name:  "API Search URL (Pass-through)",
			input: "https://wallhaven.cc/api/v1/search?q=nature",
			want:  "https://wallhaven.cc/api/v1/search?q=nature",
		},
		{
			name:  "URL with API Key (Should be stripped)",
			input: "https://wallhaven.cc/api/v1/search?q=cats&apikey=secret123",
			want:  "https://wallhaven.cc/api/v1/search?q=cats",
		},
		{
			name:  "URL with Page (Should be stripped)",
			input: "https://wallhaven.cc/api/v1/search?q=cats&page=2",
			want:  "https://wallhaven.cc/api/v1/search?q=cats",
		},
		{
			name:      "Unsupported URL",
			input:     "https://google.com",
			wantErr:   true,
			errSubstr: "not supported",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := p.ParseURL(tt.input)
			if tt.wantErr {
				assert.Error(t, err)
				if tt.errSubstr != "" {
					assert.Contains(t, err.Error(), tt.errSubstr)
				}
			} else {
				assert.NoError(t, err)
				assert.Equal(t, tt.want, got)
			}
		})
	}
}

func TestProvider_FetchImages(t *testing.T) {
	// Setup mock server
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Basic validation of injected params
		query := r.URL.Query()
		if query.Get("apikey") != "test-api-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if query.Get("page") != "1" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"data": [
				{
					"id": "img1",
					"path": "https://w.wallhaven.cc/full/img1.jpg",
					"short_url": "https://wh.cc/img1",
					"file_type": "image/jpeg",
					"uploader": { "username": "User1" }
				},
				{
					"id": "img2",
					"path": "https://w.wallhaven.cc/full/img2.png",
					"short_url": "https://wh.cc/img2",
					"file_type": "image/png",
					"uploader": { "username": "User2" }
				}
			]
		}`))
	}))
	defer ts.Close()

	client := &http.Client{
		Transport: &mockTransport{
			RoundTripFunc: func(req *http.Request) (*http.Response, error) {
				// Redirect to mock server
				u, _ := req.URL.Parse(ts.URL)
				req.URL.Scheme = u.Scheme
				req.URL.Host = u.Host
				return http.DefaultTransport.RoundTrip(req)
			},
		},
	}

	// Create Provider
	p := NewProvider(&wallpaper.Config{}, client)
	p.SetAPIKeyForTesting("test-api-key")

	// Test Success
	images, err := p.FetchImages(context.Background(), "https://wallhaven.cc/api/v1/search", 1)
	assert.NoError(t, err)
	assert.Len(t, images, 2)
	assert.Equal(t, "img1", images[0].ID)
	assert.Equal(t, "User1", images[0].Attribution)

	// Test Error Case: Bad API Key (401)
	pBad := NewProvider(&wallpaper.Config{}, client)
	pBad.SetAPIKeyForTesting("wrong-key")
	_, err = pBad.FetchImages(context.Background(), "https://wallhaven.cc/api/v1/search", 1)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "status: 401")

	// Test nil Config (unauthenticated public search does not panic and omits empty apikey)
	pNilCfg := NewProvider(nil, client)
	_, err = pNilCfg.FetchImages(context.Background(), "https://wallhaven.cc/api/v1/search", 1)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "status: 401")

	// Test invalid URL, bad JSON, and Rate Limit (429)
	_, err = pNilCfg.FetchImages(context.Background(), "://invalid-url", 1)
	assert.Error(t, err)

	rlSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("badjson") == "1" {
			_, _ = w.Write([]byte(`{invalid`))
			return
		}
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer rlSrv.Close()
	pRL := NewProvider(nil, rlSrv.Client())
	_, err = pRL.FetchImages(context.Background(), rlSrv.URL+"/api/v1/search", 1)
	assert.ErrorContains(t, err, "status: 429")
	_, err = pRL.FetchImages(context.Background(), rlSrv.URL+"/api/v1/search?badjson=1", 1)
	assert.Error(t, err)

	// Test non-nil Config without testAPIKey and canceled context transport error
	pCfg := NewProvider(&wallpaper.Config{}, rlSrv.Client())
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = pCfg.FetchImages(canceledCtx, rlSrv.URL+"/api/v1/search", 1)
	assert.Error(t, err)
}

// mockTransport allows mocking HTTP responses
type mockTransport struct {
	RoundTripFunc func(req *http.Request) (*http.Response, error)
}

func (m *mockTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return m.RoundTripFunc(req)
}

func TestProvider_EnrichImage_TagsCategoryAndErrors(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/w/anime1":
			assert.Equal(t, "secret-key", r.URL.Query().Get("apikey"))
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"data": {
					"category": "anime",
					"uploader": {"username": "Dehisim"},
					"tags": [
						{"name": "Cyberpunk"},
						{"name": "Neon"},
						{"name": "cyberpunk"},
						{"name": "Rainy Night"}
					]
				}
			}`))
		case "/api/v1/w/general1":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"data": {
					"category": "general",
					"uploader": {"username": "PhotoGuy"},
					"tags": [{"name": "Mountains"}, {"name": "Lake"}]
				}
			}`))
		case "/api/v1/w/badjson":
			_, _ = w.Write([]byte(`{invalid`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ts.Close()

	client := &http.Client{
		Transport: &mockTransport{
			RoundTripFunc: func(req *http.Request) (*http.Response, error) {
				u, _ := req.URL.Parse(ts.URL)
				req.URL.Scheme = u.Scheme
				req.URL.Host = u.Host
				return http.DefaultTransport.RoundTrip(req)
			},
		},
	}

	p := NewProvider(&wallpaper.Config{}, client)
	p.SetAPIKeyForTesting("secret-key")

	// Non-general category is prepended to normalized tags + Artist mirrors uploader
	enriched, err := p.EnrichImage(context.Background(), provider.Image{ID: "anime1"})
	assert.NoError(t, err)
	assert.Equal(t, "Dehisim", enriched.Attribution)
	assert.Equal(t, "Dehisim", enriched.Artist)
	assert.Equal(t, []string{"anime", "cyberpunk", "neon", "rainy night"}, enriched.Tags)

	// "general" category is omitted from tags
	genImg, err := p.EnrichImage(context.Background(), provider.Image{ID: "general1"})
	assert.NoError(t, err)
	assert.Equal(t, "PhotoGuy", genImg.Artist)
	assert.Equal(t, []string{"mountains", "lake"}, genImg.Tags)

	// Non-200 status soft-fails and returns original image untouched
	orig := provider.Image{ID: "missing404", Attribution: "KeepMe"}
	soft, err := p.EnrichImage(context.Background(), orig)
	assert.NoError(t, err)
	assert.Equal(t, orig, soft)

	// Invalid JSON returns decode error
	_, err = p.EnrichImage(context.Background(), provider.Image{ID: "badjson"})
	assert.Error(t, err)

	// Canceled context returns transport error
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = p.EnrichImage(canceledCtx, provider.Image{ID: "anime1"})
	assert.Error(t, err)
}

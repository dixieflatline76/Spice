package pexels

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/dixieflatline76/Spice/v3/pkg/ui/schema"
	"github.com/dixieflatline76/Spice/v3/pkg/ui/setting"
	"github.com/dixieflatline76/Spice/v3/pkg/wallpaper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// mockTransport allows mocking HTTP responses (Duplicated for availability)
type mockPexelsTransport struct {
	RoundTripFunc func(req *http.Request) (*http.Response, error)
}

func (m *mockPexelsTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return m.RoundTripFunc(req)
}

func TestProvider_ParseURL(t *testing.T) {
	provider := &Provider{}

	tests := []struct {
		name    string
		webURL  string
		want    string
		wantErr bool
	}{
		{
			name:   "Simple Search",
			webURL: "https://www.pexels.com/search/nature/",
			want:   "https://api.pexels.com/v1/search?query=nature",
		},
		{
			name:   "Search with Orientation Filter",
			webURL: "https://www.pexels.com/search/nature/?orientation=portrait",
			want:   "https://api.pexels.com/v1/search?orientation=portrait&query=nature",
		},
		{
			name:   "Search with Multiple Filters",
			webURL: "https://www.pexels.com/search/abstract/?orientation=landscape&color=red&size=large",
			// Query params order can vary, but url.Encode usually sorts by key.
			// color=red, orientation=landscape, query=abstract, size=large
			want: "https://api.pexels.com/v1/search?color=red&orientation=landscape&query=abstract&size=large",
		},
		{
			name:   "Collection URL",
			webURL: "https://www.pexels.com/collections/cool-wallpapers-123456/",
			want:   "https://api.pexels.com/v1/collections/123456",
		},
		{
			name:   "Collection URL with odd slug",
			webURL: "https://www.pexels.com/collections/my-super-collection-987654321/",
			want:   "https://api.pexels.com/v1/collections/987654321",
		},
		{
			name:    "Invalid Domain",
			webURL:  "https://www.google.com/search/nature",
			wantErr: true,
		},
		{
			name:    "Unsupported Pexels URL",
			webURL:  "https://www.pexels.com/license/",
			wantErr: true,
		},
		{
			name:   "Search with Encoded Characters",
			webURL: "https://www.pexels.com/search/wirehair%20dachshund/",
			want:   "https://api.pexels.com/v1/search?query=wirehair%20dachshund",
		},
		{
			name:   "Modern Query-Param Search with Advanced Filters and Min Dimensions",
			webURL: "https://www.pexels.com/search/?q=erotic%20sexy%20pretty%20women&date_from=last_year&min_height=1440&min_width=3440&people_age=adult&people_count=1",
			want:   "https://api.pexels.com/v1/search?date_from=last_year&people_age=adult&people_count=1&query=erotic+sexy+pretty+women&res=3440x1440&size=medium",
		},
		{
			name:   "Modern Query-Param Search Without Trailing Slash and Large Resolution",
			webURL: "https://www.pexels.com/search?date_from=last_month&q=alpine%20peaks&min_width=5120&min_height=2880",
			want:   "https://api.pexels.com/v1/search?date_from=last_month&query=alpine+peaks&res=5120x2880&size=large",
		},
		{
			name:   "Modern Query-Param Search With query Parameter and Normalized res",
			webURL: "https://pexels.com/search/?query=waterfall&resolution=1920x1080",
			want:   "https://api.pexels.com/v1/search?query=waterfall&res=1920x1080&size=small",
		},
		{
			name:   "Localized Search and Collection URLs",
			webURL: "https://www.pexels.com/de-de/search/?q=berge&orientation=landscape",
			want:   "https://api.pexels.com/v1/search?orientation=landscape&query=berge",
		},
		{
			name:   "Localized Collection URL With Query Params",
			webURL: "https://www.pexels.com/fr-fr/collections/nature-abc123/?type=photos",
			want:   "https://api.pexels.com/v1/collections/abc123",
		},
		{
			name:   "Direct Collection ID Without Slug",
			webURL: "https://www.pexels.com/collections/987654/",
			want:   "https://api.pexels.com/v1/collections/987654",
		},
		{
			name:   "API URL Idempotency",
			webURL: "https://api.pexels.com/v1/search?query=forest",
			want:   "https://api.pexels.com/v1/search?query=forest",
		},
		{
			name:    "Empty Search Landing Page Without Query",
			webURL:  "https://www.pexels.com/search/",
			wantErr: true,
		},
		{
			name:    "Empty q Query Parameter",
			webURL:  "https://www.pexels.com/search/?q=%20%20",
			wantErr: true,
		},
		{
			name:    "Nested Video Search Path Rejected",
			webURL:  "https://www.pexels.com/search/videos/nature/",
			wantErr: true,
		},
		{
			name:    "Non-HTTP Scheme Rejected",
			webURL:  "ftp://www.pexels.com/search/nature/",
			wantErr: true,
		},
		{
			name:    "Malformed URL Rejected",
			webURL:  "://bad-url",
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := provider.ParseURL(tt.webURL)
			if (err != nil) != tt.wantErr {
				t.Errorf("Provider.ParseURL() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if !tt.wantErr {
				// Parse resulting URL to compare query params robustly
				uGot, _ := url.Parse(got)
				uWant, _ := url.Parse(tt.want)

				if uGot.Scheme != uWant.Scheme || uGot.Host != uWant.Host || uGot.Path != uWant.Path {
					t.Errorf("Provider.ParseURL() = %v, want %v", got, tt.want)
				}

				qGot := uGot.Query()
				qWant := uWant.Query()

				if len(qGot) != len(qWant) {
					t.Errorf("Query params mismatch: got %v, want %v", qGot, qWant)
				}
				for k, v := range qWant {
					if qGot.Get(k) != v[0] {
						t.Errorf("Query param %s mismatch: got %s, want %s", k, qGot.Get(k), v[0])
					}
				}
			}
		})
	}
}

func TestProvider_FetchImages(t *testing.T) {
	// Mock Search Response
	mockSearchJSON := `{
		"page": 1,
		"per_page": 15,
		"photos": [
			{
				"id": 2014422,
				"width": 3024,
				"height": 3024,
				"url": "https://www.pexels.com/photo/brown-rocks-during-golden-hour-2014422/",
				"photographer": "Pok Rie",
				"src": {
					"original": "https://images.pexels.com/photos/2014422/pexels-photo-2014422.jpeg",
					"large2x": "https://images.pexels.com/photos/2014422/pexels-photo-2014422.jpeg?auto=compress&cs=tinysrgb&dpr=2&h=650&w=940"
				}
			}
		],
		"total_results": 8000
	}`

	// Mock Collection Response
	mockCollectionJSON := `{
		"id": "12345",
		"media": [
			{
				"type": "Photo",
				"id": 3573351,
				"width": 3024,
				"height": 4032,
				"url": "https://www.pexels.com/photo/trees-during-day-3573351/",
				"photographer": "Lukas Rodriguez",
				"src": {
					"original": "https://images.pexels.com/photos/3573351/pexels-photo-3573351.jpeg",
					"large2x": "https://images.pexels.com/photos/3573351/pexels-photo-3573351.jpeg"
				}
			}
		]
	}`

	tests := []struct {
		name         string
		apiURL       string
		mockResponse string
		mockStatus   int
		wantErr      bool
		wantCount    int
	}{
		{
			name:         "Success Search",
			apiURL:       "https://api.pexels.com/v1/search?query=nature",
			mockResponse: mockSearchJSON,
			mockStatus:   http.StatusOK,
			wantCount:    1,
		},
		{
			name:         "Success Collection",
			apiURL:       "https://api.pexels.com/v1/collections/12345",
			mockResponse: mockCollectionJSON,
			mockStatus:   http.StatusOK,
			wantCount:    1,
		},
		{
			name:         "API Error 500",
			apiURL:       "https://api.pexels.com/v1/search?query=fail",
			mockResponse: `{"error": "Server Error"}`,
			mockStatus:   http.StatusInternalServerError,
			wantErr:      true,
		},
		{
			name:         "Empty Response",
			apiURL:       "https://api.pexels.com/v1/search?query=empty",
			mockResponse: `{"photos": [], "total_results": 0}`,
			mockStatus:   http.StatusOK,
			wantCount:    0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				// Verify Auth Header
				assert.Equal(t, "test-api-key", r.Header.Get("Authorization"))

				// Verify Pagination
				query := r.URL.Query()
				assert.Equal(t, "1", query.Get("page"))
				assert.Equal(t, "30", query.Get("per_page"))

				w.WriteHeader(tt.mockStatus)
				_, _ = w.Write([]byte(tt.mockResponse))
			}))
			defer ts.Close()

			client := &http.Client{
				Transport: &mockPexelsTransport{
					RoundTripFunc: func(req *http.Request) (*http.Response, error) {
						u, _ := req.URL.Parse(ts.URL)
						req.URL.Scheme = u.Scheme
						req.URL.Host = u.Host
						return http.DefaultTransport.RoundTrip(req)
					},
				},
			}

			// Mock Config - pass nil as we are bypassing it via SetTokenForTesting.
			provider := NewProvider(nil, client)
			provider.SetTokenForTesting("test-api-key")

			images, err := provider.FetchImages(context.Background(), tt.apiURL, 1)

			if tt.wantErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
				assert.Equal(t, tt.wantCount, len(images))
			}
		})
	}
}

func TestProvider_FetchImages_NoAuth(t *testing.T) {
	client := &http.Client{}

	// Use wallpaper.Config
	cfg := &wallpaper.Config{}

	provider := NewProvider(cfg, client)

	_, err := provider.FetchImages(context.Background(), "https://api.pexels.com/v1/search", 1)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "missing")
}

func TestProvider_PopulatesDimensionsAndSafeWithResolution(t *testing.T) {
	p := &Provider{}
	photo := PexelsPhoto{
		ID:           42,
		Width:        3840,
		Height:       2160,
		URL:          "https://www.pexels.com/photo/42/",
		Photographer: "Jane",
		Src:          PexelsSrc{Original: "https://images.pexels.com/photos/42/orig.jpeg"},
	}
	mapped := p.mapPexelsImage(photo)
	assert.Equal(t, 3840, mapped.Width, "Pexels must populate Width for Gate 0 pre-download checks")
	assert.Equal(t, 2160, mapped.Height, "Pexels must populate Height for Gate 0 pre-download checks")

	// WithResolution must constrain /v1/search without overwriting explicit user res/size or mutating CDN/collection URLs
	assert.Equal(t,
		"https://api.pexels.com/v1/search?query=nature&res=3440x1440&size=medium",
		p.WithResolution("https://api.pexels.com/v1/search?query=nature", 3440, 1440),
	)
	assert.Equal(t,
		"https://api.pexels.com/v1/search?query=nature&res=3840x2160&size=large",
		p.WithResolution("https://api.pexels.com/v1/search?query=nature&res=3840x2160&size=large", 1600, 1440),
		"Must not downgrade explicit user resolution filter",
	)
	cdnURL := "https://images.pexels.com/photos/42/orig.jpeg?cs=srgb"
	assert.Equal(t, cdnURL, p.WithResolution(cdnURL, 3440, 1440), "Must never mutate CDN image download URLs")

	// Modern /search/?q=... web URL passed into WithResolution converts cleanly and respects explicit min_width/min_height
	modernFiltered := "https://www.pexels.com/search/?q=mountains&min_width=3440&min_height=1440&date_from=last_year"
	gotWithRes := p.WithResolution(modernFiltered, 1920, 1080)
	assert.Equal(t, "https://api.pexels.com/v1/search?date_from=last_year&query=mountains&res=3440x1440&size=medium", gotWithRes)

	modernNoRes := "https://www.pexels.com/de-de/search/?q=ocean"
	assert.Equal(t, "https://api.pexels.com/v1/search?query=ocean&res=1920x1080&size=small", p.WithResolution(modernNoRes, 1920, 1080))
	assert.False(t, isPexelsWebURL("://bad"))
}

func TestProvider_GetDisplayURL_PreservesModernFiltersAndRoundTrips(t *testing.T) {
	p := &Provider{}

	// 1. Plain search displays canonical /search/{query}/ link
	plain := p.getDisplayURL(schema.Query{URL: "https://api.pexels.com/v1/search?query=waterfall+landscape&size=medium"})
	require.NotNil(t, plain)
	assert.Equal(t, "https://www.pexels.com/search/waterfall%20landscape/", plain.String())

	// 2. Filtered search preserves filters + min_width/min_height as modern /search/?q=... URL and round-trips identically
	srcWeb := "https://www.pexels.com/search/?q=erotic%20sexy%20pretty%20women&date_from=last_year&min_height=1440&min_width=3440&people_age=adult&people_count=1"
	apiURL, err := p.ParseURL(srcWeb)
	require.NoError(t, err)

	disp := p.getDisplayURL(schema.Query{URL: apiURL})
	require.NotNil(t, disp)
	dispQ := disp.Query()
	assert.Equal(t, "erotic sexy pretty women", dispQ.Get("q"))
	assert.Equal(t, "last_year", dispQ.Get("date_from"))
	assert.Equal(t, "3440", dispQ.Get("min_width"))
	assert.Equal(t, "1440", dispQ.Get("min_height"))
	assert.Equal(t, "adult", dispQ.Get("people_age"))
	assert.Equal(t, "1", dispQ.Get("people_count"))

	roundTripAPI, err := p.ParseURL(disp.String())
	require.NoError(t, err)
	assert.Equal(t, apiURL, roundTripAPI)

	// 3. Collection and fallback display URLs
	colDisp := p.getDisplayURL(schema.Query{URL: "https://api.pexels.com/v1/collections/abc123"})
	require.NotNil(t, colDisp)
	assert.Equal(t, "https://www.pexels.com/collections/abc123/", colDisp.String())

	fallbackDisp := p.getDisplayURL(schema.Query{URL: "https://www.pexels.com/search/ocean/"})
	require.NotNil(t, fallbackDisp)
	assert.Equal(t, "https://www.pexels.com/search/ocean/", fallbackDisp.String())
}

type captureAddQuerySM struct {
	setting.SettingsManager
	capturedCfg schema.AddQueryConfig
	capturedURL string
}

func (m *captureAddQuerySM) ShowAddQueryDialog(cfg schema.AddQueryConfig, initialURL, _ string, _ func()) {
	m.capturedCfg = cfg
	m.capturedURL = initialURL
}

func (m *captureAddQuerySM) RefreshUI() {}

func (m *captureAddQuerySM) ResetSettings(_ ...setting.SettingReset) {}

func (m *captureAddQuerySM) OpenURL(_ string) {}

type memPrefs struct {
	wallpaper.Preferences
	s map[string]string
}

func (m *memPrefs) String(k string) string { return m.s[k] }
func (m *memPrefs) StringWithFallback(k, fb string) string {
	if v, ok := m.s[k]; ok {
		return v
	}
	return fb
}
func (m *memPrefs) SetString(k, v string)                          { m.s[k] = v }
func (m *memPrefs) BoolWithFallback(_ string, fb bool) bool        { return fb }
func (m *memPrefs) IntWithFallback(_ string, fb int) int           { return fb }
func (m *memPrefs) FloatWithFallback(_ string, fb float64) float64 { return fb }
func (m *memPrefs) RemoveValue(k string)                           { delete(m.s, k) }

func TestProvider_EndToEndQueryPanelAddAndWebURLFetch(t *testing.T) {
	cfg := &wallpaper.Config{Preferences: &memPrefs{s: make(map[string]string)}}
	p := NewProvider(cfg, &http.Client{})
	p.SetTokenForTesting("test-api-key")

	// Metadata & utility coverage
	assert.NotEmpty(t, p.Name())
	assert.Equal(t, "Pexels", p.Title())
	assert.NotNil(t, p.GetProviderIcon())
	assert.Equal(t, provider.TypeCommunity, p.Type())
	assert.Equal(t, "https://www.pexels.com", p.HomeURL())
	assert.Equal(t, provider.AttributionBy, p.GetAttributionType())
	assert.True(t, p.SupportsUserQueries())

	enriched, err := p.EnrichImage(context.Background(), provider.Image{ID: "1"})
	require.NoError(t, err)
	assert.Equal(t, "1", enriched.ID)

	norm := p.NormalizeURL("https://www.pexels.com/search/?q=mountains&min_width=3440&min_height=1440")
	assert.Contains(t, norm, "res=3440x1440")
	assert.Equal(t, "https://api.pexels.com/v1/search?query=sea", p.NormalizeURL("https://api.pexels.com/v1/search?query=sea"))
	assert.Equal(t, "://bad", p.NormalizeURL("://bad"))

	// End-to-end Browser Extension -> CreateQueryPanel(pendingUrl) -> URLValidator -> AddHandler -> QueryListItem
	extURL := "https://www.pexels.com/search/?q=erotic%20sexy%20pretty%20women&date_from=last_year&min_height=1440&min_width=3440&people_age=adult&people_count=1"
	sm := &captureAddQuerySM{}
	panel := p.CreateQueryPanel(sm, extURL)
	require.NotNil(t, panel)
	assert.Equal(t, extURL, sm.capturedURL)
	assert.True(t, regexp.MustCompile(sm.capturedCfg.URLValidator).MatchString(extURL))

	qID, err := sm.capturedCfg.AddHandler("Filtered Search", extURL, true)
	require.NoError(t, err)
	assert.NotEmpty(t, qID)

	_, err = sm.capturedCfg.AddHandler("Invalid", "https://www.pexels.com/license", true)
	assert.Error(t, err)

	var qList schema.QueryListItem
	for _, item := range panel.Sections[0].Items {
		if ql, ok := item.(schema.QueryListItem); ok {
			qList = ql
		}
	}
	queries := qList.GetQueries()
	require.Len(t, queries, 1)
	disp := qList.GetDisplayURL(queries[0])
	require.NotNil(t, disp)
	assert.Equal(t, "erotic sexy pretty women", disp.Query().Get("q"))
	assert.Equal(t, "last_year", disp.Query().Get("date_from"))

	// FetchImages on-the-fly modern web URL conversion + >500-char error truncation + malformed URL
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/search" {
			assert.Equal(t, "erotic sexy pretty women", r.URL.Query().Get("query"))
			assert.Empty(t, r.URL.Query().Get("q"))
			assert.Equal(t, "last_year", r.URL.Query().Get("date_from"))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"photos":[{"id":7,"width":3840,"height":2160,"url":"https://www.pexels.com/photo/7/","photographer":"Alex","src":{"original":"https://images.pexels.com/photos/7/o.jpg"}}],"total_results":1}`))
			return
		}
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte(strings.Repeat("X", 600)))
	}))
	defer ts.Close()

	pHTTP := NewProvider(cfg, &http.Client{
		Transport: &mockPexelsTransport{
			RoundTripFunc: func(req *http.Request) (*http.Response, error) {
				u, _ := url.Parse(ts.URL)
				req.URL.Scheme = u.Scheme
				req.URL.Host = u.Host
				return http.DefaultTransport.RoundTrip(req)
			},
		},
	})
	pHTTP.SetTokenForTesting("test-api-key")

	imgs, err := pHTTP.FetchImages(context.Background(), extURL, 1)
	require.NoError(t, err)
	require.Len(t, imgs, 1)

	// Unconvertible Pexels web URL hits warning branch and 502 >500-char error body truncation
	_, err = pHTTP.FetchImages(context.Background(), "https://www.pexels.com/license", 1)
	assert.Error(t, err)

	// Malformed URL rejected cleanly
	_, err = pHTTP.FetchImages(context.Background(), "://bad-url", 1)
	assert.Error(t, err)

	// Settings panel SecretItem ApplyFunc & OnClear callbacks
	settingsPanel := p.CreateSettingsPanel(sm)
	require.NotNil(t, settingsPanel)
	for _, item := range settingsPanel.Sections[0].Items {
		if sec, ok := item.(schema.SecretItem); ok {
			sec.ApplyFunc("px-saved-key")
			assert.Equal(t, "px-saved-key", cfg.GetPexelsAPIKey())
			sec.OnClear()
			assert.Equal(t, "", cfg.GetPexelsAPIKey())
		}
	}
}

func TestProvider_MapPexelsImage_AltTitleAndArtist(t *testing.T) {
	p := &Provider{}
	mapped := p.mapPexelsImage(PexelsPhoto{
		ID:           6102553,
		Width:        3000,
		Height:       4000,
		URL:          "https://www.pexels.com/photo/decorated-christmas-tree-6102553/",
		Photographer: "  Laura James  ",
		Alt:          "  <b>Decorated</b> Christmas tree &amp; candles  ",
		Src:          PexelsSrc{Large2x: "https://images.pexels.com/photos/6102553/large2x.jpeg"},
	})
	assert.Equal(t, "Decorated Christmas tree & candles", mapped.Title)
	assert.Equal(t, "Laura James", mapped.Artist)
	assert.Equal(t, "  Laura James  ", mapped.Attribution)
	assert.Equal(t, "https://images.pexels.com/photos/6102553/large2x.jpeg", mapped.Path)
}

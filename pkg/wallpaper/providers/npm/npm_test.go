package npm

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"

	"github.com/dixieflatline76/Spice/v3/pkg/curation"
	"github.com/dixieflatline76/Spice/v3/pkg/provider"
)

func init() {
	// Register npm.json for isolated package unit tests while the provider is marked .disabled in cmd/spice.
	curation.ProviderIDToFilename[ProviderName] = "npm.json"
}

func TestNPMProvider_fetchImageByCID(t *testing.T) {
	if os.Getenv("SPICE_LIVE_TESTS") == "" {
		t.Skip("Skipping live network test in CI. Run with SPICE_LIVE_TESTS=1 to execute.")
	}

	p := NewProvider(nil, http.DefaultClient)

	// CID 2383 is the Octagonal inkstick
	img, err := p.fetchImageByCID(context.Background(), 2383)
	if err != nil {
		t.Fatalf("fetchImageByCID failed: %v", err)
	}

	if img == nil {
		t.Fatal("expected image, got nil")
	}

	expectedURL := "https://iiifod.npm.gov.tw/iiif/2/K1F%2FK1F000001N000000000PAB/full/max/0/default.jpg"

	if img.Path != expectedURL {
		t.Errorf("expected URL %q, got %q", expectedURL, img.Path)
	}

	if img.Attribution == "" {
		t.Error("expected non-empty attribution")
	}

	if img.ViewURL != "https://digitalarchive.npm.gov.tw/Collection/Detail?id=2383&dep=U" {
		t.Errorf("unexpected view URL: %s", img.ViewURL)
	}
}

func TestSelectBestCanvasID(t *testing.T) {
	// Helper function to build a mock manifest
	buildManifest := func(canvases ...struct{ w, h, id string }) *iiifManifest {
		m := &iiifManifest{}
		m.Sequences = make([]struct {
			Canvases []struct {
				Width  string `json:"width"`
				Height string `json:"height"`
				Images []struct {
					Resource struct {
						Service struct {
							ID string `json:"@id"`
						} `json:"service"`
					} `json:"resource"`
				} `json:"images"`
			} `json:"canvases"`
		}, 1)

		for _, c := range canvases {
			canvas := struct {
				Width  string `json:"width"`
				Height string `json:"height"`
				Images []struct {
					Resource struct {
						Service struct {
							ID string `json:"@id"`
						} `json:"service"`
					} `json:"resource"`
				} `json:"images"`
			}{
				Width:  c.w,
				Height: c.h,
			}
			canvas.Images = make([]struct {
				Resource struct {
					Service struct {
						ID string `json:"@id"`
					} `json:"service"`
				} `json:"resource"`
			}, 1)
			canvas.Images[0].Resource.Service.ID = c.id
			m.Sequences[0].Canvases = append(m.Sequences[0].Canvases, canvas)
		}
		return m
	}

	tests := []struct {
		name     string
		manifest *iiifManifest
		expected string
	}{
		{
			name: "Single canvas",
			manifest: buildManifest(
				struct{ w, h, id string }{"1000", "1000", "ID_0"},
			),
			expected: "ID_0",
		},
		{
			name: "Two canvases, first is tag",
			manifest: buildManifest(
				struct{ w, h, id string }{"500", "500", "TAG_ID"},
				struct{ w, h, id string }{"1500", "1500", "HERO_ID"},
			),
			expected: "HERO_ID",
		},
		{
			name: "Index 1 is low-res, Index 2 is hero",
			manifest: buildManifest(
				struct{ w, h, id string }{"500", "500", "TAG_ID"},
				struct{ w, h, id string }{"200", "200", "LOW_RES"},
				struct{ w, h, id string }{"1000", "1000", "HERO_ID"},
			),
			expected: "HERO_ID",
		},
		{
			name: "Index 1 is hero, Index 3 is macro seal (higher res)",
			manifest: buildManifest(
				struct{ w, h, id string }{"500", "500", "TAG_ID"},
				struct{ w, h, id string }{"1000", "1000", "HERO_ID"},
				struct{ w, h, id string }{"1000", "1000", "ALT_HERO"},
				struct{ w, h, id string }{"2000", "2000", "MACRO_BASE"}, // Much higher res, but we should stop at HERO_ID
			),
			expected: "HERO_ID",
		},
		{
			name: "All canvases under 800k, pick the highest scanned (from idx 1)",
			manifest: buildManifest(
				struct{ w, h, id string }{"500", "500", "TAG_ID"},
				struct{ w, h, id string }{"200", "200", "TINY"},
				struct{ w, h, id string }{"700", "700", "BEST_SUB_800K"},
				struct{ w, h, id string }{"300", "300", "SMALL"},
			),
			expected: "BEST_SUB_800K",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := selectBestCanvasID(tt.manifest)
			if got != tt.expected {
				t.Errorf("selectBestCanvasID() = %v, want %v", got, tt.expected)
			}
		})
	}
}

func TestNPMProvider_ParseURL_RejectsArbitraryURLs(t *testing.T) {
	p := NewProvider(nil, http.DefaultClient)
	if _, err := p.ParseURL("https://wallhaven.cc/search?q=cyberpunk"); err == nil {
		t.Fatal("expected ParseURL to return error for non-query curated museum provider")
	}
}

type npmRoundTripFunc func(*http.Request) (*http.Response, error)

func (f npmRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestNPMProvider_FetchImages_AbortsEarlyAndReturnsErrorOnConsecutive403(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") == "SpiceWallpaper/2.0" {
			t.Errorf("unexpected legacy User-Agent SpiceWallpaper/2.0 sent to NPM")
		}
		hits.Add(1)
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()

	client := &http.Client{
		Transport: npmRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			u, _ := req.URL.Parse(srv.URL + req.URL.RequestURI())
			req.URL = u
			return http.DefaultTransport.RoundTrip(req)
		}),
	}
	p := NewProvider(nil, client)

	imgs, err := p.FetchImages(context.Background(), "npm_masterpieces", 1)
	if err == nil {
		t.Fatal("expected non-nil error when upstream NPM returns consecutive 403 Forbidden responses")
	}
	if len(imgs) != 0 {
		t.Fatalf("expected 0 images, got %d", len(imgs))
	}
	if got := hits.Load(); got != 3 {
		t.Fatalf("expected early abort after 3 consecutive 403s, got %d requests", got)
	}
	var batchErr *provider.UpstreamBatchError
	if !errors.As(err, &batchErr) || batchErr.Count != 3 {
		t.Fatalf("expected UpstreamBatchError{Count: 3}, got %T (%v)", err, err)
	}
}

func TestNPMProvider_FetchImages_SuccessCacheAndEdgeCases(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.URL.Query().Get("cid") == "999991" {
			_, _ = w.Write([]byte(`{invalid`))
			return
		}
		if r.URL.Query().Get("cid") == "999992" {
			_, _ = w.Write([]byte(`{"sequences":[]}`))
			return
		}
		if r.URL.Query().Get("cid") == "999993" {
			_, _ = w.Write([]byte(`{"sequences":[{"canvases":[{"width":"1000","height":"1000","images":[{"resource":{"service":{"@id":""}}}]}]}]}`))
			return
		}
		_, _ = w.Write([]byte(`{
			"metadata": [
				{"label": "Chinese Title", "value": "谿山行旅"},
				{"label": "English Title", "value": "Travelers Among Mountains and Streams"},
				{"label": "Author", "value": "Fan Kuan"},
				{"label": "Dynasty", "value": "Northern Song"}
			],
			"sequences": [{
				"canvases": [{
					"width": "2000",
					"height": "3000",
					"images": [{
						"resource": {
							"service": {"@id": "https://iiifod.npm.gov.tw/iiif/2/TEST"}
						}
					}]
				}]
			}]
		}`))
	}))
	defer srv.Close()

	p := NewProvider(nil, srv.Client())
	p.apiEndpointFmt = srv.URL + "/Integrate/GetJson?cid=%d&dept=U"

	imgs, err := p.FetchImages(context.Background(), "npm_masterpieces", 1)
	if err != nil || len(imgs) == 0 {
		t.Fatalf("expected curated NPM images, got len=%d err=%v", len(imgs), err)
	}
	if imgs[0].Title != "Travelers Among Mountains and Streams" || imgs[0].Artist != "Fan Kuan" || imgs[0].Year != "Northern Song" {
		t.Fatalf("unexpected metadata: %+v", imgs[0])
	}

	// Second call for page 1 hits poolCache without extra network requests
	before := hits.Load()
	imgsCached, err := p.FetchImages(context.Background(), "npm_masterpieces", 1)
	if err != nil || len(imgsCached) != len(imgs) || hits.Load() != before {
		t.Fatalf("expected poolCache hit, hits %d -> %d", before, hits.Load())
	}

	// Out-of-range page & unknown query fallback
	emptyPage, err := p.FetchImages(context.Background(), "unknown_npm_key", 9999)
	if err != nil || emptyPage != nil {
		t.Fatalf("expected nil, nil for out-of-range page, got %v, %v", emptyPage, err)
	}

	// Canceled context
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	pFresh := NewProvider(nil, srv.Client())
	pFresh.apiEndpointFmt = p.apiEndpointFmt
	if _, err := pFresh.FetchImages(canceledCtx, "npm_masterpieces", 1); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	for _, badCID := range []int{999991, 999992, 999993} {
		if _, err := pFresh.fetchImageByCID(context.Background(), badCID); err == nil {
			t.Fatalf("expected error for malformed CID %d", badCID)
		}
	}
}

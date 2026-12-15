package wallpaper_test

import (
	"bytes"
	"context"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/dixieflatline76/Spice/v3/pkg/wallpaper"
	"github.com/dixieflatline76/Spice/v3/pkg/wallpaper/providers/artic"
	"github.com/dixieflatline76/Spice/v3/pkg/wallpaper/providers/cleveland"
	"github.com/dixieflatline76/Spice/v3/pkg/wallpaper/providers/getty"
	"github.com/dixieflatline76/Spice/v3/pkg/wallpaper/providers/metmuseum"
	"github.com/dixieflatline76/Spice/v3/pkg/wallpaper/providers/rijksmuseum"
	"github.com/dixieflatline76/Spice/v3/pkg/wallpaper/providers/smk"
	"github.com/dixieflatline76/Spice/v3/pkg/wallpaper/providers/wallhaven"
	"github.com/dixieflatline76/Spice/v3/pkg/wallpaper/providers/wikimedia"
	"github.com/stretchr/testify/require"
)

func newProductionCanaryClient() *http.Client {
	baseTransport := &http.Transport{
		DialContext: (&net.Dialer{
			Timeout:   wallpaper.HTTPClientDialerTimeout,
			KeepAlive: wallpaper.HTTPClientKeepAlive,
		}).DialContext,
		ResponseHeaderTimeout: wallpaper.HTTPClientResponseHeaderTimeout,
		TLSHandshakeTimeout:   wallpaper.HTTPClientTLSHandshakeTimeout,
	}

	return &http.Client{
		Timeout: wallpaper.HTTPClientRequestTimeout,
		Transport: &wallpaper.UserAgentTransport{
			RoundTripper: baseTransport,
			UserAgent:    "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36",
		},
	}
}

func downloadAndProbeCanaryMaster(ctx context.Context, fallbackClient *http.Client, p provider.ImageProvider, img provider.Image) (int, int, int, error) {
	client := fallbackClient
	if cp, ok := p.(provider.CustomClientProvider); ok {
		client = cp.GetClient()
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, img.Path, nil)
	if err != nil {
		return 0, 0, 0, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36")
	if hp, ok := p.(provider.HeaderProvider); ok {
		for k, v := range hp.GetDownloadHeaders() {
			req.Header.Set(k, v)
		}
	}

	resp, err := client.Do(req)
	if err != nil {
		return 0, 0, 0, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return 0, 0, 0, &canaryHTTPStatusError{providerID: p.ID(), status: resp.StatusCode}
	}

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, 0, 0, err
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return 0, 0, len(raw), err
	}
	return cfg.Width, cfg.Height, len(raw), nil
}

type canaryHTTPStatusError struct {
	providerID string
	status     int
}

func (e *canaryHTTPStatusError) Error() string {
	return http.StatusText(e.status)
}

// TestLiveProvidersCanary exercises Spice's real UserAgentTransport, catalog FetchImages,
// and full master image download + header decode across every public zero-credential provider.
// Run manually before releases via:
//
//	SPICE_LIVE_TESTS=1 go test -v -run TestLiveProvidersCanary ./pkg/wallpaper
func TestLiveProvidersCanary(t *testing.T) {
	if os.Getenv("SPICE_LIVE_TESTS") == "" {
		t.Skip("Skipping live network test in CI. Run with SPICE_LIVE_TESTS=1 to execute.")
	}

	client := newProductionCanaryClient()

	type canaryCase struct {
		name              string
		prov              provider.ImageProvider
		query             string
		tolerateEdgeBlock bool // True for regional/external museum servers that may trip ProviderCooldownTracker
	}

	cases := []canaryCase{
		{
			name:  "Wikimedia",
			prov:  wikimedia.NewProvider(nil, client),
			query: "page:Commons:Featured_pictures/Astronomy",
		},
		{
			name:  "MetMuseum",
			prov:  metmuseum.NewProvider(nil, client),
			query: "metmuseum_best_of",
		},
		{
			name:  "ArtInstituteChicago",
			prov:  artic.NewProvider(nil, client),
			query: "artic_highlights",
		},
		{
			name:  "Rijksmuseum",
			prov:  rijksmuseum.NewProvider(nil, client),
			query: "rijks_masterpieces",
		},
		{
			name:  "ClevelandMuseum",
			prov:  cleveland.NewProvider(nil, client),
			query: "cma_masterpieces",
		},
		{
			name:  "Getty",
			prov:  getty.NewProvider(nil, client),
			query: "getty_masterpieces",
		},
		{
			name:  "Wallhaven",
			prov:  wallhaven.NewProvider(nil, client),
			query: "https://wallhaven.cc/api/v1/search?categories=100&purity=100&sorting=toplist&topRange=1M",
		},
		{
			name:              "StatensMuseumForKunst",
			prov:              smk.NewProvider(nil, client),
			query:             "smk_highlights",
			tolerateEdgeBlock: true,
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			fetchCtx, fetchCancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer fetchCancel()

			tracker := wallpaper.NewProviderCooldownTracker()
			tuning := wallpaper.DefaultTuningConfig()

			imgs, err := tc.prov.FetchImages(fetchCtx, tc.query, 1)
			if err != nil {
				if tc.tolerateEdgeBlock {
					tripped, cd := tracker.RecordFailureError(tc.prov.ID(), fetchCtx, err, tuning)
					require.True(t, tripped, "%s catalog error (%v) must trip ProviderCooldownTracker on 1st cycle", tc.name, err)
					t.Logf("[UPSTREAM_DEGRADED] %s catalog blocked/down (%v) -> cooldown tripped cleanly (%v)", tc.name, err, cd)
					return
				}
				require.NoError(t, err, "%s FetchImages failed", tc.name)
			}
			require.NotEmpty(t, imgs, "%s returned 0 images", tc.name)

			// Pick a high-res / wavelet-capped candidate for Getty to specifically guard against >6000px Varnish EOF,
			// and avoid 300MB+ gigapixel astronomy panoramas on Wikimedia so the canary completes quickly.
			sample := imgs[0]
			if tc.name == "Getty" {
				for _, cand := range imgs {
					if cand.Width >= 3000 || cand.Height >= 3000 {
						sample = cand
						break
					}
				}
			} else if tc.name == "ArtInstituteChicago" {
				for _, cand := range imgs {
					if cand.Width > 3440 {
						sample = cand
						break
					}
				}
			} else if tc.name == "Wikimedia" {
				for _, cand := range imgs {
					if cand.Width > 0 && cand.Width <= 8000 && cand.Height > 0 && cand.Height <= 8000 {
						sample = cand
						break
					}
				}
			}

			dlCtx, dlCancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer dlCancel()

			w, h, nBytes, dlErr := downloadAndProbeCanaryMaster(dlCtx, client, tc.prov, sample)
			if dlErr != nil && tc.tolerateEdgeBlock {
				for i := 0; i < 3; i++ {
					tracker.RecordFailureError(tc.prov.ID(), dlCtx, dlErr, tuning)
				}
				require.True(t, tracker.IsOpen(tc.prov.ID()), "%s download outage (%v) must trip ProviderCooldownTracker", tc.name, dlErr)
				t.Logf("[UPSTREAM_DEGRADED] %s master server down (%v) -> cooldown tripped cleanly", tc.name, dlErr)
				return
			}
			require.NoError(t, dlErr, "%s master download failed for %s (%s)", tc.name, sample.ID, sample.Path)
			require.Greater(t, w, 0)
			require.Greater(t, h, 0)
			t.Logf("[OK] %s: fetched %d catalog items; downloaded %s (%dx%d, %.2f MB)", tc.name, len(imgs), sample.ID, w, h, float64(nBytes)/(1024*1024))
		})
	}
}

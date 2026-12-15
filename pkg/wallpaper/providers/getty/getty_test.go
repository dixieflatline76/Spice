package getty

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func preloadTestLinkedArtContext(p *Provider) {
	ctxDoc := map[string]interface{}{
		"@context": map[string]interface{}{
			"crm":               "http://www.cidoc-crm.org/cidoc-crm/",
			"rdfs":              "http://www.w3.org/2000/01/rdf-schema#",
			"dc":                "http://purl.org/dc/elements/1.1/",
			"id":                "@id",
			"type":              "@type",
			"HumanMadeObject":   "crm:E22_Human-Made_Object",
			"Production":        "crm:E12_Production",
			"Person":            "crm:E21_Person",
			"TimeSpan":          "crm:E52_Time-Span",
			"VisualItem":        "crm:E36_Visual_Item",
			"InformationObject": "crm:E73_Information_Object",
			"_label":            "rdfs:label",
			"produced_by":       "crm:P108i_was_produced_by",
			"carried_out_by": map[string]interface{}{
				"@id":        "crm:P14_carried_out_by",
				"@container": "@set",
			},
			"timespan": "crm:P4_has_time-span",
			"representation": map[string]interface{}{
				"@id":        "crm:P138i_has_representation",
				"@container": "@set",
			},
			"subject_of": map[string]interface{}{
				"@id":        "crm:P129i_is_subject_of",
				"@container": "@set",
			},
			"format": "dc:format",
		},
	}
	p.docLoader.AddDocument("https://linked.art/ns/v1/linked-art.json", ctxDoc)
}

func sampleGettyJSONLD(iiifBase, uuid, title, artist, year, viewURL string) map[string]interface{} {
	doc := map[string]interface{}{
		"@context": "https://linked.art/ns/v1/linked-art.json",
		"id":       "https://data.getty.edu/museum/collection/object/" + uuid,
		"type":     "HumanMadeObject",
		"_label":   title,
		"produced_by": map[string]interface{}{
			"type": "Production",
			"carried_out_by": []interface{}{
				map[string]interface{}{
					"id":     "https://data.getty.edu/museum/collection/person/1",
					"type":   "Person",
					"_label": artist,
				},
			},
			"timespan": map[string]interface{}{
				"type":   "TimeSpan",
				"_label": year,
			},
		},
		"representation": []interface{}{
			map[string]interface{}{
				"id":   iiifBase + "/full/full/0/default.jpg",
				"type": "VisualItem",
			},
		},
	}
	if viewURL != "" {
		doc["subject_of"] = []interface{}{
			map[string]interface{}{
				"id":     viewURL,
				"type":   "InformationObject",
				"format": "text/html",
			},
		}
	}
	return doc
}

func TestGettyProvider_MetadataAndHelpers(t *testing.T) {
	p := NewProvider(nil, nil)
	assert.Equal(t, ProviderName, p.ID())
	assert.Equal(t, "https://www.getty.edu/art/collection/", p.HomeURL())
	assert.NotEmpty(t, p.Name())
	assert.Equal(t, "The Getty", p.Title())
	assert.NotNil(t, p.GetProviderIcon())
	assert.Equal(t, provider.TypeMuseum, p.Type())
	assert.Equal(t, provider.AttributionBy, p.GetAttributionType())
	assert.False(t, p.SupportsUserQueries())
	assert.Equal(t, 200*time.Millisecond, p.GetAPIPacing())
	assert.Equal(t, 500*time.Millisecond, p.GetProcessPacing())

	_, err := p.ParseURL("https://www.getty.edu/art/collection/object/123")
	assert.Error(t, err)

	enriched, err := p.EnrichImage(context.Background(), provider.Image{ID: "x"})
	assert.NoError(t, err)
	assert.Equal(t, "x", enriched.ID)

	p.apiEndpointFmt = ""
	assert.Equal(t, apiEndpoint, p.endpointFormat())

	// Pure IIIF dimension & URL helpers
	base, ok := extractIIIFServiceBase("https://media.getty.edu/iiif/image/abc/full/full/0/default.jpg")
	assert.True(t, ok)
	assert.Equal(t, "https://media.getty.edu/iiif/image/abc", base)
	_, ok = extractIIIFServiceBase("https://example.com/no-iiif.jpg")
	assert.False(t, ok)

	// Landscape > 6000 with advertised JP2 wavelet pyramid sizes -> selects largest tier <= 6000
	pyrSizes := []iiifSize{
		{Width: 1798, Height: 938},
		{Width: 3597, Height: 1876},
		{Width: 7194, Height: 3752},
	}
	urlLargeL, wL, hL := buildGettyMasterIIIF("https://media.getty.edu/iiif/image/seg", 14389, 7505, pyrSizes)
	assert.Equal(t, "https://media.getty.edu/iiif/image/seg/full/3597,1876/0/default.jpg", urlLargeL)
	assert.Equal(t, 3597, wL)
	assert.Equal(t, 1876, hL)

	// Portrait > 6000 without advertised pyramid sizes -> falls back to confined !6000,6000
	urlLargeP, wP, hP := buildGettyMasterIIIF("https://media.getty.edu/iiif/image/port", 6771, 9384, nil)
	assert.Equal(t, "https://media.getty.edu/iiif/image/port/full/!6000,6000/0/default.jpg", urlLargeP)
	assert.Equal(t, 4329, wP)
	assert.Equal(t, 6000, hP)

	// <= 6000 on both axes -> native /full/max/0/default.jpg (zero IIIF 3.0 HTTP 400, zero upscaling)
	urlSmall, wS, hS := buildGettyMasterIIIF("https://media.getty.edu/iiif/image/small", 3942, 3517, nil)
	assert.Equal(t, "https://media.getty.edu/iiif/image/small/full/max/0/default.jpg", urlSmall)
	assert.Equal(t, 3942, wS)
	assert.Equal(t, 3517, hS)

	// Edge cases for confinedDimensions & thumbnailIIIFURL
	cw, ch := confinedDimensions(0, 0, 4500)
	assert.Equal(t, 0, cw)
	assert.Equal(t, 0, ch)
	cw, ch = confinedDimensions(100000, 1, 10)
	assert.Equal(t, 10, cw)
	assert.Equal(t, 1, ch)
	cw, ch = confinedDimensions(1, 100000, 10)
	assert.Equal(t, 1, cw)
	assert.Equal(t, 10, ch)

	assert.Equal(t, "https://media.getty.edu/iiif/image/seg/full/800,/0/default.jpg", thumbnailIIIFURL(urlLargeL))
	assert.Equal(t, "https://media.getty.edu/iiif/image/small/full/800,/0/default.jpg", thumbnailIIIFURL(urlSmall))
	assert.Equal(t, "https://example.com/raw.jpg", thumbnailIIIFURL("https://example.com/raw.jpg"))
}

func TestGettyProvider_FetchObjectByUUID_MasterCapFallbackAndCache(t *testing.T) {
	var objectHits atomic.Int32
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Verify stale SpiceWallpaper/2.0 User-Agent is no longer forced by provider
		assert.NotEqual(t, "SpiceWallpaper/2.0", r.Header.Get("User-Agent"))

		switch {
		case strings.HasPrefix(r.URL.Path, "/object/oversized"):
			objectHits.Add(1)
			doc := sampleGettyJSONLD(srv.URL+"/iiif/oversized", "oversized", "Spring in the Alps", "Giovanni Segantini", "1897", "https://www.getty.edu/art/collection/object/oversized")
			_ = json.NewEncoder(w).Encode(doc)
		case r.URL.Path == "/iiif/oversized/info.json":
			_, _ = w.Write([]byte(`{"width":14389,"height":7505,"sizes":[{"width":3597,"height":1876},{"width":7194,"height":3752}]}`))

		case strings.HasPrefix(r.URL.Path, "/object/normalsize"):
			doc := sampleGettyJSONLD(srv.URL+"/iiif/normalsize", "normalsize", "Still Life", "Jan Brueghel", "1615", "")
			_ = json.NewEncoder(w).Encode(doc)
		case r.URL.Path == "/iiif/normalsize/info.json":
			_, _ = w.Write([]byte(`{"width":3942,"height":3517}`))

		case strings.HasPrefix(r.URL.Path, "/object/infofail"):
			doc := sampleGettyJSONLD(srv.URL+"/iiif/infofail", "infofail", "Fallback Painting", "Master", "1700", "")
			_ = json.NewEncoder(w).Encode(doc)
		case r.URL.Path == "/iiif/infofail/info.json":
			w.WriteHeader(http.StatusBadGateway)

		case strings.HasPrefix(r.URL.Path, "/object/noniiif"):
			doc := map[string]interface{}{
				"@context": "https://linked.art/ns/v1/linked-art.json",
				"id":       "https://data.getty.edu/museum/collection/object/noniiif",
				"type":     "HumanMadeObject",
				"_label":   "Direct Asset",
				"representation": []interface{}{
					map[string]interface{}{"id": srv.URL + "/static/direct.jpg"},
				},
			}
			_ = json.NewEncoder(w).Encode(doc)

		case strings.HasPrefix(r.URL.Path, "/object/norep"):
			doc := map[string]interface{}{
				"@context": "https://linked.art/ns/v1/linked-art.json",
				"id":       "https://data.getty.edu/museum/collection/object/norep",
				"type":     "HumanMadeObject",
				"_label":   "Missing Image",
			}
			_ = json.NewEncoder(w).Encode(doc)

		default:
			w.WriteHeader(http.StatusForbidden)
		}
	}))
	defer srv.Close()

	p := NewProvider(nil, srv.Client())
	p.apiEndpointFmt = srv.URL + "/object/%s"
	preloadTestLinkedArtContext(p)

	// 1. Oversized (> 6000px) uses highest advertised JP2 wavelet pyramid tier <= 6000px and caches result
	img, err := p.fetchObjectByUUID(context.Background(), "oversized")
	require.NoError(t, err)
	assert.Equal(t, srv.URL+"/iiif/oversized/full/3597,1876/0/default.jpg", img.Path)
	assert.Equal(t, 3597, img.Width)
	assert.Equal(t, 1876, img.Height)
	assert.Equal(t, "Giovanni Segantini - Spring in the Alps", img.Attribution)
	assert.Equal(t, "1897", img.Year)
	assert.Equal(t, "https://www.getty.edu/art/collection/object/oversized", img.ViewURL)

	// Second call hits poolCache without an extra HTTP round-trip
	imgCached, err := p.fetchObjectByUUID(context.Background(), "oversized")
	require.NoError(t, err)
	assert.Equal(t, img.Path, imgCached.Path)
	assert.Equal(t, int32(1), objectHits.Load())

	// 2. Normal size (<= 4500px) keeps /full/max/0/default.jpg and populates default ViewURL
	imgSmall, err := p.fetchObjectByUUID(context.Background(), "normalsize")
	require.NoError(t, err)
	assert.Equal(t, srv.URL+"/iiif/normalsize/full/max/0/default.jpg", imgSmall.Path)
	assert.Equal(t, 3942, imgSmall.Width)
	assert.Equal(t, 3517, imgSmall.Height)
	assert.Equal(t, "https://www.getty.edu/art/collection/object/normalsize", imgSmall.ViewURL)

	// 3. info.json failure gracefully falls back to /full/max/0/default.jpg with 0x0 dims
	imgFallback, err := p.fetchObjectByUUID(context.Background(), "infofail")
	require.NoError(t, err)
	assert.Equal(t, srv.URL+"/iiif/infofail/full/max/0/default.jpg", imgFallback.Path)
	assert.Equal(t, 0, imgFallback.Width)
	assert.Equal(t, 0, imgFallback.Height)

	// 4. Non-IIIF direct URL passes through unchanged
	imgDirect, err := p.fetchObjectByUUID(context.Background(), "noniiif")
	require.NoError(t, err)
	assert.Equal(t, srv.URL+"/static/direct.jpg", imgDirect.Path)

	// 5. Missing representation & HTTP 403 error paths
	_, err = p.fetchObjectByUUID(context.Background(), "norep")
	assert.Error(t, err)

	_, err = p.fetchObjectByUUID(context.Background(), "forbidden")
	assert.ErrorContains(t, err, "403")

	// 6. FetchThumbnails produces /full/800,/0/default.jpg even for wavelet pyramid masters
	thumbs, err := p.FetchThumbnails(context.Background(), []string{"oversized", "forbidden"})
	require.NoError(t, err)
	require.Len(t, thumbs, 1)
	assert.Equal(t, srv.URL+"/iiif/oversized/full/800,/0/default.jpg", thumbs[0].URL)
	assert.Equal(t, srv.URL+"/iiif/oversized/full/3597,1876/0/default.jpg", thumbs[0].FallbackURL)
}

func TestGettyProvider_FetchImages_ConsecutiveErrorsAbortAndReturnBatchError(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	p := NewProvider(nil, srv.Client())
	p.apiEndpointFmt = srv.URL + "/object/%s"
	preloadTestLinkedArtContext(p)

	// Unknown query returns nil, nil
	imgs, err := p.FetchImages(context.Background(), "nonexistent_collection", 1)
	assert.NoError(t, err)
	assert.Nil(t, imgs)

	// Out-of-range page returns nil, nil
	imgs, err = p.FetchImages(context.Background(), "getty_masterpieces", 9999)
	assert.NoError(t, err)
	assert.Nil(t, imgs)

	// 100% upstream failure aborts after 3 consecutive errors instead of hammering all 10 IDs
	imgs, err = p.FetchImages(context.Background(), "getty_masterpieces", 1)
	assert.Nil(t, imgs)
	require.Error(t, err)
	assert.Equal(t, int32(3), hits.Load(), "FetchImages must abort early after 3 consecutive upstream errors")

	var batchErr *provider.UpstreamBatchError
	require.True(t, errors.As(err, &batchErr))
	assert.Equal(t, 3, batchErr.Count)

	// Canceled context before fetch returns ctx.Err() immediately
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = p.FetchImages(canceledCtx, "getty_masterpieces", 1)
	assert.ErrorIs(t, err, context.Canceled)
}

func TestGettyProvider_FetchImages_SuccessAndInfoJSONEdgeCases(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/object/"):
			id := strings.TrimPrefix(r.URL.Path, "/object/")
			doc := sampleGettyJSONLD(srv.URL+"/iiif/"+id, id, "Masterpiece "+id, "Artist", "1889", "")
			_ = json.NewEncoder(w).Encode(doc)
		case strings.HasSuffix(r.URL.Path, "/info.json"):
			_, _ = w.Write([]byte(`{"width":0,"height":0}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	p := NewProvider(nil, srv.Client())
	p.apiEndpointFmt = srv.URL + "/object/%s"
	preloadTestLinkedArtContext(p)

	imgs, err := p.FetchImages(context.Background(), "getty_masterpieces", 1)
	require.NoError(t, err)
	require.NotEmpty(t, imgs)
	assert.True(t, strings.HasSuffix(imgs[0].Path, "/full/max/0/default.jpg"), fmt.Sprintf("got %s", imgs[0].Path))

	// Cover fetchIIIFDimensions invalid JSON and canceled request error branches
	badJSONSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{invalid-json`))
	}))
	defer badJSONSrv.Close()
	_, _, _, err = p.fetchIIIFDimensions(context.Background(), badJSONSrv.URL)
	assert.Error(t, err)

	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, _, err = p.fetchIIIFDimensions(canceledCtx, badJSONSrv.URL)
	assert.Error(t, err)
	_, _, _, err = p.fetchIIIFDimensions(context.Background(), "://bad-url")
	assert.Error(t, err)
}

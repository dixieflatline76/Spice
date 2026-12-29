package smk

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSMK_CatalogSearchProviderContract(t *testing.T) {
	p := NewProvider(nil, &http.Client{})

	var _ provider.CatalogSearchProvider = p
	_, isPersisted := any(p).(provider.SearchQueryProvider)
	assert.False(t, isPersisted, "SMK must not implement persisted SearchQueryProvider")
	assert.False(t, p.SupportsUserQueries())

	assert.Contains(t, p.QueryAliases(), "smk")
	ready, reason := p.IsSearchReady()
	assert.True(t, ready)
	assert.Empty(t, reason)

	assert.True(t, p.MatchesQueryURL("https://open.smk.dk/artwork/image/KMS1"))
	assert.True(t, p.MatchesQueryURL("https://open.smk.dk/en/artwork/image/KMS317"))
	assert.False(t, p.MatchesQueryURL("https://example.org/artwork/image/KMS1"))
	assert.False(t, p.MatchesQueryURL("not-a-url"))
	assert.False(t, p.MatchesNativeSyntax(provider.QueryBuildRequest{Query: "Krøyer"}))

	assert.Equal(t, 110, p.SupportsQueryStyle(provider.QueryStyleClassicArt))
	assert.Equal(t, 0, p.SupportsQueryStyle(provider.QueryStyleAuto))
	assert.Equal(t, 0, p.SupportsQueryStyle(provider.QueryStylePhoto))
	assert.Equal(t, 0, p.SupportsQueryStyle(provider.QueryStyleDigitalArt))
	assert.Equal(t, 0, p.SupportsQueryStyle(provider.QueryStyleAnime))
}

func TestSMK_BuildSearchQueryAndParseURL(t *testing.T) {
	p := NewProvider(nil, &http.Client{})

	q, desc, err := p.BuildSearchQuery(provider.QueryBuildRequest{Query: "Krøyer"})
	require.NoError(t, err)
	assert.Equal(t, "search:Krøyer", q)
	assert.Equal(t, "SMK: Krøyer", desc)

	q, desc, err = p.BuildSearchQuery(provider.QueryBuildRequest{Query: "search:Hammershøi", Description: "Hammershøi"})
	require.NoError(t, err)
	assert.Equal(t, "search:Hammershøi", q)
	assert.Equal(t, "Hammershøi", desc)

	q, desc, err = p.BuildSearchQuery(provider.QueryBuildRequest{Query: "https://open.smk.dk/en/artwork/image/KMS1"})
	require.NoError(t, err)
	assert.Equal(t, "object:KMS1", q)
	assert.Contains(t, desc, "KMS1")

	_, _, err = p.BuildSearchQuery(provider.QueryBuildRequest{Query: "   "})
	assert.Error(t, err)
	_, _, err = p.BuildSearchQuery(provider.QueryBuildRequest{Query: "search:   "})
	assert.Error(t, err)
	_, _, err = p.BuildSearchQuery(provider.QueryBuildRequest{Query: "https://www.smk.dk/en/"})
	assert.Error(t, err)
}

func TestSMK_FetchImages_DynamicSearchAndObject(t *testing.T) {
	var lastURI string
	statusCode := http.StatusOK
	body := `{"items":[{"object_number":"KMS1","titles":[{"title":"Skagen Beach","language":"en"}],"artist":["P.S. Krøyer"],"production_date":[{"period":"1893"}],"techniques":["Oil on canvas"],"image_width":4000,"image_height":2800,"image_iiif_id":"https://iip.smk.dk/iiif/jp2/kms1.tif.jp2","frontend_url":"https://open.smk.dk/artwork/image/KMS1"}]}`

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastURI = r.URL.RequestURI()
		w.WriteHeader(statusCode)
		_, _ = w.Write([]byte(body))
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

	imgs, err := p.FetchImages(context.Background(), "search:Krøyer", 1)
	require.NoError(t, err)
	require.Len(t, imgs, 1)
	assert.Contains(t, lastURI, "/search/?keys=")
	assert.Contains(t, lastURI, "offset=0")
	assert.Equal(t, "KMS1", imgs[0].ID)
	assert.Equal(t, "Skagen Beach", imgs[0].Title)
	assert.Equal(t, "P.S. Krøyer", imgs[0].Artist)
	assert.Equal(t, "1893", imgs[0].Year)
	assert.Equal(t, "Oil on canvas", imgs[0].Description)
	assert.Equal(t, 4000, imgs[0].Width)

	_, err = p.FetchImages(context.Background(), "search:Krøyer", 2)
	require.NoError(t, err)
	assert.Contains(t, lastURI, "offset=20")

	_, err = p.FetchImages(context.Background(), "search:Krøyer", 0)
	require.NoError(t, err)
	assert.Contains(t, lastURI, "offset=0")

	imgs, err = p.FetchImages(context.Background(), "search:  ", 1)
	require.NoError(t, err)
	assert.Nil(t, imgs)

	// Direct object: page 1 returns item, page 2 returns nil, nil, empty id returns nil, nil
	imgs, err = p.FetchImages(context.Background(), "object:KMS1", 1)
	require.NoError(t, err)
	require.Len(t, imgs, 1)
	imgs, err = p.FetchImages(context.Background(), "object:KMS1", 2)
	require.NoError(t, err)
	assert.Nil(t, imgs)
	imgs, err = p.FetchImages(context.Background(), "object:  ", 1)
	require.NoError(t, err)
	assert.Nil(t, imgs)

	// 0 results returns nil, nil
	body = `{"items":[]}`
	imgs, err = p.FetchImages(context.Background(), "search:none", 1)
	require.NoError(t, err)
	assert.Nil(t, imgs)

	// HTTP 500 propagates error
	statusCode = http.StatusInternalServerError
	body = `err`
	_, err = p.FetchImages(context.Background(), "search:Krøyer", 1)
	assert.Error(t, err)

	// Malformed JSON propagates error
	statusCode = http.StatusOK
	body = `{bad-json`
	_, err = p.FetchImages(context.Background(), "search:Krøyer", 1)
	assert.Error(t, err)

	// Object fetch error propagates
	statusCode = http.StatusInternalServerError
	_, err = p.FetchImages(context.Background(), "object:KMS1", 1)
	assert.Error(t, err)
}

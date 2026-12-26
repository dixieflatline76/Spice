package cleveland

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type qbRoundTripFunc func(*http.Request) (*http.Response, error)

func (f qbRoundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestCleveland_CatalogSearchProviderContract(t *testing.T) {
	p := NewProvider(nil, &http.Client{})

	var _ provider.CatalogSearchProvider = p
	_, isPersisted := any(p).(provider.SearchQueryProvider)
	assert.False(t, isPersisted, "Cleveland Museum must not implement persisted SearchQueryProvider")
	assert.False(t, p.SupportsUserQueries())

	assert.Contains(t, p.QueryAliases(), "cleveland")
	assert.Contains(t, p.QueryAliases(), "cma")

	ready, reason := p.IsSearchReady()
	assert.True(t, ready)
	assert.Empty(t, reason)

	assert.True(t, p.MatchesQueryURL("https://www.clevelandart.org/art/1942.1065"))
	assert.True(t, p.MatchesQueryURL("https://clevelandart.org/art/1958.31"))
	assert.False(t, p.MatchesQueryURL("https://example.org/art/1958.31"))
	assert.False(t, p.MatchesQueryURL("not-a-url"))
	assert.False(t, p.MatchesNativeSyntax(provider.QueryBuildRequest{Query: "Renoir"}))

	assert.Equal(t, 120, p.SupportsQueryStyle(provider.QueryStyleClassicArt))
	assert.Equal(t, 0, p.SupportsQueryStyle(provider.QueryStyleAuto))
	assert.Equal(t, 0, p.SupportsQueryStyle(provider.QueryStylePhoto))
	assert.Equal(t, 0, p.SupportsQueryStyle(provider.QueryStyleDigitalArt))
	assert.Equal(t, 0, p.SupportsQueryStyle(provider.QueryStyleAnime))
}

func TestCleveland_BuildSearchQuery(t *testing.T) {
	p := NewProvider(nil, &http.Client{})

	q, desc, err := p.BuildSearchQuery(provider.QueryBuildRequest{Query: "Renoir"})
	require.NoError(t, err)
	assert.Equal(t, "search:Renoir", q)
	assert.Equal(t, "Cleveland Museum: Renoir", desc)

	q, desc, err = p.BuildSearchQuery(provider.QueryBuildRequest{Query: "search:Monet", Description: "Monet Works"})
	require.NoError(t, err)
	assert.Equal(t, "search:Monet", q)
	assert.Equal(t, "Monet Works", desc)

	q, desc, err = p.BuildSearchQuery(provider.QueryBuildRequest{Query: "https://www.clevelandart.org/art/1942.1065"})
	require.NoError(t, err)
	assert.Equal(t, "object:1942.1065", q)
	assert.Contains(t, desc, "1942.1065")

	_, _, err = p.BuildSearchQuery(provider.QueryBuildRequest{Query: "   "})
	assert.Error(t, err)

	_, _, err = p.BuildSearchQuery(provider.QueryBuildRequest{Query: "search:   "})
	assert.Error(t, err)

	_, _, err = p.BuildSearchQuery(provider.QueryBuildRequest{Query: "https://www.clevelandart.org/exhibitions"})
	assert.Error(t, err)
}

func TestCleveland_FetchImages_DynamicSearchAndObjectPagination(t *testing.T) {
	var lastURI string
	statusCode := http.StatusOK
	body := `{"info":{"total":1},"data":[{"id":135428,"accession_number":"1942.1065","title":"Romaine Lacaux","creation_date":"1864","technique":"Oil on canvas","wall_description":"Portrait.","url":"https://www.clevelandart.org/art/1942.1065","creators":[{"description":"Pierre-Auguste Renoir"}],"images":{"print":{"url":"https://openaccess-cdn.clevelandart.org/1942.1065/1942.1065_print.jpg","width":"3600","height":"2800"}}}]}`

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastURI = r.URL.RequestURI()
		w.WriteHeader(statusCode)
		_, _ = w.Write([]byte(body))
	}))
	defer ts.Close()

	client := &http.Client{
		Transport: qbRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			u, _ := req.URL.Parse(ts.URL + req.URL.RequestURI())
			req.URL = u
			return http.DefaultTransport.RoundTrip(req)
		}),
	}
	p := NewProvider(nil, client)

	imgs, err := p.FetchImages(context.Background(), "search:Renoir", 1)
	require.NoError(t, err)
	require.Len(t, imgs, 1)
	assert.Contains(t, lastURI, "q=Renoir")
	assert.Contains(t, lastURI, "has_image=1")
	assert.Contains(t, lastURI, "cc0=1")
	assert.Contains(t, lastURI, "skip=0")
	assert.Equal(t, "Romaine Lacaux", imgs[0].Title)
	assert.Equal(t, "Pierre-Auguste Renoir", imgs[0].Artist)
	assert.Equal(t, 3600, imgs[0].Width)
	assert.Equal(t, 2800, imgs[0].Height)

	// Page 2 advances skip=20; page < 1 clamps to 1
	_, err = p.FetchImages(context.Background(), "search:Renoir", 2)
	require.NoError(t, err)
	assert.Contains(t, lastURI, "skip=20")

	_, err = p.FetchImages(context.Background(), "search:Renoir", 0)
	require.NoError(t, err)
	assert.Contains(t, lastURI, "skip=0")

	// Empty search term returns nil, nil without network call
	imgs, err = p.FetchImages(context.Background(), "search:   ", 1)
	require.NoError(t, err)
	assert.Nil(t, imgs)

	// Direct object: page 1 returns item, page 2 returns nil, nil (Safe Page Wrapping)
	imgs, err = p.FetchImages(context.Background(), "object:1942.1065", 1)
	require.NoError(t, err)
	require.Len(t, imgs, 1)
	imgs, err = p.FetchImages(context.Background(), "object:1942.1065", 2)
	require.NoError(t, err)
	assert.Nil(t, imgs)

	// 0 results must return nil, nil (never fall back to curated masterpieces)
	body = `{"info":{"total":0},"data":[]}`
	imgs, err = p.FetchImages(context.Background(), "search:nonexistent", 1)
	require.NoError(t, err)
	assert.Nil(t, imgs)

	// HTTP 500 must propagate error (never fall back to curated masterpieces)
	statusCode = http.StatusInternalServerError
	body = `error`
	_, err = p.FetchImages(context.Background(), "search:Renoir", 1)
	assert.Error(t, err)

	// Direct object: HTTP error propagates cleanly
	_, err = p.FetchImages(context.Background(), "object:1942.1065", 1)
	assert.Error(t, err)

	// Curated, search-entry, and unknown-key fallback paths in FetchImages
	statusCode = http.StatusOK
	body = `{"info":{"total":1},"data":[{"id":135428,"accession_number":"1942.1065","title":"Romaine Lacaux","url":"https://www.clevelandart.org/art/1942.1065","images":{"print":{"url":"https://openaccess-cdn.clevelandart.org/1942.1065/1942.1065_print.jpg","width":"3600","height":"2800"}}}]}`
	_, _ = p.FetchImages(context.Background(), CollectionImpressionism, 1)
	_, _ = p.FetchImages(context.Background(), "nonexistent_curated_key", 1)
	// Also cover single-object fetch endpoint when fetchCurated runs
	body = `{"data":{"id":135428,"accession_number":"1942.1065","title":"Romaine Lacaux","url":"https://www.clevelandart.org/art/1942.1065","images":{"print":{"url":"https://openaccess-cdn.clevelandart.org/1942.1065/1942.1065_print.jpg","width":"3600","height":"2800"}}}}`
	_, _ = p.FetchImages(context.Background(), CollectionMasterpieces, 1)
}

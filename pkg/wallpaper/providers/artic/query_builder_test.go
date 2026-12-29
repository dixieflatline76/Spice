package artic

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type qbRoundTripFunc func(*http.Request) (*http.Response, error)

func (f qbRoundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestAIC_CatalogSearchProviderContract(t *testing.T) {
	p := NewProvider(nil, &http.Client{})
	p.SetTestPolitenessDelay(0)

	var _ provider.CatalogSearchProvider = p
	_, isPersisted := any(p).(provider.SearchQueryProvider)
	assert.False(t, isPersisted, "AIC must not implement persisted SearchQueryProvider")
	assert.False(t, p.SupportsUserQueries())

	assert.Contains(t, p.QueryAliases(), "artic")
	assert.Contains(t, p.QueryAliases(), "aic")
	assert.Contains(t, p.QueryAliases(), "chicago")

	ready, reason := p.IsSearchReady()
	assert.True(t, ready)
	assert.Empty(t, reason)

	assert.True(t, p.MatchesQueryURL("https://www.artic.edu/artworks/27992/a-sunday-on-la-grande-jatte-1884"))
	assert.True(t, p.MatchesQueryURL("https://artic.edu/artworks/111628"))
	assert.False(t, p.MatchesQueryURL("https://example.org/artworks/27992"))
	assert.False(t, p.MatchesQueryURL("not-a-url"))
	assert.False(t, p.MatchesNativeSyntax(provider.QueryBuildRequest{Query: "Renoir"}))

	assert.Equal(t, 108, p.SupportsQueryStyle(provider.QueryStyleClassicArt))
	assert.Equal(t, 0, p.SupportsQueryStyle(provider.QueryStyleAuto))
	assert.Equal(t, 0, p.SupportsQueryStyle(provider.QueryStylePhoto))
	assert.Equal(t, 0, p.SupportsQueryStyle(provider.QueryStyleDigitalArt))
	assert.Equal(t, 0, p.SupportsQueryStyle(provider.QueryStyleAnime))
}

func TestAIC_BuildSearchQuery(t *testing.T) {
	p := NewProvider(nil, &http.Client{})

	q, desc, err := p.BuildSearchQuery(provider.QueryBuildRequest{Query: "Renoir"})
	require.NoError(t, err)
	assert.Equal(t, "search:Renoir", q)
	assert.Equal(t, "AIC: Renoir", desc)

	q, desc, err = p.BuildSearchQuery(provider.QueryBuildRequest{Query: "search:Seurat", Description: "Seurat"})
	require.NoError(t, err)
	assert.Equal(t, "search:Seurat", q)
	assert.Equal(t, "Seurat", desc)

	q, desc, err = p.BuildSearchQuery(provider.QueryBuildRequest{Query: "https://www.artic.edu/artworks/27992/sunday"})
	require.NoError(t, err)
	assert.Equal(t, "object:27992", q)
	assert.Contains(t, desc, "27992")

	_, _, err = p.BuildSearchQuery(provider.QueryBuildRequest{Query: "   "})
	assert.Error(t, err)
	_, _, err = p.BuildSearchQuery(provider.QueryBuildRequest{Query: "search:   "})
	assert.Error(t, err)
	_, _, err = p.BuildSearchQuery(provider.QueryBuildRequest{Query: "https://www.artic.edu/exhibitions"})
	assert.Error(t, err)
}

func TestAIC_FetchImages_SingleGETDynamicSearchAndObjectPagination(t *testing.T) {
	var hits atomic.Int32
	var lastURI string
	statusCode := http.StatusOK
	body := `{"data":[{"id":14655,"title":"Two Sisters (On the Terrace)","artist_display":"Pierre-Auguste Renoir\nFrench, 1841-1919","date_display":"1881","short_description":"Vibrant Impressionist canvas.","medium_display":"Oil on canvas","image_id":"img-uuid-14655","thumbnail":{"width":4000,"height":3200}},{"id":999,"title":"No Image","image_id":""}]}`

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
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
	p.SetTestPolitenessDelay(0)

	imgs, err := p.FetchImages(context.Background(), "search:Renoir", 1)
	require.NoError(t, err)
	require.Len(t, imgs, 1)
	assert.Equal(t, int32(1), hits.Load(), "Dynamic AIC search must use a single HTTP GET")
	assert.Contains(t, lastURI, "/artworks/search?q=Renoir")
	assert.Contains(t, lastURI, "is_public_domain")
	assert.Contains(t, lastURI, "page=1")
	assert.Equal(t, "14655", imgs[0].ID)
	assert.Equal(t, "Two Sisters (On the Terrace)", imgs[0].Title)
	assert.Contains(t, imgs[0].Artist, "Pierre-Auguste Renoir")
	assert.Equal(t, "1881", imgs[0].Year)
	assert.Contains(t, imgs[0].Description, "Oil on canvas")
	assert.Greater(t, imgs[0].Width, 0)

	_, err = p.FetchImages(context.Background(), "search:Renoir", 2)
	require.NoError(t, err)
	assert.Contains(t, lastURI, "page=2")

	_, err = p.FetchImages(context.Background(), "search:Renoir", 0)
	require.NoError(t, err)
	assert.Contains(t, lastURI, "page=1")

	imgs, err = p.FetchImages(context.Background(), "search:   ", 1)
	require.NoError(t, err)
	assert.Nil(t, imgs)

	// object: page > 1 returns nil, nil without HTTP call
	hitsBefore := hits.Load()
	imgs, err = p.FetchImages(context.Background(), "object:14655", 2)
	require.NoError(t, err)
	assert.Nil(t, imgs)
	assert.Equal(t, hitsBefore, hits.Load())

	// 0 results returns nil, nil (never falls back to curated highlights)
	body = `{"data":[]}`
	imgs, err = p.FetchImages(context.Background(), "search:nothing", 1)
	require.NoError(t, err)
	assert.Nil(t, imgs)

	// HTTP 500 propagates error (never falls back to curated highlights)
	statusCode = http.StatusInternalServerError
	body = `err`
	_, err = p.FetchImages(context.Background(), "search:Renoir", 1)
	assert.Error(t, err)

	// Malformed JSON propagates error
	statusCode = http.StatusOK
	body = `{bad`
	_, err = p.FetchImages(context.Background(), "search:Renoir", 1)
	assert.Error(t, err)

	// Cancelled context with delay == 0 aborts immediately
	cCtx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = p.FetchImages(cCtx, "search:Renoir", 1)
	assert.Error(t, err)

	// Nil receiver guard on SetTestPolitenessDelay
	var nilProv *Provider
	nilProv.SetTestPolitenessDelay(0)

	// RoundTrip with delay > 0 (success path & cancelled context path) and transport error
	p.SetTestPolitenessDelay(1 * time.Millisecond)
	statusCode = http.StatusOK
	body = `{"data":[]}`
	imgs, err = p.FetchImages(context.Background(), "search:Renoir", 1)
	require.NoError(t, err)
	assert.Nil(t, imgs)

	p.SetTestPolitenessDelay(50 * time.Millisecond)
	cCtx2, cancel2 := context.WithCancel(context.Background())
	cancel2()
	_, err = p.FetchImages(cCtx2, "search:Renoir", 1)
	assert.Error(t, err)

	errClient := &http.Client{
		Transport: qbRoundTripFunc(func(_ *http.Request) (*http.Response, error) {
			return nil, errors.New("boom")
		}),
	}
	pErr := NewProvider(nil, errClient)
	pErr.SetTestPolitenessDelay(0)
	_, err = pErr.FetchImages(context.Background(), "search:Renoir", 1)
	assert.Error(t, err)
}

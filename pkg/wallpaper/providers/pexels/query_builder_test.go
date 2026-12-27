package pexels

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/dixieflatline76/Spice/v3/pkg/wallpaper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/zalando/go-keyring"
)

func TestPexelsQueryBuilder_CapabilitiesAndBuild(t *testing.T) {
	keyring.MockInit()
	cfg := &wallpaper.Config{}
	p := NewProvider(cfg, &http.Client{})

	// Implements SearchQueryProvider, intentionally does NOT implement ExclusionQueryProvider
	var _ provider.SearchQueryProvider = p
	assert.True(t, p.SupportsPersistedSearchQueries())
	_, isExcl := any(p).(provider.ExclusionQueryProvider)
	assert.False(t, isExcl, "Pexels must not implement ExclusionQueryProvider")

	assert.Equal(t, []string{"pexels"}, p.QueryAliases())

	// Readiness checks API key and testToken
	cfg.SetPexelsAPIKey("")
	ready, reason := p.IsSearchReady()
	assert.False(t, ready)
	assert.Contains(t, reason, "Pexels requires a free API key")

	cfg.SetPexelsAPIKey("test-key-123")
	ready, reason = p.IsSearchReady()
	assert.True(t, ready)
	assert.Empty(t, reason)

	pNoCfg := NewProvider(nil, &http.Client{})
	ready, _ = pNoCfg.IsSearchReady()
	assert.False(t, ready)
	pNoCfg.SetTokenForTesting("tok")
	ready, _ = pNoCfg.IsSearchReady()
	assert.True(t, ready)

	// URL and native syntax matching
	assert.True(t, p.MatchesQueryURL("https://www.pexels.com/search/waterfalls/"))
	assert.True(t, p.MatchesQueryURL("https://pexels.com/collections/nature-abc123/"))
	assert.True(t, p.MatchesQueryURL("https://api.pexels.com/v1/search?query=forest"))
	assert.False(t, p.MatchesQueryURL("https://wallhaven.cc/search?q=forest"))
	assert.False(t, p.MatchesQueryURL(""))
	assert.False(t, p.MatchesQueryURL("://bad"))
	assert.False(t, p.MatchesNativeSyntax(provider.QueryBuildRequest{Query: "waterfalls", Orientation: "landscape"}))

	// Style affinity
	assert.Equal(t, 100, p.SupportsQueryStyle(provider.QueryStyleAuto))
	assert.Equal(t, 100, p.SupportsQueryStyle(provider.QueryStylePhoto))
	assert.Equal(t, 0, p.SupportsQueryStyle(provider.QueryStyleDigitalArt))
	assert.Equal(t, 0, p.SupportsQueryStyle(provider.QueryStyleAnime))
	assert.Equal(t, 0, p.SupportsQueryStyle(provider.QueryStyleClassicArt))

	// BuildSearchQuery with orientation
	apiURL, desc, err := p.BuildSearchQuery(provider.QueryBuildRequest{
		Query:       "waterfall landscape",
		Orientation: "landscape",
	})
	require.NoError(t, err)
	assert.Equal(t, "Pexels: waterfall landscape", desc)
	u, err := url.Parse(apiURL)
	require.NoError(t, err)
	assert.Equal(t, "api.pexels.com", u.Host)
	assert.Equal(t, "waterfall landscape", u.Query().Get("query"))
	assert.Equal(t, "landscape", u.Query().Get("orientation"))

	// BuildSearchQuery without orientation + custom description
	apiURL2, desc2, err := p.BuildSearchQuery(provider.QueryBuildRequest{
		Query:       "misty forest",
		Description: "My Forest",
	})
	require.NoError(t, err)
	assert.Equal(t, "My Forest", desc2)
	u2, err := url.Parse(apiURL2)
	require.NoError(t, err)
	assert.Empty(t, u2.Query().Get("orientation"))

	// Direct HTTP URL passthrough (both legacy /search/{slug}/ and modern /search/?q=... with filters)
	urlAPI, urlDesc, err := p.BuildSearchQuery(provider.QueryBuildRequest{
		Query: "https://www.pexels.com/search/northern%20lights/?orientation=portrait",
	})
	require.NoError(t, err)
	assert.Contains(t, urlDesc, "pexels.com")
	uDirect, err := url.Parse(urlAPI)
	require.NoError(t, err)
	assert.Equal(t, "northern lights", uDirect.Query().Get("query"))
	assert.Equal(t, "portrait", uDirect.Query().Get("orientation"))

	modernAPI, _, err := p.BuildSearchQuery(provider.QueryBuildRequest{
		Query: "https://www.pexels.com/search/?q=misty%20pine&date_from=last_year&min_height=1440&min_width=3440&people_count=1",
	})
	require.NoError(t, err)
	uModern, err := url.Parse(modernAPI)
	require.NoError(t, err)
	assert.Equal(t, "misty pine", uModern.Query().Get("query"))
	assert.Empty(t, uModern.Query().Get("q"))
	assert.Equal(t, "last_year", uModern.Query().Get("date_from"))
	assert.Equal(t, "1", uModern.Query().Get("people_count"))
	assert.Equal(t, "3440x1440", uModern.Query().Get("res"))

	// Validation errors
	_, _, err = p.BuildSearchQuery(provider.QueryBuildRequest{Query: "   "})
	assert.Error(t, err)
	_, _, err = p.BuildSearchQuery(provider.QueryBuildRequest{Query: "///"})
	assert.Error(t, err)
	_, _, err = p.BuildSearchQuery(provider.QueryBuildRequest{Query: "sky", Orientation: "diagonal"})
	assert.ErrorContains(t, err, "unsupported Pexels orientation")
}

package wikimedia

import (
	"net/http"
	"testing"

	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWikimediaQueryBuilder_CapabilitiesAndBuild(t *testing.T) {
	p := NewProvider(nil, &http.Client{})

	// Implements SearchQueryProvider, intentionally does NOT implement ExclusionQueryProvider
	var _ provider.SearchQueryProvider = p
	assert.True(t, p.SupportsPersistedSearchQueries())
	_, isExcl := any(p).(provider.ExclusionQueryProvider)
	assert.False(t, isExcl, "Wikimedia must not implement ExclusionQueryProvider")

	assert.Equal(t, []string{"wikimedia", "wikimedia_commons", "wikimedia commons", "commons"}, p.QueryAliases())
	ready, reason := p.IsSearchReady()
	assert.True(t, ready)
	assert.Empty(t, reason)

	// URL & native syntax matching
	assert.True(t, p.MatchesQueryURL("https://commons.wikimedia.org/wiki/Category:Waterfalls"))
	assert.True(t, p.MatchesQueryURL("https://upload.wikimedia.org/wikipedia/commons/test.jpg"))
	assert.False(t, p.MatchesQueryURL("https://wallhaven.cc/search?q=art"))
	assert.False(t, p.MatchesQueryURL(""))
	assert.False(t, p.MatchesQueryURL("://bad"))

	assert.True(t, p.MatchesNativeSyntax(provider.QueryBuildRequest{Query: "Waterfalls", WikimediaMode: "category"}))
	assert.True(t, p.MatchesNativeSyntax(provider.QueryBuildRequest{Query: "Category:Waterfalls"}))
	assert.True(t, p.MatchesNativeSyntax(provider.QueryBuildRequest{Query: "page:Commons:Featured"}))
	assert.True(t, p.MatchesNativeSyntax(provider.QueryBuildRequest{Query: "file:Example.jpg"}))
	assert.True(t, p.MatchesNativeSyntax(provider.QueryBuildRequest{Query: "search:ukiyo-e"}))
	assert.False(t, p.MatchesNativeSyntax(provider.QueryBuildRequest{Query: "ukiyo-e"}))

	// Style affinity
	assert.Equal(t, 100, p.SupportsQueryStyle(provider.QueryStyleClassicArt))
	assert.Equal(t, 40, p.SupportsQueryStyle(provider.QueryStyleAuto))
	assert.Equal(t, 40, p.SupportsQueryStyle(provider.QueryStylePhoto))
	assert.Equal(t, 0, p.SupportsQueryStyle(provider.QueryStyleDigitalArt))
	assert.Equal(t, 0, p.SupportsQueryStyle(provider.QueryStyleAnime))

	// BuildSearchQuery modes
	apiSearch, descSearch, err := p.BuildSearchQuery(provider.QueryBuildRequest{Query: "ukiyo-e"})
	require.NoError(t, err)
	assert.Equal(t, "search:ukiyo-e", apiSearch)
	assert.Equal(t, "Wikimedia: ukiyo-e", descSearch)

	apiCat, descCat, err := p.BuildSearchQuery(provider.QueryBuildRequest{
		Query:         "Impressionist paintings",
		WikimediaMode: "category",
		Description:   "Impressionists",
	})
	require.NoError(t, err)
	assert.Equal(t, "category:Impressionist paintings", apiCat)
	assert.Equal(t, "Impressionists", descCat)

	apiPage, _, err := p.BuildSearchQuery(provider.QueryBuildRequest{
		Query:         "Commons:Featured_pictures/Astronomy",
		WikimediaMode: "page",
	})
	require.NoError(t, err)
	assert.Equal(t, "page:Commons:Featured_pictures/Astronomy", apiPage)

	apiPrefix, _, err := p.BuildSearchQuery(provider.QueryBuildRequest{Query: "category:Astronomy"})
	require.NoError(t, err)
	assert.Equal(t, "category:Astronomy", apiPrefix)

	apiURL, _, err := p.BuildSearchQuery(provider.QueryBuildRequest{
		Query: "https://commons.wikimedia.org/wiki/Category:Waterfalls",
	})
	require.NoError(t, err)
	assert.Equal(t, "category:Waterfalls", apiURL)

	// Validation errors
	_, _, err = p.BuildSearchQuery(provider.QueryBuildRequest{Query: "   "})
	assert.Error(t, err)
	_, _, err = p.BuildSearchQuery(provider.QueryBuildRequest{Query: "category:   "})
	assert.Error(t, err)
	_, _, err = p.BuildSearchQuery(provider.QueryBuildRequest{Query: "stars", WikimediaMode: "gallery"})
	assert.ErrorContains(t, err, "unsupported wikimedia_mode")
}

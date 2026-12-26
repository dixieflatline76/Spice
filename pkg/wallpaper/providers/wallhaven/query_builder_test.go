package wallhaven

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWallhavenQueryBuilder_CapabilitiesAndRouting(t *testing.T) {
	p := NewProvider(nil, &http.Client{})

	var _ provider.SearchQueryProvider = p
	var _ provider.ExclusionQueryProvider = p
	assert.True(t, p.SupportsPersistedSearchQueries())

	assert.Equal(t, []string{"wallhaven"}, p.QueryAliases())
	ready, reason := p.IsSearchReady()
	assert.True(t, ready)
	assert.Empty(t, reason)

	// URL matching
	assert.True(t, p.MatchesQueryURL("https://wallhaven.cc/search?q=cyberpunk"))
	assert.True(t, p.MatchesQueryURL("https://www.wallhaven.cc/toplist"))
	assert.True(t, p.MatchesQueryURL("https://whvn.cc/m9mmom"))
	assert.True(t, p.MatchesQueryURL("http://wallhaven.cc/latest"))
	assert.False(t, p.MatchesQueryURL("https://www.pexels.com/search/waterfalls/"))
	assert.False(t, p.MatchesQueryURL(""))
	assert.False(t, p.MatchesQueryURL("://bad-url"))

	// Native syntax matching
	assert.True(t, p.MatchesNativeSyntax(provider.QueryBuildRequest{Query: "neon", IncludeAnime: true}))
	assert.True(t, p.MatchesNativeSyntax(provider.QueryBuildRequest{Query: "neon", AllowAIArt: true}))
	assert.True(t, p.MatchesNativeSyntax(provider.QueryBuildRequest{Query: "neon", Sorting: "favorites"}))
	assert.True(t, p.MatchesNativeSyntax(provider.QueryBuildRequest{Query: "neon", TopRange: "1M"}))
	assert.True(t, p.MatchesNativeSyntax(provider.QueryBuildRequest{Query: "+cyberpunk +rain"}))
	assert.True(t, p.MatchesNativeSyntax(provider.QueryBuildRequest{Query: "-rock-band -Asian -text"}))
	assert.True(t, p.MatchesNativeSyntax(provider.QueryBuildRequest{Query: "cyberpunk -text"}))
	assert.True(t, p.MatchesNativeSyntax(provider.QueryBuildRequest{Query: "@uploader"}))
	assert.True(t, p.MatchesNativeSyntax(provider.QueryBuildRequest{Query: "id:1234"}))
	assert.True(t, p.MatchesNativeSyntax(provider.QueryBuildRequest{Query: "type:png"}))
	assert.True(t, p.MatchesNativeSyntax(provider.QueryBuildRequest{Query: "like:abc123"}))
	assert.False(t, p.MatchesNativeSyntax(provider.QueryBuildRequest{Query: "cyberpunk neon"}))
	assert.False(t, p.MatchesNativeSyntax(provider.QueryBuildRequest{Query: "   "}))

	// Exclude-tag formatting edge cases (punctuation-only and hyphen-only tokens drop cleanly)
	dEmpty1, tEmpty1 := formatWallhavenExcludeTag(`,,, ""`)
	assert.Empty(t, dEmpty1)
	assert.Empty(t, tEmpty1)
	dEmpty2, tEmpty2 := formatWallhavenExcludeTag("a -")
	assert.Equal(t, "-a", tEmpty2)
	assert.Equal(t, "a -", dEmpty2)
	dEmpty3, tEmpty3 := formatWallhavenExcludeTag("- -")
	assert.Empty(t, dEmpty3)
	assert.Empty(t, tEmpty3)

	// Style affinity scores
	assert.Equal(t, 100, p.SupportsQueryStyle(provider.QueryStyleDigitalArt))
	assert.Equal(t, 100, p.SupportsQueryStyle(provider.QueryStyleAnime))
	assert.Equal(t, 80, p.SupportsQueryStyle(provider.QueryStyleAuto))
	assert.Equal(t, 80, p.SupportsQueryStyle(provider.QueryStylePhoto))
	assert.Equal(t, 30, p.SupportsQueryStyle(provider.QueryStyleClassicArt))
	assert.Equal(t, 0, p.SupportsQueryStyle(provider.QueryStyle("unknown")))
}

func TestWallhavenQueryBuilder_BuildAndExclusions(t *testing.T) {
	p := NewProvider(nil, &http.Client{})

	// 1. Default positive search uses all-time favorites (no 6M topRange cliff!)
	apiURL, desc, err := p.BuildSearchQuery(provider.QueryBuildRequest{
		Query: "cyberpunk neon",
		Style: provider.QueryStyleDigitalArt,
	})
	require.NoError(t, err)
	assert.Equal(t, "Wallhaven: cyberpunk neon", desc)
	u, err := url.Parse(apiURL)
	require.NoError(t, err)
	assert.Equal(t, "/api/v1/search", u.Path)
	q := u.Query()
	assert.Equal(t, "cyberpunk neon", q.Get("q"))
	assert.Equal(t, "favorites", q.Get("sorting"))
	assert.Empty(t, q.Get("topRange"))
	assert.Equal(t, "100", q.Get("categories"))
	assert.Equal(t, "100", q.Get("purity"))
	assert.Equal(t, "1", q.Get("ai_art_filter"))

	// 2. Wordy LLM phrase distills mood/wallpaper filler words and caps at 3 words
	apiURL2, desc2, err := p.BuildSearchQuery(provider.QueryBuildRequest{
		Query: "moody cyberpunk rainy neon streets wallpaper",
		Style: provider.QueryStyleDigitalArt,
	})
	require.NoError(t, err)
	u2, err := url.Parse(apiURL2)
	require.NoError(t, err)
	assert.Equal(t, "cyberpunk rainy neon", u2.Query().Get("q"))
	assert.Equal(t, "Wallhaven: cyberpunk rainy neon", desc2)

	// All-filler short query is never stripped to empty
	apiURLFill, _, err := p.BuildSearchQuery(provider.QueryBuildRequest{
		Query: "moody beautiful cozy",
		Style: provider.QueryStyleDigitalArt,
	})
	require.NoError(t, err)
	uFill, err := url.Parse(apiURLFill)
	require.NoError(t, err)
	assert.Equal(t, "moody beautiful cozy", uFill.Query().Get("q"))

	// 3. Anime style + AllowAIArt + explicit toplist with all valid topRanges
	for _, tr := range []string{"", "1d", "3d", "1w", "1M", "3M", "6M", "1y"} {
		topURL, _, trErr := p.BuildSearchQuery(provider.QueryBuildRequest{
			Query:      "ghibli",
			Style:      provider.QueryStyleAnime,
			AllowAIArt: true,
			Sorting:    "toplist",
			TopRange:   tr,
		})
		require.NoError(t, trErr, "topRange=%q", tr)
		uTop, parseErr := url.Parse(topURL)
		require.NoError(t, parseErr)
		assert.Equal(t, "110", uTop.Query().Get("categories"))
		assert.Equal(t, "0", uTop.Query().Get("ai_art_filter"))
		assert.Equal(t, "toplist", uTop.Query().Get("sorting"))
		wantTR := tr
		if wantTR == "" {
			wantTR = "6M"
		}
		assert.Equal(t, wantTR, uTop.Query().Get("topRange"))
	}

	// 4. Exclusions + Photo auto-exclusions (-digital-art -video-game-art -3d), deduplicated
	exclURL, exclDesc, err := p.BuildSearchQueryWithExclusions(provider.QueryBuildRequest{
		Query: "waterfall",
		Style: provider.QueryStylePhoto,
	}, []string{"people", "video game art", "-text", "Rock_Band", "PEOPLE", "  ", "---"})
	require.NoError(t, err)
	uExcl, err := url.Parse(exclURL)
	require.NoError(t, err)
	assert.Equal(t, "waterfall -people -video-game-art -text -Rock-Band -digital-art -3d", uExcl.Query().Get("q"))
	assert.Equal(t, "Wallhaven: waterfall (no people, video game art, text, Rock_Band)", exclDesc)

	// Photo style when positive query explicitly mentions "3d" does NOT add -3d
	photo3DURL, _, err := p.BuildSearchQueryWithExclusions(provider.QueryBuildRequest{
		Query: "3d landscape",
		Style: provider.QueryStylePhoto,
	}, []string{"people"})
	require.NoError(t, err)
	u3D, err := url.Parse(photo3DURL)
	require.NoError(t, err)
	assert.NotContains(t, u3D.Query().Get("q"), "-3d")
	assert.Contains(t, u3D.Query().Get("q"), "-digital-art")

	// 5. Raw +/- DSL query is preserved verbatim (including Karl's exclusion-only syntax)
	rawDSL := "-rock-band -Asian -feet -text -men -video-game-art"
	dslURL, dslDesc, err := p.BuildSearchQueryWithExclusions(provider.QueryBuildRequest{
		Query:       rawDSL,
		Description: "Clean portraits",
	}, []string{"movies", "text"})
	require.NoError(t, err)
	assert.Equal(t, "Clean portraits", dslDesc)
	uDSL, err := url.Parse(dslURL)
	require.NoError(t, err)
	assert.Equal(t, rawDSL+" -movies", uDSL.Query().Get("q"))

	// Pure exclusion list with empty positive query
	pureExclURL, pureExclDesc, err := p.BuildSearchQueryWithExclusions(provider.QueryBuildRequest{}, []string{"text", "men"})
	require.NoError(t, err)
	uPure, err := url.Parse(pureExclURL)
	require.NoError(t, err)
	assert.Equal(t, "-text -men", uPure.Query().Get("q"))
	assert.Equal(t, "Wallhaven: no text, men", pureExclDesc)

	// 6. Direct HTTP URLs (search with & without excludes, collection with & without excludes)
	httpSearchURL, httpSearchDesc, err := p.BuildSearchQueryWithExclusions(provider.QueryBuildRequest{
		Query: "https://wallhaven.cc/search?q=cyberpunk&sorting=views",
	}, []string{"cars", "video game art"})
	require.NoError(t, err)
	assert.Contains(t, httpSearchDesc, "no cars, video game art")
	uHS, err := url.Parse(httpSearchURL)
	require.NoError(t, err)
	assert.Equal(t, "cyberpunk -cars -video-game-art", uHS.Query().Get("q"))
	assert.Equal(t, "views", uHS.Query().Get("sorting"))

	colURL, _, err := p.BuildSearchQuery(provider.QueryBuildRequest{
		Query: "https://wallhaven.cc/user/alice/favorites/42",
	})
	require.NoError(t, err)
	assert.Equal(t, "https://wallhaven.cc/api/v1/collections/alice/42", colURL)

	_, _, err = p.BuildSearchQueryWithExclusions(provider.QueryBuildRequest{
		Query: "https://wallhaven.cc/user/alice/favorites/42",
	}, []string{"cars"})
	require.Error(t, err)
	assert.ErrorContains(t, err, "collection URLs do not support tag exclusions")

	// 7. Validation errors
	_, _, err = p.BuildSearchQuery(provider.QueryBuildRequest{Query: "   "})
	assert.Error(t, err)
	_, _, err = p.BuildSearchQuery(provider.QueryBuildRequest{Query: "neon", Sorting: "bogus"})
	assert.Error(t, err)
	_, _, err = p.BuildSearchQuery(provider.QueryBuildRequest{Query: "neon", Sorting: "toplist", TopRange: "10y"})
	assert.Error(t, err)
}

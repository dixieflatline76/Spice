package wallpaper_test

import (
	"net/http"
	"testing"

	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/dixieflatline76/Spice/v3/pkg/wallpaper"
	"github.com/dixieflatline76/Spice/v3/pkg/wallpaper/providers/pexels"
	"github.com/dixieflatline76/Spice/v3/pkg/wallpaper/providers/wallhaven"
	"github.com/dixieflatline76/Spice/v3/pkg/wallpaper/providers/wikimedia"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSearchAndExclusionQueryProviders_RealProvidersIntegration(t *testing.T) {
	cfg := wallpaper.GetConfig(wallpaper.NewMockPreferences())
	client := &http.Client{}

	var whProv provider.ExclusionQueryProvider = wallhaven.NewProvider(cfg, client)
	var pxProv provider.SearchQueryProvider = pexels.NewProvider(cfg, client)
	var wmProv provider.SearchQueryProvider = wikimedia.NewProvider(cfg, client)

	_, pxSupportsExcl := any(pxProv).(provider.ExclusionQueryProvider)
	_, wmSupportsExcl := any(wmProv).(provider.ExclusionQueryProvider)
	assert.False(t, pxSupportsExcl, "Pexels must not advertise ExclusionQueryProvider")
	assert.False(t, wmSupportsExcl, "Wikimedia must not advertise ExclusionQueryProvider")

	t.Run("Wallhaven keywords, exclusions, toplist, random, and direct URL", func(t *testing.T) {
		parsed1, _, err := whProv.BuildSearchQuery(provider.QueryBuildRequest{
			Query:    "cyberpunk rainy tokyo",
			Sorting:  "toplist",
			TopRange: "6M",
		})
		require.NoError(t, err)
		assert.Contains(t, parsed1, "https://wallhaven.cc/api/v1/search?")
		assert.Contains(t, parsed1, "ai_art_filter=1")
		assert.Contains(t, parsed1, "categories=100")
		assert.Contains(t, parsed1, "purity=100")

		parsedExcl, descExcl, err := whProv.BuildSearchQueryWithExclusions(provider.QueryBuildRequest{
			Query: "waterfall",
			Style: provider.QueryStylePhoto,
		}, []string{"people", "video game art"})
		require.NoError(t, err)
		assert.Contains(t, parsedExcl, "sorting=favorites")
		assert.Contains(t, parsedExcl, "-people")
		assert.Contains(t, parsedExcl, "-video-game-art")
		assert.Contains(t, parsedExcl, "-digital-art")
		assert.Equal(t, "Wallhaven: waterfall (no people, video game art)", descExcl)

		parsed2, _, err := whProv.BuildSearchQuery(provider.QueryBuildRequest{
			Query:        "mountain",
			Sorting:      "random",
			IncludeAnime: true,
			AllowAIArt:   true,
		})
		require.NoError(t, err)
		assert.Contains(t, parsed2, "sorting=random")
		assert.Contains(t, parsed2, "categories=110")

		parsed3, _, err := whProv.BuildSearchQuery(provider.QueryBuildRequest{
			Query: "https://wallhaven.cc/search?q=landscape&categories=100&purity=100",
		})
		require.NoError(t, err)
		assert.Contains(t, parsed3, "https://wallhaven.cc/api/v1/search?")
	})

	t.Run("Pexels keywords with orientation and collection URL", func(t *testing.T) {
		parsed1, _, err := pxProv.BuildSearchQuery(provider.QueryBuildRequest{
			Query:       "minimalist architecture",
			Orientation: "portrait",
		})
		require.NoError(t, err)
		assert.Contains(t, parsed1, "https://api.pexels.com/v1/search?")
		assert.Contains(t, parsed1, "orientation=portrait")
		assert.Contains(t, parsed1, "query=minimalist+architecture")

		parsed2, _, err := pxProv.BuildSearchQuery(provider.QueryBuildRequest{
			Query: "https://www.pexels.com/collections/cool-wallpapers-abc123/",
		})
		require.NoError(t, err)
		assert.Contains(t, parsed2, "api.pexels.com/v1/collections/abc123")
	})

	t.Run("Wikimedia search category page and MediaSearch URL", func(t *testing.T) {
		parsed1, _, err := wmProv.BuildSearchQuery(provider.QueryBuildRequest{
			Query: "northern lights",
		})
		require.NoError(t, err)
		assert.Equal(t, "search:northern lights", parsed1)

		parsed2, _, err := wmProv.BuildSearchQuery(provider.QueryBuildRequest{
			Query:         "Featured_pictures_on_Wikimedia_Commons",
			WikimediaMode: "category",
		})
		require.NoError(t, err)
		assert.Equal(t, "category:Featured_pictures_on_Wikimedia_Commons", parsed2)

		parsed3, _, err := wmProv.BuildSearchQuery(provider.QueryBuildRequest{
			Query:         "Commons:Featured_pictures/Astronomy",
			WikimediaMode: "page",
		})
		require.NoError(t, err)
		assert.Equal(t, "page:Commons:Featured_pictures/Astronomy", parsed3)

		parsed4, _, err := wmProv.BuildSearchQuery(provider.QueryBuildRequest{
			Query: "https://commons.wikimedia.org/w/index.php?search=ukiyo-e&title=Special:MediaSearch",
		})
		require.NoError(t, err)
		assert.Equal(t, "search:ukiyo-e", parsed4)
	})
}

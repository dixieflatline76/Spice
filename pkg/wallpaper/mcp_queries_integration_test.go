package wallpaper_test

import (
	"net/http"
	"testing"

	"github.com/dixieflatline76/Spice/v3/pkg/api"
	"github.com/dixieflatline76/Spice/v3/pkg/wallpaper"
	"github.com/dixieflatline76/Spice/v3/pkg/wallpaper/providers/pexels"
	"github.com/dixieflatline76/Spice/v3/pkg/wallpaper/providers/wallhaven"
	"github.com/dixieflatline76/Spice/v3/pkg/wallpaper/providers/wikimedia"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMCPCompileQueryInput_CompatibleWithRealProviderParseURL(t *testing.T) {
	cfg := wallpaper.GetConfig(wallpaper.NewMockPreferences())
	client := &http.Client{}

	whProv := wallhaven.NewProvider(cfg, client)
	pxProv := pexels.NewProvider(cfg, client)
	wmProv := wikimedia.NewProvider(cfg, client)

	t.Run("Wallhaven keywords toplist and random and direct URL", func(t *testing.T) {
		raw1, _, err := wallpaper.CompileMCPQueryInput(api.MCPAddQueryRequest{
			Provider: "wallhaven",
			Query:    "cyberpunk rainy tokyo",
			Sorting:  "toplist",
			TopRange: "6M",
		}, "Wallhaven")
		require.NoError(t, err)
		parsed1, err := whProv.ParseURL(raw1)
		require.NoError(t, err)
		assert.Contains(t, parsed1, "https://wallhaven.cc/api/v1/search?")
		assert.Contains(t, parsed1, "ai_art_filter=1")
		assert.Contains(t, parsed1, "categories=100")
		assert.Contains(t, parsed1, "purity=100")

		raw2, _, err := wallpaper.CompileMCPQueryInput(api.MCPAddQueryRequest{
			Provider:     "wallhaven",
			Query:        "mountain",
			Sorting:      "random",
			IncludeAnime: true,
			AllowAIArt:   true,
		}, "Wallhaven")
		require.NoError(t, err)
		parsed2, err := whProv.ParseURL(raw2)
		require.NoError(t, err)
		assert.Contains(t, parsed2, "sorting=random")
		assert.Contains(t, parsed2, "categories=110")

		raw3, _, err := wallpaper.CompileMCPQueryInput(api.MCPAddQueryRequest{
			Provider: "wallhaven",
			Query:    "https://wallhaven.cc/search?q=landscape&categories=100&purity=100",
		}, "Wallhaven")
		require.NoError(t, err)
		parsed3, err := whProv.ParseURL(raw3)
		require.NoError(t, err)
		assert.Contains(t, parsed3, "https://wallhaven.cc/api/v1/search?")
	})

	t.Run("Pexels keywords with orientation and collection URL", func(t *testing.T) {
		raw1, _, err := wallpaper.CompileMCPQueryInput(api.MCPAddQueryRequest{
			Provider:    "pexels",
			Query:       "minimalist architecture",
			Orientation: "portrait",
		}, "Pexels")
		require.NoError(t, err)
		parsed1, err := pxProv.ParseURL(raw1)
		require.NoError(t, err)
		assert.Contains(t, parsed1, "https://api.pexels.com/v1/search?")
		assert.Contains(t, parsed1, "orientation=portrait")
		assert.Contains(t, parsed1, "query=minimalist+architecture")

		raw2, _, err := wallpaper.CompileMCPQueryInput(api.MCPAddQueryRequest{
			Provider: "pexels",
			Query:    "https://www.pexels.com/collections/cool-wallpapers-abc123/",
		}, "Pexels")
		require.NoError(t, err)
		parsed2, err := pxProv.ParseURL(raw2)
		require.NoError(t, err)
		assert.Contains(t, parsed2, "api.pexels.com/v1/collections/abc123")
	})

	t.Run("Wikimedia search category page and MediaSearch URL", func(t *testing.T) {
		raw1, _, err := wallpaper.CompileMCPQueryInput(api.MCPAddQueryRequest{
			Provider: "wikimedia",
			Query:    "northern lights",
		}, "Wikimedia")
		require.NoError(t, err)
		parsed1, err := wmProv.ParseURL(raw1)
		require.NoError(t, err)
		assert.Equal(t, "search:northern lights", parsed1)

		raw2, _, err := wallpaper.CompileMCPQueryInput(api.MCPAddQueryRequest{
			Provider:      "wikimedia",
			Query:         "Featured_pictures_on_Wikimedia_Commons",
			WikimediaMode: "category",
		}, "Wikimedia")
		require.NoError(t, err)
		parsed2, err := wmProv.ParseURL(raw2)
		require.NoError(t, err)
		assert.Equal(t, "category:Featured_pictures_on_Wikimedia_Commons", parsed2)

		raw3, _, err := wallpaper.CompileMCPQueryInput(api.MCPAddQueryRequest{
			Provider:      "wikimedia",
			Query:         "Commons:Featured_pictures/Astronomy",
			WikimediaMode: "page",
		}, "Wikimedia")
		require.NoError(t, err)
		parsed3, err := wmProv.ParseURL(raw3)
		require.NoError(t, err)
		assert.Equal(t, "page:Commons:Featured_pictures/Astronomy", parsed3)

		raw4, _, err := wallpaper.CompileMCPQueryInput(api.MCPAddQueryRequest{
			Provider: "wikimedia",
			Query:    "https://commons.wikimedia.org/w/index.php?search=ukiyo-e&title=Special:MediaSearch",
		}, "Wikimedia")
		require.NoError(t, err)
		parsed4, err := wmProv.ParseURL(raw4)
		require.NoError(t, err)
		assert.Equal(t, "search:ukiyo-e", parsed4)
	})
}

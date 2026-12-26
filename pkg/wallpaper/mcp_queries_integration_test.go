package wallpaper_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dixieflatline76/Spice/v3/pkg/api"
	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/dixieflatline76/Spice/v3/pkg/wallpaper"
	"github.com/dixieflatline76/Spice/v3/pkg/wallpaper/providers/artic"
	"github.com/dixieflatline76/Spice/v3/pkg/wallpaper/providers/cleveland"
	"github.com/dixieflatline76/Spice/v3/pkg/wallpaper/providers/localfolder"
	"github.com/dixieflatline76/Spice/v3/pkg/wallpaper/providers/pexels"
	"github.com/dixieflatline76/Spice/v3/pkg/wallpaper/providers/smk"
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

	t.Run("Real Museums implement CatalogSearchProvider (not persisted SearchQueryProvider) and LocalFolder serves rich sidecar metadata via api.Server", func(t *testing.T) {
		var cmaProv provider.CatalogSearchProvider = cleveland.NewProvider(cfg, client)
		var smkProv provider.CatalogSearchProvider = smk.NewProvider(cfg, client)
		var aicProv provider.CatalogSearchProvider = artic.NewProvider(cfg, client)

		for _, mp := range []provider.CatalogSearchProvider{cmaProv, smkProv, aicProv} {
			_, isPersisted := any(mp).(provider.SearchQueryProvider)
			assert.False(t, isPersisted, "%s must implement CatalogSearchProvider only", mp.ID())
			assert.Greater(t, mp.SupportsQueryStyle(provider.QueryStyleClassicArt), 100)
			assert.Equal(t, 0, mp.SupportsQueryStyle(provider.QueryStylePhoto))
		}

		// Hermetic Guardrail 3 check: real api.Server + SetDynamicResolver + real localfolder.Provider
		aiRoot := filepath.Join(t.TempDir(), wallpaper.AICollectionsDirName)
		restore := wallpaper.SetAICollectionsRootDirForTest(aiRoot)
		defer restore()

		packDir := filepath.Join(aiRoot, "renoir_deadbeef")
		require.NoError(t, os.MkdirAll(packDir, 0755))
		require.NoError(t, os.WriteFile(filepath.Join(packDir, "ClevelandMuseum_135428.jpg"), []byte("jpeg"), 0644))
		metaJSON := `{"description":"Renoir Paintings (AI Added)","files":{"ClevelandMuseum_135428.jpg":{"attribution":"Pierre-Auguste Renoir - Romaine Lacaux","product_url":"https://www.clevelandart.org/art/1942.1065","title":"Romaine Lacaux","artist":"Pierre-Auguste Renoir","year":"1864","description":"Oil on canvas"}}}`
		require.NoError(t, os.WriteFile(filepath.Join(packDir, "metadata.json"), []byte(metaJSON), 0600))

		_, err := cfg.AddLocalFolderQuery("Renoir Paintings (AI Added)", packDir, true)
		require.NoError(t, err)

		lfProv := localfolder.NewProvider(cfg)
		apiSrv := api.NewServer()
		apiSrv.SetDynamicResolver(lfProv.ResolveNamespace)
		ts := httptest.NewServer(apiSrv.Handler())
		defer ts.Close()
		lfProv.SetTestConfig(strings.TrimPrefix(ts.URL, "http://"))

		imgs, err := lfProv.FetchImages(context.Background(), packDir, 1)
		require.NoError(t, err)
		require.Len(t, imgs, 1)
		assert.Equal(t, "Romaine Lacaux", imgs[0].Title)
		assert.Equal(t, "Pierre-Auguste Renoir", imgs[0].Artist)
		assert.Equal(t, "1864", imgs[0].Year)
		assert.Equal(t, "Oil on canvas", imgs[0].Description)
		assert.Equal(t, "https://www.clevelandart.org/art/1942.1065", imgs[0].ViewURL)
	})
}

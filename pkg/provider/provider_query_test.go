package provider

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNormalizeQueryStyle(t *testing.T) {
	cases := []struct {
		raw  string
		want QueryStyle
	}{
		{"", QueryStyleAuto},
		{"   ", QueryStyleAuto},
		{"auto", QueryStyleAuto},
		{"AUTO", QueryStyleAuto},
		{"photo", QueryStylePhoto},
		{"photography", QueryStylePhoto},
		{"  PHOTOGRAPHY ", QueryStylePhoto},
		{"digital_art", QueryStyleDigitalArt},
		{"digital", QueryStyleDigitalArt},
		{"wallpaper", QueryStyleDigitalArt},
		{"abstract", QueryStyleDigitalArt},
		{"scifi", QueryStyleDigitalArt},
		{"sci-fi", QueryStyleDigitalArt},
		{"gaming", QueryStyleDigitalArt},
		{"anime", QueryStyleAnime},
		{"classic_art", QueryStyleClassicArt},
		{"art", QueryStyleClassicArt},
		{"fine_art", QueryStyleClassicArt},
		{"museum", QueryStyleClassicArt},
		{"encyclopedic", QueryStyleClassicArt},
	}

	for _, tc := range cases {
		got, err := NormalizeQueryStyle(tc.raw)
		require.NoError(t, err, "raw=%q", tc.raw)
		assert.Equal(t, tc.want, got, "raw=%q", tc.raw)
	}

	_, err := NormalizeQueryStyle("vaporwave_unknown")
	require.Error(t, err)
	assert.ErrorContains(t, err, "photo, digital_art, anime, classic_art")
}

// Compile-time check that ExclusionQueryProvider -> SearchQueryProvider -> CatalogSearchProvider -> ImageProvider.
func TestSearchAndExclusionProviderInterfaceEmbedding(t *testing.T) {
	var ep ExclusionQueryProvider
	var sp SearchQueryProvider = ep
	var cp CatalogSearchProvider = sp
	var ip ImageProvider = cp
	assert.Nil(t, ip)

	req := QueryBuildRequest{
		Query:         "waterfall",
		Style:         QueryStylePhoto,
		Orientation:   "landscape",
		Description:   "Waterfalls",
		Sorting:       "favorites",
		TopRange:      "6M",
		IncludeAnime:  false,
		AllowAIArt:    false,
		WikimediaMode: "search",
	}
	assert.Equal(t, "waterfall", req.Query)

	// EffectiveProvider and MergeExistingMetadata provenance preservation
	direct := Image{ID: "ClevelandMuseum_1", Provider: "ClevelandMuseum"}
	assert.Equal(t, "ClevelandMuseum", direct.EffectiveProvider())

	wrapped := Image{ID: "LocalFolder_abc_1", Provider: "LocalFolder", SourceProvider: "LouvreFuture"}
	assert.Equal(t, "LouvreFuture", wrapped.EffectiveProvider())

	incoming := Image{ID: "LocalFolder_abc_1", Provider: "LocalFolder"}
	incoming.MergeExistingMetadata(wrapped)
	assert.Equal(t, "LouvreFuture", incoming.SourceProvider)
	assert.Equal(t, "LouvreFuture", incoming.EffectiveProvider())
}

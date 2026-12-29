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

	// EffectiveProvider, EffectiveSourceID, and MergeExistingMetadata provenance preservation
	direct := Image{ID: "ClevelandMuseum_1", Provider: "ClevelandMuseum"}
	assert.Equal(t, "ClevelandMuseum", direct.EffectiveProvider())
	assert.Equal(t, "ClevelandMuseum_1", direct.EffectiveSourceID())

	personal := Image{ID: "LocalFolder_user_DSC0042", Provider: "LocalFolder"}
	assert.Equal(t, "LocalFolder", personal.EffectiveProvider())
	assert.Equal(t, "", personal.EffectiveSourceID(), "Personal photos must not fabricate an upstream SourceID")

	wrapped := Image{
		ID:             "LocalFolder_abc_1",
		Provider:       "LocalFolder",
		SourceProvider: "LouvreFuture",
		SourceID:       "LouvreFuture_1",
	}
	assert.Equal(t, "LouvreFuture", wrapped.EffectiveProvider())
	assert.Equal(t, "LouvreFuture_1", wrapped.EffectiveSourceID())

	incoming := Image{ID: "LocalFolder_abc_1", Provider: "LocalFolder"}
	incoming.MergeExistingMetadata(wrapped)
	assert.Equal(t, "LouvreFuture", incoming.SourceProvider)
	assert.Equal(t, "LouvreFuture_1", incoming.SourceID)
	assert.Equal(t, "LouvreFuture", incoming.EffectiveProvider())
	assert.Equal(t, "LouvreFuture_1", incoming.EffectiveSourceID())
}

package provider

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestCleanMetadataText(t *testing.T) {
	tests := []struct {
		name     string
		raw      string
		maxRunes int
		want     string
	}{
		{
			name:     "empty and whitespace only",
			raw:      "   \t\r\n  ",
			maxRunes: 100,
			want:     "",
		},
		{
			name:     "strips html tags and block breaks cleanly",
			raw:      "<p>Painted in <i>1889</i>.<br/>Oil on <a href=\"https://example.com\">canvas</a>.</p><p>Second paragraph.</p>",
			maxRunes: 200,
			want:     "Painted in 1889. Oil on canvas. Second paragraph.",
		},
		{
			name:     "unescapes html entities and collapses nbsp",
			raw:      "Van Gogh &amp; Gauguin &mdash; &#39;Sunflowers&#39;&nbsp;&quot;Arles&quot; (1888&ndash;1889)",
			maxRunes: 200,
			want:     "Van Gogh & Gauguin — 'Sunflowers' \"Arles\" (1888–1889)",
		},
		{
			name:     "handles unclosed angle bracket without losing prefix",
			raw:      "Early work <unfinished tag",
			maxRunes: 100,
			want:     "Early work",
		},
		{
			name:     "ignores greater-than inside single and double quoted html attributes",
			raw:      `<a title="ratio 16 > 9" data-note='2 > 1' href="https://example.com">Golden Ratio</a>`,
			maxRunes: 100,
			want:     "Golden Ratio",
		},
		{
			name:     "truncates cleanly on utf8 rune boundary with ellipsis",
			raw:      "日本語のテスト文字列です",
			maxRunes: 6,
			want:     "日本語のテス...",
		},
		{
			name:     "no truncation when maxRunes <= 0 or string fits",
			raw:      "Short text",
			maxRunes: 0,
			want:     "Short text",
		},
		{
			name:     "exact length fit does not append ellipsis",
			raw:      "12345",
			maxRunes: 5,
			want:     "12345",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, CleanMetadataText(tc.raw, tc.maxRunes))
		})
	}
}

func TestNormalizeTags(t *testing.T) {
	assert.Nil(t, NormalizeTags(nil, 10))
	assert.Nil(t, NormalizeTags([]string{"", "   "}, 10))

	in := []string{"  Cyberpunk ", "neon", "CYBERPUNK", "", "Rainy Night", "Neon", "Cityscape", "Sci-Fi"}
	assert.Equal(t, []string{"cyberpunk", "neon", "rainy night"}, NormalizeTags(in, 3))
	assert.Equal(t, []string{"cyberpunk", "neon", "rainy night", "cityscape", "sci-fi"}, NormalizeTags(in, 0))
}

func TestMergeExistingMetadata_DescriptionAndTagsDeepCopy(t *testing.T) {
	existing := Image{
		ID:          "art1",
		Description: "Oil on canvas curatorial blurb",
		Tags:        []string{"landscape", "sunset"},
	}

	// Empty incoming inherits Description and deep-copied Tags
	img := Image{ID: "art1"}
	img.MergeExistingMetadata(existing)
	assert.Equal(t, "Oil on canvas curatorial blurb", img.Description)
	assert.Equal(t, []string{"landscape", "sunset"}, img.Tags)

	// Mutating merged Tags must not mutate existing.Tags
	img.Tags[0] = "mutated"
	assert.Equal(t, "landscape", existing.Tags[0])

	// Non-empty incoming Description and Tags are NOT overwritten by existing
	imgWithNew := Image{
		ID:          "art1",
		Description: "New description",
		Tags:        []string{"portrait"},
	}
	imgWithNew.MergeExistingMetadata(existing)
	assert.Equal(t, "New description", imgWithNew.Description)
	assert.Equal(t, []string{"portrait"}, imgWithNew.Tags)
}

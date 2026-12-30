package askchilli

import (
	"os"
	"testing"

	"github.com/dixieflatline76/Spice/v3/pkg/i18n"
	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/stretchr/testify/assert"
)

func TestMain(m *testing.M) {
	i18n.SetLanguage("en")
	os.Exit(m.Run())
}

func sampleParseContext() ParseContext {
	return ParseContext{
		Language:         "en",
		DefaultMonitorID: -1,
		Displays: []DisplayDescriptor{
			{DisplayNumber: 1, MonitorID: 0, Name: "Display 1 (Dell Ultrawide)", Primary: true, Portrait: false, Landscape: true, Ultrawide: true, Leftmost: true},
			{DisplayNumber: 2, MonitorID: 1, Name: "Display 2 (LG Vertical)", Primary: false, Portrait: true, Rightmost: true},
		},
		Providers: []ProviderDescriptor{
			{
				ID:                 "Wallhaven",
				Title:              "Wallhaven",
				Aliases:            []string{"wallhaven"},
				Ready:              true,
				SupportsExclusions: true,
				StyleScores: map[provider.QueryStyle]int{
					provider.QueryStyleDigitalArt: 100,
					provider.QueryStyleAnime:      100,
					provider.QueryStylePhoto:      60,
				},
			},
			{
				ID:            "Pexels",
				Title:         "Pexels",
				Aliases:       []string{"pexels"},
				Ready:         false,
				UnreadyReason: "Pexels requires an API key in Preferences",
				StyleScores: map[provider.QueryStyle]int{
					provider.QueryStylePhoto: 100,
				},
			},
			{
				ID:      "ArtInstituteChicago",
				Title:   "Art Institute of Chicago",
				Aliases: []string{"artic", "aic", "chicago", "art institute"},
				Ready:   true,
				StyleScores: map[provider.QueryStyle]int{
					provider.QueryStyleClassicArt: 100,
				},
			},
			{
				ID:      "Wikimedia",
				Title:   "Wikimedia Commons",
				Aliases: []string{"wikimedia", "commons"},
				Ready:   true,
				StyleScores: map[provider.QueryStyle]int{
					provider.QueryStyleClassicArt: 70,
					provider.QueryStylePhoto:      80,
				},
			},
		},
	}
}

func TestSplitClauses(t *testing.T) {
	ctx := sampleParseContext()

	tests := []struct {
		name  string
		input string
		want  []string
	}{
		{
			name:  "empty input",
			input: "   ",
			want:  nil,
		},
		{
			name:  "preserves noun phrase containing and",
			input: "black and white architecture on display 1",
			want:  []string{"black and white architecture on display 1"},
		},
		{
			name:  "preserves arts and crafts subject",
			input: "show arts and crafts pottery",
			want:  []string{"show arts and crafts pottery"},
		},
		{
			name:  "splits dual display and clause",
			input: "monet on display 1 and cyberpunk on display 2",
			want:  []string{"monet on display 1", "cyberpunk on display 2"},
		},
		{
			name:  "splits hash display anchor and clause",
			input: "monet on #1 and cyberpunk on other screen",
			want:  []string{"monet on #1", "cyberpunk on other screen"},
		},
		{
			name:  "splits control and control with and",
			input: "pause screen 1 and next on screen 2",
			want:  []string{"pause screen 1", "next on screen 2"},
		},
		{
			name:  "splits semicolon compound command",
			input: "pause display 1; show forest on display 2",
			want:  []string{"pause display 1", "show forest on display 2"},
		},
		{
			name:  "splits comma then compound command",
			input: "next on display 1, then pause display 1",
			want:  []string{"next on display 1", "pause display 1"},
		},
		{
			name:  "does not split inside quoted string",
			input: `show "pause and next" on display 1`,
			want:  []string{`show "pause and next" on display 1`},
		},
		{
			name:  "does not split URL with query params",
			input: "https://wallhaven.cc/search?q=black+and+white&sorting=favorites",
			want:  []string{"https://wallhaven.cc/search?q=black+and+white&sorting=favorites"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := SplitClauses(tc.input, ctx)
			assert.Equal(t, tc.want, got)
		})
	}
}

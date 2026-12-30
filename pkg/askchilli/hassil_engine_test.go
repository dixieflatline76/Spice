package askchilli

import (
	"testing"

	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHassilEngine_AllActionsAndSlots(t *testing.T) {
	eng, err := NewEngine(nil)
	require.NoError(t, err)
	ctx := sampleParseContext()
	ctx.FrequencyMinutes = 15
	ctx.ActiveQueryCount = 4
	ctx.Displays[0].Width = 3440
	ctx.Displays[0].Height = 1440
	ctx.Displays[0].WallpaperTitle = "Water Lilies"
	ctx.Displays[0].Artist = "Claude Monet"
	ctx.Displays[0].Year = "1906"
	ctx.Displays[0].ProviderTitle = "Art Institute of Chicago"
	ctx.Displays[0].ViewURL = "https://www.artic.edu/artworks/16568"
	ctx.Displays[0].VirtualFramed = true
	ctx.Displays[0].Favorited = true

	tests := []struct {
		name         string
		input        string
		forcePersist bool
		ctxOverride  func(ParseContext) ParseContext
		wantAction   ActionKind
		wantQuery    string
		wantProvider string
		wantStyle    provider.QueryStyle
		wantExclude  []string
		wantDisplays []int
		wantAnchor   string
		wantMood     ChilliMood
		wantErrSub   string
	}{
		{
			name:       "empty input is idle",
			input:      "   ",
			wantMood:   MoodIdle,
			wantAction: ActionUnknown,
		},
		{
			name:       "next wallpaper default all displays",
			input:      "next wallpaper",
			wantAction: ActionNext,
			wantMood:   MoodAha,
		},
		{
			name:         "next on display 2",
			input:        "skip on display 2",
			wantAction:   ActionNext,
			wantDisplays: []int{2},
			wantMood:     MoodAha,
		},
		{
			name:         "previous on primary screen",
			input:        "previous wallpaper on primary screen",
			wantAction:   ActionPrev,
			wantDisplays: []int{1},
			wantMood:     MoodAha,
		},
		{
			name:       "shuffle all screens",
			input:      "shuffle all displays",
			wantAction: ActionShuffle,
			wantMood:   MoodAha,
		},
		{
			name:         "pause vertical monitor",
			input:        "pause vertical monitor",
			wantAction:   ActionPause,
			wantDisplays: []int{2},
			wantMood:     MoodAha,
		},
		{
			name:         "resume display 1",
			input:        "resume rotation on display 1",
			wantAction:   ActionResume,
			wantDisplays: []int{1},
			wantMood:     MoodAha,
		},
		{
			name:       "enter focus mode",
			input:      "enter focus mode",
			wantAction: ActionFocusOn,
			wantMood:   MoodAha,
		},
		{
			name:  "exit focus mode while focus mode active",
			input: "exit focus mode",
			ctxOverride: func(c ParseContext) ParseContext {
				c.FocusModeActive = true
				return c
			},
			wantAction: ActionFocusOff,
			wantMood:   MoodAha,
		},
		{
			name:         "favorite current wallpaper defaults to primary",
			input:        "add to favorites",
			wantAction:   ActionFavoriteAdd,
			wantDisplays: []int{1},
			wantMood:     MoodAha,
		},
		{
			name:         "unfavorite display 2",
			input:        "remove favorite on display 2",
			wantAction:   ActionFavoriteRemove,
			wantDisplays: []int{2},
			wantMood:     MoodAha,
		},
		{
			name:         "block current wallpaper on display 1",
			input:        "block this wallpaper on display 1",
			wantAction:   ActionBlock,
			wantDisplays: []int{1},
			wantMood:     MoodAha,
		},
		{
			name:         "enable museum frame on display 2",
			input:        "turn on frame on display 2",
			wantAction:   ActionFrameOn,
			wantDisplays: []int{2},
			wantMood:     MoodAha,
		},
		{
			name:         "disable frame",
			input:        "disable virtual frame",
			wantAction:   ActionFrameOff,
			wantDisplays: []int{1},
			wantMood:     MoodAha,
		},
		{
			name:         "crop anchor top left on display 2",
			input:        "crop top left on display 2",
			wantAction:   ActionCropAnchor,
			wantAnchor:   "top_left",
			wantDisplays: []int{2},
			wantMood:     MoodAha,
		},
		{
			name:         "crop anchor auto",
			input:        "auto crop display 1",
			wantAction:   ActionCropAnchor,
			wantAnchor:   "auto",
			wantDisplays: []int{1},
			wantMood:     MoodAha,
		},
		{
			name:       "open preferences",
			input:      "open preferences",
			wantAction: ActionOpenPrefs,
			wantMood:   MoodAha,
		},
		{
			name:         "open wallpaper source in browser",
			input:        "open this wallpaper in browser on display 1",
			wantAction:   ActionOpenSource,
			wantDisplays: []int{1},
			wantMood:     MoodAha,
		},
		{
			name:       "what can you do returns in-card help without firing search",
			input:      "what can you do",
			wantAction: ActionHelp,
			wantMood:   MoodAha,
		},
		{
			name:       "question mark shortcut opens help drawer",
			input:      "?",
			wantAction: ActionHelp,
			wantMood:   MoodAha,
		},
		{
			name:       "who painted this with ALL target inspects all connected displays read-only",
			input:      "who painted this wallpaper?",
			wantAction: ActionInspect,
			wantMood:   MoodAha,
		},
		{
			name:         "whats on my vertical monitor inspects display 2",
			input:        "what's on my vertical monitor?",
			wantAction:   ActionInspect,
			wantDisplays: []int{2},
			wantMood:     MoodAha,
		},
		{
			name:         "when was this painted on display 1 inspects display 1",
			input:        "when was this painting painted on display 1?",
			wantAction:   ActionInspect,
			wantDisplays: []int{1},
			wantMood:     MoodAha,
		},
		{
			name:       "which museum is this from inspects screens",
			input:      "which museum did this come from?",
			wantAction: ActionInspect,
			wantMood:   MoodAha,
		},
		{
			name:       "how often do wallpapers change shows status drawer",
			input:      "how often do my wallpapers change?",
			wantAction: ActionStatus,
			wantMood:   MoodAha,
		},
		{
			name:         "show me more monet strips leading more quantifier cleanly",
			input:        "show me more monet on display 2",
			wantAction:   ActionShowNow,
			wantQuery:    "monet",
			wantStyle:    provider.QueryStyleClassicArt,
			wantDisplays: []int{2},
			wantMood:     MoodAha,
		},
		{
			name:       "something cyberpunk strips indefinite pronoun wrapper",
			input:      "show me something cyberpunk",
			wantAction: ActionShowNow,
			wantQuery:  "cyberpunk",
			wantStyle:  provider.QueryStyleDigitalArt,
			wantMood:   MoodAha,
		},
		{
			name:       "art by van gogh unwraps artist subject and sets classic art",
			input:      "show me some more art by van gogh",
			wantAction: ActionShowNow,
			wantQuery:  "van gogh",
			wantStyle:  provider.QueryStyleClassicArt,
			wantMood:   MoodAha,
		},
		{
			name:       "change my wallpaper maps to NextWallpaper instead of searching",
			input:      "change my wallpaper",
			wantAction: ActionNext,
			wantMood:   MoodAha,
		},
		{
			name:       "surprise me maps to NextWallpaper while surprise me with searches",
			input:      "surprise me",
			wantAction: ActionNext,
			wantMood:   MoodAha,
		},
		{
			name:       "surprise me with impressionist art searches impressionist art",
			input:      "surprise me with impressionist art",
			wantAction: ActionShowNow,
			wantQuery:  "impressionist art",
			wantStyle:  provider.QueryStyleClassicArt,
			wantMood:   MoodAha,
		},
		{
			name:         "i love this wallpaper favorites active screen instead of searching",
			input:        "i love this wallpaper",
			wantAction:   ActionFavoriteAdd,
			wantDisplays: []int{1},
			wantMood:     MoodAha,
		},
		{
			name:         "i dont like this blocks active screen instead of searching",
			input:        "i don't like this wallpaper",
			wantAction:   ActionBlock,
			wantDisplays: []int{1},
			wantMood:     MoodAha,
		},
		{
			name:         "put a frame on this enables virtual frame instead of searching frames",
			input:        "put a museum frame on this",
			wantAction:   ActionFrameOn,
			wantDisplays: []int{1},
			wantMood:     MoodAha,
		},
		{
			name:       "show my settings opens preferences instead of searching",
			input:      "show my settings",
			wantAction: ActionOpenPrefs,
			wantMood:   MoodAha,
		},
		{
			name:         "on the other screen resolves non-primary display",
			input:        "put monet on the other screen",
			wantAction:   ActionShowNow,
			wantQuery:    "monet",
			wantStyle:    provider.QueryStyleClassicArt,
			wantDisplays: []int{2},
			wantMood:     MoodAha,
		},
		{
			name:       "on both resolves all displays",
			input:      "put cyberpunk on both",
			wantAction: ActionShowNow,
			wantQuery:  "cyberpunk",
			wantStyle:  provider.QueryStyleDigitalArt,
			wantMood:   MoodAha,
		},
		{
			name:         "natural crop idiom head is cut off maps to top anchor",
			input:        "the head is cut off on display 2",
			wantAction:   ActionCropAnchor,
			wantAnchor:   "top",
			wantDisplays: []int{2},
			wantMood:     MoodAha,
		},
		{
			name:         "natural crop idiom center it maps to center anchor",
			input:        "center this wallpaper",
			wantAction:   ActionCropAnchor,
			wantAnchor:   "center",
			wantDisplays: []int{1},
			wantMood:     MoodAha,
		},
		{
			name:         "natural crop idiom fix cropping maps to auto anchor",
			input:        "fix the cropping",
			wantAction:   ActionCropAnchor,
			wantAnchor:   "auto",
			wantDisplays: []int{1},
			wantMood:     MoodAha,
		},
		{
			name:       "im in a meeting enters focus mode",
			input:      "I'm in a meeting",
			wantAction: ActionFocusOn,
			wantMood:   MoodAha,
		},
		{
			name:  "my meeting is over exits focus mode",
			input: "my meeting is over",
			ctxOverride: func(c ParseContext) ParseContext {
				c.FocusModeActive = true
				return c
			},
			wantAction: ActionFocusOff,
			wantMood:   MoodAha,
		},
		{
			name:       "im bored advances to next wallpaper",
			input:      "I'm bored of this one",
			wantAction: ActionNext,
			wantMood:   MoodAha,
		},
		{
			name:         "this wallpaper is gorgeous favorites active screen",
			input:        "this wallpaper is gorgeous",
			wantAction:   ActionFavoriteAdd,
			wantDisplays: []int{1},
			wantMood:     MoodAha,
		},
		{
			name:         "thats a keeper favorites active screen",
			input:        "that's a keeper",
			wantAction:   ActionFavoriteAdd,
			wantDisplays: []int{1},
			wantMood:     MoodAha,
		},
		{
			name:         "this one is ugly blocks active screen",
			input:        "this one is ugly",
			wantAction:   ActionBlock,
			wantDisplays: []int{1},
			wantMood:     MoodAha,
		},
		{
			name:         "full bleed disables virtual frame",
			input:        "full bleed on display 1",
			wantAction:   ActionFrameOff,
			wantDisplays: []int{1},
			wantMood:     MoodAha,
		},
		{
			name:       "stay on this wallpaper pauses rotation",
			input:      "stay on this wallpaper",
			wantAction: ActionPause,
			wantMood:   MoodAha,
		},
		{
			name:       "keep going resumes rotation",
			input:      "keep going",
			wantAction: ActionResume,
			wantMood:   MoodAha,
		},
		{
			name:        "vibe rewrite relaxing wallpaper translates mood and excludes people",
			input:       "give me a relaxing wallpaper",
			wantAction:  ActionShowNow,
			wantQuery:   "serene misty mountain lake",
			wantStyle:   provider.QueryStylePhoto,
			wantExclude: []string{"people"},
			wantMood:    MoodAha,
		},
		{
			name:       "vibe rewrite dark academia translates to classic art library",
			input:      "im in the mood for dark academia",
			wantAction: ActionShowNow,
			wantQuery:  "classical oil painting library",
			wantStyle:  provider.QueryStyleClassicArt,
			wantMood:   MoodAha,
		},
		{
			name:       "vibe rewrite vangogh typo normalizes to van gogh classic art",
			input:      "show me more vangogh",
			wantAction: ActionShowNow,
			wantQuery:  "van gogh",
			wantStyle:  provider.QueryStyleClassicArt,
			wantMood:   MoodAha,
		},
		{
			name:       "vibe rewrite jwst translates to deep space nebula photo",
			input:      "hook me up with jwst",
			wantAction: ActionShowNow,
			wantQuery:  "deep space nebula galaxy",
			wantStyle:  provider.QueryStylePhoto,
			wantMood:   MoodAha,
		},
		{
			name:       "known subject monet wallpaper keeps classic_art despite trailing wallpaper word",
			input:      "put on a monet wallpaper",
			wantAction: ActionShowNow,
			wantQuery:  "monet",
			wantStyle:  provider.QueryStyleClassicArt,
			wantMood:   MoodAha,
		},
		{
			name:       "known subject studio ghibli wallpaper keeps anime style",
			input:      "show me a studio ghibli wallpaper",
			wantAction: ActionShowNow,
			wantQuery:  "studio ghibli",
			wantStyle:  provider.QueryStyleAnime,
			wantMood:   MoodAha,
		},
		{
			name:       "known subject multi-word n-gram sorolla beach classifies classic_art",
			input:      "sorolla beach at valencia",
			wantAction: ActionShowNow,
			wantQuery:  "sorolla beach at valencia",
			wantStyle:  provider.QueryStyleClassicArt,
			wantMood:   MoodAha,
		},
		{
			name:       "known subject multi-word n-gram makoto shinkai classifies anime",
			input:      "makoto shinkai rainy train",
			wantAction: ActionShowNow,
			wantQuery:  "makoto shinkai rainy train",
			wantStyle:  provider.QueryStyleAnime,
			wantMood:   MoodAha,
		},
		{
			name:       "known subject multi-word n-gram elden ring classifies digital_art",
			input:      "elden ring malenia",
			wantAction: ActionShowNow,
			wantQuery:  "elden ring malenia",
			wantStyle:  provider.QueryStyleDigitalArt,
			wantMood:   MoodAha,
		},
		{
			name:       "rotation status shows live status drawer",
			input:      "what's my rotation status?",
			wantAction: ActionStatus,
			wantMood:   MoodAha,
		},
		{
			name:       "off-topic question hits conversational guardrail instead of searching",
			input:      "what time is it in tokyo?",
			wantMood:   MoodConfused,
			wantErrSub: "wallpapers & screens",
		},
		{
			name:       "tell me a joke hits conversational guardrail instead of searching",
			input:      "tell me a joke",
			wantMood:   MoodConfused,
			wantErrSub: "wallpapers & screens",
		},
		{
			name:         "show wallpaper with display suffix",
			input:        "put a cyberpunk 2077 wallpaper on display 1",
			wantAction:   ActionShowNow,
			wantQuery:    "cyberpunk 2077",
			wantStyle:    provider.QueryStyleDigitalArt,
			wantDisplays: []int{1},
			wantMood:     MoodAha,
		},
		{
			name:         "polite conversational show wallpaper with right now and question mark",
			input:        "can you put a cyberpunk 2077 wallpaper on display 1 right now?",
			wantAction:   ActionShowNow,
			wantQuery:    "cyberpunk 2077",
			wantStyle:    provider.QueryStyleDigitalArt,
			wantDisplays: []int{1},
			wantMood:     MoodAha,
		},
		{
			name:         "hey chilli polite control command with my monitor and please",
			input:        "hey chilli, could you skip to the next wallpaper on my vertical monitor please?",
			wantAction:   ActionNext,
			wantDisplays: []int{2},
			wantMood:     MoodAha,
		},
		{
			name:         "polite pause with for me and question mark",
			input:        "can you pause display 2 for me?",
			wantAction:   ActionPause,
			wantDisplays: []int{2},
			wantMood:     MoodAha,
		},
		{
			name:         "turn off the virtual frame with article",
			input:        "please turn off the virtual frame on my primary screen!",
			wantAction:   ActionFrameOff,
			wantDisplays: []int{1},
			wantMood:     MoodAha,
		},
		{
			name:         "i want to see conversational search",
			input:        "i want to see a blade runner 2049 background on screen 1 please",
			wantAction:   ActionShowNow,
			wantQuery:    "blade runner 2049",
			wantStyle:    provider.QueryStyleDigitalArt,
			wantDisplays: []int{1},
			wantMood:     MoodAha,
		},
		{
			name:         "novel phrasing still extracts display and provider via fallback",
			input:        "slap some neon tokyo skyline from wallhaven onto display two",
			wantAction:   ActionShowNow,
			wantQuery:    "slap some neon tokyo skyline",
			wantProvider: "wallhaven",
			wantDisplays: []int{2},
			wantMood:     MoodAha,
		},
		{
			name:         "give me search verb and desktop wallpaper suffix",
			input:        "give me a cyberpunk 2077 desktop wallpaper on my ultrawide",
			wantAction:   ActionShowNow,
			wantQuery:    "cyberpunk 2077",
			wantStyle:    provider.QueryStyleDigitalArt,
			wantDisplays: []int{1},
			wantMood:     MoodAha,
		},
		{
			name:         "search for verb with wallpapers of wrapper and ordinal display",
			input:        "search for wallpapers of blade runner on second screen",
			wantAction:   ActionShowNow,
			wantQuery:    "blade runner",
			wantStyle:    provider.QueryStyleDigitalArt,
			wantDisplays: []int{2},
			wantMood:     MoodAha,
		},
		{
			name:         "to my rotation promotes put to AddQuery and strips rotation suffix",
			input:        "put monet paintings in my wallpaper rotation on left monitor",
			wantAction:   ActionAddQuery,
			wantQuery:    "monet",
			wantStyle:    provider.QueryStyleClassicArt,
			wantDisplays: []int{1},
			wantMood:     MoodAha,
		},
		{
			name:         "give me another matches Stage 1 NextWallpaper on right monitor",
			input:        "give me another one on right monitor",
			wantAction:   ActionNext,
			wantDisplays: []int{2},
			wantMood:     MoodAha,
		},
		{
			name:         "plural photos container strips cleanly while setting photo style",
			input:        "get me dolomites photos on landscape display",
			wantAction:   ActionShowNow,
			wantQuery:    "dolomites",
			wantStyle:    provider.QueryStylePhoto,
			wantDisplays: []int{1},
			wantMood:     MoodAha,
		},
		{
			name:         "word-order permutation display first",
			input:        "on display 2 show monet water lilies from chicago",
			wantAction:   ActionShowNow,
			wantQuery:    "monet water lilies",
			wantProvider: "artic",
			wantStyle:    provider.QueryStyleClassicArt,
			wantDisplays: []int{2},
			wantMood:     MoodAha,
		},
		{
			name:         "add persistent query with exclusions",
			input:        "add misty pine forest without people on display 1",
			wantAction:   ActionAddQuery,
			wantQuery:    "misty pine forest",
			wantStyle:    provider.QueryStylePhoto,
			wantExclude:  []string{"people"},
			wantDisplays: []int{1},
			wantMood:     MoodAha,
		},
		{
			name:         "forcePersist flips ShowNow to AddQuery",
			input:        "cyberpunk neon",
			forcePersist: true,
			wantAction:   ActionAddQuery,
			wantQuery:    "cyberpunk neon",
			wantStyle:    provider.QueryStyleDigitalArt,
			wantMood:     MoodAha,
		},
		{
			name:       "preserves compound art noun cave painting",
			input:      "cave painting",
			wantAction: ActionShowNow,
			wantQuery:  "cave painting",
			wantStyle:  provider.QueryStyleClassicArt,
			wantMood:   MoodAha,
		},
		{
			name:       "preserves compound medium street photography",
			input:      "street photography",
			wantAction: ActionShowNow,
			wantQuery:  "street photography",
			wantStyle:  provider.QueryStylePhoto,
			wantMood:   MoodAha,
		},
		{
			name:       "strips wrapper in a painting of water lilies",
			input:      "show a painting of water lilies",
			wantAction: ActionShowNow,
			wantQuery:  "water lilies",
			wantStyle:  provider.QueryStyleClassicArt,
			wantMood:   MoodAha,
		},
		{
			name:         "direct URL passthrough",
			input:        "https://wallhaven.cc/w/yx8v1g on display 2",
			wantAction:   ActionShowNow,
			wantQuery:    "https://wallhaven.cc/w/yx8v1g",
			wantDisplays: []int{2},
			wantMood:     MoodAha,
		},
		{
			name:       "out-of-range display produces confused mood",
			input:      "monet on display 9",
			wantMood:   MoodConfused,
			wantErrSub: "Display 9",
		},
		{
			name:       "unready provider produces confused mood",
			input:      "forest from pexels",
			wantMood:   MoodConfused,
			wantErrSub: "API key",
		},
		{
			name:  "no portrait display connected produces confused mood",
			input: "pause portrait display",
			ctxOverride: func(c ParseContext) ParseContext {
				c.Displays[1].Portrait = false
				return c
			},
			wantMood:   MoodConfused,
			wantErrSub: "portrait",
		},
		{
			name:  "search rejected while focus mode active",
			input: "cyberpunk city",
			ctxOverride: func(c ParseContext) ParseContext {
				c.FocusModeActive = true
				return c
			},
			wantMood:   MoodConfused,
			wantErrSub: "Focus Mode",
		},
		{
			name:  "inherits quick bar default target display when omitted",
			input: "monet water lilies",
			ctxOverride: func(c ParseContext) ParseContext {
				c.DefaultMonitorID = 1 // Display 2
				return c
			},
			wantAction:   ActionShowNow,
			wantQuery:    "monet water lilies",
			wantStyle:    provider.QueryStyleClassicArt,
			wantDisplays: []int{2},
			wantMood:     MoodAha,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			runCtx := ctx
			if tc.ctxOverride != nil {
				runCtx = tc.ctxOverride(runCtx)
			}
			plan := eng.ParseFast(tc.input, tc.forcePersist, runCtx)
			assert.Equal(t, tc.wantMood, plan.Mood)
			if tc.wantErrSub != "" {
				assert.False(t, plan.Executable())
				assert.Contains(t, plan.Error, tc.wantErrSub)
				return
			}
			if tc.wantMood == MoodIdle {
				assert.False(t, plan.Executable())
				assert.Empty(t, plan.Clauses)
				return
			}
			require.Len(t, plan.Clauses, 1)
			c := plan.Clauses[0]
			if c.Action.IsReadOnlyAnswer() {
				assert.False(t, plan.Executable(), "read-only answer must not auto-execute on first Enter")
				assert.NotNil(t, plan.Answer)
			} else {
				assert.True(t, plan.Executable())
			}
			assert.Equal(t, tc.wantAction, c.Action)
			assert.Equal(t, tc.wantQuery, c.Query)
			assert.Equal(t, tc.wantProvider, c.Provider)
			assert.Equal(t, tc.wantStyle, c.Style)
			assert.Equal(t, tc.wantExclude, c.Exclude)
			assert.Equal(t, tc.wantDisplays, c.Displays)
			assert.Equal(t, tc.wantAnchor, c.Anchor)
			assert.NotEmpty(t, plan.Whisper)
		})
	}
}

func BenchmarkParseFast(b *testing.B) {
	eng, err := NewEngine(nil)
	require.NoError(b, err)
	ctx := sampleParseContext()
	ctx.FrequencyMinutes = 15
	ctx.ActiveQueryCount = 4
	ctx.Displays[0].Width = 3440
	ctx.Displays[0].Height = 1440
	ctx.Displays[0].WallpaperTitle = "Water Lilies"
	ctx.Displays[0].Artist = "Claude Monet"
	ctx.Displays[0].Year = "1906"
	ctx.Displays[0].ProviderTitle = "Art Institute of Chicago"
	ctx.Displays[0].ViewURL = "https://www.artic.edu/artworks/16568"
	ctx.Displays[0].VirtualFramed = true
	ctx.Displays[0].Favorited = true
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = eng.ParseFast("put a cyberpunk 2077 wallpaper without people on display 1", false, ctx)
	}
}

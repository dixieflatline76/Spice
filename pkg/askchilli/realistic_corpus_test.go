package askchilli

import (
	"context"
	"testing"

	"github.com/dixieflatline76/Spice/v3/asset"
	"github.com/dixieflatline76/Spice/v3/pkg/i18n"
	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func realisticMultiDisplayContext() ParseContext {
	return ParseContext{
		Language:         "en",
		DefaultMonitorID: -1,
		FrequencyMinutes: 30,
		ActiveQueryCount: 5,
		FocusModeActive:  false,
		Displays: []DisplayDescriptor{
			{
				DisplayNumber:  1,
				MonitorID:      0,
				Name:           "Display 1 (Studio Ultrawide)",
				Width:          3440,
				Height:         1440,
				Primary:        true,
				Landscape:      true,
				Ultrawide:      true,
				Leftmost:       true,
				WallpaperID:    "aic_16568",
				WallpaperTitle: "Water Lilies",
				Artist:         "Claude Monet (French, 1840–1926)",
				Year:           "1906",
				ProviderID:     "ArtInstituteChicago",
				ProviderTitle:  "Art Institute of Chicago",
				ViewURL:        "https://www.artic.edu/artworks/16568",
			},
			{
				DisplayNumber:  2,
				MonitorID:      1,
				Name:           "Display 2 (LG Portrait)",
				Width:          1440,
				Height:         2560,
				Primary:        false,
				Portrait:       true,
				Rightmost:      true,
				WallpaperID:    "wh_9x8y7z",
				WallpaperTitle: "Rainy Neon Shibuya Crossing",
				Artist:         "",
				Year:           "2025",
				ProviderID:     "Wallhaven",
				ProviderTitle:  "Wallhaven",
				ViewURL:        "https://wallhaven.cc/w/9x8y7z",
			},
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
				ID:                 "Pexels",
				Title:              "Pexels",
				Aliases:            []string{"pexels"},
				Ready:              true,
				SupportsExclusions: false,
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
				ID:      "ClevelandMuseum",
				Title:   "Cleveland Museum of Art",
				Aliases: []string{"cleveland", "cma"},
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
					provider.QueryStylePhoto:      85,
					provider.QueryStyleClassicArt: 70,
				},
			},
		},
	}
}

type realisticPromptCase struct {
	lang         string
	prompt       string
	focusActive  bool
	wantAction   ActionKind
	wantDisplays []int // nil = don't assert specific displays, empty slice []int{} = assert All Displays (empty)
	wantQuery    string
	wantAnchor   string
	wantTopic    string
	wantExclude  []string
	wantProvider string
}

func TestRealisticUserCorpus_Stage1AndStage2(t *testing.T) {
	t.Cleanup(func() { i18n.SetLanguage("en") })

	var cls SemanticClassifier
	if modelFS, ok := asset.AskChilliModelFS(); ok {
		hc := NewHugotClassifier(t.TempDir(), modelFS)
		require.NoError(t, hc.Warmup())
		defer func() { _ = hc.Close() }()
		cls = hc
	}

	eng, err := NewEngine(cls)
	require.NoError(t, err)
	defer func() { _ = eng.Close() }()

	allDisplays := []int{}

	corpus := []realisticPromptCase{
		// =====================================================================
		// 1. INSPECT WALLPAPER (User's exact failure + natural conversational variants)
		// =====================================================================
		{prompt: "tell me more about the wallpaper on display 1", wantAction: ActionInspect, wantDisplays: []int{1}},
		{prompt: "tell me more about this painting", wantAction: ActionInspect, wantDisplays: allDisplays},
		{prompt: "tell me a bit about the artwork on display 1", wantAction: ActionInspect, wantDisplays: []int{1}},
		{prompt: "tell me a little more about this wallpaper", wantAction: ActionInspect, wantDisplays: allDisplays},
		{prompt: "tell me something about the picture on screen 2", wantAction: ActionInspect, wantDisplays: []int{2}},
		{prompt: "tell me everything about this image", wantAction: ActionInspect, wantDisplays: allDisplays},
		{prompt: "can you tell me more about the wallpaper on display 1?", wantAction: ActionInspect, wantDisplays: []int{1}},
		{prompt: "what can you tell me about the painting on display 1?", wantAction: ActionInspect, wantDisplays: []int{1}},
		{prompt: "what can you tell me about this?", wantAction: ActionInspect, wantDisplays: allDisplays},
		{prompt: "what do you know about this painting?", wantAction: ActionInspect, wantDisplays: allDisplays},
		{prompt: "what do you know about the wallpaper on monitor 2?", wantAction: ActionInspect, wantDisplays: []int{2}},
		{prompt: "give me more info on the wallpaper on display 1", wantAction: ActionInspect, wantDisplays: []int{1}},
		{prompt: "give me some details about this painting", wantAction: ActionInspect, wantDisplays: allDisplays},
		{prompt: "give me background info on display 1", wantAction: ActionInspect, wantDisplays: []int{1}},
		{prompt: "more info about the wallpaper on display 1", wantAction: ActionInspect, wantDisplays: []int{1}},
		{prompt: "more details on this artwork", wantAction: ActionInspect, wantDisplays: allDisplays},
		{prompt: "details about the painting on display 1", wantAction: ActionInspect, wantDisplays: []int{1}},
		{prompt: "info on display 1", wantAction: ActionInspect, wantDisplays: []int{1}},
		{prompt: "what's the story behind this painting?", wantAction: ActionInspect, wantDisplays: allDisplays},
		{prompt: "what is the story behind the artwork on display 1?", wantAction: ActionInspect, wantDisplays: []int{1}},
		{prompt: "what's the background on this image?", wantAction: ActionInspect, wantDisplays: allDisplays},
		{prompt: "what wallpaper is on display 1?", wantAction: ActionInspect, wantDisplays: []int{1}},
		{prompt: "which painting is on my main screen?", wantAction: ActionInspect, wantDisplays: []int{1}},
		{prompt: "what image is on monitor 2?", wantAction: ActionInspect, wantDisplays: []int{2}},
		{prompt: "what photo is up on display 2?", wantAction: ActionInspect, wantDisplays: []int{2}},
		{prompt: "what's on display 1 right now?", wantAction: ActionInspect, wantDisplays: []int{1}},
		{prompt: "what's currently on my second screen?", wantAction: ActionInspect, wantDisplays: []int{2}},
		{prompt: "who's the artist on display 1?", wantAction: ActionInspect, wantDisplays: []int{1}},
		{prompt: "who's the painter of this?", wantAction: ActionInspect, wantDisplays: allDisplays},
		{prompt: "who painted display 1?", wantAction: ActionInspect, wantDisplays: []int{1}},
		{prompt: "who took the photo on screen 2?", wantAction: ActionInspect, wantDisplays: []int{2}},
		{prompt: "who made the image on display 2?", wantAction: ActionInspect, wantDisplays: []int{2}},
		{prompt: "what museum is the painting on display 1 from?", wantAction: ActionInspect, wantDisplays: []int{1}},
		{prompt: "which museum did display 1 come from?", wantAction: ActionInspect, wantDisplays: []int{1}},
		{prompt: "what year was the painting on display 1 painted?", wantAction: ActionInspect, wantDisplays: []int{1}},
		{prompt: "what year is this painting from?", wantAction: ActionInspect, wantDisplays: allDisplays},
		{prompt: "what's the name of the painting on display 1?", wantAction: ActionInspect, wantDisplays: []int{1}},
		{prompt: "tell me about display 1", wantAction: ActionInspect, wantDisplays: []int{1}},
		{prompt: "tell me more about it", wantAction: ActionInspect, wantDisplays: allDisplays},
		{prompt: "tell me more about what's on display 1", wantAction: ActionInspect, wantDisplays: []int{1}},
		{prompt: "can you tell me a bit more about what's showing on screen 2?", wantAction: ActionInspect, wantDisplays: []int{2}},
		{prompt: "tell me more about the one on display 1", wantAction: ActionInspect, wantDisplays: []int{1}},
		{prompt: "whose painting is on display 1?", wantAction: ActionInspect, wantDisplays: []int{1}},
		{prompt: "whose artwork is this?", wantAction: ActionInspect, wantDisplays: allDisplays},
		{prompt: "where did you get the wallpaper on display 1?", wantAction: ActionInspect, wantDisplays: []int{1}},
		{prompt: "what resolution is the wallpaper on display 1?", wantAction: ActionInspect, wantDisplays: []int{1}},
		{prompt: "what's the title of the wallpaper on display 1?", wantAction: ActionInspect, wantDisplays: []int{1}},
		{prompt: "what's playing on my screens?", wantAction: ActionInspect, wantDisplays: allDisplays},

		// =====================================================================
		// 2. HELP & CAPABILITIES Q&A
		// =====================================================================
		{prompt: "tell me more about what you can do", wantAction: ActionHelp},
		{prompt: "what all can you do?", wantAction: ActionHelp},
		{prompt: "what things can I ask you?", wantAction: ActionHelp},
		{prompt: "show me what you can do", wantAction: ActionHelp},
		{prompt: "what commands are available?", wantAction: ActionHelp},
		{prompt: "show me some example prompts", wantAction: ActionHelp},
		{prompt: "give me some examples", wantAction: ActionHelp},
		{prompt: "how do I save a search to my rotation?", wantAction: ActionHelp, wantTopic: "search"},
		{prompt: "how can I add a topic to my rotation?", wantAction: ActionHelp, wantTopic: "search"},
		{prompt: "how do I exclude people from wallpapers?", wantAction: ActionHelp, wantTopic: "search"},
		{prompt: "what keyboard shortcuts are there?", wantAction: ActionHelp, wantTopic: "shortcuts"},
		{prompt: "how do I use the quick bar?", wantAction: ActionHelp, wantTopic: "shortcuts"},
		{prompt: "what museums can you search?", wantAction: ActionHelp, wantTopic: "sources"},
		{prompt: "where do you get wallpapers from?", wantAction: ActionHelp, wantTopic: "sources"},
		{prompt: "does ask chilli send data to the cloud?", wantAction: ActionHelp, wantTopic: "privacy"},
		{prompt: "is ask chilli completely offline?", wantAction: ActionHelp, wantTopic: "privacy"},
		{prompt: "how does virtual framing work?", wantAction: ActionHelp, wantTopic: "framing"},
		{prompt: "what does focus mode do?", wantAction: ActionHelp, wantTopic: "focus"},
		{prompt: "what sort of things can I ask?", wantAction: ActionHelp},
		{prompt: "how do I use ask chilli?", wantAction: ActionHelp},
		{prompt: "can you control multiple monitors at once?", wantAction: ActionHelp},
		{prompt: "how do I target a specific monitor?", wantAction: ActionHelp},
		{prompt: "how do I favorite a wallpaper?", wantAction: ActionHelp},

		// =====================================================================
		// 3. ROTATION & SCREEN STATUS
		// =====================================================================
		{prompt: "what's my current status?", wantAction: ActionStatus},
		{prompt: "what sources am I using?", wantAction: ActionStatus},
		{prompt: "which collections are turned on?", wantAction: ActionStatus},
		{prompt: "what's in my rotation right now?", wantAction: ActionStatus},
		{prompt: "what queries are active?", wantAction: ActionStatus},
		{prompt: "is display 2 paused?", wantAction: ActionStatus, wantDisplays: []int{2}},
		{prompt: "is my primary screen paused?", wantAction: ActionStatus, wantDisplays: []int{1}},
		{prompt: "is rotation running on display 1?", wantAction: ActionStatus, wantDisplays: []int{1}},
		{prompt: "am I in focus mode?", wantAction: ActionStatus},
		{prompt: "how often are my wallpapers changing?", wantAction: ActionStatus},
		{prompt: "when does the wallpaper change?", wantAction: ActionStatus},
		{prompt: "are my wallpapers rotating?", wantAction: ActionStatus},
		{prompt: "how long between wallpaper changes?", wantAction: ActionStatus},
		{prompt: "is spice paused?", wantAction: ActionStatus},
		{prompt: "is my vertical monitor paused?", wantAction: ActionStatus, wantDisplays: []int{2}},
		{prompt: "which museums are enabled right now?", wantAction: ActionStatus},

		// =====================================================================
		// 4. PLAYBACK CONTROLS (Next, Prev, Shuffle, Pause, Resume)
		// =====================================================================
		{prompt: "next on display 1", wantAction: ActionNext, wantDisplays: []int{1}},
		{prompt: "skip display 2", wantAction: ActionNext, wantDisplays: []int{2}},
		{prompt: "change display 1", wantAction: ActionNext, wantDisplays: []int{1}},
		{prompt: "switch monitor 2", wantAction: ActionNext, wantDisplays: []int{2}},
		{prompt: "put a new wallpaper on display 1", wantAction: ActionNext, wantDisplays: []int{1}},
		{prompt: "give me a new wallpaper on my vertical monitor", wantAction: ActionNext, wantDisplays: []int{2}},
		{prompt: "show me a different painting on display 1", wantAction: ActionNext, wantDisplays: []int{1}},
		{prompt: "pick something random for display 2", wantAction: ActionNext, wantDisplays: []int{2}},
		{prompt: "go back to the last wallpaper on display 1", wantAction: ActionPrev, wantDisplays: []int{1}},
		{prompt: "show the previous image on screen 2", wantAction: ActionPrev, wantDisplays: []int{2}},
		{prompt: "put the last wallpaper back on display 1", wantAction: ActionPrev, wantDisplays: []int{1}},
		{prompt: "mix up my wallpapers on display 1", wantAction: ActionShuffle, wantDisplays: []int{1}},
		{prompt: "randomize the rotation order", wantAction: ActionShuffle, wantDisplays: allDisplays},
		{prompt: "pause display 1", wantAction: ActionPause, wantDisplays: []int{1}},
		{prompt: "don't change display 1", wantAction: ActionPause, wantDisplays: []int{1}},
		{prompt: "keep the wallpaper on display 1", wantAction: ActionPause, wantDisplays: []int{1}},
		{prompt: "hold on to this image on screen 2", wantAction: ActionPause, wantDisplays: []int{2}},
		{prompt: "unpause display 2", wantAction: ActionResume, wantDisplays: []int{2}},
		{prompt: "unpause both screens", wantAction: ActionResume, wantDisplays: allDisplays},
		{prompt: "start rotating display 1 again", wantAction: ActionResume, wantDisplays: []int{1}},
		{prompt: "resume changing wallpapers on all screens", wantAction: ActionResume, wantDisplays: allDisplays},
		{prompt: "skip the one on display 2", wantAction: ActionNext, wantDisplays: []int{2}},
		{prompt: "swap out display 2", wantAction: ActionNext, wantDisplays: []int{2}},
		{prompt: "go back to what I just had on display 1", wantAction: ActionPrev, wantDisplays: []int{1}},
		{prompt: "keep this painting on display 1 for a while", wantAction: ActionPause, wantDisplays: []int{1}},
		{prompt: "leave display 1 alone", wantAction: ActionPause, wantDisplays: []int{1}},
		{prompt: "unfreeze both monitors", wantAction: ActionResume, wantDisplays: allDisplays},

		// =====================================================================
		// 5. FOCUS MODE
		// =====================================================================
		{prompt: "turn on focus mode", wantAction: ActionFocusOn},
		{prompt: "turn focus mode on", wantAction: ActionFocusOn},
		{prompt: "switch focus mode on", wantAction: ActionFocusOn},
		{prompt: "I'm about to share my screen", wantAction: ActionFocusOn},
		{prompt: "hide my wallpapers for a call", wantAction: ActionFocusOn},
		{prompt: "blank out both monitors", wantAction: ActionFocusOn},
		{prompt: "turn off focus mode", focusActive: true, wantAction: ActionFocusOff},
		{prompt: "turn focus mode off", focusActive: true, wantAction: ActionFocusOff},
		{prompt: "switch focus mode off", focusActive: true, wantAction: ActionFocusOff},
		{prompt: "get out of focus mode", focusActive: true, wantAction: ActionFocusOff},
		{prompt: "bring my wallpapers back", focusActive: true, wantAction: ActionFocusOff},
		{prompt: "show my desktop wallpapers again", focusActive: true, wantAction: ActionFocusOff},
		{prompt: "done sharing my screen", focusActive: true, wantAction: ActionFocusOff},

		// =====================================================================
		// 6. VIRTUAL MUSEUM FRAMING & 9-WAY SMART CROP
		// =====================================================================
		{prompt: "put a frame around display 1", wantAction: ActionFrameOn, wantDisplays: []int{1}},
		{prompt: "put a museum frame on the painting on display 1", wantAction: ActionFrameOn, wantDisplays: []int{1}},
		{prompt: "turn framing on for display 1", wantAction: ActionFrameOn, wantDisplays: []int{1}},
		{prompt: "turn on framing on display 2", wantAction: ActionFrameOn, wantDisplays: []int{2}},
		{prompt: "turn the frame on for my main screen", wantAction: ActionFrameOn, wantDisplays: []int{1}},
		{prompt: "take the frame off display 1", wantAction: ActionFrameOff, wantDisplays: []int{1}},
		{prompt: "take off the frame on display 1", wantAction: ActionFrameOff, wantDisplays: []int{1}},
		{prompt: "turn framing off on display 2", wantAction: ActionFrameOff, wantDisplays: []int{2}},
		{prompt: "turn the frame off on display 1", wantAction: ActionFrameOff, wantDisplays: []int{1}},
		{prompt: "get rid of the frame on display 1", wantAction: ActionFrameOff, wantDisplays: []int{1}},
		{prompt: "make display 1 full bleed without a frame", wantAction: ActionFrameOff, wantDisplays: []int{1}},
		{prompt: "move the crop up on display 1", wantAction: ActionCropAnchor, wantAnchor: "top", wantDisplays: []int{1}},
		{prompt: "move crop higher on monitor 2", wantAction: ActionCropAnchor, wantAnchor: "top", wantDisplays: []int{2}},
		{prompt: "pan left on display 1", wantAction: ActionCropAnchor, wantAnchor: "left", wantDisplays: []int{1}},
		{prompt: "shift the image down on screen 2", wantAction: ActionCropAnchor, wantAnchor: "bottom", wantDisplays: []int{2}},
		{prompt: "the person's head is cut off on display 1", wantAction: ActionCropAnchor, wantAnchor: "top", wantDisplays: []int{1}},
		{prompt: "her face is cut off on my vertical screen", wantAction: ActionCropAnchor, wantAnchor: "top", wantDisplays: []int{2}},
		{prompt: "center the image on display 2", wantAction: ActionCropAnchor, wantAnchor: "center", wantDisplays: []int{2}},
		{prompt: "reset crop to automatic on display 1", wantAction: ActionCropAnchor, wantAnchor: "auto", wantDisplays: []int{1}},
		{prompt: "frame the painting on display 1", wantAction: ActionFrameOn, wantDisplays: []int{1}},
		{prompt: "put display 2 in a museum frame", wantAction: ActionFrameOn, wantDisplays: []int{2}},
		{prompt: "remove framing from display 1", wantAction: ActionFrameOff, wantDisplays: []int{1}},
		{prompt: "without a frame on display 1", wantAction: ActionFrameOff, wantDisplays: []int{1}},
		{prompt: "no frame on display 2", wantAction: ActionFrameOff, wantDisplays: []int{2}},
		{prompt: "nudge the crop to the right on display 1", wantAction: ActionCropAnchor, wantAnchor: "right", wantDisplays: []int{1}},
		{prompt: "move the image slightly up on display 2", wantAction: ActionCropAnchor, wantAnchor: "top", wantDisplays: []int{2}},
		{prompt: "their heads are cut off on display 1", wantAction: ActionCropAnchor, wantAnchor: "top", wantDisplays: []int{1}},

		// =====================================================================
		// 7. FAVORITES, BLOCKING, OPEN SOURCE & PREFERENCES
		// =====================================================================
		{prompt: "add the wallpaper on display 1 to my favorites", wantAction: ActionFavoriteAdd, wantDisplays: []int{1}},
		{prompt: "save the painting on display 1 to favorites", wantAction: ActionFavoriteAdd, wantDisplays: []int{1}},
		{prompt: "add display 1 to favorites", wantAction: ActionFavoriteAdd, wantDisplays: []int{1}},
		{prompt: "heart the image on screen 2", wantAction: ActionFavoriteAdd, wantDisplays: []int{2}},
		{prompt: "I love the painting on display 1", wantAction: ActionFavoriteAdd, wantDisplays: []int{1}},
		{prompt: "remove the wallpaper on display 1 from my favorites", wantAction: ActionFavoriteRemove, wantDisplays: []int{1}},
		{prompt: "remove display 1 from favorites", wantAction: ActionFavoriteRemove, wantDisplays: []int{1}},
		{prompt: "take the image on screen 2 out of favorites", wantAction: ActionFavoriteRemove, wantDisplays: []int{2}},
		{prompt: "unfavorite display 1", wantAction: ActionFavoriteRemove, wantDisplays: []int{1}},
		{prompt: "block the wallpaper on display 2", wantAction: ActionBlock, wantDisplays: []int{2}},
		{prompt: "never show the image on display 2 again", wantAction: ActionBlock, wantDisplays: []int{2}},
		{prompt: "get rid of the image on screen 2", wantAction: ActionBlock, wantDisplays: []int{2}},
		{prompt: "I don't want to see the wallpaper on display 2 anymore", wantAction: ActionBlock, wantDisplays: []int{2}},
		{prompt: "open the source link for display 1", wantAction: ActionOpenSource, wantDisplays: []int{1}},
		{prompt: "open the webpage for the painting on display 1", wantAction: ActionOpenSource, wantDisplays: []int{1}},
		{prompt: "open the painting on display 1 in my browser", wantAction: ActionOpenSource, wantDisplays: []int{1}},
		{prompt: "open display 1 in browser", wantAction: ActionOpenSource, wantDisplays: []int{1}},
		{prompt: "show me the museum page for display 1", wantAction: ActionOpenSource, wantDisplays: []int{1}},
		{prompt: "delete display 2's wallpaper", wantAction: ActionBlock, wantDisplays: []int{2}},
		{prompt: "open preferences", wantAction: ActionOpenPrefs},
		{prompt: "open spice settings", wantAction: ActionOpenPrefs},
		{prompt: "change how often my wallpapers rotate", wantAction: ActionOpenPrefs},
		{prompt: "save display 1 as a favorite", wantAction: ActionFavoriteAdd, wantDisplays: []int{1}},
		{prompt: "bookmark the painting on display 1", wantAction: ActionFavoriteAdd, wantDisplays: []int{1}},
		{prompt: "trash the one on display 2", wantAction: ActionBlock, wantDisplays: []int{2}},
		{prompt: "take me to the source page for display 1", wantAction: ActionOpenSource, wantDisplays: []int{1}},
		{prompt: "nuke this ugly picture on display 2", wantAction: ActionBlock, wantDisplays: []int{2}},
		{prompt: "discard the image on display 2", wantAction: ActionBlock, wantDisplays: []int{2}},

		// =====================================================================
		// 8. CONTEXT-AWARE ANAPHORA (More by artist, similar, from museum)
		// =====================================================================
		{prompt: "more by this artist", wantAction: ActionShowNow, wantQuery: "Claude Monet"},
		{prompt: "show me more paintings by the artist on display 1", wantAction: ActionShowNow, wantQuery: "Claude Monet", wantDisplays: []int{1}},
		{prompt: "find more art by whoever painted display 1", wantAction: ActionShowNow, wantQuery: "Claude Monet", wantDisplays: []int{1}},
		{prompt: "find more art by whoever painted display 1 without people", wantAction: ActionShowNow, wantQuery: "Claude Monet", wantExclude: []string{"people"}, wantDisplays: []int{1}},
		{prompt: "more from the same painter on display 1", wantAction: ActionShowNow, wantQuery: "Claude Monet", wantDisplays: []int{1}},
		{prompt: "add more by this artist to my rotation", wantAction: ActionAddQuery, wantQuery: "Claude Monet"},
		{prompt: "more by this artist in my rotation", wantAction: ActionAddQuery, wantQuery: "Claude Monet"},
		{prompt: "show me more like the wallpaper on display 2", wantAction: ActionShowNow, wantQuery: "Rainy Neon Shibuya Crossing", wantDisplays: []int{2}},
		{prompt: "find something similar to display 1", wantAction: ActionShowNow, wantQuery: "Claude Monet", wantDisplays: []int{1}},
		{prompt: "more paintings like the one on display 1", wantAction: ActionShowNow, wantQuery: "Claude Monet", wantDisplays: []int{1}},
		{prompt: "more artworks from this museum", wantAction: ActionShowNow, wantProvider: "artic", wantQuery: "Claude Monet"},
		{prompt: "another painting from the same museum on display 1", wantAction: ActionShowNow, wantProvider: "artic", wantQuery: "Claude Monet", wantDisplays: []int{1}},

		// =====================================================================
		// 9. NATURAL SEARCH, ADD TO ROTATION & NEGATIVE EXCLUSIONS
		// =====================================================================
		{prompt: "can you put a moody rainy cyberpunk street without people on display 2?", wantAction: ActionShowNow, wantQuery: "moody rainy cyberpunk street", wantExclude: []string{"people"}, wantDisplays: []int{2}},
		{prompt: "cyberpunk street without any people on display 2", wantAction: ActionShowNow, wantQuery: "cyberpunk street", wantExclude: []string{"people"}, wantDisplays: []int{2}},
		{prompt: "I'd love to see Claude Monet water lilies on my ultrawide", wantAction: ActionShowNow, wantQuery: "Claude Monet water lilies", wantDisplays: []int{1}},
		{prompt: "find some misty Norwegian fjords photography for display 1", wantAction: ActionShowNow, wantQuery: "misty Norwegian fjords photography", wantDisplays: []int{1}},
		{prompt: "add Japanese ukiyo-e woodblock prints to my rotation", wantAction: ActionAddQuery, wantQuery: "Japanese ukiyo-e woodblock prints"},
		{prompt: "keep rotating space nebula wallpapers on display 2", wantAction: ActionAddQuery, wantQuery: "space nebula", wantDisplays: []int{2}},
		{prompt: "save autumn forest landscapes without people or text to my rotation", wantAction: ActionAddQuery, wantQuery: "autumn forest landscapes", wantExclude: []string{"people", "text"}},

		// =====================================================================
		// 10. FALSE-POSITIVE COLLISION GUARDS (Must stay ActionShowNow!)
		// =====================================================================
		{prompt: "Mount Rushmore national park", wantAction: ActionShowNow, wantQuery: "Mount Rushmore national park"},
		{prompt: "William Tell painting", wantAction: ActionShowNow},
		{prompt: "Toy Story wallpaper on display 1", wantAction: ActionShowNow, wantQuery: "Toy Story", wantDisplays: []int{1}},
		{prompt: "Blade Runner 2049 on display 2", wantAction: ActionShowNow, wantQuery: "Blade Runner 2049", wantDisplays: []int{2}},
		{prompt: "A Frame cabin in the woods", wantAction: ActionShowNow, wantQuery: "Frame cabin in the woods"},
		{prompt: "Ford Focus rally car", wantAction: ActionShowNow, wantQuery: "Ford Focus rally car"},
		{prompt: "Starry Night by Van Gogh", wantAction: ActionShowNow},
		{prompt: "The Last Supper painting", wantAction: ActionShowNow},
		{prompt: "Back to the Future DeLorean", wantAction: ActionShowNow, wantQuery: "Back to the Future DeLorean"},
		{prompt: "Heart of the Dolomites", wantAction: ActionShowNow, wantQuery: "Heart of the Dolomites"},
		{prompt: "Block Island lighthouse", wantAction: ActionShowNow, wantQuery: "Block Island lighthouse"},

		// =====================================================================
		// 11. MULTILINGUAL CONVERSATIONAL INSPECT ("tell me more about the wallpaper on display 1")
		// =====================================================================
		{lang: "de", prompt: "erzähl mir mehr über das Hintergrundbild auf Bildschirm 1", wantAction: ActionInspect, wantDisplays: []int{1}},
		{lang: "de", prompt: "was kannst du mir über dieses Gemälde sagen?", wantAction: ActionInspect, wantDisplays: allDisplays},
		{lang: "de", prompt: "welches Bild ist auf Monitor 2?", wantAction: ActionInspect, wantDisplays: []int{2}},
		{lang: "es", prompt: "cuéntame más sobre el fondo en la pantalla 1", wantAction: ActionInspect, wantDisplays: []int{1}},
		{lang: "es", prompt: "háblame de esta pintura", wantAction: ActionInspect, wantDisplays: allDisplays},
		{lang: "es", prompt: "¿qué imagen hay en el monitor 2?", wantAction: ActionInspect, wantDisplays: []int{2}},
		{lang: "fr", prompt: "dis-m'en plus sur le fond d'écran sur l'écran 1", wantAction: ActionInspect, wantDisplays: []int{1}},
		{lang: "fr", prompt: "parle-moi de ce tableau", wantAction: ActionInspect, wantDisplays: allDisplays},
		{lang: "fr", prompt: "quelle image est sur le moniteur 2 ?", wantAction: ActionInspect, wantDisplays: []int{2}},
		{lang: "it", prompt: "dimmi di più sullo sfondo sullo schermo 1", wantAction: ActionInspect, wantDisplays: []int{1}},
		{lang: "it", prompt: "parlami di questo dipinto", wantAction: ActionInspect, wantDisplays: allDisplays},
		{lang: "it", prompt: "che immagine c'è sul monitor 2?", wantAction: ActionInspect, wantDisplays: []int{2}},
		{lang: "pt", prompt: "conte-me mais sobre o papel de parede no monitor 1", wantAction: ActionInspect, wantDisplays: []int{1}},
		{lang: "pt", prompt: "me fale mais sobre este quadro", wantAction: ActionInspect, wantDisplays: allDisplays},
		{lang: "pt", prompt: "qual imagem está na tela 2?", wantAction: ActionInspect, wantDisplays: []int{2}},
		{lang: "ja", prompt: "ディスプレイ1の壁紙についてもっと教えて", wantAction: ActionInspect, wantDisplays: []int{1}},
		{lang: "ja", prompt: "この絵について詳しく教えて", wantAction: ActionInspect, wantDisplays: allDisplays},
		{lang: "ja", prompt: "モニター2の壁紙は何ですか？", wantAction: ActionInspect, wantDisplays: []int{2}},
		{lang: "ru", prompt: "расскажи подробнее об обоях на дисплее 1", wantAction: ActionInspect, wantDisplays: []int{1}},
		{lang: "ru", prompt: "расскажи больше об этой картине", wantAction: ActionInspect, wantDisplays: allDisplays},
		{lang: "ru", prompt: "какие обои сейчас на экране 2?", wantAction: ActionInspect, wantDisplays: []int{2}},
		{lang: "uk", prompt: "розкажи детальніше про шпалери на дисплеї 1", wantAction: ActionInspect, wantDisplays: []int{1}},
		{lang: "uk", prompt: "розкажи більше про цю картину", wantAction: ActionInspect, wantDisplays: allDisplays},
		{lang: "uk", prompt: "які шпалери зараз на екрані 2?", wantAction: ActionInspect, wantDisplays: []int{2}},
		{lang: "zh", prompt: "告诉我更多关于显示器1壁纸的信息", wantAction: ActionInspect, wantDisplays: []int{1}},
		{lang: "zh", prompt: "详细介绍一下这幅画", wantAction: ActionInspect, wantDisplays: allDisplays},
		{lang: "zh", prompt: "屏幕2上是什么壁纸？", wantAction: ActionInspect, wantDisplays: []int{2}},
		{lang: "zh-Hant", prompt: "告訴我更多關於顯示器1桌布的資訊", wantAction: ActionInspect, wantDisplays: []int{1}},
		{lang: "zh-Hant", prompt: "詳細介紹一下這幅畫", wantAction: ActionInspect, wantDisplays: allDisplays},
		{lang: "zh-Hant", prompt: "螢幕2上是什麼桌布？", wantAction: ActionInspect, wantDisplays: []int{2}},
	}

	failures := 0
	for _, tc := range corpus {
		lang := tc.lang
		if lang == "" {
			lang = "en"
		}
		i18n.SetLanguage(lang)
		pCtx := realisticMultiDisplayContext()
		pCtx.Language = lang
		pCtx.FocusModeActive = tc.focusActive

		fast := eng.ParseFast(tc.prompt, false, pCtx)
		final := eng.RefineSemantic(context.Background(), fast, pCtx)

		if final.Error != "" || len(final.Clauses) != 1 {
			failures++
			t.Errorf("[%s] %q -> unexpected error=%q clauses=%d (fastAction=%v fastErr=%q)",
				lang, tc.prompt, final.Error, len(final.Clauses),
				firstClauseAction(fast), fast.Error)
			continue
		}

		got := final.Clauses[0]
		if got.Action != tc.wantAction {
			failures++
			t.Errorf("[%s] %q -> action=%q (query=%q), want %q (fastAction=%q)",
				lang, tc.prompt, got.Action, got.Query, tc.wantAction, fast.Clauses[0].Action)
			continue
		}
		if tc.wantDisplays != nil {
			if len(tc.wantDisplays) == 0 {
				if len(got.Displays) != 0 {
					failures++
					t.Errorf("[%s] %q -> displays=%v, want All Displays ([])", lang, tc.prompt, got.Displays)
				}
			} else if !assert.ObjectsAreEqual(tc.wantDisplays, got.Displays) {
				failures++
				t.Errorf("[%s] %q -> displays=%v, want %v", lang, tc.prompt, got.Displays, tc.wantDisplays)
			}
		}
		if tc.wantQuery != "" && got.Query != tc.wantQuery {
			failures++
			t.Errorf("[%s] %q -> query=%q, want %q", lang, tc.prompt, got.Query, tc.wantQuery)
		}
		if tc.wantAnchor != "" && got.Anchor != tc.wantAnchor {
			failures++
			t.Errorf("[%s] %q -> anchor=%q, want %q", lang, tc.prompt, got.Anchor, tc.wantAnchor)
		}
		if tc.wantTopic != "" && got.HelpTopic != tc.wantTopic {
			failures++
			t.Errorf("[%s] %q -> helpTopic=%q, want %q", lang, tc.prompt, got.HelpTopic, tc.wantTopic)
		}
		if tc.wantProvider != "" && got.Provider != tc.wantProvider {
			failures++
			t.Errorf("[%s] %q -> provider=%q, want %q", lang, tc.prompt, got.Provider, tc.wantProvider)
		}
		if tc.wantExclude != nil && !assert.ObjectsAreEqual(tc.wantExclude, got.Exclude) {
			failures++
			t.Errorf("[%s] %q -> exclude=%v, want %v", lang, tc.prompt, got.Exclude, tc.wantExclude)
		}
	}
	if failures > 0 {
		t.Logf("Total realistic corpus failures: %d / %d", failures, len(corpus))
	}

	// Compound multi-monitor prompts
	compoundCases := []struct {
		prompt      string
		wantActions []ActionKind
		wantDisp0   []int
		wantDisp1   []int
	}{
		{
			prompt:      "pause display 1 and put misty forest without people on display 2",
			wantActions: []ActionKind{ActionPause, ActionShowNow},
			wantDisp0:   []int{1},
			wantDisp1:   []int{2},
		},
		{
			prompt:      "put Monet water lilies on display 1 and skip display 2",
			wantActions: []ActionKind{ActionShowNow, ActionNext},
			wantDisp0:   []int{1},
			wantDisp1:   []int{2},
		},
		{
			prompt:      "frame display 1 and unframe display 2",
			wantActions: []ActionKind{ActionFrameOn, ActionFrameOff},
			wantDisp0:   []int{1},
			wantDisp1:   []int{2},
		},
	}
	i18n.SetLanguage("en")
	enCtx := realisticMultiDisplayContext()
	for _, cc := range compoundCases {
		plan := eng.RefineSemantic(context.Background(), eng.ParseFast(cc.prompt, false, enCtx), enCtx)
		require.Empty(t, plan.Error, cc.prompt)
		require.Len(t, plan.Clauses, 2, cc.prompt)
		assert.Equal(t, cc.wantActions[0], plan.Clauses[0].Action, cc.prompt)
		assert.Equal(t, cc.wantActions[1], plan.Clauses[1].Action, cc.prompt)
		assert.Equal(t, cc.wantDisp0, plan.Clauses[0].Displays, cc.prompt)
		assert.Equal(t, cc.wantDisp1, plan.Clauses[1].Displays, cc.prompt)
	}

	// Stage-2 out-of-grammar semantic paraphrases (Full Edition ONNX model)
	if cls != nil {
		semanticCases := []struct {
			prompt       string
			wantAction   ActionKind
			wantDisplays []int
		}{
			{prompt: "eliminate this unwanted background on display 2", wantAction: ActionBlock, wantDisplays: []int{2}},
			{prompt: "keep and save this picture in favorites on display 1", wantAction: ActionFavoriteAdd, wantDisplays: []int{1}},
			{prompt: "which artist painted the canvas on display 1?", wantAction: ActionInspect, wantDisplays: []int{1}},
		}
		for _, sc := range semanticCases {
			fast := eng.ParseFast(sc.prompt, false, enCtx)
			require.True(t, fast.Clauses[0].ImplicitSearch, "expected %q to exercise Stage-2 semantic promotion", sc.prompt)
			refined := eng.RefineSemantic(context.Background(), fast, enCtx)
			require.Empty(t, refined.Error, sc.prompt)
			require.Len(t, refined.Clauses, 1, sc.prompt)
			assert.Equal(t, sc.wantAction, refined.Clauses[0].Action, "prompt=%q fast=%q", sc.prompt, fast.Clauses[0].Action)
			assert.Equal(t, sc.wantDisplays, refined.Clauses[0].Displays, sc.prompt)
		}
	}
}

func firstClauseAction(p CommandPlan) ActionKind {
	if len(p.Clauses) == 0 {
		return ActionUnknown
	}
	return p.Clauses[0].Action
}

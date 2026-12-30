package askchilli

import (
	"context"
	"errors"
	"testing"

	"github.com/bytectlgo/hassil/pkg/models"
	"github.com/bytectlgo/hassil/pkg/recognize"
	"github.com/dixieflatline76/Spice/v3/pkg/i18n"
	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubSemanticClassifier struct {
	fn     func(ctx context.Context, text string) (SemanticScores, error)
	closed bool
}

func (s *stubSemanticClassifier) Classify(ctx context.Context, text string) (SemanticScores, error) {
	if s.fn == nil {
		return SemanticScores{}, nil
	}
	return s.fn(ctx, text)
}

func (s *stubSemanticClassifier) Close() error {
	s.closed = true
	return nil
}

func TestEngine_RefineSemantic(t *testing.T) {
	ctx := sampleParseContext()

	t.Run("fuzzy control intent promotion preserves extracted display", func(t *testing.T) {
		cls := &stubSemanticClassifier{
			fn: func(_ context.Context, text string) (SemanticScores, error) {
				assert.Equal(t, "purge this image", text)
				return SemanticScores{
					Intent:       ActionBlock,
					IntentScore:  0.84,
					IntentMargin: 0.19,
				}, nil
			},
		}
		eng, err := NewEngine(cls)
		require.NoError(t, err)
		defer func() { _ = eng.Close() }()

		fast := eng.ParseFast("purge this image on display 2", false, ctx)
		require.True(t, fast.NeedsSemanticRefinement())
		refined := eng.RefineSemantic(context.Background(), fast, ctx)
		require.Len(t, refined.Clauses, 1)
		assert.Equal(t, ActionBlock, refined.Clauses[0].Action)
		assert.Equal(t, []int{2}, refined.Clauses[0].Displays)
		assert.Empty(t, refined.Clauses[0].Query)
		assert.True(t, refined.Clauses[0].SemanticRefined)
		assert.Equal(t, MoodAha, refined.Mood)
	})

	t.Run("positional protection keeps explicit show verb as search", func(t *testing.T) {
		calledForIntent := false
		cls := &stubSemanticClassifier{
			fn: func(_ context.Context, text string) (SemanticScores, error) {
				calledForIntent = true
				return SemanticScores{
					Intent:       ActionNext,
					IntentScore:  0.95,
					IntentMargin: 0.40,
					Style:        provider.QueryStyleClassicArt,
					StyleScore:   0.75,
					StyleMargin:  0.18,
				}, nil
			},
		}
		eng, err := NewEngine(cls)
		require.NoError(t, err)

		fast := eng.ParseFast("put lanterns next to the diner on display 1", false, ctx)
		refined := eng.RefineSemantic(context.Background(), fast, ctx)
		assert.True(t, calledForIntent)
		require.Len(t, refined.Clauses, 1)
		assert.Equal(t, ActionShowNow, refined.Clauses[0].Action)
		assert.Equal(t, "lanterns next to the diner", refined.Clauses[0].Query)
		assert.Equal(t, provider.QueryStyleClassicArt, refined.Clauses[0].Style)
	})

	t.Run("quoted subject skips semantic refinement entirely", func(t *testing.T) {
		called := false
		cls := &stubSemanticClassifier{
			fn: func(_ context.Context, _ string) (SemanticScores, error) {
				called = true
				return SemanticScores{Intent: ActionPause, IntentScore: 0.99, IntentMargin: 0.5}, nil
			},
		}
		eng, err := NewEngine(cls)
		require.NoError(t, err)

		fast := eng.ParseFast(`"pause cafe"`, false, ctx)
		assert.False(t, fast.NeedsSemanticRefinement())
		refined := eng.RefineSemantic(context.Background(), fast, ctx)
		assert.False(t, called)
		assert.Equal(t, ActionShowNow, refined.Clauses[0].Action)
		assert.Equal(t, "pause cafe", refined.Clauses[0].Query)
	})

	t.Run("zero-shot style inference sets classic_art on bare unseen artist query", func(t *testing.T) {
		cls := &stubSemanticClassifier{
			fn: func(_ context.Context, text string) (SemanticScores, error) {
				assert.Equal(t, "jean leon gerome desert", text)
				return SemanticScores{
					Style:       provider.QueryStyleClassicArt,
					StyleScore:  0.68,
					StyleMargin: 0.12,
				}, nil
			},
		}
		eng, err := NewEngine(cls)
		require.NoError(t, err)

		fast := eng.ParseFast("jean leon gerome desert", false, ctx)
		refined := eng.RefineSemantic(context.Background(), fast, ctx)
		require.Len(t, refined.Clauses, 1)
		assert.Equal(t, ActionShowNow, refined.Clauses[0].Action)
		assert.Equal(t, provider.QueryStyleClassicArt, refined.Clauses[0].Style)
		assert.True(t, refined.Clauses[0].SemanticRefined)
	})

	t.Run("classifier error gracefully preserves stage 1 plan", func(t *testing.T) {
		cls := &stubSemanticClassifier{
			fn: func(_ context.Context, _ string) (SemanticScores, error) {
				return SemanticScores{}, errors.New("onnx runtime busy")
			},
		}
		eng, err := NewEngine(cls)
		require.NoError(t, err)

		fast := eng.ParseFast("jean leon gerome desert", false, ctx)
		refined := eng.RefineSemantic(context.Background(), fast, ctx)
		assert.Equal(t, ActionShowNow, refined.Clauses[0].Action)
		assert.Equal(t, "jean leon gerome desert", refined.Clauses[0].Query)
		assert.Equal(t, MoodAha, refined.Mood)
	})

	t.Run("canceled context returns stage 1 plan immediately", func(t *testing.T) {
		called := false
		cls := &stubSemanticClassifier{
			fn: func(_ context.Context, _ string) (SemanticScores, error) {
				called = true
				return SemanticScores{}, nil
			},
		}
		eng, err := NewEngine(cls)
		require.NoError(t, err)

		cctx, cancel := context.WithCancel(context.Background())
		cancel()
		fast := eng.ParseFast("jean leon gerome desert", false, ctx)
		refined := eng.RefineSemantic(cctx, fast, ctx)
		assert.False(t, called)
		assert.Equal(t, fast.Clauses, refined.Clauses)
	})

	t.Run("fuzzy promotion enforces focus mode and single display defaults", func(t *testing.T) {
		cls := &stubSemanticClassifier{
			fn: func(_ context.Context, _ string) (SemanticScores, error) {
				return SemanticScores{
					Intent:       ActionFavoriteAdd,
					IntentScore:  0.88,
					IntentMargin: 0.25,
				}, nil
			},
		}
		eng, err := NewEngine(cls)
		require.NoError(t, err)

		fast := eng.ParseFast("treasure this artwork forever", false, ctx)
		refined := eng.RefineSemantic(context.Background(), fast, ctx)
		assert.Equal(t, ActionFavoriteAdd, refined.Clauses[0].Action)
		assert.Equal(t, []int{1}, refined.Clauses[0].Displays)
		assert.Equal(t, MoodAha, refined.Mood)

		clsOff := &stubSemanticClassifier{
			fn: func(_ context.Context, _ string) (SemanticScores, error) {
				return SemanticScores{
					Intent:       ActionFocusOff,
					IntentScore:  0.90,
					IntentMargin: 0.30,
				}, nil
			},
		}
		engOff, err := NewEngine(clsOff)
		require.NoError(t, err)
		focusCtx := ctx
		focusCtx.FocusModeActive = true
		fastOff := engOff.ParseFast("restore normal desktop", false, focusCtx)
		refinedOff := engOff.RefineSemantic(context.Background(), fastOff, focusCtx)
		assert.Equal(t, ActionFocusOff, refinedOff.Clauses[0].Action)
		assert.Equal(t, MoodAha, refinedOff.Mood)
		assert.Empty(t, refinedOff.Error)

		mixedPlan := CommandPlan{
			Clauses: []ParsedClause{
				{Action: ActionShowNow, QuotedSubject: true, Query: "pause cafe"},
				{Action: ActionNext},
				{Action: ActionShowNow, ImplicitSearch: true, Query: "restore normal desktop"},
			},
		}
		refinedMixed := engOff.RefineSemantic(context.Background(), mixedPlan, focusCtx)
		assert.Equal(t, ActionFocusOff, refinedMixed.Clauses[2].Action)
	})

	t.Run("compound plan runs refinement per clause and closes classifier", func(t *testing.T) {
		cls := &stubSemanticClassifier{
			fn: func(_ context.Context, text string) (SemanticScores, error) {
				if text == "jean leon gerome" {
					return SemanticScores{Style: provider.QueryStyleClassicArt, StyleScore: 0.72, StyleMargin: 0.15}, nil
				}
				return SemanticScores{Style: provider.QueryStyleDigitalArt, StyleScore: 0.70, StyleMargin: 0.14}, nil
			},
		}
		eng, err := NewEngine(cls)
		require.NoError(t, err)

		fast := eng.ParseFast("jean leon gerome on display 1 and holographic starship on display 2", false, ctx)
		require.Len(t, fast.Clauses, 2)
		refined := eng.RefineSemantic(context.Background(), fast, ctx)
		assert.Equal(t, provider.QueryStyleClassicArt, refined.Clauses[0].Style)
		assert.Equal(t, provider.QueryStyleDigitalArt, refined.Clauses[1].Style)
		assert.NoError(t, eng.Close())
		assert.True(t, cls.closed)
	})
}

func TestAskChilli_EdgeCasesAndHelpersCoverage(t *testing.T) {
	ctx := sampleParseContext()

	// Mood String & Provider CanonicalSlug
	assert.Equal(t, "idle", MoodIdle.String())
	assert.Equal(t, "thinking", MoodThinking.String())
	assert.Equal(t, "aha", MoodAha.String())
	assert.Equal(t, "confused", MoodConfused.String())
	assert.Equal(t, "idle", ChilliMood(99).String())
	assert.Equal(t, "CustomID", ProviderDescriptor{ID: "CustomID"}.CanonicalSlug())
	assert.Equal(t, "slug", ProviderDescriptor{ID: "CustomID", Aliases: []string{"slug"}}.CanonicalSlug())

	// CommandPlan Executable & NeedsSemanticRefinement edge cases
	assert.False(t, (CommandPlan{}).Executable())
	assert.False(t, (CommandPlan{Clauses: []ParsedClause{{Action: ActionUnknown}}}).Executable())
	assert.False(t, (CommandPlan{Clauses: []ParsedClause{{Action: ActionShowNow, Query: ""}}}).Executable())
	assert.False(t, (CommandPlan{}).NeedsSemanticRefinement())
	assert.False(t, (CommandPlan{Clauses: []ParsedClause{{Action: ActionNext, Error: "err"}}}).NeedsSemanticRefinement())

	// Clause splitting edge cases (provider alias anchor + empty clause guard)
	assert.False(t, clauseHasAnchorOrCommand("   ", ctx, localeLexicon{}))
	assert.True(t, clauseHasAnchorOrCommand("monet from chicago", ctx, localeLexicon{}))
	assert.Equal(t, []string{"monet from chicago", "forest from wallhaven"}, SplitClauses("monet from chicago and forest from wallhaven", ctx))
	assert.Equal(t, []string{"next"}, SplitClauses("next ; ", ctx))

	// Grammar YAML error paths
	_, err := newHassilEngineFromYAML([]byte(":::invalid: [yaml"), searchGrammarYAML)
	assert.Error(t, err)
	_, err = newHassilEngineFromYAML(controlGrammarYAML, []byte(":::invalid: [yaml"))
	assert.Error(t, err)
	_, err = newHassilEngineFromAllYAML(controlGrammarYAML, searchGrammarYAML, []byte(":::invalid: [yaml"))
	assert.Error(t, err)
	assert.Empty(t, buildKnownStylesMap([]byte(":::invalid: [yaml")))
	assert.Empty(t, buildKnownStylesMap([]byte("lists:\n  known_subject:\n    values:\n      - in: \"(x)\"\n        out: \"\"\n")))
	_, err = newEngineWithYAML([]byte(":::invalid: [yaml"), searchGrammarYAML, nil)
	assert.Error(t, err)

	// Nil engine / nil classifier Close
	var nilEng *Engine
	assert.NoError(t, nilEng.Close())
	engNilCls, err := NewEngine(nil)
	require.NoError(t, err)
	assert.NoError(t, engNilCls.Close())

	// Display resolution edge cases
	noPrimaryCtx := ParseContext{
		Displays: []DisplayDescriptor{{DisplayNumber: 1, MonitorID: 0, Primary: false}},
	}
	d, derr := resolveDisplaySlot("", ActionFavoriteAdd, noPrimaryCtx)
	assert.Empty(t, derr)
	assert.Equal(t, []int{1}, d)
	d, derr = resolveDisplaySlot("primary", ActionNext, noPrimaryCtx)
	assert.Empty(t, derr)
	assert.Equal(t, []int{1}, d)
	_, derr = resolveDisplaySlot("primary", ActionNext, ParseContext{})
	assert.Contains(t, derr, "No displays")
	_, derr = resolveDisplaySlot("num:0", ActionNext, ctx)
	assert.Contains(t, derr, "Invalid")
	d, derr = resolveDisplaySlot("unknown_val", ActionNext, ctx)
	assert.Empty(t, derr)
	assert.Nil(t, d)

	// Provider lookup miss & quoted/exclusion/style/entity edge cases
	_, ok := findProviderBySlug("nonexistent", ctx.Providers)
	assert.False(t, ok)
	_, _, ok = extractQuotedSubject(`"unclosed quote`)
	assert.False(t, ok)
	_, _, ok = extractQuotedSubject(`"   "`)
	assert.False(t, ok)

	cleaned, excl := extractExclusions("cyberpunk without people, cars or people -text -text", "en")
	assert.Equal(t, "cyberpunk", cleaned)
	assert.Equal(t, []string{"people", "cars", "text"}, excl)

	q, st, exp := cleanQueryAndExtractStyle("   ")
	assert.Empty(t, q)
	assert.Equal(t, provider.QueryStyleAuto, st)
	assert.False(t, exp)
	q, st, exp = cleanQueryAndExtractStyle("a photo of dolomites")
	assert.Equal(t, "dolomites", q)
	assert.Equal(t, provider.QueryStylePhoto, st)
	assert.True(t, exp)
	q, st, exp = cleanQueryAndExtractStyle("studio ghibli anime")
	assert.Equal(t, "studio ghibli anime", q)
	assert.Equal(t, provider.QueryStyleAnime, st)
	assert.True(t, exp)

	assert.Empty(t, entityString(nil, "x"))
	assert.Empty(t, entityString(&recognize.RecognizeResult{Entities: map[string]*models.MatchEntity{}}, "x"))
	assert.Equal(t, "raw-text", entityString(&recognize.RecognizeResult{
		Entities: map[string]*models.MatchEntity{"x": {Name: "x", Text: "raw-text"}},
	}, "x"))

	// Empty search query after filler stripping produces MoodConfused
	emptySearch := engNilCls.ParseFast("show wallpaper", false, ctx)
	assert.Equal(t, MoodConfused, emptySearch.Mood)
	assert.Contains(t, emptySearch.Error, "topic")

	// Conversational wrapper, question guardrail & fallback slot extraction edge cases
	assert.Empty(t, stripConversationalWrappers("   ", "en"))
	assert.Equal(t, "cyberpunk 2077", stripConversationalWrappers("hey chilli, can you please cyberpunk 2077 right now?", "en"))
	assert.False(t, isUnrecognizedQuestion(`"what is art?"`, "what is art", false, true, "en"))
	assert.False(t, isUnrecognizedQuestion("put cyberpunk?", "cyberpunk", true, false, "en"))
	assert.True(t, isUnrecognizedQuestion("coffee?", "coffee", false, false, "en"))
	assert.False(t, isUnrecognizedQuestion("monet water lilies", "monet water lilies", false, false, "en"))
	assert.Equal(t, "primary", mapDisplayPhraseToSlot("main screen"))
	assert.Equal(t, "portrait", mapDisplayPhraseToSlot("vertical monitor"))
	assert.Equal(t, "ultrawide", mapDisplayPhraseToSlot("ultrawide monitor"))
	assert.Equal(t, "landscape", mapDisplayPhraseToSlot("horizontal screen"))
	assert.Equal(t, "left", mapDisplayPhraseToSlot("left monitor"))
	assert.Equal(t, "right", mapDisplayPhraseToSlot("right screen"))
	assert.Equal(t, "all", mapDisplayPhraseToSlot("all displays"))
	assert.Equal(t, "num:3", mapDisplayPhraseToSlot("display #3"))
	assert.Equal(t, "num:2", mapDisplayPhraseToSlot("second screen"))
	assert.Empty(t, mapDisplayPhraseToSlot("nowhere"))

	// Zero-regex-compile prepositional provider extractor edge cases
	cEmpty, sEmpty := extractPrepositionalProvider("", ctx.Providers, "en")
	assert.Empty(t, cEmpty)
	assert.Empty(t, sEmpty)
	cNoProv, sNoProv := extractPrepositionalProvider("from wallhaven", nil, "en")
	assert.Equal(t, "from wallhaven", cNoProv)
	assert.Empty(t, sNoProv)
	cPartial, sPartial := extractPrepositionalProvider("from wallhavenish", ctx.Providers, "en")
	assert.Equal(t, "from wallhavenish", cPartial)
	assert.Empty(t, sPartial)
	cThe, sThe := extractPrepositionalProvider("water lilies from the art institute", ctx.Providers, "en")
	assert.Equal(t, "water lilies", cThe)
	assert.Equal(t, "artic", sThe)

	// Read-only answer cards, compound whispers, and Stage-2 promotion from question guardrail
	assert.True(t, ActionHelp.IsReadOnlyAnswer())
	assert.False(t, ActionShowNow.IsReadOnlyAnswer())
	assert.NotEmpty(t, IdleWhisper())

	inspectEmpty := engNilCls.ParseFast("who painted this?", false, ParseContext{})
	require.NotNil(t, inspectEmpty.Answer)
	assert.Contains(t, inspectEmpty.Answer.Heading, "No active display")
	assert.Nil(t, BuildAnswerCard(CommandPlan{Error: "bad"}, ctx))

	twoPlainCtx := ParseContext{
		Displays: []DisplayDescriptor{
			{DisplayNumber: 1, MonitorID: 0, Width: 1920, Height: 1080},
			{DisplayNumber: 2, MonitorID: 1, Width: 1920, Height: 1080, WallpaperTitle: "", ProviderTitle: "Pexels", Year: "2024", VirtualFramed: true, Favorited: true},
		},
	}
	helpTwo := engNilCls.ParseFast("help", false, twoPlainCtx)
	require.NotNil(t, helpTwo.Answer)
	assert.Contains(t, helpTwo.Answer.Rows[0].FillPrompt, "on display 1")
	assert.Contains(t, helpTwo.Answer.Rows[2].FillPrompt, "pause display 2")

	assert.Equal(t, 1, findInspectedDisplay(nil, ctx).DisplayNumber)
	assert.Equal(t, 1, findInspectedDisplay([]int{99}, twoPlainCtx).DisplayNumber)
	inspFallback := engNilCls.ParseFast("who painted this?", false, twoPlainCtx)
	require.NotNil(t, inspFallback.Answer)
	assert.Contains(t, inspFallback.Answer.Heading, "Display 1")
	assert.Equal(t, "No active wallpaper metadata yet", inspFallback.Answer.Rows[0].Title)
	assert.Equal(t, "Local wallpaper", inspFallback.Answer.Rows[0].Subtitle)

	inspTwo := engNilCls.ParseFast("what is on display 2?", false, twoPlainCtx)
	require.NotNil(t, inspTwo.Answer)
	assert.Equal(t, "Pexels Wallpaper", inspTwo.Answer.Rows[0].Title)
	assert.Contains(t, inspTwo.Answer.Rows[0].Subtitle, "2024")
	assert.Contains(t, inspTwo.Answer.Rows[0].Subtitle, "Virtual Museum Frame")
	assert.Contains(t, inspTwo.Answer.Rows[0].Subtitle, "Favorites")

	artistNoYearCtx := ParseContext{
		Displays: []DisplayDescriptor{
			{DisplayNumber: 1, MonitorID: 0, Primary: true, WallpaperTitle: "Sunrise", Artist: "Claude Monet"},
		},
	}
	inspArtistOnly := engNilCls.ParseFast("who painted this?", false, artistNoYearCtx)
	require.NotNil(t, inspArtistOnly.Answer)
	assert.Equal(t, "Claude Monet", inspArtistOnly.Answer.Rows[0].Subtitle)

	stBare := engNilCls.ParseFast("status", false, ParseContext{
		Providers: []ProviderDescriptor{{ID: "custom_src", Ready: false}},
	})
	require.NotNil(t, stBare.Answer)
	assert.Contains(t, stBare.Answer.Rows[0].Subtitle, "no displays connected")
	assert.Equal(t, "None enabled", stBare.Answer.Rows[1].Subtitle)

	stIDFallback := engNilCls.ParseFast("status", false, ParseContext{
		Providers: []ProviderDescriptor{{ID: "custom_ready", Title: "", Ready: true}},
	})
	require.NotNil(t, stIDFallback.Answer)
	assert.Equal(t, "custom_ready", stIDFallback.Answer.Rows[1].Subtitle)

	statusFocus := ctx
	statusFocus.FocusModeActive = true
	statusFocus.FrequencyMinutes = 0
	stPlan := engNilCls.ParseFast("status", false, statusFocus)
	require.NotNil(t, stPlan.Answer)
	assert.Contains(t, stPlan.Answer.Rows[0].Title, "Focus Mode")

	statusSupp := ctx
	statusSupp.ActivitySuppressed = true
	statusSupp.Displays[1].Paused = true
	stPlan2 := engNilCls.ParseFast("status", false, statusSupp)
	require.NotNil(t, stPlan2.Answer)
	assert.Contains(t, stPlan2.Answer.Rows[0].Title, "fullscreen")

	compWhisper := engNilCls.ParseFast("show monet from chicago on display 1 and add forest without people on display 2", false, ctx)
	assert.Contains(t, compWhisper.Whisper, "Show")
	assert.Contains(t, compWhisper.Whisper, "Add")
	compControl := engNilCls.ParseFast("pause display 1 and next on display 2", false, ctx)
	assert.Contains(t, compControl.Whisper, "Pause Play on Display 1")
	assert.Contains(t, compControl.Whisper, "Next Wallpaper on Display 2")
	assert.Equal(t, " from raw_prov", sourceOrStyleNote(ParsedClause{Provider: "raw_prov"}))
	assert.Equal(t, " (Classic Art)", sourceOrStyleNote(ParsedClause{Style: provider.QueryStyleClassicArt}))
	cropPlan := engNilCls.ParseFast("crop top left on display 1", false, ctx)
	assert.Contains(t, cropPlan.Whisper, "Crop top left")

	// Artist & Year cleaning + Context-aware screen anaphora
	assert.Empty(t, CleanArtistName("   "))
	assert.Empty(t, CleanArtistName("Anonymous"))
	assert.Equal(t, "Claude Monet", CleanArtistName("Claude Monet (French, 1840–1926)"))
	assert.Equal(t, "Rembrandt van Rijn", CleanArtistName("Attributed to Rembrandt van Rijn\nDutch, 1606–1669"))
	assert.Equal(t, "C.W. Eckersberg", CleanArtistName("C.W. Eckersberg, born 1783"))
	assert.Equal(t, "2014", CleanYearDisplay("2014-01-22 12:00:00"))
	assert.Equal(t, "c. 1889", CleanYearDisplay("c. 1889"))

	richCtx := ctx
	richCtx.Displays = append([]DisplayDescriptor(nil), ctx.Displays...)
	richCtx.Displays[0].ProviderID = "Wallhaven"
	richCtx.Displays[0].ProviderTitle = "Wallhaven"
	richCtx.Displays[0].WallpaperTitle = "Neon Megacity"
	richCtx.Displays[0].Artist = ""
	richCtx.Displays[0].ViewURL = "https://wallhaven.cc/w/123"
	richCtx.Displays[1].ProviderID = "ArtInstituteChicago"
	richCtx.Displays[1].ProviderTitle = "Art Institute of Chicago"
	richCtx.Displays[1].WallpaperTitle = "Water Lilies"
	richCtx.Displays[1].Artist = "Claude Monet (French, 1840–1926)"
	richCtx.Displays[1].Year = "1906"
	richCtx.Displays[1].ViewURL = "https://www.artic.edu/artworks/16568"

	allInspect := engNilCls.ParseFast("who painted this?", false, richCtx)
	require.NotNil(t, allInspect.Answer)
	require.Len(t, allInspect.Answer.Rows, 3)
	assert.Equal(t, "#1", allInspect.Answer.Rows[0].Badge)
	assert.Equal(t, "#2", allInspect.Answer.Rows[1].Badge)
	assert.Equal(t, "MORE", allInspect.Answer.Rows[2].Badge)
	assert.Contains(t, allInspect.Answer.Rows[2].FillPrompt, "Claude Monet")

	singleInspect := engNilCls.ParseFast("who painted this on display 2?", false, richCtx)
	require.NotNil(t, singleInspect.Answer)
	require.Len(t, singleInspect.Answer.Rows, 2)
	assert.Contains(t, singleInspect.Answer.Rows[0].Subtitle, "1906")
	assert.NotContains(t, singleInspect.Answer.Rows[0].Subtitle, "(1906)")

	moreArtist := engNilCls.ParseFast("show me more by this artist", false, richCtx)
	assert.Equal(t, ActionShowNow, moreArtist.Clauses[0].Action)
	assert.Equal(t, "Claude Monet", moreArtist.Clauses[0].Query)
	assert.Equal(t, provider.QueryStyleClassicArt, moreArtist.Clauses[0].Style)

	noArtist := engNilCls.ParseFast("more by this artist on display 1", false, richCtx)
	assert.Equal(t, MoodConfused, noArtist.Mood)
	assert.Contains(t, noArtist.Error, "artist credit")
	noArtistEmpty := engNilCls.ParseFast("more by this artist", false, ParseContext{})
	assert.Equal(t, MoodConfused, noArtistEmpty.Mood)

	likeMuseum := engNilCls.ParseFast("show me more like this on display 2", false, richCtx)
	assert.Equal(t, "Claude Monet", likeMuseum.Clauses[0].Query)
	assert.Equal(t, provider.QueryStyleClassicArt, likeMuseum.Clauses[0].Style)

	likeTitle := engNilCls.ParseFast("more like this on display 1", false, richCtx)
	assert.Equal(t, "Neon Megacity", likeTitle.Clauses[0].Query)

	titleOnlyClassicCtx := richCtx
	titleOnlyClassicCtx.Displays = append([]DisplayDescriptor(nil), richCtx.Displays...)
	titleOnlyClassicCtx.Displays[1].Artist = ""
	likeClassicTitle := engNilCls.ParseFast("something similar on display 2", false, titleOnlyClassicCtx)
	assert.Equal(t, "Water Lilies", likeClassicTitle.Clauses[0].Query)
	assert.Equal(t, provider.QueryStyleClassicArt, likeClassicTitle.Clauses[0].Style)

	nonClassicArtistCtx := richCtx
	nonClassicArtistCtx.Displays = append([]DisplayDescriptor(nil), richCtx.Displays...)
	nonClassicArtistCtx.Displays[0].WallpaperTitle = ""
	nonClassicArtistCtx.Displays[0].Artist = "Ansel Adams"
	nonClassicArtistCtx.Displays[1].Artist = ""
	likePhotoArtist := engNilCls.ParseFast("more like this", false, nonClassicArtistCtx)
	assert.Equal(t, "Ansel Adams", likePhotoArtist.Clauses[0].Query)
	nonClassicArtistCtx.DefaultMonitorID = 0
	likePhotoDefault := engNilCls.ParseFast("more like this", false, nonClassicArtistCtx)
	assert.Equal(t, "Ansel Adams", likePhotoDefault.Clauses[0].Query)
	assert.Equal(t, 1, findAnaphoraDisplay(nil, twoPlainCtx, false).DisplayNumber)

	bareDispCtx := richCtx
	bareDispCtx.Displays = []DisplayDescriptor{{DisplayNumber: 1, MonitorID: 0, Primary: true}}
	likeBare := engNilCls.ParseFast("more like this", false, bareDispCtx)
	assert.Equal(t, MoodConfused, likeBare.Mood)
	assert.Equal(t, MoodConfused, engNilCls.ParseFast("more like this", false, ParseContext{}).Mood)

	fromMuseum := engNilCls.ParseFast("more from this museum on display 2", false, richCtx)
	assert.Equal(t, "artic", fromMuseum.Clauses[0].Provider)
	assert.Equal(t, "Claude Monet", fromMuseum.Clauses[0].Query)

	fromTitleSrc := engNilCls.ParseFast("more from this source on display 1", false, richCtx)
	assert.Equal(t, "wallhaven", fromTitleSrc.Clauses[0].Provider)
	assert.Equal(t, "Neon Megacity", fromTitleSrc.Clauses[0].Query)

	emptyTitleSrcCtx := richCtx
	emptyTitleSrcCtx.Displays = append([]DisplayDescriptor(nil), richCtx.Displays...)
	emptyTitleSrcCtx.Displays[0].WallpaperTitle = ""
	fromBareSrc := engNilCls.ParseFast("more from here on display 1", false, emptyTitleSrcCtx)
	assert.Equal(t, "wallhaven", fromBareSrc.Clauses[0].Provider)
	assert.Equal(t, "landscape", fromBareSrc.Clauses[0].Query)

	localSrcCtx := richCtx
	localSrcCtx.Displays = []DisplayDescriptor{{DisplayNumber: 1, MonitorID: 0, ProviderID: "LocalFolder", ProviderTitle: "My Folder"}}
	assert.Equal(t, MoodConfused, engNilCls.ParseFast("more from this source", false, localSrcCtx).Mood)
	assert.Equal(t, MoodConfused, engNilCls.ParseFast("more from this source", false, ParseContext{}).Mood)

	unreadySrcCtx := richCtx
	unreadySrcCtx.Displays = []DisplayDescriptor{{DisplayNumber: 1, MonitorID: 0, ProviderID: "Pexels", ProviderTitle: "Pexels"}}
	assert.Contains(t, engNilCls.ParseFast("more from this source", false, unreadySrcCtx).Error, "API key")

	assert.Equal(t, "other", mapDisplayPhraseToSlot("other monitor"))
	_, otherErr := resolveDisplaySlot("other", ActionNext, ParseContext{Displays: []DisplayDescriptor{{DisplayNumber: 1}}})
	assert.Contains(t, otherErr, "Only 1")
	otherFrom0, otherErr := resolveDisplaySlot("other", ActionNext, ParseContext{
		DefaultMonitorID: 0,
		Displays:         []DisplayDescriptor{{DisplayNumber: 1, MonitorID: 0}, {DisplayNumber: 2, MonitorID: 1}},
	})
	assert.Empty(t, otherErr)
	assert.Equal(t, []int{2}, otherFrom0)
	otherNoPrim, otherErr := resolveDisplaySlot("other", ActionNext, ParseContext{
		DefaultMonitorID: -1,
		Displays: []DisplayDescriptor{
			{DisplayNumber: 1, MonitorID: 0, Primary: true},
			{DisplayNumber: 2, MonitorID: 1, Primary: true},
		},
	})
	assert.Empty(t, otherErr)
	assert.Equal(t, []int{2}, otherNoPrim)

	qBy, stBy, _ := cleanQueryAndExtractStyle("something by renoir")
	assert.Equal(t, "renoir", qBy)
	assert.Equal(t, provider.QueryStyleClassicArt, stBy)

	var nilHassil *hassilEngine
	qNil, stNil, expNil, exNil := nilHassil.enrichQueryWithKnowledge("monet", provider.QueryStyleAuto, false, nil, nil)
	assert.Equal(t, "monet", qNil)
	assert.Equal(t, provider.QueryStyleAuto, stNil)
	assert.False(t, expNil)
	assert.Nil(t, exNil)
	assert.Equal(t, provider.QueryStyleAuto, (&localeBundle{}).lookupKnownStyle("monet"))
	assert.Equal(t, []string{"people"}, appendUniqueExclusion([]string{"people"}, "PEOPLE"))
	assert.Equal(t, []string{"people"}, appendUniqueExclusion([]string{"people"}, "   "))

	topicQueries := []struct {
		input       string
		wantHeading string
	}{
		{"what are the keyboard shortcuts?", "Quick Bar & Keyboard Shortcuts"},
		{"what museums do you have?", "Searchable Wallpaper Catalogs"},
		{"how does museum framing work?", "Smart Fit, Zero-Upscaling & Virtual Museum Frames"},
		{"what is focus mode?", "Focus Mode"},
		{"how do exclusions work?", "Search, Rotation & Negative Exclusions"},
		{"are you offline?", "100% Local, Offline & Private"},
		{"do you send data to openai?", "100% Local, Offline & Private"},
	}
	for _, tq := range topicQueries {
		hp := engNilCls.ParseFast(tq.input, false, ctx)
		require.NotNil(t, hp.Answer, tq.input)
		assert.Contains(t, hp.Answer.Heading, tq.wantHeading, tq.input)
	}
	hpEmptySrc := engNilCls.ParseFast("what sources are available?", false, ParseContext{})
	require.NotNil(t, hpEmptySrc.Answer)
	assert.Contains(t, hpEmptySrc.Answer.Rows[0].Subtitle, "None enabled")
	hpReadySrc := engNilCls.ParseFast("what sources are available?", false, ParseContext{
		Providers: []ProviderDescriptor{{ID: "raw_id", Ready: true}},
	})
	require.NotNil(t, hpReadySrc.Answer)
	assert.Contains(t, hpReadySrc.Answer.Rows[2].Subtitle, "All registered online catalogs")

	clsInspect := &stubSemanticClassifier{
		fn: func(_ context.Context, _ string) (SemanticScores, error) {
			return SemanticScores{Intent: ActionInspect, IntentScore: 0.86, IntentMargin: 0.22}, nil
		},
	}
	engInspect, err := NewEngine(clsInspect)
	require.NoError(t, err)
	qFast := engInspect.ParseFast("which painter is credited on my desktop?", false, ctx)
	assert.Equal(t, MoodConfused, qFast.Mood)
	qRef := engInspect.RefineSemantic(context.Background(), qFast, ctx)
	assert.Equal(t, MoodAha, qRef.Mood)
	assert.Equal(t, ActionInspect, qRef.Clauses[0].Action)
	assert.NotNil(t, qRef.Answer)

	qFb, dFb, pFb, vFb := extractFallbackSlots("put something futuristic from wallhaven on primary screen", ctx)
	assert.Equal(t, "something futuristic", qFb)
	assert.Equal(t, "primary", dFb)
	assert.Equal(t, "wallhaven", pFb)
	assert.True(t, vFb)

	// Presentation display label helpers across all actions & styles
	for _, act := range []ActionKind{
		ActionUnknown, ActionShowNow, ActionAddQuery, ActionNext, ActionPrev,
		ActionShuffle, ActionPause, ActionResume, ActionFocusOn, ActionFocusOff,
		ActionFavoriteAdd, ActionFavoriteRemove, ActionBlock, ActionFrameOn,
		ActionFrameOff, ActionCropAnchor, ActionOpenPrefs, ActionOpenSource,
		ActionHelp, ActionInspect, ActionStatus,
	} {
		assert.NotEmpty(t, actionDisplayLabel(act))
	}
	assert.Equal(t, "Auto", styleDisplayLabel(provider.QueryStyleAuto))
	assert.Equal(t, "Classic Art", styleDisplayLabel(provider.QueryStyleClassicArt))
	assert.Equal(t, "Photography", styleDisplayLabel(provider.QueryStylePhoto))
	assert.Equal(t, "Digital Art", styleDisplayLabel(provider.QueryStyleDigitalArt))
	assert.Equal(t, "Anime & Illustration", styleDisplayLabel(provider.QueryStyleAnime))
	assert.Empty(t, formatTargetDisplays(nil, ActionNext, noPrimaryCtx))
	assert.Empty(t, formatTargetDisplays(nil, ActionFocusOn, ctx))
	assert.Equal(t, "Displays 1, 2", formatTargetDisplays([]int{1, 2}, ActionNext, ctx))

	// RefineSemantic mid-loop context cancel & focus-blocked promotion
	cancelMidCtx, cancelMid := context.WithCancel(context.Background())
	clsMid := &stubSemanticClassifier{
		fn: func(_ context.Context, _ string) (SemanticScores, error) {
			cancelMid()
			return SemanticScores{Intent: ActionNext, IntentScore: 0.9, IntentMargin: 0.2}, nil
		},
	}
	engMid, err := NewEngine(clsMid)
	require.NoError(t, err)
	focusCtx := ctx
	focusCtx.FocusModeActive = true
	planMid := engMid.ParseFast("freshen screen on display 1 and cycle screen on display 2", false, focusCtx)
	refinedMid := engMid.RefineSemantic(cancelMidCtx, planMid, focusCtx)
	assert.Equal(t, ActionNext, refinedMid.Clauses[0].Action)
	assert.Contains(t, refinedMid.Clauses[0].Error, "Focus Mode")
}

func TestAskChilli_LocalizationAcrossSupportedLanguages(t *testing.T) {
	t.Cleanup(func() { i18n.SetLanguage("en") })

	eng, err := NewEngine(nil)
	require.NoError(t, err)
	ctx := sampleParseContext()
	ctx.Displays[0].WallpaperTitle = "Water Lilies"
	ctx.Displays[0].Artist = "Claude Monet"
	ctx.Displays[0].Year = "1906"
	ctx.Displays[0].ProviderID = "ArtInstituteChicago"
	ctx.Displays[0].ProviderTitle = "Art Institute of Chicago"
	ctx.Displays[0].ViewURL = "https://www.artic.edu/artworks/16568"

	for _, lang := range i18n.SupportedLanguages {
		i18n.SetLanguage(lang.Code)
		ctx.Language = lang.Code
		for _, prompt := range []string{
			"what can you do?",
			"what are the keyboard shortcuts?",
			"what museums do you have?",
			"how does museum framing work?",
			"what is focus mode?",
			"how do exclusions work?",
			"are you offline?",
			"who painted this?",
			"status",
			"show monet water lilies on display 1",
			"add forest without people",
			"pause display 2",
			"monet on display 9",
		} {
			plan := eng.ParseFast(prompt, false, ctx)
			assert.NotEmpty(t, plan.Whisper, "lang=%s prompt=%q", lang.Code, prompt)
			assert.NotContains(t, plan.Whisper, "{{.", "unrendered template in lang=%s prompt=%q", lang.Code, prompt)
		}
	}
}

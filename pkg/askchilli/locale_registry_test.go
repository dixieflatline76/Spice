package askchilli

import (
	"context"
	"testing"

	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNormalizeLocaleCode_AllSupportedAndFallbacks(t *testing.T) {
	cases := map[string]string{
		"":            "en",
		"pseudo":      "en",
		"en":          "en",
		"en-US":       "en",
		"en_GB":       "en",
		"de":          "de",
		"de-DE":       "de",
		"de_AT":       "de",
		"es":          "es",
		"es-MX":       "es",
		"fr":          "fr",
		"fr-CA":       "fr",
		"it":          "it",
		"it-IT":       "it",
		"pt":          "pt",
		"pt-BR":       "pt",
		"ja":          "ja",
		"ja-JP":       "ja",
		"ru":          "ru",
		"ru-RU":       "ru",
		"uk":          "uk",
		"uk-UA":       "uk",
		"zh":          "zh",
		"zh-CN":       "zh",
		"zh-Hans":     "zh",
		"zh-SG":       "zh",
		"zh-Hant":     "zh-Hant",
		"zh_Hant_TW":  "zh-Hant",
		"zh-TW":       "zh-Hant",
		"zh-HK":       "zh-Hant",
		"zh-MO":       "zh-Hant",
		"ko-KR":       "en",
		"unsupported": "en",
	}
	for in, want := range cases {
		assert.Equal(t, want, normalizeLocaleCode(in), "input=%q", in)
	}
}

func TestCompileLocaleBundle_ErrorsAndCJKStyleLongestMatch(t *testing.T) {
	var nilEngine *hassilEngine
	assert.Nil(t, nilEngine.bundleForLocale("de"))

	_, err := compileLocaleBundle("test", []byte(":::bad"), searchGrammarYAML, knowledgeGrammarYAML)
	assert.Error(t, err)
	_, err = compileLocaleBundle("test", controlGrammarYAML, []byte(":::bad"), knowledgeGrammarYAML)
	assert.Error(t, err)
	_, err = compileLocaleBundle("test", controlGrammarYAML, searchGrammarYAML, []byte(":::bad"))
	assert.Error(t, err)

	knowYAML := []byte(`
language: "ja"
lists:
  known_subject:
    values:
      - in: "(北斎 | 葛飾北斎 | 浮世絵)"
        out: "classic_art"
      - in: "(ジブリ | スタジオジブリ)"
        out: "anime"
      - in: "(絵)"
        out: "classic_art"
intents: {}
`)
	b, err := compileLocaleBundle("ja", controlGrammarYAML, searchGrammarYAML, knowYAML)
	require.NoError(t, err)
	require.NotEmpty(t, b.cjkStyles)
	// Single-rune "絵" must be excluded from CJK substring table to avoid over-matching; >=2-rune entries sort longest-first.
	assert.Equal(t, "スタジオジブリ", b.cjkStyles[0].phrase)
	assert.Equal(t, provider.QueryStyleClassicArt, b.lookupKnownStyle("葛飾北斎の神奈川沖浪裏"))
	assert.Equal(t, provider.QueryStyleAnime, b.lookupKnownStyle("スタジオジブリの風景"))

	var nilBundle *localeBundle
	assert.Equal(t, provider.QueryStyleAuto, nilBundle.lookupKnownStyle("北斎"))

	// Test lazy bundle loading, caching, compile-error fallback, and two-pass recognition
	h, err := newHassilEngineFromYAML(controlGrammarYAML, searchGrammarYAML)
	require.NoError(t, err)
	h.bundles = nil
	badRead := func(path string) ([]byte, error) {
		return []byte(":::invalid"), nil
	}
	assert.Equal(t, h.enBundle, h.bundleForLocaleWith("de", badRead))

	goodRead := func(path string) ([]byte, error) {
		switch path {
		case "grammar/de/control.yaml":
			return []byte("language: \"de\"\nintents:\n  NextWallpaper:\n    data:\n      - sentences:\n          - \"weiter\"\n  AnaphoraArtist:\n    data:\n      - sentences:\n          - \"mehr von diesem künstler\"\n"), nil
		case "grammar/de/search.yaml":
			return []byte("language: \"de\"\nlists:\n  query:\n    wildcard: true\nintents:\n  ShowWallpaper:\n    data:\n      - sentences:\n          - \"zeig {query}\"\n  AddWallpaperQuery:\n    data:\n      - sentences:\n          - \"füge {query} hinzu\"\n"), nil
		default:
			return []byte("language: \"de\"\nlists:\n  vibe_rewrite:\n    values:\n      - in: \"seerosen\"\n        out: \"Claude Monet Water Lilies\"\n        metadata: { style: \"classic_art\" }\nintents:\n  CuratedVibeRewrite:\n    data:\n      - sentences:\n          - \"{vibe_rewrite}\"\n"), nil
		}
	}
	deBundle := h.bundleForLocaleWith("de", goodRead)
	require.NotNil(t, deBundle)
	assert.Equal(t, "de", deBundle.code)
	// Second call hits RLock cache fast path
	assert.Same(t, deBundle, h.bundleForLocale("de"))

	ctxDE := ParseContext{
		Language: "de",
		Displays: []DisplayDescriptor{{DisplayNumber: 1, MonitorID: 0, Primary: true, Artist: "Claude Monet", ProviderID: "ArtInstituteChicago", ProviderTitle: "Art Institute of Chicago"}},
		Providers: []ProviderDescriptor{
			{ID: "ArtInstituteChicago", Title: "Art Institute of Chicago", Aliases: []string{"artic"}, Ready: true, StyleScores: map[provider.QueryStyle]int{provider.QueryStyleClassicArt: 108}},
		},
	}
	// Primary German control match + German search/knowledge rewrite + English fallback + nested AddWallpaperQuery anaphora
	assert.Equal(t, ActionNext, h.parseClause("weiter", false, ctxDE).Action)
	cSeerosen := h.parseClause("zeig Seerosen", false, ctxDE)
	assert.Equal(t, ActionShowNow, cSeerosen.Action)
	assert.Equal(t, "Claude Monet Water Lilies", cSeerosen.Query)
	assert.Equal(t, provider.QueryStyleClassicArt, cSeerosen.Style)
	assert.Equal(t, ActionNext, h.parseClause("skip", false, ctxDE).Action)
	cAddAnaph := h.parseClause("füge mehr von diesem Künstler hinzu", false, ctxDE)
	assert.Equal(t, ActionAddQuery, cAddAnaph.Action)
	assert.Equal(t, "Claude Monet", cAddAnaph.Query)
	assert.Equal(t, ActionAddQuery, h.parseClause("add more like this", false, ctxDE).Action)
	assert.Equal(t, ActionAddQuery, h.parseClause("add more from this museum", false, ctxDE).Action)
	assert.Equal(t, ActionAddQuery, h.parseClause("add more by this artist", false, ctxDE).Action)
	assert.False(t, resolveAnaphoricSearch("   ", &ParsedClause{}, ctxDE, nil, nil))
	assert.False(t, resolveAnaphoricSearch("monet", &ParsedClause{}, ctxDE, deBundle, h.enBundle))
}

func TestUnicodeWordBoundariesAndClauseSplitting(t *testing.T) {
	// Alphabetic UTF-8 boundaries prevent partial matches inside accented Latin & Cyrillic words
	assert.False(t, containsWholePhrase("ölgemälde", "gemälde"))
	assert.True(t, containsWholePhrase("ein gemälde von monet", "gemälde"))
	assert.False(t, containsWholePhrase("старт", "арт"))
	assert.True(t, containsWholePhrase("классический арт на экране", "арт"))
	assert.False(t, containsWholePhrase("test", ""))

	// Space-free CJK morpheme boundaries match cleanly inside Japanese/Chinese sentences
	assert.True(t, containsWholePhrase("国立故宮博物院の山水画", "故宮"))

	// Romance apostrophes ("l'impressionnisme", "l'écran") must NEVER swallow ";" or conjunctions!
	ctxFR := ParseContext{
		Language: "fr",
		Displays: []DisplayDescriptor{
			{DisplayNumber: 1, MonitorID: 0, Primary: true},
			{DisplayNumber: 2, MonitorID: 1},
		},
	}
	parts := SplitClauses("montre l'impressionnisme sur l'écran 1; pause sur l'écran 2", ctxFR)
	assert.Equal(t, []string{
		"montre l'impressionnisme sur l'écran 1",
		"pause sur l'écran 2",
	}, parts)

	// Single-quoted literal subject at word start DOES protect semicolons inside quotes
	partsSingle := SplitClauses("show 'cyber;punk' on display 1; pause display 2", ParseContext{Language: "en"})
	assert.Equal(t, []string{
		"show 'cyber;punk' on display 1",
		"pause display 2",
	}, partsSingle)

	// Fullwidth semicolon and international paired quotes
	ctxJA := ParseContext{Language: "ja"}
	partsJA := SplitClauses("「黒；白」を表示；縦画面を一時停止", ctxJA)
	assert.Equal(t, []string{
		"「黒；白」を表示",
		"縦画面を一時停止",
	}, partsJA)

	// Localized compound " und " splits when both sides carry German anchors/verbs, but keeps coordinated nouns intact
	ctxDE := ParseContext{Language: "de"}
	assert.Len(t, SplitClauses("zeig Monet auf Bildschirm 1 und zeig Cyberpunk auf Bildschirm 2", ctxDE), 2)
	assert.Len(t, SplitClauses("Hauptbildschirm und Hochformat", ctxDE), 2)
	assert.Len(t, SplitClauses("schwarz und weiß Architektur", ctxDE), 1)
	assert.Len(t, SplitClauses("ディスプレイ1、またディスプレイ2", ctxJA), 2)
	assert.Len(t, SplitClauses("モネを表示、またゴッホを表示", ctxJA), 2)

	assert.True(t, hasLeadingPhrase("zeig", "zeig"))
	assert.True(t, hasLeadingPhrase("显示莫奈", "显示"))
	assert.False(t, hasLeadingPhrase("zeigen", "zeig"))
	assert.True(t, hasExplicitSearchVerb("モネを表示", "ja"))
	assert.True(t, hasExplicitSearchVerb("显示莫奈", "zh"))
	assert.True(t, isUnrecognizedQuestion("なんで今日こんなに暑いの", "なんで今日こんなに暑いの", false, false, "ja"))
	assert.False(t, isUnrecognizedQuestion("何首", "何首", false, false, "ja"))
	assert.Equal(t, -1, indexCaseInsensitive("abc", ""))
}

func TestPairedUnicodeQuotesAndMultilingualExclusions(t *testing.T) {
	quoteCases := []struct {
		in   string
		want string
	}{
		{in: `show «next» on display 1`, want: "next"},
		{in: `zeig „pause“ auf Bildschirm 1`, want: "pause"},
		{in: `显示“暂停”`, want: "暂停"},
		{in: `「次へ」を表示`, want: "次へ"},
		{in: `『フォーカス』を表示`, want: "フォーカス"},
	}
	for _, tc := range quoteCases {
		q, _, ok := extractQuotedSubject(tc.in)
		require.True(t, ok, "input=%s", tc.in)
		assert.Equal(t, tc.want, q)
	}

	cleanedDE, exclDE := extractExclusions("nebliger Wald ohne Menschen oder Text -Wasserzeichen", "de")
	assert.Equal(t, "nebliger Wald", cleanedDE)
	assert.Equal(t, []string{"people", "text", "watermark"}, exclDE)

	cleanedRU, exclRU := extractExclusions("туманный лес без людей или текста", "ru")
	assert.Equal(t, "туманный лес", cleanedRU)
	assert.Equal(t, []string{"people", "text"}, exclRU)

	cleanedJA, exclJA := extractExclusions("人なしで文字抜きで霧の森", "ja")
	assert.Equal(t, "霧の森", cleanedJA)
	assert.Equal(t, []string{"people", "text"}, exclJA)

	cleanedZH, exclZH := extractExclusions("在竖屏上显示不含人物的迷雾森林，不要文字", "zh")
	assert.Equal(t, "在竖屏上显示迷雾森林", cleanedZH)
	assert.Equal(t, []string{"people", "text"}, exclZH)
}

func TestBilingualFallbackAndFallbackSlotsAcrossLocales(t *testing.T) {
	eng, err := NewEngine(nil)
	require.NoError(t, err)

	baseCtx := ParseContext{
		Language: "de-DE",
		Displays: []DisplayDescriptor{
			{DisplayNumber: 1, MonitorID: 0, Primary: true, Landscape: true, Artist: "Claude Monet", ProviderID: "ArtInstituteChicago", ProviderTitle: "Art Institute of Chicago"},
			{DisplayNumber: 2, MonitorID: 1, Portrait: true},
		},
		Providers: []ProviderDescriptor{
			{ID: "Wallhaven", Title: "Wallhaven", Aliases: []string{"wallhaven"}, Ready: true, SupportsExclusions: true},
			{ID: "ArtInstituteChicago", Title: "Art Institute of Chicago", Aliases: []string{"artic", "chicago"}, Ready: true, StyleScores: map[provider.QueryStyle]int{provider.QueryStyleClassicArt: 108}},
			{ID: "NationalPalaceMuseum", Title: "国立故宮博物院", Aliases: []string{"npm", "故宮"}, Ready: true, StyleScores: map[provider.QueryStyle]int{provider.QueryStyleClassicArt: 110}},
		},
	}

	// English commands & anaphora continue working seamlessly when OS language is de-DE / ja / zh
	for _, lang := range []string{"de-DE", "ja", "ru", "zh-TW"} {
		ctx := baseCtx
		ctx.Language = lang

		pNext := eng.ParseFast("next on display 2", false, ctx)
		require.Len(t, pNext.Clauses, 1)
		assert.Equal(t, ActionNext, pNext.Clauses[0].Action)
		assert.Equal(t, []int{2}, pNext.Clauses[0].Displays)

		pAnaph := eng.ParseFast("more by this artist on display 1", false, ctx)
		require.Len(t, pAnaph.Clauses, 1)
		assert.Empty(t, pAnaph.Error)
		assert.Equal(t, ActionShowNow, pAnaph.Clauses[0].Action)
		assert.Equal(t, "Claude Monet", pAnaph.Clauses[0].Query)
		assert.Equal(t, []int{1}, pAnaph.Clauses[0].Displays)

		pQ := eng.ParseFast("？", false, ctx)
		require.Len(t, pQ.Clauses, 1)
		assert.Equal(t, ActionHelp, pQ.Clauses[0].Action)
	}

	// Localized fallback slot extraction (polite wrapper + rotation phrase + localized display + localized provider)
	ctxDE := baseCtx
	ctxDE.Language = "de"
	pFallbackDE := eng.ParseFast("Bitte zeig Cyberpunk von Wallhaven auf dem zweiten Bildschirm zur Rotation!", false, ctxDE)
	require.Len(t, pFallbackDE.Clauses, 1)
	assert.Empty(t, pFallbackDE.Error)
	assert.Equal(t, ActionAddQuery, pFallbackDE.Clauses[0].Action)
	assert.Equal(t, "Cyberpunk", pFallbackDE.Clauses[0].Query)
	assert.Equal(t, "wallhaven", pFallbackDE.Clauses[0].Provider)
	assert.Equal(t, []int{2}, pFallbackDE.Clauses[0].Displays)

	ctxJA := baseCtx
	ctxJA.Language = "ja"
	pFallbackJA := eng.ParseFast("縦画面に故宮から山水画を表示してください", false, ctxJA)
	require.Len(t, pFallbackJA.Clauses, 1)
	assert.Empty(t, pFallbackJA.Error)
	assert.Equal(t, ActionShowNow, pFallbackJA.Clauses[0].Action)
	assert.Equal(t, "npm", pFallbackJA.Clauses[0].Provider)
	assert.Equal(t, []int{2}, pFallbackJA.Clauses[0].Displays)
	assert.Equal(t, "Chinese landscape ink painting", pFallbackJA.Clauses[0].Query)

	// Direct fallback slot extractor coverage for localized prepositions/postpositions & verb tails
	fbQDE, fbDispDE, fbProvDE, fbVerbDE := extractFallbackSlots("zeig Cyberpunk von Wallhaven auf dem zweiten Bildschirm", ctxDE)
	assert.Equal(t, "Cyberpunk", fbQDE)
	assert.Equal(t, "num:2", fbDispDE)
	assert.Equal(t, "wallhaven", fbProvDE)
	assert.True(t, fbVerbDE)

	fbQJA, fbDispJA, fbProvJA, fbVerbJA := extractFallbackSlots("縦画面に故宮から山水画を表示", ctxJA)
	assert.Equal(t, "山水画", fbQJA)
	assert.Equal(t, "portrait", fbDispJA)
	assert.Equal(t, "npm", fbProvJA)
	assert.True(t, fbVerbJA)

	// Unrecognized fullwidth CJK question is caught by QuestionGuard rather than blindly searched
	pGuardJA := eng.ParseFast("今日の天気はどうですか？", false, ctxJA)
	assert.NotEmpty(t, pGuardJA.Error)
	assert.True(t, pGuardJA.Clauses[0].QuestionGuard)
}

func TestStage2NonLatinScriptGuard(t *testing.T) {
	assert.True(t, isLatinCompatibleForSemantic("Claude Monet Water Lilies"))
	assert.True(t, isLatinCompatibleForSemantic("l'impressionnisme sur l'écran 2"))
	assert.False(t, isLatinCompatibleForSemantic("12345 ???"))
	assert.False(t, isLatinCompatibleForSemantic("какая сегодня погода"))
	assert.False(t, isLatinCompatibleForSemantic("今日の天気はどうですか"))
	assert.False(t, isLatinCompatibleForSemantic("莫奈睡莲"))

	calls := 0
	cls := &stubSemanticClassifier{
		fn: func(_ context.Context, _ string) (SemanticScores, error) {
			calls++
			return SemanticScores{
				Intent:       ActionFocusOn,
				IntentScore:  0.99,
				IntentMargin: 0.40,
				Style:        provider.QueryStyleClassicArt,
				StyleScore:   0.92,
				StyleMargin:  0.30,
			}, nil
		},
	}
	eng, err := NewEngine(cls)
	require.NoError(t, err)

	ctxRU := ParseContext{
		Language: "ru",
		Displays: []DisplayDescriptor{{DisplayNumber: 1, MonitorID: 0, Primary: true}},
	}

	// 1. Raw Cyrillic input must NOT request or undergo English WordPiece fuzzy intent promotion!
	rawRUPlan := eng.ParseFast("непонятная русская фраза", false, ctxRU)
	assert.False(t, rawRUPlan.NeedsSemanticRefinement())
	refinedRU := eng.RefineSemantic(context.Background(), rawRUPlan, ctxRU)
	assert.Equal(t, 0, calls)
	assert.Equal(t, ActionShowNow, refinedRU.Clauses[0].Action)

	// 2. If Stage-1 knowledge rewrote a CJK RawSubject into an English Query without explicit style,
	//    Stage-2 MUST skip fuzzy intent promotion on CJK RawSubject while still scoring English QueryStyle!
	rewrittenPlan := CommandPlan{
		RawInput: "浮世絵",
		Clauses: []ParsedClause{
			{
				RawText:        "浮世絵",
				RawSubject:     "浮世絵",
				Action:         ActionShowNow,
				Query:          "ukiyo-e woodblock print",
				Style:          provider.QueryStyleAuto,
				ImplicitSearch: true,
			},
		},
	}
	assert.True(t, rewrittenPlan.NeedsSemanticRefinement())
	refinedCJK := eng.RefineSemantic(context.Background(), rewrittenPlan, ParseContext{Language: "ja"})
	assert.Equal(t, 1, calls)
	assert.Equal(t, ActionShowNow, refinedCJK.Clauses[0].Action, "must not promote CJK RawSubject to FocusOn")
	assert.Equal(t, provider.QueryStyleClassicArt, refinedCJK.Clauses[0].Style, "must score English rewritten Query")
	assert.True(t, refinedCJK.Clauses[0].SemanticRefined)
}

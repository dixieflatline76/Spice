package askchilli

import (
	"testing"

	"github.com/dixieflatline76/Spice/v3/pkg/i18n"
	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMultilingualSlavicAndCJKGrammars_ControlsQAAnaphoraAndSearch(t *testing.T) {
	eng, err := NewEngine(nil)
	require.NoError(t, err)

	for _, lang := range []string{"ru", "uk", "ja", "zh", "zh-Hant"} {
		b := eng.hassil.bundleForLocale(lang)
		require.NotNil(t, b, "lang=%s", lang)
		assert.Equal(t, lang, b.code, "lang=%s must load dedicated locale bundle", lang)
	}

	type intlCase struct {
		lang         string
		input        string
		wantAction   ActionKind
		wantQuery    string
		wantProvider string
		wantStyle    provider.QueryStyle
		wantExclude  []string
		wantDisp     []int
		wantAnchor   string
		wantTopic    string
	}

	cases := []intlCase{
		// ── RUSSIAN (ru) ──
		{lang: "ru", input: "следующие на втором экране", wantAction: ActionNext, wantDisp: []int{2}},
		{lang: "ru", input: "пауза на вертикальном экране", wantAction: ActionPause, wantDisp: []int{2}},
		{lang: "ru", input: "я на встрече", wantAction: ActionFocusOn},
		{lang: "ru", input: "встреча закончилась", wantAction: ActionFocusOff},
		{lang: "ru", input: "обрезана голова на экране 2", wantAction: ActionCropAnchor, wantAnchor: "top", wantDisp: []int{2}},
		{lang: "ru", input: "без рамки на экране 1", wantAction: ActionFrameOff, wantDisp: []int{1}},
		{lang: "ru", input: "что ты умеешь?", wantAction: ActionHelp},
		{lang: "ru", input: "ты работаешь офлайн?", wantAction: ActionHelp, wantTopic: "privacy"},
		{lang: "ru", input: "кто это нарисовал?", wantAction: ActionInspect},
		{lang: "ru", input: "ещё работы этого художника", wantAction: ActionShowNow, wantQuery: "Claude Monet", wantStyle: provider.QueryStyleClassicArt},
		{lang: "ru", input: "покажи киберпанк без людей на втором экране", wantAction: ActionShowNow, wantQuery: "cyberpunk", wantStyle: provider.QueryStyleDigitalArt, wantExclude: []string{"people"}, wantDisp: []int{2}},
		{lang: "ru", input: "добавь кувшинки Моне на основном экране", wantAction: ActionAddQuery, wantQuery: "Claude Monet Water Lilies", wantStyle: provider.QueryStyleClassicArt, wantDisp: []int{1}},

		// ── UKRAINIAN (uk) ──
		{lang: "uk", input: "наступні на другому екрані", wantAction: ActionNext, wantDisp: []int{2}},
		{lang: "uk", input: "пауза на вертикальному моніторі", wantAction: ActionPause, wantDisp: []int{2}},
		{lang: "uk", input: "я на зустрічі", wantAction: ActionFocusOn},
		{lang: "uk", input: "зустріч закінчилася", wantAction: ActionFocusOff},
		{lang: "uk", input: "обрізана голова на екрані 2", wantAction: ActionCropAnchor, wantAnchor: "top", wantDisp: []int{2}},
		{lang: "uk", input: "що ти вмієш?", wantAction: ActionHelp},
		{lang: "uk", input: "хто це намалював?", wantAction: ActionInspect},
		{lang: "uk", input: "більше від цього митця", wantAction: ActionShowNow, wantQuery: "Claude Monet", wantStyle: provider.QueryStyleClassicArt},
		{lang: "uk", input: "покажи кіберпанк без людей на другому екрані", wantAction: ActionShowNow, wantQuery: "cyberpunk", wantStyle: provider.QueryStyleDigitalArt, wantExclude: []string{"people"}, wantDisp: []int{2}},
		{lang: "uk", input: "додай латаття Моне на основному екрані", wantAction: ActionAddQuery, wantQuery: "Claude Monet Water Lilies", wantStyle: provider.QueryStyleClassicArt, wantDisp: []int{1}},

		// ── JAPANESE (ja — space-free CJK) ──
		{lang: "ja", input: "ディスプレイ2で次の壁紙", wantAction: ActionNext, wantDisp: []int{2}},
		{lang: "ja", input: "縦画面を一時停止してください", wantAction: ActionPause, wantDisp: []int{2}},
		{lang: "ja", input: "会議中です", wantAction: ActionFocusOn},
		{lang: "ja", input: "会議が終わった", wantAction: ActionFocusOff},
		{lang: "ja", input: "画面2で頭が切れている", wantAction: ActionCropAnchor, wantAnchor: "top", wantDisp: []int{2}},
		{lang: "ja", input: "額縁なし", wantAction: ActionFrameOff, wantDisp: []int{1}},
		{lang: "ja", input: "何ができますか？", wantAction: ActionHelp},
		{lang: "ja", input: "オフラインですか？", wantAction: ActionHelp, wantTopic: "privacy"},
		{lang: "ja", input: "これを描いたのは誰？", wantAction: ActionInspect},
		{lang: "ja", input: "この画家の他の作品", wantAction: ActionShowNow, wantQuery: "Claude Monet", wantStyle: provider.QueryStyleClassicArt},
		{lang: "ja", input: "ディスプレイ1にモネの睡蓮を表示してください", wantAction: ActionShowNow, wantQuery: "Claude Monet Water Lilies", wantStyle: provider.QueryStyleClassicArt, wantDisp: []int{1}},
		{lang: "ja", input: "縦画面に人なしで霧の森を表示", wantAction: ActionShowNow, wantQuery: "misty pine forest", wantStyle: provider.QueryStylePhoto, wantExclude: []string{"people"}, wantDisp: []int{2}},
		{lang: "ja", input: "浮世絵をローテーションに追加", wantAction: ActionAddQuery, wantQuery: "ukiyo-e woodblock print", wantStyle: provider.QueryStyleClassicArt},
		{lang: "ja", input: "ディスプレイ1に故宮から山水画を表示", wantAction: ActionShowNow, wantQuery: "Chinese landscape ink painting", wantProvider: "npm", wantStyle: provider.QueryStyleClassicArt, wantDisp: []int{1}},

		// ── SIMPLIFIED CHINESE (zh — space-free CJK) ──
		{lang: "zh", input: "在显示器2上下一张", wantAction: ActionNext, wantDisp: []int{2}},
		{lang: "zh", input: "请暂停竖屏", wantAction: ActionPause, wantDisp: []int{2}},
		{lang: "zh", input: "我在开会", wantAction: ActionFocusOn},
		{lang: "zh", input: "会议结束了", wantAction: ActionFocusOff},
		{lang: "zh", input: "在屏幕2上人物头部被裁掉了", wantAction: ActionCropAnchor, wantAnchor: "top", wantDisp: []int{2}},
		{lang: "zh", input: "你能做什么？", wantAction: ActionHelp},
		{lang: "zh", input: "这幅画是谁画的？", wantAction: ActionInspect},
		{lang: "zh", input: "这位画家的其他作品", wantAction: ActionShowNow, wantQuery: "Claude Monet", wantStyle: provider.QueryStyleClassicArt},
		{lang: "zh", input: "请在竖屏上显示不含人物的迷雾森林", wantAction: ActionShowNow, wantQuery: "misty pine forest", wantStyle: provider.QueryStylePhoto, wantExclude: []string{"people"}, wantDisp: []int{2}},
		{lang: "zh", input: "在显示器1上显示莫奈睡莲", wantAction: ActionShowNow, wantQuery: "Claude Monet Water Lilies", wantStyle: provider.QueryStyleClassicArt, wantDisp: []int{1}},
		{lang: "zh", input: "把赛博朋克加到轮播", wantAction: ActionAddQuery, wantQuery: "cyberpunk", wantStyle: provider.QueryStyleDigitalArt},
		{lang: "zh", input: "从故宫显示山水画", wantAction: ActionShowNow, wantQuery: "Chinese landscape ink painting", wantProvider: "npm", wantStyle: provider.QueryStyleClassicArt},

		// ── TRADITIONAL CHINESE (zh-Hant — space-free CJK) ──
		{lang: "zh-Hant", input: "在顯示器2上下一張", wantAction: ActionNext, wantDisp: []int{2}},
		{lang: "zh-Hant", input: "請暫停直向螢幕", wantAction: ActionPause, wantDisp: []int{2}},
		{lang: "zh-Hant", input: "我在開會", wantAction: ActionFocusOn},
		{lang: "zh-Hant", input: "會議結束了", wantAction: ActionFocusOff},
		{lang: "zh-Hant", input: "頭部被裁掉了", wantAction: ActionCropAnchor, wantAnchor: "top", wantDisp: []int{1}},
		{lang: "zh-Hant", input: "你能做什麼？", wantAction: ActionHelp},
		{lang: "zh-Hant", input: "這幅畫是誰畫的？", wantAction: ActionInspect},
		{lang: "zh-Hant", input: "這位畫家的其他作品", wantAction: ActionShowNow, wantQuery: "Claude Monet", wantStyle: provider.QueryStyleClassicArt},
		{lang: "zh-Hant", input: "在顯示器1上顯示莫內睡蓮", wantAction: ActionShowNow, wantQuery: "Claude Monet Water Lilies", wantStyle: provider.QueryStyleClassicArt, wantDisp: []int{1}},
		{lang: "zh-Hant", input: "在直向螢幕上顯示不含人物的迷霧森林", wantAction: ActionShowNow, wantQuery: "misty pine forest", wantStyle: provider.QueryStylePhoto, wantExclude: []string{"people"}, wantDisp: []int{2}},
		{lang: "zh-Hant", input: "把賽博龐克加到輪播", wantAction: ActionAddQuery, wantQuery: "cyberpunk", wantStyle: provider.QueryStyleDigitalArt},
		{lang: "zh-Hant", input: "從故宮顯示山水畫", wantAction: ActionShowNow, wantQuery: "Chinese landscape ink painting", wantProvider: "npm", wantStyle: provider.QueryStyleClassicArt},

		// ── BILINGUAL ENGLISH FALLBACK ON NON-LATIN LOCALES ──
		{lang: "ja", input: "show cyberpunk 2077 on display 2", wantAction: ActionShowNow, wantQuery: "cyberpunk 2077", wantStyle: provider.QueryStyleDigitalArt, wantDisp: []int{2}},
		{lang: "zh", input: "what can you do?", wantAction: ActionHelp},
		{lang: "ru", input: "next on display 1", wantAction: ActionNext, wantDisp: []int{1}},
	}

	for _, tc := range cases {
		ctx := multilingualTestContext(tc.lang)
		ctx.Providers = append(ctx.Providers, ProviderDescriptor{
			ID:          "NationalPalaceMuseum",
			Title:       "國立故宮博物院",
			Aliases:     []string{"npm", "故宮", "故宫", "国立故宮博物院", "國立故宮博物院"},
			Ready:       true,
			StyleScores: map[provider.QueryStyle]int{provider.QueryStyleClassicArt: 110},
		})
		if tc.wantAction == ActionFocusOff {
			ctx.FocusModeActive = true
		}
		plan := eng.ParseFast(tc.input, false, ctx)
		require.Empty(t, plan.Error, "lang=%s input=%q", tc.lang, tc.input)
		require.Len(t, plan.Clauses, 1, "lang=%s input=%q", tc.lang, tc.input)
		got := plan.Clauses[0]
		assert.Equal(t, tc.wantAction, got.Action, "lang=%s input=%q", tc.lang, tc.input)
		if tc.wantQuery != "" {
			assert.Equal(t, tc.wantQuery, got.Query, "lang=%s input=%q", tc.lang, tc.input)
		}
		if tc.wantProvider != "" {
			assert.Equal(t, tc.wantProvider, got.Provider, "lang=%s input=%q", tc.lang, tc.input)
		}
		if tc.wantStyle != "" {
			assert.Equal(t, tc.wantStyle, got.Style, "lang=%s input=%q", tc.lang, tc.input)
		}
		if len(tc.wantExclude) > 0 {
			assert.Equal(t, tc.wantExclude, got.Exclude, "lang=%s input=%q", tc.lang, tc.input)
		}
		if tc.wantDisp != nil {
			assert.Equal(t, tc.wantDisp, got.Displays, "lang=%s input=%q", tc.lang, tc.input)
		}
		if tc.wantAnchor != "" {
			assert.Equal(t, tc.wantAnchor, got.Anchor, "lang=%s input=%q", tc.lang, tc.input)
		}
		if tc.wantTopic != "" {
			assert.Equal(t, tc.wantTopic, got.HelpTopic, "lang=%s input=%q", tc.lang, tc.input)
		}
	}
}

func TestHelpAndInspectFillPrompts_All11LanguagesRoundTrip(t *testing.T) {
	t.Cleanup(func() { i18n.SetLanguage("en") })

	eng, err := NewEngine(nil)
	require.NoError(t, err)

	// Verify pseudo falls back to executable English FillPrompt while rendering pseudo UI strings
	i18n.SetLanguage("pseudo")
	pseudoCtx := multilingualTestContext("pseudo")
	pseudoHelp := buildHelpAnswerCard("shortcuts", pseudoCtx)
	require.NotNil(t, pseudoHelp)
	assert.Equal(t, "open preferences", pseudoHelp.Rows[2].FillPrompt)

	humanLangs := []string{"en", "de", "es", "fr", "it", "pt", "ja", "ru", "uk", "zh", "zh-Hant"}
	topics := []string{"", "shortcuts", "sources", "framing", "focus", "search"}

	for _, lang := range humanLangs {
		i18n.SetLanguage(lang)

		// 1. Standard dual-display (ultrawide #1 + portrait #2) context
		ctx := multilingualTestContext(lang)
		for _, topic := range topics {
			card := buildHelpAnswerCard(topic, ctx)
			require.NotNil(t, card, "lang=%s topic=%s", lang, topic)
			for idx, row := range card.Rows {
				if row.FillPrompt == "" {
					continue
				}
				parseCtx := ctx
				if topic == "focus" && idx == 1 {
					parseCtx.FocusModeActive = true
				}
				plan := eng.ParseFast(row.FillPrompt, false, parseCtx)
				assert.Empty(t, plan.Error, "lang=%s topic=%s row=%d prompt=%q", lang, topic, idx, row.FillPrompt)
				assert.NotEmpty(t, plan.Clauses, "lang=%s topic=%s row=%d prompt=%q", lang, topic, idx, row.FillPrompt)
			}
		}

		// 2. Single non-ultrawide display & multi non-ultrawide non-portrait display variants of default Help card
		singleCtx := ctx
		singleCtx.Displays = []DisplayDescriptor{{DisplayNumber: 1, MonitorID: 0, Primary: true, Landscape: true, Width: 1920, Height: 1080}}
		singleCard := buildHelpAnswerCard("", singleCtx)
		for idx, row := range singleCard.Rows {
			plan := eng.ParseFast(row.FillPrompt, false, singleCtx)
			assert.Empty(t, plan.Error, "single lang=%s row=%d prompt=%q", lang, idx, row.FillPrompt)
		}

		dualPlainCtx := ctx
		dualPlainCtx.Displays = []DisplayDescriptor{
			{DisplayNumber: 1, MonitorID: 0, Primary: true, Landscape: true, Width: 1920, Height: 1080},
			{DisplayNumber: 2, MonitorID: 1, Landscape: true, Width: 1920, Height: 1080},
		}
		dualCard := buildHelpAnswerCard("", dualPlainCtx)
		for idx, row := range dualCard.Rows {
			plan := eng.ParseFast(row.FillPrompt, false, dualPlainCtx)
			assert.Empty(t, plan.Error, "dualPlain lang=%s row=%d prompt=%q", lang, idx, row.FillPrompt)
		}

		// 3. Inspect card "More by {{.Artist}}" follow-up FillPrompt (both multi-display and single-display)
		inspectAll := BuildAnswerCard(CommandPlan{Clauses: []ParsedClause{{Action: ActionInspect}}}, ctx)
		require.NotNil(t, inspectAll)
		for _, row := range inspectAll.Rows {
			if row.FillPrompt != "" {
				plan := eng.ParseFast(row.FillPrompt, false, ctx)
				assert.Empty(t, plan.Error, "inspectAll lang=%s prompt=%q", lang, row.FillPrompt)
				assert.Equal(t, ActionShowNow, plan.Clauses[0].Action)
			}
		}
		inspectOne := BuildAnswerCard(CommandPlan{Clauses: []ParsedClause{{Action: ActionInspect, Displays: []int{1}}}}, ctx)
		require.NotNil(t, inspectOne)
		for _, row := range inspectOne.Rows {
			if row.FillPrompt != "" {
				plan := eng.ParseFast(row.FillPrompt, false, ctx)
				assert.Empty(t, plan.Error, "inspectOne lang=%s prompt=%q", lang, row.FillPrompt)
				assert.Equal(t, ActionShowNow, plan.Clauses[0].Action)
			}
		}
	}
}

func BenchmarkParseFast_Multilingual(b *testing.B) {
	eng, err := NewEngine(nil)
	if err != nil {
		b.Fatal(err)
	}
	prompts := []struct {
		lang  string
		input string
	}{
		{"en", "show Monet water lilies without people on display 1"},
		{"de", "zeig mir Monet Seerosen ohne Menschen auf Bildschirm 1"},
		{"ja", "ディスプレイ1に人なしでモネの睡蓮を表示してください"},
		{"zh", "请在竖屏上显示不含人物的迷雾森林"},
	}
	ctxs := make([]ParseContext, len(prompts))
	for i, p := range prompts {
		ctxs[i] = multilingualTestContext(p.lang)
		_ = eng.ParseFast(p.input, false, ctxs[i])
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		idx := i % len(prompts)
		_ = eng.ParseFast(prompts[idx].input, false, ctxs[idx])
	}
}

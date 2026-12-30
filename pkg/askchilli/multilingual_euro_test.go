package askchilli

import (
	"testing"

	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func multilingualTestContext(lang string) ParseContext {
	return ParseContext{
		Language: lang,
		Displays: []DisplayDescriptor{
			{
				DisplayNumber:  1,
				MonitorID:      0,
				Primary:        true,
				Landscape:      true,
				Leftmost:       true,
				Width:          3440,
				Height:         1440,
				Ultrawide:      true,
				WallpaperID:    "aic_1",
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
				Portrait:       true,
				Rightmost:      true,
				Width:          1440,
				Height:         2560,
				WallpaperID:    "wh_1",
				WallpaperTitle: "Night City",
				ProviderID:     "Wallhaven",
				ProviderTitle:  "Wallhaven",
			},
		},
		Providers: []ProviderDescriptor{
			{
				ID:                 "Wallhaven",
				Title:              "Wallhaven",
				Aliases:            []string{"wallhaven"},
				Ready:              true,
				SupportsExclusions: true,
				StyleScores:        map[provider.QueryStyle]int{provider.QueryStyleDigitalArt: 100, provider.QueryStyleAnime: 100},
			},
			{
				ID:          "ArtInstituteChicago",
				Title:       "Art Institute of Chicago",
				Aliases:     []string{"artic", "chicago"},
				Ready:       true,
				StyleScores: map[provider.QueryStyle]int{provider.QueryStyleClassicArt: 108},
			},
			{
				ID:          "Pexels",
				Title:       "Pexels",
				Aliases:     []string{"pexels"},
				Ready:       true,
				StyleScores: map[provider.QueryStyle]int{provider.QueryStylePhoto: 100},
			},
		},
	}
}

func TestMultilingualEuropeanGrammars_ControlsQAAnaphoraAndSearch(t *testing.T) {
	eng, err := NewEngine(nil)
	require.NoError(t, err)

	// Verify all 5 European bundles compile cleanly with zero YAML errors
	for _, lang := range []string{"de", "es", "fr", "it", "pt"} {
		b := eng.hassil.bundleForLocale(lang)
		require.NotNil(t, b, "lang=%s", lang)
		assert.Equal(t, lang, b.code, "lang=%s must load dedicated locale bundle", lang)
	}

	type euroCase struct {
		lang        string
		input       string
		wantAction  ActionKind
		wantQuery   string
		wantStyle   provider.QueryStyle
		wantExclude []string
		wantDisp    []int
		wantAnchor  string
		wantTopic   string
	}

	cases := []euroCase{
		// ── GERMAN (de) ──
		{lang: "de", input: "weiter auf Bildschirm 2", wantAction: ActionNext, wantDisp: []int{2}},
		{lang: "de", input: "zurück", wantAction: ActionPrev},
		{lang: "de", input: "pausiere auf dem Hochformat", wantAction: ActionPause, wantDisp: []int{2}},
		{lang: "de", input: "fortsetzen auf allen Bildschirmen", wantAction: ActionResume},
		{lang: "de", input: "ich bin in einer Besprechung", wantAction: ActionFocusOn},
		{lang: "de", input: "das Meeting ist vorbei", wantAction: ActionFocusOff},
		{lang: "de", input: "zu meinen Favoriten hinzufügen", wantAction: ActionFavoriteAdd, wantDisp: []int{1}},
		{lang: "de", input: "löschen und blockieren auf Bildschirm 2", wantAction: ActionBlock, wantDisp: []int{2}},
		{lang: "de", input: "aktiviere den Museumsrahmen auf Bildschirm 1", wantAction: ActionFrameOn, wantDisp: []int{1}},
		{lang: "de", input: "ohne Rahmen auf Bildschirm 1", wantAction: ActionFrameOff, wantDisp: []int{1}},
		{lang: "de", input: "der Kopf ist abgeschnitten auf Bildschirm 2", wantAction: ActionCropAnchor, wantAnchor: "top", wantDisp: []int{2}},
		{lang: "de", input: "öffne die Einstellungen", wantAction: ActionOpenPrefs},
		{lang: "de", input: "was kannst du tun?", wantAction: ActionHelp},
		{lang: "de", input: "bist du offline?", wantAction: ActionHelp, wantTopic: "privacy"},
		{lang: "de", input: "wer hat dieses Bild gemalt?", wantAction: ActionInspect},
		{lang: "de", input: "wie ist der aktuelle Status?", wantAction: ActionStatus},
		{lang: "de", input: "mehr von diesem Künstler", wantAction: ActionShowNow, wantQuery: "Claude Monet", wantStyle: provider.QueryStyleClassicArt},
		{lang: "de", input: "zeig mir Monet Seerosen auf Bildschirm 1", wantAction: ActionShowNow, wantQuery: "Claude Monet Water Lilies", wantStyle: provider.QueryStyleClassicArt, wantDisp: []int{1}},
		{lang: "de", input: "zeig Nebelwald ohne Menschen auf Bildschirm 2", wantAction: ActionShowNow, wantQuery: "misty pine forest", wantStyle: provider.QueryStylePhoto, wantExclude: []string{"people"}, wantDisp: []int{2}},
		{lang: "de", input: "füge Sternennacht auf Bildschirm 1 hinzu", wantAction: ActionAddQuery, wantQuery: "Van Gogh Starry Night", wantStyle: provider.QueryStyleClassicArt, wantDisp: []int{1}},

		// ── SPANISH (es) ──
		{lang: "es", input: "siguiente en la segunda pantalla", wantAction: ActionNext, wantDisp: []int{2}},
		{lang: "es", input: "pausa en la pantalla vertical", wantAction: ActionPause, wantDisp: []int{2}},
		{lang: "es", input: "estoy en una reunión", wantAction: ActionFocusOn},
		{lang: "es", input: "la reunión terminó", wantAction: ActionFocusOff},
		{lang: "es", input: "se corta la cabeza en pantalla 2", wantAction: ActionCropAnchor, wantAnchor: "top", wantDisp: []int{2}},
		{lang: "es", input: "qué puedes hacer?", wantAction: ActionHelp},
		{lang: "es", input: "quién pintó esto?", wantAction: ActionInspect},
		{lang: "es", input: "más de este artista", wantAction: ActionShowNow, wantQuery: "Claude Monet", wantStyle: provider.QueryStyleClassicArt},
		{lang: "es", input: "muéstrame bosque lluvioso sin gente en pantalla 2", wantAction: ActionShowNow, wantQuery: "misty rainforest", wantStyle: provider.QueryStylePhoto, wantExclude: []string{"people"}, wantDisp: []int{2}},
		{lang: "es", input: "agrega nenúfares de Monet en la primera pantalla", wantAction: ActionAddQuery, wantQuery: "Claude Monet Water Lilies", wantStyle: provider.QueryStyleClassicArt, wantDisp: []int{1}},

		// ── FRENCH (fr) ──
		{lang: "fr", input: "suivant sur le deuxième écran", wantAction: ActionNext, wantDisp: []int{2}},
		{lang: "fr", input: "mets en pause sur l'écran vertical", wantAction: ActionPause, wantDisp: []int{2}},
		{lang: "fr", input: "je suis en réunion", wantAction: ActionFocusOn},
		{lang: "fr", input: "la réunion est terminée", wantAction: ActionFocusOff},
		{lang: "fr", input: "la tête est coupée sur l'écran 2", wantAction: ActionCropAnchor, wantAnchor: "top", wantDisp: []int{2}},
		{lang: "fr", input: "que peux-tu faire ?", wantAction: ActionHelp},
		{lang: "fr", input: "qui a peint ce tableau ?", wantAction: ActionInspect},
		{lang: "fr", input: "plus de cet artiste", wantAction: ActionShowNow, wantQuery: "Claude Monet", wantStyle: provider.QueryStyleClassicArt},
		{lang: "fr", input: "montre-moi l'impressionnisme sans texte sur l'écran 1", wantAction: ActionShowNow, wantQuery: "impressionist painting", wantStyle: provider.QueryStyleClassicArt, wantExclude: []string{"text"}, wantDisp: []int{1}},
		{lang: "fr", input: "ajoute les nymphéas de Monet sur l'écran principal", wantAction: ActionAddQuery, wantQuery: "Claude Monet Water Lilies", wantStyle: provider.QueryStyleClassicArt, wantDisp: []int{1}},

		// ── ITALIAN (it) ──
		{lang: "it", input: "prossimo sul secondo schermo", wantAction: ActionNext, wantDisp: []int{2}},
		{lang: "it", input: "metti in pausa sullo schermo verticale", wantAction: ActionPause, wantDisp: []int{2}},
		{lang: "it", input: "sono in riunione", wantAction: ActionFocusOn},
		{lang: "it", input: "la riunione è finita", wantAction: ActionFocusOff},
		{lang: "it", input: "la testa è tagliata sullo schermo 2", wantAction: ActionCropAnchor, wantAnchor: "top", wantDisp: []int{2}},
		{lang: "it", input: "cosa sai fare?", wantAction: ActionHelp},
		{lang: "it", input: "chi ha dipinto questo quadro?", wantAction: ActionInspect},
		{lang: "it", input: "altro di questo artista", wantAction: ActionShowNow, wantQuery: "Claude Monet", wantStyle: provider.QueryStyleClassicArt},
		{lang: "it", input: "mostrami rinascimento italiano sullo schermo 1", wantAction: ActionShowNow, wantQuery: "Italian Renaissance painting", wantStyle: provider.QueryStyleClassicArt, wantDisp: []int{1}},
		{lang: "it", input: "mostra foresta nebbiosa senza persone sullo schermo 2", wantAction: ActionShowNow, wantQuery: "misty pine forest", wantStyle: provider.QueryStylePhoto, wantExclude: []string{"people"}, wantDisp: []int{2}},

		// ── PORTUGUESE (pt) ──
		{lang: "pt", input: "próximo na segunda tela", wantAction: ActionNext, wantDisp: []int{2}},
		{lang: "pt", input: "pausar na tela vertical", wantAction: ActionPause, wantDisp: []int{2}},
		{lang: "pt", input: "estou numa reunião", wantAction: ActionFocusOn},
		{lang: "pt", input: "a reunião terminou", wantAction: ActionFocusOff},
		{lang: "pt", input: "a cabeça está cortada na tela 2", wantAction: ActionCropAnchor, wantAnchor: "top", wantDisp: []int{2}},
		{lang: "pt", input: "o que você pode fazer?", wantAction: ActionHelp},
		{lang: "pt", input: "quem pintou este quadro?", wantAction: ActionInspect},
		{lang: "pt", input: "mais deste artista", wantAction: ActionShowNow, wantQuery: "Claude Monet", wantStyle: provider.QueryStyleClassicArt},
		{lang: "pt", input: "mostra noite estrelada na primeira tela", wantAction: ActionShowNow, wantQuery: "Van Gogh Starry Night", wantStyle: provider.QueryStyleClassicArt, wantDisp: []int{1}},
		{lang: "pt", input: "mostre floresta nebulosa sem pessoas na tela 2", wantAction: ActionShowNow, wantQuery: "misty pine forest", wantStyle: provider.QueryStylePhoto, wantExclude: []string{"people"}, wantDisp: []int{2}},

		// ── BILINGUAL ENGLISH FALLBACK ON EUROPEAN LOCALES ──
		{lang: "de", input: "show cyberpunk 2077 on display 2", wantAction: ActionShowNow, wantQuery: "cyberpunk 2077", wantStyle: provider.QueryStyleDigitalArt, wantDisp: []int{2}},
		{lang: "fr", input: "what can you do?", wantAction: ActionHelp},
	}

	for _, tc := range cases {
		ctx := multilingualTestContext(tc.lang)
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

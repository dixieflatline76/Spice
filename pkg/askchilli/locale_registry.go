package askchilli

import (
	"embed"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/bytectlgo/hassil/pkg/intents"
	"github.com/bytectlgo/hassil/pkg/recognize"
	"github.com/dixieflatline76/Spice/v3/pkg/provider"
)

//go:embed grammar/en/control.yaml
var controlGrammarYAML []byte

//go:embed grammar/en/search.yaml
var searchGrammarYAML []byte

//go:embed grammar/en/knowledge.yaml
var knowledgeGrammarYAML []byte

//go:embed grammar/*/*.yaml
var grammarFS embed.FS

type cjkStyleEntry struct {
	phrase  string
	style   provider.QueryStyle
	runeLen int
}

type localeBundle struct {
	code             string
	controlIntents   *intents.Intents
	searchIntents    *intents.Intents
	knowledgeIntents *intents.Intents
	knownStyles      map[string]provider.QueryStyle
	cjkStyles        []cjkStyleEntry
}

type displayPhraseDef struct {
	phrases []string
	slotOut string
}

type localeLexicon struct {
	andSeparators     []string
	thenSeparators    []string
	displayNouns      []string
	cjkDisplayNouns   []string
	displayPhrases    []displayPhraseDef
	providerPreps     []string
	providerPostps    []string
	displayPreps      []string
	displayPostps     []string
	politePrefixes    []string
	politeSuffixes    []string
	rotationSpans     []string
	exclusionPreps    []string
	exclusionPostps   []string
	exclusionSplitRe  string
	reExclClause      *regexp.Regexp
	reExclSplit       *regexp.Regexp
	questionLeads     []string
	explicitVerbLeads []string
	explicitVerbTails []string
}

// normalizeLocaleCode maps OS/Spice locale tags to one of Spice's 11 supported NLU grammar codes,
// falling back safely to "en" for "pseudo", empty, or unrecognized locale tags.
func normalizeLocaleCode(lang string) string {
	norm := strings.ToLower(strings.TrimSpace(strings.ReplaceAll(lang, "_", "-")))
	if norm == "" || norm == "pseudo" {
		return "en"
	}
	switch {
	case norm == "zh-hant" || strings.HasPrefix(norm, "zh-hant-") ||
		strings.HasPrefix(norm, "zh-tw") || strings.HasPrefix(norm, "zh-hk") || strings.HasPrefix(norm, "zh-mo"):
		return "zh-Hant"
	case norm == "zh" || strings.HasPrefix(norm, "zh-"):
		return "zh"
	case norm == "de" || strings.HasPrefix(norm, "de-"):
		return "de"
	case norm == "es" || strings.HasPrefix(norm, "es-"):
		return "es"
	case norm == "fr" || strings.HasPrefix(norm, "fr-"):
		return "fr"
	case norm == "it" || strings.HasPrefix(norm, "it-"):
		return "it"
	case norm == "pt" || strings.HasPrefix(norm, "pt-"):
		return "pt"
	case norm == "ja" || strings.HasPrefix(norm, "ja-"):
		return "ja"
	case norm == "ru" || strings.HasPrefix(norm, "ru-"):
		return "ru"
	case norm == "uk" || strings.HasPrefix(norm, "uk-"):
		return "uk"
	default:
		return "en"
	}
}

func compileLocaleBundle(code string, ctrlYAML, srchYAML, knowYAML []byte) (*localeBundle, error) {
	ctrl, err := intents.FromYAML(ctrlYAML)
	if err != nil {
		return nil, fmt.Errorf("parse askchilli %s control grammar: %w", code, err)
	}
	srch, err := intents.FromYAML(srchYAML)
	if err != nil {
		return nil, fmt.Errorf("parse askchilli %s search grammar: %w", code, err)
	}
	know, err := intents.FromYAML(knowYAML)
	if err != nil {
		return nil, fmt.Errorf("parse askchilli %s knowledge grammar: %w", code, err)
	}
	known := buildKnownStylesMap(knowYAML)
	return &localeBundle{
		code:             code,
		controlIntents:   ctrl,
		searchIntents:    srch,
		knowledgeIntents: know,
		knownStyles:      known,
		cjkStyles:        buildCJKStylesList(known),
	}, nil
}

func buildCJKStylesList(known map[string]provider.QueryStyle) []cjkStyleEntry {
	var list []cjkStyleEntry
	for phrase, st := range known {
		if !hasCJKRune(phrase) {
			continue
		}
		rl := utf8.RuneCountInString(phrase)
		if rl < 2 {
			continue
		}
		list = append(list, cjkStyleEntry{
			phrase:  phrase,
			style:   st,
			runeLen: rl,
		})
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].runeLen != list[j].runeLen {
			return list[i].runeLen > list[j].runeLen
		}
		return list[i].phrase < list[j].phrase
	})
	return list
}

func (h *hassilEngine) bundleForLocale(lang string) *localeBundle {
	return h.bundleForLocaleWith(lang, grammarFS.ReadFile)
}

func (h *hassilEngine) bundleForLocaleWith(lang string, readFile func(string) ([]byte, error)) *localeBundle {
	if h == nil {
		return nil
	}
	code := normalizeLocaleCode(lang)
	if code == "en" {
		return h.enBundle
	}

	h.bundleMu.RLock()
	if b, ok := h.bundles[code]; ok {
		h.bundleMu.RUnlock()
		return b
	}
	h.bundleMu.RUnlock()

	ctrlBytes, errCtrl := readFile("grammar/" + code + "/control.yaml")
	srchBytes, errSrch := readFile("grammar/" + code + "/search.yaml")
	knowBytes, errKnow := readFile("grammar/" + code + "/knowledge.yaml")
	if errCtrl != nil || errSrch != nil || errKnow != nil {
		return h.enBundle
	}

	compiled, err := compileLocaleBundle(code, ctrlBytes, srchBytes, knowBytes)
	if err != nil {
		return h.enBundle
	}

	h.bundleMu.Lock()
	if h.bundles == nil {
		h.bundles = make(map[string]*localeBundle)
	}
	h.bundles[code] = compiled
	h.bundleMu.Unlock()
	return compiled
}

func isCJKRune(r rune) bool {
	return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana)
}

func hasCJKRune(s string) bool {
	for _, r := range s {
		if isCJKRune(r) {
			return true
		}
	}
	return false
}

// isLatinCompatibleForSemantic reports whether s consists of Latin-script text compatible with
// Stage-2 bge-micro-v2's English WordPiece vocabulary (preventing [UNK] false promotions on
// raw Cyrillic or CJK input while allowing Stage-1 English-rewritten queries to score cleanly).
func isLatinCompatibleForSemantic(s string) bool {
	latinLetters := 0
	for _, r := range s {
		if !unicode.IsLetter(r) {
			continue
		}
		if !unicode.In(r, unicode.Latin) {
			return false
		}
		latinLetters++
	}
	return latinLetters > 0
}

// canonicalExclusionTag normalizes localized excluded nouns across all 11 languages into
// canonical English tags understood by ExclusionQueryProvider (e.g. "menschen" / "人物" -> "people").
func canonicalExclusionTag(raw string) string {
	t := strings.ToLower(strings.TrimSpace(raw))
	if t == "" {
		return ""
	}
	if mapped, ok := multilingualExclusionCanon[t]; ok {
		return mapped
	}
	return t
}

var multilingualExclusionCanon = map[string]string{
	// People / Humans
	"menschen": "people", "leute": "people", "personen": "people", "person": "people",
	"gente": "people", "personas": "people", "persona": "people", "humanos": "people",
	"personnes": "people", "gens": "people", "humains": "people",
	"persone": "people", "umani": "people",
	"pessoas": "people",
	"людей":   "people", "люди": "people", "человек": "people", "людини": "people", "осіб": "people",
	"人": "people", "人間": "people", "人物": "people", "人々": "people", "人影": "people", "人群": "people",

	// Text / Words / Captions
	"texte": "text", "schrift": "text", "wörter": "text", "buchstaben": "text",
	"texto": "text", "textos": "text", "letras": "text", "palabras": "text",
	"mots": "text", "écriture": "text", "ecriture": "text",
	"testo": "text", "testi": "text", "parole": "text", "scritte": "text",
	"palavras": "text",
	"текст":    "text", "текста": "text", "тексту": "text", "надписей": "text", "надписи": "text", "написів": "text", "букв": "text",
	"文字": "text", "テキスト": "text", "字幕": "text", "字": "text",

	// Watermarks & Logos
	"wasserzeichen": "watermark", "filigrana": "watermark", "filigrane": "watermark",
	"водяных": "watermark", "透かし": "watermark", "ウォーターマーク": "watermark", "水印": "watermark",
	"logos": "logo", "logotipo": "logo", "logotipos": "logo",
	"логотип": "logo", "логотипов": "logo", "логотипу": "logo", "ロゴ": "logo", "标志": "logo", "標誌": "logo",

	// Vehicles & Buildings
	"autos": "cars", "auto": "cars", "fahrzeuge": "cars",
	"coches": "cars", "carros": "cars", "voitures": "cars", "macchine": "cars", "veicoli": "cars",
	"машин": "cars", "автомобилей": "cars", "авто": "cars", "автомобілів": "cars",
	"車": "cars", "自動車": "cars", "クルマ": "cars", "汽车": "cars", "车辆": "cars", "汽車": "cars", "車輛": "cars",
	"gebäude": "buildings", "häuser": "buildings", "edificios": "buildings", "bâtiments": "buildings", "batiments": "buildings",
	"edifici": "buildings", "prédios": "buildings", "predios": "buildings",
	"зданий": "buildings", "домов": "buildings", "будівель": "buildings", "будинків": "buildings",
	"建物": "buildings", "ビル": "buildings", "建筑": "buildings", "建築": "buildings",

	// AI / Anime
	"ki": "ai", "ia": "ai", "ии": "ai", "ші": "ai", "生成ai": "ai",
	"аниме": "anime", "аніме": "anime", "アニメ": "anime", "动漫": "anime", "動漫": "anime",
}

func init() {
	// Ensure Hassil uses multi-byte UTF-8 rune slicing for every non-ASCII Spice locale
	// and whitespace-free matching for Japanese, Simplified Chinese, and Traditional Chinese.
	if baseRU, ok := recognize.LanguageConfigs["ru"]; ok && baseRU != nil {
		utf8Spaced := *baseRU
		for _, code := range []string{"fr", "pt", "uk"} {
			cfg := utf8Spaced
			recognize.LanguageConfigs[code] = &cfg
		}
		jaCfg := utf8Spaced
		jaCfg.IgnoreWhitespace = true
		recognize.LanguageConfigs["ja"] = &jaCfg
	}
	if zhCN, ok := recognize.LanguageConfigs["zh-CN"]; ok && zhCN != nil {
		zhCfg := *zhCN
		recognize.LanguageConfigs["zh"] = &zhCfg
	}
	if zhTW, ok := recognize.LanguageConfigs["zh-TW"]; ok && zhTW != nil {
		zhHantCfg := *zhTW
		recognize.LanguageConfigs["zh-Hant"] = &zhHantCfg
	}

	for code, lex := range localeLexicons {
		if len(lex.exclusionPreps) > 0 && !isCJKLocale(code) {
			escapedPreps := make([]string, len(lex.exclusionPreps))
			for i, p := range lex.exclusionPreps {
				escapedPreps[i] = regexp.QuoteMeta(p)
			}
			wordPat := `[\p{L}\p{N}][\p{L}\p{N}_-]*`
			termSep := `\s*,\s*`
			if lex.exclusionSplitRe != "" {
				termSep = `(?:\s*,\s*|\s+` + lex.exclusionSplitRe + `\s+)`
			}
			lex.reExclClause = regexp.MustCompile(`(?i)\s+(?:` + strings.Join(escapedPreps, "|") + `)\s+(` + wordPat + `(?:` + termSep + wordPat + `)*)`)
			lex.reExclSplit = regexp.MustCompile(`(?i)` + termSep)
			localeLexicons[code] = lex
		}
	}
}

func isCJKLocale(code string) bool {
	return code == "ja" || code == "zh" || code == "zh-Hant"
}

func lexiconForLocale(code string) localeLexicon {
	if lex, ok := localeLexicons[code]; ok {
		return lex
	}
	return localeLexicon{}
}

var localeLexicons = map[string]localeLexicon{
	"de": {
		andSeparators:  []string{" und "},
		thenSeparators: []string{", dann ", ", danach "},
		displayNouns:   []string{"bildschirm", "monitor", "anzeige"},
		displayPhrases: []displayPhraseDef{
			{phrases: []string{"ersten bildschirm", "erster bildschirm", "ersten monitor", "erster monitor", "erste anzeige", "bildschirm eins", "monitor eins"}, slotOut: "num:1"},
			{phrases: []string{"zweiten bildschirm", "zweiter bildschirm", "zweiten monitor", "zweiter monitor", "zweite anzeige", "bildschirm zwei", "monitor zwei"}, slotOut: "num:2"},
			{phrases: []string{"dritten bildschirm", "dritter bildschirm", "dritten monitor", "dritter monitor", "bildschirm drei"}, slotOut: "num:3"},
			{phrases: []string{"hauptbildschirm", "hauptmonitor", "hauptanzeige", "primären bildschirm", "primärer bildschirm", "primären monitor"}, slotOut: "primary"},
			{phrases: []string{"anderen bildschirm", "anderer bildschirm", "anderen monitor", "andere anzeige"}, slotOut: "other"},
			{phrases: []string{"hochformat", "hochformat-bildschirm", "hochformat bildschirm", "hochformat-monitor", "hochformat monitor", "vertikalen bildschirm", "vertikaler bildschirm", "vertikalen monitor", "vertikaler monitor", "hochkant"}, slotOut: "portrait"},
			{phrases: []string{"querformat", "querformat-bildschirm", "querformat bildschirm", "horizontalen bildschirm", "horizontaler bildschirm"}, slotOut: "landscape"},
			{phrases: []string{"ultrawide-bildschirm", "ultrawide-monitor", "breitbild", "breitbildschirm", "breiten bildschirm", "großen bildschirm", "großen monitor"}, slotOut: "ultrawide"},
			{phrases: []string{"linken bildschirm", "linker bildschirm", "linken monitor", "linker monitor", "linke anzeige"}, slotOut: "left"},
			{phrases: []string{"rechten bildschirm", "rechter bildschirm", "rechten monitor", "rechter monitor", "rechte anzeige"}, slotOut: "right"},
			{phrases: []string{"allen bildschirmen", "alle bildschirme", "allen monitoren", "alle monitore", "allen anzeigen", "alle anzeigen", "beiden bildschirmen", "beide bildschirme", "beiden monitoren", "beide monitore", "überall"}, slotOut: "all"},
		},
		providerPreps:     []string{"von ", "vom ", "aus dem ", "aus der ", "aus ", "über "},
		displayPreps:      []string{"auf dem ", "auf meinem ", "auf ", "für den ", "für meinen ", "für "},
		politePrefixes:    []string{"bitte ", "kannst du mir ", "kannst du ", "könntest du mir ", "könntest du ", "würdest du ", "ich möchte ", "ich hätte gern ", "ich hätte gerne ", "ich will "},
		politeSuffixes:    []string{" bitte", ", bitte", " jetzt", " sofort", " danke", " vielen dank"},
		rotationSpans:     []string{"zur rotation", "in die rotation", "zu meiner rotation", "in meine rotation", "zur wiedergabeliste"},
		exclusionPreps:    []string{"ohne", "exklusive", "außer"},
		exclusionSplitRe:  `oder`,
		questionLeads:     []string{"was", "wer", "wo", "wann", "warum", "wie", "welche", "welcher", "welches", "kannst", "könntest", "bist", "hast", "gibt"},
		explicitVerbLeads: []string{"zeig", "zeige", "gib", "suche", "such", "finde", "lade", "setze", "stelle", "mach", "leg", "lege", "füge", "füg", "speichere", "abonniere"},
	},
	"es": {
		andSeparators:  []string{" y "},
		thenSeparators: []string{", luego ", ", después ", ", entonces "},
		displayNouns:   []string{"pantalla", "monitor"},
		displayPhrases: []displayPhraseDef{
			{phrases: []string{"primera pantalla", "primer monitor", "pantalla uno", "monitor uno"}, slotOut: "num:1"},
			{phrases: []string{"segunda pantalla", "segundo monitor", "pantalla dos", "monitor dos"}, slotOut: "num:2"},
			{phrases: []string{"tercera pantalla", "tercer monitor", "pantalla tres"}, slotOut: "num:3"},
			{phrases: []string{"pantalla principal", "monitor principal", "principal"}, slotOut: "primary"},
			{phrases: []string{"otra pantalla", "otro monitor"}, slotOut: "other"},
			{phrases: []string{"pantalla vertical", "monitor vertical"}, slotOut: "portrait"},
			{phrases: []string{"pantalla horizontal", "monitor horizontal"}, slotOut: "landscape"},
			{phrases: []string{"pantalla ultraancha", "monitor ultraancho", "ultraancho", "pantalla ancha", "pantalla grande", "monitor grande"}, slotOut: "ultrawide"},
			{phrases: []string{"pantalla izquierda", "monitor izquierdo"}, slotOut: "left"},
			{phrases: []string{"pantalla derecha", "monitor derecho"}, slotOut: "right"},
			{phrases: []string{"todas las pantallas", "todos los monitores", "ambas pantallas", "ambos monitores", "todas", "todos"}, slotOut: "all"},
		},
		providerPreps:     []string{"del ", "de la ", "de ", "desde el ", "desde ", "en el ", "en "},
		displayPreps:      []string{"en la ", "en el ", "en mi ", "en ", "para la ", "para el ", "para "},
		politePrefixes:    []string{"por favor ", "puedes ", "podrías ", "podrias ", "me puedes ", "quiero ver ", "quiero ", "me gustaría ver ", "me gustaria ver "},
		politeSuffixes:    []string{" por favor", ", por favor", " ahora mismo", " ahora", " gracias"},
		rotationSpans:     []string{"a mi rotación", "a mi rotacion", "a la rotación", "a la rotacion", "en mi rotación", "a la colección", "a la coleccion"},
		exclusionPreps:    []string{"sin", "excluyendo", "excepto"},
		exclusionSplitRe:  `o`,
		questionLeads:     []string{"qué", "que", "quién", "quien", "dónde", "donde", "cuándo", "cuando", "por qué", "cómo", "como", "cuál", "cual", "cuáles", "puedes", "eres"},
		explicitVerbLeads: []string{"muestra", "muéstrame", "muestrame", "enseña", "enséñame", "pon", "ponme", "busca", "encuentra", "cambia", "añade", "anade", "agrega", "guarda"},
	},
	"fr": {
		andSeparators:  []string{" et "},
		thenSeparators: []string{", puis ", ", ensuite "},
		displayNouns:   []string{"écran", "ecran", "moniteur", "affichage"},
		displayPhrases: []displayPhraseDef{
			{phrases: []string{"premier écran", "premier ecran", "premier moniteur", "écran un", "ecran un"}, slotOut: "num:1"},
			{phrases: []string{"deuxième écran", "deuxieme ecran", "second écran", "second ecran", "deuxième moniteur", "second moniteur", "écran deux", "ecran deux"}, slotOut: "num:2"},
			{phrases: []string{"troisième écran", "troisieme ecran", "troisième moniteur", "écran trois"}, slotOut: "num:3"},
			{phrases: []string{"écran principal", "ecran principal", "moniteur principal", "principal"}, slotOut: "primary"},
			{phrases: []string{"autre écran", "autre ecran", "autre moniteur"}, slotOut: "other"},
			{phrases: []string{"écran vertical", "ecran vertical", "moniteur vertical", "écran portrait", "mode portrait"}, slotOut: "portrait"},
			{phrases: []string{"écran horizontal", "ecran horizontal", "moniteur horizontal", "écran paysage"}, slotOut: "landscape"},
			{phrases: []string{"écran ultralarge", "ecran ultralarge", "moniteur ultralarge", "ultralarge", "grand écran", "grand ecran"}, slotOut: "ultrawide"},
			{phrases: []string{"écran gauche", "ecran gauche", "écran de gauche", "ecran de gauche", "moniteur gauche", "moniteur de gauche"}, slotOut: "left"},
			{phrases: []string{"écran droit", "ecran droit", "écran de droite", "ecran de droite", "moniteur droit", "moniteur de droite"}, slotOut: "right"},
			{phrases: []string{"tous les écrans", "tous les ecrans", "tous les moniteurs", "les deux écrans", "les deux ecrans", "partout"}, slotOut: "all"},
		},
		providerPreps:     []string{"du ", "de la ", "de l'", "depuis le ", "depuis ", "de ", "via "},
		displayPreps:      []string{"sur l'", "sur le ", "sur mon ", "sur ", "pour l'", "pour le ", "pour "},
		politePrefixes:    []string{"s'il te plaît ", "s'il vous plaît ", "stp ", "svp ", "peux-tu ", "peux tu ", "pourrais-tu ", "je veux voir ", "je voudrais voir ", "je voudrais ", "j'aimerais "},
		politeSuffixes:    []string{" s'il te plaît", " s'il vous plaît", " stp", " svp", " maintenant", " tout de suite", " merci"},
		rotationSpans:     []string{"à ma rotation", "a ma rotation", "à la rotation", "a la rotation", "dans ma rotation"},
		exclusionPreps:    []string{"sans", "hors", "excepté"},
		exclusionSplitRe:  `ou`,
		questionLeads:     []string{"quel", "quelle", "quels", "quelles", "qui", "où", "ou", "quand", "pourquoi", "comment", "que", "qu'est-ce", "est-ce", "peux-tu", "es-tu"},
		explicitVerbLeads: []string{"montre", "montre-moi", "affiche", "mets", "mets-moi", "cherche", "recherche", "trouve", "change", "ajoute", "enregistre"},
	},
	"it": {
		andSeparators:  []string{" e "},
		thenSeparators: []string{", poi ", ", quindi "},
		displayNouns:   []string{"schermo", "monitor"},
		displayPhrases: []displayPhraseDef{
			{phrases: []string{"primo schermo", "primo monitor", "schermo uno", "monitor uno"}, slotOut: "num:1"},
			{phrases: []string{"secondo schermo", "secondo monitor", "schermo due", "monitor due"}, slotOut: "num:2"},
			{phrases: []string{"terzo schermo", "terzo monitor", "schermo tre"}, slotOut: "num:3"},
			{phrases: []string{"schermo principale", "monitor principale", "principale"}, slotOut: "primary"},
			{phrases: []string{"altro schermo", "altro monitor"}, slotOut: "other"},
			{phrases: []string{"schermo verticale", "monitor verticale"}, slotOut: "portrait"},
			{phrases: []string{"schermo orizzontale", "monitor orizzontale"}, slotOut: "landscape"},
			{phrases: []string{"schermo ultrawide", "monitor ultrawide", "schermo grande", "monitor grande", "panoramico"}, slotOut: "ultrawide"},
			{phrases: []string{"schermo sinistro", "schermo di sinistra", "monitor sinistro"}, slotOut: "left"},
			{phrases: []string{"schermo destro", "schermo di destra", "monitor destro"}, slotOut: "right"},
			{phrases: []string{"tutti gli schermi", "tutti i monitor", "entrambi gli schermi", "entrambi i monitor", "ovunque"}, slotOut: "all"},
		},
		providerPreps:     []string{"dal ", "dalla ", "da ", "sul ", "su "},
		displayPreps:      []string{"sullo ", "sul ", "sul mio ", "su ", "per lo ", "per il ", "per "},
		politePrefixes:    []string{"per favore ", "per piacere ", "puoi ", "potresti ", "vorrei vedere ", "vorrei ", "voglio vedere "},
		politeSuffixes:    []string{" per favore", ", per favore", " per piacere", " adesso", " ora", " subito", " grazie"},
		rotationSpans:     []string{"alla mia rotazione", "alla rotazione", "nella rotazione", "nella mia rotazione"},
		exclusionPreps:    []string{"senza", "escludendo", "tranne"},
		exclusionSplitRe:  `o`,
		questionLeads:     []string{"cosa", "che cosa", "chi", "dove", "quando", "perché", "perche", "come", "quale", "quali", "puoi", "sei"},
		explicitVerbLeads: []string{"mostra", "mostrami", "metti", "imposta", "cerca", "trova", "cambia", "aggiungi", "salva"},
	},
	"pt": {
		andSeparators:  []string{" e "},
		thenSeparators: []string{", depois ", ", então "},
		displayNouns:   []string{"tela", "ecrã", "ecra", "monitor"},
		displayPhrases: []displayPhraseDef{
			{phrases: []string{"primeira tela", "primeiro monitor", "primeiro ecrã", "tela um", "monitor um"}, slotOut: "num:1"},
			{phrases: []string{"segunda tela", "segundo monitor", "segundo ecrã", "tela dois", "monitor dois"}, slotOut: "num:2"},
			{phrases: []string{"terceira tela", "terceiro monitor", "tela três", "tela tres"}, slotOut: "num:3"},
			{phrases: []string{"tela principal", "monitor principal", "ecrã principal", "principal"}, slotOut: "primary"},
			{phrases: []string{"outra tela", "outro monitor", "outro ecrã"}, slotOut: "other"},
			{phrases: []string{"tela vertical", "monitor vertical", "ecrã vertical"}, slotOut: "portrait"},
			{phrases: []string{"tela horizontal", "monitor horizontal", "ecrã horizontal"}, slotOut: "landscape"},
			{phrases: []string{"tela ultrawide", "monitor ultrawide", "tela ultralarga", "tela grande", "monitor grande"}, slotOut: "ultrawide"},
			{phrases: []string{"tela esquerda", "tela da esquerda", "monitor esquerdo", "monitor da esquerda"}, slotOut: "left"},
			{phrases: []string{"tela direita", "tela da direita", "monitor direito", "monitor da direita"}, slotOut: "right"},
			{phrases: []string{"todas as telas", "todos os monitores", "todos os ecrãs", "ambas as telas", "ambos os monitores", "em tudo"}, slotOut: "all"},
		},
		providerPreps:     []string{"do ", "da ", "de ", "no ", "na "},
		displayPreps:      []string{"na ", "no ", "na minha ", "no meu ", "em ", "para a ", "para o "},
		politePrefixes:    []string{"por favor ", "você pode ", "voce pode ", "podes ", "poderia ", "quero ver ", "quero ", "gostaria de ver "},
		politeSuffixes:    []string{" por favor", ", por favor", " agora mesmo", " agora", " obrigado", " obrigada"},
		rotationSpans:     []string{"à minha rotação", "a minha rotacao", "à rotação", "a rotacao", "na rotação", "na minha rotação"},
		exclusionPreps:    []string{"sem", "excluindo", "exceto"},
		exclusionSplitRe:  `ou`,
		questionLeads:     []string{"o que", "que", "quem", "onde", "quando", "por que", "porque", "como", "qual", "quais", "você pode", "podes"},
		explicitVerbLeads: []string{"mostra", "mostre", "mostre-me", "coloca", "coloque", "põe", "poe", "define", "defina", "procura", "procure", "busca", "busque", "encontra", "muda", "mude", "adiciona", "adicione", "salva", "guarda"},
	},
	"ru": {
		andSeparators:  []string{" и ", " а на "},
		thenSeparators: []string{", затем ", ", потом "},
		displayNouns:   []string{"экран", "экране", "монитор", "мониторе", "дисплей", "дисплее"},
		displayPhrases: []displayPhraseDef{
			{phrases: []string{"первый экран", "первом экране", "первый монитор", "первом мониторе", "первый дисплей", "первом дисплее", "экран один", "экране один"}, slotOut: "num:1"},
			{phrases: []string{"второй экран", "втором экране", "второй монитор", "втором мониторе", "второй дисплей", "втором дисплее", "экран два", "экране два"}, slotOut: "num:2"},
			{phrases: []string{"третий экран", "третьем экране", "третий монитор", "третьем мониторе", "экран три"}, slotOut: "num:3"},
			{phrases: []string{"основной экран", "основном экране", "главный экран", "главном экране", "основной монитор", "основном мониторе", "главный монитор", "главном мониторе"}, slotOut: "primary"},
			{phrases: []string{"другой экран", "другом экране", "другой монитор", "другом мониторе", "второстепенный экран"}, slotOut: "other"},
			{phrases: []string{"вертикальный экран", "вертикальном экране", "вертикальный монитор", "вертикальном мониторе", "портретный экран", "портретном экране"}, slotOut: "portrait"},
			{phrases: []string{"горизонтальный экран", "горизонтальном экране", "горизонтальный монитор", "горизонтальном мониторе"}, slotOut: "landscape"},
			{phrases: []string{"ультраширокий экран", "ультрашироком экране", "широкий экран", "широком экране", "широкоформатный монитор", "большой экран", "большом экране"}, slotOut: "ultrawide"},
			{phrases: []string{"левый экран", "левом экране", "левый монитор", "левом мониторе"}, slotOut: "left"},
			{phrases: []string{"правый экран", "правом экране", "правый монитор", "правом мониторе"}, slotOut: "right"},
			{phrases: []string{"все экраны", "всех экранах", "все мониторы", "всех мониторах", "оба экрана", "обоих экранах", "оба монитора", "обоих мониторах", "везде"}, slotOut: "all"},
		},
		providerPreps:     []string{"из ", "с ", "в ", "от "},
		displayPreps:      []string{"на моем ", "на моём ", "на ", "для "},
		politePrefixes:    []string{"пожалуйста ", "можешь ", "не мог бы ты ", "хочу увидеть ", "хочу "},
		politeSuffixes:    []string{" пожалуйста", ", пожалуйста", " прямо сейчас", " сейчас", " спасибо"},
		rotationSpans:     []string{"в ротацию", "в мою ротацию", "в список ротации", "в подборку"},
		exclusionPreps:    []string{"без", "исключая", "кроме"},
		exclusionSplitRe:  `или`,
		questionLeads:     []string{"что", "кто", "где", "когда", "почему", "зачем", "как", "какой", "какая", "какие", "сколько", "можешь"},
		explicitVerbLeads: []string{"покажи", "показать", "поставь", "установи", "включи", "найди", "найти", "ищи", "смени", "добавь", "добавить", "сохрани"},
	},
	"uk": {
		andSeparators:  []string{" і ", " та ", " й "},
		thenSeparators: []string{", потім ", ", після цього "},
		displayNouns:   []string{"екран", "екрані", "монітор", "моніторі", "дисплей", "дисплеї"},
		displayPhrases: []displayPhraseDef{
			{phrases: []string{"перший екран", "першому екрані", "перший монітор", "першому моніторі", "перший дисплей", "першому дисплеї", "екран один"}, slotOut: "num:1"},
			{phrases: []string{"другий екран", "другому екрані", "другий монітор", "другому моніторі", "другий дисплей", "другому дисплеї", "екран два"}, slotOut: "num:2"},
			{phrases: []string{"третій екран", "третьому екрані", "третій монітор", "третьому моніторі", "екран три"}, slotOut: "num:3"},
			{phrases: []string{"основний екран", "основному екрані", "головний екран", "головному екрані", "основний монітор", "основному моніторі", "головний монітор"}, slotOut: "primary"},
			{phrases: []string{"інший екран", "іншому екрані", "інший монітор", "іншому моніторі"}, slotOut: "other"},
			{phrases: []string{"вертикальний екран", "вертикальному екрані", "вертикальний монітор", "вертикальному моніторі", "портретний екран", "портретному екрані"}, slotOut: "portrait"},
			{phrases: []string{"горизонтальний екран", "горизонтальному екрані", "горизонтальний монітор", "горизонтальному моніторі"}, slotOut: "landscape"},
			{phrases: []string{"ультраширокий екран", "ультраширокому екрані", "широкий екран", "широкому екрані", "великий екран", "великому екрані"}, slotOut: "ultrawide"},
			{phrases: []string{"лівий екран", "лівому екрані", "лівий монітор", "лівому моніторі"}, slotOut: "left"},
			{phrases: []string{"правий екран", "правому екрані", "правий монітор", "правому моніторі"}, slotOut: "right"},
			{phrases: []string{"всі екрани", "усі екрани", "всіх екранах", "усіх екранах", "всі монітори", "усі монітори", "всіх моніторах", "усіх моніторах", "обидва екрани", "обох екранах", "всюди"}, slotOut: "all"},
		},
		providerPreps:     []string{"з ", "із ", "від ", "у ", "в "},
		displayPreps:      []string{"на моєму ", "на ", "для "},
		politePrefixes:    []string{"будь ласка ", "чи можеш ти ", "можеш ", "хочу побачити ", "хочу "},
		politeSuffixes:    []string{" будь ласка", ", будь ласка", " просто зараз", " зараз", " дякую"},
		rotationSpans:     []string{"до ротації", "у ротацію", "в ротацію", "до моєї ротації"},
		exclusionPreps:    []string{"без", "крім", "окрім"},
		exclusionSplitRe:  `або`,
		questionLeads:     []string{"що", "хто", "де", "коли", "чому", "як", "який", "яка", "які", "скільки", "чи"},
		explicitVerbLeads: []string{"покажи", "показати", "постав", "встанови", "знайди", "знайти", "шукай", "зміни", "додай", "додати", "збережи"},
	},
	"ja": {
		andSeparators:   []string{"、また", "、そして"},
		thenSeparators:  []string{"、それから", "、次に"},
		cjkDisplayNouns: []string{"ディスプレイ", "モニター", "モニタ", "画面", "スクリーン"},
		displayPhrases: []displayPhraseDef{
			{phrases: []string{"最初の画面", "最初のディスプレイ", "最初のモニター"}, slotOut: "num:1"},
			{phrases: []string{"2番目の画面", "2つ目の画面", "二番目の画面"}, slotOut: "num:2"},
			{phrases: []string{"メイン画面", "メインディスプレイ", "メインモニター", "主画面", "プライマリ画面", "プライマリディスプレイ"}, slotOut: "primary"},
			{phrases: []string{"別の画面", "もう一方の画面", "サブ画面", "サブモニター", "サブディスプレイ"}, slotOut: "other"},
			{phrases: []string{"縦画面", "縦向き画面", "縦モニター", "縦ディスプレイ", "ポートレート画面", "縦長画面"}, slotOut: "portrait"},
			{phrases: []string{"横画面", "横向き画面", "横モニター", "横ディスプレイ"}, slotOut: "landscape"},
			{phrases: []string{"ウルトラワイド", "ウルトラワイド画面", "ウルトラワイドモニター", "ワイド画面", "大きい画面"}, slotOut: "ultrawide"},
			{phrases: []string{"左の画面", "左画面", "左モニター", "左のモニター", "左ディスプレイ"}, slotOut: "left"},
			{phrases: []string{"右の画面", "右画面", "右モニター", "右のモニター", "右ディスプレイ"}, slotOut: "right"},
			{phrases: []string{"すべての画面", "全ての画面", "全画面", "全部の画面", "すべてのディスプレイ", "全モニター", "両方の画面"}, slotOut: "all"},
		},
		providerPostps:    []string{"から", "で"},
		displayPostps:     []string{"に", "で", "の"},
		politePrefixes:    []string{"すみません、", "すみません", "ねえChilli、", "Chilli、"},
		politeSuffixes:    []string{"してください", "して下さい", "お願いします", "ください", "今すぐ", "ありがとう"},
		rotationSpans:     []string{"ローテーションに", "プレイリストに"},
		exclusionPostps:   []string{"なしで", "抜きで", "なし", "抜き"},
		questionLeads:     []string{"なに", "なんで", "何", "だれ", "誰", "どこ", "いつ", "なぜ", "どうして", "どうやって"},
		explicitVerbTails: []string{"を表示", "を見せて", "に設定", "にして", "に変えて", "を検索", "を探して", "を追加", "を登録"},
	},
	"zh": {
		andSeparators:   []string{"，并且", "，同时"},
		thenSeparators:  []string{"，然后", "，接着"},
		cjkDisplayNouns: []string{"显示器", "屏幕", "显示屏"},
		displayPhrases: []displayPhraseDef{
			{phrases: []string{"第一屏幕", "第一个屏幕", "第一显示器", "第一个显示器", "一号屏幕", "一号显示器"}, slotOut: "num:1"},
			{phrases: []string{"第二屏幕", "第二个屏幕", "第二显示器", "第二个显示器", "二号屏幕", "二号显示器"}, slotOut: "num:2"},
			{phrases: []string{"第三屏幕", "第三个屏幕", "第三显示器", "三号屏幕", "三号显示器"}, slotOut: "num:3"},
			{phrases: []string{"主屏幕", "主屏", "主显示器"}, slotOut: "primary"},
			{phrases: []string{"副屏", "另一个屏幕", "另一块屏幕", "另一个显示器"}, slotOut: "other"},
			{phrases: []string{"竖屏", "竖向屏幕", "竖向显示器", "纵向屏幕"}, slotOut: "portrait"},
			{phrases: []string{"横屏", "横向屏幕", "横向显示器"}, slotOut: "landscape"},
			{phrases: []string{"带鱼屏", "超宽屏", "超宽显示器", "宽屏", "大屏幕"}, slotOut: "ultrawide"},
			{phrases: []string{"左屏", "左边屏幕", "左侧屏幕", "左边显示器", "左侧显示器"}, slotOut: "left"},
			{phrases: []string{"右屏", "右边屏幕", "右侧屏幕", "右边显示器", "右侧显示器"}, slotOut: "right"},
			{phrases: []string{"所有屏幕", "全部屏幕", "所有显示器", "全部显示器", "两个屏幕", "双屏"}, slotOut: "all"},
		},
		providerPreps:     []string{"从", "来自", "在"},
		displayPreps:      []string{"在"},
		displayPostps:     []string{"上"},
		politePrefixes:    []string{"请问", "请帮我", "帮我", "麻烦你", "麻烦", "请", "我想看", "我想要"},
		politeSuffixes:    []string{"谢谢", "好吗", "吧", "马上", "现在"},
		rotationSpans:     []string{"添加到轮播", "加到轮播", "加入轮播", "到轮播", "进轮播", "到播放列表"},
		exclusionPreps:    []string{"不含", "不要", "没有", "排除", "去掉"},
		questionLeads:     []string{"什么", "谁", "哪里", "为什么", "怎么", "如何", "哪个", "哪些"},
		explicitVerbLeads: []string{"显示", "展示", "换上", "换成", "设为", "设置", "搜索", "查找", "找", "添加", "把"},
	},
	"zh-Hant": {
		andSeparators:   []string{"，並且", "，同時"},
		thenSeparators:  []string{"，然後", "，接著"},
		cjkDisplayNouns: []string{"顯示器", "螢幕", "顯示屏"},
		displayPhrases: []displayPhraseDef{
			{phrases: []string{"第一螢幕", "第一個螢幕", "第一顯示器", "第一個顯示器", "一號螢幕", "一號顯示器"}, slotOut: "num:1"},
			{phrases: []string{"第二螢幕", "第二個螢幕", "第二顯示器", "第二個顯示器", "二號螢幕", "二號顯示器"}, slotOut: "num:2"},
			{phrases: []string{"第三螢幕", "第三個螢幕", "第三顯示器", "三號螢幕", "三號顯示器"}, slotOut: "num:3"},
			{phrases: []string{"主螢幕", "主顯示器", "主畫面"}, slotOut: "primary"},
			{phrases: []string{"副螢幕", "另一個螢幕", "另一塊螢幕", "另一個顯示器"}, slotOut: "other"},
			{phrases: []string{"直向螢幕", "豎屏", "直立螢幕", "直向顯示器", "垂直螢幕"}, slotOut: "portrait"},
			{phrases: []string{"橫向螢幕", "橫屏", "橫向顯示器", "水平螢幕"}, slotOut: "landscape"},
			{phrases: []string{"超寬螢幕", "超寬顯示器", "寬螢幕", "大螢幕"}, slotOut: "ultrawide"},
			{phrases: []string{"左邊螢幕", "左側螢幕", "左螢幕", "左邊顯示器", "左側顯示器"}, slotOut: "left"},
			{phrases: []string{"右邊螢幕", "右側螢幕", "右螢幕", "右邊顯示器", "右側顯示器"}, slotOut: "right"},
			{phrases: []string{"所有螢幕", "全部螢幕", "所有顯示器", "全部顯示器", "兩個螢幕", "雙螢幕"}, slotOut: "all"},
		},
		providerPreps:     []string{"從", "來自", "在"},
		displayPreps:      []string{"在"},
		displayPostps:     []string{"上"},
		politePrefixes:    []string{"請問", "請幫我", "幫我", "麻煩你", "麻煩", "請", "我想看", "我想要"},
		politeSuffixes:    []string{"謝謝", "好嗎", "吧", "馬上", "現在"},
		rotationSpans:     []string{"新增到輪播", "加到輪播", "加入輪播", "到輪播", "進輪播", "到播放清單"},
		exclusionPreps:    []string{"不含", "不要", "沒有", "排除", "去掉"},
		questionLeads:     []string{"什麼", "誰", "哪裡", "為什麼", "怎麼", "如何", "哪個", "哪些"},
		explicitVerbLeads: []string{"顯示", "展示", "換上", "換成", "設為", "設定", "搜尋", "查找", "找", "新增", "加入", "把"},
	},
}

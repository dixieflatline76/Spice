package askchilli

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/bytectlgo/hassil/pkg/intents"
	"github.com/dixieflatline76/Spice/v3/pkg/i18n"
)

func buildDynamicSlotLists(ctx ParseContext) map[string]intents.SlotList {
	displayValues := make([]intents.TextSlotValue, 0, 96)
	seenDisplay := make(map[string]bool, 96)
	addDisplay := func(phrase, out string) {
		norm := strings.ToLower(strings.TrimSpace(phrase))
		if norm == "" || seenDisplay[norm] {
			return
		}
		seenDisplay[norm] = true
		displayValues = append(displayValues, intents.TextSlotValue{
			TextIn:   intents.NewTextChunk(norm),
			ValueOut: out,
		})
	}

	numWords := []string{"", "one", "two", "three", "four", "five", "six", "seven", "eight", "nine"}
	maxNum := 9
	for _, d := range ctx.Displays {
		if d.DisplayNumber > maxNum {
			maxNum = d.DisplayNumber
		}
	}
	for n := 1; n <= maxNum; n++ {
		out := fmt.Sprintf("num:%d", n)
		ns := strconv.Itoa(n)
		for _, noun := range []string{"display", "monitor", "screen"} {
			addDisplay(noun+" "+ns, out)
			addDisplay(noun+" #"+ns, out)
			if n < len(numWords) {
				addDisplay(noun+" "+numWords[n], out)
			}
		}
		addDisplay("#"+ns, out)
	}

	ordinalWords := []struct {
		words []string
		num   int
	}{
		{words: []string{"first", "1st"}, num: 1},
		{words: []string{"second", "2nd"}, num: 2},
		{words: []string{"third", "3rd"}, num: 3},
		{words: []string{"fourth", "4th"}, num: 4},
	}
	for _, ord := range ordinalWords {
		out := fmt.Sprintf("num:%d", ord.num)
		for _, w := range ord.words {
			for _, noun := range []string{"display", "monitor", "screen"} {
				addDisplay(w+" "+noun, out)
			}
		}
	}

	for _, p := range []string{"primary", "main", "primary display", "main display", "primary screen", "main screen", "primary monitor", "main monitor", "primary one", "main one"} {
		addDisplay(p, "primary")
	}
	for _, p := range []string{"other", "other display", "other monitor", "other screen", "other one"} {
		addDisplay(p, "other")
	}
	for _, p := range []string{"vertical", "portrait", "tall", "vertical display", "portrait display", "tall display", "vertical monitor", "portrait monitor", "tall monitor", "vertical screen", "portrait screen", "tall screen", "vertical one", "portrait one"} {
		addDisplay(p, "portrait")
	}
	for _, p := range []string{"landscape", "horizontal", "landscape display", "horizontal display", "landscape monitor", "horizontal monitor", "landscape screen", "horizontal screen", "landscape one"} {
		addDisplay(p, "landscape")
	}
	for _, p := range []string{"ultrawide", "widescreen", "wide", "big", "ultrawide display", "widescreen display", "wide display", "big display", "ultrawide monitor", "widescreen monitor", "wide monitor", "big monitor", "ultrawide screen", "widescreen screen", "wide screen", "big screen", "ultrawide one", "wide one", "big one"} {
		addDisplay(p, "ultrawide")
	}
	for _, p := range []string{"left", "leftmost", "left display", "leftmost display", "left monitor", "leftmost monitor", "left screen", "leftmost screen", "left one"} {
		addDisplay(p, "left")
	}
	for _, p := range []string{"right", "rightmost", "right display", "rightmost display", "right monitor", "rightmost monitor", "right screen", "rightmost screen", "right one"} {
		addDisplay(p, "right")
	}
	for _, p := range []string{"all", "both", "everywhere", "all displays", "all monitors", "all screens", "every display", "every monitor", "every screen", "both displays", "both screens", "both monitors"} {
		addDisplay(p, "all")
	}

	// Merge active-locale display phrases alongside English so native commands and bilingual code-switching both resolve cleanly.
	code := normalizeLocaleCode(ctx.Language)
	if code != "en" {
		for _, lp := range localizedDisplayPhrases(ctx, code) {
			addDisplay(lp.phrase, lp.out)
		}
	}

	providerValues := make([]intents.TextSlotValue, 0, len(ctx.Providers)*3)
	seenAlias := make(map[string]bool)
	for _, p := range ctx.Providers {
		slug := p.CanonicalSlug()
		candidates := make([]string, 0, len(p.Aliases)+2)
		candidates = append(candidates, p.Aliases...)
		candidates = append(candidates, p.Title, p.ID)
		for _, rawAlias := range candidates {
			a := strings.ToLower(strings.TrimSpace(rawAlias))
			if a == "" || seenAlias[a] {
				continue
			}
			seenAlias[a] = true
			providerValues = append(providerValues, intents.TextSlotValue{
				TextIn:   intents.NewTextChunk(a),
				ValueOut: slug,
			})
		}
	}

	return map[string]intents.SlotList{
		"query": &intents.WildcardSlotList{Name: "query"},
		"display": &intents.TextSlotList{
			Name:   "display",
			Values: displayValues,
		},
		"provider": &intents.TextSlotList{
			Name:   "provider",
			Values: providerValues,
		},
	}
}

func resolveDisplaySlot(slotVal string, action ActionKind, ctx ParseContext) ([]int, string) {
	if slotVal == "" {
		if ctx.DefaultMonitorID >= 0 {
			for _, d := range ctx.Displays {
				if d.MonitorID == ctx.DefaultMonitorID {
					return []int{d.DisplayNumber}, ""
				}
			}
		}
		if action.RequiresSingleDisplayDefault() {
			for _, d := range ctx.Displays {
				if d.Primary {
					return []int{d.DisplayNumber}, ""
				}
			}
			if len(ctx.Displays) > 0 {
				return []int{ctx.Displays[0].DisplayNumber}, ""
			}
		}
		return nil, ""
	}

	switch {
	case slotVal == "all":
		return nil, ""
	case slotVal == "primary":
		for _, d := range ctx.Displays {
			if d.Primary {
				return []int{d.DisplayNumber}, ""
			}
		}
		if len(ctx.Displays) > 0 {
			return []int{ctx.Displays[0].DisplayNumber}, ""
		}
		return nil, i18n.T("No displays connected")
	case slotVal == "other":
		if len(ctx.Displays) < 2 {
			return nil, i18n.T("Only 1 display is connected")
		}
		if ctx.DefaultMonitorID >= 0 {
			return filterDisplaysByFlag(ctx.Displays, func(d DisplayDescriptor) bool { return d.MonitorID != ctx.DefaultMonitorID }, i18n.T("No other display connected"))
		}
		if nonPrimary, errStr := filterDisplaysByFlag(ctx.Displays, func(d DisplayDescriptor) bool { return !d.Primary }, ""); errStr == "" && len(nonPrimary) > 0 {
			return nonPrimary, ""
		}
		return []int{ctx.Displays[1].DisplayNumber}, ""
	case slotVal == "portrait":
		return filterDisplaysByFlag(ctx.Displays, func(d DisplayDescriptor) bool { return d.Portrait }, i18n.T("No portrait display connected"))
	case slotVal == "landscape":
		return filterDisplaysByFlag(ctx.Displays, func(d DisplayDescriptor) bool { return d.Landscape || (!d.Portrait && len(ctx.Displays) > 0) }, i18n.T("No landscape display connected"))
	case slotVal == "ultrawide":
		return filterDisplaysByFlag(ctx.Displays, func(d DisplayDescriptor) bool { return d.Ultrawide }, i18n.T("No ultrawide display connected"))
	case slotVal == "left":
		return filterDisplaysByFlag(ctx.Displays, func(d DisplayDescriptor) bool { return d.Leftmost }, i18n.T("No left display connected"))
	case slotVal == "right":
		return filterDisplaysByFlag(ctx.Displays, func(d DisplayDescriptor) bool { return d.Rightmost }, i18n.T("No right display connected"))
	case strings.HasPrefix(slotVal, "num:"):
		num, err := strconv.Atoi(strings.TrimPrefix(slotVal, "num:"))
		if err != nil || num <= 0 {
			return nil, i18n.T("Invalid display number")
		}
		for _, d := range ctx.Displays {
			if d.DisplayNumber == num {
				return []int{num}, ""
			}
		}
		return nil, i18n.Tf("Display {{.ID}} is not connected ({{.Count}} available)", map[string]any{
			"ID":    num,
			"Count": len(ctx.Displays),
		})
	default:
		return nil, ""
	}
}

func filterDisplaysByFlag(displays []DisplayDescriptor, pred func(DisplayDescriptor) bool, emptyErr string) ([]int, string) {
	var matched []int
	for _, d := range displays {
		if pred(d) {
			matched = append(matched, d.DisplayNumber)
		}
	}
	if len(matched) == 0 {
		return nil, emptyErr
	}
	return matched, ""
}

func mapDisplayPhraseToSlot(phrase string) string {
	low := strings.ToLower(collapseSpaces(phrase))
	switch {
	case strings.Contains(low, "primary") || strings.Contains(low, "main"):
		return "primary"
	case strings.Contains(low, "other"):
		return "other"
	case strings.Contains(low, "portrait") || strings.Contains(low, "vertical") || strings.Contains(low, "tall"):
		return "portrait"
	case strings.Contains(low, "ultrawide") || strings.Contains(low, "widescreen") || strings.Contains(low, "wide") || strings.Contains(low, "big"):
		return "ultrawide"
	case strings.Contains(low, "landscape") || strings.Contains(low, "horizontal"):
		return "landscape"
	case strings.Contains(low, "left"):
		return "left"
	case strings.Contains(low, "right"):
		return "right"
	case strings.Contains(low, "all") || strings.Contains(low, "every") || strings.Contains(low, "both"):
		return "all"
	}
	numWords := map[string]int{
		"one": 1, "first": 1, "1st": 1,
		"two": 2, "second": 2, "2nd": 2,
		"three": 3, "third": 3, "3rd": 3,
		"four": 4, "fourth": 4, "4th": 4,
		"five": 5, "six": 6, "seven": 7, "eight": 8, "nine": 9,
	}
	for _, tok := range strings.Fields(low) {
		t := strings.TrimPrefix(tok, "#")
		if n, err := strconv.Atoi(t); err == nil && n > 0 {
			return fmt.Sprintf("num:%d", n)
		}
		if n, ok := numWords[t]; ok {
			return fmt.Sprintf("num:%d", n)
		}
	}
	return ""
}

func extractFallbackSlots(work string, ctx ParseContext) (query, displaySlot, providerSlug string, hadVerb bool) {
	cur := collapseSpaces(work)
	code := normalizeLocaleCode(ctx.Language)

	// 1. Extract prepositional display target (English + localized prepositions/postpositions).
	if loc := reFallbackDisplayPrep.FindStringSubmatchIndex(cur); loc != nil {
		captured := strings.TrimSpace(cur[loc[2]:loc[3]])
		if mapped := mapDisplayPhraseToSlot(captured); mapped != "" {
			displaySlot = mapped
			cur = collapseSpaces(cur[:loc[0]] + " " + cur[loc[1]:])
		}
	}
	if displaySlot == "" && code != "en" {
		cur, displaySlot = extractLocalizedFallbackDisplay(cur, ctx, code)
	}

	// 2. Extract prepositional/postpositional provider alias without runtime regexp compilation.
	cur, providerSlug = extractPrepositionalProvider(cur, ctx.Providers, code)

	// 3. Strip leading/trailing imperative show verb if present after excising spans.
	if reFallbackShowPrefix.MatchString(cur) {
		hadVerb = true
		cur = strings.TrimSpace(reFallbackShowPrefix.ReplaceAllString(cur, ""))
	} else if code != "en" {
		lex := lexiconForLocale(code)
		trimmed := stripLocalePrefixes(cur, lex.explicitVerbLeads)
		if trimmed != cur {
			hadVerb = true
			cur = trimmed
		} else {
			trimmedTail := stripLocaleSuffixes(cur, lex.explicitVerbTails)
			if trimmedTail != cur {
				hadVerb = true
				cur = trimmedTail
			}
		}
	}

	return collapseSpaces(cur), displaySlot, providerSlug, hadVerb
}

func localizedDisplayPhrases(ctx ParseContext, code string) []struct {
	phrase string
	out    string
} {
	lex := lexiconForLocale(code)
	maxNum := 9
	for _, d := range ctx.Displays {
		if d.DisplayNumber > maxNum {
			maxNum = d.DisplayNumber
		}
	}
	var out []struct {
		phrase string
		out    string
	}
	add := func(p, o string) {
		norm := strings.ToLower(strings.TrimSpace(p))
		if norm != "" {
			out = append(out, struct {
				phrase string
				out    string
			}{phrase: norm, out: o})
		}
	}
	for n := 1; n <= maxNum; n++ {
		slot := fmt.Sprintf("num:%d", n)
		ns := strconv.Itoa(n)
		for _, noun := range lex.displayNouns {
			add(noun+" "+ns, slot)
			add(noun+" #"+ns, slot)
		}
		for _, noun := range lex.cjkDisplayNouns {
			add(noun+ns, slot)
			add(noun+"#"+ns, slot)
			add("第"+ns+noun, slot)
			switch code {
			case "ja":
				add(ns+"番"+noun, slot)
				add(ns+"番目の"+noun, slot)
				add(ns+"つ目の"+noun, slot)
			case "zh":
				add("第"+ns+"个"+noun, slot)
				add(ns+"号"+noun, slot)
			case "zh-Hant":
				add("第"+ns+"個"+noun, slot)
				add(ns+"號"+noun, slot)
			}
		}
	}
	for _, def := range lex.displayPhrases {
		for _, p := range def.phrases {
			add(p, def.slotOut)
		}
	}
	return out
}

func extractLocalizedFallbackDisplay(cur string, ctx ParseContext, code string) (cleaned, slot string) {
	lex := lexiconForLocale(code)
	locPhrases := localizedDisplayPhrases(ctx, code)
	type cand struct {
		token string
		out   string
	}
	var cands []cand
	for _, lp := range locPhrases {
		for _, prep := range lex.displayPreps {
			cands = append(cands, cand{token: prep + lp.phrase, out: lp.out})
			for _, postp := range lex.displayPostps {
				cands = append(cands, cand{token: prep + lp.phrase + postp, out: lp.out})
			}
		}
		if len(lex.displayPreps) == 0 {
			for _, postp := range lex.displayPostps {
				cands = append(cands, cand{token: lp.phrase + postp, out: lp.out})
			}
		}
	}
	sort.Slice(cands, func(i, j int) bool { return len(cands[i].token) > len(cands[j].token) })
	for _, c := range cands {
		if idx := indexCaseInsensitive(cur, c.token); idx >= 0 {
			end := idx + len(c.token)
			leftOK := isCJKLocale(code) || idx == 0 || !prevRuneIsWord(cur, idx)
			rightOK := isCJKLocale(code) || end == len(cur) || !nextRuneIsWord(cur, end)
			if leftOK && rightOK {
				return collapseSpaces(cur[:idx] + " " + cur[end:]), c.out
			}
		}
	}
	return cur, ""
}

var providerPrepositions = []string{
	"from the ", "via the ", "in the ", "on the ",
	"from ", "via ", "in ", "on ",
}

func extractPrepositionalProvider(cur string, providers []ProviderDescriptor, localeCode string) (cleaned, slug string) {
	if cur == "" || len(providers) == 0 {
		return cur, ""
	}
	type aliasEntry struct {
		alias string
		slug  string
	}
	seen := make(map[string]bool, len(providers)*3)
	aliases := make([]aliasEntry, 0, len(providers)*3)
	for _, p := range providers {
		pSlug := p.CanonicalSlug()
		for _, raw := range append(append([]string(nil), p.Aliases...), p.Title, p.ID) {
			a := collapseSpaces(strings.ToLower(raw))
			if a != "" && !seen[a] {
				seen[a] = true
				aliases = append(aliases, aliasEntry{alias: a, slug: pSlug})
			}
		}
	}
	sort.Slice(aliases, func(i, j int) bool { return len(aliases[i].alias) > len(aliases[j].alias) })

	lex := lexiconForLocale(localeCode)
	preps := append([]string(nil), providerPrepositions...)
	preps = append(preps, lex.providerPreps...)

	for _, entry := range aliases {
		for _, prep := range preps {
			target := prep + entry.alias
			if idx := indexCaseInsensitive(cur, target); idx >= 0 {
				end := idx + len(target)
				leftOK := isCJKLocale(localeCode) || idx == 0 || !prevRuneIsWord(cur, idx)
				rightOK := isCJKLocale(localeCode) || end == len(cur) || !nextRuneIsWord(cur, end)
				if leftOK && rightOK {
					return collapseSpaces(cur[:idx] + " " + cur[end:]), entry.slug
				}
			}
		}
		for _, postp := range lex.providerPostps {
			target := entry.alias + postp
			if idx := indexCaseInsensitive(cur, target); idx >= 0 {
				end := idx + len(target)
				return collapseSpaces(cur[:idx] + " " + cur[end:]), entry.slug
			}
		}
	}
	return cur, ""
}

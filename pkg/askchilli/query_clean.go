package askchilli

import (
	"strings"
	"unicode/utf8"

	"github.com/dixieflatline76/Spice/v3/pkg/provider"
)

// cjkExclusionNouns lists known CJK exclusion targets sorted longest-first for deterministic
// space-free extraction (e.g. "人なしで霧の森", "不含人物的迷雾森林", "文字抜きでサイバーパンク").
var cjkExclusionNouns = []string{
	"ウォーターマーク",
	"生成ai",
	"テキスト",
	"アニメ",
	"自動車",
	"クルマ",
	"人間",
	"人物",
	"人々",
	"人影",
	"人群",
	"文字",
	"字幕",
	"透かし",
	"水印",
	"ロゴ",
	"标志",
	"標誌",
	"汽车",
	"车辆",
	"汽車",
	"車輛",
	"建物",
	"ビル",
	"建筑",
	"建築",
	"动漫",
	"動漫",
	"人",
	"車",
	"字",
}

func extractQuotedSubject(s string) (quoted string, remainder string, ok bool) {
	bestStart := -1
	bestOpenLen := 0
	bestClose := ""

	for _, pq := range pairedQuotes {
		idx := strings.Index(s, pq.open)
		if idx < 0 {
			continue
		}
		afterOpen := idx + len(pq.open)
		if !strings.Contains(s[afterOpen:], pq.close) {
			continue
		}
		if bestStart < 0 || idx < bestStart {
			bestStart = idx
			bestOpenLen = len(pq.open)
			bestClose = pq.close
		}
	}
	if bestStart < 0 {
		return "", s, false
	}

	contentStart := bestStart + bestOpenLen
	relEnd := strings.Index(s[contentStart:], bestClose)
	endIdx := contentStart + relEnd
	quoted = strings.TrimSpace(s[contentStart:endIdx])
	if quoted == "" {
		return "", s, false
	}
	remainder = strings.TrimSpace(s[:bestStart] + " __QUOTED_SUBJECT__ " + s[endIdx+len(bestClose):])
	return quoted, remainder, true
}

func extractExclusions(s string, localeCode string) (cleaned string, exclusions []string) {
	seen := make(map[string]bool)
	addTerm := func(raw string) {
		term := canonicalExclusionTag(raw)
		if term == "" || seen[term] {
			return
		}
		seen[term] = true
		exclusions = append(exclusions, term)
	}

	out := reExclusionClause.ReplaceAllStringFunc(s, func(match string) string {
		sub := reExclusionClause.FindStringSubmatch(match)
		if len(sub) > 1 {
			for _, p := range reExclusionSplit.Split(sub[1], -1) {
				addTerm(p)
			}
		}
		return " "
	})

	lex := lexiconForLocale(localeCode)
	out = extractLocaleExclusions(out, localeCode, lex, addTerm)

	out = reDashExclusion.ReplaceAllStringFunc(out, func(match string) string {
		sub := reDashExclusion.FindStringSubmatch(match)
		if len(sub) > 1 {
			addTerm(sub[1])
		}
		return " "
	})

	return collapseSpaces(out), exclusions
}

func extractLocaleExclusions(s string, localeCode string, lex localeLexicon, addTerm func(string)) string {
	out := s
	if lex.reExclClause != nil && lex.reExclSplit != nil {
		out = lex.reExclClause.ReplaceAllStringFunc(out, func(match string) string {
			sub := lex.reExclClause.FindStringSubmatch(match)
			if len(sub) > 1 {
				for _, p := range lex.reExclSplit.Split(sub[1], -1) {
					addTerm(p)
				}
			}
			return " "
		})
	}

	if len(lex.exclusionPostps) > 0 {
		for {
			bestIdx := -1
			bestLen := 0
			bestNoun := ""
			for _, noun := range cjkExclusionNouns {
				for _, postp := range lex.exclusionPostps {
					pat := noun + postp
					for _, suffix := range []string{"の", "、", ""} {
						token := pat + suffix
						idx := indexCaseInsensitive(out, token)
						if idx >= 0 && (bestIdx < 0 || idx < bestIdx || (idx == bestIdx && len(token) > bestLen)) {
							bestIdx = idx
							bestLen = len(token)
							bestNoun = noun
						}
					}
				}
			}
			if bestIdx < 0 {
				break
			}
			addTerm(bestNoun)
			out = out[:bestIdx] + " " + out[bestIdx+bestLen:]
		}
	}

	if isCJKLocale(localeCode) && len(lex.exclusionPreps) > 0 {
		for {
			bestIdx := -1
			bestLen := 0
			bestNoun := ""
			for _, prep := range lex.exclusionPreps {
				for _, noun := range cjkExclusionNouns {
					for _, wrap := range []struct {
						lead string
						tail string
					}{
						{"，", "的"}, {",", "的"}, {"", "的"},
						{"，", ""}, {",", ""}, {" ", ""}, {"", ""},
					} {
						token := wrap.lead + prep + noun + wrap.tail
						idx := indexCaseInsensitive(out, token)
						if idx >= 0 && (bestIdx < 0 || idx < bestIdx || (idx == bestIdx && len(token) > bestLen)) {
							bestIdx = idx
							bestLen = len(token)
							bestNoun = noun
						}
					}
				}
			}
			if bestIdx < 0 {
				break
			}
			addTerm(bestNoun)
			out = out[:bestIdx] + out[bestIdx+bestLen:]
		}
	}
	return out
}

func indexCaseInsensitive(s, sub string) int {
	if sub == "" {
		return -1
	}
	n := len(sub)
	for i := range s {
		if len(s)-i < n {
			break
		}
		if strings.EqualFold(s[i:i+n], sub) {
			return i
		}
	}
	return -1
}

func stripRotationPhrase(s string, localeCode string) (cleaned string, matched bool) {
	out := s
	if reToRotationSpan.MatchString(out) {
		out = reToRotationSpan.ReplaceAllString(out, " ")
		matched = true
	}
	lex := lexiconForLocale(localeCode)
	for _, span := range lex.rotationSpans {
		if idx := indexCaseInsensitive(out, span); idx >= 0 {
			out = out[:idx] + " " + out[idx+len(span):]
			matched = true
		}
	}
	if !matched {
		return s, false
	}
	return collapseSpaces(out), true
}

func stripConversationalWrappers(s string, localeCode string) string {
	work := collapseSpaces(s)
	if work == "" {
		return ""
	}
	lex := lexiconForLocale(localeCode)
	work = strings.TrimSpace(reLeadingPunct.ReplaceAllString(work, ""))
	work = strings.TrimSpace(reTrailingPunct.ReplaceAllString(work, ""))

	for i := 0; i < 6; i++ {
		prev := work
		work = strings.TrimSpace(reLeadingPunct.ReplaceAllString(work, ""))
		work = strings.TrimSpace(reLeadingPolite.ReplaceAllString(work, ""))
		work = stripLocalePrefixes(work, lex.politePrefixes)
		work = strings.TrimSpace(reTrailingPolite.ReplaceAllString(work, ""))
		work = stripLocaleSuffixes(work, lex.politeSuffixes)
		work = strings.TrimSpace(reTrailingPunct.ReplaceAllString(work, ""))
		if work == prev || work == "" {
			break
		}
	}
	work = reContractionLead.ReplaceAllString(work, "${1}s")
	work = reImContraction.ReplaceAllString(work, "im")
	work = reNegContraction.ReplaceAllString(work, "${1}t")
	return collapseSpaces(work)
}

func normalizeControlCandidate(s string, localeCode string) string {
	norm := collapseSpaces(stripConversationalWrappers(s, localeCode))
	if localeCode == "en" && strings.Contains(norm, "'") {
		norm = reCtrlDigitPossess.ReplaceAllString(norm, "${1}")
		norm = reCtrlWordPossess.ReplaceAllString(norm, "${1}s")
	}
	return collapseSpaces(norm)
}

func stripLocalePrefixes(s string, prefixes []string) string {
	for _, p := range prefixes {
		if len(s) >= len(p) && strings.EqualFold(s[:len(p)], p) {
			return strings.TrimSpace(s[len(p):])
		}
	}
	return s
}

func stripLocaleSuffixes(s string, suffixes []string) string {
	for _, suf := range suffixes {
		if len(s) >= len(suf) && strings.EqualFold(s[len(s)-len(suf):], suf) {
			return strings.TrimSpace(s[:len(s)-len(suf)])
		}
	}
	return s
}

func hasExplicitSearchVerb(normWork string, localeCode string) bool {
	if reExplicitVerb.MatchString(normWork) || reOnDisplayPrefix.MatchString(normWork) {
		return true
	}
	lex := lexiconForLocale(localeCode)
	low := strings.ToLower(normWork)
	for _, lead := range lex.explicitVerbLeads {
		if hasLeadingPhrase(low, strings.ToLower(lead)) {
			return true
		}
	}
	for _, tail := range lex.explicitVerbTails {
		if strings.HasSuffix(low, strings.ToLower(tail)) {
			return true
		}
	}
	return false
}

func cleanQueryAndExtractStyle(raw string) (query string, style provider.QueryStyle, explicit bool) {
	q := collapseSpaces(raw)
	if q == "" {
		return "", provider.QueryStyleAuto, false
	}

	var softWallpaperHint bool

	// Unwrap structural wrappers like "a painting of water lilies", "art by monet", "photo of mountains", or "wallpapers of cyberpunk".
	if sub := reWrapperArtOf.FindStringSubmatch(q); len(sub) > 1 {
		q = strings.TrimSpace(sub[1])
		style = provider.QueryStyleClassicArt
		explicit = true
	} else if sub := reWrapperSomethingBy.FindStringSubmatch(q); len(sub) > 1 {
		q = strings.TrimSpace(sub[1])
		style = provider.QueryStyleClassicArt
		explicit = true
	} else if sub := reWrapperPhotoOf.FindStringSubmatch(q); len(sub) > 1 {
		q = strings.TrimSpace(sub[1])
		style = provider.QueryStylePhoto
		explicit = true
	} else if sub := reWrapperWallpaperOf.FindStringSubmatch(q); len(sub) > 1 {
		q = strings.TrimSpace(sub[1])
		softWallpaperHint = true
	}

	if !reAnaphoraArtist.MatchString(q) && !reAnaphoraSimilar.MatchString(q) && !reAnaphoraSource.MatchString(q) {
		q = strings.TrimSpace(reLeadingQuantifier.ReplaceAllString(q, ""))
		if sub := reLeadingSomething.FindStringSubmatch(q); len(sub) > 1 {
			candidate := strings.TrimSpace(sub[1])
			if candidate != "" && !strings.EqualFold(candidate, "this") && !strings.EqualFold(candidate, "that") {
				q = candidate
			}
		}
	}

	if reTrailingFiller.MatchString(q) {
		q = strings.TrimSpace(reTrailingFiller.ReplaceAllString(q, ""))
		softWallpaperHint = true
	}

	if sub := reTrailingContainer.FindStringSubmatch(q); len(sub) > 1 {
		stem := strings.TrimSpace(sub[1])
		if stem != "" && !reProtectedGenreMod.MatchString(stem) {
			lowerFull := strings.ToLower(q)
			if !explicit {
				if strings.HasSuffix(lowerFull, "paintings") || strings.HasSuffix(lowerFull, "artworks") {
					style = provider.QueryStyleClassicArt
					explicit = true
				} else {
					style = provider.QueryStylePhoto
					explicit = true
				}
			}
			q = stem
		}
	}
	if !reAnaphoraArtist.MatchString(q) && !reAnaphoraSimilar.MatchString(q) && !reAnaphoraSource.MatchString(q) {
		q = strings.TrimSpace(reLeadingQuantifier.ReplaceAllString(q, ""))
	}

	if !explicit {
		lower := strings.ToLower(q)
		switch {
		case hasAnyWord(lower, "painting", "paintings", "impressionist", "renaissance", "baroque", "oil", "watercolor", "watercolour", "museum", "artwork", "sculpture", "fresco", "etching", "woodblock"):
			style = provider.QueryStyleClassicArt
			explicit = true
		case hasAnyWord(lower, "anime", "manga", "ghibli"):
			style = provider.QueryStyleAnime
			explicit = true
		case hasAnyWord(lower, "photo", "photos", "photograph", "photography"):
			style = provider.QueryStylePhoto
			explicit = true
		case hasAnyWord(lower, "4k", "8k", "ultrawide", "cyberpunk", "synthwave", "sci-fi", "scifi", "abstract", "minimalist") || softWallpaperHint:
			style = provider.QueryStyleDigitalArt
			explicit = !softWallpaperHint
		}
	}

	return q, style, explicit
}

func isUnrecognizedQuestion(raw, normWork string, explicitVerb, quoted bool, localeCode string) bool {
	if quoted || explicitVerb {
		return false
	}
	if reQuestionChatLead.MatchString(normWork) {
		return true
	}
	lex := lexiconForLocale(localeCode)
	low := strings.ToLower(normWork)
	cjk := isCJKLocale(localeCode)
	for _, qLead := range lex.questionLeads {
		ql := strings.ToLower(qLead)
		if cjk {
			if strings.HasPrefix(low, ql) {
				if utf8.RuneCountInString(ql) == 1 && utf8.RuneCountInString(low) <= 2 {
					continue
				}
				return true
			}
			continue
		}
		if low == ql || strings.HasPrefix(low, ql+" ") || strings.HasPrefix(low, ql+"?") {
			return true
		}
	}
	trimmed := strings.TrimSpace(raw)
	return strings.HasSuffix(trimmed, "?") || strings.HasSuffix(trimmed, "？")
}

func hasAnyWord(lower string, words ...string) bool {
	for _, w := range words {
		if containsWholePhrase(lower, w) {
			return true
		}
	}
	return false
}

func collapseSpaces(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

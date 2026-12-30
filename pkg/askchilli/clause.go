package askchilli

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

var pairedQuotes = []struct {
	open  string
	close string
}{
	{open: `"`, close: `"`},
	{open: "«", close: "»"},
	{open: "„", close: "“"},
	{open: "„", close: "”"},
	{open: "„", close: `"`},
	{open: "“", close: "”"},
	{open: "「", close: "」"},
	{open: "『", close: "』"},
}

// SplitClauses splits compound commands on ";", "；", ", then ", or localized conjunctions while keeping
// coordinated noun phrases (e.g. "black and white architecture"), quoted text, and URLs intact.
func SplitClauses(input string, ctx ParseContext) []string {
	trimmed := strings.TrimSpace(input)
	if trimmed == "" {
		return nil
	}
	code := normalizeLocaleCode(ctx.Language)
	lex := lexiconForLocale(code)

	strongSeps := make([]string, 0, 3+len(lex.thenSeparators))
	strongSeps = append(strongSeps, ";", "；", ", then ")
	strongSeps = append(strongSeps, lex.thenSeparators...)

	strongParts := splitOutsideQuotes(trimmed, strongSeps)
	var result []string
	for _, part := range strongParts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		andParts := splitAndIfCompound(part, ctx, lex)
		result = append(result, andParts...)
	}
	return result
}

func splitOutsideQuotes(s string, seps []string) []string {
	var parts []string
	activeClose := ""
	start := 0
	lower := strings.ToLower(s)

	for i := 0; i < len(s); {
		if activeClose != "" {
			if strings.HasPrefix(s[i:], activeClose) {
				i += len(activeClose)
				activeClose = ""
				continue
			}
			_, w := utf8.DecodeRuneInString(s[i:])
			i += w
			continue
		}

		if closeQ, openLen := matchOpeningQuoteAt(s, i); openLen > 0 {
			activeClose = closeQ
			i += openLen
			continue
		}

		if isInsideURL(lower, i) {
			_, w := utf8.DecodeRuneInString(s[i:])
			i += w
			continue
		}

		matched := ""
		for _, sep := range seps {
			if sep != "" && strings.HasPrefix(lower[i:], sep) {
				matched = sep
				break
			}
		}
		if matched != "" {
			parts = append(parts, strings.TrimSpace(s[start:i]))
			i += len(matched)
			start = i
			continue
		}

		_, w := utf8.DecodeRuneInString(s[i:])
		i += w
	}
	parts = append(parts, strings.TrimSpace(s[start:]))
	return parts
}

func matchOpeningQuoteAt(s string, i int) (closeQuote string, openLen int) {
	// Only treat ASCII single quote as a quoted span when at a word start with a matching closing quote,
	// so Romance apostrophes ("l'écran", "l'impressionnisme") and contractions ("don't") never swallow separators.
	if s[i] == '\'' {
		if (i == 0 || s[i-1] == ' ') && strings.IndexByte(s[i+1:], '\'') > 0 {
			return "'", 1
		}
		return "", 0
	}
	for _, pq := range pairedQuotes {
		if strings.HasPrefix(s[i:], pq.open) && strings.Contains(s[i+len(pq.open):], pq.close) {
			return pq.close, len(pq.open)
		}
	}
	return "", 0
}

func splitAndIfCompound(s string, ctx ParseContext, lex localeLexicon) []string {
	andSeps := make([]string, 0, 1+len(lex.andSeparators))
	andSeps = append(andSeps, " and ")
	andSeps = append(andSeps, lex.andSeparators...)

	candidates := splitOutsideQuotes(s, andSeps)
	if len(candidates) <= 1 {
		return []string{s}
	}
	for _, part := range candidates {
		if part == "" || !clauseHasAnchorOrCommand(part, ctx, lex) {
			return []string{s}
		}
	}
	return candidates
}

func clauseHasAnchorOrCommand(part string, ctx ParseContext, lex localeLexicon) bool {
	trimmed := strings.TrimSpace(part)
	if trimmed == "" {
		return false
	}
	if reDisplayAnchor.MatchString(trimmed) || reLeadingAction.MatchString(trimmed) {
		return true
	}
	lower := strings.ToLower(trimmed)
	for _, lead := range lex.explicitVerbLeads {
		if hasLeadingPhrase(lower, lead) {
			return true
		}
	}
	for _, tail := range lex.explicitVerbTails {
		if strings.HasSuffix(lower, tail) {
			return true
		}
	}
	for _, noun := range lex.displayNouns {
		if containsWholePhrase(lower, noun) {
			return true
		}
	}
	for _, noun := range lex.cjkDisplayNouns {
		if strings.Contains(lower, noun) {
			return true
		}
	}
	for _, def := range lex.displayPhrases {
		for _, p := range def.phrases {
			if containsWholePhrase(lower, p) {
				return true
			}
		}
	}
	for _, p := range ctx.Providers {
		for _, alias := range append(append([]string(nil), p.Aliases...), p.Title) {
			a := strings.ToLower(strings.TrimSpace(alias))
			if a != "" && containsWholePhrase(lower, a) {
				return true
			}
		}
	}
	return false
}

func hasLeadingPhrase(lower, phrase string) bool {
	if !strings.HasPrefix(lower, phrase) {
		return false
	}
	if len(lower) == len(phrase) {
		return true
	}
	lastP, _ := utf8.DecodeLastRuneInString(phrase)
	if isCJKRune(lastP) {
		return true
	}
	next, _ := utf8.DecodeRuneInString(lower[len(phrase):])
	return !isWordRune(next)
}

func isInsideURL(lower string, idx int) bool {
	tokenStart := idx
	for tokenStart > 0 && lower[tokenStart-1] != ' ' && lower[tokenStart-1] != '\t' {
		tokenStart--
	}
	return strings.HasPrefix(lower[tokenStart:], "http://") || strings.HasPrefix(lower[tokenStart:], "https://")
}

func containsWholePhrase(haystack, needle string) bool {
	if needle == "" {
		return false
	}
	firstNeedle, _ := utf8.DecodeRuneInString(needle)
	lastNeedle, _ := utf8.DecodeLastRuneInString(needle)
	leftIsCJK := isCJKRune(firstNeedle)
	rightIsCJK := isCJKRune(lastNeedle)

	pos := 0
	for {
		idx := strings.Index(haystack[pos:], needle)
		if idx < 0 {
			return false
		}
		start := pos + idx
		end := start + len(needle)
		leftOK := leftIsCJK || start == 0 || !prevRuneIsWord(haystack, start)
		rightOK := rightIsCJK || end == len(haystack) || !nextRuneIsWord(haystack, end)
		if leftOK && rightOK {
			return true
		}
		_, w := utf8.DecodeRuneInString(haystack[start:])
		pos = start + w
	}
}

func prevRuneIsWord(s string, idx int) bool {
	r, _ := utf8.DecodeLastRuneInString(s[:idx])
	return !isCJKRune(r) && isWordRune(r)
}

func nextRuneIsWord(s string, idx int) bool {
	r, _ := utf8.DecodeRuneInString(s[idx:])
	return !isCJKRune(r) && isWordRune(r)
}

func isWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_'
}

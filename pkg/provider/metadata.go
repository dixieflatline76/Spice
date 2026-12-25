package provider

import (
	"html"
	"strings"
)

// CleanMetadataText strips HTML tags, decodes HTML entities, collapses whitespace,
// and truncates cleanly on UTF-8 rune boundaries to maxRunes (appending "..." when
// truncated; maxRunes <= 0 disables truncation).
func CleanMetadataText(raw string, maxRunes int) string {
	if strings.TrimSpace(raw) == "" {
		return ""
	}

	var out strings.Builder
	out.Grow(len(raw))
	var tagBuf strings.Builder
	inTag := false
	var inQuote rune

	for _, r := range raw {
		switch {
		case !inTag && r == '<':
			inTag = true
			inQuote = 0
			tagBuf.Reset()
		case inTag:
			if inQuote != 0 {
				if r == inQuote {
					inQuote = 0
				}
				tagBuf.WriteRune(r)
			} else if r == '"' || r == '\'' {
				inQuote = r
				tagBuf.WriteRune(r)
			} else if r == '>' {
				inTag = false
				if isBlockHTMLTag(tagBuf.String()) {
					out.WriteByte(' ')
				}
			} else {
				tagBuf.WriteRune(r)
			}
		default:
			out.WriteRune(r)
		}
	}

	unescaped := html.UnescapeString(out.String())
	cleaned := strings.Join(strings.Fields(unescaped), " ")
	if maxRunes > 0 {
		runes := []rune(cleaned)
		if len(runes) > maxRunes {
			return strings.TrimSpace(string(runes[:maxRunes])) + "..."
		}
	}
	return cleaned
}

func isBlockHTMLTag(rawTag string) bool {
	tag := strings.ToLower(strings.TrimSpace(rawTag))
	tag = strings.TrimPrefix(tag, "/")
	if idx := strings.IndexAny(tag, " \t\r\n/"); idx >= 0 {
		tag = tag[:idx]
	}
	switch tag {
	case "br", "p", "div", "li", "tr", "blockquote", "h1", "h2", "h3", "h4", "h5", "h6":
		return true
	default:
		return false
	}
}

// NormalizeTags trims, lowercases, deduplicates (preserving first-seen order),
// drops empty entries, and optionally caps the result at maxTags (<= 0 means unlimited).
func NormalizeTags(raw []string, maxTags int) []string {
	if len(raw) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(raw))
	out := make([]string, 0, len(raw))
	for _, t := range raw {
		norm := strings.ToLower(strings.Join(strings.Fields(t), " "))
		if norm == "" || seen[norm] {
			continue
		}
		seen[norm] = true
		out = append(out, norm)
		if maxTags > 0 && len(out) >= maxTags {
			break
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

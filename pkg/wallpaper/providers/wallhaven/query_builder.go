package wallhaven

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/dixieflatline76/Spice/v3/pkg/provider"
)

var wallhavenFillerWords = map[string]bool{
	"moody":       true,
	"stunning":    true,
	"beautiful":   true,
	"cozy":        true,
	"aesthetic":   true,
	"vibe":        true,
	"dramatic":    true,
	"serene":      true,
	"wallpaper":   true,
	"wallpapers":  true,
	"background":  true,
	"backgrounds": true,
	"image":       true,
	"images":      true,
	"photo":       true,
	"photos":      true,
	"picture":     true,
	"pictures":    true,
	"4k":          true,
	"8k":          true,
	"hd":          true,
	"uhd":         true,
	"ultrawide":   true,
	"widescreen":  true,
}

var wallhavenPhotoAutoExcludes = []struct {
	tag  string
	root string
}{
	{tag: "digital-art", root: "digital"},
	{tag: "video-game-art", root: "game"},
	{tag: "3d", root: "3d"},
}

// SupportsPersistedSearchQueries reports that Wallhaven supports persisted recurring queries.
func (p *Provider) SupportsPersistedSearchQueries() bool {
	return true
}

// QueryAliases returns the accepted lowercase MCP/API aliases for Wallhaven.
func (p *Provider) QueryAliases() []string {
	return []string{"wallhaven"}
}

// IsSearchReady reports whether Wallhaven can execute searches without extra credentials.
func (p *Provider) IsSearchReady() (bool, string) {
	return true, ""
}

// MatchesQueryURL reports whether rawURL belongs to Wallhaven's web or API domains.
func (p *Provider) MatchesQueryURL(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || strings.TrimSpace(u.Host) == "" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == "wallhaven.cc" || strings.HasSuffix(host, ".wallhaven.cc") || host == "whvn.cc"
}

func hasRawWallhavenOperators(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return false
	}
	if strings.HasPrefix(trimmed, "+") || strings.HasPrefix(trimmed, "-") || strings.HasPrefix(trimmed, "@") {
		return true
	}
	lower := strings.ToLower(trimmed)
	return strings.Contains(lower, " +") ||
		strings.Contains(lower, " -") ||
		strings.Contains(lower, "id:") ||
		strings.Contains(lower, "type:") ||
		strings.Contains(lower, "like:")
}

// MatchesNativeSyntax reports whether req carries Wallhaven-specific parameters or DSL tokens.
func (p *Provider) MatchesNativeSyntax(req provider.QueryBuildRequest) bool {
	return req.IncludeAnime ||
		req.AllowAIArt ||
		strings.TrimSpace(req.Sorting) != "" ||
		strings.TrimSpace(req.TopRange) != "" ||
		hasRawWallhavenOperators(req.Query)
}

// SupportsQueryStyle returns Wallhaven's affinity score for a visual query style.
func (p *Provider) SupportsQueryStyle(style provider.QueryStyle) int {
	switch style {
	case provider.QueryStyleDigitalArt, provider.QueryStyleAnime:
		return 100
	case provider.QueryStyleAuto, provider.QueryStylePhoto:
		return 80
	case provider.QueryStyleClassicArt:
		return 30
	default:
		return 0
	}
}

func normalizeWallhavenSorting(raw string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return "favorites", nil
	}
	switch s {
	case "favorites", "toplist", "random", "date_added", "views", "relevance":
		return s, nil
	default:
		return "", fmt.Errorf("unsupported Wallhaven sorting %q (valid: favorites, toplist, random, date_added, views, relevance)", raw)
	}
}

func normalizeWallhavenTopRange(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "6M", nil
	}
	switch strings.ToLower(s) {
	case "1d":
		return "1d", nil
	case "3d":
		return "3d", nil
	case "1w":
		return "1w", nil
	case "1m":
		return "1M", nil
	case "3m":
		return "3M", nil
	case "6m":
		return "6M", nil
	case "1y":
		return "1y", nil
	default:
		return "", fmt.Errorf("unsupported Wallhaven top_range %q (valid: 1d, 3d, 1w, 1M, 3M, 6M, 1y)", raw)
	}
}

func formatWallhavenExcludeTag(raw string) (display, token string) {
	trimmed := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(raw), "+-"))
	if trimmed == "" {
		return "", ""
	}
	replacer := strings.NewReplacer("_", " ", ",", " ", "\"", "", "'", "", "/", " ")
	parts := strings.Fields(replacer.Replace(trimmed))
	if len(parts) == 0 {
		return "", ""
	}
	cleaned := make([]string, 0, len(parts))
	for _, part := range parts {
		p := strings.Trim(part, "-")
		if p != "" {
			cleaned = append(cleaned, p)
		}
	}
	if len(cleaned) == 0 {
		return "", ""
	}
	return trimmed, "-" + strings.Join(cleaned, "-")
}

func distillPositiveWallhavenQuery(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || hasRawWallhavenOperators(trimmed) || strings.Contains(trimmed, "\"") {
		return trimmed
	}
	words := strings.Fields(trimmed)
	if len(words) <= 2 {
		return strings.Join(words, " ")
	}
	kept := make([]string, 0, len(words))
	for _, w := range words {
		if !wallhavenFillerWords[strings.ToLower(w)] {
			kept = append(kept, w)
		}
	}
	if len(kept) >= 2 {
		words = kept
	}
	if len(words) > 3 {
		words = words[:3]
	}
	return strings.Join(words, " ")
}

func appendWallhavenExclusions(baseQ string, tokens []string) string {
	seen := make(map[string]bool, len(tokens)+4)
	parts := strings.Fields(baseQ)
	for _, existing := range parts {
		seen[strings.ToLower(existing)] = true
	}
	for _, tok := range tokens {
		key := strings.ToLower(tok)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		parts = append(parts, tok)
	}
	return strings.Join(parts, " ")
}

func formatWallhavenDescription(subject string, userExcludes []string) string {
	if len(userExcludes) == 0 {
		return fmt.Sprintf("Wallhaven: %s", subject)
	}
	if subject == "" {
		return fmt.Sprintf("Wallhaven: no %s", strings.Join(userExcludes, ", "))
	}
	return fmt.Sprintf("Wallhaven: %s (no %s)", subject, strings.Join(userExcludes, ", "))
}

// BuildSearchQuery compiles a positive Wallhaven search or pasted URL into a canonical API URL.
func (p *Provider) BuildSearchQuery(req provider.QueryBuildRequest) (string, string, error) {
	return p.BuildSearchQueryWithExclusions(req, nil)
}

// BuildSearchQueryWithExclusions compiles a Wallhaven search or URL together with negative -tag exclusions.
func (p *Provider) BuildSearchQueryWithExclusions(req provider.QueryBuildRequest, exclude []string) (string, string, error) {
	userDisplays := make([]string, 0, len(exclude))
	userTokens := make([]string, 0, len(exclude))
	seenUser := make(map[string]bool, len(exclude))
	for _, raw := range exclude {
		disp, tok := formatWallhavenExcludeTag(raw)
		if tok == "" {
			continue
		}
		key := strings.ToLower(tok)
		if seenUser[key] {
			continue
		}
		seenUser[key] = true
		userDisplays = append(userDisplays, disp)
		userTokens = append(userTokens, tok)
	}

	q := strings.TrimSpace(req.Query)
	desc := strings.TrimSpace(req.Description)
	lowerQ := strings.ToLower(q)
	isHTTP := strings.HasPrefix(lowerQ, "http://") || strings.HasPrefix(lowerQ, "https://")

	if isHTTP {
		targetURL := q
		if len(userTokens) > 0 {
			if UserFavoritesRegex.MatchString(q) || OwnFavoritesRegex.MatchString(q) || APICollectionRegex.MatchString(q) {
				return "", "", fmt.Errorf("Wallhaven collection URLs do not support tag exclusions")
			}
			u, err := url.Parse(q)
			if err != nil {
				return "", "", fmt.Errorf("invalid Wallhaven URL: %w", err)
			}
			qp := u.Query()
			qp.Set("q", appendWallhavenExclusions(qp.Get("q"), userTokens))
			u.RawQuery = qp.Encode()
			targetURL = u.String()
		}
		if desc == "" {
			desc = formatWallhavenDescription(q, userDisplays)
		}
		parsed, err := p.ParseURL(targetURL)
		if err != nil {
			return "", "", err
		}
		return parsed, desc, nil
	}

	positive := distillPositiveWallhavenQuery(q)
	if positive == "" && len(userTokens) == 0 {
		return "", "", fmt.Errorf("query cannot be empty")
	}

	allTokens := append([]string(nil), userTokens...)
	if req.Style == provider.QueryStylePhoto && !req.IncludeAnime {
		lowerPos := strings.ToLower(positive)
		for _, auto := range wallhavenPhotoAutoExcludes {
			if !strings.Contains(lowerPos, auto.root) {
				allTokens = append(allTokens, "-"+auto.tag)
			}
		}
	}

	finalQ := appendWallhavenExclusions(positive, allTokens)
	sorting, err := normalizeWallhavenSorting(req.Sorting)
	if err != nil {
		return "", "", err
	}

	params := url.Values{}
	params.Set("q", finalQ)
	if req.IncludeAnime || req.Style == provider.QueryStyleAnime {
		params.Set("categories", "110")
	} else {
		params.Set("categories", "100")
	}
	params.Set("purity", "100")
	params.Set("sorting", sorting)
	params.Set("order", "desc")
	if sorting == "toplist" {
		topRange, trErr := normalizeWallhavenTopRange(req.TopRange)
		if trErr != nil {
			return "", "", trErr
		}
		params.Set("topRange", topRange)
	}
	if req.AllowAIArt {
		params.Set("ai_art_filter", "0")
	} else {
		params.Set("ai_art_filter", "1")
	}

	if desc == "" {
		desc = formatWallhavenDescription(positive, userDisplays)
	}
	parsed, err := p.ParseURL("https://wallhaven.cc/search?" + params.Encode())
	if err != nil {
		return "", "", err
	}
	return parsed, desc, nil
}

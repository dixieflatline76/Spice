package wikimedia

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/dixieflatline76/Spice/v3/pkg/provider"
)

// SupportsPersistedSearchQueries reports that Wikimedia supports persisted recurring queries.
func (p *Provider) SupportsPersistedSearchQueries() bool {
	return true
}

// QueryAliases returns the accepted lowercase MCP/API aliases for Wikimedia Commons.
func (p *Provider) QueryAliases() []string {
	return []string{"wikimedia", "wikimedia_commons", "wikimedia commons", "commons"}
}

// IsSearchReady reports whether Wikimedia Commons is ready for searches (no API key required).
func (p *Provider) IsSearchReady() (bool, string) {
	return true, ""
}

// MatchesQueryURL reports whether rawURL belongs to Wikimedia's domains.
func (p *Provider) MatchesQueryURL(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || strings.TrimSpace(u.Host) == "" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == "wikimedia.org" || strings.HasSuffix(host, ".wikimedia.org")
}

// MatchesNativeSyntax reports whether req uses Wikimedia-specific mode flags or prefixes.
func (p *Provider) MatchesNativeSyntax(req provider.QueryBuildRequest) bool {
	if strings.TrimSpace(req.WikimediaMode) != "" {
		return true
	}
	lowerQ := strings.ToLower(strings.TrimSpace(req.Query))
	for _, prefix := range []string{"search:", "category:", "page:", "file:"} {
		if strings.HasPrefix(lowerQ, prefix) {
			return true
		}
	}
	return false
}

// SupportsQueryStyle returns Wikimedia Commons' affinity score for a visual query style.
func (p *Provider) SupportsQueryStyle(style provider.QueryStyle) int {
	switch style {
	case provider.QueryStyleClassicArt:
		return 100
	case provider.QueryStyleAuto, provider.QueryStylePhoto:
		return 40
	default:
		return 0
	}
}

// BuildSearchQuery compiles a Wikimedia Commons search, category, page, or URL into canonical form.
func (p *Provider) BuildSearchQuery(req provider.QueryBuildRequest) (string, string, error) {
	q := strings.TrimSpace(req.Query)
	if q == "" {
		return "", "", fmt.Errorf("query cannot be empty")
	}

	desc := strings.TrimSpace(req.Description)
	if desc == "" {
		desc = fmt.Sprintf("Wikimedia: %s", q)
	}

	lowerQ := strings.ToLower(q)
	if strings.HasPrefix(lowerQ, "http://") || strings.HasPrefix(lowerQ, "https://") {
		parsed, err := p.ParseURL(q)
		if err != nil {
			return "", "", err
		}
		return parsed, desc, nil
	}

	for _, prefix := range []string{"search:", "category:", "page:", "file:"} {
		if strings.HasPrefix(lowerQ, prefix) {
			rest := strings.TrimSpace(q[len(prefix):])
			if rest == "" {
				return "", "", fmt.Errorf("query cannot be empty")
			}
			parsed, err := p.ParseURL(prefix + rest)
			if err != nil {
				return "", "", err
			}
			return parsed, desc, nil
		}
	}

	mode := strings.ToLower(strings.TrimSpace(req.WikimediaMode))
	var raw string
	switch mode {
	case "", "search":
		raw = "search:" + q
	case "category":
		raw = "category:" + q
	case "page":
		raw = "page:" + q
	default:
		return "", "", fmt.Errorf("unsupported wikimedia_mode %q (valid: search, category, page)", req.WikimediaMode)
	}

	parsed, err := p.ParseURL(raw)
	if err != nil {
		return "", "", err
	}
	return parsed, desc, nil
}

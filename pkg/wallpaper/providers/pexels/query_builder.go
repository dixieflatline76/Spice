package pexels

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/dixieflatline76/Spice/v3/pkg/provider"
)

// SupportsPersistedSearchQueries reports that Pexels supports persisted recurring queries.
func (p *Provider) SupportsPersistedSearchQueries() bool {
	return true
}

// QueryAliases returns the accepted lowercase MCP/API aliases for Pexels.
func (p *Provider) QueryAliases() []string {
	return []string{"pexels"}
}

// IsSearchReady reports whether a Pexels API key is configured for user searches.
func (p *Provider) IsSearchReady() (bool, string) {
	if strings.TrimSpace(p.testToken) != "" {
		return true, ""
	}
	if p.cfg != nil && strings.TrimSpace(p.cfg.GetPexelsAPIKey()) != "" {
		return true, ""
	}
	return false, "Pexels requires a free API key before adding searches: open Spice Preferences -> Wallpaper -> Community -> Pexels to verify an API key, or omit provider to use Wallhaven or Wikimedia with no API key required"
}

// MatchesQueryURL reports whether rawURL belongs to Pexels' web or API domains.
func (p *Provider) MatchesQueryURL(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || strings.TrimSpace(u.Host) == "" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == "pexels.com" || strings.HasSuffix(host, ".pexels.com")
}

// MatchesNativeSyntax returns false because Pexels has no provider-unique query prefix DSL.
func (p *Provider) MatchesNativeSyntax(_ provider.QueryBuildRequest) bool {
	return false
}

// SupportsQueryStyle returns Pexels' affinity score for a visual query style.
func (p *Provider) SupportsQueryStyle(style provider.QueryStyle) int {
	switch style {
	case provider.QueryStyleAuto, provider.QueryStylePhoto:
		return 100
	default:
		return 0
	}
}

// BuildSearchQuery compiles a Pexels keyword search or pasted URL into a canonical API URL.
func (p *Provider) BuildSearchQuery(req provider.QueryBuildRequest) (string, string, error) {
	q := strings.TrimSpace(req.Query)
	if q == "" {
		return "", "", fmt.Errorf("query cannot be empty")
	}

	desc := strings.TrimSpace(req.Description)
	if desc == "" {
		desc = fmt.Sprintf("Pexels: %s", q)
	}

	lowerQ := strings.ToLower(q)
	if strings.HasPrefix(lowerQ, "http://") || strings.HasPrefix(lowerQ, "https://") {
		parsed, err := p.ParseURL(q)
		if err != nil {
			return "", "", err
		}
		return parsed, desc, nil
	}

	orient := strings.ToLower(strings.TrimSpace(req.Orientation))
	if orient != "" && orient != "landscape" && orient != "portrait" && orient != "square" {
		return "", "", fmt.Errorf("unsupported Pexels orientation %q (valid: landscape, portrait, square)", req.Orientation)
	}

	safeSlug := strings.TrimSpace(strings.ReplaceAll(q, "/", " "))
	if safeSlug == "" {
		return "", "", fmt.Errorf("query cannot be empty")
	}

	raw := "https://www.pexels.com/search/" + url.PathEscape(safeSlug) + "/"
	if orient != "" {
		raw += "?orientation=" + url.QueryEscape(orient)
	}

	parsed, err := p.ParseURL(raw)
	if err != nil {
		return "", "", err
	}
	return parsed, desc, nil
}

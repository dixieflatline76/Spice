package artic

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/dixieflatline76/Spice/v3/pkg/provider"
)

// QueryAliases returns the accepted lowercase MCP/API aliases for the Art Institute of Chicago.
func (p *Provider) QueryAliases() []string {
	return []string{"artic", "aic", "chicago", "art_institute_chicago", "art institute of chicago"}
}

// IsSearchReady reports whether Art Institute of Chicago is ready for public-domain searches (keyless).
func (p *Provider) IsSearchReady() (bool, string) {
	return true, ""
}

// MatchesQueryURL reports whether rawURL belongs to artic.edu.
func (p *Provider) MatchesQueryURL(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || strings.TrimSpace(u.Host) == "" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == "artic.edu" || strings.HasSuffix(host, ".artic.edu")
}

// MatchesNativeSyntax returns false because AIC has no provider-unique query DSL syntax.
func (p *Provider) MatchesNativeSyntax(_ provider.QueryBuildRequest) bool {
	return false
}

// SupportsQueryStyle returns AIC's affinity score for a visual query style.
func (p *Provider) SupportsQueryStyle(style provider.QueryStyle) int {
	if style == provider.QueryStyleClassicArt {
		return 108
	}
	return 0
}

// BuildSearchQuery compiles a keyword search or direct artic.edu artwork URL into a canonical query string.
func (p *Provider) BuildSearchQuery(req provider.QueryBuildRequest) (string, string, error) {
	q := strings.TrimSpace(req.Query)
	if q == "" {
		return "", "", fmt.Errorf("query cannot be empty")
	}

	desc := strings.TrimSpace(req.Description)
	if desc == "" {
		desc = fmt.Sprintf("AIC: %s", q)
	}

	lowerQ := strings.ToLower(q)
	if strings.HasPrefix(lowerQ, "http://") || strings.HasPrefix(lowerQ, "https://") {
		parsed, err := p.ParseURL(q)
		if err != nil {
			return "", "", fmt.Errorf("unsupported Art Institute of Chicago URL %q (expected https://www.artic.edu/artworks/<id>)", q)
		}
		return parsed, desc, nil
	}

	if strings.HasPrefix(lowerQ, "search:") {
		q = strings.TrimSpace(q[len("search:"):])
		if q == "" {
			return "", "", fmt.Errorf("query cannot be empty")
		}
	}

	return "search:" + q, desc, nil
}

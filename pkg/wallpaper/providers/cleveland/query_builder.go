package cleveland

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/dixieflatline76/Spice/v3/pkg/provider"
)

// QueryAliases returns the accepted lowercase MCP/API aliases for the Cleveland Museum of Art.
func (p *Provider) QueryAliases() []string {
	return []string{"cleveland", "cma", "cleveland_museum", "cleveland museum", "cleveland museum of art"}
}

// IsSearchReady reports whether Cleveland Museum of Art is ready for Open Access searches (keyless).
func (p *Provider) IsSearchReady() (bool, string) {
	return true, ""
}

// MatchesQueryURL reports whether rawURL belongs to clevelandart.org.
func (p *Provider) MatchesQueryURL(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || strings.TrimSpace(u.Host) == "" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == "clevelandart.org" || strings.HasSuffix(host, ".clevelandart.org")
}

// MatchesNativeSyntax returns false because CMA has no provider-unique query DSL syntax.
func (p *Provider) MatchesNativeSyntax(_ provider.QueryBuildRequest) bool {
	return false
}

// SupportsQueryStyle returns Cleveland Museum of Art's affinity score for a visual query style.
func (p *Provider) SupportsQueryStyle(style provider.QueryStyle) int {
	if style == provider.QueryStyleClassicArt {
		return 120
	}
	return 0
}

// BuildSearchQuery compiles a keyword query or direct CMA artwork URL into a canonical query string.
func (p *Provider) BuildSearchQuery(req provider.QueryBuildRequest) (string, string, error) {
	q := strings.TrimSpace(req.Query)
	if q == "" {
		return "", "", fmt.Errorf("query cannot be empty")
	}

	desc := strings.TrimSpace(req.Description)
	if desc == "" {
		desc = fmt.Sprintf("Cleveland Museum: %s", q)
	}

	lowerQ := strings.ToLower(q)
	if strings.HasPrefix(lowerQ, "http://") || strings.HasPrefix(lowerQ, "https://") {
		if !ObjectURLRegex.MatchString(q) {
			return "", "", fmt.Errorf("unsupported Cleveland Museum URL %q (expected https://www.clevelandart.org/art/<accession>)", q)
		}
		parsed, err := p.ParseURL(q)
		if err != nil {
			return "", "", err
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

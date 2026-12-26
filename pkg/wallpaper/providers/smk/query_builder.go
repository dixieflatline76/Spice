package smk

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/dixieflatline76/Spice/v3/pkg/provider"
)

// QueryAliases returns the accepted lowercase MCP/API aliases for Statens Museum for Kunst.
func (p *Provider) QueryAliases() []string {
	return []string{"smk", "statens_museum_for_kunst", "statens museum for kunst", "danish national gallery"}
}

// IsSearchReady reports whether SMK is ready for public-domain searches (keyless).
func (p *Provider) IsSearchReady() (bool, string) {
	return true, ""
}

// MatchesQueryURL reports whether rawURL belongs to smk.dk or open.smk.dk.
func (p *Provider) MatchesQueryURL(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || strings.TrimSpace(u.Host) == "" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == "smk.dk" || strings.HasSuffix(host, ".smk.dk")
}

// MatchesNativeSyntax returns false because SMK has no provider-unique query DSL syntax.
func (p *Provider) MatchesNativeSyntax(_ provider.QueryBuildRequest) bool {
	return false
}

// SupportsQueryStyle returns SMK's affinity score for a visual query style.
func (p *Provider) SupportsQueryStyle(style provider.QueryStyle) int {
	if style == provider.QueryStyleClassicArt {
		return 110
	}
	return 0
}

// BuildSearchQuery compiles a keyword search or direct open.smk.dk artwork URL into a canonical query string.
func (p *Provider) BuildSearchQuery(req provider.QueryBuildRequest) (string, string, error) {
	q := strings.TrimSpace(req.Query)
	if q == "" {
		return "", "", fmt.Errorf("query cannot be empty")
	}

	desc := strings.TrimSpace(req.Description)
	if desc == "" {
		desc = fmt.Sprintf("SMK: %s", q)
	}

	lowerQ := strings.ToLower(q)
	if strings.HasPrefix(lowerQ, "http://") || strings.HasPrefix(lowerQ, "https://") {
		parsed, err := p.ParseURL(q)
		if err != nil {
			return "", "", fmt.Errorf("unsupported SMK URL %q (expected https://open.smk.dk/artwork/image/<id>)", q)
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

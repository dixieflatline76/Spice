package askchilli

import (
	"strings"

	"github.com/bytectlgo/hassil/pkg/recognize"
	"github.com/dixieflatline76/Spice/v3/pkg/i18n"
	"github.com/dixieflatline76/Spice/v3/pkg/provider"
)

// CleanArtistName extracts a searchable artist/creator name from museum attribution lines
// (e.g. "Claude Monet (French, 1840–1926)" or "Attributed to Rembrandt van Rijn\nDutch" -> "Claude Monet" / "Rembrandt van Rijn").
func CleanArtistName(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if idx := strings.IndexAny(s, "\r\n"); idx >= 0 {
		s = strings.TrimSpace(s[:idx])
	}
	s = reArtistParenBio.ReplaceAllString(s, " ")
	s = reArtistLeadAttr.ReplaceAllString(s, "")
	if idx := strings.Index(s, ","); idx > 0 {
		tail := strings.ToLower(strings.TrimSpace(s[idx+1:]))
		if strings.ContainsAny(tail, "0123456789") || strings.HasPrefix(tail, "born") || strings.HasPrefix(tail, "active") {
			s = s[:idx]
		}
	}
	s = collapseSpaces(strings.Trim(s, " ,;-–—"))
	if strings.EqualFold(s, "unknown") || strings.EqualFold(s, "anonymous") || strings.EqualFold(s, "deleted") {
		return ""
	}
	return s
}

// CleanYearDisplay formats raw year/timestamp metadata (e.g. "2014-01-22 12:00:00" -> "2014")
// while preserving museum date ranges like "c. 1889" or "1820–1825".
func CleanYearDisplay(raw string) string {
	s := strings.TrimSpace(raw)
	if sub := reYearExtract.FindStringSubmatch(s); len(sub) > 1 {
		return sub[1]
	}
	return s
}

func isClassicArtProvider(provID, provTitle string, providers []ProviderDescriptor) bool {
	for _, p := range providers {
		if (provID != "" && strings.EqualFold(p.ID, provID)) || (provTitle != "" && strings.EqualFold(p.Title, provTitle)) {
			return p.StyleScores[provider.QueryStyleClassicArt] >= 80
		}
	}
	return false
}

func findAnaphoraDisplay(targets []int, ctx ParseContext, preferArtist bool) *DisplayDescriptor {
	if len(ctx.Displays) == 0 {
		return nil
	}
	if len(targets) > 0 {
		for i := range ctx.Displays {
			if ctx.Displays[i].DisplayNumber == targets[0] {
				return &ctx.Displays[i]
			}
		}
	}
	if ctx.DefaultMonitorID >= 0 {
		for i := range ctx.Displays {
			if ctx.Displays[i].MonitorID == ctx.DefaultMonitorID {
				return &ctx.Displays[i]
			}
		}
	}
	if preferArtist {
		for i := range ctx.Displays {
			if CleanArtistName(ctx.Displays[i].Artist) != "" && isClassicArtProvider(ctx.Displays[i].ProviderID, ctx.Displays[i].ProviderTitle, ctx.Providers) {
				return &ctx.Displays[i]
			}
		}
		for i := range ctx.Displays {
			if CleanArtistName(ctx.Displays[i].Artist) != "" {
				return &ctx.Displays[i]
			}
		}
	}
	for i := range ctx.Displays {
		if ctx.Displays[i].Primary {
			return &ctx.Displays[i]
		}
	}
	return &ctx.Displays[0]
}

func applyAnaphoraIntent(intentName string, clause *ParsedClause, ctx ParseContext) bool {
	switch intentName {
	case "AnaphoraArtist":
		disp := findAnaphoraDisplay(clause.Displays, ctx, true)
		if disp == nil {
			clause.Error = i18n.T("No active display available")
			return true
		}
		artist := CleanArtistName(disp.Artist)
		if artist == "" {
			clause.Error = i18n.Tf("Display {{.ID}}'s current wallpaper doesn't list an artist credit — try an artist or topic", map[string]any{
				"ID": disp.DisplayNumber,
			})
			return true
		}
		clause.Query = artist
		clause.RawSubject = artist
		if isClassicArtProvider(disp.ProviderID, disp.ProviderTitle, ctx.Providers) {
			clause.Style = provider.QueryStyleClassicArt
			clause.ExplicitStyle = true
		}
		return true

	case "AnaphoraSimilar":
		disp := findAnaphoraDisplay(clause.Displays, ctx, true)
		if disp == nil {
			clause.Error = i18n.T("No active display available")
			return true
		}
		artist := CleanArtistName(disp.Artist)
		classic := isClassicArtProvider(disp.ProviderID, disp.ProviderTitle, ctx.Providers)
		title := collapseSpaces(disp.WallpaperTitle)
		switch {
		case classic && artist != "":
			clause.Query = artist
			clause.RawSubject = artist
			clause.Style = provider.QueryStyleClassicArt
			clause.ExplicitStyle = true
		case title != "":
			clause.Query = title
			clause.RawSubject = title
			if classic {
				clause.Style = provider.QueryStyleClassicArt
				clause.ExplicitStyle = true
			}
		case artist != "":
			clause.Query = artist
			clause.RawSubject = artist
		default:
			clause.Error = i18n.Tf("Display {{.ID}}'s current wallpaper has no title or artist tags — try a topic or \"next\"", map[string]any{
				"ID": disp.DisplayNumber,
			})
		}
		return true

	case "AnaphoraSource":
		disp := findAnaphoraDisplay(clause.Displays, ctx, false)
		if disp == nil {
			clause.Error = i18n.T("No active display available")
			return true
		}
		var matchedProv *ProviderDescriptor
		for i := range ctx.Providers {
			p := &ctx.Providers[i]
			if (disp.ProviderID != "" && strings.EqualFold(p.ID, disp.ProviderID)) ||
				(disp.ProviderTitle != "" && strings.EqualFold(p.Title, disp.ProviderTitle)) {
				matchedProv = p
				break
			}
		}
		if matchedProv == nil {
			clause.Error = i18n.Tf("Display {{.ID}}'s current source isn't a searchable online catalog", map[string]any{
				"ID": disp.DisplayNumber,
			})
			return true
		}
		if !matchedProv.Ready {
			reason := strings.TrimSpace(matchedProv.UnreadyReason)
			if reason == "" {
				reason = i18n.Tf("{{.Provider}} is not configured", map[string]any{"Provider": matchedProv.Title})
			}
			clause.Error = reason
			return true
		}
		clause.Provider = matchedProv.CanonicalSlug()
		clause.ProviderTitle = matchedProv.Title
		if artist := CleanArtistName(disp.Artist); artist != "" && matchedProv.StyleScores[provider.QueryStyleClassicArt] >= 80 {
			clause.Query = artist
		} else if title := collapseSpaces(disp.WallpaperTitle); title != "" {
			clause.Query = title
		} else {
			clause.Query = "landscape"
		}
		clause.RawSubject = clause.Query
		return true
	}
	return false
}

func resolveAnaphoricSearch(rawSubject string, clause *ParsedClause, ctx ParseContext, bundle, enBundle *localeBundle) bool {
	subj := collapseSpaces(rawSubject)
	if subj == "" {
		return false
	}

	switch {
	case reAnaphoraArtist.MatchString(subj):
		return applyAnaphoraIntent("AnaphoraArtist", clause, ctx)
	case reAnaphoraSimilar.MatchString(subj):
		return applyAnaphoraIntent("AnaphoraSimilar", clause, ctx)
	case reAnaphoraSource.MatchString(subj):
		return applyAnaphoraIntent("AnaphoraSource", clause, ctx)
	}

	for _, b := range []*localeBundle{bundle, enBundle} {
		if b == nil || b.controlIntents == nil {
			continue
		}
		res := recognize.RecognizeBest(subj, b.controlIntents, nil, nil, nil, nil, "", false, b.controlIntents.Language)
		if res != nil && res.Intent != nil && applyAnaphoraIntent(res.Intent.Name, clause, ctx) {
			return true
		}
	}
	return false
}

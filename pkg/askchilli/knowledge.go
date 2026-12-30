package askchilli

import (
	"strings"

	"github.com/bytectlgo/hassil/pkg/recognize"
	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"gopkg.in/yaml.v3"
)

func buildKnownStylesMap(knowYAML []byte) map[string]provider.QueryStyle {
	var doc struct {
		Lists struct {
			KnownSubject struct {
				Values []struct {
					In  string `yaml:"in"`
					Out string `yaml:"out"`
				} `yaml:"values"`
			} `yaml:"known_subject"`
		} `yaml:"lists"`
	}
	out := make(map[string]provider.QueryStyle, 320)
	if err := yaml.Unmarshal(knowYAML, &doc); err != nil {
		return out
	}
	for _, entry := range doc.Lists.KnownSubject.Values {
		st := provider.QueryStyle(strings.TrimSpace(entry.Out))
		if st == "" {
			continue
		}
		trimmed := strings.TrimSpace(entry.In)
		trimmed = strings.TrimPrefix(trimmed, "(")
		trimmed = strings.TrimSuffix(trimmed, ")")
		for _, alt := range strings.Split(trimmed, "|") {
			phrase := collapseSpaces(strings.ToLower(alt))
			if phrase != "" {
				out[phrase] = st
			}
		}
	}
	return out
}

// enrichQueryWithKnowledge runs Hassil's Vellum-FST knowledge intents ({vibe_rewrite}) and
// n-gram/CJK subject dictionary ({known_subject}) across the active locale bundle first and
// the English bundle second so non-English moods/subjects rewrite into canonical English catalog
// queries while bilingual English queries keep full domain intelligence.
func (h *hassilEngine) enrichQueryWithKnowledge(
	q string,
	curStyle provider.QueryStyle,
	curExplicit bool,
	curExclude []string,
	bundle *localeBundle,
) (string, provider.QueryStyle, bool, []string) {
	if q == "" || h == nil {
		return q, curStyle, curExplicit, curExclude
	}

	candidates := []*localeBundle{bundle}
	if h.enBundle != nil && bundle != h.enBundle {
		candidates = append(candidates, h.enBundle)
	}

	// 1. Exact Hassil template match against {vibe_rewrite} (Concept-to-English rewrites, moods, aesthetics, acronyms).
	for _, b := range candidates {
		if b == nil || b.knowledgeIntents == nil {
			continue
		}
		res := recognize.RecognizeBest(q, b.knowledgeIntents, nil, nil, nil, nil, "", false, b.controlIntents.Language)
		if res != nil && res.Intent != nil && res.Intent.Name == "CuratedVibeRewrite" {
			if ent := res.Entities["vibe_rewrite"]; ent != nil {
				if rewritten, ok := ent.Value.(string); ok && strings.TrimSpace(rewritten) != "" {
					q = strings.TrimSpace(rewritten)
				}
				if stRaw, ok := ent.Metadata["style"].(string); ok && stRaw != "" {
					curStyle = provider.QueryStyle(stRaw)
					curExplicit = true
				}
				if exRaw, ok := ent.Metadata["exclude"].(string); ok && exRaw != "" {
					curExclude = appendUniqueExclusion(curExclude, exRaw)
				}
				return q, curStyle, curExplicit, curExclude
			}
		}
	}

	// 2. Contiguous 5-gram / longest-CJK lookup against {known_subject} so multi-word and space-free CJK
	//    queries classify QueryStyle deterministically in < 0.2 ms.
	if !curExplicit {
		for _, b := range candidates {
			if knownSt := b.lookupKnownStyle(q); knownSt != provider.QueryStyleAuto {
				curStyle = knownSt
				curExplicit = true
				break
			}
		}
		if !curExplicit && curStyle == provider.QueryStyleDigitalArt {
			curExplicit = true
		}
	}

	return q, curStyle, curExplicit, curExclude
}

func (b *localeBundle) lookupKnownStyle(q string) provider.QueryStyle {
	if b == nil || len(b.knownStyles) == 0 {
		return provider.QueryStyleAuto
	}
	low := collapseSpaces(strings.ToLower(q))
	if st, ok := b.knownStyles[low]; ok {
		return st
	}
	if len(b.cjkStyles) > 0 && hasCJKRune(low) {
		for _, entry := range b.cjkStyles {
			if strings.Contains(low, entry.phrase) {
				return entry.style
			}
		}
	}
	tokens := strings.Fields(low)
	maxSpan := min(5, len(tokens))
	for span := maxSpan; span >= 1; span-- {
		for i := 0; i+span <= len(tokens); i++ {
			cand := strings.Join(tokens[i:i+span], " ")
			if st, ok := b.knownStyles[cand]; ok {
				return st
			}
		}
	}
	return provider.QueryStyleAuto
}

func appendUniqueExclusion(existing []string, term string) []string {
	t := canonicalExclusionTag(term)
	if t == "" {
		return existing
	}
	for _, e := range existing {
		if strings.EqualFold(e, t) {
			return existing
		}
	}
	return append(existing, t)
}

package askchilli

import (
	"strconv"
	"strings"
	"sync"

	"github.com/bytectlgo/hassil/pkg/intents"
	"github.com/bytectlgo/hassil/pkg/recognize"
	"github.com/dixieflatline76/Spice/v3/pkg/i18n"
)

type hassilEngine struct {
	enBundle *localeBundle

	bundleMu sync.RWMutex
	bundles  map[string]*localeBundle

	slotMu     sync.RWMutex
	slotCaches map[string]map[string]intents.SlotList
}

func newHassilEngineFromYAML(ctrlYAML, srchYAML []byte) (*hassilEngine, error) {
	return newHassilEngineFromAllYAML(ctrlYAML, srchYAML, knowledgeGrammarYAML)
}

func newHassilEngineFromAllYAML(ctrlYAML, srchYAML, knowYAML []byte) (*hassilEngine, error) {
	en, err := compileLocaleBundle("en", ctrlYAML, srchYAML, knowYAML)
	if err != nil {
		return nil, err
	}
	return &hassilEngine{
		enBundle: en,
		bundles:  make(map[string]*localeBundle),
	}, nil
}

func (h *hassilEngine) slotListsForContext(ctx ParseContext) map[string]intents.SlotList {
	key := slotContextKey(ctx)
	h.slotMu.RLock()
	if cached, ok := h.slotCaches[key]; ok {
		h.slotMu.RUnlock()
		return cached
	}
	h.slotMu.RUnlock()

	built := buildDynamicSlotLists(ctx)
	h.slotMu.Lock()
	if h.slotCaches == nil || len(h.slotCaches) >= 16 {
		h.slotCaches = make(map[string]map[string]intents.SlotList, 16)
	}
	h.slotCaches[key] = built
	h.slotMu.Unlock()
	return built
}

func slotContextKey(ctx ParseContext) string {
	var b strings.Builder
	b.WriteString(normalizeLocaleCode(ctx.Language))
	b.WriteByte('|')
	for _, d := range ctx.Displays {
		b.WriteString(strconv.Itoa(d.DisplayNumber))
		b.WriteByte(',')
	}
	b.WriteByte('|')
	for _, p := range ctx.Providers {
		b.WriteString(p.ID)
		b.WriteByte(':')
		b.WriteString(p.Title)
		b.WriteByte(':')
		b.WriteString(strings.Join(p.Aliases, ","))
		b.WriteByte(';')
	}
	return b.String()
}

func recognizeTwoPass(
	normWork string,
	slotLists map[string]intents.SlotList,
	primary, fallback *localeBundle,
	selectIntents func(*localeBundle) *intents.Intents,
) *recognize.RecognizeResult {
	cjkInput := hasCJKRune(normWork)
	if primary != nil && !(cjkInput && primary.code == "en") {
		if ints := selectIntents(primary); ints != nil {
			if res := recognize.RecognizeBest(normWork, ints, slotLists, nil, nil, nil, "", false, ints.Language); res != nil && res.Intent != nil {
				return res
			}
		}
	}
	if fallback != nil && fallback != primary && !(cjkInput && fallback.code == "en") {
		if ints := selectIntents(fallback); ints != nil {
			if res := recognize.RecognizeBest(normWork, ints, slotLists, nil, nil, nil, "", false, ints.Language); res != nil && res.Intent != nil {
				return res
			}
		}
	}
	return nil
}

func (h *hassilEngine) parseClause(raw string, forcePersist bool, ctx ParseContext) ParsedClause {
	clause := ParsedClause{RawText: raw}
	work := strings.TrimSpace(raw)
	if work == "" {
		return clause
	}

	if work == "?" || work == "？" {
		clause.Action = ActionHelp
		clause.Confidence = 1.0
		return clause
	}

	localeCode := normalizeLocaleCode(ctx.Language)
	bundle := h.bundleForLocale(localeCode)

	// 1. Preserve direct HTTP(S) URLs cleanly before Hassil tokenization strips punctuation.
	var extractedURL string
	if loc := reURLToken.FindStringIndex(work); loc != nil {
		extractedURL = work[loc[0]:loc[1]]
		work = strings.TrimSpace(work[:loc[0]] + " __URL_TOKEN__ " + work[loc[1]:])
		clause.QuotedSubject = true
	}

	// 2. Preserve quoted subjects verbatim (ASCII and international paired quotes) so control words inside quotes never hijack intent.
	var quotedText string
	if q, rest, ok := extractQuotedSubject(work); ok {
		quotedText = q
		work = rest
		clause.QuotedSubject = true
	}

	// 3. Fetch cached dynamic slot lists from live ParseContext (localized + English displays + CatalogSearchProvider aliases).
	slotLists := h.slotListsForContext(ctx)

	// 4. Run zero-wildcard control grammar FIRST (active locale -> English fallback) BEFORE
	//    stripping search-only exclusions ("without a frame", "no frame", "ohne Rahmen") or
	//    rotation spans ("what's in my rotation?", "how do I save to my rotation?") so control
	//    and Q&A questions are never mutilated or hijacked by greedy {query} / impliesPersist.
	var res *recognize.RecognizeResult
	if !clause.QuotedSubject {
		normCtrl := normalizeControlCandidate(work, localeCode)
		res = recognizeTwoPass(normCtrl, slotLists, bundle, h.enBundle, func(b *localeBundle) *intents.Intents {
			return b.controlIntents
		})
	}

	// 5. Extract negative exclusions (without X / ohne X / 人なしで / 不含X / -X) and "to my rotation"
	//    persistence spans for search / fallback evaluation when no direct control intent matched.
	var impliesPersist bool
	var normWork string
	if res == nil || res.Intent == nil {
		var exclusions []string
		work, exclusions = extractExclusions(work, localeCode)
		clause.Exclude = exclusions
		work, impliesPersist = stripRotationPhrase(work, localeCode)
		work = stripConversationalWrappers(work, localeCode)
		normWork = collapseSpaces(work)
		if !clause.QuotedSubject && (impliesPersist || len(exclusions) > 0) {
			// Re-check Anaphora* after excising "without X" or "to my rotation"
			// (e.g. "more by this artist in my rotation", "more art by whoever painted display 1 without people").
			ctrlAfterClean := recognizeTwoPass(normalizeControlCandidate(normWork, localeCode), slotLists, bundle, h.enBundle, func(b *localeBundle) *intents.Intents {
				return b.controlIntents
			})
			if ctrlAfterClean != nil && ctrlAfterClean.Intent != nil && strings.HasPrefix(ctrlAfterClean.Intent.Name, "Anaphora") {
				res = ctrlAfterClean
			}
		}
		if res == nil || res.Intent == nil {
			res = recognizeTwoPass(normWork, slotLists, bundle, h.enBundle, func(b *localeBundle) *intents.Intents {
				return b.searchIntents
			})
		}
	} else {
		normWork = collapseSpaces(stripConversationalWrappers(work, localeCode))
	}

	var rawDisplayVal string
	var rawProviderSlug string
	var rawQuery string
	var explicitVerb bool
	var matchedAnaphoraIntent string

	if res != nil && res.Intent != nil {
		rawDisplayVal = entityString(res, "display")
		rawProviderSlug = entityString(res, "provider")
		rawQuery = entityString(res, "query")
		anchorVal := entityString(res, "anchor")

		switch res.Intent.Name {
		case "NextWallpaper":
			clause.Action = ActionNext
		case "PreviousWallpaper":
			clause.Action = ActionPrev
		case "ShuffleWallpapers":
			clause.Action = ActionShuffle
		case "PauseRotation":
			clause.Action = ActionPause
		case "ResumeRotation":
			clause.Action = ActionResume
		case "EnterFocusMode":
			clause.Action = ActionFocusOn
		case "ExitFocusMode":
			clause.Action = ActionFocusOff
		case "FavoriteAdd":
			clause.Action = ActionFavoriteAdd
		case "FavoriteRemove":
			clause.Action = ActionFavoriteRemove
		case "BlockWallpaper":
			clause.Action = ActionBlock
		case "FrameOn":
			clause.Action = ActionFrameOn
		case "FrameOff":
			clause.Action = ActionFrameOff
		case "CropAnchor":
			clause.Action = ActionCropAnchor
			clause.Anchor = anchorVal
		case "OpenPreferences":
			clause.Action = ActionOpenPrefs
		case "OpenWallpaperSource":
			clause.Action = ActionOpenSource
		case "HelpCapabilities":
			clause.Action = ActionHelp
			clause.HelpTopic = entityString(res, "help_topic")
		case "InspectWallpaper":
			clause.Action = ActionInspect
		case "RotationStatus":
			clause.Action = ActionStatus
		case "AnaphoraArtist", "AnaphoraSimilar", "AnaphoraSource":
			clause.Action = ActionShowNow
			if forcePersist || impliesPersist {
				clause.Action = ActionAddQuery
			}
			explicitVerb = true
			matchedAnaphoraIntent = res.Intent.Name
		case "AddWallpaperQuery":
			clause.Action = ActionAddQuery
			explicitVerb = true
		case "ShowWallpaper":
			clause.Action = ActionShowNow
			explicitVerb = hasExplicitSearchVerb(normWork, localeCode)
		}
	}

	// Fallback: bare noun/subject phrase defaults to ShowWallpaper (implicit search).
	if clause.Action == ActionUnknown {
		clause.Action = ActionShowNow
		fbQuery, fbDisp, fbProv, fbVerb := extractFallbackSlots(normWork, ctx)
		if rawDisplayVal == "" && fbDisp != "" {
			rawDisplayVal = fbDisp
		}
		if rawProviderSlug == "" && fbProv != "" {
			rawProviderSlug = fbProv
		}
		rawQuery = fbQuery
		clause.ImplicitSearch = !clause.QuotedSubject && !fbVerb
	} else if clause.Action == ActionShowNow && !explicitVerb && !clause.QuotedSubject {
		clause.ImplicitSearch = true
	}

	// Resolve display targets against connected displays (needed before anaphora resolution).
	displays, dispErr := resolveDisplaySlot(rawDisplayVal, clause.Action, ctx)
	if dispErr != "" {
		clause.Error = dispErr
		return clause
	}
	clause.Displays = displays

	// Direct top-level Anaphora* intent from control.yaml.
	if matchedAnaphoraIntent != "" {
		applyAnaphoraIntent(matchedAnaphoraIntent, &clause, ctx)
		if clause.Error != "" {
			return clause
		}
		clause.ImplicitSearch = false
	} else if clause.Action.IsSearchAction() {
		// Restore preserved URL or quoted subject into search query.
		if extractedURL != "" {
			clause.Query = extractedURL
			clause.RawSubject = extractedURL
		} else if quotedText != "" {
			clause.Query = quotedText
			clause.RawSubject = quotedText
		} else {
			clause.RawSubject = collapseSpaces(rawQuery)
			q, style, explicit := cleanQueryAndExtractStyle(rawQuery)
			q, style, explicit, clause.Exclude = h.enrichQueryWithKnowledge(q, style, explicit, clause.Exclude, bundle)
			clause.Query = q
			clause.Style = style
			clause.ExplicitStyle = explicit
		}
		if (forcePersist || impliesPersist) && clause.Action == ActionShowNow {
			clause.Action = ActionAddQuery
			clause.ImplicitSearch = false
		}
		// Nested screen anaphora inside AddWallpaperQuery (e.g. "add more by this artist").
		if !clause.QuotedSubject && resolveAnaphoricSearch(clause.RawSubject, &clause, ctx, bundle, h.enBundle) {
			if clause.Error != "" {
				return clause
			}
			clause.ImplicitSearch = false
		}
	}

	// Resolve provider descriptor & readiness (runs after anaphora so "more from this museum" validates readiness too).
	if rawProviderSlug != "" && clause.Provider == "" {
		prov, found := findProviderBySlug(rawProviderSlug, ctx.Providers)
		if found {
			clause.Provider = prov.CanonicalSlug()
			clause.ProviderTitle = prov.Title
			if !prov.Ready {
				reason := strings.TrimSpace(prov.UnreadyReason)
				if reason == "" {
					reason = i18n.Tf("{{.Provider}} is not configured", map[string]any{"Provider": prov.Title})
				}
				clause.Error = reason
				return clause
			}
		}
	}

	// Guardrail: never allow unrecognized questions, greetings, or conversational chat to fall
	// through into blind wallpaper searches.
	if clause.ImplicitSearch && isUnrecognizedQuestion(raw, normWork, explicitVerb, clause.QuotedSubject, localeCode) {
		clause.QuestionGuard = true
		clause.Error = i18n.T("I handle wallpapers & screens — try an artist/topic, \"who painted this?\", or \"what can you do?\"")
		return clause
	}

	// Validate Focus Mode constraint.
	if ctx.FocusModeActive && !clause.Action.AllowedInFocusMode() {
		clause.FocusBlocked = clause.ImplicitSearch
		clause.Error = i18n.T("Exit Focus Mode before changing wallpapers")
		return clause
	}

	clause.Confidence = 1.0
	return clause
}

func findProviderBySlug(slug string, providers []ProviderDescriptor) (ProviderDescriptor, bool) {
	norm := strings.ToLower(strings.TrimSpace(slug))
	for _, p := range providers {
		if strings.ToLower(p.CanonicalSlug()) == norm || strings.ToLower(p.ID) == norm {
			return p, true
		}
	}
	return ProviderDescriptor{}, false
}

func entityString(res *recognize.RecognizeResult, name string) string {
	if res == nil {
		return ""
	}
	if res.Entities != nil {
		if ent, ok := res.Entities[name]; ok && ent != nil {
			if ent.Value != nil {
				if s, ok := ent.Value.(string); ok && strings.TrimSpace(s) != "" {
					return strings.TrimSpace(s)
				}
			}
			if t := strings.TrimSpace(ent.Text); t != "" {
				return t
			}
		}
	}
	if res.IntentData != nil && res.IntentData.Slots != nil {
		if s, ok := res.IntentData.Slots[name].(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

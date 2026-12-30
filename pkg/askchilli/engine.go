package askchilli

import (
	"context"
	"strings"

	"github.com/dixieflatline76/Spice/v3/pkg/i18n"
	"github.com/dixieflatline76/Spice/v3/pkg/provider"
)

const (
	// Stage-2 thresholds for position-gated control recovery and zero-shot style routing
	// (empirically calibrated against TaylorAI/bge-micro-v2 quantized INT8 embeddings).
	semanticIntentMinScore    float32 = 0.78
	semanticIntentMinMargin   float32 = 0.05
	semanticQuestionMinScore  float32 = 0.68
	semanticQuestionMinMargin float32 = 0.035
	semanticStyleMinScore     float32 = 0.52
	semanticStyleMinMargin    float32 = 0.015
	semanticMaxControlWords   int     = 11
)

// Engine coordinates Stage-1 deterministic Hassil parsing (<0.5 ms) and optional
// Stage-2 pure-Go Transformer self-attention refinement (~15-30 ms).
type Engine struct {
	hassil     *hassilEngine
	classifier SemanticClassifier
}

// NewEngine constructs an Ask Chilli NLU engine. classifier may be nil (Stage-1 only).
func NewEngine(classifier SemanticClassifier) (*Engine, error) {
	return newEngineWithYAML(controlGrammarYAML, searchGrammarYAML, classifier)
}

func newEngineWithYAML(ctrlYAML, srchYAML []byte, classifier SemanticClassifier) (*Engine, error) {
	h, err := newHassilEngineFromYAML(ctrlYAML, srchYAML)
	if err != nil {
		return nil, err
	}
	return &Engine{
		hassil:     h,
		classifier: classifier,
	}, nil
}

// Close releases any underlying Stage-2 classifier session.
func (e *Engine) Close() error {
	if e == nil || e.classifier == nil {
		return nil
	}
	return e.classifier.Close()
}

// ParseFast runs Stage-1 deterministic clause splitting and Hassil slot extraction (<0.5 ms).
func (e *Engine) ParseFast(input string, forcePersist bool, ctx ParseContext) CommandPlan {
	plan := CommandPlan{RawInput: input}
	clauses := SplitClauses(input, ctx)
	if len(clauses) == 0 {
		plan.Mood = MoodIdle
		plan.Whisper = BuildWhisper(plan, ctx)
		return plan
	}

	plan.Clauses = make([]ParsedClause, 0, len(clauses))
	for _, rawClause := range clauses {
		parsed := e.hassil.parseClause(rawClause, forcePersist, ctx)
		plan.Clauses = append(plan.Clauses, parsed)
	}
	finalizePlan(&plan, ctx)
	return plan
}

// RefineSemantic applies Stage-2 self-attention classification to eligible clauses in plan.
// Errors or canceled contexts degrade gracefully to the Stage-1 plan without blocking the user.
func (e *Engine) RefineSemantic(ctx context.Context, plan CommandPlan, parseCtx ParseContext) CommandPlan {
	if e == nil || e.classifier == nil || !plan.NeedsSemanticRefinement() {
		return plan
	}
	if ctx != nil && ctx.Err() != nil {
		return plan
	}

	updated := plan
	updated.Clauses = append([]ParsedClause(nil), plan.Clauses...)
	changed := false

	for i := range updated.Clauses {
		c := &updated.Clauses[i]
		if c.QuotedSubject {
			continue
		}
		intentText := strings.TrimSpace(c.RawSubject)
		styleText := strings.TrimSpace(c.Query)
		if intentText == "" {
			intentText = styleText
		}
		if styleText == "" {
			styleText = intentText
		}
		canIntent := c.ImplicitSearch && isLatinCompatibleForSemantic(intentText)
		canStyle := c.Error == "" && c.Action.IsSearchAction() && c.Provider == "" && !c.ExplicitStyle &&
			c.Style == provider.QueryStyleAuto && isLatinCompatibleForSemantic(styleText)
		if !canIntent && !canStyle {
			continue
		}
		classifyText := styleText
		if canIntent {
			classifyText = intentText
		}
		if ctx != nil && ctx.Err() != nil {
			break
		}

		scores, err := e.classifier.Classify(ctx, classifyText)
		if err != nil {
			continue
		}

		// 1. Position-gated fuzzy control / Q&A intent recovery (Latin-script gated for English WordPiece bge-micro-v2).
		minScore := semanticIntentMinScore
		minMargin := semanticIntentMinMargin
		if c.QuestionGuard {
			minScore = semanticQuestionMinScore
			minMargin = semanticQuestionMinMargin
		}
		if canIntent && len(strings.Fields(intentText)) <= semanticMaxControlWords &&
			scores.Intent != ActionUnknown && !scores.Intent.IsSearchAction() &&
			scores.IntentScore >= minScore && scores.IntentMargin >= minMargin {
			c.Action = scores.Intent
			c.Query = ""
			c.RawSubject = ""
			c.Style = provider.QueryStyleAuto
			c.ImplicitSearch = false
			c.QuestionGuard = false
			c.FocusBlocked = false
			c.SemanticRefined = true
			c.Confidence = scores.IntentScore
			c.Error = ""

			if len(c.Displays) == 0 && c.Action.RequiresSingleDisplayDefault() {
				displays, dispErr := resolveDisplaySlot("", c.Action, parseCtx)
				if dispErr != "" {
					c.Error = dispErr
				} else {
					c.Displays = displays
				}
			}
			if parseCtx.FocusModeActive && !c.Action.AllowedInFocusMode() {
				c.Error = i18n.T("Exit Focus Mode before changing wallpapers")
			}
			changed = true
			continue
		}

		// 2. Zero-shot visual QueryStyle routing when user did not pick a provider or explicit style.
		if canStyle && scores.Style != provider.QueryStyleAuto &&
			scores.StyleScore >= semanticStyleMinScore && scores.StyleMargin >= semanticStyleMinMargin {
			c.Style = scores.Style
			c.SemanticRefined = true
			c.Confidence = scores.StyleScore
			changed = true
		}
	}

	if changed {
		finalizePlan(&updated, parseCtx)
	}
	return updated
}

func finalizePlan(plan *CommandPlan, ctx ParseContext) {
	plan.Error = ""
	for _, c := range plan.Clauses {
		if c.Error != "" {
			plan.Error = c.Error
			break
		}
		if c.Action.IsSearchAction() && strings.TrimSpace(c.Query) == "" {
			plan.Error = i18n.T("Enter a wallpaper topic or URL")
			break
		}
	}

	if plan.Error != "" {
		plan.Mood = MoodConfused
		plan.Answer = nil
	} else {
		plan.Answer = BuildAnswerCard(*plan, ctx)
		if plan.Answer != nil || plan.Executable() {
			plan.Mood = MoodAha
		} else {
			plan.Mood = MoodIdle
		}
	}
	plan.Whisper = BuildWhisper(*plan, ctx)
}

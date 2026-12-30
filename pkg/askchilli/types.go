package askchilli

import (
	"context"

	"github.com/dixieflatline76/Spice/v3/pkg/provider"
)

// ActionKind identifies the canonical Spice operation represented by a parsed clause.
type ActionKind string

const (
	ActionUnknown        ActionKind = ""
	ActionShowNow        ActionKind = "show_now"
	ActionAddQuery       ActionKind = "add_query"
	ActionNext           ActionKind = "next"
	ActionPrev           ActionKind = "previous"
	ActionShuffle        ActionKind = "shuffle"
	ActionPause          ActionKind = "pause"
	ActionResume         ActionKind = "resume"
	ActionFocusOn        ActionKind = "focus_on"
	ActionFocusOff       ActionKind = "focus_off"
	ActionFavoriteAdd    ActionKind = "favorite_add"
	ActionFavoriteRemove ActionKind = "favorite_remove"
	ActionBlock          ActionKind = "block"
	ActionFrameOn        ActionKind = "frame_on"
	ActionFrameOff       ActionKind = "frame_off"
	ActionCropAnchor     ActionKind = "crop_anchor"
	ActionOpenPrefs      ActionKind = "open_preferences"
	ActionOpenSource     ActionKind = "open_source"
	ActionHelp           ActionKind = "help"
	ActionInspect        ActionKind = "inspect"
	ActionStatus         ActionKind = "status"
)

// IsSearchAction reports whether the action fetches wallpapers by query/URL.
func (a ActionKind) IsSearchAction() bool {
	return a == ActionShowNow || a == ActionAddQuery
}

// IsReadOnlyAnswer reports whether the action displays an in-card conversational answer
// without mutating wallpapers or rotation state on typing.
func (a ActionKind) IsReadOnlyAnswer() bool {
	return a == ActionHelp || a == ActionInspect || a == ActionStatus
}

// RequiresSingleDisplayDefault reports whether omitting a display target should default
// to the primary/active display instead of All Displays.
func (a ActionKind) RequiresSingleDisplayDefault() bool {
	switch a {
	case ActionFavoriteAdd, ActionFavoriteRemove, ActionBlock, ActionFrameOn, ActionFrameOff, ActionCropAnchor, ActionOpenSource:
		return true
	default:
		return false
	}
}

// AllowedInFocusMode reports whether the action may execute while Focus Mode is active.
func (a ActionKind) AllowedInFocusMode() bool {
	switch a {
	case ActionFocusOff, ActionFocusOn, ActionOpenPrefs, ActionHelp, ActionInspect, ActionStatus:
		return true
	default:
		return false
	}
}

// ChilliMood drives the animated mascot state in the Ask Chilli Spotlight popup.
type ChilliMood int

const (
	MoodIdle ChilliMood = iota
	MoodThinking
	MoodAha
	MoodConfused
)

// String returns the canonical lowercase mood identifier.
func (m ChilliMood) String() string {
	switch m {
	case MoodIdle:
		return "idle"
	case MoodThinking:
		return "thinking"
	case MoodAha:
		return "aha"
	case MoodConfused:
		return "confused"
	default:
		return "idle"
	}
}

// DisplayDescriptor describes a connected physical display and its live wallpaper metadata.
type DisplayDescriptor struct {
	DisplayNumber  int    // 1-based user-facing display number (1, 2, ...)
	MonitorID      int    // 0-based internal MonitorController ID
	Name           string // Human display label (e.g. "Display 1 (Dell U2723QE)")
	Width          int
	Height         int
	Primary        bool
	Portrait       bool
	Landscape      bool
	Ultrawide      bool
	Leftmost       bool
	Rightmost      bool
	Paused         bool
	Favorited      bool
	VirtualFramed  bool
	WallpaperID    string
	WallpaperTitle string
	Artist         string
	Year           string
	ProviderID     string
	ProviderTitle  string
	ViewURL        string
}

// AnswerRow is one interactive or informational row inside Concept A's expandable Answer Drawer.
type AnswerRow struct {
	Badge       string // Short tag/prefix (e.g. "ART", "INFO", "CMD", "#1", "#2", "NOW", "MORE")
	Title       string // Primary bold line
	Subtitle    string // Secondary muted line
	FillPrompt  string // Optional example prompt filled into input when clicked/selected
	OpenDisplay int    // Optional 1-based display number whose source URL opens when clicked/activated
	PrimaryCTA  string // Optional prominent Amber CTA pill rendered on this row (e.g. "Open Source")
	ActionHint  string // Right-aligned hint label (e.g. "Try ->")
}

// AnswerCard represents an in-card conversational reply (e.g. Help, Wallpaper Info, or Status).
type AnswerCard struct {
	Heading     string
	Rows        []AnswerRow
	ActionLabel string // Optional primary Enter CTA
}

// ProviderDescriptor describes a searchable catalog provider discovered dynamically via
// provider.CatalogSearchProvider (zero hardcoded provider lists in pkg/askchilli).
type ProviderDescriptor struct {
	ID                 string
	Title              string
	Aliases            []string // First entry is canonical slug (CatalogSearchProvider.QueryAliases)
	Ready              bool
	UnreadyReason      string
	SupportsExclusions bool
	StyleScores        map[provider.QueryStyle]int
}

// CanonicalSlug returns the primary lowercase search slug for the provider.
func (p ProviderDescriptor) CanonicalSlug() string {
	if len(p.Aliases) > 0 && p.Aliases[0] != "" {
		return p.Aliases[0]
	}
	return p.ID
}

// ParseContext snapshots live Spice topology, locale, and readiness for pure, lock-free parsing.
type ParseContext struct {
	Language           string // Resolved app language code (e.g. "en", "de", "ja", "zh")
	Displays           []DisplayDescriptor
	Providers          []ProviderDescriptor
	DefaultMonitorID   int // -1 for All Displays, or >= 0 when handed off from Quick Bar
	FocusModeActive    bool
	ActivitySuppressed bool
	FrequencyMinutes   int
	ActiveQueryCount   int
}

// ParsedClause is one normalized executable command extracted from user input.
type ParsedClause struct {
	RawText         string
	RawSubject      string // Pre-filler subject retained for Stage-2 semantic intent scoring
	Action          ActionKind
	Query           string
	Provider        string // Canonical provider slug (empty = auto)
	ProviderTitle   string
	Style           provider.QueryStyle
	Exclude         []string
	Displays        []int // 1-based display numbers; empty means All Displays
	Anchor          string
	HelpTopic       string // Optional topic key for HelpCapabilities (shortcuts, sources, framing, focus, search, privacy)
	ImplicitSearch  bool   // True when Stage 1 fell back to bare wildcard search (eligible for Stage-2 intent promotion)
	ExplicitStyle   bool   // True when explicit style tokens appeared in user input
	QuotedSubject   bool   // True when subject was wrapped in quotes or is a direct URL
	QuestionGuard   bool   // True when blocked by conversational question guardrail (eligible for Stage-2 intent recovery)
	FocusBlocked    bool   // True when tentative search was blocked by Focus Mode (eligible for Stage-2 FocusOff promotion)
	SemanticRefined bool
	Confidence      float32
	Error           string
}

// CommandPlan holds the complete parsed result for one Ask Chilli input string.
type CommandPlan struct {
	RawInput string
	Clauses  []ParsedClause
	Mood     ChilliMood
	Whisper  string
	Answer   *AnswerCard
	Error    string
}

// Executable reports whether pressing Enter performs an immediate domain action.
// All read-only conversational answers (Help, Status, Inspect) stay open in-card on Enter
// so touch-typists who finish a question with Enter never accidentally dismiss the answer
// or pop open a browser before reading it.
func (p CommandPlan) Executable() bool {
	if p.Error != "" || len(p.Clauses) == 0 {
		return false
	}
	for _, c := range p.Clauses {
		if c.Error != "" || c.Action == ActionUnknown {
			return false
		}
		if c.Action.IsReadOnlyAnswer() {
			return false
		}
		if c.Action.IsSearchAction() && c.Query == "" {
			return false
		}
	}
	return true
}

// NeedsSemanticRefinement reports whether Stage-2 Transformer scoring can improve any clause.
func (p CommandPlan) NeedsSemanticRefinement() bool {
	if len(p.Clauses) == 0 {
		return false
	}
	for _, c := range p.Clauses {
		if c.Error != "" && !c.QuestionGuard && !c.FocusBlocked {
			continue
		}
		intentText := c.RawSubject
		if intentText == "" {
			intentText = c.Query
		}
		if c.ImplicitSearch && !c.QuotedSubject && isLatinCompatibleForSemantic(intentText) {
			return true
		}
		if c.Action.IsSearchAction() && c.Provider == "" && !c.ExplicitStyle && c.Style == provider.QueryStyleAuto &&
			!c.QuotedSubject && isLatinCompatibleForSemantic(c.Query) {
			return true
		}
	}
	return false
}

// SemanticScores holds the single-pass bi-encoder Transformer similarity outputs.
type SemanticScores struct {
	Intent       ActionKind
	IntentScore  float32
	IntentMargin float32
	Style        provider.QueryStyle
	StyleScore   float32
	StyleMargin  float32
}

// SemanticClassifier abstracts Stage-2 self-attention classification so tests run
// hermetically and Lite builds omit ONNX dependencies cleanly.
type SemanticClassifier interface {
	Classify(ctx context.Context, text string) (SemanticScores, error)
	Close() error
}

package ui

import (
	"context"
	"image"
)

// AskChilliMood drives the animated mascot state in the Ask Chilli Spotlight overlay.
type AskChilliMood int

const (
	AskChilliMoodIdle AskChilliMood = iota
	AskChilliMoodThinking
	AskChilliMoodAha
	AskChilliMoodConfused
)

// String returns the canonical lowercase mood identifier.
func (m AskChilliMood) String() string {
	switch m {
	case AskChilliMoodIdle:
		return "idle"
	case AskChilliMoodThinking:
		return "thinking"
	case AskChilliMoodAha:
		return "aha"
	case AskChilliMoodConfused:
		return "confused"
	default:
		return "idle"
	}
}

// AskChilliDisplayTarget identifies a connected physical display for the UI target cycler (#1, #2, ALL).
type AskChilliDisplayTarget struct {
	MonitorID     int
	DisplayNumber int
}

// AskChilliAnswerRow is one interactive or informational row inside Concept A's expandable Answer Drawer.
type AskChilliAnswerRow struct {
	Badge       string // Short tag/prefix (e.g. "ART", "INFO", "CMD", "#1", "#2", "NOW", "MORE")
	Title       string // Primary bold line
	Subtitle    string // Secondary muted line
	FillPrompt  string // Optional example prompt filled into input when clicked/selected
	OpenDisplay int    // Optional 1-based display number whose source URL opens when clicked/activated
	PrimaryCTA  string // Optional prominent Amber CTA pill rendered on this row (e.g. "Open Source")
	ActionHint  string // Right-aligned hint label (e.g. "Try ->")
}

// AskChilliAnswerCard represents an in-card conversational reply (e.g. Help, Wallpaper Info, or Status).
type AskChilliAnswerCard struct {
	Heading     string
	Rows        []AskChilliAnswerRow
	ActionLabel string // Optional primary Enter CTA
}

// AskChilliEval holds the pure UI presentation snapshot for an evaluated user input string.
// Plan carries an opaque domain handle so RefineSemantic and Execute never re-parse from scratch.
type AskChilliEval struct {
	Mood            AskChilliMood
	Whisper         string
	Error           string
	Executable      bool
	NeedsRefinement bool
	Answer          *AskChilliAnswerCard
	Plan            any
}

// AskChilliPopupSpec carries a lock-free UI snapshot and NLU-agnostic domain callbacks
// across the Hexagonal UI port so pkg/ui and ui/ have zero dependency on pkg/askchilli.
type AskChilliPopupSpec struct {
	DefaultMonitorID int
	SpawnBounds      image.Rectangle
	Displays         []AskChilliDisplayTarget
	IdleWhisper      string
	EvaluateFast     func(input string, forcePersist bool, targetMonitorID int) AskChilliEval
	RefineSemantic   func(ctx context.Context, eval AskChilliEval, targetMonitorID int) AskChilliEval
	Execute          func(ctx context.Context, eval AskChilliEval) (string, error)
	OpenDisplayURL   func(ctx context.Context, displayNumber int) (string, error)
}

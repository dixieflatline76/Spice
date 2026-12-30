package keymap

import (
	"strings"
	"unicode"
)

// PhysicalKey identifies a hardware-position key independent of OS keycode numbering.
type PhysicalKey uint16

const (
	KeyNone PhysicalKey = iota
	KeyDigit0
	KeyDigit1
	KeyDigit2
	KeyDigit3
	KeyDigit4
	KeyDigit5
	KeyDigit6
	KeyDigit7
	KeyDigit8
	KeyDigit9
	KeyTab
	KeyShiftTab
	KeyCommitClose // Return or Escape inside Stage 2
	KeyAskChilli   // Space inside Stage 2 (repurposed to summon Ask Chilli in Full Edition; closes in Lite)

	// Positional 3x3 crop anchor block (US QWERTY: Q W E / A S D / Z X C)
	KeyGridTL
	KeyGridTC
	KeyGridTR
	KeyGridML
	KeyGridMC
	KeyGridMR
	KeyGridBL
	KeyGridBC
	KeyGridBR

	KeyAutoCrop     // Physical G
	KeyFrame        // Stage 1: printed M; Stage 2: physical F or M
	KeyFrameLegacyF // Physical F (disallowed in persistent Ctrl+Cmd+F on macOS)
	KeyPause        // P
	KeyShuffle      // R
	KeyInfo         // I
	KeySync         // Y
	KeyPreferences  // O
	KeyBossMode     // Stage 1: printed Z; Stage 2: physical H
	KeyPrev         // Left Arrow or physical V
	KeyNext         // Right Arrow or physical B
	KeyFav          // Up Arrow
	KeyBlock        // Down Arrow
	KeyDeleteOS     // Delete key (for Ctrl+Alt+Del denylist check)
)

// Mods is a platform-neutral bitmask of modifier keys.
type Mods uint8

const (
	ModNone Mods = 0
	ModCtrl Mods = 1 << iota
	ModAlt
	ModShift
	ModSuper // Cmd on macOS, Win on Windows, Super on Linux
)

// ActionID is a stable string identifier persisted in Config.Tier1DisabledActions.
type ActionID string

const (
	ActionNone        ActionID = ""
	ActionNext        ActionID = "next"
	ActionPrev        ActionID = "prev"
	ActionFavorite    ActionID = "favorite"
	ActionBlock       ActionID = "block"
	ActionFrame       ActionID = "frame"
	ActionPause       ActionID = "pause"
	ActionShuffle     ActionID = "shuffle"
	ActionInfo        ActionID = "info"
	ActionFocusMode   ActionID = "focus_mode"
	ActionPreferences ActionID = "preferences"
	ActionSync        ActionID = "sync"
	ActionCommitClose ActionID = "commit_close"
	ActionAskChilli   ActionID = "ask_chilli"
)

// CropAnchor numeric values mirror pkg/provider.CropAnchor (200..209) so core/keymap
// stays free of pkg/provider or pkg/wallpaper imports.
const (
	AnchorAuto         = 200
	AnchorTopLeft      = 201
	AnchorTopCenter    = 202
	AnchorTopRight     = 203
	AnchorMiddleLeft   = 204
	AnchorMiddleCenter = 205
	AnchorMiddleRight  = 206
	AnchorBottomLeft   = 207
	AnchorBottomCenter = 208
	AnchorBottomRight  = 209
)

// CropAnchorForKey returns the provider.CropAnchor int value (200..209) for a crop key.
func CropAnchorForKey(k PhysicalKey) (int, bool) {
	switch k {
	case KeyAutoCrop:
		return AnchorAuto, true
	case KeyGridTL:
		return AnchorTopLeft, true
	case KeyGridTC:
		return AnchorTopCenter, true
	case KeyGridTR:
		return AnchorTopRight, true
	case KeyGridML:
		return AnchorMiddleLeft, true
	case KeyGridMC:
		return AnchorMiddleCenter, true
	case KeyGridMR:
		return AnchorMiddleRight, true
	case KeyGridBL:
		return AnchorBottomLeft, true
	case KeyGridBC:
		return AnchorBottomCenter, true
	case KeyGridBR:
		return AnchorBottomRight, true
	default:
		return 0, false
	}
}

// DigitForKey returns 0..9 for KeyDigit0..KeyDigit9.
func DigitForKey(k PhysicalKey) (int, bool) {
	if k >= KeyDigit0 && k <= KeyDigit9 {
		return int(k - KeyDigit0), true
	}
	return 0, false
}

// Stage2ActionForKey maps a non-crop, non-digit Stage 2 key to its ActionID and whether it exits the HUD.
func Stage2ActionForKey(k PhysicalKey) (ActionID, bool) {
	switch k {
	case KeyNext:
		return ActionNext, false
	case KeyPrev:
		return ActionPrev, false
	case KeyFav:
		return ActionFavorite, false
	case KeyBlock:
		return ActionBlock, false
	case KeyFrame:
		return ActionFrame, false
	case KeyPause:
		return ActionPause, false
	case KeyShuffle:
		return ActionShuffle, false
	case KeySync:
		return ActionSync, false
	case KeyInfo:
		return ActionInfo, true
	case KeyPreferences:
		return ActionPreferences, true
	case KeyBossMode:
		return ActionFocusMode, true
	case KeyCommitClose:
		return ActionCommitClose, true
	case KeyAskChilli:
		return ActionAskChilli, true
	default:
		return ActionNone, false
	}
}

// DefaultGridLabels returns the canonical US QWERTY 3x3 keycap labels.
func DefaultGridLabels() [9]string {
	return [9]string{"Q", "W", "E", "A", "S", "D", "Z", "X", "C"}
}

// SanitizeGridLabels normalizes active-layout 3x3 labels to single uppercase Latin glyphs,
// falling back per-cell to ASCII QWERTY if a layout produces empty or non-Latin (e.g. CJK) runes
// so gofont never renders missing-glyph tofu boxes.
func SanitizeGridLabels(raw [9]string) [9]string {
	defaults := DefaultGridLabels()
	var out [9]string
	for i := 0; i < 9; i++ {
		s := strings.TrimSpace(raw[i])
		if s == "" {
			out[i] = defaults[i]
			continue
		}
		runes := []rune(strings.ToUpper(s))
		r := runes[0]
		if r >= '!' && r <= 0x024F && (unicode.IsLetter(r) || unicode.IsDigit(r)) {
			out[i] = string(r)
		} else {
			out[i] = defaults[i]
		}
	}
	return out
}

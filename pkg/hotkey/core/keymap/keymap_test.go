package keymap

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCropAnchorMappingMatchesProviderValues(t *testing.T) {
	expected := map[PhysicalKey]int{
		KeyAutoCrop: 200, // AnchorAuto
		KeyGridTL:   201, // AnchorTopLeft
		KeyGridTC:   202, // AnchorTopCenter
		KeyGridTR:   203, // AnchorTopRight
		KeyGridML:   204, // AnchorMiddleLeft
		KeyGridMC:   205, // AnchorMiddleCenter
		KeyGridMR:   206, // AnchorMiddleRight
		KeyGridBL:   207, // AnchorBottomLeft
		KeyGridBC:   208, // AnchorBottomCenter
		KeyGridBR:   209, // AnchorBottomRight
	}
	for k, want := range expected {
		got, ok := CropAnchorForKey(k)
		assert.True(t, ok, "expected crop anchor for key %v", k)
		assert.Equal(t, want, got, "crop anchor mismatch for key %v", k)
	}
	_, ok := CropAnchorForKey(KeyNext)
	assert.False(t, ok)
}

func TestDefaultStage1Specs_AllElevenActionsEnabledByDefault(t *testing.T) {
	specs := DefaultStage1Specs()
	require.Len(t, specs, 11)

	byID := make(map[ActionID]Stage1Spec, len(specs))
	for _, s := range specs {
		byID[s.Action] = s
	}

	wantActions := []ActionID{
		ActionNext,
		ActionPrev,
		ActionFavorite,
		ActionBlock,
		ActionFrame,
		ActionPause,
		ActionShuffle,
		ActionInfo,
		ActionFocusMode,
		ActionPreferences,
		ActionSync,
	}
	for _, a := range wantActions {
		spec, ok := byID[a]
		require.True(t, ok, "missing default Stage 1 spec for %s", a)
		assert.True(t, spec.DefaultEnabled, "Stage 1 action %s must default ON for single-monitor control", a)
	}

	// Frame uses 'M' in Stage 1 to avoid macOS Ctrl+Cmd+F Full Screen
	assert.Equal(t, byte('M'), byID[ActionFrame].Letter)
	assert.Equal(t, uint16(0x4D), byID[ActionFrame].WinVK)
	assert.Equal(t, uint16(46), byID[ActionFrame].DarwinFallbackKVK)

	// Sync uses 'Y' in Stage 1 to avoid macOS Ctrl+Cmd+D Look Up
	assert.Equal(t, byte('Y'), byID[ActionSync].Letter)
	assert.Equal(t, byte('Z'), byID[ActionFocusMode].Letter)
	assert.Equal(t, byte('O'), byID[ActionPreferences].Letter)

	// Per-wallpaper curation/framing Stage 1 chords MUST be marked SingleDisplayOnly=true,
	// while true global chords remain SingleDisplayOnly=false.
	singleOnly := map[ActionID]bool{
		ActionFavorite: true,
		ActionBlock:    true,
		ActionFrame:    true,
	}
	for _, s := range specs {
		assert.Equal(t, singleOnly[s.Action], s.SingleDisplayOnly, "SingleDisplayOnly mismatch for %s", s.Action)
	}
}

func TestStage2ActionMapping(t *testing.T) {
	// Both F and M toggle frame inside Stage 2; H triggers Boss Mode; I/O/H/CommitClose exit HUD
	actF, exitF := Stage2ActionForKey(KeyFrame)
	assert.Equal(t, ActionFrame, actF)
	assert.False(t, exitF)

	actH, exitH := Stage2ActionForKey(KeyBossMode)
	assert.Equal(t, ActionFocusMode, actH)
	assert.True(t, exitH)

	actI, exitI := Stage2ActionForKey(KeyInfo)
	assert.Equal(t, ActionInfo, actI)
	assert.True(t, exitI)

	actO, exitO := Stage2ActionForKey(KeyPreferences)
	assert.Equal(t, ActionPreferences, actO)
	assert.True(t, exitO)

	actClose, exitClose := Stage2ActionForKey(KeyCommitClose)
	assert.Equal(t, ActionCommitClose, actClose)
	assert.True(t, exitClose)

	// Remaining repeatable Stage 2 actions + default unknown key
	for k, want := range map[PhysicalKey]ActionID{
		KeyNext:    ActionNext,
		KeyPrev:    ActionPrev,
		KeyFav:     ActionFavorite,
		KeyBlock:   ActionBlock,
		KeyPause:   ActionPause,
		KeyShuffle: ActionShuffle,
		KeySync:    ActionSync,
		KeyNone:    ActionNone,
	} {
		got, exit := Stage2ActionForKey(k)
		assert.Equal(t, want, got)
		assert.False(t, exit)
	}

	// Digit helper
	d0, ok0 := DigitForKey(KeyDigit0)
	assert.True(t, ok0)
	assert.Equal(t, 0, d0)
	d9, ok9 := DigitForKey(KeyDigit9)
	assert.True(t, ok9)
	assert.Equal(t, 9, d9)
	_, okNone := DigitForKey(KeyGridTL)
	assert.False(t, okNone)
}

func TestSanitizeGridLabels_FallsBackToASCIIOnNonLatinOrEmpty(t *testing.T) {
	// German QWERTZ passes through cleanly
	de := [9]string{"q", "w", "e", "a", "s", "d", "y", "x", "c"}
	assert.Equal(t, [9]string{"Q", "W", "E", "A", "S", "D", "Y", "X", "C"}, SanitizeGridLabels(de))

	// French AZERTY passes through cleanly
	fr := [9]string{"a", "z", "e", "q", "s", "d", "w", "x", "c"}
	assert.Equal(t, [9]string{"A", "Z", "E", "Q", "S", "D", "W", "X", "C"}, SanitizeGridLabels(fr))

	// Japanese Kana / Chinese / empty falls back to ASCII QWERTY so gofont never renders tofu boxes
	jp := [9]string{"た", "て", "い", "", "と", "し", "つ", "さ", "そ"}
	assert.Equal(t, DefaultGridLabels(), SanitizeGridLabels(jp))
}

package gate

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestLeftModGate_CleanTapAndImmediateMenuSuppressor(t *testing.T) {
	t0 := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	now := t0
	g := New(250 * time.Millisecond)

	// LeftMod1 down -> not both yet
	assert.Equal(t, EffectNone, g.OnLeftMod1Down(now))

	// LeftMod2 down 20ms later -> MUST emit EffectPulseMenuSuppressor IMMEDIATELY while held!
	now = now.Add(20 * time.Millisecond)
	assert.Equal(t, EffectPulseMenuSuppressor, g.OnLeftMod2Down(now))
	assert.True(t, g.IsBothHeld())

	// Auto-repeat while still held must not double-pulse
	now = now.Add(30 * time.Millisecond)
	assert.Equal(t, EffectNone, g.OnLeftMod2Down(now))

	// Release LeftMod1 first, then LeftMod2 at 150ms total -> CleanTap!
	now = now.Add(80 * time.Millisecond)
	assert.Equal(t, EffectNone, g.OnLeftMod1Up(now))
	now = now.Add(20 * time.Millisecond)
	assert.Equal(t, EffectCleanTap, g.OnLeftMod2Up(now))
	assert.False(t, g.IsBothHeld())
}

func TestLeftModGate_HoldOverThresholdCancels(t *testing.T) {
	t0 := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	g := New(250 * time.Millisecond)

	g.OnLeftMod1Down(t0)
	assert.Equal(t, EffectPulseMenuSuppressor, g.OnLeftMod2Down(t0.Add(10*time.Millisecond)))

	// Hold 260ms after both-down -> release must NOT trigger CleanTap
	g.OnLeftMod1Up(t0.Add(270 * time.Millisecond))
	assert.Equal(t, EffectNone, g.OnLeftMod2Up(t0.Add(280*time.Millisecond)))
}

func TestLeftModGate_RightModOtherKeyMouseOrStage1Consumes(t *testing.T) {
	t0 := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

	cases := []struct {
		name      string
		interrupt func(g *LeftModGate)
	}{
		{"AltGr / RightMod", func(g *LeftModGate) { g.OnRightModDown() }},
		{"3rd key down", func(g *LeftModGate) { g.OnOtherKeyDown() }},
		{"mouse click", func(g *LeftModGate) { g.OnMouseDown() }},
		{"Stage 1 hotkey fired", func(g *LeftModGate) { g.NotifyStage1Fired() }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			g := New(250 * time.Millisecond)
			g.OnLeftMod1Down(t0)
			assert.Equal(t, EffectPulseMenuSuppressor, g.OnLeftMod2Down(t0.Add(10*time.Millisecond)))
			tc.interrupt(g)
			g.OnLeftMod1Up(t0.Add(90 * time.Millisecond))
			assert.Equal(t, EffectNone, g.OnLeftMod2Up(t0.Add(100*time.Millisecond)))

			// Subsequent fresh clean tap works cleanly after full release
			t1 := t0.Add(500 * time.Millisecond)
			g.OnLeftMod2Down(t1)
			assert.Equal(t, EffectPulseMenuSuppressor, g.OnLeftMod1Down(t1.Add(10*time.Millisecond)))
			g.OnLeftMod2Up(t1.Add(80 * time.Millisecond))
			assert.Equal(t, EffectCleanTap, g.OnLeftMod1Up(t1.Add(90*time.Millisecond)))
		})
	}
}

func TestLeftModGate_AltGrSequenceNeverPulsesOrTaps(t *testing.T) {
	// European AltGr sends fake LeftCtrl (Mod1) + RightAlt (RightMod) -> never arms!
	t0 := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	g := New(250 * time.Millisecond)

	assert.Equal(t, EffectNone, g.OnLeftMod1Down(t0))
	g.OnRightModDown()
	g.OnOtherKeyDown() // e.g. 'Q' for '@'
	assert.Equal(t, EffectNone, g.OnLeftMod1Up(t0.Add(50*time.Millisecond)))
	assert.False(t, g.IsBothHeld())

	// Reset clears any stuck state
	g.OnLeftMod1Down(t0.Add(100 * time.Millisecond))
	g.OnLeftMod2Down(t0.Add(110 * time.Millisecond))
	g.Reset()
	assert.False(t, g.IsBothHeld())
	assert.NotNil(t, New(0))
}

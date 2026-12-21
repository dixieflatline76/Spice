package gate

import "time"

// Effect is returned synchronously by LeftModGate transitions.
type Effect uint8

const (
	EffectNone Effect = iota
	// EffectPulseMenuSuppressor MUST fire immediately while both left modifiers are held
	// so Windows DefWindowProc never triggers SC_KEYMENU (File menu / KeyTips) on Alt release.
	EffectPulseMenuSuppressor
	// EffectCleanTap fires when both physical left modifiers were tapped and released cleanly.
	EffectCleanTap
)

// LeftModGate is a pure-Go state machine distinguishing a clean 2-modifier tap
// (Left Ctrl + Left Alt <= MaxTapDuration) from holds, 3-key chords, AltGr, and mouse clicks.
type LeftModGate struct {
	maxTap   time.Duration
	mod1Down bool
	mod2Down bool
	gateHeld bool
	consumed bool
	bothAt   time.Time
}

// New creates a LeftModGate with the given maximum tap ceiling (defaults to 250ms if <= 0).
func New(maxTap time.Duration) *LeftModGate {
	if maxTap <= 0 {
		maxTap = 250 * time.Millisecond
	}
	return &LeftModGate{maxTap: maxTap}
}

// IsBothHeld reports whether both physical left modifiers are currently down.
func (g *LeftModGate) IsBothHeld() bool {
	return g.mod1Down && g.mod2Down
}

// Reset clears all tracked modifier state (e.g. on focus loss or service stop).
func (g *LeftModGate) Reset() {
	g.mod1Down = false
	g.mod2Down = false
	g.gateHeld = false
	g.consumed = false
	g.bothAt = time.Time{}
}

func (g *LeftModGate) OnLeftMod1Down(now time.Time) Effect {
	wasBoth := g.mod1Down && g.mod2Down
	g.mod1Down = true
	return g.checkBothDown(wasBoth, now)
}

func (g *LeftModGate) OnLeftMod2Down(now time.Time) Effect {
	wasBoth := g.mod1Down && g.mod2Down
	g.mod2Down = true
	return g.checkBothDown(wasBoth, now)
}

func (g *LeftModGate) OnLeftMod1Up(now time.Time) Effect {
	g.mod1Down = false
	return g.checkAllUp(now)
}

func (g *LeftModGate) OnLeftMod2Up(now time.Time) Effect {
	g.mod2Down = false
	return g.checkAllUp(now)
}

func (g *LeftModGate) OnRightModDown() {
	g.consumed = true
}

func (g *LeftModGate) OnOtherKeyDown() {
	if g.mod1Down || g.mod2Down || g.gateHeld {
		g.consumed = true
	}
}

func (g *LeftModGate) OnMouseDown() {
	if g.mod1Down || g.mod2Down || g.gateHeld {
		g.consumed = true
	}
}

func (g *LeftModGate) NotifyStage1Fired() {
	g.consumed = true
}

func (g *LeftModGate) checkBothDown(wasBoth bool, now time.Time) Effect {
	if !wasBoth && g.mod1Down && g.mod2Down && !g.consumed {
		g.gateHeld = true
		g.bothAt = now
		return EffectPulseMenuSuppressor
	}
	return EffectNone
}

func (g *LeftModGate) checkAllUp(now time.Time) Effect {
	if g.mod1Down || g.mod2Down {
		return EffectNone
	}
	eff := EffectNone
	if g.gateHeld && !g.consumed && now.Sub(g.bothAt) <= g.maxTap {
		eff = EffectCleanTap
	}
	g.gateHeld = false
	g.consumed = false
	g.bothAt = time.Time{}
	return eff
}

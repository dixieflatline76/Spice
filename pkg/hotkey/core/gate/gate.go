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

// DefaultMaxTapDuration is the default press-to-full-release ceiling for a clean two-modifier tap.
// 950ms comfortably accommodates deliberate post-mouse Alt+Ctrl presses (e.g. right after clicking
// Apply Changes in Preferences) while any 3rd key, Stage 1 chord, or AltGr still cancels in 0ms.
const (
	DefaultMaxTapDuration  = 950 * time.Millisecond
	staleModifierThreshold = 2500 * time.Millisecond
)

// LeftModGate is a pure-Go state machine distinguishing a clean 2-modifier tap
// (Left Ctrl + Left Alt <= MaxTapDuration) from holds, 3-key chords, AltGr, and mouse clicks.
type LeftModGate struct {
	maxTap         time.Duration
	mod1Down       bool
	mod2Down       bool
	mod1At         time.Time
	mod2At         time.Time
	mod1VerifiedAt time.Time
	mod2VerifiedAt time.Time
	gateHeld       bool
	consumed       bool
	bothAt         time.Time
	rejectedHold   time.Duration
}

// New creates a LeftModGate with the given maximum tap ceiling (defaults to DefaultMaxTapDuration if <= 0).
func New(maxTap time.Duration) *LeftModGate {
	if maxTap <= 0 {
		maxTap = DefaultMaxTapDuration
	}
	return &LeftModGate{maxTap: maxTap}
}

// MaxTapDuration returns the configured press-to-release ceiling for a clean two-modifier tap.
func (g *LeftModGate) MaxTapDuration() time.Duration {
	return g.maxTap
}

// IsBothHeld reports whether both physical left modifiers are currently down.
func (g *LeftModGate) IsBothHeld() bool {
	return g.mod1Down && g.mod2Down
}

// IsAnyHeld reports whether either physical left modifier is currently down.
func (g *LeftModGate) IsAnyHeld() bool {
	return g.mod1Down || g.mod2Down
}

// NeedsHardwareSync reports whether the gate currently tracks held modifier state
// that may benefit from OS hardware key-state verification.
func (g *LeftModGate) NeedsHardwareSync() bool {
	return g.mod1Down || g.mod2Down
}

// TakeRejectedHoldDuration returns the held duration of the most recent unconsumed
// two-modifier press that exceeded MaxTapDuration, clearing the recorded value.
func (g *LeftModGate) TakeRejectedHoldDuration() (time.Duration, bool) {
	if g.rejectedHold <= 0 {
		return 0, false
	}
	d := g.rejectedHold
	g.rejectedHold = 0
	return d, true
}

// Reset clears all tracked modifier state (e.g. on focus loss or service stop).
func (g *LeftModGate) Reset() {
	g.mod1Down = false
	g.mod2Down = false
	g.mod1At = time.Time{}
	g.mod2At = time.Time{}
	g.mod1VerifiedAt = time.Time{}
	g.mod2VerifiedAt = time.Time{}
	g.rejectedHold = 0
	g.resetGestureState()
}

// SyncPhysicalState reconciles tracked modifier state against live OS hardware key state
// on key-down events. Modifiers confirmed physically held by the OS have their liveness
// timestamp refreshed so multi-second Ctrl+Alt+Arrow browsing never expires mid-hold.
// Unconsumed left modifiers within maxTap are preserved so queued fast-tap FIFO batches
// never lose ordering; once consumed or past maxTap, any missed key-up heals in 0ms.
func (g *LeftModGate) SyncPhysicalState(mod1Held, mod2Held bool, now time.Time) bool {
	reconciled := false
	if g.mod1Down {
		if mod1Held {
			g.mod1VerifiedAt = now
		} else if g.consumed || (!g.mod1At.IsZero() && now.Sub(g.mod1At) > g.maxTap) {
			g.mod1Down = false
			g.mod1At = time.Time{}
			g.mod1VerifiedAt = time.Time{}
			reconciled = true
		}
	}
	if g.mod2Down {
		if mod2Held {
			g.mod2VerifiedAt = now
		} else if g.consumed || (!g.mod2At.IsZero() && now.Sub(g.mod2At) > g.maxTap) {
			g.mod2Down = false
			g.mod2At = time.Time{}
			g.mod2VerifiedAt = time.Time{}
			reconciled = true
		}
	}
	if reconciled {
		if !g.mod1Down && !g.mod2Down {
			g.resetGestureState()
		} else {
			g.gateHeld = false
			g.bothAt = time.Time{}
		}
	}
	return reconciled
}

func (g *LeftModGate) resetGestureState() {
	g.gateHeld = false
	g.consumed = false
	g.bothAt = time.Time{}
}

func (g *LeftModGate) expireStaleModifiers(now time.Time) {
	thresh := max(staleModifierThreshold, 2*g.maxTap)
	stale1 := g.mod1Down && !g.mod1VerifiedAt.IsZero() && now.Sub(g.mod1VerifiedAt) > thresh
	stale2 := g.mod2Down && !g.mod2VerifiedAt.IsZero() && now.Sub(g.mod2VerifiedAt) > thresh
	if stale1 {
		g.mod1Down = false
		g.mod1At = time.Time{}
		g.mod1VerifiedAt = time.Time{}
	}
	if stale2 {
		g.mod2Down = false
		g.mod2At = time.Time{}
		g.mod2VerifiedAt = time.Time{}
	}
	if !g.mod1Down && !g.mod2Down {
		g.resetGestureState()
	} else if stale1 || stale2 {
		g.gateHeld = false
		g.bothAt = time.Time{}
	}
}

func (g *LeftModGate) OnLeftMod1Down(now time.Time) Effect {
	g.expireStaleModifiers(now)
	wasBoth := g.mod1Down && g.mod2Down
	if !g.mod1Down {
		g.mod1Down = true
		g.mod1At = now
		g.mod1VerifiedAt = now
	}
	return g.checkBothDown(wasBoth, now)
}

func (g *LeftModGate) OnLeftMod2Down(now time.Time) Effect {
	g.expireStaleModifiers(now)
	wasBoth := g.mod1Down && g.mod2Down
	if !g.mod2Down {
		g.mod2Down = true
		g.mod2At = now
		g.mod2VerifiedAt = now
	}
	return g.checkBothDown(wasBoth, now)
}

func (g *LeftModGate) OnLeftMod1Up(now time.Time) Effect {
	g.mod1Down = false
	g.mod1At = time.Time{}
	g.mod1VerifiedAt = time.Time{}
	return g.checkAllUp(now)
}

func (g *LeftModGate) OnLeftMod2Up(now time.Time) Effect {
	g.mod2Down = false
	g.mod2At = time.Time{}
	g.mod2VerifiedAt = time.Time{}
	return g.checkAllUp(now)
}

func (g *LeftModGate) consumeCurrentGesture() {
	if g.mod1Down || g.mod2Down || g.gateHeld {
		g.consumed = true
		g.gateHeld = false
	}
}

func (g *LeftModGate) OnRightModDown() {
	g.consumeCurrentGesture()
}

func (g *LeftModGate) OnOtherKeyDown() {
	g.consumeCurrentGesture()
}

func (g *LeftModGate) OnMouseDown() {
	g.consumeCurrentGesture()
}

func (g *LeftModGate) NotifyStage1Fired() {
	g.consumeCurrentGesture()
}

func (g *LeftModGate) checkBothDown(wasBoth bool, now time.Time) Effect {
	if !wasBoth && g.mod1Down && g.mod2Down && !g.consumed {
		g.gateHeld = true
		g.bothAt = now
		g.rejectedHold = 0
		return EffectPulseMenuSuppressor
	}
	return EffectNone
}

func (g *LeftModGate) checkAllUp(now time.Time) Effect {
	if g.mod1Down || g.mod2Down {
		return EffectNone
	}
	eff := EffectNone
	if g.gateHeld && !g.consumed {
		held := now.Sub(g.bothAt)
		if held <= g.maxTap {
			eff = EffectCleanTap
		} else {
			g.rejectedHold = held
		}
	}
	g.resetGestureState()
	return eff
}

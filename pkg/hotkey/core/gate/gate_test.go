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
	_, rejected := g.TakeRejectedHoldDuration()
	assert.False(t, rejected)
}

func TestLeftModGate_HoldOverThresholdCancels(t *testing.T) {
	t0 := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	g := New(250 * time.Millisecond)

	g.OnLeftMod1Down(t0)
	assert.Equal(t, EffectPulseMenuSuppressor, g.OnLeftMod2Down(t0.Add(10*time.Millisecond)))

	// Hold 270ms after both-down -> release must NOT trigger CleanTap and records rejected duration
	g.OnLeftMod1Up(t0.Add(270 * time.Millisecond))
	assert.Equal(t, EffectNone, g.OnLeftMod2Up(t0.Add(280*time.Millisecond)))

	held, rejected := g.TakeRejectedHoldDuration()
	assert.True(t, rejected)
	assert.Equal(t, 270*time.Millisecond, held)
	// Second read is cleared
	_, rejectedAgain := g.TakeRejectedHoldDuration()
	assert.False(t, rejectedAgain)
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

func TestLeftModGate_PostReleaseStage1AndRightModNeverPoisonNextTap(t *testing.T) {
	t0 := time.Date(2026, 12, 23, 15, 30, 0, 0, time.UTC)
	g := New(0) // DefaultMaxTapDuration (950ms)

	// 1. User triggers Ctrl+Alt+RightArrow where WM_HOTKEY arrives right AFTER LeftCtrlUp+LeftAltUp,
	// or triggers Stage 1 using Right Ctrl + Right Alt: NotifyStage1Fired / OnRightModDown while
	// left modifiers are already up MUST NOT poison the next Left Alt + Left Ctrl tap!
	g.OnRightModDown()
	g.NotifyStage1Fired()
	g.OnOtherKeyDown()
	g.OnMouseDown()

	// Deliberate 850ms two-finger Alt+Ctrl press right after moving off the mouse (e.g. clicking Apply Changes) -> succeeds!
	assert.False(t, g.IsAnyHeld())
	assert.Equal(t, EffectNone, g.OnLeftMod2Down(t0))
	assert.True(t, g.IsAnyHeld())
	assert.Equal(t, EffectPulseMenuSuppressor, g.OnLeftMod1Down(t0.Add(120*time.Millisecond)))
	assert.True(t, g.IsAnyHeld())
	assert.Equal(t, EffectNone, g.OnLeftMod1Up(t0.Add(920*time.Millisecond)))
	assert.True(t, g.IsAnyHeld())
	assert.Equal(t, EffectCleanTap, g.OnLeftMod2Up(t0.Add(960*time.Millisecond)))
	assert.False(t, g.IsAnyHeld())

	// 2. Stale stuck modifier self-healing: if a previous LeftCtrl or LeftAlt key-up was lost
	// across a focus/elevation transition > 2.5s ago, a fresh Alt+Ctrl tap self-heals cleanly!
	g.OnLeftMod1Down(t0.Add(1 * time.Second))         // Mod1 key-up lost!
	g.OnLeftMod2Down(t0.Add(1010 * time.Millisecond)) // Mod2 key-up also lost!

	tFresh := t0.Add(5 * time.Second)
	assert.Equal(t, EffectNone, g.OnLeftMod2Down(tFresh))
	assert.Equal(t, EffectPulseMenuSuppressor, g.OnLeftMod1Down(tFresh.Add(20*time.Millisecond)))
	assert.Equal(t, EffectNone, g.OnLeftMod2Up(tFresh.Add(120*time.Millisecond)))
	assert.Equal(t, EffectCleanTap, g.OnLeftMod1Up(tFresh.Add(140*time.Millisecond)))
}

func TestLeftModGate_RapidGlobalNextAndHoverCardInterleaving(t *testing.T) {
	t0 := time.Date(2026, 12, 24, 10, 30, 0, 0, time.UTC)
	g := New(0) // 950ms DefaultMaxTapDuration
	assert.Equal(t, DefaultMaxTapDuration, g.MaxTapDuration())
	assert.False(t, g.NeedsHardwareSync())

	// 1. Missed key-up after Ctrl+Alt+Right heals in 0ms via SyncPhysicalState (no 2.5s lockout!)
	g.OnLeftMod1Down(t0)
	assert.Equal(t, EffectPulseMenuSuppressor, g.OnLeftMod2Down(t0.Add(10*time.Millisecond)))
	g.OnOtherKeyDown()
	g.NotifyStage1Fired()
	// Suppose LeftAlt up arrives, but LeftCtrl up was lost by Windows!
	assert.Equal(t, EffectNone, g.OnLeftMod2Up(t0.Add(60*time.Millisecond)))
	assert.True(t, g.NeedsHardwareSync())

	// Just 80ms later (well under 2.5s!), user taps LeftAlt + LeftCtrl with LeftCtrl physically UP:
	tRetry := t0.Add(140 * time.Millisecond)
	assert.True(t, g.SyncPhysicalState(false, true, tRetry), "hardware sync must immediately clear orphaned Mod1")
	assert.False(t, g.IsAnyHeld())
	assert.Equal(t, EffectNone, g.OnLeftMod2Down(tRetry))
	assert.Equal(t, EffectPulseMenuSuppressor, g.OnLeftMod1Down(tRetry.Add(15*time.Millisecond)))
	assert.Equal(t, EffectNone, g.OnLeftMod2Up(tRetry.Add(70*time.Millisecond)))
	assert.Equal(t, EffectCleanTap, g.OnLeftMod1Up(tRetry.Add(85*time.Millisecond)))

	// 2. Queued fast-tap FIFO batch safety: if all 4 messages [AltDown, CtrlDown, AltUp, CtrlUp]
	// are drained 50ms later when physical keys are ALREADY up, SyncPhysicalState MUST NOT
	// prematurely wipe Mod2 before CtrlDown runs!
	tBatch := t0.Add(1 * time.Second)
	assert.False(t, g.SyncPhysicalState(false, false, tBatch))
	assert.Equal(t, EffectNone, g.OnLeftMod2Down(tBatch))
	assert.False(t, g.SyncPhysicalState(false, false, tBatch.Add(12*time.Millisecond)),
		"unconsumed modifier within maxTap must never be cleared prematurely by async hardware poll")
	assert.Equal(t, EffectPulseMenuSuppressor, g.OnLeftMod1Down(tBatch.Add(12*time.Millisecond)))
	assert.Equal(t, EffectNone, g.OnLeftMod2Up(tBatch.Add(30*time.Millisecond)))
	assert.Equal(t, EffectCleanTap, g.OnLeftMod1Up(tBatch.Add(38*time.Millisecond)))

	// 3. Unconsumed modifier stuck > maxTap (e.g. > 950ms) heals via SyncPhysicalState (partial & full)
	tHold := t0.Add(2 * time.Second)
	g.OnLeftMod1Down(tHold)
	g.OnLeftMod2Down(tHold.Add(10 * time.Millisecond))
	// Mod2 physically up while Mod1 remains physically held past maxTap -> partial reconciliation
	assert.True(t, g.SyncPhysicalState(true, false, tHold.Add(DefaultMaxTapDuration+60*time.Millisecond)))
	assert.True(t, g.IsAnyHeld())
	assert.False(t, g.IsBothHeld())
	// Then Mod1 also physically up -> full reconciliation
	assert.True(t, g.SyncPhysicalState(false, false, tHold.Add(DefaultMaxTapDuration+70*time.Millisecond)))
	assert.False(t, g.IsAnyHeld())

	// 4. Multi-second continuous Ctrl+Alt hold (e.g. 4s of Ctrl+Alt+Right browsing) verified by
	// SyncPhysicalState(true, true, ...) MUST NOT expire mid-hold or re-arm CleanTap on release!
	tLong := t0.Add(5 * time.Second)
	g.OnLeftMod1Down(tLong)
	assert.Equal(t, EffectPulseMenuSuppressor, g.OnLeftMod2Down(tLong.Add(15*time.Millisecond)))
	g.NotifyStage1Fired()
	for step := 1; step <= 7; step++ {
		ts := tLong.Add(time.Duration(step*600) * time.Millisecond) // up to +4.2s (> 2.5s threshold!)
		assert.False(t, g.SyncPhysicalState(true, true, ts))
		assert.Equal(t, EffectNone, g.OnLeftMod1Down(ts), "auto-repeat during verified physical hold must never re-arm")
		assert.True(t, g.IsBothHeld())
	}
	assert.Equal(t, EffectNone, g.OnLeftMod1Up(tLong.Add(4300*time.Millisecond)))
	assert.Equal(t, EffectNone, g.OnLeftMod2Up(tLong.Add(4320*time.Millisecond)))

	// 5. Even WITHOUT SyncPhysicalState, repeated retries < 2.5s apart MUST NOT reset mod1VerifiedAt,
	// so expireStaleModifiers still recovers right after 2.5s!
	tStuck := t0.Add(12 * time.Second)
	g.OnLeftMod1Down(tStuck) // Mod1 stuck down (key-up lost), unconsumed
	g.OnLeftMod1Down(tStuck.Add(700 * time.Millisecond))
	g.OnLeftMod1Down(tStuck.Add(1400 * time.Millisecond))
	g.OnLeftMod1Down(tStuck.Add(2100 * time.Millisecond))
	// Partial stale expiry: Mod2 goes down at +2.1s (fresh) while Mod1 (+0s) expires at +2.6s,
	// followed immediately by fresh Mod1 down -> clean tap succeeds!
	g.OnLeftMod2Down(tStuck.Add(2100 * time.Millisecond))
	assert.Equal(t, EffectPulseMenuSuppressor, g.OnLeftMod1Down(tStuck.Add(2600*time.Millisecond)))
	g.OnLeftMod2Up(tStuck.Add(2680 * time.Millisecond))
	assert.Equal(t, EffectCleanTap, g.OnLeftMod1Up(tStuck.Add(2700*time.Millisecond)))

	// 6. Staggered release after Ctrl+Alt+Right and single-mod Ctrl+C + Alt bump never false-trigger
	tChord := t0.Add(18 * time.Second)
	g.OnLeftMod1Down(tChord)
	g.OnLeftMod2Down(tChord.Add(10 * time.Millisecond))
	g.NotifyStage1Fired()
	assert.Equal(t, EffectNone, g.OnLeftMod2Up(tChord.Add(80*time.Millisecond)))
	assert.Equal(t, EffectNone, g.OnLeftMod1Up(tChord.Add(120*time.Millisecond)))

	tCopy := tChord.Add(1 * time.Second)
	g.OnLeftMod1Down(tCopy)
	g.OnOtherKeyDown() // 'C' pressed while ONLY Ctrl is held
	assert.Equal(t, EffectNone, g.OnLeftMod2Down(tCopy.Add(100*time.Millisecond)))
	assert.Equal(t, EffectNone, g.OnLeftMod2Up(tCopy.Add(160*time.Millisecond)))
	assert.Equal(t, EffectNone, g.OnLeftMod1Up(tCopy.Add(180*time.Millisecond)))
}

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

func TestLeftModGate_RightModOtherKeyOrMouseConsumes(t *testing.T) {
	t0 := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

	cases := []struct {
		name      string
		interrupt func(g *LeftModGate)
	}{
		{"AltGr / RightMod", func(g *LeftModGate) { g.OnRightModDown() }},
		{"3rd key down", func(g *LeftModGate) { g.OnOtherKeyDown() }},
		{"mouse click", func(g *LeftModGate) { g.OnMouseDown() }},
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

func TestLeftModGate_DefaultDurationAndStaleSelfHealing(t *testing.T) {
	t0 := time.Date(2026, 12, 23, 15, 30, 0, 0, time.UTC)
	g := New(0) // DefaultMaxTapDuration (650ms)
	assert.Equal(t, DefaultMaxTapDuration, g.MaxTapDuration())
	assert.False(t, g.NeedsHardwareSync())

	// Post-release stray events while left modifiers are up never poison the next tap
	g.OnRightModDown()
	g.OnOtherKeyDown()
	g.OnMouseDown()

	// Deliberate 420ms two-finger Alt+Ctrl tap (<= 650ms) -> succeeds!
	assert.False(t, g.IsAnyHeld())
	assert.Equal(t, EffectNone, g.OnLeftMod2Down(t0))
	assert.True(t, g.IsAnyHeld())
	assert.Equal(t, EffectPulseMenuSuppressor, g.OnLeftMod1Down(t0.Add(40*time.Millisecond)))
	assert.Equal(t, EffectNone, g.OnLeftMod1Up(t0.Add(440*time.Millisecond)))
	assert.Equal(t, EffectCleanTap, g.OnLeftMod2Up(t0.Add(460*time.Millisecond)))
	assert.False(t, g.IsAnyHeld())

	// Holding Ctrl+Alt for 750ms (> 650ms DefaultMaxTapDuration) is treated as a hold and never pops!
	tSlowHold := t0.Add(1 * time.Second)
	assert.Equal(t, EffectNone, g.OnLeftMod1Down(tSlowHold))
	assert.Equal(t, EffectPulseMenuSuppressor, g.OnLeftMod2Down(tSlowHold.Add(15*time.Millisecond)))
	assert.Equal(t, EffectNone, g.OnLeftMod1Up(tSlowHold.Add(765*time.Millisecond)))
	assert.Equal(t, EffectNone, g.OnLeftMod2Up(tSlowHold.Add(780*time.Millisecond)))

	// Stale stuck modifier self-healing: if key-ups were lost > 2.5s ago, a fresh tap self-heals cleanly!
	g.OnLeftMod1Down(t0.Add(2 * time.Second))
	g.OnLeftMod2Down(t0.Add(2010 * time.Millisecond))

	tFresh := t0.Add(6 * time.Second)
	assert.Equal(t, EffectNone, g.OnLeftMod2Down(tFresh))
	assert.Equal(t, EffectPulseMenuSuppressor, g.OnLeftMod1Down(tFresh.Add(20*time.Millisecond)))
	assert.Equal(t, EffectNone, g.OnLeftMod2Up(tFresh.Add(120*time.Millisecond)))
	assert.Equal(t, EffectCleanTap, g.OnLeftMod1Up(tFresh.Add(140*time.Millisecond)))
}

func TestLeftModGate_DelayedQueueReplayAfterPhysicalRelease_StillFiresCleanTap(t *testing.T) {
	// Simulates heavy image-processing CPU/GC load delaying Win32 GetMessageW / exitsyscall by 350ms:
	// User completed a clean 110ms tap [CtrlDown, AltDown, CtrlUp, AltUp], and by the time the
	// queued WM_INPUT packets are drained, physical keys are ALREADY UP (GetAsyncKeyState == false)!
	// SyncPhysicalState MUST NOT clobber mod1Down during replay (< 2.5s staleModifierThreshold).
	t0 := time.Date(2026, 12, 28, 16, 0, 0, 0, time.UTC)
	g := New(0)

	// Even if a prior key had consumed a gesture < 2.5s ago, delayed replay must preserve FIFO order
	assert.False(t, g.SyncPhysicalState(false, false, t0))
	assert.Equal(t, EffectNone, g.OnLeftMod1Down(t0))

	// 350ms wall-clock delay later, packet 2 (AltDown, stamped t0+15ms or t0+350ms) is processed
	// while live OS hardware state already reports both modifiers UP (false, false):
	assert.False(t, g.SyncPhysicalState(false, false, t0.Add(350*time.Millisecond)),
		"SyncPhysicalState must never wipe a < 2.5s modifier during delayed WM_INPUT queue replay")
	assert.Equal(t, EffectPulseMenuSuppressor, g.OnLeftMod2Down(t0.Add(15*time.Millisecond)))
	assert.Equal(t, EffectNone, g.OnLeftMod1Up(t0.Add(95*time.Millisecond)))
	assert.Equal(t, EffectCleanTap, g.OnLeftMod2Up(t0.Add(110*time.Millisecond)))

	// Whereas a truly stuck modifier (> 2.5s stale) DOES self-heal via SyncPhysicalState (partial & full)
	tStuck := t0.Add(2 * time.Second)
	g.OnLeftMod1Down(tStuck)
	g.OnLeftMod2Down(tStuck.Add(10 * time.Millisecond))
	assert.True(t, g.NeedsHardwareSync())

	// Mod1 physically held (verified), Mod2 physically UP past 2.5s -> partial reconciliation
	assert.True(t, g.SyncPhysicalState(true, false, tStuck.Add(staleModifierThreshold+60*time.Millisecond)))
	assert.True(t, g.IsAnyHeld())
	assert.False(t, g.IsBothHeld())

	// Then Mod1 also goes stale (> 2.5s after its last verification) -> full reconciliation
	assert.True(t, g.SyncPhysicalState(false, false, tStuck.Add(2*staleModifierThreshold+120*time.Millisecond)))
	assert.False(t, g.IsAnyHeld())

	// Multi-second continuous physical hold verified by SyncPhysicalState(true, true, ...) never expires mid-hold
	tLong := t0.Add(10 * time.Second)
	g.OnLeftMod1Down(tLong)
	assert.Equal(t, EffectPulseMenuSuppressor, g.OnLeftMod2Down(tLong.Add(15*time.Millisecond)))
	g.OnOtherKeyDown()
	for step := 1; step <= 7; step++ {
		ts := tLong.Add(time.Duration(step*600) * time.Millisecond) // up to +4.2s (> 2.5s threshold!)
		assert.False(t, g.SyncPhysicalState(true, true, ts))
		assert.Equal(t, EffectNone, g.OnLeftMod1Down(ts))
		assert.True(t, g.IsBothHeld())
	}
	assert.Equal(t, EffectNone, g.OnLeftMod1Up(tLong.Add(4300*time.Millisecond)))
	assert.Equal(t, EffectNone, g.OnLeftMod2Up(tLong.Add(4320*time.Millisecond)))

	// Partial stale expiry via expireStaleModifiers without SyncPhysicalState
	tExp := t0.Add(20 * time.Second)
	g.OnLeftMod1Down(tExp)
	g.OnLeftMod2Down(tExp.Add(2100 * time.Millisecond))
	assert.Equal(t, EffectPulseMenuSuppressor, g.OnLeftMod1Down(tExp.Add(2600*time.Millisecond)))
	g.OnLeftMod2Up(tExp.Add(2680 * time.Millisecond))
	assert.Equal(t, EffectCleanTap, g.OnLeftMod1Up(tExp.Add(2700*time.Millisecond)))
}

func TestLeftModGate_EarlyOrOverlappingOtherKeyNeverFiresHoverCard(t *testing.T) {
	t0 := time.Date(2026, 12, 28, 15, 0, 0, 0, time.UTC)
	g := New(0)

	// 1. Two-handed race: a non-modifier key lands 15ms BEFORE Left Ctrl + Left Alt -> EffectNone!
	g.OnOtherKeyDownAt(t0)
	assert.Equal(t, EffectNone, g.OnLeftMod1Down(t0.Add(12*time.Millisecond)))
	assert.Equal(t, EffectNone, g.OnLeftMod2Down(t0.Add(20*time.Millisecond)))
	g.OnOtherKeyUp()
	assert.Equal(t, EffectNone, g.OnLeftMod1Up(t0.Add(130*time.Millisecond)))
	assert.Equal(t, EffectNone, g.OnLeftMod2Up(t0.Add(135*time.Millisecond)))

	// Same when Left Alt (Mod2) goes down before Left Ctrl (Mod1) right after another key
	tAltFirst := t0.Add(500 * time.Millisecond)
	g.OnOtherKeyDownAt(tAltFirst)
	assert.Equal(t, EffectNone, g.OnLeftMod2Down(tAltFirst.Add(10*time.Millisecond)))
	assert.Equal(t, EffectNone, g.OnLeftMod1Down(tAltFirst.Add(18*time.Millisecond)))
	assert.Equal(t, EffectNone, g.OnLeftMod2Up(tAltFirst.Add(110*time.Millisecond)))
	assert.Equal(t, EffectNone, g.OnLeftMod1Up(tAltFirst.Add(120*time.Millisecond)))

	// 2. Non-modifier key held > 200ms earlier and released WHILE Left Ctrl + Left Alt are down -> EffectNone!
	tHeldOther := t0.Add(2 * time.Second)
	g.OnOtherKeyDownAt(tHeldOther)
	assert.Equal(t, EffectNone, g.OnLeftMod1Down(tHeldOther.Add(400*time.Millisecond)))
	assert.Equal(t, EffectPulseMenuSuppressor, g.OnLeftMod2Down(tHeldOther.Add(415*time.Millisecond)))
	g.OnOtherKeyUp()
	assert.Equal(t, EffectNone, g.OnLeftMod1Up(tHeldOther.Add(500*time.Millisecond)))
	assert.Equal(t, EffectNone, g.OnLeftMod2Up(tHeldOther.Add(510*time.Millisecond)))

	// 3. Normal typing 250ms (> 200ms preTapQuietWindow) before an intentional tap -> succeeds!
	tTyped := t0.Add(4 * time.Second)
	g.OnOtherKeyDownAt(tTyped)
	g.OnOtherKeyUp()
	tCleanTap := tTyped.Add(250 * time.Millisecond)
	assert.Equal(t, EffectNone, g.OnLeftMod1Down(tCleanTap))
	assert.Equal(t, EffectPulseMenuSuppressor, g.OnLeftMod2Down(tCleanTap.Add(15*time.Millisecond)))
	assert.Equal(t, EffectNone, g.OnLeftMod1Up(tCleanTap.Add(110*time.Millisecond)))
	assert.Equal(t, EffectCleanTap, g.OnLeftMod2Up(tCleanTap.Add(125*time.Millisecond)))

	// Zero-time guard on OnOtherKeyDownAt
	g.OnOtherKeyDownAt(time.Time{})
}

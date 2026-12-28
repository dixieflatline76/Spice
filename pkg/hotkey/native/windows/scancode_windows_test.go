//go:build windows

package windows

import (
	"image"
	"image/color"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/core/gate"
	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/core/keymap"
	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/native"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClassifyRawKeyboard(t *testing.T) {
	assert.Equal(t, rawLeftCtrlDown, classifyRawKeyboard(0x1D, 0, 0x11))
	assert.Equal(t, rawLeftCtrlUp, classifyRawKeyboard(0x1D, riKeyBreak, 0x11))
	assert.Equal(t, rawRightModDown, classifyRawKeyboard(0x1D, riKeyE0, 0x11))
	assert.Equal(t, rawIgnored, classifyRawKeyboard(0x1D, riKeyE0|riKeyBreak, 0x11))

	assert.Equal(t, rawLeftAltDown, classifyRawKeyboard(0x38, 0, 0x12))
	assert.Equal(t, rawLeftAltUp, classifyRawKeyboard(0x38, riKeyBreak, 0x12))
	// AltGr emits 0x38 with RI_KEY_E0 -> must be classified as RightMod, NEVER LeftAlt
	assert.Equal(t, rawRightModDown, classifyRawKeyboard(0x38, riKeyE0, 0x12))
	assert.Equal(t, rawIgnored, classifyRawKeyboard(0x38, riKeyE0|riKeyBreak, 0x12))

	// Our own SC_KEYMENU suppressor VK_NONAME (0xE8), Win32 arrow-key fake-shift (0xFF),
	// unmapped (0x00), and Pause/Break (RI_KEY_E1 + 0x1D) must ALL be ignored
	assert.Equal(t, rawIgnored, classifyRawKeyboard(0, 0, vkNoName))
	assert.Equal(t, rawIgnored, classifyRawKeyboard(0, riKeyBreak, vkNoName))
	assert.Equal(t, rawIgnored, classifyRawKeyboard(0x2A, riKeyE0, vkNone))
	assert.Equal(t, rawIgnored, classifyRawKeyboard(0x2A, riKeyE0|riKeyBreak, vkNone))
	assert.Equal(t, rawIgnored, classifyRawKeyboard(0, 0, 0))
	assert.Equal(t, rawIgnored, classifyRawKeyboard(0x1D, riKeyE1, 0x13))

	// Regular key presses and releases distinguish down vs up so overlapping keys poison modifier taps
	assert.Equal(t, rawOtherKeyDown, classifyRawKeyboard(0x10, 0, 'Q'))
	assert.Equal(t, rawOtherKeyUp, classifyRawKeyboard(0x10, riKeyBreak, 'Q'))
}

func TestReconcileGateHardwareState(t *testing.T) {
	t0 := time.Date(2026, 12, 24, 10, 50, 0, 0, time.UTC)
	g := gate.New(0)

	// Nil guards & zero-syscall fast path when no modifiers are tracked
	assert.False(t, reconcileGateHardwareState(nil, rawOtherKeyDown, t0, func(uint16) bool { return false }))
	assert.False(t, reconcileGateHardwareState(g, rawOtherKeyDown, t0, nil))
	calls := 0
	assert.False(t, reconcileGateHardwareState(g, rawOtherKeyDown, t0, func(uint16) bool {
		calls++
		return false
	}))
	assert.Equal(t, 0, calls, "normal typing with no held modifiers must perform zero GetAsyncKeyState calls")

	// Key-up and ignored packets MUST NEVER invoke hardware sync
	g.OnLeftMod2Down(t0)
	g.OnLeftMod1Down(t0.Add(400 * time.Millisecond))
	tRelease := t0.Add(620 * time.Millisecond)
	assert.False(t, reconcileGateHardwareState(g, rawLeftCtrlUp, tRelease, func(uint16) bool {
		calls++
		return false
	}))
	assert.False(t, reconcileGateHardwareState(g, rawLeftAltUp, tRelease, func(uint16) bool {
		calls++
		return false
	}))
	assert.False(t, reconcileGateHardwareState(g, rawOtherKeyUp, tRelease, func(uint16) bool {
		calls++
		return false
	}))
	assert.False(t, reconcileGateHardwareState(g, rawIgnored, tRelease, func(uint16) bool {
		calls++
		return false
	}))
	assert.Equal(t, 0, calls, "key-up packets must never poll GetAsyncKeyState")
	assert.Equal(t, gate.EffectNone, g.OnLeftMod1Up(tRelease))
	assert.Equal(t, gate.EffectCleanTap, g.OnLeftMod2Up(tRelease.Add(5*time.Millisecond)))

	// Simulate orphaned LeftCtrl stuck > 2.5s (lost key-up across UAC/lock-screen) -> heals via hardware check
	tStuck := t0.Add(2 * time.Second)
	g.OnLeftMod1Down(tStuck)
	require.True(t, g.NeedsHardwareSync())

	// Within < 2.5s (e.g. +300ms delayed queue replay), hardware check MUST NOT clear mod1Down
	assert.False(t, reconcileGateHardwareState(g, rawLeftAltDown, tStuck.Add(300*time.Millisecond), func(uint16) bool {
		calls++
		return false
	}))
	assert.True(t, g.IsAnyHeld())

	// Past 2.5s, hardware check DOES reconcile the stuck modifier
	reconciled := reconcileGateHardwareState(g, rawLeftAltDown, tStuck.Add(3*time.Second), func(uint16) bool {
		calls++
		return false
	})
	assert.True(t, reconciled)
	assert.Greater(t, calls, 0)
	assert.False(t, g.IsAnyHeld())

	// Also exercise live isWinVKPhysicallyDown smoke call
	_ = isWinVKPhysicallyDown(vkLControl)
}

func TestHasRegisteredKeyboardSink_AndLiveHostSelfHealing(t *testing.T) {
	assert.False(t, hasRegisteredKeyboardSink(nil, 0))
	assert.False(t, hasRegisteredKeyboardSink(nil, 0x1234))
	assert.False(t, hasRegisteredKeyboardSink([]rawInputDevice{
		{UsUsagePage: 0x01, UsUsage: 0x02, DwFlags: ridevInputsink, HwndTarget: 0x1234},
		{UsUsagePage: 0x01, UsUsage: 0x06, DwFlags: 0, HwndTarget: 0x1234},
		{UsUsagePage: 0x01, UsUsage: 0x06, DwFlags: ridevInputsink, HwndTarget: 0x9999},
	}, 0x1234))
	assert.True(t, hasRegisteredKeyboardSink([]rawInputDevice{
		{UsUsagePage: 0x01, UsUsage: 0x06, DwFlags: ridevInputsink, HwndTarget: 0x1234},
	}, 0x1234))

	h := NewHost()
	require.NoError(t, h.Start(unitNoopSink{}))
	defer func() { _ = h.Stop() }()

	// When kbdSinkOn is false, ensureKeyboardSinkOnThread is a safe no-op
	var noopReassert bool
	require.NoError(t, h.runOnThread(func() {
		noopReassert = h.ensureKeyboardSinkOnThread()
	}))
	assert.False(t, noopReassert)

	// Enable TriggerLeftModsTap -> registers keyboard RIDEV_INPUTSINK on h.msgHwnd and enables fgHook
	require.NoError(t, h.SetStage2Trigger(true, keymap.TriggerLeftModsTap))
	// Re-calling with identical trigger verifies idempotent syncKeyboardSinkOnThread + ensureKeyboardSinkOnThread
	require.NoError(t, h.SetStage2Trigger(true, keymap.TriggerLeftModsTap))

	var sinkPresent, intactReassert, healedReassert bool
	require.NoError(t, h.runOnThread(func() {
		sinkPresent = hasRegisteredKeyboardSink(queryRegisteredRawInputDevices(), h.msgHwnd)
		intactReassert = h.ensureKeyboardSinkOnThread()

		// Simulate an external in-process DLL removing/overwriting the process keyboard sink!
		rm := rawInputDevice{UsUsagePage: 0x01, UsUsage: 0x06, DwFlags: ridevRemove, HwndTarget: 0}
		_, _, _ = procRegisterRawInputDevices.Call(uintptr(unsafe.Pointer(&rm)), 1, unsafe.Sizeof(rm))

		// Foreground event detects missing sink and heals it!
		h.onForegroundEventOnThread(0xBEEF)
		healedReassert = hasRegisteredKeyboardSink(queryRegisteredRawInputDevices(), h.msgHwnd)

		// Exercise hostWndProc WM_INPUT -> DefWindowProcW pass-through with synthetic lParam=0
		_ = hostWndProc(h.msgHwnd, wmInput, 0, 0)
	}))
	assert.True(t, sinkPresent, "SetStage2Trigger(TriggerLeftModsTap) must register RIDEV_INPUTSINK on msgHwnd")
	assert.False(t, intactReassert, "ensureKeyboardSinkOnThread must not re-register when sink is intact")
	assert.True(t, healedReassert, "onForegroundEventOnThread/ensureKeyboardSinkOnThread must self-heal a removed sink")
}

type recordingWinSink struct {
	triggers chan struct{}
	stage2   chan keymap.PhysicalKey
	focusCh  chan struct{}
}

func newRecordingWinSink() *recordingWinSink {
	return &recordingWinSink{
		triggers: make(chan struct{}, 8),
		stage2:   make(chan keymap.PhysicalKey, 8),
		focusCh:  make(chan struct{}, 8),
	}
}

func (s *recordingWinSink) OnStage2Trigger()                 { s.triggers <- struct{}{} }
func (s *recordingWinSink) OnStage2Key(k keymap.PhysicalKey) { s.stage2 <- k }
func (s *recordingWinSink) OnOutsideClick()                  {}
func (s *recordingWinSink) OnAppFocusChanged()               { s.focusCh <- struct{}{} }

func TestHost_ProcessRawKeyboardHotKeyAndWndProcRouting(t *testing.T) {
	_ = queryRegisteredRawInputDevices()

	sink := newRecordingWinSink()
	h := NewHost()
	var menuPulses atomic.Int32
	h.pulseMenuFn = func() { menuPulses.Add(1) }

	require.NoError(t, h.Start(sink))
	defer func() { _ = h.Stop() }()

	require.NoError(t, h.SetStage2Trigger(true, keymap.TriggerCtrlAltBackslash))
	require.NoError(t, h.SetStage2Trigger(true, keymap.TriggerLeftModsTap))

	t0 := time.Date(2026, 12, 28, 16, 0, 0, 0, time.UTC)

	require.NoError(t, h.runOnThread(func() {
		// 1. Ignored synthetic packet & enqueueSinkEvent nil guard
		h.enqueueSinkEvent(nil)
		h.processRawKeyboardOnThread(0, 0, vkNoName, t0, func(uint16) bool { return false })

		// 2. Clean Alt -> Ctrl tap replayed AFTER physical release (isVKDown == false!) still fires OnStage2Trigger!
		h.processRawKeyboardOnThread(0x38, 0, 0x12, t0, func(uint16) bool { return false })
		h.processRawKeyboardOnThread(0x1D, 0, 0x11, t0.Add(40*time.Millisecond), func(uint16) bool { return false })
		h.processRawKeyboardOnThread(0x1D, riKeyBreak, 0x11, t0.Add(120*time.Millisecond), func(uint16) bool { return false })
		h.processRawKeyboardOnThread(0x38, riKeyBreak, 0x12, t0.Add(140*time.Millisecond), func(uint16) bool { return false })

		// 3. Long hold (> 650ms) logs rejected hold duration without firing OnStage2Trigger
		tHold := t0.Add(1 * time.Second)
		h.processRawKeyboardOnThread(0x38, 0, 0x12, tHold, func(uint16) bool { return true })
		h.processRawKeyboardOnThread(0x1D, 0, 0x11, tHold.Add(20*time.Millisecond), func(uint16) bool { return true })
		h.processRawKeyboardOnThread(0x1D, riKeyBreak, 0x11, tHold.Add(900*time.Millisecond), func(uint16) bool { return false })
		h.processRawKeyboardOnThread(0x38, riKeyBreak, 0x12, tHold.Add(920*time.Millisecond), func(uint16) bool { return false })

		// 4. RightMod (AltGr), OtherKeyDown/Up, and stale (> 2.5s) hardware sync reconciliation
		tChord := t0.Add(3 * time.Second)
		h.processRawKeyboardOnThread(0x1D, 0, 0x11, tChord, func(uint16) bool { return true })
		h.processRawKeyboardOnThread(0x38, riKeyE0, 0x12, tChord.Add(5*time.Millisecond), func(uint16) bool { return true })
		h.processRawKeyboardOnThread(0x10, 0, 'Q', tChord.Add(15*time.Millisecond), func(uint16) bool { return true })
		h.processRawKeyboardOnThread(0x10, riKeyBreak, 'Q', tChord.Add(35*time.Millisecond), func(uint16) bool { return true })
		// Leave Mod1 orphaned > 2.5s, then next key-down reconciles via hardware state!
		h.processRawKeyboardOnThread(0x38, 0, 0x12, tChord.Add(3*time.Second), func(uint16) bool { return false })
		h.processRawKeyboardOnThread(0x38, riKeyBreak, 0x12, tChord.Add(3020*time.Millisecond), func(uint16) bool { return false })

		// 5. Foreground event while HUD visible notifies OnAppFocusChanged
		h.hudVisible = true
		_ = hostWinEventProc(h.fgHook, eventSystemForeground, 0xDEAD, 0, 0, 0, 0)
		h.hudVisible = false

		// 6. Exercise hostWndProc branches (wmAppExec, wmInput, wmHotKey for trigger/stage2, default)
		h.stage2Armed[hotkeyIDStage2Base] = keymap.KeyFrame
		_ = hostWndProc(h.msgHwnd, wmAppExec, 0, 0)
		_ = hostWndProc(h.msgHwnd, wmInput, 0, 0)
		_ = hostWndProc(h.msgHwnd, wmHotKey, hotkeyIDStage2Trigger, 0)
		_ = hostWndProc(h.msgHwnd, hotkeyIDStage2Base, 0, 0) // WM_NULL/unknown -> DefWindowProcW
		_ = hostWndProc(h.msgHwnd, wmHotKey, hotkeyIDStage2Base, 0)

		// Nil sink guard on handleHotKeyOnThread
		h.mu.Lock()
		prevSink := h.sink
		h.sink = nil
		h.mu.Unlock()
		h.handleHotKeyOnThread(hotkeyIDStage2Trigger)
		h.mu.Lock()
		h.sink = prevSink
		h.mu.Unlock()

		// Chord rebind branch cleanup without conflicting user hotkeys
		h.triggerChordOn = true
		h.rebindTriggerOnThread()
		h.triggerChordOn = true
	}))

	assert.Equal(t, int32(2), menuPulses.Load())
	// Wait deterministically for FIFO worker callbacks dispatched during on-thread routing
	for i := 0; i < 2; i++ {
		select {
		case <-sink.triggers:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for OnStage2Trigger")
		}
	}
	select {
	case k := <-sink.stage2:
		assert.Equal(t, keymap.KeyFrame, k)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for OnStage2Key")
	}
	select {
	case <-sink.focusCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for OnAppFocusChanged")
	}

	// Open-HUD regression: Stage 2 WM_HOTKEY firing 15ms before Left Ctrl + Left Alt bottom out
	// (30s after opening HUD with stale lastMsgTime=t0, advanced purely via kernel curMsgTimeMs!)
	// must NOT toggle/dismiss HUD!
	tOpen := t0.Add(30 * time.Second)
	require.NoError(t, h.runOnThread(func() {
		h.hudVisible = true
		h.stage2Armed[hotkeyIDStage2Base+23] = keymap.KeyNext
		h.hasMsgClock = true
		h.lastMsgTickMs = 10_000
		h.lastMsgTime = t0      // 30s stale before WM_HOTKEY arrives!
		h.curMsgTimeMs = 40_000 // +30,000ms kernel message timestamp -> advances lastMsgTime to tOpen
		h.handleHotKeyOnThread(hotkeyIDStage2Base + 23)
		h.processRawKeyboardOnThread(0x1D, 0, 0x11, tOpen.Add(12*time.Millisecond), func(uint16) bool { return true })
		h.processRawKeyboardOnThread(0x38, 0, 0x12, tOpen.Add(20*time.Millisecond), func(uint16) bool { return true })
		h.processRawKeyboardOnThread(0x1D, riKeyBreak, 0x11, tOpen.Add(125*time.Millisecond), func(uint16) bool { return false })
		h.processRawKeyboardOnThread(0x38, riKeyBreak, 0x12, tOpen.Add(133*time.Millisecond), func(uint16) bool { return false })
		h.hudVisible = false
	}))
	select {
	case k := <-sink.stage2:
		assert.Equal(t, keymap.KeyNext, k)
	case <-time.After(time.Second):
		t.Fatal("expected Stage 2 KeyNext")
	}
	assert.Empty(t, sink.triggers, "open-HUD Stage 2 key + 15ms late Ctrl+Alt must never fire OnStage2Trigger")
}

func TestRGBAToPremultipliedBGRA(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 2, 1))
	img.SetRGBA(0, 0, color.RGBA{R: 255, G: 152, B: 0, A: 255}) // Warm Amber
	img.SetRGBA(1, 0, color.RGBA{R: 10, G: 20, B: 30, A: 128})

	out := make([]byte, 8)
	rgbaToBGRAInto(img, out)
	assert.Equal(t, []byte{0, 152, 255, 255, 30, 20, 10, 128}, out)

	// prepareLayeredHUD rasterizes off-thread and computes valid bottom-centered bounds
	pillImg, rect := prepareLayeredHUD(native.HUDViewModel{
		Visible:      true,
		DarkTheme:    true,
		SpawnBounds:  image.Rect(0, 0, 1920, 1080),
		IdleFraction: 1.0,
	})
	require.NotNil(t, pillImg)
	assert.Greater(t, int(rect.Right-rect.Left), 100)
	assert.Greater(t, int(rect.Bottom-rect.Top), 30)
}

func TestStage2SpecsAndTriggerChordMapping(t *testing.T) {
	specs := defaultStage2Specs()
	assert.GreaterOrEqual(t, len(specs), 35)

	seenIDs := make(map[int]bool, len(specs))
	for _, s := range specs {
		assert.False(t, seenIDs[s.id], "duplicate Stage 2 hotkey ID %d", s.id)
		seenIDs[s.id] = true
		assert.NotEqual(t, keymap.KeyNone, s.key)
	}

	// Stage 2 fallback trigger chords
	mods, vk, ok := stage2ChordForPreset(keymap.TriggerCtrlAltBackslash)
	assert.True(t, ok)
	assert.Equal(t, uint32(modCtrl|modAlt|modNoRepeat), mods)
	assert.Equal(t, uint32(vkOem5), vk)

	mods2, vk2, ok2 := stage2ChordForPreset(keymap.TriggerCtrlAltSpace)
	assert.True(t, ok2)
	assert.Equal(t, uint32(modCtrl|modAlt|modNoRepeat), mods2)
	assert.Equal(t, uint32(vkSpace), vk2)

	_, _, okTap := stage2ChordForPreset(keymap.TriggerLeftModsTap)
	assert.False(t, okTap)
}

func TestResolveActiveHKL_ForegroundAndFallbacks(t *testing.T) {
	got := resolveActiveHKL(
		func() uintptr { return 0x1234 },
		func(hwnd uintptr) uint32 {
			assert.Equal(t, uintptr(0x1234), hwnd)
			return 77
		},
		func(tid uint32) uintptr {
			if tid == 77 {
				return 0x04070407
			}
			return 0x04090409
		},
	)
	assert.Equal(t, uintptr(0x04070407), got)

	gotFallback := resolveActiveHKL(
		func() uintptr { return 0 },
		func(uintptr) uint32 { return 99 },
		func(tid uint32) uintptr {
			assert.Equal(t, uint32(0), tid)
			return 0x04090409
		},
	)
	assert.Equal(t, uintptr(0x04090409), gotFallback)

	gotZeroLayout := resolveActiveHKL(
		func() uintptr { return 0x5555 },
		func(uintptr) uint32 { return 42 },
		func(tid uint32) uintptr {
			if tid == 42 {
				return 0
			}
			return 0x04150415
		},
	)
	assert.Equal(t, uintptr(0x04150415), gotZeroLayout)

	assert.Equal(t, uintptr(0), resolveActiveHKL(nil, nil, nil))
	liveHKL := activeKeyboardLayout()
	assert.NotZero(t, liveHKL)
	labels := resolveGridLabels(liveHKL)
	for i, l := range labels {
		assert.NotEmpty(t, l, "grid label %d must be non-empty", i)
	}
}

type unitNoopSink struct{}

func (unitNoopSink) OnStage2Trigger()               {}
func (unitNoopSink) OnStage2Key(keymap.PhysicalKey) {}
func (unitNoopSink) OnOutsideClick()                {}
func (unitNoopSink) OnAppFocusChanged()             {}

func TestHost_ConcurrentRunOnThreadAndStopRace_NeverHangs(t *testing.T) {
	for iter := 0; iter < 5; iter++ {
		h := NewHost()
		assert.NotZero(t, h.Capabilities())
		require.NoError(t, h.Start(unitNoopSink{}))
		require.NoError(t, h.Start(unitNoopSink{})) // idempotent re-Start

		_, _, labels := h.CursorAndGridLabels()
		assert.NotEmpty(t, labels[0])

		var wg sync.WaitGroup
		for g := 0; g < 8; g++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for k := 0; k < 25; k++ {
					_ = h.UpdateHUD(native.HUDViewModel{DarkTheme: true})
					_ = h.DisarmStage2AndHideHUD()
					_ = h.SetStage2Trigger(false, keymap.TriggerLeftModsTap)
				}
			}()
		}
		require.NoError(t, h.Stop())
		wg.Wait()
		require.NoError(t, h.Stop()) // idempotent second Stop
	}
}

func TestAdvanceMsgClock_MonotonicAndWrapAround(t *testing.T) {
	base := time.Date(2026, 12, 23, 19, 0, 0, 0, time.UTC)
	fb := func() time.Time { return base }

	tZero, msZero, hasZero := advanceMsgClock(false, 0, time.Time{}, 0, fb)
	assert.Equal(t, base, tZero)
	assert.Equal(t, uint32(0), msZero)
	assert.False(t, hasZero)

	tZeroNil, _, _ := advanceMsgClock(false, 0, base, 0, nil)
	assert.Equal(t, base, tZeroNil)

	tInitNil, _, hasInitNil := advanceMsgClock(false, 0, time.Time{}, 1000, nil)
	assert.True(t, hasInitNil)
	assert.False(t, tInitNil.IsZero())

	t1, ms1, has1 := advanceMsgClock(false, 0, time.Time{}, 0xFFFFFFF0, fb)
	assert.Equal(t, base, t1)
	assert.Equal(t, uint32(0xFFFFFFF0), ms1)
	assert.True(t, has1)

	t2, ms2, has2 := advanceMsgClock(has1, ms1, t1, 0x00000020, fb)
	assert.Equal(t, base.Add(48*time.Millisecond), t2)
	assert.Equal(t, uint32(0x00000020), ms2)
	assert.True(t, has2)

	t3, ms3, has3 := advanceMsgClock(has2, ms2, t2, 0x00000010, fb)
	assert.Equal(t, t2, t3)
	assert.Equal(t, uint32(0x00000010), ms3)
	assert.True(t, has3)
}

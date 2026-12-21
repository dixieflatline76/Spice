//go:build windows

package windows

import (
	"image"
	"image/color"
	"sync"
	"testing"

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

	// Our own SC_KEYMENU suppressor VK_NONAME (0xE8) must be ignored
	assert.Equal(t, rawIgnored, classifyRawKeyboard(0, 0, vkNoName))
	assert.Equal(t, rawIgnored, classifyRawKeyboard(0, riKeyBreak, vkNoName))

	// Regular key presses collapse to OtherKeyDown (zero key data retained)
	assert.Equal(t, rawOtherKeyDown, classifyRawKeyboard(0x10, 0, 'Q'))
	assert.Equal(t, rawIgnored, classifyRawKeyboard(0x10, riKeyBreak, 'Q'))
}

func TestPartitionStage1ByAltGr(t *testing.T) {
	bindings := []native.Stage1Binding{
		{Action: keymap.ActionNext, Key: keymap.KeyNext, WinVK: 0x27},
		{Action: keymap.ActionFocusMode, Key: keymap.KeyBossMode, Letter: 'Z', WinVK: 'Z'},
		{Action: keymap.ActionPreferences, Key: keymap.KeyPreferences, Letter: 'O', WinVK: 'O'},
		{Action: keymap.ActionFrame, Key: keymap.KeyFrame, Letter: 'M', WinVK: 'M'},
		{Action: keymap.ActionPause, Key: keymap.KeyPause, Letter: 'P', WinVK: 'P'},
	}

	// Simulate Polish Programmer's layout: AltGr+Z (ż) and AltGr+O (ó) collide
	polishProbe := func(vk uint16) bool {
		return vk == 'Z' || vk == 'O'
	}
	staticSet, dynamicSet := partitionStage1ByAltGr(bindings, polishProbe)
	require.Len(t, staticSet, 3)
	require.Len(t, dynamicSet, 2)
	assert.Equal(t, keymap.ActionNext, staticSet[0].Action)
	assert.Equal(t, keymap.ActionFrame, staticSet[1].Action)
	assert.Equal(t, keymap.ActionPause, staticSet[2].Action)
	assert.Equal(t, keymap.ActionFocusMode, dynamicSet[0].Action)
	assert.Equal(t, keymap.ActionPreferences, dynamicSet[1].Action)

	// Nil probe leaves all bindings static
	allStatic, noneDyn := partitionStage1ByAltGr(bindings, nil)
	assert.Len(t, allStatic, len(bindings))
	assert.Empty(t, noneDyn)
}

func TestRGBAToPremultipliedBGRA(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 2, 1))
	img.SetRGBA(0, 0, color.RGBA{R: 255, G: 152, B: 0, A: 255}) // Warm Amber
	img.SetRGBA(1, 0, color.RGBA{R: 10, G: 20, B: 30, A: 128})

	out := make([]byte, 8)
	rgbaToBGRAInto(img, out)
	assert.Equal(t, []byte{0, 152, 255, 255, 30, 20, 10, 128}, out)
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
	// 1. Foreground window has valid thread ID and layout -> returns foreground layout (e.g. German 0x0407)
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

	// 2. No foreground window (fg == 0) -> falls back to current thread (tid 0)
	gotFallback := resolveActiveHKL(
		func() uintptr { return 0 },
		func(uintptr) uint32 { return 99 },
		func(tid uint32) uintptr {
			assert.Equal(t, uint32(0), tid)
			return 0x04090409
		},
	)
	assert.Equal(t, uintptr(0x04090409), gotFallback)

	// 3. Foreground thread layout returns 0 -> falls back to tid 0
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

	// 4. Nil getLayout safe guard & live Win32 activeKeyboardLayout smoke check
	assert.Equal(t, uintptr(0), resolveActiveHKL(nil, nil, nil))
	liveHKL := activeKeyboardLayout()
	assert.NotZero(t, liveHKL)
	labels := resolveGridLabels(liveHKL)
	for i, l := range labels {
		assert.NotEmpty(t, l, "grid label %d must be non-empty", i)
	}
	_ = probeAltGrVK(liveHKL, 0x27)
}

type unitNoopSink struct{}

func (unitNoopSink) OnStage1Action(keymap.ActionID) {}
func (unitNoopSink) OnStage2Trigger()               {}
func (unitNoopSink) OnStage2Key(keymap.PhysicalKey) {}
func (unitNoopSink) OnOutsideClick()                {}
func (unitNoopSink) OnAppFocusChanged()             {}

func TestHost_ConcurrentRunOnThreadAndStopRace_NeverHangs(t *testing.T) {
	// Starts hidden message-only window WITHOUT registering any global hotkeys or showing any window,
	// then hammers runOnThread / UpdateHUD / DisarmStage2AndHideHUD concurrently while Stop() tears down.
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
					_, _ = h.SetStage1Bindings(nil)
					_ = h.SetStage2Trigger(false, keymap.TriggerLeftModsTap)
				}
			}()
		}
		require.NoError(t, h.Stop())
		wg.Wait()
		require.NoError(t, h.Stop()) // idempotent second Stop
	}
}

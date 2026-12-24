//go:build windows

package windows

import (
	"image"
	"time"
	"unsafe"

	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/core/gate"
	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/core/keymap"
	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/native"
)

const (
	riKeyBreak = 0x0001
	riKeyE0    = 0x0002
	riKeyE1    = 0x0004

	modAlt      = 0x0001
	modCtrl     = 0x0002
	modShift    = 0x0004
	modNoRepeat = 0x4000

	vkSpace    = 0x20
	vkLControl = 0xA2
	vkLMenu    = 0xA4
	vkOem5     = 0xDC // '\' on US ANSI
	vkNoName   = 0xE8
	vkNone     = 0xFF // Win32 RAWKEYBOARD synthetic fake-shift / unmapped prefix packet

	hotkeyIDStage2Trigger = 900
	hotkeyIDStage1Base    = 1000
	hotkeyIDStage1DynBase = 1100
	hotkeyIDStage2Base    = 2000
)

// Exact 64-bit Windows (amd64/arm64) ABI structs with compile-time size assertions.
type rawInputHeader struct {
	DwType  uint32
	DwSize  uint32
	HDevice uintptr
	WParam  uintptr
}

type rawKeyboard struct {
	MakeCode         uint16
	Flags            uint16
	Reserved         uint16
	VKey             uint16
	Message          uint32
	ExtraInformation uint32
}

type rawMouse struct {
	UsFlags            uint16
	_                  uint16
	UsButtonFlags      uint16
	UsButtonData       uint16
	UlRawButtons       uint32
	LLastX             int32
	LLastY             int32
	UlExtraInformation uint32
}

type rawInputDevice struct {
	UsUsagePage uint16
	UsUsage     uint16
	DwFlags     uint32
	HwndTarget  uintptr
}

type winKeybdInput struct {
	WVk         uint16
	WScan       uint16
	DwFlags     uint32
	Time        uint32
	DwExtraInfo uintptr
	pad         [8]byte // Pads union to sizeof(MOUSEINPUT) == 32 bytes on 64-bit Windows
}

type winINPUT struct {
	Type uint32
	_    uint32 // 8-byte union alignment padding on 64-bit Windows
	Ki   winKeybdInput
}

var (
	_ [24]byte = [unsafe.Sizeof(rawInputHeader{})]byte{}
	_ [40]byte = [unsafe.Sizeof(winINPUT{})]byte{}
)

type rawKeyKind uint8

const (
	rawIgnored rawKeyKind = iota
	rawLeftCtrlDown
	rawLeftCtrlUp
	rawLeftAltDown
	rawLeftAltUp
	rawRightModDown
	rawOtherKeyDown
)

// classifyRawKeyboard inspects RAWKEYBOARD strictly in memory without retaining or logging scan codes.
// AltGr sends 0x38 with RI_KEY_E0 set and is classified as rawRightModDown so it never arms the gate.
// Synthetic non-key packets (VK_NONAME 0xE8 suppressor, 0xFF enhanced-arrow fake-shift, 0x00 unmapped,
// and RI_KEY_E1 Pause/Break 0x1D sequences) are ignored so arrow releases never poison modifier taps.
func classifyRawKeyboard(makeCode, flags, vKey uint16) rawKeyKind {
	if vKey == 0 || vKey == vkNoName || vKey == vkNone {
		return rawIgnored
	}
	isBreak := (flags & riKeyBreak) != 0
	isE0 := (flags & riKeyE0) != 0
	isE1 := (flags & riKeyE1) != 0

	switch {
	case makeCode == 0x1D && !isE0 && !isE1:
		if isBreak {
			return rawLeftCtrlUp
		}
		return rawLeftCtrlDown
	case makeCode == 0x38 && !isE0 && !isE1:
		if isBreak {
			return rawLeftAltUp
		}
		return rawLeftAltDown
	case (makeCode == 0x1D || makeCode == 0x38) && isE0 && !isE1:
		if !isBreak {
			return rawRightModDown
		}
		return rawIgnored
	case isE1:
		return rawIgnored
	default:
		if !isBreak {
			return rawOtherKeyDown
		}
		return rawIgnored
	}
}

// reconcileGateHardwareState verifies tracked held modifiers against Win32 physical key state
// strictly on key-down events when the gate currently tracks held modifier state (zero syscalls
// during normal typing, and never races simultaneous two-finger key-up delivery).
func reconcileGateHardwareState(g *gate.LeftModGate, kind rawKeyKind, now time.Time, isVKDown func(vk uint16) bool) bool {
	if g == nil || isVKDown == nil || !g.NeedsHardwareSync() {
		return false
	}
	switch kind {
	case rawIgnored, rawLeftCtrlUp, rawLeftAltUp:
		return false
	}
	lCtrl := isVKDown(vkLControl)
	lAlt := isVKDown(vkLMenu)
	return g.SyncPhysicalState(lCtrl, lAlt, now)
}

// hasRegisteredKeyboardSink reports whether devs contains an active RIDEV_INPUTSINK
// keyboard registration (UsagePage 0x01, Usage 0x06) targeting expectedTarget.
func hasRegisteredKeyboardSink(devs []rawInputDevice, expectedTarget uintptr) bool {
	if expectedTarget == 0 {
		return false
	}
	for _, d := range devs {
		if d.UsUsagePage == 0x01 && d.UsUsage == 0x06 &&
			(d.DwFlags&ridevInputsink) != 0 && d.HwndTarget == expectedTarget {
			return true
		}
	}
	return false
}

// partitionStage1ByAltGr separates Stage 1 bindings into:
//   - staticSet: safe to register permanently with MOD_CONTROL|MOD_ALT (0ms response, works over elevated windows)
//   - dynamicLeftOnlySet: letter bindings that produce an AltGr character on the active layout (e.g. Polish ż/ó,
//     German µ, Hungarian [/]); armed dynamically ONLY while physical Left Ctrl + Left Alt are held so AltGr works normally.
func partitionStage1ByAltGr(bindings []native.Stage1Binding, probeFn func(vk uint16) bool) (staticSet, dynamicLeftOnlySet []native.Stage1Binding) {
	for _, b := range bindings {
		if b.Letter != 0 && probeFn != nil && probeFn(b.WinVK) {
			dynamicLeftOnlySet = append(dynamicLeftOnlySet, b)
		} else {
			staticSet = append(staticSet, b)
		}
	}
	return staticSet, dynamicLeftOnlySet
}

// rgbaToBGRAInto converts Go's alpha-premultiplied image.RGBA pixels into Win32 BGRA DIB order.
func rgbaToBGRAInto(src *image.RGBA, dst []byte) {
	pix := src.Pix
	n := min(len(pix), len(dst))
	for i := 0; i+3 < n; i += 4 {
		dst[i+0] = pix[i+2] // B
		dst[i+1] = pix[i+1] // G
		dst[i+2] = pix[i+0] // R
		dst[i+3] = pix[i+3] // A
	}
}

type stage2Spec struct {
	id       int
	key      keymap.PhysicalKey
	scanCode uint32 // non-zero -> resolve via MapVirtualKeyExW(MAPVK_VSC_TO_VK_EX)
	vk       uint32 // fixed VK when scanCode == 0
	mods     uint32
}

var gridScanCodes = [9]uint32{0x10, 0x11, 0x12, 0x1E, 0x1F, 0x20, 0x2C, 0x2D, 0x2E}

func defaultStage2Specs() []stage2Spec {
	return []stage2Spec{
		// Positional 3x3 crop grid (Q W E / A S D / Z X C by physical hardware scan code)
		{id: hotkeyIDStage2Base + 0, key: keymap.KeyGridTL, scanCode: 0x10},
		{id: hotkeyIDStage2Base + 1, key: keymap.KeyGridTC, scanCode: 0x11},
		{id: hotkeyIDStage2Base + 2, key: keymap.KeyGridTR, scanCode: 0x12},
		{id: hotkeyIDStage2Base + 3, key: keymap.KeyGridML, scanCode: 0x1E},
		{id: hotkeyIDStage2Base + 4, key: keymap.KeyGridMC, scanCode: 0x1F},
		{id: hotkeyIDStage2Base + 5, key: keymap.KeyGridMR, scanCode: 0x20},
		{id: hotkeyIDStage2Base + 6, key: keymap.KeyGridBL, scanCode: 0x2C},
		{id: hotkeyIDStage2Base + 7, key: keymap.KeyGridBC, scanCode: 0x2D},
		{id: hotkeyIDStage2Base + 8, key: keymap.KeyGridBR, scanCode: 0x2E},

		// Positional single-letter actions
		{id: hotkeyIDStage2Base + 9, key: keymap.KeyAutoCrop, scanCode: 0x22},     // G
		{id: hotkeyIDStage2Base + 10, key: keymap.KeyFrame, scanCode: 0x21},       // F
		{id: hotkeyIDStage2Base + 11, key: keymap.KeyFrame, scanCode: 0x32},       // M (also toggles frame)
		{id: hotkeyIDStage2Base + 12, key: keymap.KeyPause, scanCode: 0x19},       // P
		{id: hotkeyIDStage2Base + 13, key: keymap.KeyShuffle, scanCode: 0x13},     // R
		{id: hotkeyIDStage2Base + 14, key: keymap.KeySync, scanCode: 0x15},        // Y
		{id: hotkeyIDStage2Base + 15, key: keymap.KeyInfo, scanCode: 0x17},        // I
		{id: hotkeyIDStage2Base + 16, key: keymap.KeyPreferences, scanCode: 0x18}, // O
		{id: hotkeyIDStage2Base + 17, key: keymap.KeyBossMode, scanCode: 0x23},    // H
		{id: hotkeyIDStage2Base + 18, key: keymap.KeyPrev, scanCode: 0x2F},        // V
		{id: hotkeyIDStage2Base + 19, key: keymap.KeyNext, scanCode: 0x30},        // B

		// Navigation, targeting & dismiss fixed VKs
		{id: hotkeyIDStage2Base + 20, key: keymap.KeyTab, vk: 0x09},
		{id: hotkeyIDStage2Base + 21, key: keymap.KeyShiftTab, vk: 0x09, mods: modShift},
		{id: hotkeyIDStage2Base + 22, key: keymap.KeyPrev, vk: 0x25},
		{id: hotkeyIDStage2Base + 23, key: keymap.KeyNext, vk: 0x27},
		{id: hotkeyIDStage2Base + 24, key: keymap.KeyFav, vk: 0x26},
		{id: hotkeyIDStage2Base + 25, key: keymap.KeyBlock, vk: 0x28},
		{id: hotkeyIDStage2Base + 26, key: keymap.KeyCommitClose, vk: 0x20}, // Space
		{id: hotkeyIDStage2Base + 27, key: keymap.KeyCommitClose, vk: 0x0D}, // Return
		{id: hotkeyIDStage2Base + 28, key: keymap.KeyCommitClose, vk: 0x1B}, // Esc

		// Digits 0..9 (top row)
		{id: hotkeyIDStage2Base + 30, key: keymap.KeyDigit0, vk: 0x30},
		{id: hotkeyIDStage2Base + 31, key: keymap.KeyDigit1, vk: 0x31},
		{id: hotkeyIDStage2Base + 32, key: keymap.KeyDigit2, vk: 0x32},
		{id: hotkeyIDStage2Base + 33, key: keymap.KeyDigit3, vk: 0x33},
		{id: hotkeyIDStage2Base + 34, key: keymap.KeyDigit4, vk: 0x34},
		{id: hotkeyIDStage2Base + 35, key: keymap.KeyDigit5, vk: 0x35},
		{id: hotkeyIDStage2Base + 36, key: keymap.KeyDigit6, vk: 0x36},
		{id: hotkeyIDStage2Base + 37, key: keymap.KeyDigit7, vk: 0x37},
		{id: hotkeyIDStage2Base + 38, key: keymap.KeyDigit8, vk: 0x38},
		{id: hotkeyIDStage2Base + 39, key: keymap.KeyDigit9, vk: 0x39},

		// Digits 0..9 (numpad)
		{id: hotkeyIDStage2Base + 40, key: keymap.KeyDigit0, vk: 0x60},
		{id: hotkeyIDStage2Base + 41, key: keymap.KeyDigit1, vk: 0x61},
		{id: hotkeyIDStage2Base + 42, key: keymap.KeyDigit2, vk: 0x62},
		{id: hotkeyIDStage2Base + 43, key: keymap.KeyDigit3, vk: 0x63},
		{id: hotkeyIDStage2Base + 44, key: keymap.KeyDigit4, vk: 0x64},
		{id: hotkeyIDStage2Base + 45, key: keymap.KeyDigit5, vk: 0x65},
		{id: hotkeyIDStage2Base + 46, key: keymap.KeyDigit6, vk: 0x66},
		{id: hotkeyIDStage2Base + 47, key: keymap.KeyDigit7, vk: 0x67},
		{id: hotkeyIDStage2Base + 48, key: keymap.KeyDigit8, vk: 0x68},
		{id: hotkeyIDStage2Base + 49, key: keymap.KeyDigit9, vk: 0x69},
	}
}

func stage2ChordForPreset(preset keymap.Stage2TriggerID) (mods, vk uint32, isChord bool) {
	switch preset {
	case keymap.TriggerCtrlAltBackslash:
		return modCtrl | modAlt | modNoRepeat, vkOem5, true
	case keymap.TriggerCtrlAltSpace:
		return modCtrl | modAlt | modNoRepeat, vkSpace, true
	default:
		return 0, 0, false
	}
}

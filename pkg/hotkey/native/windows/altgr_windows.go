//go:build windows

package windows

import (
	"syscall"
	"time"
	"unsafe"

	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/core/keymap"
)

const (
	mapvkVkToVsc   = 0
	mapvkVscToVkEx = 3
)

// resolveActiveHKL queries the keyboard layout of the focused foreground window's thread
// (where Win+Space per-window language switches live), falling back to thread 0 if unavailable.
func resolveActiveHKL(
	getFG func() uintptr,
	getTID func(hwnd uintptr) uint32,
	getLayout func(tid uint32) uintptr,
) uintptr {
	if getLayout == nil {
		return 0
	}
	if getFG != nil && getTID != nil {
		if fg := getFG(); fg != 0 {
			if tid := getTID(fg); tid != 0 {
				if hkl := getLayout(tid); hkl != 0 {
					return hkl
				}
			}
		}
	}
	return getLayout(0)
}

func activeKeyboardLayout() uintptr {
	return resolveActiveHKL(
		func() uintptr {
			fg, _, _ := procGetForegroundWindow.Call()
			return fg
		},
		func(hwnd uintptr) uint32 {
			tid, _, _ := procGetWindowThreadProcessId.Call(hwnd, 0)
			return uint32(tid) //nolint:gosec // G115: Win32 DWORD thread ID
		},
		func(tid uint32) uintptr {
			hkl, _, _ := procGetKeyboardLayout.Call(uintptr(tid))
			return hkl
		},
	)
}

// probeAltGrVK returns true if Ctrl+Alt+vk produces a printable character or dead key
// on keyboard layout hkl (e.g. Polish AltGr+Z = ż, German AltGr+M = µ, Hungarian AltGr+F = [).
func probeAltGrVK(hkl uintptr, vk uint16) bool {
	var keyState [256]byte
	keyState[0x11] = 0x80 // VK_CONTROL
	keyState[0x12] = 0x80 // VK_MENU
	scan, _, _ := procMapVirtualKeyExW.Call(uintptr(vk), mapvkVkToVsc, hkl)
	var buf [8]uint16
	r, _, _ := procToUnicodeEx.Call(
		uintptr(vk),
		scan,
		uintptr(unsafe.Pointer(&keyState[0])), //nolint:gosec // G103: Win32 syscall ABI
		uintptr(unsafe.Pointer(&buf[0])),      //nolint:gosec // G103: Win32 syscall ABI
		uintptr(len(buf)),
		0x4, // bit 2: do not alter keyboard state on Windows 10 1607+
		hkl,
	)
	ret := int32(r) //nolint:gosec // G115: ToUnicodeEx returns signed int
	if ret < 0 {
		// Dead key: flush dead-key buffer with empty key state
		var empty [256]byte
		_, _, _ = procToUnicodeEx.Call(
			vkSpace,
			0x39,
			uintptr(unsafe.Pointer(&empty[0])), //nolint:gosec // G103: Win32 syscall ABI
			uintptr(unsafe.Pointer(&buf[0])),   //nolint:gosec // G103: Win32 syscall ABI
			uintptr(len(buf)),
			0,
			hkl,
		)
		return true
	}
	return ret > 0
}

// resolveGridLabels translates the 9 physical 3x3 scan codes into sanitized uppercase Latin glyphs
// for the active keyboard layout (falling back cleanly to US QWERTY on non-Latin/CJK layouts).
func resolveGridLabels(hkl uintptr) [9]string {
	var raw [9]string
	var emptyState [256]byte
	var buf [8]uint16
	for i, sc := range gridScanCodes {
		vk, _, _ := procMapVirtualKeyExW.Call(uintptr(sc), mapvkVscToVkEx, hkl)
		if vk == 0 {
			continue
		}
		r, _, _ := procToUnicodeEx.Call(
			vk,
			uintptr(sc),
			uintptr(unsafe.Pointer(&emptyState[0])), //nolint:gosec // G103: Win32 syscall ABI
			uintptr(unsafe.Pointer(&buf[0])),        //nolint:gosec // G103: Win32 syscall ABI
			uintptr(len(buf)),
			0x4,
			hkl,
		)
		ret := int32(r) //nolint:gosec // G115: ToUnicodeEx returns signed int
		if ret > 0 {
			raw[i] = syscall.UTF16ToString(buf[:ret])
		}
	}
	return keymap.SanitizeGridLabels(raw)
}

// advanceMsgClock converts Win32 MSG.time (32-bit kernel interrupt milliseconds since boot)
// into a monotonic time.Time immune to Go userspace GC/scheduler delays under heavy CPU load.
func advanceMsgClock(hasPrev bool, prevMs uint32, prevAt time.Time, msgMs uint32, fallbackNow func() time.Time) (time.Time, uint32, bool) {
	if msgMs == 0 {
		if fallbackNow != nil {
			return fallbackNow(), prevMs, hasPrev
		}
		return prevAt, prevMs, hasPrev
	}
	if !hasPrev {
		start := time.Unix(1_700_000_000, 0)
		if fallbackNow != nil {
			start = fallbackNow()
		}
		return start, msgMs, true
	}
	deltaMs := int32(msgMs - prevMs) //nolint:gosec // G115: 32-bit modular tick difference across 49.7-day wrap
	if deltaMs < 0 {
		deltaMs = 0
	}
	next := prevAt.Add(time.Duration(deltaMs) * time.Millisecond)
	return next, msgMs, true
}

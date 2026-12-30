package chillihost

import (
	"image"
	"math"
	"unicode"
)

// KeyOp identifies a logical keyboard editing or navigation command decoded from
// native Win32 virtual-key codes or macOS AppKit keyCodes.
type KeyOp uint8

const (
	KeyOpNone KeyOp = iota
	KeyOpText
	KeyOpBackspace
	KeyOpBackspaceWord
	KeyOpDeleteForward
	KeyOpLeft
	KeyOpRight
	KeyOpHome
	KeyOpEnd
	KeyOpSelectAll
	KeyOpCopy
	KeyOpCut
	KeyOpPaste
	KeyOpTab
	KeyOpShiftTab
	KeyOpArrowUp
	KeyOpArrowDown
	KeyOpSubmit
	KeyOpShiftSubmit
	KeyOpEscape
)

// DecodedKey holds the pure-Go result of translating one native key-down event.
type DecodedKey struct {
	Op   KeyOp
	Text string
}

// ComputeOverlayRect positions the Concept A Spotlight card horizontally centered on
// workArea and anchored 24% down from the top edge so unfolding the Answer Drawer grows
// smoothly downward without shifting the typing bar vertically.
func ComputeOverlayRect(workArea image.Rectangle, pixW, pixH int, scale float64) image.Rectangle {
	if scale < 1.0 {
		scale = 1.0
	}
	if workArea.Empty() {
		workArea = image.Rect(0, 0, max(pixW, 1280), max(pixH, 800))
	}
	x := workArea.Min.X + (workArea.Dx()-pixW)/2
	topAnchor := workArea.Min.Y + int(math.Round(float64(workArea.Dy())*0.24))
	y := max(workArea.Min.Y+int(math.Round(8*scale)), topAnchor)
	if y+pixH > workArea.Max.Y {
		y = max(workArea.Min.Y, workArea.Max.Y-pixH)
	}
	return image.Rect(x, y, x+pixW, y+pixH)
}

// UnpackSignedLParamXY decodes signed 16-bit Win32 GET_X_LPARAM / GET_Y_LPARAM mouse coordinates
// using pure two's-complement arithmetic without narrowing uint16->int16 casts.
func UnpackSignedLParamXY(lParam uintptr) (int, int) {
	ux := int(lParam & 0xFFFF)
	if ux >= 0x8000 {
		ux -= 0x10000
	}
	uy := int((lParam >> 16) & 0xFFFF)
	if uy >= 0x8000 {
		uy -= 0x10000
	}
	return ux, uy
}

// PremulRGBAToBGRA swizzles tightly-packed premultiplied RGBA bytes into Win32 top-down
// DIB premultiplied BGRA order.
func PremulRGBAToBGRA(src, dst []byte) {
	n := min(len(src), len(dst))
	n -= n % 4
	for i := 0; i < n; i += 4 {
		dst[i+0] = src[i+2] // B
		dst[i+1] = src[i+1] // G
		dst[i+2] = src[i+0] // R
		dst[i+3] = src[i+3] // A
	}
}

// TranslateWinKeyDown maps a Win32 WM_KEYDOWN virtual-key code and modifier state onto KeyOp.
// Note: European AltGr sends Ctrl+Alt simultaneously on Windows; when alt==true, Ctrl+letter
// shortcuts are NOT intercepted so ToUnicode / WM_CHAR delivers the typed AltGr character!
func TranslateWinKeyDown(vk uint32, ctrl, alt, shift bool) KeyOp {
	switch vk {
	case 0x1B: // VK_ESCAPE
		return KeyOpEscape
	case 0x0D: // VK_RETURN
		if shift {
			return KeyOpShiftSubmit
		}
		return KeyOpSubmit
	case 0x09: // VK_TAB
		if shift {
			return KeyOpShiftTab
		}
		return KeyOpTab
	case 0x08: // VK_BACK
		if ctrl && !alt {
			return KeyOpBackspaceWord
		}
		return KeyOpBackspace
	case 0x2E: // VK_DELETE
		return KeyOpDeleteForward
	case 0x25: // VK_LEFT
		if ctrl && !alt {
			return KeyOpHome
		}
		return KeyOpLeft
	case 0x27: // VK_RIGHT
		if ctrl && !alt {
			return KeyOpEnd
		}
		return KeyOpRight
	case 0x24: // VK_HOME
		return KeyOpHome
	case 0x23: // VK_END
		return KeyOpEnd
	case 0x26: // VK_UP
		return KeyOpArrowUp
	case 0x28: // VK_DOWN
		return KeyOpArrowDown
	}

	if ctrl && !alt {
		switch vk {
		case 'A':
			return KeyOpSelectAll
		case 'C':
			return KeyOpCopy
		case 'X':
			return KeyOpCut
		case 'V':
			return KeyOpPaste
		}
	}
	return KeyOpNone
}

// FilterPrintableText strips control characters (such as \r, \n, \b, \x1b, \x7f) from
// WM_CHAR / NSEvent character strings so only printable text enters the input buffer.
func FilterPrintableText(s string) string {
	var out []rune
	for _, r := range s {
		if r >= 0x20 && r != 0x7f && !unicode.IsControl(r) {
			out = append(out, r)
		}
	}
	return string(out)
}

// TranslateDarwinKeyDown maps macOS AppKit NSEvent keyCode, modifier flags, and characters
// onto a pure-Go DecodedKey.
func TranslateDarwinKeyDown(keyCode uint16, chars string, cmd, opt, ctrl, shift bool) DecodedKey {
	switch keyCode {
	case 53: // Escape
		return DecodedKey{Op: KeyOpEscape}
	case 36, 76: // Return / Keypad Enter
		if shift {
			return DecodedKey{Op: KeyOpShiftSubmit}
		}
		return DecodedKey{Op: KeyOpSubmit}
	case 48: // Tab
		if shift {
			return DecodedKey{Op: KeyOpShiftTab}
		}
		return DecodedKey{Op: KeyOpTab}
	case 51: // Backspace / Delete
		if opt || cmd {
			return DecodedKey{Op: KeyOpBackspaceWord}
		}
		return DecodedKey{Op: KeyOpBackspace}
	case 117: // Forward Delete
		return DecodedKey{Op: KeyOpDeleteForward}
	case 123: // Left Arrow
		if cmd {
			return DecodedKey{Op: KeyOpHome}
		}
		return DecodedKey{Op: KeyOpLeft}
	case 124: // Right Arrow
		if cmd {
			return DecodedKey{Op: KeyOpEnd}
		}
		return DecodedKey{Op: KeyOpRight}
	case 115: // Home
		return DecodedKey{Op: KeyOpHome}
	case 119: // End
		return DecodedKey{Op: KeyOpEnd}
	case 126: // Up Arrow
		return DecodedKey{Op: KeyOpArrowUp}
	case 125: // Down Arrow
		return DecodedKey{Op: KeyOpArrowDown}
	}

	if cmd && !ctrl {
		switch keyCode {
		case 0: // Cmd+A
			return DecodedKey{Op: KeyOpSelectAll}
		case 8: // Cmd+C
			return DecodedKey{Op: KeyOpCopy}
		case 7: // Cmd+X
			return DecodedKey{Op: KeyOpCut}
		case 9: // Cmd+V
			return DecodedKey{Op: KeyOpPaste}
		}
		return DecodedKey{Op: KeyOpNone}
	}

	if ctrl {
		if keyCode == 0 { // Ctrl+A (Emacs start of line)
			return DecodedKey{Op: KeyOpHome}
		}
		if keyCode == 14 { // Ctrl+E (Emacs end of line)
			return DecodedKey{Op: KeyOpEnd}
		}
		return DecodedKey{Op: KeyOpNone}
	}

	if clean := FilterPrintableText(chars); clean != "" {
		return DecodedKey{Op: KeyOpText, Text: clean}
	}
	return DecodedKey{Op: KeyOpNone}
}

// DispatchDecodedKey invokes the matching EventCallbacks handler for dk.
func DispatchDecodedKey(cb EventCallbacks, dk DecodedKey) {
	switch dk.Op {
	case KeyOpText:
		if cb.OnText != nil && dk.Text != "" {
			cb.OnText(dk.Text)
		}
	case KeyOpBackspace:
		if cb.OnBackspace != nil {
			cb.OnBackspace(false)
		}
	case KeyOpBackspaceWord:
		if cb.OnBackspace != nil {
			cb.OnBackspace(true)
		}
	case KeyOpDeleteForward:
		if cb.OnDeleteForward != nil {
			cb.OnDeleteForward()
		}
	case KeyOpLeft:
		if cb.OnMoveCursor != nil {
			cb.OnMoveCursor(-1, false)
		}
	case KeyOpRight:
		if cb.OnMoveCursor != nil {
			cb.OnMoveCursor(1, false)
		}
	case KeyOpHome:
		if cb.OnMoveCursor != nil {
			cb.OnMoveCursor(-1, true)
		}
	case KeyOpEnd:
		if cb.OnMoveCursor != nil {
			cb.OnMoveCursor(1, true)
		}
	case KeyOpSelectAll:
		if cb.OnSelectAll != nil {
			cb.OnSelectAll()
		}
	case KeyOpCopy:
		if cb.OnCopy != nil {
			cb.OnCopy()
		}
	case KeyOpCut:
		if cb.OnCut != nil {
			cb.OnCut()
		}
	case KeyOpPaste:
		if cb.OnPaste != nil {
			cb.OnPaste()
		}
	case KeyOpTab:
		if cb.OnTab != nil {
			cb.OnTab(false)
		}
	case KeyOpShiftTab:
		if cb.OnTab != nil {
			cb.OnTab(true)
		}
	case KeyOpArrowUp:
		if cb.OnVerticalArrow != nil {
			cb.OnVerticalArrow(-1)
		}
	case KeyOpArrowDown:
		if cb.OnVerticalArrow != nil {
			cb.OnVerticalArrow(1)
		}
	case KeyOpSubmit:
		if cb.OnSubmit != nil {
			cb.OnSubmit(false)
		}
	case KeyOpShiftSubmit:
		if cb.OnSubmit != nil {
			cb.OnSubmit(true)
		}
	case KeyOpEscape:
		if cb.OnEscape != nil {
			cb.OnEscape()
		}
	}
}

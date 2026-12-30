package chillihost

import (
	"image"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestComputeOverlayRect_PremulSwizzleAndFakeHost(t *testing.T) {
	// Empty workArea fallback + scale clamp + vertical clamping
	r1 := ComputeOverlayRect(image.Rectangle{}, 600, 120, 0.5)
	assert.Equal(t, 600, r1.Dx())
	assert.Equal(t, 120, r1.Dy())

	// Drawer expansion keeps Top Y stationary while Bottom grows downward!
	work := image.Rect(0, 0, 3440, 1400)
	compact := ComputeOverlayRect(work, 600, 116, 1.0)
	expanded := ComputeOverlayRect(work, 600, 300, 1.0)
	assert.Equal(t, compact.Min.X, expanded.Min.X)
	assert.Equal(t, compact.Min.Y, expanded.Min.Y, "top Y must stay anchored when drawer opens")
	assert.Equal(t, 300, expanded.Dy())

	// Oversized card clamps cleanly inside workArea.Max.Y
	tall := ComputeOverlayRect(image.Rect(0, 0, 800, 320), 600, 300, 1.0)
	assert.LessOrEqual(t, tall.Max.Y, 320)

	// PremulRGBAToBGRA swizzle & signed LPARAM coordinate unpacking
	src := []byte{10, 20, 30, 255, 40, 50, 60, 128}
	dst := make([]byte, 8)
	PremulRGBAToBGRA(src, dst)
	assert.Equal(t, []byte{30, 20, 10, 255, 60, 50, 40, 128}, dst)
	px, py := UnpackSignedLParamXY(uintptr(0xFFF6002A)) // x = 42, y = -10
	assert.Equal(t, 42, px)
	assert.Equal(t, -10, py)
	nx, ny := UnpackSignedLParamXY(uintptr(0x0014FFFB)) // x = -5, y = 20
	assert.Equal(t, -5, nx)
	assert.Equal(t, 20, ny)

	// FakeHost full lifecycle
	fh := NewFakeHost()
	require.NoError(t, fh.Start(EventCallbacks{}))
	assert.True(t, fh.Started)
	require.NoError(t, fh.Show(work, func(_ float64) ([]byte, int, int, int, int) {
		return make([]byte, 16), 2, 2, 2, 2
	}))
	assert.True(t, fh.Visible)
	assert.Equal(t, 1, fh.ShowCalls)
	require.NoError(t, fh.Update(work, func(_ float64) ([]byte, int, int, int, int) {
		return make([]byte, 16), 2, 2, 2, 2
	}))
	assert.Equal(t, 1, fh.UpdateCalls)
	fh.SetCursorKind(CursorIBeam)
	assert.Equal(t, CursorIBeam, fh.LastCursor)
	fh.WriteClipboard("hello")
	assert.Equal(t, "hello", fh.ReadClipboard())
	require.NoError(t, fh.Hide())
	assert.False(t, fh.Visible)
	require.NoError(t, fh.Close())
	assert.True(t, fh.Closed)
}

func TestTranslateWinAndDarwinKeys_AndDispatch(t *testing.T) {
	// Win32 key translation (including European AltGr protection: Ctrl+Alt+A must NOT trigger SelectAll!)
	assert.Equal(t, KeyOpEscape, TranslateWinKeyDown(0x1B, false, false, false))
	assert.Equal(t, KeyOpSubmit, TranslateWinKeyDown(0x0D, false, false, false))
	assert.Equal(t, KeyOpShiftSubmit, TranslateWinKeyDown(0x0D, false, false, true))
	assert.Equal(t, KeyOpTab, TranslateWinKeyDown(0x09, false, false, false))
	assert.Equal(t, KeyOpShiftTab, TranslateWinKeyDown(0x09, false, false, true))
	assert.Equal(t, KeyOpBackspace, TranslateWinKeyDown(0x08, false, false, false))
	assert.Equal(t, KeyOpBackspaceWord, TranslateWinKeyDown(0x08, true, false, false))
	assert.Equal(t, KeyOpBackspace, TranslateWinKeyDown(0x08, true, true, false))
	assert.Equal(t, KeyOpDeleteForward, TranslateWinKeyDown(0x2E, false, false, false))
	assert.Equal(t, KeyOpLeft, TranslateWinKeyDown(0x25, false, false, false))
	assert.Equal(t, KeyOpHome, TranslateWinKeyDown(0x25, true, false, false))
	assert.Equal(t, KeyOpRight, TranslateWinKeyDown(0x27, false, false, false))
	assert.Equal(t, KeyOpEnd, TranslateWinKeyDown(0x27, true, false, false))
	assert.Equal(t, KeyOpHome, TranslateWinKeyDown(0x24, false, false, false))
	assert.Equal(t, KeyOpEnd, TranslateWinKeyDown(0x23, false, false, false))
	assert.Equal(t, KeyOpArrowUp, TranslateWinKeyDown(0x26, false, false, false))
	assert.Equal(t, KeyOpArrowDown, TranslateWinKeyDown(0x28, false, false, false))
	assert.Equal(t, KeyOpSelectAll, TranslateWinKeyDown('A', true, false, false))
	assert.Equal(t, KeyOpNone, TranslateWinKeyDown('A', true, true, false)) // AltGr safe!
	assert.Equal(t, KeyOpCopy, TranslateWinKeyDown('C', true, false, false))
	assert.Equal(t, KeyOpCut, TranslateWinKeyDown('X', true, false, false))
	assert.Equal(t, KeyOpPaste, TranslateWinKeyDown('V', true, false, false))
	assert.Equal(t, KeyOpNone, TranslateWinKeyDown('Z', false, false, false))

	// Printable filter
	assert.Equal(t, "aé!", FilterPrintableText("a\r\n\x08\x1b\x7fé!"))

	// Darwin key translation
	assert.Equal(t, KeyOpEscape, TranslateDarwinKeyDown(53, "", false, false, false, false).Op)
	assert.Equal(t, KeyOpSubmit, TranslateDarwinKeyDown(36, "\r", false, false, false, false).Op)
	assert.Equal(t, KeyOpShiftSubmit, TranslateDarwinKeyDown(76, "\r", false, false, false, true).Op)
	assert.Equal(t, KeyOpTab, TranslateDarwinKeyDown(48, "\t", false, false, false, false).Op)
	assert.Equal(t, KeyOpShiftTab, TranslateDarwinKeyDown(48, "\t", false, false, false, true).Op)
	assert.Equal(t, KeyOpBackspace, TranslateDarwinKeyDown(51, "\x7f", false, false, false, false).Op)
	assert.Equal(t, KeyOpBackspaceWord, TranslateDarwinKeyDown(51, "\x7f", false, true, false, false).Op)
	assert.Equal(t, KeyOpDeleteForward, TranslateDarwinKeyDown(117, "", false, false, false, false).Op)
	assert.Equal(t, KeyOpLeft, TranslateDarwinKeyDown(123, "", false, false, false, false).Op)
	assert.Equal(t, KeyOpHome, TranslateDarwinKeyDown(123, "", true, false, false, false).Op)
	assert.Equal(t, KeyOpRight, TranslateDarwinKeyDown(124, "", false, false, false, false).Op)
	assert.Equal(t, KeyOpEnd, TranslateDarwinKeyDown(124, "", true, false, false, false).Op)
	assert.Equal(t, KeyOpHome, TranslateDarwinKeyDown(115, "", false, false, false, false).Op)
	assert.Equal(t, KeyOpEnd, TranslateDarwinKeyDown(119, "", false, false, false, false).Op)
	assert.Equal(t, KeyOpArrowUp, TranslateDarwinKeyDown(126, "", false, false, false, false).Op)
	assert.Equal(t, KeyOpArrowDown, TranslateDarwinKeyDown(125, "", false, false, false, false).Op)
	assert.Equal(t, KeyOpSelectAll, TranslateDarwinKeyDown(0, "a", true, false, false, false).Op)
	assert.Equal(t, KeyOpCopy, TranslateDarwinKeyDown(8, "c", true, false, false, false).Op)
	assert.Equal(t, KeyOpCut, TranslateDarwinKeyDown(7, "x", true, false, false, false).Op)
	assert.Equal(t, KeyOpPaste, TranslateDarwinKeyDown(9, "v", true, false, false, false).Op)
	assert.Equal(t, KeyOpNone, TranslateDarwinKeyDown(99, "q", true, false, false, false).Op)
	assert.Equal(t, KeyOpHome, TranslateDarwinKeyDown(0, "", false, false, true, false).Op)
	assert.Equal(t, KeyOpEnd, TranslateDarwinKeyDown(14, "", false, false, true, false).Op)
	assert.Equal(t, KeyOpNone, TranslateDarwinKeyDown(99, "", false, false, true, false).Op)
	dkTxt := TranslateDarwinKeyDown(0, "m", false, false, false, false)
	assert.Equal(t, KeyOpText, dkTxt.Op)
	assert.Equal(t, "m", dkTxt.Text)
	assert.Equal(t, KeyOpNone, TranslateDarwinKeyDown(0, "\x00", false, false, false, false).Op)

	// DispatchDecodedKey coverage across every operation
	var events []string
	cb := EventCallbacks{
		OnText:          func(s string) { events = append(events, "txt:"+s) },
		OnBackspace:     func(w bool) { events = append(events, map[bool]string{false: "bs", true: "bsw"}[w]) },
		OnDeleteForward: func() { events = append(events, "del") },
		OnMoveCursor:    func(d int, b bool) { events = append(events, map[bool]string{false: "mv", true: "bnd"}[b]) },
		OnSelectAll:     func() { events = append(events, "all") },
		OnCopy:          func() { events = append(events, "copy") },
		OnCut:           func() { events = append(events, "cut") },
		OnPaste:         func() { events = append(events, "paste") },
		OnTab:           func(r bool) { events = append(events, map[bool]string{false: "tab", true: "stab"}[r]) },
		OnVerticalArrow: func(d int) { events = append(events, "varr") },
		OnSubmit:        func(s bool) { events = append(events, map[bool]string{false: "sub", true: "ssub"}[s]) },
		OnEscape:        func() { events = append(events, "esc") },
	}
	ops := []DecodedKey{
		{Op: KeyOpText, Text: "hi"},
		{Op: KeyOpBackspace},
		{Op: KeyOpBackspaceWord},
		{Op: KeyOpDeleteForward},
		{Op: KeyOpLeft},
		{Op: KeyOpRight},
		{Op: KeyOpHome},
		{Op: KeyOpEnd},
		{Op: KeyOpSelectAll},
		{Op: KeyOpCopy},
		{Op: KeyOpCut},
		{Op: KeyOpPaste},
		{Op: KeyOpTab},
		{Op: KeyOpShiftTab},
		{Op: KeyOpArrowUp},
		{Op: KeyOpArrowDown},
		{Op: KeyOpSubmit},
		{Op: KeyOpShiftSubmit},
		{Op: KeyOpEscape},
	}
	for _, op := range ops {
		DispatchDecodedKey(cb, op)
	}
	assert.Len(t, events, len(ops))
}

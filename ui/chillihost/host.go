package chillihost

import "image"

// CursorKind identifies the native pointer cursor shape over the Ask Chilli card.
type CursorKind uint8

const (
	CursorArrow CursorKind = iota
	CursorIBeam
	CursorHand
)

// RenderForScaleFunc rasterizes a frame once the host resolves the target monitor's
// native HiDPI scale factor (e.g. 1.0, 1.25, 1.5, 2.0) and desktop work area.
type RenderForScaleFunc func(scale float64) (premulRGBA []byte, pixW, pixH, logW, logH int)

// EventCallbacks delivers user keyboard, pointer, and focus-loss events from the native
// layered window host to the pure-Go Ask Chilli overlay controller.
type EventCallbacks struct {
	OnText          func(s string)
	OnBackspace     func(word bool)
	OnDeleteForward func()
	OnMoveCursor    func(delta int, toBoundary bool)
	OnSelectAll     func()
	OnCopy          func()
	OnCut           func()
	OnPaste         func()
	OnTab           func(reverse bool)
	OnVerticalArrow func(delta int)
	OnSubmit        func(shift bool)
	OnEscape        func()
	OnPointerMove   func(logicalX, logicalY float64) CursorKind
	OnPointerDown   func(logicalX, logicalY float64)
	OnFocusLost     func()
}

// OverlayHost abstracts the per-OS borderless per-pixel-alpha Spotlight window
// (Win32 WS_EX_LAYERED UpdateLayeredWindow on Windows; Nonactivating NSPanel on macOS).
type OverlayHost interface {
	Start(cb EventCallbacks) error
	Show(spawnBounds image.Rectangle, render RenderForScaleFunc) error
	Update(spawnBounds image.Rectangle, render RenderForScaleFunc) error
	Hide() error
	SetCursorKind(kind CursorKind)
	ReadClipboard() string
	WriteClipboard(text string)
	Close() error
}

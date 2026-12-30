//go:build darwin && cgo

package chillihost

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Cocoa -framework CoreGraphics

#include <stdlib.h>
#include "chillihost_darwin.h"
*/
import "C"

import (
	"image"
	"sync/atomic"
	"testing"
	"unsafe"
)

var darwinRouter atomic.Pointer[darwinOverlayHost]

type darwinOverlayHost struct {
	cb      atomic.Pointer[EventCallbacks]
	visible atomic.Bool
}

// NewNativeHost constructs the macOS non-activating NSPanel Ask Chilli overlay host.
// Automatically returns FakeHost under `go test` so tests never block on dispatch_get_main_queue().
func NewNativeHost() OverlayHost {
	if testing.Testing() {
		return NewFakeHost()
	}
	return &darwinOverlayHost{}
}

func (h *darwinOverlayHost) Start(cb EventCallbacks) error {
	cbCopy := cb
	h.cb.Store(&cbCopy)
	darwinRouter.Store(h)
	return nil
}

func (h *darwinOverlayHost) Show(spawnBounds image.Rectangle, render RenderForScaleFunc) error {
	if render == nil {
		return nil
	}
	cx := spawnBounds.Min.X + spawnBounds.Dx()/2
	cy := spawnBounds.Min.Y + spawnBounds.Dy()/2
	scale := float64(C.spice_chilli_backing_scale(C.int(cx), C.int(cy)))
	if scale < 1.0 {
		scale = 2.0
	}
	premul, pixW, pixH, logW, logH := render(scale)
	if len(premul) == 0 || pixW <= 0 || pixH <= 0 {
		return nil
	}
	h.visible.Store(true)
	C.spice_chilli_show(
		C.int(cx), C.int(cy),
		C.int(logW), C.int(logH),
		(*C.uint8_t)(unsafe.Pointer(&premul[0])),
		C.int(pixW), C.int(pixH),
	)
	return nil
}

func (h *darwinOverlayHost) Update(spawnBounds image.Rectangle, render RenderForScaleFunc) error {
	if !h.visible.Load() || render == nil {
		return nil
	}
	cx := spawnBounds.Min.X + spawnBounds.Dx()/2
	cy := spawnBounds.Min.Y + spawnBounds.Dy()/2
	scale := float64(C.spice_chilli_backing_scale(C.int(cx), C.int(cy)))
	if scale < 1.0 {
		scale = 2.0
	}
	premul, pixW, pixH, logW, logH := render(scale)
	if len(premul) == 0 || pixW <= 0 || pixH <= 0 {
		return nil
	}
	C.spice_chilli_update(
		C.int(cx), C.int(cy),
		C.int(logW), C.int(logH),
		(*C.uint8_t)(unsafe.Pointer(&premul[0])),
		C.int(pixW), C.int(pixH),
	)
	return nil
}

func (h *darwinOverlayHost) Hide() error {
	h.visible.Store(false)
	C.spice_chilli_hide()
	return nil
}

func (h *darwinOverlayHost) SetCursorKind(kind CursorKind) {
	C.spice_chilli_set_cursor(C.int(kind))
}

func (h *darwinOverlayHost) ReadClipboard() string {
	cstr := C.spice_chilli_read_clipboard()
	if cstr == nil {
		return ""
	}
	defer C.free(unsafe.Pointer(cstr))
	return C.GoString(cstr)
}

func (h *darwinOverlayHost) WriteClipboard(text string) {
	cstr := C.CString(text)
	defer C.free(unsafe.Pointer(cstr))
	C.spice_chilli_write_clipboard(cstr)
}

func (h *darwinOverlayHost) Close() error {
	h.visible.Store(false)
	C.spice_chilli_hide()
	darwinRouter.CompareAndSwap(h, nil)
	return nil
}

//export spiceChilliDarwinOnKeyDown
func spiceChilliDarwinOnKeyDown(keyCode C.uint16_t, utf8Chars *C.char, cmd, opt, ctrl, shift C.int) {
	h := darwinRouter.Load()
	if h == nil {
		return
	}
	cbPtr := h.cb.Load()
	if cbPtr == nil {
		return
	}
	chars := ""
	if utf8Chars != nil {
		chars = C.GoString(utf8Chars)
	}
	dk := TranslateDarwinKeyDown(uint16(keyCode), chars, cmd != 0, opt != 0, ctrl != 0, shift != 0)
	if dk.Op != KeyOpNone {
		cb := *cbPtr
		go DispatchDecodedKey(cb, dk)
	}
}

//export spiceChilliDarwinOnMouseMove
func spiceChilliDarwinOnMouseMove(lx, ly C.double) {
	h := darwinRouter.Load()
	if h == nil {
		return
	}
	cbPtr := h.cb.Load()
	if cbPtr == nil || cbPtr.OnPointerMove == nil {
		return
	}
	cb := *cbPtr
	x, y := float64(lx), float64(ly)
	go func() {
		kind := cb.OnPointerMove(x, y)
		h.SetCursorKind(kind)
	}()
}

//export spiceChilliDarwinOnMouseDown
func spiceChilliDarwinOnMouseDown(lx, ly C.double) {
	h := darwinRouter.Load()
	if h == nil {
		return
	}
	cbPtr := h.cb.Load()
	if cbPtr == nil || cbPtr.OnPointerDown == nil {
		return
	}
	cb := *cbPtr
	x, y := float64(lx), float64(ly)
	go cb.OnPointerDown(x, y)
}

//export spiceChilliDarwinOnFocusLost
func spiceChilliDarwinOnFocusLost() {
	h := darwinRouter.Load()
	if h == nil || !h.visible.Load() {
		return
	}
	cbPtr := h.cb.Load()
	if cbPtr == nil || cbPtr.OnFocusLost == nil {
		return
	}
	cb := *cbPtr
	go cb.OnFocusLost()
}

//go:build darwin && cgo

package darwin

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Cocoa -framework Carbon -framework CoreGraphics -framework ApplicationServices
#include "darwin_bridge.h"
*/
import "C"

import (
	"image"
	"sync/atomic"
	"unsafe"

	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/core/hudrender"
	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/core/keymap"
	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/native"
)

type cgoCarbonBridge struct{}

func (cgoCarbonBridge) Init()     { C.spice_hk_init() }
func (cgoCarbonBridge) Shutdown() { C.spice_hk_shutdown() }
func (cgoCarbonBridge) HideHUD()  { C.spice_hud_hide() }
func (cgoCarbonBridge) Register(id, keyCode, mods uint32) bool {
	return C.spice_hk_register(C.uint32_t(id), C.uint32_t(keyCode), C.uint32_t(mods)) == 0
}
func (cgoCarbonBridge) Unregister(id uint32) {
	C.spice_hk_unregister(C.uint32_t(id))
}
func (cgoCarbonBridge) LookupASCII(lower byte) (uint16, bool) {
	kc := int(C.spice_hk_lookup_ascii_keycode(C.uint8_t(lower)))
	if kc < 0 {
		return 0, false
	}
	return uint16(kc), true //nolint:gosec // G115: macOS virtual keycodes are 0..127
}

// Host implements native.HostAdapter on macOS using a single Carbon event handler (0 polling)
// and a non-activating SpiceHUDPanel (0 Dock icon, 0 Accessibility prompts, App Sandbox safe).
// Main-thread Carbon/AppKit callbacks read strictly through lock-free atomics on hotkeyRouter.
type Host struct {
	router *hotkeyRouter
}

var activeDarwinHost atomic.Pointer[Host]

// NewHost creates a macOS native HostAdapter.
func NewHost() *Host {
	return &Host{
		router: newHotkeyRouter(),
	}
}

func (h *Host) Capabilities() native.Capabilities {
	return native.CapStaticStage1 | native.CapStage2TriggerChord | native.CapNonActivatingHUD
}

func (h *Host) Start(sink native.EventSink) error {
	activeDarwinHost.Store(h)
	h.router.Start(sink, cgoCarbonBridge{})
	return nil
}

func (h *Host) Stop() error {
	activeDarwinHost.CompareAndSwap(h, nil)
	h.router.Stop(cgoCarbonBridge{})
	return nil
}

func (h *Host) SetStage1Bindings(bindings []native.Stage1Binding) ([]native.BindingFailure, error) {
	return h.router.SetStage1Bindings(bindings, cgoCarbonBridge{}), nil
}

func (h *Host) SetStage2Trigger(enabled bool, preset keymap.Stage2TriggerID) error {
	h.router.SetStage2Trigger(enabled, preset, cgoCarbonBridge{})
	return nil
}

func (h *Host) ArmStage2AndShowHUD(vm native.HUDViewModel) error {
	primaryH := int(C.spice_hk_primary_height())
	x, y := CocoaPillOrigin(vm.SpawnBounds, primaryH, hudrender.PillLogicalWidth, hudrender.PillLogicalHeight)
	img := hudrender.RenderPill(vm, 2.0) // Retina 2x backing buffer
	C.spice_hud_show(
		C.double(x), C.double(y),
		C.int(hudrender.PillLogicalWidth), C.int(hudrender.PillLogicalHeight),
		(*C.uint8_t)(unsafe.Pointer(&img.Pix[0])), //nolint:gosec // G103: CGo RGBA buffer
		C.int(img.Bounds().Dx()), C.int(img.Bounds().Dy()),
	)
	return nil
}

func (h *Host) UpdateHUD(vm native.HUDViewModel) error {
	primaryH := int(C.spice_hk_primary_height())
	x, y := CocoaPillOrigin(vm.SpawnBounds, primaryH, hudrender.PillLogicalWidth, hudrender.PillLogicalHeight)
	img := hudrender.RenderPill(vm, 2.0)
	C.spice_hud_update(
		C.double(x), C.double(y),
		C.int(hudrender.PillLogicalWidth), C.int(hudrender.PillLogicalHeight),
		(*C.uint8_t)(unsafe.Pointer(&img.Pix[0])), //nolint:gosec // G103: CGo RGBA buffer
		C.int(img.Bounds().Dx()), C.int(img.Bounds().Dy()),
	)
	return nil
}

func (h *Host) DisarmStage2AndHideHUD() error {
	C.spice_hud_hide()
	return nil
}

func (h *Host) CursorAndGridLabels() (image.Point, bool, [9]string) {
	var cx, cy C.int
	ok := C.spice_hk_cursor_pos(&cx, &cy) == 0
	var cBuf [9][8]C.char
	C.spice_hk_grid_labels(&cBuf[0])
	var raw [9]string
	for i := 0; i < 9; i++ {
		raw[i] = C.GoString(&cBuf[i][0])
	}
	return image.Pt(int(cx), int(cy)), ok, keymap.SanitizeGridLabels(raw)
}

//export spiceDarwinOnHotKey
func spiceDarwinOnHotKey(hkID C.uint32_t) {
	if h := activeDarwinHost.Load(); h != nil {
		h.router.DispatchHotKey(uint32(hkID))
	}
}

//export spiceDarwinOnStage2Key
func spiceDarwinOnStage2Key(keyCode C.uint16_t, shiftDown C.int) {
	if h := activeDarwinHost.Load(); h != nil {
		h.router.DispatchStage2Key(uint16(keyCode), shiftDown != 0)
	}
}

//export spiceDarwinOnOutsideClick
func spiceDarwinOnOutsideClick() {
	if h := activeDarwinHost.Load(); h != nil {
		h.router.DispatchOutsideClick()
	}
}

//export spiceDarwinOnAppFocusChanged
func spiceDarwinOnAppFocusChanged() {
	if h := activeDarwinHost.Load(); h != nil {
		h.router.DispatchAppFocusChanged()
	}
}

//export spiceDarwinOnLayoutChanged
func spiceDarwinOnLayoutChanged() {
	if h := activeDarwinHost.Load(); h != nil {
		go h.router.OnLayoutChanged(cgoCarbonBridge{})
	}
}

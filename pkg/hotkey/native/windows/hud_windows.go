//go:build windows

package windows

import (
	"image"
	"math"
	"unsafe"

	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/core/hudrender"
	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/native"
)

const (
	acSrcOver               = 0
	acSrcAlpha              = 1
	ulwAlpha                = 2
	monitorDefaultToNearest = 2
	mdtEffectiveDpi         = 0
)

type winPoint struct {
	X, Y int32
}

type winSize struct {
	Cx, Cy int32
}

type winRect struct {
	Left, Top, Right, Bottom int32
}

type monitorInfo struct {
	CbSize    uint32
	RcMonitor winRect
	RcWork    winRect
	DwFlags   uint32
}

type bitmapInfoHeader struct {
	BiSize          uint32
	BiWidth         int32
	BiHeight        int32
	BiPlanes        uint16
	BiBitCount      uint16
	BiCompression   uint32
	BiSizeImage     uint32
	BiXPelsPerMeter int32
	BiYPelsPerMeter int32
	BiClrUsed       uint32
	BiClrImportant  uint32
}

type blendFunction struct {
	BlendOp             byte
	BlendFlags          byte
	SourceConstantAlpha byte
	AlphaFormat         byte
}

// prepareLayeredHUD resolves the target monitor DPI + work area and rasterizes the HUD pill
// on the caller goroutine so the Win32 hotkey message thread only performs the fast GDI blit.
func prepareLayeredHUD(vm native.HUDViewModel) (*image.RGBA, winRect) {
	// Resolve target monitor DPI & work area from SpawnBounds center (matches Monitor.Bounds 1:1)
	cx := vm.SpawnBounds.Min.X + vm.SpawnBounds.Dx()/2
	cy := vm.SpawnBounds.Min.Y + vm.SpawnBounds.Dy()/2
	packedPt := uintptr(uint64(uint32(int32(cx))) | (uint64(uint32(int32(cy))) << 32)) //nolint:gosec // G115: Win32 POINT packing
	hMon, _, _ := procMonitorFromPoint.Call(packedPt, monitorDefaultToNearest)

	mi := monitorInfo{CbSize: uint32(unsafe.Sizeof(monitorInfo{}))}
	_, _, _ = procGetMonitorInfoW.Call(hMon, uintptr(unsafe.Pointer(&mi))) //nolint:gosec // G103: Win32 syscall ABI

	dpiX := uint32(96)
	var dpiY uint32
	if procGetDpiForMonitor.Find() == nil && hMon != 0 {
		hr, _, _ := procGetDpiForMonitor.Call(
			hMon,
			mdtEffectiveDpi,
			uintptr(unsafe.Pointer(&dpiX)), //nolint:gosec // G103: Win32 syscall ABI
			uintptr(unsafe.Pointer(&dpiY)), //nolint:gosec // G103: Win32 syscall ABI
		)
		if hr != 0 || dpiX == 0 {
			dpiX = 96
		}
	}
	scale := float64(dpiX) / 96.0
	img := hudrender.RenderPill(vm, scale)
	w := img.Bounds().Dx()
	h := img.Bounds().Dy()

	work := mi.RcWork
	if work.Right <= work.Left || work.Bottom <= work.Top {
		work = winRect{
			Left:   int32(vm.SpawnBounds.Min.X), //nolint:gosec // G115: bounded screen coord
			Top:    int32(vm.SpawnBounds.Min.Y), //nolint:gosec // G115: bounded screen coord
			Right:  int32(vm.SpawnBounds.Max.X), //nolint:gosec // G115: bounded screen coord
			Bottom: int32(vm.SpawnBounds.Max.Y), //nolint:gosec // G115: bounded screen coord
		}
	}
	marginBottom := int(math.Round(48.0 * scale))
	x := int(work.Left) + (int(work.Right-work.Left)-w)/2
	y := int(work.Bottom) - marginBottom - h
	hudRect := winRect{
		Left:   int32(x),     //nolint:gosec // G115: bounded screen coord
		Top:    int32(y),     //nolint:gosec // G115: bounded screen coord
		Right:  int32(x + w), //nolint:gosec // G115: bounded screen coord
		Bottom: int32(y + h), //nolint:gosec // G115: bounded screen coord
	}

	return img, hudRect
}

func updateLayeredDIB(hwnd uintptr, img *image.RGBA, x, y int32) {
	w := img.Bounds().Dx()
	h := img.Bounds().Dy()
	screenDC, _, _ := procGetDC.Call(0)
	if screenDC == 0 {
		return
	}
	defer func() { _, _, _ = procReleaseDC.Call(0, screenDC) }()

	memDC, _, _ := procCreateCompatibleDC.Call(screenDC)
	if memDC == 0 {
		return
	}
	defer func() { _, _, _ = procDeleteDC.Call(memDC) }()

	bmi := bitmapInfoHeader{
		BiSize:     uint32(unsafe.Sizeof(bitmapInfoHeader{})),
		BiWidth:    int32(w),  //nolint:gosec // G115: bounded HUD pill width
		BiHeight:   -int32(h), //nolint:gosec // G115: negative height = top-down DIB
		BiPlanes:   1,
		BiBitCount: 32,
	}
	var bits unsafe.Pointer
	hBmp, _, _ := procCreateDIBSection.Call(
		memDC,
		uintptr(unsafe.Pointer(&bmi)),  //nolint:gosec // G103: Win32 syscall ABI
		0,                              // DIB_RGB_COLORS
		uintptr(unsafe.Pointer(&bits)), //nolint:gosec // G103: Win32 syscall ABI
		0,
		0,
	)
	if hBmp == 0 || bits == nil {
		return
	}
	defer func() { _, _, _ = procDeleteObject.Call(hBmp) }()

	dst := unsafe.Slice((*byte)(bits), w*h*4) //nolint:gosec // G103: DIB pixel buffer returned by CreateDIBSection
	rgbaToBGRAInto(img, dst)

	oldObj, _, _ := procSelectObject.Call(memDC, hBmp)
	defer func() { _, _, _ = procSelectObject.Call(memDC, oldObj) }()

	ptDst := winPoint{X: x, Y: y}
	sz := winSize{Cx: int32(w), Cy: int32(h)} //nolint:gosec // G115: bounded HUD dimensions
	ptSrc := winPoint{X: 0, Y: 0}
	blend := blendFunction{BlendOp: acSrcOver, SourceConstantAlpha: 255, AlphaFormat: acSrcAlpha}
	_, _, _ = procUpdateLayeredWindow.Call(
		hwnd,
		screenDC,
		uintptr(unsafe.Pointer(&ptDst)), //nolint:gosec // G103: Win32 syscall ABI
		uintptr(unsafe.Pointer(&sz)),    //nolint:gosec // G103: Win32 syscall ABI
		memDC,
		uintptr(unsafe.Pointer(&ptSrc)), //nolint:gosec // G103: Win32 syscall ABI
		0,
		uintptr(unsafe.Pointer(&blend)), //nolint:gosec // G103: Win32 syscall ABI
		ulwAlpha,
	)
}

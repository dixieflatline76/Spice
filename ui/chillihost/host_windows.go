//go:build windows

package chillihost

import (
	"errors"
	"image"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unicode/utf16"
	"unsafe"
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")
	shcore   = syscall.NewLazyDLL("shcore.dll")

	procGetModuleHandleW         = kernel32.NewProc("GetModuleHandleW")
	procGetCurrentThreadId       = kernel32.NewProc("GetCurrentThreadId")
	procGlobalAlloc              = kernel32.NewProc("GlobalAlloc")
	procGlobalFree               = kernel32.NewProc("GlobalFree")
	procGlobalLock               = kernel32.NewProc("GlobalLock")
	procGlobalUnlock             = kernel32.NewProc("GlobalUnlock")
	procRegisterClassExW         = user32.NewProc("RegisterClassExW")
	procCreateWindowExW          = user32.NewProc("CreateWindowExW")
	procDestroyWindow            = user32.NewProc("DestroyWindow")
	procDefWindowProcW           = user32.NewProc("DefWindowProcW")
	procGetMessageW              = user32.NewProc("GetMessageW")
	procTranslateMessage         = user32.NewProc("TranslateMessage")
	procDispatchMessageW         = user32.NewProc("DispatchMessageW")
	procPostMessageW             = user32.NewProc("PostMessageW")
	procPostQuitMessage          = user32.NewProc("PostQuitMessage")
	procShowWindow               = user32.NewProc("ShowWindow")
	procSetWindowPos             = user32.NewProc("SetWindowPos")
	procUpdateLayeredWindow      = user32.NewProc("UpdateLayeredWindow")
	procSetForegroundWindow      = user32.NewProc("SetForegroundWindow")
	procGetForegroundWindow      = user32.NewProc("GetForegroundWindow")
	procGetWindowThreadProcessId = user32.NewProc("GetWindowThreadProcessId")
	procAttachThreadInput        = user32.NewProc("AttachThreadInput")
	procBringWindowToTop         = user32.NewProc("BringWindowToTop")
	procSetFocus                 = user32.NewProc("SetFocus")
	procGetKeyState              = user32.NewProc("GetKeyState")
	procLoadCursorW              = user32.NewProc("LoadCursorW")
	procSetCursor                = user32.NewProc("SetCursor")
	procMonitorFromPoint         = user32.NewProc("MonitorFromPoint")
	procGetMonitorInfoW          = user32.NewProc("GetMonitorInfoW")
	procGetDC                    = user32.NewProc("GetDC")
	procReleaseDC                = user32.NewProc("ReleaseDC")
	procOpenClipboard            = user32.NewProc("OpenClipboard")
	procCloseClipboard           = user32.NewProc("CloseClipboard")
	procEmptyClipboard           = user32.NewProc("EmptyClipboard")
	procGetClipboardData         = user32.NewProc("GetClipboardData")
	procSetClipboardData         = user32.NewProc("SetClipboardData")

	procCreateCompatibleDC = gdi32.NewProc("CreateCompatibleDC")
	procDeleteDC           = gdi32.NewProc("DeleteDC")
	procCreateDIBSection   = gdi32.NewProc("CreateDIBSection")
	procSelectObject       = gdi32.NewProc("SelectObject")
	procDeleteObject       = gdi32.NewProc("DeleteObject")

	procGetDpiForMonitor = shcore.NewProc("GetDpiForMonitor")
)

const (
	wsPopup        = 0x80000000
	wsExTopmost    = 0x00000008
	wsExToolWindow = 0x00000080
	wsExLayered    = 0x00080000

	swHide = 0
	swShow = 5

	hwndTopmost   = ^uintptr(0)
	swpNoSize     = 0x0001
	swpNoMove     = 0x0002
	swpShowWindow = 0x0040

	wmDestroy     = 0x0002
	wmActivate    = 0x0006
	wmSetCursor   = 0x0020
	wmKeyDown     = 0x0100
	wmChar        = 0x0102
	wmMouseMove   = 0x0200
	wmLButtonDown = 0x0201
	wmAppExec     = 0x8002

	waInactive = 0
	htClient   = 1

	vkShift   = 0x10
	vkControl = 0x11
	vkMenu    = 0x12

	idcArrow = 32512
	idcIBeam = 32513
	idcHand  = 32649

	acSrcOver               = 0
	acSrcAlpha              = 1
	ulwAlpha                = 2
	monitorDefaultToNearest = 2
	mdtEffectiveDpi         = 0

	cfUnicodeText = 13
	gmemMoveable  = 0x0002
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

type wndClassExW struct {
	CbSize        uint32
	Style         uint32
	LpfnWndProc   uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     uintptr
	HIcon         uintptr
	HCursor       uintptr
	HbrBackground uintptr
	LpszMenuName  *uint16
	LpszClassName *uint16
	HIconSm       uintptr
}

type winMsg struct {
	Hwnd     uintptr
	Message  uint32
	WParam   uintptr
	LParam   uintptr
	Time     uint32
	Pt       winPoint
	LPrivate uint32
}

type threadTask struct {
	fn   func()
	done chan struct{}
}

var (
	winHostsMu   sync.RWMutex
	winHosts     = map[uintptr]*winOverlayHost{}
	winClassOnce sync.Once
	wndProcPtr   uintptr
)

type winOverlayHost struct {
	mu          sync.Mutex
	started     bool
	cb          EventCallbacks
	hwnd        uintptr
	tasks       chan threadTask
	stopped     chan struct{}
	eventCh     chan func()
	eventStop   chan struct{}
	eventExited chan struct{}

	visible       atomic.Bool
	gen           atomic.Uint64
	cursorKind    atomic.Uint32
	activeScale   float64
	shownAtNano   int64
	highSurrogate rune
}

// NewNativeHost constructs the Win32 WS_EX_LAYERED per-pixel-alpha Ask Chilli overlay host.
// Automatically returns FakeHost under `go test` so unit tests stay completely headless.
func NewNativeHost() OverlayHost {
	if testing.Testing() {
		return NewFakeHost()
	}
	return newWinOverlayHostRaw()
}

func newWinOverlayHostRaw() *winOverlayHost {
	return &winOverlayHost{activeScale: 1.0}
}

func (h *winOverlayHost) Start(cb EventCallbacks) error {
	h.mu.Lock()
	if h.started {
		h.cb = cb
		h.mu.Unlock()
		return nil
	}
	h.cb = cb
	h.tasks = make(chan threadTask, 32)
	h.stopped = make(chan struct{})
	eventCh := make(chan func(), 64)
	eventStop := make(chan struct{})
	eventExited := make(chan struct{})
	h.eventCh = eventCh
	h.eventStop = eventStop
	h.eventExited = eventExited
	ready := make(chan error, 1)
	h.started = true
	h.mu.Unlock()

	go runEventWorker(eventCh, eventStop, eventExited)
	go h.runWindowThread(ready)
	if err := <-ready; err != nil {
		close(eventStop)
		<-eventExited
		h.mu.Lock()
		h.started = false
		h.eventCh = nil
		h.eventStop = nil
		h.eventExited = nil
		h.mu.Unlock()
		return err
	}
	return nil
}

func runEventWorker(ch <-chan func(), stop <-chan struct{}, exited chan<- struct{}) {
	defer close(exited)
	for {
		select {
		case <-stop:
			return
		case fn := <-ch:
			if fn != nil {
				fn()
			}
		}
	}
}

func (h *winOverlayHost) enqueue(fn func()) {
	if fn == nil {
		return
	}
	h.mu.Lock()
	ch := h.eventCh
	stop := h.eventStop
	h.mu.Unlock()
	if ch == nil || stop == nil {
		return
	}
	select {
	case ch <- fn:
	case <-stop:
	default:
	}
}

func (h *winOverlayHost) Show(spawnBounds image.Rectangle, render RenderForScaleFunc) error {
	if render == nil {
		return nil
	}
	gen := h.gen.Add(1)
	scale, workArea := queryMonitorScaleAndWorkArea(spawnBounds)
	premul, pixW, pixH, _, _ := render(scale)
	rect := ComputeOverlayRect(workArea, pixW, pixH, scale)

	return h.runOnThread(func() {
		if h.gen.Load() != gen || h.hwnd == 0 {
			return
		}
		h.activeScale = scale
		h.highSurrogate = 0
		h.shownAtNano = time.Now().UnixNano()
		blitLayeredPremulRGBA(h.hwnd, premul, pixW, pixH, int32(rect.Min.X), int32(rect.Min.Y)) //nolint:gosec // G115: bounded screen coord
		_, _, _ = procSetWindowPos.Call(
			h.hwnd,
			hwndTopmost,
			0, 0, 0, 0,
			swpNoMove|swpNoSize|swpShowWindow,
		)
		_, _, _ = procShowWindow.Call(h.hwnd, swShow)
		focusLayeredHwndOnThread(h.hwnd)
		h.visible.Store(true)
	})
}

func (h *winOverlayHost) Update(spawnBounds image.Rectangle, render RenderForScaleFunc) error {
	if !h.visible.Load() || render == nil {
		return nil
	}
	gen := h.gen.Load()
	scale, workArea := queryMonitorScaleAndWorkArea(spawnBounds)
	premul, pixW, pixH, _, _ := render(scale)
	rect := ComputeOverlayRect(workArea, pixW, pixH, scale)

	return h.runOnThread(func() {
		if !h.visible.Load() || h.gen.Load() != gen || h.hwnd == 0 {
			return
		}
		h.activeScale = scale
		blitLayeredPremulRGBA(h.hwnd, premul, pixW, pixH, int32(rect.Min.X), int32(rect.Min.Y)) //nolint:gosec // G115: bounded screen coord
	})
}

func (h *winOverlayHost) Hide() error {
	h.gen.Add(1)
	h.visible.Store(false)
	return h.runOnThread(func() {
		h.visible.Store(false)
		h.highSurrogate = 0
		if h.hwnd != 0 {
			_, _, _ = procShowWindow.Call(h.hwnd, swHide)
		}
	})
}

func (h *winOverlayHost) SetCursorKind(kind CursorKind) {
	h.cursorKind.Store(uint32(kind))
}

func (h *winOverlayHost) ReadClipboard() string {
	var out string
	_ = h.runOnThread(func() {
		out = readUnicodeClipboard(h.hwnd)
	})
	return out
}

func (h *winOverlayHost) WriteClipboard(text string) {
	_ = h.runOnThread(func() {
		writeUnicodeClipboard(h.hwnd, text)
	})
}

func (h *winOverlayHost) Close() error {
	h.mu.Lock()
	if !h.started {
		h.mu.Unlock()
		return nil
	}
	hwnd := h.hwnd
	stopped := h.stopped
	eventStop := h.eventStop
	eventExited := h.eventExited
	h.mu.Unlock()

	h.visible.Store(false)
	_ = h.runOnThread(func() {
		if hwnd != 0 {
			_, _, _ = procDestroyWindow.Call(hwnd)
		}
	})
	<-stopped
	if eventStop != nil {
		close(eventStop)
	}
	if eventExited != nil {
		<-eventExited
	}

	h.mu.Lock()
	h.started = false
	h.hwnd = 0
	h.eventCh = nil
	h.eventStop = nil
	h.eventExited = nil
	h.mu.Unlock()
	return nil
}

func (h *winOverlayHost) runOnThread(fn func()) error {
	h.mu.Lock()
	if !h.started || h.hwnd == 0 {
		h.mu.Unlock()
		return nil
	}
	hwnd := h.hwnd
	tasks := h.tasks
	stopped := h.stopped
	h.mu.Unlock()

	done := make(chan struct{})
	select {
	case tasks <- threadTask{fn: fn, done: done}:
	case <-stopped:
		return nil
	}
	_, _, _ = procPostMessageW.Call(hwnd, wmAppExec, 0, 0)
	select {
	case <-done:
	case <-stopped:
	}
	return nil
}

func (h *winOverlayHost) runWindowThread(ready chan<- error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(h.stopped)

	className, _ := syscall.UTF16PtrFromString("SpiceAskChilliOverlayClass")
	hInst, _, _ := procGetModuleHandleW.Call(0)

	winClassOnce.Do(func() {
		wndProcPtr = syscall.NewCallback(chilliWndProc)
		wc := wndClassExW{
			CbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
			LpfnWndProc:   wndProcPtr,
			HInstance:     hInst,
			LpszClassName: className,
		}
		_, _, _ = procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))) //nolint:gosec // G103: Win32 syscall ABI
	})

	hwnd, _, err := procCreateWindowExW.Call(
		wsExLayered|wsExTopmost|wsExToolWindow,
		uintptr(unsafe.Pointer(className)), //nolint:gosec // G103: Win32 syscall ABI
		0,
		wsPopup,
		0, 0, 1, 1,
		0, 0, hInst, 0,
	)
	if hwnd == 0 {
		ready <- errors.New("CreateWindowExW failed for Ask Chilli overlay: " + err.Error())
		return
	}

	h.mu.Lock()
	h.hwnd = hwnd
	h.mu.Unlock()

	winHostsMu.Lock()
	winHosts[hwnd] = h
	winHostsMu.Unlock()
	defer func() {
		winHostsMu.Lock()
		delete(winHosts, hwnd)
		winHostsMu.Unlock()
	}()

	ready <- nil

	var m winMsg
	for {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0) //nolint:gosec // G103: Win32 syscall ABI
		if int32(ret) <= 0 {                                                    //nolint:gosec // G115: GetMessageW BOOL/error
			break
		}
		_, _, _ = procTranslateMessage.Call(uintptr(unsafe.Pointer(&m))) //nolint:gosec // G103: Win32 syscall ABI
		_, _, _ = procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m))) //nolint:gosec // G103: Win32 syscall ABI
	}
}

func (h *winOverlayHost) drainTasksOnThread() {
	for {
		select {
		case t := <-h.tasks:
			t.fn()
			close(t.done)
		default:
			return
		}
	}
}

func isVKDownOnThread(vk int) bool {
	st, _, _ := procGetKeyState.Call(uintptr(vk))
	return uint16(st)&0x8000 != 0
}

func chilliWndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	winHostsMu.RLock()
	h := winHosts[hwnd]
	winHostsMu.RUnlock()

	if h != nil {
		switch msg {
		case wmAppExec:
			h.drainTasksOnThread()
			return 0

		case wmActivate:
			state := uint16(wParam & 0xFFFF)
			if state == waInactive && h.visible.Load() {
				// Ignore transient activation jitter during the first 80 ms of Show().
				if time.Now().UnixNano()-h.shownAtNano > int64(80*time.Millisecond) {
					h.mu.Lock()
					cb := h.cb
					h.mu.Unlock()
					if cb.OnFocusLost != nil {
						h.enqueue(cb.OnFocusLost)
					}
				}
			}
			return 0

		case wmSetCursor:
			if uint16(lParam&0xFFFF) == htClient {
				var curID uintptr = idcArrow
				switch h.cursorKind.Load() {
				case uint32(CursorIBeam):
					curID = idcIBeam
				case uint32(CursorHand):
					curID = idcHand
				}
				cur, _, _ := procLoadCursorW.Call(0, curID)
				if cur != 0 {
					_, _, _ = procSetCursor.Call(cur)
					return 1
				}
			}

		case wmMouseMove:
			lx, ly := h.pixelToLogicalOnThread(lParam)
			h.mu.Lock()
			cb := h.cb
			h.mu.Unlock()
			if cb.OnPointerMove != nil {
				h.enqueue(func() {
					kind := cb.OnPointerMove(lx, ly)
					h.SetCursorKind(kind)
				})
			}
			return 0

		case wmLButtonDown:
			lx, ly := h.pixelToLogicalOnThread(lParam)
			h.mu.Lock()
			cb := h.cb
			h.mu.Unlock()
			if cb.OnPointerDown != nil {
				h.enqueue(func() { cb.OnPointerDown(lx, ly) })
			}
			return 0

		case wmKeyDown:
			ctrl := isVKDownOnThread(vkControl)
			alt := isVKDownOnThread(vkMenu)
			shift := isVKDownOnThread(vkShift)
			op := TranslateWinKeyDown(uint32(wParam), ctrl, alt, shift) //nolint:gosec // G115: Win32 VK code
			if op != KeyOpNone {
				h.mu.Lock()
				cb := h.cb
				h.mu.Unlock()
				h.enqueue(func() { DispatchDecodedKey(cb, DecodedKey{Op: op}) })
				return 0
			}

		case wmChar:
			u := rune(uint16(wParam & 0xFFFF))
			if utf16.IsSurrogate(u) {
				if h.highSurrogate == 0 {
					h.highSurrogate = u
					return 0
				}
				u = utf16.DecodeRune(h.highSurrogate, u)
				h.highSurrogate = 0
			} else {
				h.highSurrogate = 0
			}
			// Ignore Ctrl+key ASCII control codes (handled in WM_KEYDOWN), while allowing AltGr characters!
			ctrl := isVKDownOnThread(vkControl)
			alt := isVKDownOnThread(vkMenu)
			if ctrl && !alt {
				return 0
			}
			if clean := FilterPrintableText(string(u)); clean != "" {
				h.mu.Lock()
				cb := h.cb
				h.mu.Unlock()
				h.enqueue(func() {
					if cb.OnText != nil {
						cb.OnText(clean)
					}
				})
			}
			return 0

		case wmDestroy:
			_, _, _ = procPostQuitMessage.Call(0)
			return 0
		}
	}

	r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return r
}

func (h *winOverlayHost) pixelToLogicalOnThread(lParam uintptr) (float64, float64) {
	px, py := UnpackSignedLParamXY(lParam)
	sc := h.activeScale
	if sc < 1.0 {
		sc = 1.0
	}
	return float64(px) / sc, float64(py) / sc
}

func focusLayeredHwndOnThread(hwnd uintptr) {
	fg, _, _ := procGetForegroundWindow.Call()
	if fg == hwnd {
		_, _, _ = procSetFocus.Call(hwnd)
		return
	}
	var fgTid uintptr
	if fg != 0 {
		fgTid, _, _ = procGetWindowThreadProcessId.Call(fg, 0)
	}
	curTid, _, _ := procGetCurrentThreadId.Call()
	attached := false
	if fgTid != 0 && curTid != 0 && fgTid != curTid {
		ok, _, _ := procAttachThreadInput.Call(curTid, fgTid, 1)
		attached = ok != 0
	}
	_, _, _ = procBringWindowToTop.Call(hwnd)
	_, _, _ = procSetForegroundWindow.Call(hwnd)
	_, _, _ = procSetFocus.Call(hwnd)
	if attached {
		_, _, _ = procAttachThreadInput.Call(curTid, fgTid, 0)
	}
}

func queryMonitorScaleAndWorkArea(spawnBounds image.Rectangle) (float64, image.Rectangle) {
	cx := spawnBounds.Min.X + spawnBounds.Dx()/2
	cy := spawnBounds.Min.Y + spawnBounds.Dy()/2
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
	if scale < 1.0 {
		scale = 1.0
	}

	w := mi.RcWork
	if w.Right > w.Left && w.Bottom > w.Top {
		return scale, image.Rect(int(w.Left), int(w.Top), int(w.Right), int(w.Bottom))
	}
	return scale, spawnBounds
}

func blitLayeredPremulRGBA(hwnd uintptr, premul []byte, w, h int, x, y int32) {
	if hwnd == 0 || w <= 0 || h <= 0 || len(premul) < w*h*4 {
		return
	}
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
		BiWidth:    int32(w),  //nolint:gosec // G115: bounded overlay width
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

	dst := unsafe.Slice((*byte)(bits), w*h*4) //nolint:gosec // G103: DIB pixel buffer
	PremulRGBAToBGRA(premul, dst)

	oldObj, _, _ := procSelectObject.Call(memDC, hBmp)
	defer func() { _, _, _ = procSelectObject.Call(memDC, oldObj) }()

	ptDst := winPoint{X: x, Y: y}
	sz := winSize{Cx: int32(w), Cy: int32(h)} //nolint:gosec // G115: bounded overlay dimensions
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

func readUnicodeClipboard(hwnd uintptr) string {
	ok, _, _ := procOpenClipboard.Call(hwnd)
	if ok == 0 {
		return ""
	}
	defer func() { _, _, _ = procCloseClipboard.Call() }()

	hData, _, _ := procGetClipboardData.Call(cfUnicodeText)
	if hData == 0 {
		return ""
	}
	ptr, _, _ := procGlobalLock.Call(hData)
	if ptr == 0 {
		return ""
	}
	defer func() { _, _, _ = procGlobalUnlock.Call(hData) }()

	const maxUTF16Units = 4096
	u16 := unsafe.Slice((*uint16)(unsafe.Pointer(ptr)), maxUTF16Units) //nolint:gosec // G103: GlobalLock clipboard UTF-16 buffer
	n := 0
	for n < len(u16) && u16[n] != 0 {
		n++
	}
	return syscall.UTF16ToString(u16[:n])
}

func writeUnicodeClipboard(hwnd uintptr, text string) {
	u16, err := syscall.UTF16FromString(text)
	if err != nil {
		return
	}
	ok, _, _ := procOpenClipboard.Call(hwnd)
	if ok == 0 {
		return
	}
	defer func() { _, _, _ = procCloseClipboard.Call() }()

	_, _, _ = procEmptyClipboard.Call()
	byteLen := uintptr(len(u16) * 2)
	hMem, _, _ := procGlobalAlloc.Call(gmemMoveable, byteLen)
	if hMem == 0 {
		return
	}
	ptr, _, _ := procGlobalLock.Call(hMem)
	if ptr == 0 {
		_, _, _ = procGlobalFree.Call(hMem)
		return
	}
	dst := unsafe.Slice((*uint16)(unsafe.Pointer(ptr)), len(u16)) //nolint:gosec // G103: GlobalLock buffer
	copy(dst, u16)
	_, _, _ = procGlobalUnlock.Call(hMem)

	r, _, _ := procSetClipboardData.Call(cfUnicodeText, hMem)
	if r == 0 {
		_, _, _ = procGlobalFree.Call(hMem)
	}
}

//go:build windows

package windows

import (
	"fmt"
	"image"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/core/gate"
	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/core/keymap"
	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/native"
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")
	shcore   = syscall.NewLazyDLL("shcore.dll")

	procGetModuleHandleW         = kernel32.NewProc("GetModuleHandleW")
	procRegisterClassExW         = user32.NewProc("RegisterClassExW")
	procCreateWindowExW          = user32.NewProc("CreateWindowExW")
	procDestroyWindow            = user32.NewProc("DestroyWindow")
	procDefWindowProcW           = user32.NewProc("DefWindowProcW")
	procGetMessageW              = user32.NewProc("GetMessageW")
	procTranslateMessage         = user32.NewProc("TranslateMessage")
	procDispatchMessageW         = user32.NewProc("DispatchMessageW")
	procPostMessageW             = user32.NewProc("PostMessageW")
	procPostQuitMessage          = user32.NewProc("PostQuitMessage")
	procRegisterRawInputDevices  = user32.NewProc("RegisterRawInputDevices")
	procGetRawInputData          = user32.NewProc("GetRawInputData")
	procRegisterHotKey           = user32.NewProc("RegisterHotKey")
	procUnregisterHotKey         = user32.NewProc("UnregisterHotKey")
	procSendInput                = user32.NewProc("SendInput")
	procGetForegroundWindow      = user32.NewProc("GetForegroundWindow")
	procGetWindowThreadProcessId = user32.NewProc("GetWindowThreadProcessId")
	procGetKeyboardLayout        = user32.NewProc("GetKeyboardLayout")
	procMapVirtualKeyExW         = user32.NewProc("MapVirtualKeyExW")
	procToUnicodeEx              = user32.NewProc("ToUnicodeEx")
	procGetCursorPos             = user32.NewProc("GetCursorPos")
	procMonitorFromPoint         = user32.NewProc("MonitorFromPoint")
	procGetMonitorInfoW          = user32.NewProc("GetMonitorInfoW")
	procShowWindow               = user32.NewProc("ShowWindow")
	procUpdateLayeredWindow      = user32.NewProc("UpdateLayeredWindow")
	procGetDC                    = user32.NewProc("GetDC")
	procReleaseDC                = user32.NewProc("ReleaseDC")
	procSetWinEventHook          = user32.NewProc("SetWinEventHook")
	procUnhookWinEvent           = user32.NewProc("UnhookWinEvent")

	procCreateCompatibleDC = gdi32.NewProc("CreateCompatibleDC")
	procDeleteDC           = gdi32.NewProc("DeleteDC")
	procCreateDIBSection   = gdi32.NewProc("CreateDIBSection")
	procSelectObject       = gdi32.NewProc("SelectObject")
	procDeleteObject       = gdi32.NewProc("DeleteObject")

	procGetDpiForMonitor = shcore.NewProc("GetDpiForMonitor")
)

const (
	hwndMessage = ^uintptr(2) // (HWND)-3

	wsPopup        = 0x80000000
	wsExTopmost    = 0x00000008
	wsExToolWindow = 0x00000080
	wsExLayered    = 0x00080000
	wsExNoActivate = 0x08000000

	swHide           = 0
	swShowNoActivate = 4

	wmDestroy         = 0x0002
	wmInputLangChange = 0x0051
	wmInput           = 0x00FF
	wmHotKey          = 0x0312
	wmAppExec         = 0x8001

	ridInput       = 0x10000003
	rimTypeMouse   = 0
	rimTypeKbd     = 1
	ridevRemove    = 0x00000001
	ridevInputsink = 0x00000100

	riMouseLeftDown   = 0x0001
	riMouseRightDown  = 0x0004
	riMouseMiddleDown = 0x0010

	inputKeyboard  = 1
	keyeventfKeyUp = 0x0002

	eventSystemForeground = 0x0003
	wineventOutOfContext  = 0x0000
)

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

// Host implements native.HostAdapter using a single locked Win32 message-only window thread.
type Host struct {
	mu      sync.Mutex
	started bool
	sink    native.EventSink
	msgHwnd uintptr
	hudHwnd uintptr
	tasks   chan threadTask
	stopped chan struct{}

	// Owned strictly by the locked Win32 message thread:
	modGate          *gate.LeftModGate
	lastHKL          uintptr
	allStage1        []native.Stage1Binding
	staticStage1     map[int]keymap.ActionID
	dynamicStage1Def []native.Stage1Binding
	dynamicStage1    map[int]keymap.ActionID
	dynamicArmed     bool

	triggerEnabled bool
	triggerPreset  keymap.Stage2TriggerID
	triggerChordOn bool
	kbdSinkOn      bool

	stage2Specs []stage2Spec
	stage2Armed map[int]keymap.PhysicalKey
	hudVisible  bool
	hudRect     winRect
	fgHook      uintptr
	fgHookCb    uintptr
}

var (
	activeHostsMu sync.RWMutex
	activeHosts   = map[uintptr]*Host{}
	winClassOnce  sync.Once
	msgWndProcCb  uintptr
)

// NewHost creates a Windows native HostAdapter.
func NewHost() *Host {
	return &Host{
		modGate:       gate.New(250 * time.Millisecond),
		staticStage1:  make(map[int]keymap.ActionID),
		dynamicStage1: make(map[int]keymap.ActionID),
		stage2Specs:   defaultStage2Specs(),
		stage2Armed:   make(map[int]keymap.PhysicalKey),
	}
}

func (h *Host) Capabilities() native.Capabilities {
	return native.CapStaticStage1 | native.CapModifierTapGate | native.CapStage2TriggerChord | native.CapNonActivatingHUD
}

func (h *Host) Start(sink native.EventSink) error {
	h.mu.Lock()
	if h.started {
		h.sink = sink
		h.mu.Unlock()
		return nil
	}
	h.sink = sink
	h.tasks = make(chan threadTask, 32)
	h.stopped = make(chan struct{})
	ready := make(chan error, 1)
	h.started = true
	h.mu.Unlock()

	go h.runMessageThread(ready)
	if err := <-ready; err != nil {
		h.mu.Lock()
		h.started = false
		h.mu.Unlock()
		return err
	}
	return nil
}

func (h *Host) Stop() error {
	h.mu.Lock()
	if !h.started {
		h.mu.Unlock()
		return nil
	}
	hwnd := h.msgHwnd
	stopped := h.stopped
	h.mu.Unlock()

	_ = h.runOnThread(func() {
		h.cleanupOnThread()
		if hwnd != 0 {
			_, _, _ = procDestroyWindow.Call(hwnd)
		}
	})
	<-stopped

	h.mu.Lock()
	h.started = false
	h.msgHwnd = 0
	h.hudHwnd = 0
	h.mu.Unlock()
	return nil
}

func (h *Host) SetStage1Bindings(bindings []native.Stage1Binding) ([]native.BindingFailure, error) {
	var failures []native.BindingFailure
	err := h.runOnThread(func() {
		h.allStage1 = append([]native.Stage1Binding(nil), bindings...)
		failures = h.rebindStage1OnThread()
		h.syncForegroundHookOnThread()
	})
	return failures, err
}

func (h *Host) SetStage2Trigger(enabled bool, preset keymap.Stage2TriggerID) error {
	return h.runOnThread(func() {
		h.triggerEnabled = enabled
		h.triggerPreset = keymap.NormalizeStage2Trigger("windows", preset)
		h.rebindTriggerOnThread()
	})
}

func (h *Host) ArmStage2AndShowHUD(vm native.HUDViewModel) error {
	return h.runOnThread(func() {
		h.armStage2OnThread()
		h.hudRect = blitLayeredHUD(h.hudHwnd, vm)
		_, _, _ = procShowWindow.Call(h.hudHwnd, swShowNoActivate)
		h.hudVisible = true
		h.setMouseSinkOnThread(true)
		h.syncForegroundHookOnThread()
	})
}

func (h *Host) UpdateHUD(vm native.HUDViewModel) error {
	return h.runOnThread(func() {
		if !h.hudVisible {
			return
		}
		h.hudRect = blitLayeredHUD(h.hudHwnd, vm)
	})
}

func (h *Host) DisarmStage2AndHideHUD() error {
	return h.runOnThread(func() {
		h.disarmStage2OnThread()
		h.setMouseSinkOnThread(false)
		if h.hudHwnd != 0 {
			_, _, _ = procShowWindow.Call(h.hudHwnd, swHide)
		}
		h.hudVisible = false
		h.syncForegroundHookOnThread()
	})
}

func (h *Host) CursorAndGridLabels() (image.Point, bool, [9]string) {
	var pt winPoint
	ok, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt))) //nolint:gosec // G103: Win32 syscall ABI
	hkl := activeKeyboardLayout()
	return image.Pt(int(pt.X), int(pt.Y)), ok != 0, resolveGridLabels(hkl)
}

func (h *Host) runOnThread(fn func()) error {
	h.mu.Lock()
	if !h.started || h.msgHwnd == 0 {
		h.mu.Unlock()
		return nil
	}
	hwnd := h.msgHwnd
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

func (h *Host) runMessageThread(ready chan<- error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(h.stopped)

	hInst, _, _ := procGetModuleHandleW.Call(0)
	msgClass, _ := syscall.UTF16PtrFromString("SpicePowerHUDMsgClass")
	hudClass, _ := syscall.UTF16PtrFromString("SpicePowerHUDPillClass")

	winClassOnce.Do(func() {
		msgWndProcCb = syscall.NewCallback(hostWndProc)
		wcMsg := wndClassExW{
			CbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
			LpfnWndProc:   msgWndProcCb,
			HInstance:     hInst,
			LpszClassName: msgClass,
		}
		_, _, _ = procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wcMsg))) //nolint:gosec // G103: Win32 syscall ABI

		wcHUD := wndClassExW{
			CbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
			LpfnWndProc:   procDefWindowProcW.Addr(),
			HInstance:     hInst,
			LpszClassName: hudClass,
		}
		_, _, _ = procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wcHUD))) //nolint:gosec // G103: Win32 syscall ABI
	})

	msgHwnd, _, err := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(msgClass)), //nolint:gosec // G103: Win32 syscall ABI
		0, 0, 0, 0, 0, 0,
		hwndMessage, 0, hInst, 0,
	)
	if msgHwnd == 0 {
		ready <- fmt.Errorf("CreateWindowExW(HWND_MESSAGE) failed: %w", err)
		return
	}

	hudHwnd, _, err := procCreateWindowExW.Call(
		wsExNoActivate|wsExTopmost|wsExToolWindow|wsExLayered,
		uintptr(unsafe.Pointer(hudClass)), //nolint:gosec // G103: Win32 syscall ABI
		0, wsPopup,
		0, 0, 348, 60,
		0, 0, hInst, 0,
	)
	if hudHwnd == 0 {
		_, _, _ = procDestroyWindow.Call(msgHwnd)
		ready <- fmt.Errorf("CreateWindowExW(HUD) failed: %w", err)
		return
	}

	h.mu.Lock()
	h.msgHwnd = msgHwnd
	h.hudHwnd = hudHwnd
	h.mu.Unlock()

	activeHostsMu.Lock()
	activeHosts[msgHwnd] = h
	activeHostsMu.Unlock()

	defer func() {
		activeHostsMu.Lock()
		delete(activeHosts, msgHwnd)
		activeHostsMu.Unlock()
		if hudHwnd != 0 {
			_, _, _ = procDestroyWindow.Call(hudHwnd)
		}
	}()

	ready <- nil

	var m winMsg
	for {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0) //nolint:gosec // G103: Win32 syscall ABI
		if int32(ret) <= 0 {                                                    //nolint:gosec // G115: GetMessageW returns -1/0/1
			break
		}
		_, _, _ = procTranslateMessage.Call(uintptr(unsafe.Pointer(&m))) //nolint:gosec // G103: Win32 syscall ABI
		_, _, _ = procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m))) //nolint:gosec // G103: Win32 syscall ABI
	}
}

func (h *Host) drainTasksOnThread() {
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

func (h *Host) rebindStage1OnThread() []native.BindingFailure {
	for id := range h.staticStage1 {
		_, _, _ = procUnregisterHotKey.Call(h.msgHwnd, uintptr(id)) //nolint:gosec // G115: bounded hotkey ID
	}
	clear(h.staticStage1)
	h.disarmDynamicStage1OnThread()

	hkl := activeKeyboardLayout()
	h.lastHKL = hkl
	staticSet, dynamicSet := partitionStage1ByAltGr(h.allStage1, func(vk uint16) bool {
		return probeAltGrVK(hkl, vk)
	})
	h.dynamicStage1Def = dynamicSet

	var failures []native.BindingFailure
	for i, b := range staticSet {
		id := hotkeyIDStage1Base + i
		ok, _, _ := procRegisterHotKey.Call(
			h.msgHwnd,
			uintptr(id), //nolint:gosec // G115: bounded hotkey ID
			uintptr(modCtrl|modAlt|modNoRepeat),
			uintptr(b.WinVK),
		)
		if ok != 0 {
			h.staticStage1[id] = b.Action
		} else {
			failures = append(failures, native.BindingFailure{Action: b.Action, Reason: "hotkey already registered"})
		}
	}

	// Ensure keyboard raw-input sink is active if either tap gate OR AltGr-colliding dynamic Stage 1 needs it
	h.syncKeyboardSinkOnThread()
	return failures
}

func (h *Host) armDynamicStage1OnThread() {
	if h.dynamicArmed || len(h.dynamicStage1Def) == 0 {
		return
	}
	for i, b := range h.dynamicStage1Def {
		id := hotkeyIDStage1DynBase + i
		ok, _, _ := procRegisterHotKey.Call(
			h.msgHwnd,
			uintptr(id), //nolint:gosec // G115: bounded hotkey ID
			uintptr(modCtrl|modAlt|modNoRepeat),
			uintptr(b.WinVK),
		)
		if ok != 0 {
			h.dynamicStage1[id] = b.Action
		}
	}
	h.dynamicArmed = true
}

func (h *Host) disarmDynamicStage1OnThread() {
	if !h.dynamicArmed && len(h.dynamicStage1) == 0 {
		return
	}
	for id := range h.dynamicStage1 {
		_, _, _ = procUnregisterHotKey.Call(h.msgHwnd, uintptr(id)) //nolint:gosec // G115: bounded hotkey ID
	}
	clear(h.dynamicStage1)
	h.dynamicArmed = false
}

func (h *Host) rebindTriggerOnThread() {
	if h.triggerChordOn {
		_, _, _ = procUnregisterHotKey.Call(h.msgHwnd, hotkeyIDStage2Trigger)
		h.triggerChordOn = false
	}
	if h.triggerEnabled {
		if mods, vk, isChord := stage2ChordForPreset(h.triggerPreset); isChord {
			ok, _, _ := procRegisterHotKey.Call(h.msgHwnd, hotkeyIDStage2Trigger, uintptr(mods), uintptr(vk))
			h.triggerChordOn = ok != 0
		}
	}
	h.modGate.Reset()
	h.syncKeyboardSinkOnThread()
}

func (h *Host) syncKeyboardSinkOnThread() {
	needKbd := (h.triggerEnabled && h.triggerPreset == keymap.TriggerLeftModsTap) || len(h.dynamicStage1Def) > 0
	if needKbd == h.kbdSinkOn {
		return
	}
	flags := uint32(ridevInputsink)
	target := h.msgHwnd
	if !needKbd {
		flags = ridevRemove
		target = 0
	}
	dev := rawInputDevice{UsUsagePage: 0x01, UsUsage: 0x06, DwFlags: flags, HwndTarget: target}
	ok, _, _ := procRegisterRawInputDevices.Call(
		uintptr(unsafe.Pointer(&dev)), //nolint:gosec // G103: Win32 syscall ABI
		1,
		unsafe.Sizeof(dev),
	)
	if ok != 0 {
		h.kbdSinkOn = needKbd
	}
}

func (h *Host) setMouseSinkOnThread(enable bool) {
	flags := uint32(ridevInputsink)
	target := h.msgHwnd
	if !enable {
		flags = ridevRemove
		target = 0
	}
	dev := rawInputDevice{UsUsagePage: 0x01, UsUsage: 0x02, DwFlags: flags, HwndTarget: target}
	_, _, _ = procRegisterRawInputDevices.Call(
		uintptr(unsafe.Pointer(&dev)), //nolint:gosec // G103: Win32 syscall ABI
		1,
		unsafe.Sizeof(dev),
	)
}

func (h *Host) refreshStage1IfLayoutChangedOnThread() {
	if len(h.allStage1) == 0 {
		return
	}
	if hkl := activeKeyboardLayout(); hkl != 0 && hkl != h.lastHKL {
		_ = h.rebindStage1OnThread()
	}
}

func (h *Host) syncForegroundHookOnThread() {
	enable := h.hudVisible || len(h.allStage1) > 0
	if !enable {
		if h.fgHook != 0 {
			_, _, _ = procUnhookWinEvent.Call(h.fgHook)
			h.fgHook = 0
		}
		return
	}
	if h.fgHook != 0 {
		return
	}
	if h.fgHookCb == 0 {
		h.fgHookCb = syscall.NewCallback(func(hook, event, hwnd uintptr, idObj, idChild int32, thread, timeMs uint32) uintptr {
			h.refreshStage1IfLayoutChangedOnThread()
			if h.hudVisible && hwnd != h.hudHwnd && hwnd != h.msgHwnd {
				if sink := h.getSink(); sink != nil {
					go sink.OnAppFocusChanged()
				}
			}
			return 0
		})
	}
	h.fgHook, _, _ = procSetWinEventHook.Call(
		eventSystemForeground, eventSystemForeground,
		0, h.fgHookCb, 0, 0, wineventOutOfContext,
	)
}

func (h *Host) armStage2OnThread() {
	h.disarmStage2OnThread()
	hkl := activeKeyboardLayout()
	for _, spec := range h.stage2Specs {
		vk := spec.vk
		if spec.scanCode != 0 {
			r, _, _ := procMapVirtualKeyExW.Call(uintptr(spec.scanCode), mapvkVscToVkEx, hkl)
			vk = uint32(r) //nolint:gosec // G115: Win32 VK fits in uint32
			if vk == 0 {
				continue
			}
		}
		ok, _, _ := procRegisterHotKey.Call(
			h.msgHwnd,
			uintptr(spec.id), //nolint:gosec // G115: bounded hotkey ID
			uintptr(spec.mods|modNoRepeat),
			uintptr(vk),
		)
		if ok != 0 {
			h.stage2Armed[spec.id] = spec.key
		}
	}
}

func (h *Host) disarmStage2OnThread() {
	for id := range h.stage2Armed {
		_, _, _ = procUnregisterHotKey.Call(h.msgHwnd, uintptr(id)) //nolint:gosec // G115: bounded hotkey ID
	}
	clear(h.stage2Armed)
}

func (h *Host) cleanupOnThread() {
	h.disarmStage2OnThread()
	h.disarmDynamicStage1OnThread()
	for id := range h.staticStage1 {
		_, _, _ = procUnregisterHotKey.Call(h.msgHwnd, uintptr(id)) //nolint:gosec // G115: bounded hotkey ID
	}
	clear(h.staticStage1)
	if h.triggerChordOn {
		_, _, _ = procUnregisterHotKey.Call(h.msgHwnd, hotkeyIDStage2Trigger)
		h.triggerChordOn = false
	}
	h.setMouseSinkOnThread(false)
	h.allStage1 = nil
	h.hudVisible = false
	h.syncForegroundHookOnThread()
	h.triggerEnabled = false
	h.dynamicStage1Def = nil
	h.syncKeyboardSinkOnThread()
	if h.hudHwnd != 0 {
		_, _, _ = procShowWindow.Call(h.hudHwnd, swHide)
	}
}

func (h *Host) getSink() native.EventSink {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.sink
}

func pulseMenuSuppressorWin() {
	in := winINPUT{
		Type: inputKeyboard,
		Ki: winKeybdInput{
			WVk:     vkNoName,
			DwFlags: keyeventfKeyUp,
		},
	}
	_, _, _ = procSendInput.Call(
		1,
		uintptr(unsafe.Pointer(&in)), //nolint:gosec // G103: Win32 syscall ABI
		unsafe.Sizeof(in),
	)
}

func (h *Host) handleRawInputOnThread(lParam uintptr) {
	var size uint32
	_, _, _ = procGetRawInputData.Call(
		lParam, ridInput, 0,
		uintptr(unsafe.Pointer(&size)), //nolint:gosec // G103: Win32 syscall ABI
		unsafe.Sizeof(rawInputHeader{}),
	)
	if size == 0 || size > 256 {
		return
	}
	var buf [256]byte
	r, _, _ := procGetRawInputData.Call(
		lParam, ridInput,
		uintptr(unsafe.Pointer(&buf[0])), //nolint:gosec // G103: Win32 syscall ABI
		uintptr(unsafe.Pointer(&size)),   //nolint:gosec // G103: Win32 syscall ABI
		unsafe.Sizeof(rawInputHeader{}),
	)
	if int32(r) <= 0 { //nolint:gosec // G115: GetRawInputData returns -1 on error
		return
	}
	hdr := (*rawInputHeader)(unsafe.Pointer(&buf[0])) //nolint:gosec // G103: Win32 RAWINPUT buffer

	if hdr.DwType == rimTypeMouse && h.hudVisible {
		rm := (*rawMouse)(unsafe.Pointer(&buf[unsafe.Sizeof(rawInputHeader{})])) //nolint:gosec // G103: Win32 RAWMOUSE offset
		if rm.UsButtonFlags&(riMouseLeftDown|riMouseRightDown|riMouseMiddleDown) != 0 {
			var pt winPoint
			_, _, _ = procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt))) //nolint:gosec // G103: Win32 syscall ABI
			inside := pt.X >= h.hudRect.Left && pt.X <= h.hudRect.Right && pt.Y >= h.hudRect.Top && pt.Y <= h.hudRect.Bottom
			if !inside {
				if sink := h.getSink(); sink != nil {
					go sink.OnOutsideClick()
				}
			}
		}
		return
	}

	if hdr.DwType != rimTypeKbd {
		return
	}
	kbd := (*rawKeyboard)(unsafe.Pointer(&buf[unsafe.Sizeof(rawInputHeader{})])) //nolint:gosec // G103: Win32 RAWKEYBOARD offset
	now := time.Now()
	var eff gate.Effect
	switch classifyRawKeyboard(kbd.MakeCode, kbd.Flags, kbd.VKey) {
	case rawLeftCtrlDown:
		h.refreshStage1IfLayoutChangedOnThread()
		eff = h.modGate.OnLeftMod1Down(now)
	case rawLeftCtrlUp:
		eff = h.modGate.OnLeftMod1Up(now)
	case rawLeftAltDown:
		h.refreshStage1IfLayoutChangedOnThread()
		eff = h.modGate.OnLeftMod2Down(now)
	case rawLeftAltUp:
		eff = h.modGate.OnLeftMod2Up(now)
	case rawRightModDown:
		h.refreshStage1IfLayoutChangedOnThread()
		h.modGate.OnRightModDown()
	case rawOtherKeyDown:
		h.modGate.OnOtherKeyDown()
	default:
		return
	}

	// Dynamically arm AltGr-colliding Stage 1 letters ONLY while physical Left Ctrl+Alt are held
	if h.modGate.IsBothHeld() {
		h.armDynamicStage1OnThread()
	} else {
		h.disarmDynamicStage1OnThread()
	}

	switch eff {
	case gate.EffectPulseMenuSuppressor:
		// Pulse VK_NONAME (0xE8) IMMEDIATELY while both left modifiers are held to stop SC_KEYMENU
		if h.triggerEnabled && h.triggerPreset == keymap.TriggerLeftModsTap {
			pulseMenuSuppressorWin()
		}
	case gate.EffectCleanTap:
		if h.triggerEnabled && h.triggerPreset == keymap.TriggerLeftModsTap {
			if sink := h.getSink(); sink != nil {
				go sink.OnStage2Trigger()
			}
		}
	}
}

func (h *Host) handleHotKeyOnThread(id int) {
	sink := h.getSink()
	if sink == nil {
		return
	}
	if id == hotkeyIDStage2Trigger {
		go sink.OnStage2Trigger()
		return
	}
	if act, ok := h.staticStage1[id]; ok {
		h.modGate.NotifyStage1Fired()
		go sink.OnStage1Action(act)
		return
	}
	if act, ok := h.dynamicStage1[id]; ok {
		h.modGate.NotifyStage1Fired()
		go sink.OnStage1Action(act)
		return
	}
	if k, ok := h.stage2Armed[id]; ok {
		go sink.OnStage2Key(k)
	}
}

func hostWndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	activeHostsMu.RLock()
	h := activeHosts[hwnd]
	activeHostsMu.RUnlock()

	if h != nil {
		switch msg {
		case wmAppExec:
			h.drainTasksOnThread()
			return 0
		case wmInput:
			h.handleRawInputOnThread(lParam)
			return 0
		case wmHotKey:
			h.handleHotKeyOnThread(int(wParam)) //nolint:gosec // G115: bounded hotkey ID
			return 0
		case wmInputLangChange:
			_ = h.rebindStage1OnThread()
			return 0
		case wmDestroy:
			_, _, _ = procPostQuitMessage.Call(0)
			return 0
		}
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return r
}

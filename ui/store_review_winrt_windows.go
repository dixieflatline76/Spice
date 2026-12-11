//go:build windows

package ui

import (
	"errors"
	"fmt"
	"runtime"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	roInitMultithreaded = 1
	rpcEChangedMode     = 0x80010106

	winrtAsyncStatusStarted   int32 = 0
	winrtAsyncStatusCompleted int32 = 1

	storeReviewStatusSucceeded      int32 = 0
	storeReviewStatusCanceledByUser int32 = 1
)

var (
	modCombase              = windows.NewLazySystemDLL("combase.dll")
	procRoInitialize        = modCombase.NewProc("RoInitialize")
	procRoUninitialize      = modCombase.NewProc("RoUninitialize")
	procWindowsCreateString = modCombase.NewProc("WindowsCreateString")
	procWindowsDeleteString = modCombase.NewProc("WindowsDeleteString")
	procRoGetActivationFact = modCombase.NewProc("RoGetActivationFactory")
	modReviewUser32         = windows.NewLazySystemDLL("user32.dll")
	procReviewIsWindow      = modReviewUser32.NewProc("IsWindow")
)

type winrtGUID struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

var (
	// IID_IStoreContextStatics: {9C06EE5F-15C0-4E72-9330-D6191CEBD19C}
	iidIStoreContextStatics = winrtGUID{0x9c06ee5f, 0x15c0, 0x4e72, [8]byte{0x93, 0x30, 0xd6, 0x19, 0x1c, 0xeb, 0xd1, 0x9c}}
	// IID_IInitializeWithWindow: {3E68D4BD-7135-4D10-8018-9FB6D9F33FA1}
	iidIInitializeWithWindow = winrtGUID{0x3e68d4bd, 0x7135, 0x4d10, [8]byte{0x80, 0x18, 0x9f, 0xb6, 0xd9, 0xf3, 0x3f, 0xa1}}
	// IID_IStoreContext4: {AF9C6F69-BEA1-4BF4-8E74-AE03E206C6B0}
	iidIStoreContext4 = winrtGUID{0xaf9c6f69, 0xbea1, 0x4bf4, [8]byte{0x8e, 0x74, 0xae, 0x03, 0xe2, 0x06, 0xc6, 0xb0}}
	// IID_IAsyncInfo: {00000036-0000-0000-C000-000000000046}
	iidIAsyncInfo = winrtGUID{0x00000036, 0x0000, 0x0000, [8]byte{0xc0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
)

type comUnknownVtbl struct {
	QueryInterface uintptr
	AddRef         uintptr
	Release        uintptr
}

type comUnknown struct {
	lpVtbl *comUnknownVtbl
}

type storeContextStaticsVtbl struct {
	QueryInterface      uintptr
	AddRef              uintptr
	Release             uintptr
	GetIids             uintptr
	GetRuntimeClassName uintptr
	GetTrustLevel       uintptr
	GetDefault          uintptr
	GetForUser          uintptr
}

type storeContextStatics struct {
	lpVtbl *storeContextStaticsVtbl
}

type initializeWithWindowVtbl struct {
	QueryInterface uintptr
	AddRef         uintptr
	Release        uintptr
	Initialize     uintptr
}

type initializeWithWindow struct {
	lpVtbl *initializeWithWindowVtbl
}

type storeContext4Vtbl struct {
	QueryInterface                                   uintptr
	AddRef                                           uintptr
	Release                                          uintptr
	GetIids                                          uintptr
	GetRuntimeClassName                              uintptr
	GetTrustLevel                                    uintptr
	RequestRateAndReviewAppAsync                     uintptr
	SetInstallOrderForAssociatedStoreQueueItemsAsync uintptr
}

type storeContext4 struct {
	lpVtbl *storeContext4Vtbl
}

type asyncOpRateReviewVtbl struct {
	QueryInterface      uintptr
	AddRef              uintptr
	Release             uintptr
	GetIids             uintptr
	GetRuntimeClassName uintptr
	GetTrustLevel       uintptr
	PutCompleted        uintptr
	GetCompleted        uintptr
	GetResults          uintptr
}

type asyncOpRateReview struct {
	lpVtbl *asyncOpRateReviewVtbl
}

type asyncInfoVtbl struct {
	QueryInterface      uintptr
	AddRef              uintptr
	Release             uintptr
	GetIids             uintptr
	GetRuntimeClassName uintptr
	GetTrustLevel       uintptr
	GetID               uintptr
	GetStatus           uintptr
	GetErrorCode        uintptr
	Cancel              uintptr
	Close               uintptr
}

type asyncInfo struct {
	lpVtbl *asyncInfoVtbl
}

type storeRateAndReviewResultVtbl struct {
	QueryInterface      uintptr
	AddRef              uintptr
	Release             uintptr
	GetIids             uintptr
	GetRuntimeClassName uintptr
	GetTrustLevel       uintptr
	GetExtendedError    uintptr
	GetExtendedJSONData uintptr
	GetWasUpdated       uintptr
	GetStatus           uintptr
}

type storeRateAndReviewResult struct {
	lpVtbl *storeRateAndReviewResultVtbl
}

func hrSucceeded(hr uintptr) bool {
	return (hr & 0x80000000) == 0
}

func hrHex(hr uintptr) uint64 {
	return uint64(hr) & 0xFFFFFFFF
}

func createWinRTHString(s string) (uintptr, error) {
	u16 := utf16.Encode([]rune(s))
	var ptr *uint16
	if len(u16) > 0 {
		ptr = &u16[0]
	}
	var hs uintptr
	hr, _, _ := procWindowsCreateString.Call(
		uintptr(unsafe.Pointer(ptr)), //nolint:gosec // G103: WinRT HSTRING ABI
		uintptr(len(u16)),
		uintptr(unsafe.Pointer(&hs)), //nolint:gosec // G103: WinRT HSTRING ABI
	)
	if !hrSucceeded(hr) {
		return 0, fmt.Errorf("WindowsCreateString failed: 0x%08X", hrHex(hr))
	}
	return hs, nil
}

func deleteWinRTHString(hs uintptr) {
	if hs != 0 {
		_, _, _ = procWindowsDeleteString.Call(hs)
	}
}

func releaseCOMPtr(self uintptr, releaseFn uintptr) {
	if self != 0 && releaseFn != 0 {
		_, _, _ = syscall.SyscallN(releaseFn, self)
	}
}

// winrtRequestStoreRateAndReview invokes Windows.Services.Store.StoreContext.RequestRateAndReviewAppAsync
// parented to hwnd via IInitializeWithWindow::Initialize(hwnd).
// Returns shownOrDismissed=true only when the native Store rating dialog actually displayed to the user
// (Succeeded or CanceledByUser); transient network or unassociated-package errors return false, err.
func winrtRequestStoreRateAndReview(hwnd uintptr) (bool, error) {
	if hwnd == 0 {
		return false, errors.New("missing owner HWND for StoreContext")
	}
	isWin, _, _ := procReviewIsWindow.Call(hwnd)
	if isWin == 0 {
		return false, fmt.Errorf("invalid owner HWND 0x%X", hwnd)
	}

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	hr, _, _ := procRoInitialize.Call(roInitMultithreaded)
	if hrSucceeded(hr) {
		defer func() { _, _, _ = procRoUninitialize.Call() }()
	} else if hrHex(hr) != rpcEChangedMode {
		return false, fmt.Errorf("RoInitialize failed: 0x%08X", hrHex(hr))
	}

	hClass, err := createWinRTHString("Windows.Services.Store.StoreContext")
	if err != nil {
		return false, err
	}
	defer deleteWinRTHString(hClass)

	var statics *storeContextStatics
	hr, _, _ = procRoGetActivationFact.Call(
		hClass,
		uintptr(unsafe.Pointer(&iidIStoreContextStatics)), //nolint:gosec // G103: WinRT COM ABI
		uintptr(unsafe.Pointer(&statics)),                 //nolint:gosec // G103: WinRT COM ABI
	)
	if !hrSucceeded(hr) || statics == nil || statics.lpVtbl == nil {
		return false, fmt.Errorf("RoGetActivationFactory(StoreContext) failed: 0x%08X", hrHex(hr))
	}
	defer releaseCOMPtr(uintptr(unsafe.Pointer(statics)), statics.lpVtbl.Release) //nolint:gosec // G103: WinRT COM ABI

	var storeCtx *comUnknown
	hr, _, _ = syscall.SyscallN(
		statics.lpVtbl.GetDefault,
		uintptr(unsafe.Pointer(statics)),   //nolint:gosec // G103: WinRT COM ABI
		uintptr(unsafe.Pointer(&storeCtx)), //nolint:gosec // G103: WinRT COM ABI
	)
	if !hrSucceeded(hr) || storeCtx == nil || storeCtx.lpVtbl == nil {
		return false, fmt.Errorf("IStoreContextStatics::GetDefault failed: 0x%08X", hrHex(hr))
	}
	defer releaseCOMPtr(uintptr(unsafe.Pointer(storeCtx)), storeCtx.lpVtbl.Release) //nolint:gosec // G103: WinRT COM ABI

	var initWin *initializeWithWindow
	hr, _, _ = syscall.SyscallN(
		storeCtx.lpVtbl.QueryInterface,
		uintptr(unsafe.Pointer(storeCtx)),                  //nolint:gosec // G103: WinRT COM ABI
		uintptr(unsafe.Pointer(&iidIInitializeWithWindow)), //nolint:gosec // G103: WinRT COM ABI
		uintptr(unsafe.Pointer(&initWin)),                  //nolint:gosec // G103: WinRT COM ABI
	)
	if !hrSucceeded(hr) || initWin == nil || initWin.lpVtbl == nil {
		return false, fmt.Errorf("QueryInterface(IInitializeWithWindow) failed: 0x%08X", hrHex(hr))
	}
	defer releaseCOMPtr(uintptr(unsafe.Pointer(initWin)), initWin.lpVtbl.Release) //nolint:gosec // G103: WinRT COM ABI

	hr, _, _ = syscall.SyscallN(
		initWin.lpVtbl.Initialize,
		uintptr(unsafe.Pointer(initWin)), //nolint:gosec // G103: WinRT COM ABI
		hwnd,
	)
	if !hrSucceeded(hr) {
		return false, fmt.Errorf("IInitializeWithWindow::Initialize failed: 0x%08X", hrHex(hr))
	}

	var ctx4 *storeContext4
	hr, _, _ = syscall.SyscallN(
		storeCtx.lpVtbl.QueryInterface,
		uintptr(unsafe.Pointer(storeCtx)),           //nolint:gosec // G103: WinRT COM ABI
		uintptr(unsafe.Pointer(&iidIStoreContext4)), //nolint:gosec // G103: WinRT COM ABI
		uintptr(unsafe.Pointer(&ctx4)),              //nolint:gosec // G103: WinRT COM ABI
	)
	if !hrSucceeded(hr) || ctx4 == nil || ctx4.lpVtbl == nil {
		return false, fmt.Errorf("QueryInterface(IStoreContext4) failed: 0x%08X", hrHex(hr))
	}
	defer releaseCOMPtr(uintptr(unsafe.Pointer(ctx4)), ctx4.lpVtbl.Release) //nolint:gosec // G103: WinRT COM ABI

	var asyncOp *asyncOpRateReview
	hr, _, _ = syscall.SyscallN(
		ctx4.lpVtbl.RequestRateAndReviewAppAsync,
		uintptr(unsafe.Pointer(ctx4)),     //nolint:gosec // G103: WinRT COM ABI
		uintptr(unsafe.Pointer(&asyncOp)), //nolint:gosec // G103: WinRT COM ABI
	)
	if !hrSucceeded(hr) || asyncOp == nil || asyncOp.lpVtbl == nil {
		return false, fmt.Errorf("RequestRateAndReviewAppAsync failed: 0x%08X", hrHex(hr))
	}
	defer releaseCOMPtr(uintptr(unsafe.Pointer(asyncOp)), asyncOp.lpVtbl.Release) //nolint:gosec // G103: WinRT COM ABI

	var info *asyncInfo
	hr, _, _ = syscall.SyscallN(
		asyncOp.lpVtbl.QueryInterface,
		uintptr(unsafe.Pointer(asyncOp)),        //nolint:gosec // G103: WinRT COM ABI
		uintptr(unsafe.Pointer(&iidIAsyncInfo)), //nolint:gosec // G103: WinRT COM ABI
		uintptr(unsafe.Pointer(&info)),          //nolint:gosec // G103: WinRT COM ABI
	)
	if !hrSucceeded(hr) || info == nil || info.lpVtbl == nil {
		return false, fmt.Errorf("QueryInterface(IAsyncInfo) failed: 0x%08X", hrHex(hr))
	}
	defer func() {
		_, _, _ = syscall.SyscallN(info.lpVtbl.Close, uintptr(unsafe.Pointer(info))) //nolint:gosec // G103: WinRT COM ABI
		releaseCOMPtr(uintptr(unsafe.Pointer(info)), info.lpVtbl.Release)            //nolint:gosec // G103: WinRT COM ABI
	}()

	deadline := time.Now().Add(2 * time.Minute)
	status := winrtAsyncStatusStarted
	for time.Now().Before(deadline) {
		hr, _, _ = syscall.SyscallN(
			info.lpVtbl.GetStatus,
			uintptr(unsafe.Pointer(info)),    //nolint:gosec // G103: WinRT COM ABI
			uintptr(unsafe.Pointer(&status)), //nolint:gosec // G103: WinRT COM ABI
		)
		if !hrSucceeded(hr) {
			return false, fmt.Errorf("IAsyncInfo::get_Status failed: 0x%08X", hrHex(hr))
		}
		if status != winrtAsyncStatusStarted {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if status != winrtAsyncStatusCompleted {
		return false, fmt.Errorf("RequestRateAndReviewAppAsync finished with async status %d", status)
	}

	var result *storeRateAndReviewResult
	hr, _, _ = syscall.SyscallN(
		asyncOp.lpVtbl.GetResults,
		uintptr(unsafe.Pointer(asyncOp)), //nolint:gosec // G103: WinRT COM ABI
		uintptr(unsafe.Pointer(&result)), //nolint:gosec // G103: WinRT COM ABI
	)
	if !hrSucceeded(hr) || result == nil || result.lpVtbl == nil {
		return false, fmt.Errorf("IAsyncOperation::GetResults failed: 0x%08X", hrHex(hr))
	}
	defer releaseCOMPtr(uintptr(unsafe.Pointer(result)), result.lpVtbl.Release) //nolint:gosec // G103: WinRT COM ABI

	var reviewStatus int32 = -1
	hr, _, _ = syscall.SyscallN(
		result.lpVtbl.GetStatus,
		uintptr(unsafe.Pointer(result)),        //nolint:gosec // G103: WinRT COM ABI
		uintptr(unsafe.Pointer(&reviewStatus)), //nolint:gosec // G103: WinRT COM ABI
	)
	if !hrSucceeded(hr) {
		return false, fmt.Errorf("IStoreRateAndReviewResult::get_Status failed: 0x%08X", hrHex(hr))
	}

	switch reviewStatus {
	case storeReviewStatusSucceeded, storeReviewStatusCanceledByUser:
		return true, nil
	default:
		return false, fmt.Errorf("StoreRateAndReviewStatus=%d", reviewStatus)
	}
}

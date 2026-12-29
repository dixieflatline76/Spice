---
name: spice-native-os-and-cgo
description: >-
  Native macOS CGo / Objective-C / AppKit / Carbon rules and Windows Win32
  message-thread, keyboard-layout, Raw Input, and DPI rules for Spice.
  Activate this skill whenever creating or modifying *_darwin.go, *_windows.go,
  .m/.h CGo files, pkg/hotkey/, pkg/activity/, pkg/sysinfo/, ui/darwin.go,
  pkg/wallpaper/macos.go, or pkg/wallpaper/windows.go.
---

# Spice Native OS, Win32 & Darwin CGo Skill

Use this guide whenever writing or reviewing platform-specific macOS (`darwin && cgo`, `.m`/`.h`) or Windows (`windows`, Win32 `syscall`) code in Spice.

---

## 1. Thin Native Shells & Cross-OS Testability

1. **Extract Pure-Go Decision & Routing Logic**:
   - Keep `//go:build darwin && cgo`, `.m`, and `//go:build windows` files strictly as thin OS syscall/framework shells.
   - Put callback routing, keycode/coordinate math, state machines, and fallback chains into **untagged pure-Go files** (e.g., `pkg/hotkey/native/darwin/logic.go` or `pkg/activity/activity.go`) behind small interfaces so `go test -race ./...` exercises them on **every** host OS.
2. **Never Forget Uncompiled Cross-OS Code**:
   - When authoring or editing `*_darwin.*` / `.m` files on Windows (or `*_windows.go` on macOS), neither `go test` nor `golangci-lint` compiles the other OS's native files.
   - Audit every C/ObjC signature, header include, `#cgo` flag, and memory rule carefully, and state clearly in your summary when native code for the other OS still requires its first compile + smoke test on that machine.

---

## 2. macOS CGo, Objective-C, AppKit & App Sandbox Rules

1. **Explicit `#cgo CFLAGS` & ARC vs. MRR Discipline**:
   - For ARC-managed Objective-C packages (recommended for new CGo packages with `.m` files), always specify **both** `-x objective-c` and `-fobjc-arc` in the `.go` CGo preamble:
     ```go
     /*
     #cgo CFLAGS: -x objective-c -fobjc-arc
     #cgo LDFLAGS: -framework Cocoa -framework Carbon -framework CoreGraphics
     */
     import "C"
     ```
     *(Omitting `-x objective-c` while passing `-fobjc-arc` causes `clang` to fail on CGo's generated `.c` wrapper files; omitting `-fobjc-arc` silently compiles `.m` files as Manual Retain-Release and leaks every Objective-C object or fails on `__bridge` casts!)*
   - For legacy non-ARC (MRR) files (`pkg/wallpaper/wallpaper_native_darwin.m`, `ui/darwin.go`), use standard C Toll-Free Bridging casts (`(CFDictionaryRef)`, `(NSString *)`, `(NSDictionary *)`) — never `__bridge` — and balance every allocation manually.
   - Regardless of ARC, always balance CoreFoundation `Create` / `Copy` functions (`CGImageCreate`, `CGDataProviderCreate*`, `CGColorSpaceCreate*`, `CGEventCreate`, `TISCopy*`, `CGDisplayCopy*`) with `CFRelease` / `CGImageRelease`.

2. **Mandatory `@autoreleasepool` on Go Threads & GCD Blocks**:
   - Go goroutines run on OS threads that have **no** Cocoa `NSRunLoop` autorelease pool. Any Objective-C call (`[NSData dataWithBytes:...]`, `[NSString ...]`, `NSImage`) made on a Go thread without `@autoreleasepool` leaks permanently (especially fatal on `10 Hz` HUD timers or polling loops).
   - Wrap **every** C entry point callable from Go AND **every** `dispatch_async` / `dispatch_sync` block body in `@autoreleasepool { ... }`.

3. **Never Hold a Go Mutex Across `dispatch_sync(dispatch_get_main_queue(), ...)`**:
   - Holding any Go `sync.Mutex` while waiting synchronously on the Cocoa main thread deadlocks the app whenever the Cocoa main thread simultaneously fires a Carbon hotkey, `NSWindowDelegate`, `NSWorkspace` notification, or Fyne UI button callback that tries to acquire that same Go mutex.
   - **Required Pattern**:
     - Store callback sinks and lookup maps in lock-free atomics (`atomic.Pointer`) so **all** main-thread `//export` C-to-Go callbacks execute with **zero** mutex acquisitions (see `hotkeyRouter` in `pkg/hotkey/native/darwin/logic.go`).
     - **Disjoint UI-Scheduler Lock (`schedMu` != `svcMu`)**: When a Fyne/Cocoa UI button callback (such as Preferences **Apply Changes** calling `hotkey.StartListeners`) schedules a debounced background reload that ultimately calls `dispatch_sync(main_queue)`, the UI-callable function **must never acquire the worker's `svcMu`**. Guard the debounce timer/sequence counter with a dedicated leaf `schedMu` (never nested with `svcMu`) so clicking **Apply Changes** on the main thread while a reload is mid-flight can never deadlock (`pkg/hotkey/hotkey_active.go`).
     - Write `-race` unit tests at **both** the router and service layers where a background reload blocks inside a simulated main-thread call while a concurrent goroutine fires main-thread callbacks AND calls `StartListeners`, asserting zero deadlock (`pkg/hotkey/native/darwin/logic_test.go`, `pkg/hotkey/service_test.go`).
     - Use `dispatch_async(dispatch_get_main_queue(), ...)` for teardown (`Stop` / `Shutdown` / `HideHUD`) so shutdown never hangs on a stopping Cocoa run loop.
     - **Headless `go test` Main-Queue Hermeticity (`testing.Testing()`)**: Under `go test` (including Fyne `test.NewApp()`), Go's `testing.runTests` holds OS Thread 0 without running `[NSApp run]` or pumping `dispatch_get_main_queue()`, so any CGo `dispatch_sync(dispatch_get_main_queue(), ...)` call will block forever until the 10m `go test` timeout. Any cross-package entry point whose production adapter dispatches synchronously to the Cocoa main queue (such as `hotkey.StartListeners` in `pkg/hotkey/hotkey_active.go`) **must** engage an in-memory fake/mock adapter automatically when `testing.Testing() == true` (mirroring `initKeyringForEnvironment(testing.Testing())` in `pkg/wallpaper/config.go`).

4. **Dock-Less (`LSUIElement` / `Accessory`) & Non-Activating `NSPanel` Overlays**:
   - Spice runs as a menu-bar accessory (`NSApplicationActivationPolicyAccessory`) with **no Dock icon** unless a foreground window (`Preferences`, `About`, `Tune Image`, `EULA`, `Splash`) is open via `ui/window_lifecycle.go` (`beginForegroundWindow` / `endForegroundWindow`).
   - Background transitions (`ui/darwin.go`) must call `[NSApp setActivationPolicy:NSApplicationActivationPolicyAccessory]` + `[NSApp deactivate]` on the main queue — **never** `activateIgnoringOtherApps:YES` when hiding.
   - Non-activating HUD overlays (`pkg/hotkey/native/darwin/hud_darwin.m`) must subclass `NSPanel`, pass `NSWindowStyleMaskBorderless | NSWindowStyleMaskNonactivatingPanel` **at `initWithContentRect:` time**, show via `[panel orderFrontRegardless]; [panel makeKeyWindow];` (**never** `activateIgnoringOtherApps:` or `makeKeyAndOrderFront:`), and override `cancelOperation:` so `Escape` routes to Go instead of silently closing the panel.

5. **Mac App Store Sandbox & Embedded Safari Web Extension (`.appex`) Compliance**:
   - Never use `CGEventTap` or `NSEvent.addGlobalMonitorForEvents(matching: .keyDown)` — both trigger macOS Accessibility / Input Monitoring TCC prompts and Mac App Store rejection.
   - Register global chords with Carbon `RegisterEventHotKey` using **one** `InstallApplicationEventHandler` installed once at startup (never install a new Carbon handler per hotkey).
   - **Embedded Safari Web Extension (`Spice.app/Contents/PlugIns/*.appex`)**:
     - Use a direct child bundle ID `<parent-bundle-id>.<single-segment>` (`com.dixieflatline76.spice.safari-extension`), sync `CFBundleShortVersionString`, `CFBundleVersion`, `LSMinimumSystemVersion` (`12.0`), and Mach-O architecture (`arm64`) with the parent `Spice.app`, and preserve Xcode's compiled `CFBundleExecutable` and `NSExtensionPrincipalClass` Swift module symbols when renaming `.appex` metadata.
     - Only inject restricted `com.apple.application-identifier` / `com.apple.developer.team-identifier` entitlements when `Contents/embedded.provisionprofile` (`MAC_APP_STORE` profile matching the extension bundle ID) is embedded — claiming `application-identifier` without `embedded.provisionprofile` passes `codesign --verify` at build time but triggers kernel `amfid` `SIGKILL` (`Code Signature Invalid`) on launch. Sign inside-out (`.appex` frameworks -> `.appex` -> parent executable -> parent `.app`).
     - In shared `extension/` WebExtension JS, Safari WebKit MV3 service workers hang WebContent on `ws://127.0.0.1` sockets, throttle background timers, and redact `tab.url` without broad `"tabs"` permission — keep Safari isolated behind `IS_SAFARI_EXTENSION` (`self.location.protocol === 'safari-web-extension:'`, HTTP `/health` + foreground `content.js` `PULSE_FRAME`) without modifying verified Chrome/Firefox/Safari sibling branches ("no fix-1-break-1 ping-pong").

---

## 3. Windows Win32 Thread, Input & DPI Rules (`CGO_ENABLED=0`)

1. **Query the Foreground Window's Keyboard Layout (`HKL`), Never `GetKeyboardLayout(0)`**:
   - In Win32, `Win + Space` keyboard layouts are tracked **per window thread**, and `WM_INPUTLANGCHANGE` is **never** sent to hidden `HWND_MESSAGE` background windows.
   - Calling `GetKeyboardLayout(0)` on Spice's hidden message thread returns Spice's startup layout forever, breaking `QWERTZ`/`AZERTY` positional scan-code mapping and `AltGr` collision detection when the user switches languages in another app.
   - Always query `fg := GetForegroundWindow()` → `tid := GetWindowThreadProcessId(fg, 0)` → `GetKeyboardLayout(tid)` (falling back to `GetKeyboardLayout(0)` only when `fg == 0`), and re-check `hkl != lastHKL` on `EVENT_SYSTEM_FOREGROUND` and modifier-down events (`pkg/hotkey/native/windows/altgr_windows.go`).

2. **Shutdown-Safe Locked Win32 Message Thread (`runOnThread`)**:
   - Win32 `HWND`s, `RegisterHotKey`, and `GetMessageW` have strict OS thread affinity: own them on one `runtime.LockOSThread()` goroutine with `defer close(h.stopped)`.
   - Every cross-goroutine marshaling call (`runOnThread`) **must** `select` against `<-h.stopped` on **both** channel send and completion wait:
     ```go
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
     ```
   - Always include a default-suite `-race` unit test that hammers `runOnThread` from multiple goroutines concurrently with `Stop()` (`TestHost_ConcurrentRunOnThreadAndStopRace_NeverHangs` in `pkg/hotkey/native/windows/scancode_windows_test.go`).

3. **64-Bit Win32 Struct ABI & European `AltGr` Safety**:
   - Add compile-time size assertions for hand-packed Win32 structs containing C unions or 64-bit alignment padding (e.g., `var _ [24]byte = [unsafe.Sizeof(rawInputHeader{})]byte{}`, `var _ [40]byte = [unsafe.Sizeof(winINPUT{})]byte{}`).
   - In `WM_INPUT` (`RAWKEYBOARD`), right-hand European `AltGr` emits `MakeCode == 0x38` **with `RI_KEY_E0` set** — never treat it as `Left Alt` (`MakeCode == 0x38` without `RI_KEY_E0`).
   - Probe letter shortcuts with `ToUnicodeEx` (`dwFlags = 0x4`, flushing dead-key state when `< 0`) against the active foreground `HKL` so static `MOD_CONTROL | MOD_ALT` registrations never swallow `AltGr` characters (`ż`, `ó`, `µ`, `€`, `@`, `[`, `{`).
   - To suppress Win32 `SC_KEYMENU` menu-bar focus highlights on a bare `Left Ctrl + Left Alt` tap, pulse `VK_NONAME` (`0xE8`, `KEYEVENTF_KEYUP`) via `SendInput` **immediately on the down-edge while both left modifiers are held** (never after `Alt` release).

4. **Windows `IDesktopWallpaper` & MSIX Lossless PNG Preservation (`pkg/wallpaper/msix_windows.go` & `windows.go`)**:
   - Windows 10/11 `explorer.exe` subjects `.jpg`/`.jpeg` inputs passed to `IDesktopWallpaper::SetWallpaper` to lossy `TranscodedWallpaper` JPEG recompression (~85% quality), whereas **`.png` inputs bypass lossy JPEG recompression**.
   - Never downgrade `.png` Masters or `.png` derivatives to `.jpg`/`.jpeg` (even to save disk size or `AutoColorization` milliseconds). Preserve each Master's format in `fitted/` and MSIX per-monitor A/B staging slots (`%USERPROFILE%\Pictures\SpiceWallpapers\monitor_<ID>_a.<ext>` / `monitor_<ID>_b.<ext>`), defaulting extensionless fallbacks and Focus Mode canvases to **lossless `.png`**.

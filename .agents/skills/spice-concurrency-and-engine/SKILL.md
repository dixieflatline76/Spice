---
name: spice-concurrency-and-engine
description: >-
  Concurrency rules, lock hierarchy, MonitorController Actor model, ActivityGate
  invariants, and ImageProvider patterns for the Spice wallpaper engine.
  Activate this skill when modifying pkg/wallpaper/, pkg/activity/, or
  pkg/wallpaper/providers/.
---

# Spice Concurrency & Wallpaper Engine Skill

Use this guide whenever modifying the wallpaper engine (`pkg/wallpaper/`), OS activity detection (`pkg/activity/`), or image providers (`pkg/wallpaper/providers/`).

---

## 1. Lock Hierarchy & Deadlock Prevention

Always acquire locks in this exact order:
```text
wp.monMu -> mc.mu -> store.mu -> saveMu
```
Independent locks (never nest with `wp.monMu` or `mc.mu`):
- `wp.downloadMutex`
- `wp.globalFetchMu`
- `wp.queryCancelMu`
- `favProvider.mu`
- `gate.mu`

Leaf lock (may be taken while holding `wp.monMu` or `mc.mu`; acquire nothing else while holding it):
- `wp.shownMu` — guards `wp.shownImages`, the cross-monitor "image on screen" record used by `claimImage`

### Fyne Main-Thread Deadlock Rule
- **Never** hold `wp.monMu` while calling `fyne.Do`, updating Fyne widgets, or rebuilding the system tray menu (`CreateTrayMenuItems` / `RebuildTrayMenu` / `RebuildTrayMenuImmediate`).
- Always snapshot monitor/engine state under `wp.monMu.RLock()`, release `wp.monMu`, and then call into Fyne or build menu schemas lock-free.
- **Dual-Lock Invariant on `mc.Monitor`**: All writers of `mc.Monitor` (`SyncActionUpdate`, `SyncActionRefresh`) must hold **both** `wp.monMu.Lock()` and `mc.mu.Lock()`; readers may hold either `wp.monMu.RLock()` or `mc.mu.RLock()`.
- **Per-Screen Tray (`TrayCapableOS`)**: `HasPerScreenTray()` must be cached/cheap (`sync.Once`), `GetCursorPosition()` must be thread-safe and never dispatch to the main thread (`CGEventCreate`), and tray rebuilds triggered by cursor crossing must happen while the menu is closed (AppKit tracking mode blocks `systray` main-thread calls).

---

## 2. MonitorController Actor Model (`pkg/wallpaper/monitor_controller.go`)

Each physical display is managed by its own `MonitorController` actor goroutine:
- **Single-Writer Actor Invariant**: `mc.Run()` is the **sole writer** of `mc.State` and the **sole caller** of `mc.os.SetWallpaper(..., mc.ID)`.
- **Strict Channel Command Discipline**: Never call `mc.os.SetWallpaper` or mutate `mc.State` directly from `Plugin` (`pkg/wallpaper/wallpaper.go`) outside the actor channel. All monitor transitions (`CmdNext`, `CmdNextAuto`, `CmdPrev`, `CmdPause`, `CmdDelete`, `CmdFavorite`, `CmdUpdateShuffle`, `CmdSyncState`, `CmdTuningStart`, `CmdTuningEnd`, etc.) **must** be dispatched via `wp.dispatch(monitorID, Cmd*)` → `mc.Commands` (or `mc.TuningChan`) and executed sequentially inside `mc.Run()` under `mc.mu.Lock()`.
- **Complete Snapshot Under `mc.mu.RLock()`**: Whenever reading `mc.State` or `mc.Monitor` from outside the actor (e.g., `CreateTrayMenu` or `showTuneImagePopup`), copy the value structs (`img := mc.State.CurrentImage`, `mon := mc.Monitor`) while holding `mc.mu.RLock()`, release `mc.mu.RUnlock()`, and only read from the local copies afterward.
- **User Pause vs. System Suppression**:
  - `mc.State.Paused` (persisted in `cfg.MonitorPauseStates`) represents the **user's explicit pause intent** for that monitor.
  - Automatic suppression (`ActivityGate` during fullscreen games, presentations, or low battery) sets `wp.gateSuppressed` (`*util.SafeFlag`) and **must never mutate `mc.State.Paused`**.
  - `CmdNextAuto` checks `mc.IsGateSuppressed()` and skips auto-rotation while suppressed, whereas manual `CmdNext` / `CmdPrev` always execute.
  - When a user manually unpauses via the tray menu (`TogglePauseMonitorAction`), notify `wp.gate.NotifyUserUnpaused()` so the grace period starts and any active gate suppression releases immediately.

---

## 3. OS Activity Detection (`pkg/activity/`)

- Keep decision logic (`ClassifyWindowsState`, `IsFullscreenGeometry`, `ClassifyDarwinWindows`, `MatchesProcessList`, `ParseGpuEngineInstances`, `IsSustained3DLoad`) **100% pure and table-tested** in `pkg/activity/activity.go`.
- Keep OS syscall shells (`pkg/activity/windows.go`, `pkg/activity/darwin.go`) thin:
  - **Windows (`pkg/activity/windows.go`)**:
    - Use `CreateToolhelp32Snapshot` fallback (`processExeNameBySnapshot`) when `OpenProcess` is denied on elevated or anti-cheat protected game processes.
    - Check `(style & wsCaption) == wsCaption` (full bitmask equality, since `WS_CAPTION = WS_BORDER | WS_DLGFRAME`) when distinguishing titled windows from borderless fullscreen windows.
    - `PdhGetFormattedCounterArrayW` takes 5 arguments (`hCounter`, `dwFormat`, `lpdwBufferSize`, `lpdwBufferCount`, `ItemBuffer`).
  - **macOS (`pkg/activity/darwin.go`)**:
    - Require >=50% window or display area overlap before attributing a window to a display in `ClassifyDarwinWindows`.
    - When `CGWindowListCopyWindowInfo` indicates a BusyFullscreen window, only override with the allowlist exe name if `frontmostProcessName()` actually matches `cfg.GetGateGameProcesses()`.

---

## 4. Never-Upscale & Multi-Display Top-of-Funnel Invariants

Spice is strictly designed **never to upscale images** and **never to download undersized originals** when dimensions are known up front:

- **Strict Zero-Upscale Floor (`pkg/wallpaper/smart_image_processor.go` & `pkg/wallpaper/virtual_framer.go`)**:
  - `SmartImageProcessor.CheckCompatibility` must reject any image where `imgWidth < systemWidth || imgHeight < systemHeight` with an `"insufficient size: image resolution too low"` error.
  - `VirtualFramer.CheckCompatibility` must **never** rescue `"insufficient size"` errors (no special virtual-frame size exceptions). Every display strictly requires `imgWidth >= targetWidth && imgHeight >= targetHeight`.
- **Multi-Display Top-of-Funnel Filtering (`pkg/wallpaper/fetch_logic.go` & `pkg/wallpaper/downloader.go`)**:
  - **Stage 1 — Query-Only `WithResolution` (`fetchFromProvider`)**: Pass `(minW, minH)` from `wp.queryResolutionFloor(q.ID)` (component-wise minimum across connected displays targeted by the query, or exact `(W, H)` when pinned to one display) to `ResolutionAwareProvider.WithResolution(q.URL, minW, minH)`. `WithResolution` is strictly a search-query push-down hint and must **never** be called on Master image download URLs (`ensureMaster`), keeping Master files 100% display-independent.
  - **Stage 2 — Pre-Download Gate 0 (`ProcessImageJob` -> `checkImageCompatibility`)**: Treat API metadata `img.Width` / `img.Height` strictly as an untrusted pre-download bandwidth optimization. Before `enrichImage` or `ensureMaster` downloads any bytes, test `(img.Width, img.Height)` against **each individual targeted monitor's** `(W, H)` tuple and reject immediately if `incompatibleCount == len(resolutions)`.
  - **Stage 3 — Unconditional Ground-Truth Header Probing (`probeDimensions`)**: Always run `probeDimensions(masterPath)` (`image.DecodeConfig`) on the Master file and overwrite `img.Width` / `img.Height` with true on-disk dimensions (clearing stale pre-download `incompatible:*` flags if probed dimensions differ from API metadata) before Gate 2.7 and derivative generation.
  - **Stage 4 — Post-Probe Gate 2.7 & Self-Healing `Store.Sync`**: `DeepDelete` any newly-downloaded Master failing all connected monitors (recording a 0-file `incompatible:*` tombstone), and invalidate any cached derivative whose `"WxH"` exceeds `img.Width` or `img.Height` during `ImageStore.determineSyncAction`.
- **Policy-Free Provider Contract (`pkg/wallpaper/providers/*`)**:
  - Providers are **policy-free catalog adapters**: never filter by resolution or URL substrings (e.g. `/thumbnail/`) inside providers, and never prune curated manifests around a specific monitor resolution. All display-fit decisions belong exclusively in the Engine.
  - When an API's JSON includes master pixel dimensions (`wallhaven`, `wikimedia`, `pexels`, `smk`, `cleveland`), populate `provider.Image{Width, Height}` as a Gate 0 hint; search `WithResolution` methods (`wallhaven`, `pexels`, `wikimedia`) must preserve explicit user filters (`atleast`, `resolutions`, `res`, `size`, `filew:`, `fileh:`).

---

## 5. O(1) Hot-Path `Next` / `Prev` Rotation Performance Invariants

Manual and automatic wallpaper transitions (`Next Wallpaper`, `Previous Wallpaper`, global hotkeys) must remain **strictly `O(1)` and sub-50ms** regardless of cache size or query count:

- **Steady-State `O(1)` Shuffle Reconciliation (`pkg/wallpaper/monitor_controller.go` & `pkg/wallpaper/config.go`)**:
  - `Config` maintains an atomic `queryFilterEpoch` bumped on query/target-monitor mutations.
  - `MonitorController.reconcileShuffle` compares `len(rawBucket) == mc.lastRawBucketCount && epoch == mc.lastQueryFilterEpoch` and returns immediately in `O(1)` on steady-state `Next`/`Prev` clicks without allocating maps or re-filtering the bucket.
- **Single-Lock Query Snapshot & `O(1)` Store Index (`pkg/wallpaper/store.go`)**:
  - When `reconcileShuffle` does rebuild, `cfg.DisallowedQueriesForMonitor(deviceKey)` snapshots disallowed query IDs under **one** `c.mu.RLock()` (never acquire `c.mu` per image ID in a loop), and `store.FilterIDsExcludingQueries` + `store.GetByID` use `ImageStore.idIndex` (`map[string]int`) for `O(1)` lookups without scanning `s.images` or cloning full-store maps.
- **Manual Command Dispatch, Burst Coalescing & Win32 Path Cache (`pkg/wallpaper/wallpaper.go` & `pkg/wallpaper/windows.go`)**:
  - `SetNextWallpaper(-1, true)` (`force == true`, user tray/hotkey click) must dispatch `CmdNext` directly to all monitors (never `CmdNextAuto`, which triggers 10–30% secondary-monitor stagger delays and `ActivityGate` checks).
  - `MonitorController.Run()` coalesces queued `CmdNext` commands in `mc.Commands` into a single OS wallpaper transition so rapid hotkey bursts never queue multi-second COM backlogs.
  - Windows `DesktopWallpaper` caches `monitorID -> UTF-16 DevicePath` (`windows.go`) to avoid `GetMonitorDevicePathCount` + `GetMonitorDevicePathAt` COM round-trips on every transition, invalidating on monitor count changes or `SetWallpaper` errors.



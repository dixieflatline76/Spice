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
- `wp.providerCooldowns.mu`
- `favProvider.mu`
- `gate.mu`

Leaf lock (may be taken while holding `wp.monMu` or `mc.mu`; acquire nothing else while holding it):
- `wp.shownMu` — guards `wp.shownImages`, the cross-monitor "image on screen" record used by `claimImage`

### Fyne Main-Thread Deadlock Rule
- **Never** hold `wp.monMu` while calling `fyne.Do`, updating Fyne widgets, or rebuilding the system tray menu (`CreateTrayMenuItems` / `RebuildTrayMenu` / `RebuildTrayMenuImmediate`).
- Always snapshot monitor/engine state under `wp.monMu.RLock()`, release `wp.monMu`, and then call into Fyne or build menu schemas lock-free.
- **Dual-Lock Invariant on `mc.Monitor`**: All writers of `mc.Monitor` (`SyncActionUpdate`, `SyncActionRefresh`) must hold **both** `wp.monMu.Lock()` and `mc.mu.Lock()`; readers may hold either `wp.monMu.RLock()` or `mc.mu.RLock()`.
- **Two-Path Monitor Population & `Start`/`Stop` Callback Symmetry (`Activate` + `SyncMonitors`)**:
  - `wp.Monitors` has **two** writers: `wp.Activate()` at cold boot (`0 -> N` monitors) and `wp.SyncMonitors()` at runtime (`N -> M` hot-plug/unplug). Any observer or hook depending on monitor count or topology (e.g., `onMonitorCountChanged` -> `notifyMonitorCountChanged`) **must** fire from **both** `Activate()` (after releasing `wp.monMu`) and `SyncMonitors()`, and startup listeners (`hotkey.StartListeners` in `SpiceApp.Start()`) must start **after** `plugin.Activate()` populates `wp.Monitors` rather than racing an independent timer in `cmd/spice/main.go`.
  - Any callback registered via `SetOn*(fn)` when starting/enabling a listener service **must** be cleared (`SetOn*(nil)`) in `Stop*()` and when disabled in preferences so post-stop events cannot resurrect a stopped service.
- **Per-Screen Tray (`TrayCapableOS`)**: `HasPerScreenTray()` must be cached/cheap (`sync.Once`), `GetCursorPosition()` must be thread-safe and never dispatch to the main thread (`CGEventCreate`), and tray rebuilds triggered by cursor crossing must happen while the menu is closed (AppKit tracking mode blocks `systray` main-thread calls).

---

## 2. MonitorController Actor Model (`pkg/wallpaper/monitor_controller.go`)

Each physical display is managed by its own `MonitorController` actor goroutine:
- **Single-Writer Actor Invariant**: `mc.Run()` is the **sole writer** of `mc.State` and the **sole caller** of `mc.os.SetWallpaper(..., mc.ID)`.
- **Strict Channel Command Discipline**: Never call `mc.os.SetWallpaper` or mutate `mc.State` directly from `Plugin` (`pkg/wallpaper/wallpaper.go`) outside the actor channel. All monitor transitions (`CmdNext`, `CmdNextAuto`, `CmdPrev`, `CmdPause`, `CmdDelete`, `CmdFavorite`, `CmdUpdateShuffle`, `CmdSyncState`, `CmdTuningStart`, `CmdTuningEnd`, etc.) **must** be dispatched via `wp.dispatch(monitorID, Cmd*)` → `mc.Commands` (or `mc.TuningChan`) and executed sequentially inside `mc.Run()` under `mc.mu.Lock()`.
- **Scalar-Only Snapshot Under `mc.mu.RLock()` (`provider.Image` Map Trap!)**:
  - **CRITICAL GO TRAP**: `provider.Image` contains reference maps (`Tuning`, `ProcessingFlags`, `DerivativePaths`) that `MonitorController` mutates **in place** under `mc.mu.Lock()` (e.g., `reprocessWithTuning`). A struct assignment `img := mc.State.CurrentImage` is a **shallow copy** that still shares live map pointers!
  - Whenever reading `mc.State` or `mc.Monitor` from outside the actor (`SnapshotHUDMonitors`, `DispatchToggleVirtualFrame`, `CreateTrayMenu`, `showTuneImagePopup`), extract **only scalar values** and perform **every map lookup (`mc.State.CurrentImage.GetTuning(resKey)`, `mc.State.CurrentImage.ProcessingFlags[...]`, `mc.State.CurrentImage.DerivativePaths[...]`) BEFORE calling `mc.mu.RUnlock()`** (or deep-copy via `.Clone()` under the lock). **Never** read `img.GetTuning(...)` or `img.ProcessingFlags[...]` after `mc.mu.RUnlock()`, and always pair cross-goroutine monitor readers with a concurrent reader-vs-actor `go test -race` test.
- **User Pause vs. System Suppression**:
  - `mc.State.Paused` (persisted in `cfg.MonitorPauseStates`) represents the **user's explicit pause intent** for that monitor.
  - Automatic suppression (`ActivityGate` during fullscreen games, presentations, or low battery) sets `wp.gateSuppressed` (`*util.SafeFlag`) and **must never mutate `mc.State.Paused`**.
  - `CmdNextAuto` checks `mc.IsGateSuppressed()` and skips auto-rotation while suppressed, whereas manual `CmdNext` / `CmdPrev` always execute.
  - When a user manually unpauses via the tray menu (`TogglePauseMonitorAction`), notify `wp.gate.NotifyUserUnpaused()` so the grace period starts and any active gate suppression releases immediately.
- **Active On-Demand Cache Eviction (Never Lazy-Only)**:
  - Any in-memory decoded image/buffer cache on `MonitorController` (such as `tuningCacheImg`) must enforce a hard pixel cap (`<= 24 MP`) **and** arm an active on-demand `*time.Timer` inside `mc.Run()` (stopped/`nil` when empty so `0` idle wakeups, active when populated so a **paused** or slow-interval monitor still self-evicts after TTL without waiting for another command), in addition to immediate eviction on session close (`CmdTuningEnd` / `CmdEvictTuningCache`).
- **Uniform `All Monitors (-1)` Convergence & Refusal Notifications**:
  - Global toggle operations (`monitorID == -1`, such as `TogglePauseMonitorAction(-1)` or `DispatchToggleVirtualFrame(-1)`) must converge mixed monitors to a uniform state (`CmdPauseOn` / `CmdFrameOn` if any active display is off, else `CmdPauseOff` / `CmdFrameOff`) rather than inverting each display out of sync.
  - Whenever replacing or serializing an engine action path, preserve user-facing refusal notifications (e.g., `"Enable Smart Fit to use Virtual Framing"` or `"Display N: Frame Required (Aspect Ratio)"`) via async callbacks (`mc.notifyUserAsync` / `go wp.manager.NotifyUser(...)`), never holding `mc.mu` or `wp.monMu` across `NotifyUser`.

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

- **Strict Zero-Upscale Floor & Unified Display-Relative `shapeFit` (`pkg/wallpaper/smart_image_processor.go`, `pkg/wallpaper/virtual_framer.go`, `pkg/wallpaper/tuning.go`)**:
  - `SmartImageProcessor.CheckCompatibility` must reject any image where `imgWidth < systemWidth || imgHeight < systemHeight` with an `"insufficient size: image resolution too low"` error.
  - `VirtualFramer.CheckCompatibility` must **never** rescue `"insufficient size"` errors (no special virtual-frame size exceptions). Every display strictly requires `imgWidth >= targetWidth && imgHeight >= targetHeight`.
  - Both `SmartImageProcessor` and `VirtualFramer` evaluate aspect fit using the unified symmetric metric `calculateShapeFit` (`shapeFit = min(A_img/A_sys, A_sys/A_img)`, `cropLoss = 1 - shapeFit`), configured via compiled defaults in `DefaultTuningConfig()` and optional `<WorkingDir>/tuning.json` overrides (never persisted to `preferences.json`):
    - **SmartFit `Quality` (`SmartFitNormal`)**: matching orientation + `cropLoss <= max_quality_crop_loss` (default `0.41`, i.e., `shapeFit >= 0.59` — admits `16:9`, `16:10`, `3:2` [`37.2%`], and wide `1.41:1+` landscapes on `21.5:9` ultrawides while routing `4:3` [`44.2%`] to framing).
    - **SmartFit `Flexibility` (`SmartFitAggressive`)**: non-opposite orientation + `cropLoss <= flexibility_absolute_max_loss` (default `0.65`, i.e., `shapeFit >= 0.35` — admits down to `1:1` Square on `21.5:9` and `5:4` on `32:9` super-ultrawides, with no surplus multiplier).
    - **Virtual Frame `Balanced` (`FramingBalanced`)**: non-opposite orientation (`framingOrientationSign` with a `±5%` square deadband so scanned `~1:1` canvases remain square-neutral while blocking horizontal landscapes on portrait screens and vice versa) + display-relative `shapeFit >= balanced_framing_min_shape_fit` (default `0.50` — frames `4:3`, `5:4`, and `6:5` on `21.5:9` while skipping `1:1` squares).
    - **Virtual Frame `Aggressive` (`FramingAggressive`)**: pure display-relative `shapeFit >= aggressive_framing_min_shape_fit` (default `0.28` — rescues squares/portraits while blocking `< 28%` ribbon aspect ratios).
    - **Full-Frame `pigo` Confidence Floor (`face_detect_confidence`)**: default `17.5` (paired with `face_bottom_edge_min_q = 20.0`), rejecting `Q 10–14` foliage/ceramic phantom detections while preserving real painted 3/4 faces (`Q >= 19.3`). Overrides in `tuning.json` emit `TuningFace_*` in `BuildProcessingFlags()`.
- **Multi-Display Top-of-Funnel Filtering (`pkg/wallpaper/fetch_logic.go` & `pkg/wallpaper/downloader.go`)**:
  - **Stage 1 — Query-Only `WithResolution` (`fetchFromProvider`)**: Pass `(minW, minH)` from `wp.queryResolutionFloor(q.ID)` (component-wise minimum across connected displays targeted by the query, or exact `(W, H)` when pinned to one display) to `ResolutionAwareProvider.WithResolution(q.URL, minW, minH)`. `WithResolution` is strictly a search-query push-down hint and must **never** be called on Master image download URLs (`ensureMaster`), keeping Master files 100% display-independent.
  - **Stage 2 — Pre-Download Gate 0 (`ProcessImageJob` -> `checkImageCompatibility`)**: Treat API metadata `img.Width` / `img.Height` strictly as an untrusted pre-download bandwidth optimization. Before `enrichImage` or `ensureMaster` downloads any bytes, test `(img.Width, img.Height)` against **each individual targeted monitor's** `(W, H)` tuple and reject immediately if `incompatibleCount == len(resolutions)` (stamping active `BuildProcessingFlags()` onto 0-monitor tombstones).
  - **Stage 3 — Unconditional Ground-Truth Header Probing (`probeDimensions`)**: Always run `probeDimensions(masterPath)` (`image.DecodeConfig`) on the Master file and overwrite `img.Width` / `img.Height` with true on-disk dimensions (clearing stale pre-download `incompatible:*` flags if probed dimensions differ from API metadata) before Gate 2.7 and derivative generation.
  - **Stage 4 — Post-Probe Gate 2.7 & Self-Healing `Store.Sync` (`store.go`)**: `DeepDelete` any newly-downloaded Master failing all connected monitors (recording a stamped 0-file `incompatible:*` tombstone that is evicted whenever `BuildProcessingFlags()` changes), and during `ImageStore.determineSyncAction` invalidate any cached derivative that violates Never-Upscale (`hasUpscaledDerivative`) or active geometric compatibility (`SetDerivativeCompatibleFunc`, while preserving explicit user `FrameOverride` choices).
- **Never Downgrade Lossless PNG Masters & Raw Master Preservation (`const.go`, `downloader.go`, `monitor_controller.go`, `file_manager.go`, `resolution.go`, `store.go`)**:
  - Raw downloaded Masters (`<downloadDir>/<ID>.<masterExt>`) must keep their exact upstream bytes and extension (`.jpg`, `.jpeg`, `.png`, `.webp`) untouched on disk.
  - Processed/fitted/virtual-framed derivatives under `fitted/` preserve the Master's format without ever downgrading lossless `.png` to `.jpg`: `.png` Masters (and Focus Mode canvases / extensionless fallbacks) **must** use `DerivativeExt = ".png"` and encode as **lossless PNG** (`imaging.PNGCompressionLevel(png.BestSpeed)` via `saveImageAtomic`), while `.jpg`/`.jpeg` Masters encode at `imaging.JPEGQuality(95)`. **Never** convert `.png` derivatives to `.jpg`.
  - Because `mc.applyImage` sets `mc.State.CurrentImage.FilePath` to the active derivative path, **never** derive a Master file's extension from `img.FilePath` or `img.DerivativePaths` (e.g., inside `reprocessWithTuning` or `findExistingMasterPath`): always locate the raw Master via `FileManager.ResolveMasterPath(id)` across `.jpg`, `.jpeg`, `.png`, and `.webp`.
  - *(Note: `GetWallpaperImage` / `encodeMCPPreviewJPEG` in `mcp_adapter.go` produces an ephemeral in-memory `<= 800px` LLM context payload and is never persisted or passed to `SetWallpaper`.)*
- **Container Identity vs. Origin Provenance (`SourceProvider` & `SourceID` across `LocalFolder` Packs & `Favorites`)**:
  - Images re-served through personal containers (`LocalFolder` `(AI Added)` packs or `Favorites`) carry container identity (`img.Provider`, `img.ID`, `img.SourceQueryID` for source-balanced rotation, cache filenames, and personal photo folder isolation) alongside structured origin provenance (`metadata.json` `"source_provider"` & `"source_id"` -> `img.EffectiveProvider()` / `img.EffectiveSourceID()`).
  - Never hardcode provider-name tables to unwrap container IDs. Wire `framingProviderForImage(img)` / `img.EffectiveProvider()` / `img.EffectiveSourceID()` across **all 5 provenance consumers**: (1) `isCompatibleWithMonitor`, (2) `FitImage` `ProviderIDKey`, (3) `stampProcessingModeFlags` & all `ImageStore.Sync` `isOtherProviderMuseumFlag` sites (never classify `"MuseumFraming:<ID>"` as `isFrameEligibilityFlag` in `canSyncFramingFlagsInPlace`, because **Always Frame** alters derivative pixels even on 16:9 images that passed `SmartFit`), (4) bidirectional `AvoidSet` (`Config.IsImageAvoided` + `MonitorController.deleteCurrent` / `ImageStore.Remove`, keeping `Favorites` immune and `SourceID == ""` personal photos isolated), and (5) System Tray `GetAttributionType()` (`"By:"` for artist provenance vs. `"In:"` for personal folders).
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

---

## 6. Provider Capability Interfaces & Three-Layer Throttling / Cooldown / Backoff Architecture

Never duplicate bespoke `CircuitBreaker` structs inside individual providers, and **never** write `switch providerID` (`case "Wallhaven":`, `case "Pexels":`, `case "Wikimedia":`), provider-specific query/URL DSL compilers, or provider-specific API-key readiness checks inside `pkg/wallpaper/` or `pkg/api/`. Spice keeps the Engine Open/Closed by defining narrow, interface-segregated **optional capability interfaces** in `pkg/provider/provider.go` (e.g., separating base `SearchQueryProvider` from `ExclusionQueryProvider` when only tag-taxonomy providers like Wallhaven support negative exclusions) and discovering them via `p.(provider.<Capability>)` at runtime:

### Provider Interfaces (`pkg/provider/provider.go`)
- **`ImageProvider` (Core)**: Catalog adapter contract (`ID`, `Name`, `Title`, `GetProviderIcon`, `Type`, `GetAttributionType`, `HomeURL`, `SupportsUserQueries`, `ParseURL`, `FetchImages`, `EnrichImage`, `CreateSettingsPanel`, `CreateQueryPanel`). Providers must remain policy-free (no display-specific resolution filtering).
- **`PacedProvider` (`GetAPIPacing() time.Duration`, `GetProcessPacing() time.Duration`)**: Declares minimum inter-request spacing for catalog API calls (`wp.getAPILimiter`) and per-image enrich/download jobs (`wp.getProcessLimiter`). Every networked museum/community provider with rate limits or heavy IIIF servers (`artic`, `cleveland`, `getty`, `metmuseum`, `npm`, `rijksmuseum`, `smk`, `wallhaven`, `wikimedia`) should implement `PacedProvider`.
- **`ThrottledProvider` (`IsThrottled() bool`)**: Optional provider-side cooldown signal (e.g., `wikimedia`'s transport-level `Retry-After` handler), checked alongside the Engine's centralized `ProviderCooldownTracker`.
- **`ResolutionAwareProvider` (`WithResolution(apiURL string, width, height int) string`)**: Search-query push-down filter hint invoked **only** in `fetchFromProvider` (never on Master download URLs).
- **`HeaderProvider` (`GetDownloadHeaders() map[string]string`)**: Injects provider-specific HTTP headers in `downloadMasterFile` (e.g., `AIC-User-Agent`, `Referer`).
- **`CustomClientProvider` (`GetClient() *http.Client`)**: Supplies a custom transport/client to `ensureMaster` when strict request serialization is required (e.g., `artic`'s `aicSerializedRoundTripper`).
- **`Favoriter`**, **`ThumbnailProvider`**, **`GalleryProvider`**, **`Syncer`**, **`RemoteConfigSyncer`**: Optional domain hooks for local favorites persistence, static HTML gallery preview generation, managed collection sync (Wallhaven), and nightly OTA catalog sync.

### Three-Layer Pacing, Cooldown & Backoff System
1. **Layer 1 — Per-Provider Fair-Queuing `Dispatcher` (`pkg/wallpaper/dispatcher.go` & `pkg/wallpaper/pipeline.go`)**:
   - `Dispatcher` spawns an isolated per-provider `pump` goroutine (`providers[providerID]`) that waits on that provider's `apiLimiter` and `processLimiter` **before** emitting ready `DownloadJob`s to the unbuffered `Pipeline.jobChan`. Slow or rate-limited providers never cause Head-Of-Line (HOL) blocking for fast sibling providers.
2. **Layer 2 — Centralized Engine `ProviderCooldownTracker` (`pkg/wallpaper/provider_cooldown.go`)**:
   - Owned by `Plugin` (`wp.providerCooldowns`) under its own independent `sync.RWMutex` and tuned via `TuningConfig` (`tuning.json`: `provider_failure_threshold` default `3`, `provider_cooldown_seconds` default `900` = `15m`).
   - **Trip Rules**: Immediate `1`-hit trip on `HTTP 429` (honoring `Retry-After` seconds when present); trips after `provider_failure_threshold` (`3`) consecutive upstream failures (`HTTP 401`/`403`/`5xx` or remote network/header timeouts while the caller's context is still live). Item-level `404`/`410` misses and caller `context.Canceled` (e.g. Settings Apply / shutdown) never count against the provider. Any `200 OK` resets the streak to `0`.
   - **Dual Enforcement**: Checked in `fetch_logic.go` (`wp.isProviderThrottled(p)` skips `FetchImages` while open) **and** inside `Dispatcher.pump` (`d.isProviderThrottled(pr)` immediately drains/drops already-queued jobs for a newly-tripped provider so worker goroutines never stall on dead endpoints).
   - **Multi-Item `FetchImages` Error Propagation**: Providers that loop over curated object IDs per page (`smk`, `npm`, etc.) must abort early after `3` consecutive upstream errors and return `(nil, firstErr)` when `len(images) == 0 && firstErr != nil` (never swallow 100% failure as `(nil, nil)`, which hides the outage from `ProviderCooldownTracker` and falsely triggers Safe Page Wrapping).
3. **Layer 3 — Global Progressive Dry-Source Starvation Backoff (`RequestFetch` in `pkg/wallpaper/wallpaper.go`)**:
   - Untargeted background fetch triggers track `store.UsableCount()`; if a fetch cycle yields zero net new usable wallpapers, `dryFetchStreak` escalates the global retry cooldown progressively (`1m -> 5m -> 15m -> 60m`), resetting automatically whenever `UsableCount` grows or user query/settings mutations set `wp.starvationReset`.
   - **`wp.starvationReset` Invariant**: `starvationReset` is strictly a cooldown-bypass flag consumed by the next untargeted `RequestFetch()`. Because `CancelFetchContext()` *also* sets `starvationReset` when aborting fetches during **Apply Changes** (`RefreshImagesAndPulse`) and query disable, `FetchNewImages` must **never** auto-spawn `RequestFetch()` from its `defer` based on `starvationReset`.

---

## 7. Mandatory Pre-Completion Verification & `>= 90%` Coverage Gate

Before declaring any engine, concurrency, or provider task complete, follow [`.agents/skills/spice-verification-and-coverage/SKILL.md`](../spice-verification-and-coverage/SKILL.md):
- Format modified `.go` files first (`gofmt -w`), then run `make check-i18n`, `golangci-lint run --timeout=10m ./...`, `make security`, dead-proxy `make test`, `go test -race` on touched packages, and `make build-win-amd64` / `make build-msix` — with **zero** file edits after verification.
- Verify via `go test -coverprofile` + `go tool cover -func` that all new/modified non-OS-syscall files and functions achieve **`>= 90%` statement coverage** and package coverage does not regress.




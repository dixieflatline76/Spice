# Spice Internal Developer Context & Architecture Guide

> **Purpose**: This document is the authoritative "Rules & Constraints" guide for the Spice codebase. It contains the concurrency model, lock hierarchy, known gotchas, extension patterns, and implementation details that you **must understand before modifying code**.
>
> For high-level system design and data flow diagrams, see [architecture.md](architecture.md).

## 1. Concurrency Model

Spice uses a **hybrid concurrency model**. The hot path (image ingestion from download workers) is serialized through a single pipeline goroutine (`stateManagerLoop`). Administrative operations (favorites toggling, cache clearing, startup reconciliation, query removal) mutate the store directly under `sync.RWMutex`.

### 1.1 Concurrent Actors

| Actor | Goroutines | Lock(s) Held | Lifetime |
| :--- | :--- | :--- | :--- |
| MonitorController | 1 per monitor | `mc.mu` (RWMutex), leaf `wp.shownMu` | `Activate()` → `Deactivate()` |
| Pipeline workers | `min(max(2, runtime.NumCPU()/4), 4)` (configurable via `MaxConcurrentProcessors`) | None (channel-only) | `Activate()` → `Deactivate()` |
| Pipeline Dispatcher pumps | 1 per active provider (created lazily on first `Submit`) | None (channel-only) | First job → context cancel |
| Pipeline stateManager | 1 | `store.mu` via Store API | `Activate()` → `Deactivate()` |
| FileManager workers | Tracked via `fm.wg` (`AsyncDeepDeleteBatch`, `AsyncCleanupOrphans`) | None / `fm.closing` atomic | Background tasks with graceful drain on `Close()` |
| ImageStore save worker | 1 debounced (`scheduleSaveLocked`) | `saveMu` | Debounce duration → write complete |
| Nightly scheduler | 1 | `downloadMutex` | `Activate()` → `Deactivate()` |
| Ticker goroutine | 1 per frequency change | None | Until replaced |
| Fetch goroutines | Up to 5 (semaphore) | `downloadMutex`, `sourcesMutex` | Per fetch cycle |
| Favorites worker | 1 | `favProvider.mu` via favMap | Provider lifetime |
| Enrichment worker | 1 | None (channel-driven) | `Activate()` → `Deactivate()` |
| ActivityGate worker | 1 (15s ticker + `wakeCh`) | `gate.mu`; sets atomic `wp.gateSuppressed` (`*util.SafeFlag`) | `Activate()` → `Deactivate()` |

> **Note**: The Pipeline `stateManagerLoop` is the serialized hot-path writer (`store.Add`, `MarkSeen`, `Remove`, `Clear`). Administrative and runtime overrides (`SetFavorited`, `SetTuningOptions`, `SetVirtualFramingFlags`, `SetDerivativePath`, `ClearDerivatives`, `RemoveByQueryID`, `ResetFavorites`, `Wipe`, `Sync`) mutate narrow fields directly under `store.mu` (the legacy full-struct `store.Update` was removed so callers cannot accidentally clobber `DerivativePaths`).

### 1.2 Lock Hierarchy

Locks must always be acquired in this order to prevent deadlocks:

```text
wp.monMu → mc.mu → store.mu → saveMu → diskSaveMu
```

- **`wp.shownMu` (Leaf Lock)**: Guards `wp.shownImages` (cross-monitor on-screen deduplication via `claimImage`). May be acquired while holding `wp.monMu` or `mc.mu`, but **no other lock** may ever be acquired while holding `wp.shownMu`.
- **Independent Locks (Never Nested with `wp.monMu` or `mc.mu`)**:
  - `wp.downloadMutex` (guards `queryPages`, `stopNightlyRefresh`, and fetch orchestration)
  - `wp.globalFetchMu` (guards global fetch cancellation context)
  - `wp.queryCancelMu` (guards per-query cancellation context map)
  - `wp.providerCooldowns.mu` (guards `ProviderCooldownTracker` circuit-breaker states)
  - `wp.askChilliMu` (guards lazy `askchilli.Engine` initialization and execution)
  - `favProvider.mu` (accessed via `Favoriter` interface)
  - `gate.mu` (guards `ActivityGate` state; sets atomic `wp.gateSuppressed`)

**Key invariants:**
- `mc.mu.RLock()` is safe from any goroutine **except** the MC's own actor goroutine (which holds `mc.mu.Lock()` in `handleCommand`).
- **Dual-Lock Invariant on `mc.Monitor`**: All writers of `mc.Monitor` (`SyncActionUpdate`, `SyncActionRefresh` in `SyncMonitors`) acquire **both** `wp.monMu.Lock()` and `mc.mu.Lock()` (in that order). Readers of `mc.Monitor` may safely hold either `wp.monMu.RLock()` or `mc.mu.RLock()`.
- `store.mu` is always the innermost domain lock — no code holds `store.mu` while acquiring `wp.monMu` or `mc.mu`.
- **`monMu` must never be held when calling into Fyne's main thread** (via `fyne.Do`, menu updates, or widget operations). `CreateTrayMenu` snapshots all monitor state under `monMu` at the top, releases it, and builds `schema.MenuSchema` lock-free.
- **Background UI Marshaling (`fyne.Do`)**: Any window creation or Fyne widget mutation triggered from a background goroutine (HTTP/MCP handlers, OS file pickers, hotkeys) **must** use `fyne.Do(...)`.

### 1.7 Multi-Monitor Coordinate Spaces, Sync Actions & Per-Screen Tray (`resolution.go`, `sync_policy.go`, `ui.go`)

- **`Monitor.Rect` vs. `Monitor.Bounds`**:
  - `Monitor.Rect` holds **physical pixel dimensions** (`(0, 0, physW, physH)` on macOS/Linux; virtual desktop pixel rect on Windows) and is used strictly for image fitting and resolution-change detection (`mc.Monitor.Rect != m.Rect`).
  - `Monitor.Bounds` holds **desktop coordinates in native OS window/cursor units** (Quartz points on macOS via `CGDisplayBounds`, virtual desktop pixels on Windows/X11) and is used for target-monitor window placement (`desktop.Window.RequestPosition` + `CenterOnScreen` in `ShowTuneImagePopup`) and cursor hit-testing (`MonitorAtPoint`).
  - `Monitor.Primary` marks the OS primary display, and `ID: 0` (`Display 1`) is guaranteed to be the primary display on every OS (`sortAndIndexMonitors` on Windows; `[NSScreen screens][0]` on macOS).
- **Sync Policy Actions (`sync_policy.go`)**:
  - `SyncActionUpdate`: `Rect` changed (resolution change) → updates `mc.Monitor` and triggers `SetNextWallpaper`.
  - `SyncActionRefresh`: Only `Bounds`, `Primary`, or `Name` changed (e.g. displays rearranged without resolution change) → updates `mc.Monitor` under `monMu + mc.mu` and rebuilds tray labels without rotating wallpapers.
  - `SyncActionReplace`: Non-empty `DevicePath` changed behind the same monitor `ID` (e.g. Windows primary monitor switched) → stops old `MonitorController` and creates a new one so pause state and history follow the physical display.
- **Per-Screen Tray (`TrayCapableOS`) & `actionBinder` (`follow` / `guard`)**:
  - Platforms with a menu bar on every display (macOS with *"Displays have separate Spaces"*, cached via `sync.Once`) implement `TrayCapableOS`. `PlanTrayMonitors` renders a flat menu for the active cursor display with zero `Display N ▸` submenus.
  - Because AppKit runs open menus in `NSEventTrackingRunLoopMode` (which blocks `systray` main-thread calls), tray menu rebuilds happen on screen-crossing edges while the menu is closed via `RebuildTrayMenuImmediate()` (polled at 100ms only when `len(monitors) >= 2`).
  - As defense-in-depth at click time, `actionBinder.follow` retargets stateless actions (`Next`, `Prev`, `Shuffle`, `Tune Image`, `View on Web`) to the live cursor display, while `actionBinder.guard` fails closed and triggers `RebuildTrayMenuImmediate()` for state-labelled actions (`Pause/Resume`, `Add/Remove Favorite`, `Delete And Block`) if the cursor monitor differs from the snapshot monitor.

### 1.6 OpenGL Safety Guard (Windows)

On Windows, Fyne's GLFW driver hard-codes `os.Exit(1)` when OpenGL context creation fails (e.g., after a GPU driver auto-update that leaves OpenGL broken until reboot). Go's `recover()` cannot catch this because it occurs in C code.

**Solution**: `CanCreateWindows()` (`pkg/sysinfo/windows.go`) spawns the app binary as a hidden subprocess with `-probe-gl`. The subprocess attempts to create a minimal Fyne window:
- Exit 0 → OpenGL works → proceed normally
- Exit 1 → OpenGL broken → show native Win32 MessageBox alert, keep background rotation alive

The probe subprocess calls `SetErrorMode(SEM_NOGPFAULTERRORBOX | SEM_FAILCRITICALERRORS)` before Fyne initialization to suppress Windows Error Reporting crash dialogs (`cmd/spice/probe_windows.go`).

On macOS, `CanCreateWindows()` always returns `true` — Metal/OpenGL is always available regardless of connection method.

### 1.3 The Store (`pkg/wallpaper/store.go`)

The source of truth. Thread-safe container with **no iteration logic** (no `currentIndex`).

- **Data Structures**:
    - `[]provider.Image` — sequential access (history, serialization)
    - `idSet map[string]bool` — `O(1)` existence checks
    - `idIndex map[string]int` — `O(1)` `GetByID` and `FilterIDsExcludingQueries` lookups
    - `pathSet map[string]int` — `O(1)` `MarkSeen` by filepath (index into images slice)
    - `resolutionBuckets map[string][]string` — `"WxH"` → list of image IDs. Enables per-monitor image selection without scanning the entire store
    - `avoidSet map[string]bool` — block list (checked against both `img.ID` and `img.EffectiveSourceID()`)
- **Locking**:
    - `RLock()`: Used by MonitorControllers for instant `O(1)` `Next`/`Prev` actions
    - `Lock()`: Used by the Pipeline's StateManager (`Add`) and narrow field mutators (`SetFavorited`, `SetTuningOptions`, `SetVirtualFramingFlags`, `SetDerivativePath`, `ClearDerivatives`, `Sync`)
- **Persistence**: Debounced via `scheduleSaveLocked()` (default `2s`). Deep-clones `s.images` under `RLock` and writes atomically under `saveMu` + `diskSaveMu`
- **`QueryActiveFunc`**: Callback injected by the Plugin. Allows the Store to reject images from queries that were disabled mid-download
- **`WaitForImages`**: Event-driven notification channel. MonitorControllers and the initial pulse use this to block until new content arrives, replacing polling

### 1.4 The Pipeline (`pkg/wallpaper/pipeline.go`)

The workhorse for image processing.

- **Dispatcher (`dispatcher.go`)**: Creates a **per-provider pump goroutine** on first job submission. Each pump applies API rate limits (`rate.Limiter`) and process rate limits *before* releasing jobs to the shared worker channel. This prevents Head-of-Line blocking — a slow provider (Wikimedia with 429 limits) never delays a fast provider (Pexels)
- **Worker Pool**: `min(max(2, runtime.NumCPU()/4), 4)` goroutines by default (overridable via `MaxConcurrentProcessors` preference), preventing `disintegration/imaging` internal goroutine fan-out from oversubscribing OS CPU threads or starving interactive hotkey wakeups. Workers consume from unbuffered `jobChan` and produce to buffered `resultChan`
- **State Manager Loop**: Single goroutine. `select`s on:
    1. `resultChan`: New images from workers → calls `store.Add()`
    2. `cmdChan`: Commands from UI (`CmdMarkSeen`, `CmdRemove`, `CmdClear`)
    3. `ctx.Done()`: Shutdown
- **Yielding**: Calls `runtime.Gosched()` after every operation to prevent starving readers

### 1.5 The MonitorController (`monitor_controller.go`)

Each physical monitor is an **Actor** with its own goroutine, state, and command channel.

- **Command Loop**: `select`s on `Commands` channel and `Store.GetUpdateChannel()` (broadcast pattern for new content)
- **`next()` Flow**:
    1. Query resolution bucket: `store.GetIDsForResolution("1920x1080")`
    2. Check starvation: bucket < `BucketStarvationThreshold` (5) → trigger fetch
    3. Check cycle progress: `RandomPos > 80% of ShuffleIDs` → trigger fetch
    4. Rebuild shuffle if bucket size changed
    5. Pick next from shuffled deck, skipping blocked/missing images
    6. Apply wallpaper via OS API, call `MarkSeen()` directly on store
- **Starvation Recovery**: When bucket is empty, sets `WaitingForImages=true`. The `Store.GetUpdateChannel()` listener automatically retries `next()` when new content arrives

## 2. Pagination & Fetch Trigger System

The old centralized `applyWallpaper` checking `seenCount/totalCount` is **gone**. The current system has four layers:

### Layer 1: MonitorController → Per-Monitor Starvation Detection

Each monitor independently decides when to request more images:

```
On every next():
  1. Get bucket = store.GetIDsForResolution("1920x1080")
  2. If bucket.size < 5 (BucketStarvationThreshold) → request fetch
  3. Else if shufflePosition > 80% of shuffleList → request fetch
  4. Callback: mc.OnFetchRequest() → wp.RequestFetch()
```

This is **per-monitor, per-resolution**. A 4K monitor can be starving while a 1080p monitor has plenty.

### Layer 2: Plugin → Anti-Loop Protection (`RequestFetch`)

`RequestFetch()` is the centralized gatekeeper. It does NOT decide *when* to fetch — it prevents storms:

- **Debounce**: Skip if `isDownloading` or `fetchingInProgress` (except Favorites — local scan is cheap)
- **Progressive Starvation Backoff**: When upstream fetch cycles yield zero new usable images, `RequestFetch` backs off progressively (`1m → 5m → 15m → 60m`), resetting immediately (`resetStarvationBackoff`) whenever user config or active queries change
- **Centralized Provider Cooldowns (`ProviderCooldownTracker`)**: Engine-level circuit breaker (`provider_cooldown.go`, tunable via `tuning.json`) cools down individual providers and drains queued dispatcher jobs on `429` or consecutive `401`/`403`/`5xx`/timeout failures
- **Targeted fetch**: Optional `providerID` parameter restricts to one source

### Layer 3: Fetch Logic → Per-Query Pagination (`FetchNewImages`)

Each query tracks its own page counter, persisted to `query_pages.json`:

- Page counter stored as `SafeCounter` per query ID
- `FetchImages(ctx, url, page)` called for each active query
- If 0 results AND page > 1 → **Safe Page Wrap** back to page 1
- If results found → increment page, persist to `query_pages.json`
- Namespacing middleware applied at ingestion: `img.ID = provider.ID() + "_" + img.ID`
- Dedup: existing images are only re-submitted if missing derivatives for current monitors ("Backlog Healing")

### Layer 4: Automatic Rotation (Ticker)

`ChangeWallpaperFrequency` creates a `time.Ticker` → `SetNextWallpaper(-1, false)` → dispatches `CmdNextAuto` to all monitors. Secondary monitors can be staggered (10-30% random delay of interval).

## 3. Persistent Architectural Constraints (Golden Rules)

⚠️ **Never remove or "refactor away" these mechanisms. They solve recurring production bugs.**

1.  **Safe Page Wrapping (`fetch_logic.go`)**:
    *   **Rule**: When `FetchImages` returns 0 results for a `page > 1`, ALWAYS reset the query to `Page 1`.
    *   **Rationale**: Most providers have finite pages. Without wrapping, the wallpaper flow dies permanently once the last page is reached.
    *   **Restriction**: Do NOT wrap if `err != nil`. This distinguishes "EndOfResults" from "NetworkError".

2.  **Resolution Probing & Persistence (`downloader.go`)**:
    *   **Rule**: Once an image is opened (or its header decoded), the discovered `Width` and `Height` MUST be saved back to the `Store`.
    *   **Rationale**: Fixes the "Ghost Dimension" (0×0) bug where lack of persistence forces expensive full-file decodes on every refresh.

3.  **Deadlock-Free Deduplication (`fetch_logic.go`)**:
    *   **Rule**: The fetcher MUST NOT skip an image just because it exists in the store. It must also check if the image is missing a derivative for the *current* monitors.
    *   **Rationale**: Essential for "Backlog Healing." If a user adds a new monitor, the system must be able to pull existing cached originals back into the processing pipeline.

4.  **Never Upscale & Policy-Free Providers (`smart_image_processor.go`, `virtual_framer.go`, `downloader.go`, `providers/*`)**:
    *   **Rule**: `imgWidth < targetWidth || imgHeight < targetHeight` must always fail `CheckCompatibility` with `"insufficient size"` (never rescued by `VirtualFramer`). Providers are **policy-free catalog adapters** (zero aspect-ratio or display-size filtering inside providers); `probeDimensions(masterPath)` must always overwrite `img.Width`/`img.Height` with on-disk ground truth before compatibility tagging.

5.  **Strict `O(1)` `Next` / `Prev` Hot Path (`monitor_controller.go`, `store.go`, `config.go`)**:
    *   **Rule**: Skip `reconcileShuffle` on steady-state `Next`/`Prev` via atomic `Config.QueryFilterEpoch()` + `lastRawBucketCount`, use `ImageStore.idIndex` for `O(1)` lookups, never acquire `Config.mu` inside per-image loops, and coalesce rapid `CmdNext` bursts.

6.  **Never Downgrade Lossless PNG Masters (`downloader.go`, `file_manager.go`, `msix_windows.go`)**:
    *   **Rule**: Raw Masters keep untouched upstream bytes and original extension (`.jpg`, `.jpeg`, `.png`, `.webp`), resolved via `FileManager.ResolveMasterPath(id)`. `.png` Masters, Focus Mode canvases, and extensionless fallbacks must encode derivatives and staged desktop wallpapers as lossless `.png` (`png.BestSpeed`), never `.jpg`.

7.  **Container Identity vs. Structured Origin Provenance (`provider.go`, `store.go`, `downloader.go`, `config.go`, `ui.go`)**:
    *   **Rule**: Images re-served through `LocalFolder` `(AI Added)` packs or `Favorites` keep container routing (`Provider`, `ID`, `SourceQueryID`) for `Source Mix` balancing while preserving `SourceProvider` & `SourceID` (`EffectiveProvider()` / `EffectiveSourceID()`) across compatibility checks, Virtual Framing, processing flags, bidirectional `AvoidSet`, and `By:` vs. `In:` tray attribution.

## 4. Known Concurrency Decisions

### 4.1 Ticker Pointer Comparison (Intentionally Lockless)
The `ChangeWallpaperFrequency` ticker goroutine compares `wp.ticker != currentTicker` without holding `downloadMutex`. This is a best-effort stale-ticker check; the worst case is one extra rotation call before the goroutine self-terminates. Acceptable trade-off vs. the complexity of an atomic pointer or done-channel approach.

### 4.2 `Sync.determineSyncAction` avoidSet Read (Practically Safe)
`determineSyncAction` reads `s.avoidSet` between snapshot and exclusive lock in `Sync()`. This is technically a data race, but `avoidSet` is only mutated by `Remove()` and `LoadAvoidSet()` — neither runs concurrently with `Sync()` in the current codebase. Documented as accepted technical debt.

### 4.3 Fair Dispatcher Architecture
The Dispatcher creates **one pump goroutine per active provider** (not a single global goroutine). Each pump applies provider-specific `rate.Limiter` delays *before* releasing jobs to the shared `jobChan`. This transforms unbounded concurrent network spikes into orderly bursts, ensuring fast providers are processed instantly while slow/strict providers are perfectly paced.

### 4.4 Provider Bulkheads & Circuit Breakers (Concurrency Isolation)
For extremely rigid providers (like Wikimedia's stringent 429 policies), Spice employs **Bulkheads** (1-slot semaphores) at the API polling level, and **Global Circuit Breakers** at the transport layer. This isolates strict domains so their failures, pacing, and HTTP 429 cooldown limits never stall the generic orchestrator or other providers.

## 5. Favorites Data Lifecycle

### 5.1 State Locations

| Location | Purpose | Key |
| :--- | :--- | :--- |
| `favorite_images/` folder | Source image files | Filename (e.g., `Wallhaven_21z536.jpg`) |
| `favorite_images/metadata.json` | Attribution & product URL per file | Filename as key |
| `favProvider.favMap` (in-memory) | O(1) "is this ID favorited?" lookup | Image ID (filename sans extension) |
| `image_cache_map.json` (store) | Full image metadata incl. Provider, IsFavorited | Image ID |

### 5.2 Favorite Flow (Add)

```mermaid
sequenceDiagram
    participant User
    participant Plugin as "Plugin.ToggleFavorite"
    participant FavProv as "Favorites Provider"
    participant Store as ImageStore

    User->>Plugin: Click "Favorite"
    Plugin->>FavProv: AddFavorite(img)
    Note right of FavProv: "1. favMap[img.ID] = true"
    Note right of FavProv: "2. Async: copy file to favorites folder"
    Note right of FavProv: "3. Async: update metadata.json"
    Plugin->>Store: SetFavorited(img.ID, true)
    Plugin->>Plugin: RequestFetch("Favorites")
    Note right of Plugin: "Next fetch: Favorites provider returns image"
    Note right of Plugin: "Store.Add() override: Provider → Favorites"
```

**Result**: Single store entry with `Provider=Favorites, IsFavorited=true`.

### 5.3 Unfavorite Flow (Remove)

```mermaid
sequenceDiagram
    participant User
    participant Plugin as "Plugin.ToggleFavorite"
    participant FavProv as "Favorites Provider"
    participant Store as ImageStore

    User->>Plugin: Click "Remove Favorite"
    Plugin->>FavProv: RemoveFavorite(img)
    Note right of FavProv: "1. delete(favMap, img.ID)"
    Note right of FavProv: "2. Async: delete file + metadata entry"

    alt Provider == Favorites
        Plugin->>Store: Remove(img.ID) [deep delete]
        Note right of Plugin: "Auto-advance monitors showing this image"
    else Original provider
        Plugin->>Store: SetFavorited(img.ID, false)
    end
```

### 5.4 Startup Reconciliation

On `Activate()`, a 3-phase cleanup handles stale state:

```
Phase 1: loadInitialMetadata() [in NewProvider()]
  ├── Read metadata.json → build favMap
  ├── Validate each favMap entry against files on disk (glob)
  └── Orphans found? → delete from favMap + rewrite metadata.json

Phase 2: LoadCache() [in Activate()]
  └── Load image_cache_map.json into store (may contain stale entries)

Phase 3: reconcileFavorites() [in Activate()]
  ├── For each image in store:
  │   ├── If Provider=Favorites && favMap says false:
  │   │   └── store.Remove() — dead entry, source file gone
  │   └── If IsFavorited != favMap[ID]:
  │       └── store.SetFavorited() — correct stale flag
  └── Log summary of corrections
```

**`IsFavorited()` source of truth**: The `favMap` is authoritative. All images are validated against it.

### 5.5 Store.Add() Override Rule

When a Favorites-provider image is added with an ID that already exists (from the original provider), the store **replaces** the existing entry. `Provider` changes, `FilePath` changes, `Seen` state is preserved. The store always has **one entry per image ID**, never duplicates.

## 6. Schema-Driven UI Architecture (Hexagonal / Ports & Adapters)

Providers never import or create Fyne widgets directly. They declare their UI needs using pure Go structs, and a central rendering engine translates those structs into framework widgets.

### 6.1 The Boundary

```
┌─────────────────────────────────────────────────────────────────┐
│  INNER RING (Pure Go — zero framework imports)                  │
│                                                                 │
│  pkg/wallpaper/               → Wallpaper rotation engine       │
│  pkg/provider/provider.go     → Domain interfaces               │
│  pkg/api/                     → Local REST API HTTP server      │
│  pkg/i18n/                    → Pure Go locale & translations   │
│  util/eula.go                 → Decoupled PreferenceStore       │
│  pkg/ui/schema/schema.go      → PORT: UI contract (ItemSchema)  │
│  pkg/ui/schema/museum.go      → Schema helpers (museum template)│
│  pkg/ui/setting/setting_mgr   → PORT: SettingsManager interface │
│  pkg/wallpaper/providers/*    → Domain logic (100% Fyne-free)   │
└─────────────────────────────────────────────────────────────────┘
                              ▲
                              │  Returns *schema.PanelSchema
                              │
┌─────────────────────────────────────────────────────────────────┐
│  OUTER RING (Framework-coupled — Fyne)                          │
│                                                                 │
│  ui/settings_manager.go       → ADAPTER: RenderSchema()         │
│  ui/ui.go                     → Application shell & tray        │
└─────────────────────────────────────────────────────────────────┘
```

### 6.2 Schema Types (`pkg/ui/schema/schema.go`)

| Schema Type | Purpose |
|:---|:---|
| `BoolItem` | Checkbox/toggle with `ApplyFunc`, `EnabledIf`, `VisibleIf` |
| `TextItem` | Text entry with validation, debounce, `PostValidateCheck`, password masking |
| `SelectItem` | Dropdown with index-based value tracking |
| `SliderItem` | Continuous or stepped numeric slider (e.g., Frame Size `%`, Quick Bar delay) |
| `SecretItem` | API key/credential with `OnVerify` and `OnClear` (Transactional pattern) |
| `ButtonItem` | Simple action button |
| `AsyncButtonItem` | Button with loading state and background task |
| `ConfirmButtonItem` | Button with confirmation dialog |
| `HyperlinkItem` | Clickable URL |
| `LabelItem` | Static text or description |
| `QueryListItem` | Full query management list (toggle, delete, display, optional `MaxActive` quota & per-display pinning) |
| `DisplayTargetItem` | Per-collection display pinning button + modal (`All Displays` or specific monitors), staged via Apply Changes |
| `OAuthPickerItem` | OAuth + Picker workflow (Google Photos) |
| `FolderPickerItem` | Native directory selector (Local Folders) |
| `AppPickerItem` | Native executable/application selector with per-entry list and individual `Delete` buttons |
| `HorizontalRowItem` | Groups items side-by-side |

### 6.3 The Registry Pattern (Deferred Save)

Settings UI uses a **Deferred Save / Git-like Commit** model:

1. **Baseline Seeding**: `RenderSchema` creates widgets and mirrors initial values into the registry
2. **Live Comparison**: `OnChanged` handlers compare widget state against the registry baseline
3. **Reactive State**: `EnabledIf` / `VisibleIf` for dynamic control, `SetValue()` for cross-widget updates
4. **Atomic Commit**: "Apply" executes all queued `ApplyFunc` callbacks and promotes Live → Baseline

### 6.4 The Transactional UI Pattern (Credentials)

For `schema.SecretItem`, Spice bypasses the deferred model:
- Verification only occurs when "Verify & Connect" is explicitly clicked
- On success: key is saved immediately, baseline is seeded, field locks via `EnabledIf`
- All verification transactions MUST include a timeout (standard: 10s) via `context.WithTimeout`

### 6.5 The Generic Action Pattern (Query Lists)

`schema.QueryListItem` uses an **Explicit Action Contract**:
- `DeleteLabel`: Provider can rename the button (e.g., "Clear")
- `ForceActionEnabled`: Overrides `Managed` check (for Favorites)
- `DeleteConfirmMessage`: Provider-specific warnings
- `GetDisplayText` / `GetDisplayURL`: Pure functions for custom rendering

### 6.6 UI Services

Providers use `SettingsManager` interface methods for dialogs — **never** direct Fyne `dialog.*` imports:
- `sm.ShowError(err)`, `sm.ShowConfirm(title, message, callback)`
- `sm.ShowAddQueryDialog(cfg, url, desc, onAdded)`, `sm.OpenURL(urlString)`

## 7. Provider Implementations

Key logic patterns for the major providers in `pkg/wallpaper/providers/`. **All providers are 100% Fyne-free**.

### 7.1 Wallhaven (`wallhaven.go`)
- **Regex Router**: Rigorous URL parsing (`UserFavoritesRegex`, `SearchRegex`)
- **API Key Hygiene**: `ParseURL` strips `apikey` params. Keys stored in OS keychain, masked via `schema.SecretItem`

### 7.2 The Met Museum (`met.go`)
- **Schema Template**: `schema.CreateMuseumSettingsPanel()` for standardized museum header + `Display as Framed Gallery` toggle
- **Parallel Fetching**: `errgroup` with concurrency limit (`5`)
- **Policy-Free Catalog Adapter**: Returns untouched artwork dimensions/URLs without pre-filtering aspect ratios — downstream `SmartImageProcessor` and `VirtualFramer` decide compatibility per connected monitor

### 7.3 Favorites (`favorites.go`)
- **Worker Pattern**: File IO via `jobChan` + `runWorker` loop
- **FIFO Garbage Collection**: Enforces `MaxFavoritesLimit`, deletes oldest by `ModTime`
- **Metadata Sidecar**: `metadata.json` for Attribution and Product URL

### 7.4 Local Folders (`localfolder.go`)
- **Cross-Platform Picker**: `schema.FolderPickerItem` (Windows uses `cfd` shell picker)
- **Recursive Scanning**: `filepath.WalkDir` with early-exit optimization

## 8. Smart Fit 2.0 — Image Processing Pipeline

The imaging engine (`pkg/wallpaper/smart_image_processor.go`, `pkg/wallpaper/crop_strategies.go`) is the core of Spice's content-aware cropping. It uses the **Strategy Pattern** to select the best cropping approach for each image.

### 8.1 Pipeline Overview

```
FitImage(img, targetW, targetH)
  │
  ├── SmartFit Off?        → return original
  ├── CheckCompatibility() → reject incompatible aspect ratios
  ├── Exact match/aspect?  → simple resize
  │
  ├── 1. analyzeFace()     → pigo face detection
  ├── 2. calculateEnergy() → luminance std-dev (entropy proxy)
  ├── 3. checkQualityGate()→ Quality mode rejection/rescue
  ├── 4. selectStrategy()  → pick crop strategy
  └── 5. strategy.Apply()  → execute crop + resize
```

### 8.2 The Entry Point: `FitImage()`

Every image passes through `FitImage()` before being saved as a derivative. The function runs a fixed sequence:

1. **Compatibility Check**: `CheckCompatibility()` applies aspect ratio thresholds based on SmartFit mode (Quality vs Flexibility). Quality mode rejects large mismatches; Flexibility mode uses a dynamic threshold scaled by image surplus resolution
2. **Fast Paths**: Exact dimension matches or matching aspect ratios skip the full pipeline and go straight to resize
3. **Analysis Phase**: Face detection (pigo) and energy calculation run unconditionally (both are needed for strategy selection and gate checks)
4. **Quality Gate**: In Quality mode, images outside the aspect threshold are rejected — unless a strong face is detected ("Face Rescue"), which overrides the rejection
5. **Strategy Selection**: `selectStrategy()` picks the best crop approach (see below)
6. **Execution**: The chosen strategy's `Apply()` is called

### 8.3 Strategy Selection: `selectStrategy()`

The decision tree, in priority order:

```go
1. Flexibility Mode + No Face + Low Energy → SmartPanStrategy (center)
   // Flat images (sky, solid backgrounds) — entropy crop would pick noise
   
2. Face Found + FaceCrop Enabled → FaceCropStrategy
   // Tight crop centered on the face bounding box
   
3. Face Found + FaceCrop Disabled → SmartPanStrategy (face center)
   // "Face Boost" — max crop panned toward the face
   
4. Default (no face) → EntropyCropStrategy
   // Smartcrop analysis → extract center → SmartPan
```

> **Critical**: Face detection and smartcrop are **completely separate paths**. When a face is found, smartcrop is never called. The face center becomes the pan target directly.

### 8.4 The Three Crop Strategies

All strategies are defined in `crop_strategies.go` and implement the `CropStrategy` interface.

#### FaceCropStrategy ("Face Crop")
- **When**: Face detected AND `FaceCropEnabled=true`
- **Logic**: `cropAroundFace()` builds a crop rectangle tightly centered on the face bounding box, sized to match the target aspect ratio. The crop dimensions are the maximum that fits the target aspect, centered on the face center point
- **Result**: Aggressive zoom on the face — the face IS the composition. Surrounding scene may be heavily cropped
- **Use case**: Portrait-style images where the subject's face is the primary interest

#### SmartPanStrategy ("Face Boost" / Center Fallback)
- **When**: Face detected but `FaceCropEnabled=false`, OR low-energy fallback
- **Logic**: `smartPanAndResize()` calculates the **largest possible crop** matching the target aspect ratio, then **pans** it so the given center point (face center or image center) is included. The crop is clamped to image bounds
- **Result**: Preserves maximum scene context while ensuring the focal point is in frame
- **Use case**: Landscape images with a person — keep the scenery, just make sure the face isn't cut off

#### EntropyCropStrategy (Smartcrop Fallback)
- **When**: No face detected (the default fallback)
- **Logic**:
  1. Calls `muesli/smartcrop.FindBestCrop()` which generates thousands of candidate crop rectangles and scores each on edge detail (Green channel), skin tone (Red channel), and saturation (Blue channel). The scoring favors center-biased compositions with rule-of-thirds bonuses
  2. Extracts the **center point** of the winning crop
  3. Passes that center to `smartPanAndResize()` (same function as Face Boost)
- **Feet Guard**: If smartcrop selects a crop starting very far down the image (suggesting the algorithm locked onto feet/ground texture), the strategy falls back to a center crop. The threshold relaxes for high-energy images and stays strict for low-energy (sky/ground) images
- **Result**: Content-aware crop based on visual interest regions

### 8.5 The Convergence Point: `smartPanAndResize()`

All three strategies ultimately converge on this function. It takes a center point and:

1. Calculates the **largest possible crop** matching the target aspect ratio (constrained by whichever image dimension is the limiting factor)
2. Centers the crop rectangle on the given point
3. Clamps to image bounds (slides the rectangle if it extends past edges)
4. Sub-images the crop region
5. Resizes to the exact target dimensions using Lanczos resampling

This is why the crop anchor feature can integrate cleanly — it just needs to provide a center point to this existing function.
## 9. Extension Guide

### 9.1 Adding a New Provider
1. Create package: `pkg/wallpaper/providers/myprovider`
2. Implement `provider.ImageProvider` — return `*schema.PanelSchema`, not Fyne widgets
3. Register via `wallpaper.RegisterProvider()`
4. Run `go generate ./...` (or `make gen`) — auto-discovery via `gen_providers`
5. To disable: add a `.disabled` file to the provider directory

### 9.2 UI Standardization
- Use `schema.AddQueryConfig` for add-query modals
- For museums: `schema.CreateMuseumSettingsPanel()`

## 10. Centralized Museum Curation (`pkg/curation`)

Museum curated tours live in `docs/collections/<name>.json` (the single source of truth) and are served through `pkg/curation.Manager` (`curation.GetManager().GetCollection(p.ID())`) with a 3-tier offline-resilient hierarchy:
1. **Remote GitHub OTA (`SyncAll`)**: Fetches updated `docs/collections/<name>.json` from `raw.githubusercontent.com` during nightly refresh (when `Museum Collection OTA` is enabled).
2. **Local Disk Cache**: Falls back to `<AppData>/Spice/cache/curation/` when offline or timed out.
3. **Embedded Binary Snapshot**: Falls back to `pkg/curation/zz_generated_provider_map.go` (generated by `cmd/util/sync_collections/main.go`) on fresh offline installs or when the binary is newer than the cached file.

## 11. Development Environment & Secrets

### 11.1 The `.spice_secrets` File
Create in project root (git-ignored). Format: `KEY=VALUE`.

### 11.2 The `load_secrets` Helper
```powershell
. .\load_secrets.ps1  # PowerShell
source ./load_secrets.sh  # Bash
go run cmd/spice/main.go
```

The `Makefile` handles this automatically via `cmd/util/load_secrets/main.go`.

## 12. Internationalization & Localization (i18n)

### 12.1 Translation Architecture
- `i18n.T("key")`: Standard retrieval
- `i18n.Tf("key", map)`: Templated (Go `text/template`)
- `i18n.N("key", count)`: Pluralized
- Translations embedded via `//go:embed` from `pkg/i18n/translations/*.json`

### 12.2 The `gen-i18n` Tool
- **Generate**: `make gen-i18n` — scans source for i18n calls, updates all language files
- **Check**: `make check-i18n` — CI gate for stale/missing/untranslated keys

### 12.3 Allowlists
- `allowIdenticalToEnglish`: Proper nouns, loanwords, brand names
- `dynamicI18nKeys`: Keys used via variables, invisible to static scanner

### 12.4 Adding New Strings
```bash
i18n.T("My New String")     # 1. Write code
make gen-i18n                # 2. Generate (auto-adds to en.json)
make check-i18n              # 3. CI verifies sync
```

### 12.5 Adding a New Language
1. Create `pkg/i18n/translations/[code].json` with `"_meta_name"` key
2. Run `make gen-i18n` — auto-generates language registry

### 12.6 Tray Menu Constraints (Critical)
- **Brevity**: Windows calculates tray width from longest item
- **Mnemonic Safety**: Use `+` not `&` as separator
- **Sanitization**: Dynamic strings must pass through `SanitizeMenuString`
- **Rune-Aware Truncation**: Always `[]rune` before slicing

## 13. UI Configuration & Staged Persistence Rules

### 13.1 Staged "Apply Changes" vs. Immediate List Actions (Zero Double-Persistence)
`SettingsManager` (`ui/settings_manager.go`) enforces a strict boundary between **Staged Controls** and **Immediate List/Transactional Controls** (see §6.3–6.5):
- **Staged Controls (`BoolItem`, `TextItem`, `SelectItem`, `SliderItem`, `AppPickerItem`, `DisplayTargetItem`)**: Mutate UI memory **only** while the user edits widgets, comparing live state against `sm.registry[name]` to enable or disable **"Apply Changes"**. Their `ApplyFunc` closures (followed by `OnSettingsSaved` → `cfg.Save()` and optional `RefreshImagesAndPulse` when `NeedsRefresh: true`) run **only when the user clicks "Apply Changes"**. Never mutate `Config` inside intermediate button/list handlers while also lighting up "Apply Changes".
- **Transactional / Immediate Controls (`SecretItem` Verify/Clear, `OAuthPickerItem`, `FolderPickerItem`, `QueryListItem` add/remove/toggle in Full Edition)**: Persist directly via thread-safe `*Config` methods (`c.save()`) as explicit user transactions without marking the staged "Apply Changes" bar dirty.
- **Programmatic Widget Sync**: `sm.SetValue(name, val)` updates a widget visually without marking it dirty for "Apply Changes".

### 13.2 Schema Modifiers
When building settings panels, use schema decorators rather than raw Fyne widgets:
- `IsNumeric: true` (on `schema.TextItem`): Enforces numeric-only input on the `fyne.Entry` widget, ensuring integer parsing doesn't panic in the `ApplyFunc`.

## 14. Tune Image Actor Synchronization

The "Tune Image" feature allows users to manually specify crop anchors and toggle the Virtual Museum Frame. Because Spice uses an Actor Model (where each monitor is an independent `MonitorController` goroutine), the UI cannot synchronously apply these changes.

### 14.1 The `OnWallpaperChanged` Channel Hook
To ensure the Tune Image dialog stays open with a "processing" overlay until the backend has finished regenerating the wallpaper, we use a temporary hook:
1. The UI layer calls `PluginManager.ShowTuneImagePopup` with an `onSelect` callback.
2. Inside `onSelect`, the plugin intercepts the `MonitorController`'s `OnWallpaperChanged` callback.
3. It temporarily replaces the callback with a closure that sends a signal over a Go `chan struct{}`.
4. The plugin issues the asynchronous command (`SetTuningOptions`).
5. A `select` block waits for either the `done` channel signal (indicating the Actor has finished cropping and applying the new wallpaper) or a 10-second timeout (to prevent UI deadlock if the actor crashes).
6. Once the signal is received, the original callback is restored, and the UI overlay is dismissed.

This pattern safely bridges the synchronous UI world with the asynchronous Actor world without introducing mutex locks onto the hot path.

### 14.2 The Mode Change Problem (Dynamic 3rd Gate)
When a user opens the Tune Image dialog, they may change global settings (like switching from Quality Mode to Flexibility Mode) before clicking Apply. 

If the image was originally downloaded under Quality Mode and mathematically rejected (e.g., tagged with `incompatible:3440x1440` in Gate 2), the system cannot blindly trust that stale tag. To solve this, the pipeline implements a **3rd Compatibility Gate** immediately before generating derivatives (`Step 3: Ensure Derivatives`).

This 3rd gate dynamically re-evaluates the math using the *current* global settings. If the user switched to Flexibility Mode, the image may now pass the math check. The 3rd gate ignores the stale `incompatible` tag, allows the crop to proceed, and overwrites the metadata. This guarantees the UI lock state correctly syncs with the underlying pipeline logic.

## 15. Activity Gate & OS Activity Detection (`pkg/activity` & `pkg/wallpaper/activity_gate.go`)

The `ActivityGate` automatically suppresses automatic wallpaper rotation (`CmdNextAuto`) and background fetches (`RequestFetch` / nightly refresh) during games, fullscreen apps, presentations, or low battery.

### 15.1 Suppression vs. User Pause Invariant
- `ActivityGate` sets an atomic flag `wp.gateSuppressed` (`*util.SafeFlag`) and **never** mutates `mc.State.Paused` or `cfg.MonitorPauseStates`.
- This guarantees that user-paused monitors remain paused after a game exits, and crash/restart cannot persist temporary gate suppression as a permanent user pause.
- Manual `CmdNext` and `CmdPrev` bypass `IsSuppressed()`; manual unpausing via the tray menu calls `gate.NotifyUserUnpaused()` to immediately release suppression and start the configurable grace period (`GateGraceMinutesPrefKey`).

### 15.2 Detection Signals (15-Second Polling + Out-of-Band `Wakeup()`)
1. **Foreground Allowlist (`GameProcesses` in `Config`)**: Immediate engagement when `ForegroundProcess()` matches an executable in `cfg.GetGameProcesses()`. On Windows, falls back to `CreateToolhelp32Snapshot` (`processExeNameBySnapshot`) when `OpenProcess` is denied by elevated or anti-cheat game processes.
2. **OS Shell & Window Geometry**:
   - **Windows**: Combines `SHQueryUserNotificationState` (`QUNS_BUSY`, `QUNS_RUNNING_D3D_FULL_SCREEN`, `QUNS_PRESENTATION_MODE`) with foreground borderless-fullscreen geometry (`(style & wsCaption) == wsCaption`).
   - **macOS**: Evaluates `CGWindowListCopyWindowInfo` with >=50% display/window overlap attribution and `pmset -g batt`.
3. **3D GPU Load (Windows S5)**: Samples PDH `\GPU Engine(*engtype_3D*)\Utilization Percentage` (`PdhGetFormattedCounterArrayW`) and engages when the foreground PID sustains >=30% 3D utilization across 2 consecutive ticks.
4. **Battery Saver**: Engages when discharging at or below threshold (10/15/20/25%) and latches until AC power is connected or charge recovers by +10%.

## 16. v3 Subsystems: Edition Policy, Capability Interfaces, Quick Bar, MCP & Ask Chilli

1. **Edition Policy (`pkg/wallpaper/edition_policy.go`)**:
   - Centralizes Full Edition vs. Spice Lite (`-tags lite`) rules: Lite caps active queries to `1` museum, `1` local folder, and `1` public Wallhaven search (`GetEffectiveQueries`), while locking Pexels, Google Photos, Wallhaven Sync, Per-Display Pinning, Focus Mode, MCP, and Ask Chilli without destroying saved user config.
2. **Open/Closed Provider Capability Interfaces (`pkg/provider/provider.go`)**:
   - Zero `switch providerID` branches in `pkg/wallpaper/`, `pkg/askchilli/`, `pkg/api/`, or `ui/`. Features dispatch polymorphically via `CatalogSearchProvider`, `SearchQueryProvider`, `ExclusionQueryProvider`, `ResolutionAwareProvider`, `PacedProvider`, `Syncer`, `RemoteConfigSyncer`, `ThumbnailProvider`, and `GalleryProvider`.
3. **Floating Quick Bar (`pkg/hotkey/core/` & `pkg/hotkey/native/`)**:
   - Pure-Go `Controller`, `LeftModGate`, and 4-zone vector `hudrender` (`pkg/hotkey/core`, zero Fyne/OS imports) paired with native non-activating overlays (Win32 `WS_EX_LAYERED | WS_EX_NOACTIVATE` Raw Input thread; macOS lock-free `atomic.Pointer` Carbon/NSEvent + borderless `NSPanel`, zero Accessibility permissions). Supports progressive 15-use zone-label onboarding (`QuickBarStyleMode`).
4. **Opt-In Stateless Streamable-HTTP MCP Server (`pkg/api/mcp*.go` & `pkg/wallpaper/mcp_*.go`)**:
   - Disabled by default; dedicated port `49453` (`127.0.0.1` or private LAN/Tailscale `0.0.0.0` with RFC 1918 + Host/Origin guards), keeping `/local/` strictly on `127.0.0.1:49452`. Exposes 11 tools including one-shot `show_wallpaper_now` and multi-museum `(AI Added)` packs under `ai_collections/`.
5. **Ask Chilli 11-Language Offline Spotlight (`pkg/askchilli/`, `ui/chillihost/`, `ui/chillirender/`, `pkg/ui/fontstack/`)**:
   - Pure-Go two-stage offline NLU across all 11 production languages (`en`, `de`, `es`, `fr`, `it`, `ja`, `pt`, `ru`, `uk`, `zh`, `zh-Hant`): Stage-1 `bytectlgo/hassil` Vellum FST (`< 5 ms`, `0 MB` idle RAM) + Concept-to-English FSTs, backed by Stage-2 pure-Go Hugot (`gomlx`) INT8 `TaylorAI/bge-micro-v2` (`~18 MB` embedded via `!lite`, lazy-loaded on first ambiguous query) and routed onto the same internal controller methods used by MCP.

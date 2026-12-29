# Spice Project Rules & Architectural Invariants

Before planning or modifying code in Spice, follow these non-negotiable architectural boundaries. For deep reference, see [`docs/internal_developer_context.md`](docs/internal_developer_context.md) and [`docs/architecture.md`](docs/architecture.md).

---

## 0. Pre-Plan Architectural Alignment, Full-Lifecycle Audit & User Decision Gate

Before drafting or locking in any implementation plan (whether executing directly or writing a plan for another model), complete this 4-step architectural audit:

1. **Treat Existing Predicates & Boundaries as Canaries (Never Local Obstacles to Bypass)**:
   - Whenever a proposed feature requires bypassing, special-casing, or splitting an existing capability flag, provider archetype, or UI persistence pattern (e.g., `SupportsUserQueries() == false`, `Managed`, `ProviderType`, `EditionPolicy`, or staged `ApplyFunc` vs. immediate list actions), **stop** and `git grep` **every** reader and branch on that predicate and data collection across the codebase to identify the domain invariant it protects.
2. **Trace the Full Entity Lifecycle (Never Just `Add` + `Fetch`)**:
   - Before adding new state variants or extending an existing persisted collection (`Config.Queries`, `AvoidSet`, `ImageStore`, preferences) across categories, trace all 5 lifecycle stages:
     1. **Cold-boot load, migrations & orphan pruners** (`loadFromPrefs`, `config_migrations.go`, `Sync*`, `Store.Sync` — verify startup migrations or nightly GC will not prune, deactivate, or starve cache quota for the new state).
     2. **Edition & quota policy** (`edition_policy.go`, `EffectiveQueries` — verify Full vs. Lite limits and upgrade/downgrade paths).
     3. **Panel persistence paradigm** (never silently mix staged `"Apply Changes"` controls with immediate-persist `QueryListItem` mutations inside the same panel).
     4. **Derived UI chrome & counters** (`createTitleFunc` `(N active)` accordion badges, tray summaries, empty/disabled states).
     5. **Teardown, reset & delete paths** (`Remove*`, `ClearCache`, `Reset*`).
3. **Audit Cross-Surface CRUD Parity (GUI vs. Tray/Hotkeys vs. MCP/API)**:
   - Whenever a feature creates or mutates persisted state from one surface (e.g., MCP/API or hotkeys), check whether a GUI-only user in Preferences has symmetric create, view, edit/toggle, and delete controls. Never silently introduce "orphan" persisted state that can only be created via MCP/API and half-managed in the GUI.
4. **Mandatory Pre-Plan User Decision Gate (Surface Friction Upfront)**:
   - If steps 1–3 uncover an invariant conflict, persistence-paradigm mismatch, or GUI-vs-MCP asymmetry, **call it out explicitly to the user with concrete options, risks, and trade-offs BEFORE locking the plan** — never bury a hybrid workaround inside an implementation plan to force a "yes".

---

## 1. Hexagonal, Port & Capability-Interface Architecture (Strict Separation & Open/Closed)

Spice strictly separates its Pure-Go Domain Core (Inner Ring) from its Fyne UI Adapter (Outer Ring):

1. **Domain Configuration & Persistence (`pkg/wallpaper/config.go` & `pkg/wallpaper/const.go`)**:
   - `Config` in `pkg/wallpaper/config.go` is the **sole owner** of domain state, normalization, deduplication, and persistence.
   - Structured settings (`Queries`, `AvoidSet`, `MonitorPauseStates`, `GameProcesses`, `MuseumFraming`, `Tuning`, etc.) are fields on `Config`, deep-copied in `c.save()` (serialized to `WallhavenConfigPrefKey` JSON), and loaded/migrated in `loadFromPrefs()`.
   - Scalar preferences use `Preferences` keys defined in `pkg/wallpaper/const.go`.
   - All domain mutation and list manipulation methods (`Add*`, `Remove*`, `Enable*`, `Disable*`, `Get*`, `Set*`) **must** live as thread-safe (`c.mu`) methods on `*Config` in `pkg/wallpaper/config.go` and call `c.save()`.

2. **Declarative Schema Port (`pkg/ui/schema/schema.go` & `pkg/ui/setting/setting_manager.go`)**:
   - `pkg/ui/schema/schema.go` defines pure-Go declarative structs (`BoolItem`, `TextItem`, `SelectItem`, `SliderItem`, `AppPickerItem`, `FolderPickerItem`, `QueryListItem`, `SecretItem`, etc.).
   - **Zero Fyne imports** are permitted in `pkg/ui/schema/`, `pkg/wallpaper/`, `pkg/wallpaper/providers/`, `pkg/hotkey/core/`, or `pkg/hotkey/native/`.

3. **Declarative Builders (`pkg/wallpaper/ui_builder.go` & `pkg/wallpaper/providers/*`)**:
   - Builders must be **100% declarative**. They only map `b.plugin.cfg` getters and domain methods (`InitialValue`, `ApplyFunc`, `GetQueries`, etc.) onto `schema.*` structs.
   - **Never** put string-splitting, parsing, deduplication, or business logic inside `ui_builder.go` or provider UI methods.

4. **Isolated Fyne Adapter (`ui/settings_manager.go` & `ui/ui.go`)**:
   - `ui/settings_manager.go` is the **only** place that translates `schema.*` structs into Fyne widgets and OS dialogs (`ui/picker_*.go`).
   - All settings widgets must participate in `SettingsManager`'s **Registry Pattern**:
     - Seed initial baseline into `sm.registry[name]`.
     - Register live getter in `sm.valueGetters[name]` and apply wrapper in `sm.applyFuncs[name]`.
     - Compare live value against baseline on user interaction; call `sm.SetSettingChangedCallback(name, ...)` when dirty or `sm.RemoveSettingChangedCallback(name)` when reverted, followed by `sm.checkAndEnableApply()`.
   - **No Double-Persistence (Staged vs. Immediate)**: Any widget that participates in the **"Apply Changes"** workflow (`BoolItem`, `SelectItem`, `TextItem`, `SliderItem`, `AppPickerItem`) **must stage changes in UI memory** and **only** write to `Config` when `ApplyFunc` is invoked by clicking **"Apply Changes"**. Never mutate `Config` on intermediate add/delete button clicks while also lighting up **"Apply Changes"**.
   - **One-Way Port Data Flow (`PluginManager`)**: When the inner ring (`pkg/wallpaper/`) calls a `PluginManager` port method (e.g., `ShowTuneImagePopup`), it must snapshot all needed monitor/image state (`displayLabel`, `monitorBounds`, `currentOpts`, `effectiveOpts`) under `mc.mu.RLock()` and pass it as arguments across the port. The outer UI adapter (`ui/ui.go`) must **never** reach back into `wallpaper.GetInstance()` to re-query state the caller already had.
   - **Gotcha**: `sm.SetValue(name, val)` is strictly for programmatic UI synchronization and **does not** trigger `OnChanged` or mark a setting dirty for the "Apply Changes" button.

5. **Open/Closed Provider & Plugin Capability Interfaces — Zero `switch providerID` in Engine, API, or UI (`pkg/provider/provider.go` & Ports)**:
   - **Never** hardcode `switch providerID` (`case "Wallhaven":`, `case "Pexels":`, `case "Wikimedia":`), provider-specific query/URL syntax builders, or provider-specific credential checks (`if providerID == "Pexels" { cfg.GetPexelsAPIKey() }`) inside `pkg/wallpaper/`, `pkg/api/`, or `ui/`.
   - Whenever a feature varies in syntax/behavior per provider or is supported by only a subset of providers (e.g., natural-language search compilation, negative-tag exclusion filtering, resolution push-down, rate pacing, custom headers, sync, gallery generation), define narrow, interface-segregated **capability interfaces** in `pkg/provider/provider.go` (for example, base `SearchQueryProvider` vs. extended `ExclusionQueryProvider`, `ResolutionAwareProvider`, `PacedProvider`), implement each provider's native grammar and readiness check inside `pkg/wallpaper/providers/<name>/`, and dispatch polymorphically via `p.(provider.<Capability>)` so adding a new provider requires **zero** edits to core engine or API packages.
   - Apply the same rule across plugin/OS/transport boundaries (`PluginManager`, `MCPWallpaperController`, hotkey `HostAdapter`): communicate exclusively through narrow hexagonal port interfaces rather than concrete cross-package type switches.

---

## 2. Concurrency & Lock Hierarchy

Acquire locks strictly in this order to prevent deadlocks:
```text
wp.monMu -> mc.mu -> store.mu -> saveMu
```
- `wp.downloadMutex`, `wp.globalFetchMu`, `wp.queryCancelMu`, `wp.providerCooldowns.mu`, `favProvider.mu`, and `gate.mu` are independent and must **never** be nested with `wp.monMu` or `mc.mu`.
- `wp.shownMu` (guards `wp.shownImages`, the cross-monitor "image on screen" record used by `claimImage`) is a **leaf lock**: it may be taken while holding `wp.monMu` or `mc.mu`, but nothing else may be acquired while holding it.
- **Never hold `wp.monMu` when calling into Fyne (`fyne.Do`, widget updates, or tray menu updates)**. Snapshot state under `monMu`, release the lock, and then invoke Fyne.
- Window creation or UI mutation from background goroutines (e.g., HTTP API handlers or OS file picker goroutines) **must** use `fyne.Do(...)`.
- **Strict Actor Channel Discipline (`MonitorController` in `pkg/wallpaper/monitor_controller.go`)**:
  - Each monitor is an independent Actor whose `mc.Run()` loop is the **sole writer** of `mc.State` and the **sole caller** of `mc.os.SetWallpaper(..., mc.ID)`.
  - **Never** call `mc.os.SetWallpaper` or mutate `mc.State` directly from `Plugin` (`pkg/wallpaper/wallpaper.go`) outside the actor channel. All monitor transitions (`CmdNext`, `CmdNextAuto`, `CmdPrev`, `CmdPause`, `CmdDelete`, `CmdFavorite`, `CmdUpdateShuffle`, `CmdSyncState`, `CmdTuningStart`, `CmdTuningEnd`, etc.) **must** be dispatched via `wp.dispatch(monitorID, Cmd*)` → `mc.Commands` (or `mc.TuningChan`) and executed sequentially under `mc.mu.Lock()`.
  - Temporary system suppression (`ActivityGate`) uses `wp.gateSuppressed` (`*util.SafeFlag`) and must **never** overwrite per-monitor user pause state (`mc.State.Paused` / `c.MonitorPauseStates`).

---

## 3. Internationalization (i18n)

- All user-visible strings in UI schemas, `SelectItem.Options` dropdown items, notifications, and tray menus must use static `i18n.T("...")` or `i18n.Tf("...", map[string]any{...})` literals (never pass raw English struct strings into `SelectItem.Options`, as `gen_i18n` only checks `i18n.T` calls).
- Whenever adding or changing any `i18n.T` / `i18n.Tf` string, update all translation files in `pkg/i18n/translations/*.json` (note: non-English locales fail CI if a translation is identical to English unless allowlisted in `cmd/util/gen_i18n/main.go`).
- Always verify with:
  ```powershell
  go run ./cmd/util/gen_i18n/main.go --check
  ```

---

## 4. Golden Engine Rules (Never Remove)

1. **Safe Page Wrapping (`pkg/wallpaper/fetch_logic.go`)**: When `FetchImages` returns 0 results for `page > 1` with `err == nil`, always reset the query page counter to Page 1.
2. **Resolution Probing (`pkg/wallpaper/downloader.go`)**: Decoded image `Width` and `Height` must be persisted back to the `Store`.
3. **Backlog Healing (`pkg/wallpaper/fetch_logic.go`)**: Do not skip an existing store image if it is missing fitted derivatives for currently connected monitors.
4. **Never Upscale & Policy-Free Provider / Ground-Truth Funnel (`smart_image_processor.go`, `virtual_framer.go`, `fetch_logic.go`, `downloader.go`, `providers/*`)**:
   - Spice **never** upscales images (`imgWidth < targetWidth || imgHeight < targetHeight` must fail `CheckCompatibility` with `"insufficient size"`, and `VirtualFramer` must never rescue `"insufficient size"`).
   - Providers are **policy-free catalog adapters** (zero display/resolution/URL-substring filtering in providers). `ResolutionAwareProvider.WithResolution(q.URL, minW, minH)` is strictly a search-query push-down hint invoked in `fetch_logic.go` using component-wise `(minW, minH)` across connected displays targeted by the query (never invoked on Master download URLs in `ensureMaster`).
   - API metadata `Width`/`Height` is an untrusted pre-download Gate 0 hint; `probeDimensions(masterPath)` (`image.DecodeConfig`) must **always** run on the Master file and overwrite `img.Width`/`img.Height` with on-disk ground truth before Gate 2.7.
5. **Strict `O(1)` `Next` / `Prev` Rotation Hot Path (`monitor_controller.go`, `store.go`, `config.go`, `wallpaper.go`, `windows.go`)**:
   - Steady-state `Next`/`Prev` must remain `O(1)`: skip `reconcileShuffle` via atomic `Config.QueryFilterEpoch()` + `lastRawBucketCount`, use `ImageStore.idIndex` for `O(1)` `GetByID` / `FilterIDsExcludingQueries`, never acquire `Config.mu` inside per-image loops, dispatch manual `CmdNext` (not staggered `CmdNextAuto`) on `SetNextWallpaper(-1, true)`, coalesce rapid `CmdNext` bursts, and keep Win32 `monitorID -> DevicePath` cached.
6. **Centralized Provider Pacing, Cooldown & Starvation Backoff (`dispatcher.go`, `provider_cooldown.go`, `wallpaper.go`, `pkg/provider/provider.go`)**:
   - Never roll bespoke circuit breakers inside individual providers: use `PacedProvider` + fair-queuing `Dispatcher.pump`, the Engine's `ProviderCooldownTracker` (tunable in `tuning.json`, draining queued jobs on `429` or consecutive `401`/`403`/`5xx`/timeout failures), and `RequestFetch`'s `1m -> 5m -> 15m -> 60m` progressive starvation backoff (see `.agents/skills/spice-concurrency-and-engine/SKILL.md` §6).
7. **Never Downgrade Lossless PNG Masters & Raw Master Preservation (`const.go`, `downloader.go`, `monitor_controller.go`, `resolution.go`, `file_manager.go`, `store.go`, `msix_windows.go`)**:
   - **Raw Masters (`<downloadDir>/<ID>.<masterExt>`)** must retain their untouched upstream bytes and original extension (`.jpg`, `.jpeg`, `.png`, `.webp`) for archival fidelity, Local Favorites copying, and future re-cropping.
   - **Fitted / Virtual-Framed Intermediate Derivatives (`fitted/.../<WxH>/<ID>.<ext>`) and OS / MSIX Staged Desktop Wallpapers (`%USERPROFILE%\Pictures\SpiceWallpapers\monitor_<ID>_a.<ext>`)** **preserve the Master's format without ever downgrading lossless `.png` to `.jpg`**: `.png` Masters, Focus Mode canvases, and extensionless fallbacks **must** encode as **lossless `.png`** (`DerivativeExt = ".png"`, using `png.BestSpeed` lossless DEFLATE compression), while `.jpg`/`.jpeg` Masters encode at `imaging.JPEGQuality(95)`. **Never** convert `.png` derivatives to `.jpg`.
   - **Never assume a Master file has a hardcoded `.jpg` extension or infer it from `img.FilePath` / `DerivativePaths`** (which may point to a fitted derivative): always resolve existing raw Master files on disk via `FileManager.ResolveMasterPath(id)` across `.jpg`, `.jpeg`, `.png`, and `.webp`. *(Note: ephemeral in-memory MCP vision previews in `encodeMCPPreviewJPEG` are `<= 800px` LLM token payloads, never written to disk or used as desktop wallpapers.)*
8. **Container Identity vs. Structured Origin Provenance (`LocalFolder` Packs & `Favorites` — `provider.go`, `store.go`, `downloader.go`, `config.go`, `ui.go`)**:
   - Whenever an upstream image is re-served through a personal container (`LocalFolder` `(AI Added)` packs or `Favorites`), preserve **both** orthogonal identities via structured `metadata.json` sidecar fields (`"source_provider"` & `"source_id"` -> `provider.Image{SourceProvider, SourceID}` -> `img.EffectiveProvider()` / `img.EffectiveSourceID()`), never via hardcoded provider lists or hot-path regex/ID unwrapping:
     - **Container Routing (`img.Provider`, `img.ID`, `img.SourceQueryID`)** governs source-balanced rotation (`RotationBalanceSource`), `Source:` tray navigation, cache paths, and personal photo folder isolation (`SourceProvider == ""`, `SourceID == ""`).
     - **Origin Provenance (`framingProviderForImage(img)` / `img.EffectiveProvider()` / `img.EffectiveSourceID()`)** must be wired across **all 5 provenance consumers**: (1) `isCompatibleWithMonitor`, (2) `FitImage` `ProviderIDKey`, (3) `stampProcessingModeFlags` & `ImageStore.Sync` `isOtherProviderMuseumFlag` (note `"MuseumFraming:<ID>"` forces framing even on 16:9 crops and must **never** be listed in `isFrameEligibilityFlag`), (4) bidirectional `AvoidSet` (`Config.IsImageAvoided` + `MonitorController.deleteCurrent` / `ImageStore.Remove` recording `EffectiveSourceID()`, while keeping `Favorites` immune and personal folders isolated), and (5) System Tray attribution grammar (`wp.providers[img.EffectiveProvider()].GetAttributionType()` so museum/artist attributions render `"By:"` while personal folders render `"In:"`).

---

## 5. CI/CD, Testing & Cross-Platform Guardrails

1. **Never Modify `.github/workflows/` or Build Infrastructure Without Asking**:
   - Do **not** edit `.github/workflows/*.yml` or `makefile` to diagnose or work around a failing CI build, linter error, or test failure. Always ask the user first before touching CI/CD or release configuration.
   - Note that `golangci/golangci-lint-action` runs `golangci-lint` under Node's `child_process.exec` with a 1 MB output buffer: if `golangci-lint` fails with `exit with code null` on `macos-latest` or `windows-latest`, it means the compiler (`clang`/`gcc`/`go build`) dumped >1 MB of compile errors to `stderr` (not an OOM). Audit the branch's platform-specific files (`git diff origin/main...HEAD`) directly instead of changing CI flags.

2. **Diagnose Locally First — Never Use CI as a Trial-and-Error Loop**:
   - Do not blindly rerun failed CI jobs (`gh run rerun`) without first reproducing or probing the failure locally.
   - **Darwin CGO & Win32 Thread/Input Rules (see `.agents/skills/spice-native-os-and-cgo/SKILL.md`)**: When using ARC `.m` files, specify `#cgo CFLAGS: -x objective-c -fobjc-arc`, wrap every C entry point and GCD block in `@autoreleasepool`, and **never** hold a Go mutex across `dispatch_sync(dispatch_get_main_queue(), ...)` (use lock-free `atomic.Pointer` for main-thread callbacks). For non-ARC inline Objective-C, specify `#cgo CFLAGS: -x objective-c` and standard C casts (`(NSDictionary *)`, `(NSString *)`, `(CFDictionaryRef)`). On Windows, query `GetForegroundWindow()`'s thread `HKL` (never `GetKeyboardLayout(0)` on `HWND_MESSAGE` threads) and always `select` against `<-stopped` on Win32 thread-marshaling channels.
   - **Cross-Platform Path Normalization**: When extracting executable or file basenames from user strings that may originate on either Windows or macOS (e.g., `normalizeGameProcesses` in `pkg/wallpaper/config.go` or `normalizeProcessName` in `pkg/activity/activity.go`), split across **both** `/` and `\` (`strings.LastIndexAny(s, `/\`)`) instead of `filepath.Base`, which does not split on `\` when tests run on macOS/Linux.

3. **Hermetic Tests (Zero Un-Gated Live Network Calls or Real OS Keychain Access)**:
   - Unit tests must be deterministic and offline-safe using `httptest.NewServer` or a mock `http.RoundTripper` (see `pkg/wallpaper/providers/artic/artic_test.go`).
   - **Never Touch the Developer's Real OS Keychain / Windows Credential Manager in Tests**: `pkg/wallpaper/config.go` automatically engages `keyring.MockInit()` via `initKeyringForEnvironment(testing.Testing())` whenever linked into a `go test` binary. Never bypass `Config`'s keyring layer with raw OS credential calls in tests, and always call `keyring.MockInit()` + `t.Cleanup(keyring.MockInit)` in tests that mutate secrets or inject `keyring.MockInitWithError(...)` so targeted `go test -run ...` runs and full-package runs remain completely isolated.
   - Any integration test that contacts a live external server **must** be gated at the start of the test:
     ```go
     if os.Getenv("SPICE_LIVE_TESTS") == "" {
         t.Skip("Skipping live network test in CI. Run with SPICE_LIVE_TESTS=1 to execute.")
     }
     ```
   - To verify locally that no test leaks live network calls, run with a dead proxy (`HTTP_PROXY=http://127.0.0.1:1 HTTPS_PROXY=http://127.0.0.1:1 NO_PROXY=127.0.0.1,localhost go test ./...`).

4. **Keep Scratch Plans & Private Roadmaps Out of Git (`plans/`), Keep Shipped Docs in Sync & Never Push Unasked**:
   - Never commit AI task plans, risk assessments, brainstorming docs, or unreleased product roadmaps to the public repository. Store them in the conversation artifact/scratch directory or in the local gitignored `plans/` folder (never place temporary `.go` files inside `<repo>/scratch/`, as `./...` lint/test targets walk all subdirectories). Only polished user and contributor documentation for shipped features belongs in `docs/`.
   - **Always Update User Docs (`docs/user_guide.md` & `README.md`)**: Whenever adding, modifying, or removing any user-facing setting, Preferences control, shortcut, default value, or OS permission requirement, update the matching tables/text in `docs/user_guide.md` (and `README.md` when top-level features, shortcuts, or defaults are affected), and run `git grep` for the old value/label so no stale references remain.
   - **Never Push Until Explicitly Told**: **Never** run `git push`, push branches/tags, or trigger remote releases/CI workflows unless the user explicitly tells you to push.

---

## 6. Mandatory Adversarial Self-Review, Full-Suite `make` & `>= 90%` Coverage Gate

Never declare a coding task complete based only on targeted `go test` or `go build` commands. Before reporting completion on **any** code change (see `.agents/skills/spice-verification-and-coverage/SKILL.md`):

1. **Adversarial `git diff` Review with 3-Pass Falsification Gate (`>= 2 of 3` Confirmation) & Format First — Zero Post-Verify Edits**:
   - Whether self-reviewing your own `git diff` or reviewing another agent's / PR's changes, run this **3-Pass Review Protocol** (never report raw Pass-1 hypotheses as bugs, and never invent "critique theater" fixes on solid code — a clean `0 bugs found` verdict is preferred over speculative churn):
     - **Pass 1 — Adversarial Discovery Scan**: Scan the full `git diff` like a hostile reviewer for candidate defects across:
       1. **Hexagonal & Open/Closed purity**: zero Fyne/`ui` imports in domain/core/schema packages; zero `switch providerID` or provider-specific query/URL/API-key branching in `pkg/wallpaper/`, `pkg/api/`, or `ui/` (must be capability interfaces in `pkg/provider/provider.go`); all config validation, clamping, defaults, and `c.save()` deep-copying in `pkg/wallpaper/config.go` (never in `ui/ui.go` or `ui_builder.go`); staged `ApplyFunc` persistence only.
       2. **Cross-platform safety**: no OS-breaking assumptions across Windows, macOS, Linux, `lite`, and `msstore`/`appstore` build tags (cross-check with `--build-tags=lite`, `--build-tags=msstore`, and `CGO_ENABLED=0 GOOS=linux go vet` on touched cross-OS packages; explicitly note any uncompiled non-host native files).
       3. **Concurrency & lifecycle symmetry**: no post-unlock map/slice reads on shallow-copied structs (`provider.Image`), no mutex shared between Fyne/Cocoa UI callbacks and background workers calling `dispatch_sync(main_queue)`, both monitor population paths (`Plugin.Activate()` cold boot and `SyncMonitors()` runtime hot-plug) covered by any monitor-topology hook, and every `SetOn*` callback cleared (`SetOn*(nil)`) on `Stop*`/disable.
     - **Pass 2 — Falsification & Blast-Radius Audit (Try to Disprove Every Pass-1 Candidate)**: If Pass 1 flags any candidate issue, actively try to **disprove** both the bug and your proposed fix before accepting it:
       - **Grep every reader, writer, and test** of any touched or implicated shared primitive (`starvationReset`, `fetchingInProgress`, `CancelFetchContext`, `MonitorController` channels/state, `ImageStore`, `ActivityGate`) across the entire package so a proposed fix does not break another caller (e.g., **Apply Changes** / teardown).
       - **Check the approved plan & tool/command boundary** to confirm the behavior isn't already intentional by spec or owned by a sibling command.
       - **Verify real runtime semantics** (e.g., Go `runtime/select.go` wakeup rules, sequential vs. parallel callers, channel buffer capacities) rather than assuming theoretical races.
       - **Trace each platform/browser guard independently (no "fix-1-break-1" ping-pong)**: In shared multi-browser (`extension/*.js` across Chrome, Firefox, and Safari `IS_SAFARI_EXTENSION`) or cross-OS code, trace every claimed target's guard branch end-to-end before claiming it is affected, and never modify a manually-verified target's branch in a shared handler to fix a sibling target — isolate target-specific fixes strictly behind that target's guard.
     - **Pass 3 — Independent Reproducer Verdict (`>= 2 of 3` Gate)**: Re-verify each surviving candidate from a third angle by constructing a concrete, reachable step-by-step reproducer (`exact input/timing -> corrupted state or wrong output`) and confirming the proposed fix introduces zero regressions across all grepped call sites (for high-stakes claims against battle-tested core engine files outside the diff, optionally cross-check via an independent `research` subagent pass). **Only report or patch an issue if it passes at least 2 of the 3 passes (including the blast-radius grep check and a concrete reachable failure path).**
   - Format **only** modified `.go` files (`gofmt -w <exact_modified_files>`, never whole directories) **before** running verification. **Never** edit or run `gofmt -w` on any file after the final verification suite completes; if any file changes, re-run the suite.
2. **Run the Actual `make` Verification Suite Sequentially** (never run parallel `golangci-lint` processes):
   - `make check-i18n`
   - `golangci-lint run --timeout=10m ./...`
   - `make security` (`gosec`)
   - Hermetic dead-proxy `make test` (`HTTP_PROXY=http://127.0.0.1:1 HTTPS_PROXY=http://127.0.0.1:1 NO_PROXY=127.0.0.1,localhost make test`, which runs `go test -short ./...`; also run `make test-extended` when crop, framing, or face-detection math in `smart_image_processor.go`, `virtual_framer.go`, `tuning.go`, or `testdata/golden/` is modified) + `go test -race -short` on all modified packages (including `-tags msstore` / `-tags appstore` when Store code is touched).
   - Platform `make` builds (`make build-win-amd64` and `make build-msix` / `make build-msix-dev` on Windows; `make build-darwin-arm64` / `make build-darwin-appstore-arm64` on macOS).
3. **Enforce the `>= 90%` Test Coverage Threshold (Real Production Builders, Every Modified Package)**:
   - Measure coverage on **every modified package (including `./ui`)** with `go test -coverprofile` + `go tool cover -func` (saving `.out` files to `<artifactDir>/scratch/`, outside the repo). UI preference tests must invoke the real production builder (`CreatePrefsSchema` / `rebuildPreferencesContent`), never a synthetic copy-pasted `schema.PanelSchema` literal inside `*_test.go`.
   - **New & Modified Code (`>= 90.0%` Per-Function & Per-File)**: Every newly added or modified non-OS-syscall Go file **and every individual newly added or modified function** must achieve **`>= 90.0%` statement coverage** (check every function row in `go tool cover -func`, never just `total:`). Keep Win32/WinRT/Cocoa CGO syscall shells thin around pure, hermetic Go logic.
   - **Zero Package Coverage Regression**: Never let any `>= 90%` package drop below **`90.0%`**, and never regress package-level coverage on touched packages below their pre-change baseline.
4. **Code-Verified Manual Test Plans (Zero Memory-Based UI/Shortcut/Path Claims)**:
   - Whenever writing manual test scenarios for the user, inspect the live code for **every** referenced UI surface before writing a single step: Quick Bar layout & single-key bindings (`pkg/hotkey/core/hudrender/render.go`, `pkg/hotkey/core/keymap/keys.go`), single- vs. multi-display System Tray layout & attribution labels (`pkg/wallpaper/ui.go`), live `RefreshUI()` behavior (`ui/settings_manager.go`), and exact per-OS app/cache directories (`config/const.go`, e.g. `%LOCALAPPDATA%\Spice` on Windows). Never guess shortcut keys, HUD controls, or disk paths from memory.





---
name: spice-verification-and-coverage
description: >-
  Mandatory pre-completion verification workflow, make build/lint/security/test
  suite, hermetic dead-proxy race checks, and >= 90% statement coverage gate for
  Spice. Activate this skill before declaring any code modification task complete.
---

# Spice Verification & 90% Coverage Gate Skill

Never declare a code task complete based on targeted `go test` or `go build` invocations alone. Every code change in Spice must pass the full `make` verification suite and the **`>= 90%` coverage gate** as the **final** action before reporting completion.

---

## 1. Zero Post-Verification Edits & Test Hygiene Rules

- **Format Only Modified `.go` Files First**: Run `gofmt -w <exact_modified_go_files>` **before** running the verification suite — **never** pass whole directories (`gofmt -w pkg/wallpaper/ ui/`), which normalizes CRLF to LF on untouched files, and **never** run `gofmt -w` or edit any `.go` file after the suite passes. If **any** code file changes after verification, re-run the suite from step 1.
- **Never Place Scratch Code in the Repo**: Never place temporary `.go` scripts inside the repository tree (e.g., `<repo>/scratch/`), because `make lint`, `make security`, and `make test` scan `./...`. Store all scratch code and coverage profiles in `<artifactDir>/scratch/`.
- **Zero Wildcard `0.0.0.0` / `:port` Socket Binds in Unit Tests**: Unit tests must bind exclusively to `127.0.0.1` (`httptest.NewServer` or `net.Listen("tcp4", "127.0.0.1:0")`, using an injected listener hook when testing `0.0.0.0` address formatting). Binding `0.0.0.0` inside transient `%TEMP%\go-build*\*.test.exe` binaries triggers modal Windows Defender Firewall + UAC Secure-Desktop prompts (and macOS Application Firewall prompts) on every test run.
- **Strict OS Keychain / Credential Manager Hermeticity**: Unit tests must **never** read or overwrite the developer's real Windows Credential Manager or macOS Keychain (`pkg/wallpaper/config.go` enforces `initKeyringForEnvironment(testing.Testing())` -> `keyring.MockInit()` automatically under `go test`). Whenever writing a test that mutates API keys/OAuth tokens (`Set*APIKey`, `Set*Token`) or calls `keyring.MockInitWithError(...)`, explicitly call `keyring.MockInit()` + `t.Cleanup(keyring.MockInit)` so targeted `go test -run ...` runs and sibling tests never leak mock state.
- **3-Pass Adversarial + Falsification Review Protocol (`>= 2 of 3` Confirmation Gate)**: Apply this protocol both during pre-verification self-review **and** whenever asked to review another agent's or PR's `git diff`. Never report raw Pass-1 hunches as confirmed bugs, and never engage in "critique theater" — if every candidate fails falsification, explicitly report **`0 bugs found`** rather than proposing speculative edits to battle-tested engine code:
  - **Pass 1 — Hostile Discovery Scan**: Audit `git diff` line-by-line for candidate hypotheses across:
    1. **Hexagonal & Open/Closed Architecture Violations**: Zero Fyne/`ui` imports in `pkg/ui/schema/`, `pkg/wallpaper/`, `pkg/wallpaper/providers/`, `pkg/hotkey/core/`, or `pkg/hotkey/native/`; zero `switch providerID` or provider-specific query/URL/API-key branching in `pkg/wallpaper/`, `pkg/api/`, or `ui/` (must be polymorphic capability interfaces in `pkg/provider/provider.go`); zero clamping, parsing, or business logic inside `ui/ui.go` or `ui_builder.go` (must live on `*Config` in `pkg/wallpaper/config.go` and deep-copy in `c.save()`); zero immediate `Config` writes outside `ApplyFunc` on staged widgets.
    2. **Cross-Platform & Build-Tag Safety**: No platform-breaking imports, untagged OS syscalls, or `filepath.Base` on cross-OS paths; cross-check `lite`, `msstore`/`appstore`, and `CGO_ENABLED=0 GOOS=linux go vet` on touched cross-OS packages; explicitly report if non-host native code (e.g. `*_darwin.*`/`.m` edited on Windows) still requires native compilation on the target OS.
    3. **Shallow-Copy Map/Slice Races**: Struct copies like `img := mc.State.CurrentImage` share reference `map`/`slice` pointers (`Tuning`, `ProcessingFlags`, `DerivativePaths`) — never read them after `Unlock()`/`RUnlock()`.
    4. **Main-Thread vs. Worker Lock Inversions & Cold-Boot Lifecycle Symmetry**: Never allow a UI/main-thread entry point (`StartListeners`, Fyne callbacks) to acquire the same `sync.Mutex` held by a background worker calling `dispatch_sync(main_queue)`. Trace cold boot (`cmd/spice/main.go` -> `SpiceApp.Start()` -> `Plugin.Activate()`) alongside runtime reload paths (`SyncMonitors`), and confirm every `SetOn*` hook registered on start/enable is cleared (`SetOn*(nil)`) on stop/disable.
    5. **Real Concurrency & CI-Safe Timers in Tests**: Ensure `-race` tests actually run reader and writer goroutines concurrently, and use `>= 200ms–250ms` for real-clock passive TTL tests so `-race` CI jitter cannot flake.
  - **Pass 2 — Falsification & Blast-Radius Audit (Attempt to Disprove Each Candidate & Proposed Fix)**: Whenever Pass 1 identifies 1+ candidate issues, run an explicit falsification pass before reporting or patching:
    1. **Mandatory Full-Package Symbol Grep**: Grep **every** reader, writer, and unit test of any implicated field, atomic flag, channel, or helper (e.g., `starvationReset`, `fetchingInProgress`, `CancelFetchContext`, `MonitorController`, `ImageStore`) across the repo. Never propose modifying a shared engine primitive based on reading only one caller.
    2. **Spec & Responsibility Boundary Check**: Re-read the approved plan artifact and sibling commands/tools to verify the behavior isn't intentional by design.
    3. **Runtime Semantics Verification**: Verify actual Go runtime/OS behavior (e.g., parked `select` `selectDone` atomic handoff vs. pre-buffered `select` randomization, sequential vs. parallel callers, channel buffer sizes) instead of assuming worst-case races without checking.
    4. **Per-Target Branch Falsification & Zero "Fix-1-Break-1" Ping-Pong (Multi-Browser / Multi-OS Shared Code)**: Whenever shared code branches across browsers (`extension/*.js` shared across Chrome, Firefox, and Safari `IS_SAFARI_EXTENSION`) or OS/edition targets, trace **every** claimed target's guard branch end-to-end before asserting a bug affects it. Never lump a manually-verified target (e.g., Safari's `IS_SAFARI_EXTENSION` early-return path) into a sibling-target finding, and **never** alter a working, verified target's path in a shared handler to fix another target ("fix 1, break 1" ping-pong) — isolate any target-specific fix strictly behind that target's guard (`!IS_SAFARI_EXTENSION`) and leave verified branches untouched.
  - **Pass 3 — Concrete Reproducer & `>= 2 of 3` Verdict**: Re-evaluate each surviving candidate from a clean third angle (construct an exact reachable step-by-step reproducer `input/timing -> corrupted state or wrong result`, and for claims implicating untouched core engine files, optionally run an independent `research` subagent second opinion). **An issue counts as a real bug only if it survives at least 2 of the 3 passes — including zero blast-radius regressions on all grepped callers and a concrete reachable failure path.**
- **No "Hand-Cranked" Timer/TTL Tests, `time.Sleep` Barriers, Unwired `ImageStore.Sync` Shortcuts, or Synthetic Copy-Paste UI Schemas**: Never test a cache TTL or timeout by calling `evict()` manually in a unit test — verify passive expiry against the live actor/service loop using an injected `Clock` or `>= 200ms` TTL override (e.g., testing that a **paused** monitor self-evicts its cache with zero subsequent commands). Synchronize burst/coalescing tests with deterministic channel barriers or sentinel commands rather than fixed `time.Sleep(...)` calls. In `ImageStore.Sync` flag-invalidation tests, always wire `wp.wireStoreCompatibilityCheck(store)` and realistic probed `Width`/`Height` so `canSyncFramingFlagsInPlace` runs its real production branch instead of short-circuiting on `DerivativeCompatibleFunc == nil`. In `./ui` tests, always invoke the real production builder (`CreatePrefsSchema` / `rebuildPreferencesContent`) rather than re-typing a synthetic `schema.PanelSchema` copy inside `*_test.go`.
- **Code-Verified Manual Test Plans (Zero Memory-Based Claims)**: Whenever handing a manual test plan to the user, verify **every** shortcut key, HUD element, System Tray menu layout, live Preferences refresh behavior, and per-OS app directory directly in code (`pkg/hotkey/core/keymap/keys.go`, `pkg/hotkey/core/hudrender/render.go`, `pkg/wallpaper/ui.go`, `ui/settings_manager.go`, `config/const.go`) before writing any step — never guess keys, HUD buttons, or `%APPDATA%` vs. `%LOCALAPPDATA%` paths from memory.
- **User Documentation Sync (`docs/user_guide.md` & `README.md`)**: Whenever adding, modifying, or removing any user-facing shortcut, Preferences setting, default value, or OS permission requirement, update [`docs/user_guide.md`](../../../docs/user_guide.md) (and [`README.md`](../../../README.md) when top-level features, shortcuts, or defaults change) and run `git grep -i "<old_term>" -- README.md docs/` so zero stale values or tables remain.
- **Never Push Unasked**: **Never** run `git push`, push tags, or trigger remote releases/workflows unless the user explicitly instructs you to push.

---

## 2. Mandatory Full `make` Verification Suite

Execute these checks sequentially (do **not** run multiple `golangci-lint` invocations in parallel, as `golangci-lint` holds an exclusive process lock):

1. **i18n Parity (`12` Locales)**:
   ```powershell
   make check-i18n
   ```
2. **Full-Repository Lint Across Build Tags (`golangci-lint`)**:
   ```powershell
   gofmt -l <modified_go_files>
   go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0 run --timeout=10m ./...
   go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0 run --timeout=10m --build-tags=lite ./...
   go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0 run --timeout=10m --build-tags=msstore ./...
   ```
   *(On macOS, substitute `--build-tags=appstore` for `--build-tags=msstore`. When cross-OS packages like `pkg/hotkey/` are touched on Windows, also run `$env:CGO_ENABLED="0"; $env:GOOS="linux"; go vet ./pkg/hotkey/...` and clear `CGO_ENABLED`/`GOOS` afterward.)*
3. **Security Static Analysis (`gosec`)**:
   ```powershell
   make security
   ```
4. **Hermetic Dead-Proxy Full Test Suite (`./...`)**:
   ```powershell
   $env:HTTP_PROXY="http://127.0.0.1:1"
   $env:HTTPS_PROXY="http://127.0.0.1:1"
   $env:NO_PROXY="127.0.0.1,localhost"
   make test
   ```
   *(Note: `make test` runs `go test -short ./...`, skipping the multi-photo `testdata/golden/` `pigo` corpus scans that CI runs automatically via `go test ./...`. Only run `make test-extended` locally when modifying crop, framing, or face-detection math in `smart_image_processor.go`, `virtual_framer.go`, `tuning.go`, or `testdata/golden/`.)*
5. **Race Detector on Modified Packages**:
   ```powershell
   go test -race -short <modified_packages>
   ```
   *(When Store build tags `msstore` or `appstore` are touched, also run `go test -race -short -tags msstore <modified_packages>` on Windows or `-tags appstore` on macOS.)*
6. **Production & Store Binary Packaging via `make`**:
   - **On Windows**:
     ```powershell
     make build-win-amd64
     make build-win-lite-dev
     make build-msix-dev
     ```
     *(Use `make build-msix` for production unsigned Store MSIX or `make build-msix-dev` for local signed sideload testing. Note: if `make build-win-amd64` fails with `open bin/Spice.exe: Access is denied`, `bin/Spice.exe` is currently running in the user's system tray — ask the user to quit the running tray app rather than modifying `makefile`.)*
   - **On macOS**:
     ```bash
     SKIP_EXTENSION_BUILD=1 make build-darwin-arm64
     SKIP_EXTENSION_BUILD=1 make build-darwin-appstore-arm64
     ```

---

## 3. Mandatory `>= 90%` Coverage Gate

Before finishing any feature, refactor, or bug fix:

1. **Measure Statement Coverage on ALL Modified Packages (Including `./ui`)** (writing profiles outside the repo tree):
   ```powershell
   $cov = "<artifactDir>/scratch/coverage.out"
   $env:HTTP_PROXY="http://127.0.0.1:1"
   $env:HTTPS_PROXY="http://127.0.0.1:1"
   $env:NO_PROXY="127.0.1.1,127.0.0.1,localhost"
   go test -short -coverprofile="$cov" <modified_packages>
   go tool cover -func="$cov"
   ```
2. **Enforce the `90%` Threshold**:
   - **New & Modified Logic (`>= 90.0%` Per-Function AND Per-File Gate)**: Every newly added or modified non-OS-syscall Go file **and every individual newly added or modified function** must achieve **`>= 90.0%` statement coverage**. **Never** eyeball package `total:` lines alone — filter `go tool cover -func` for every touched function name and fail your own check if **any** individual function row is `< 90.0%`. Keep Win32/WinRT COM and Darwin Objective-C CGO wrappers thin so all decision, state, and orchestration logic resides in pure, hermetic, `>= 90%`-tested Go functions.
   - **Package Non-Regression**: Never allow a package at or above `90%` coverage (e.g., `pkg/ui/setting`, `pkg/wallpaper/providers/favorites`) to drop below **`90.0%`**, and never regress package-level statement coverage on legacy packages (`pkg/wallpaper`, `ui`, providers) below their pre-change baseline.

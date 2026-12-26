---
name: spice-settings-ui
description: >-
  Architecture and step-by-step workflow for adding or modifying settings,
  preferences (both App tab and Wallpaper tab), Config persistence, declarative
  UI schemas, and Fyne widgets in Spice. Activate this skill whenever working on
  pkg/wallpaper/config.go, pkg/ui/schema/schema.go, pkg/wallpaper/ui_builder.go,
  provider settings/query panels, ui/ui.go, or ui/settings_manager.go.
---

# Spice Settings & Declarative UI Skill

Spice uses a strict **Hexagonal (Ports & Adapters)** pattern for all configuration and UI. Follow the **Pre-Plan Lifecycle Audit** and four-layer workflow whenever planning, adding, or modifying a setting, query flow, or UI control.

---

## Step 0: Pre-Plan Lifecycle, Migration & Cross-Surface Parity Audit (`AGENTS.md` §0)

Before designing or modifying any setting, query type, or Preferences panel:
1. **Canary Check**: If your design requires bypassing an existing predicate (`SupportsUserQueries()`, `Managed`, `ProviderType`, `IsLiteEdition()`), `git grep` **every** caller of that predicate first to uncover the invariant it enforces.
2. **Full 5-Stage Lifecycle Trace**: Audit how the state behaves across:
   - **Boot & Migrations**: `loadFromPrefs()` and `pkg/wallpaper/config_migrations.go` (e.g., `MigrateAndPruneCuratedQueriesStep`, `LoadAvoidSetStep`, `UpdateCollisionsStep`) — ensure startup migrations won't prune or corrupt the new state.
   - **Cache & Nightly GC**: `ImageStore.Sync` (`pkg/wallpaper/store.go`) — ensure filtered/muted/inactive items don't silently hog `CacheSize` slots or lose `isProtectedImage` (`Favorites`) protection.
   - **Edition Policy**: `pkg/wallpaper/edition_policy.go` (`EffectiveQueries`, `QuotaGroup`) across Full and Lite builds and upgrade/downgrade configs.
   - **Single Persistence Paradigm Per Panel**: Never silently mix staged **Apply Changes** widgets (`BoolItem`, `TextItem`, `SelectItem`, `SliderItem`, `AppPickerItem`) with immediate-persist list widgets (`QueryListItem`) inside the same panel.
   - **UI Chrome & Cross-Surface CRUD Parity**: Check `createTitleFunc` `(N active)` accordion badges in `pkg/wallpaper/ui_builder.go`, and ensure any persisted state writable via MCP/API or hotkeys also has symmetric create/view/edit/delete UX for GUI-only users in Preferences.
3. **User Decision Gate**: Whenever any of the above reveals architectural friction or product asymmetry, **stop and present the options/trade-offs to the user** before locking an implementation plan.

---

## Layer 1: Domain & Persistence (`pkg/wallpaper/config.go` & `pkg/wallpaper/const.go`)

All configuration state, validation/normalization, and persistence belong in `pkg/wallpaper/config.go`.

1. **Define Preference Key (if applicable)** in [`pkg/wallpaper/const.go`](../../pkg/wallpaper/const.go):
   - Prefix with `pluginPrefix` (e.g., `MySettingPrefKey = pluginPrefix + "my_setting_key"`).
   - Add the key to `TestConfig_ActivityGatePrefKeysUnique` (or config key uniqueness tests) so collisions are caught.
2. **Persist in `Config` (`pkg/wallpaper/config.go`)**:
   - **Scalar settings (`bool`, `int`, `string`)**: Implement thread-safe `Get*` (`c.mu.RLock()`) and `Set*` (`c.mu.Lock()`) methods using `BoolWithFallback`/`SetBool`, `IntWithFallback`/`SetInt`, `StringWithFallback`/`SetString`.
   - **Structured settings / Lists / Maps (`[]ImageQuery`, `[]string`, `map[string]bool`, structs)**:
     - Add the field with a `json:"..."` tag to the `Config` struct in `pkg/wallpaper/config.go`.
     - Initialize it in `GetConfig()`.
     - Deep-copy the slice/map inside `c.save()` before `json.MarshalIndent(clone, ...)` to prevent data races.
     - Load/migrate it inside `loadFromPrefs()`.
     - Expose clean, thread-safe domain methods on `*Config` (e.g., `GetGameProcesses()`, `SetGameProcesses([]string)`, `AddGameProcess(string) error`, `RemoveGameProcess(string) error`) that normalize/clamp inputs, deduplicate, and call `c.save()`.
   - **Never** leak string-splitting, comma-joining, range clamping, default fallback math, path normalization, or deduplication into `ui/ui.go`, `ui_builder.go`, or `ui/settings_manager.go`. All clamping and default values belong in domain `Config` getters/setters!

---

## Layer 2: Pure-Go Schema Contract (`pkg/ui/schema/schema.go`)

- `pkg/ui/schema/schema.go` must remain **100% pure Go** (zero Fyne imports).
- Reuse existing schema types whenever possible:
  - `BoolItem`, `TextItem`, `SelectItem`, `SliderItem` — standard scalar settings with `InitialValue` and `ApplyFunc`.
  - `AppPickerItem` — native OS application/executable picker with a per-entry list and individual `Delete` buttons (`InitialValue []string`, `ApplyFunc`). Additions and removals are staged in UI memory and persisted only when `ApplyFunc` runs via **Apply Changes**.
  - `FolderPickerItem` + `QueryListItem` — native directory picker and scrollable query table with per-row `Active` toggle and `Delete` button.
  - `SecretItem` — transactional credential input with `OnVerify` and `OnClear`.
  - `ButtonItem`, `ConfirmButtonItem`, `AsyncButtonItem` — action buttons.

---

## Layer 3: Declarative UI Builder (`pkg/wallpaper/ui_builder.go` & `pkg/wallpaper/providers/*`)

- `pkg/wallpaper/ui_builder.go` and provider `CreateSettingsPanel` / `CreateQueryPanel` methods must be **purely declarative**.
- Wire `b.plugin.cfg` methods directly to schema fields:
  ```go
  schema.AppPickerItem{
      Name:         "gateGameProcesses",
      Label:        i18n.T("Pause for specific apps & games:"),
      Help:         i18n.T("Automatically pause wallpaper changes whenever one of these apps or games is running in the foreground."),
      ButtonText:   i18n.T("Add App or Game..."),
      InitialValue: b.plugin.cfg.GetGameProcesses(),
      ApplyFunc: func(val []string) {
          b.plugin.cfg.SetGameProcesses(val)
          if b.plugin.gate != nil {
              b.plugin.gate.Wakeup()
          }
      },
  }
  ```

---

## Layer 4: Fyne Adapter & Registry Pattern (`ui/settings_manager.go`)

`ui/settings_manager.go` is the sole Fyne rendering engine. Every rendered setting must integrate with the `SettingsManager` Registry Pattern:

1. **Seed Baseline**: Store the initial value in `sm.registry[v.Name]`.
2. **Register Getters & Apply Wrappers**:
   - `sm.valueGetters[v.Name]` returns the current live widget value.
   - `sm.applyFuncs[v.Name]` invokes `v.ApplyFunc`.
3. **Dirty Tracking (Staged vs. Immediate — Never Mix)**:
   - Any widget that participates in the **Apply Changes** workflow (`BoolItem`, `SelectItem`, `TextItem`, `SliderItem`, `AppPickerItem`) **must stage changes in UI memory** and **only** persist to `Config` when `v.ApplyFunc` runs on **Apply Changes**.
   - **Never** call `Config` persistence methods on intermediate widget clicks if the widget also marks the form dirty for **Apply Changes**.
   - When the user interacts with the widget, compare the live staged value with `sm.registry[v.Name]`.
   - If different from baseline: call `sm.SetSettingChangedCallback(v.Name, func() { ... })`.
   - If equal to baseline: call `sm.RemoveSettingChangedCallback(v.Name)`.
   - Call `sm.checkAndEnableApply()` to update the **Apply Changes** button state and evaluate `EnabledIf` / `VisibleIf` rules.
4. **One-Way Port Data Flow (`PluginManager` in `pkg/ui/plugin_manager.go` & `ui/ui.go`)**:
   - When the domain (`pkg/wallpaper/`) calls a `PluginManager` method (e.g. `ShowTuneImagePopup`), snapshot all required state (`displayLabel`, `monitorBounds`, `currentOpts`, `effectiveOpts`) under `mc.mu.RLock()` and pass it across the port.
   - Never have `ui/ui.go` reach back into `wallpaper.GetInstance()` to re-query state that the domain caller already held.
4. **Critical Gotchas**:
   - `sm.SetValue(name, val)` updates widget display state programmatically and **does not** trigger `OnChanged` or register a dirty callback. Do not use `sm.SetValue` expecting it to persist a setting.
   - **`sm.RefreshUI()` vs. `sm.fullRefresh()` & Dynamic Pure-UI Headers (`sm.uiRefreshFuncs`)**: `sm.RefreshUI()` performs a pure UI repaint (invoked on interactive toggles and external MCP query mutations via `wp.refreshActivePrefsUI()`) and intentionally skips `sm.refreshFuncs` so uncommitted UI edits never trigger engine wallpaper rotations. Any dynamic pure-UI label or badge (such as `RenderAccordion`'s `TitleFunc` `(N active)` header counters) **must** register an in-place updater on `sm.uiRefreshFuncs` (in addition to `RegisterOnSettingsSaved` / `RegisterRefreshFunc`) so open Preferences windows update live without reopening or tearing down containers.
   - **Widget Adapter Styling & `SetValue` Parity (`ui/settings_manager.go`)**: Whenever wiring any `schema.*Item` with `Label`, `Help`, `EnabledIf`, or `VisibleIf`, inspect its `render*Setting` method in `ui/settings_manager.go` to confirm it renders titles via `sm.CreateSettingTitleLabel` (bold, word-wrapped), help descriptions via `sm.CreateSettingDescriptionLabel` (indented, muted placeholder-gray, word-wrapped), registers `labelRow`/`helpContent` for `VisibleIf`, and has a matching type-switch case in `sm.SetValue` (never raw unwrapped `widget.NewLabel`).
   - Native OS file/folder pickers (`ui/picker_windows.go`, `ui/picker_darwin.go`, `ui/picker_others.go`) run on background goroutines; any Fyne widget updates in their callbacks **must** be wrapped in `fyne.Do(func() { ... })`.
   - **Static `i18n.T("literal")` Dropdown Options & Slider Formats**: Never assign raw English struct fields (`p.DisplayKey`) directly into `schema.SelectItem.Options` — `make check-i18n` only validates strings wrapped in `i18n.T(...)`, and `cmd/util/gen_i18n/main.go` extracts static string literals (not variables). Map option IDs to static `i18n.T("...")` calls via a `switch` helper. For `schema.SliderItem`, use binary-exact `Step` increments (`0.5` or `1.0`, never `0.1` which drifts in IEEE-754 `float64` equality against `sm.registry`), localize unit format strings (e.g. `i18n.T("%.1f sec")`), and remember `SettingsManager` stages slider dirty state on `slider.OnChangeEnded`.
   - **Non-Blocking Debounced Subsystem Reloads in `ApplyFunc` (Disjoint Locks)**: When multiple settings in the same panel reload the same OS or engine subsystem (e.g., `hotkey.StartListeners`), debounce and run the reload asynchronously (with `recover()` panic protection and config-diff skipping). **Critical**: the UI-callable trigger must use a dedicated leaf timer lock (`schedMu`) or non-blocking channel — **never** acquire the worker's `svcMu` on the Fyne/Cocoa UI thread if the worker calls `dispatch_sync(main_queue)`, or clicking **Apply Changes** during an in-flight reload will deadlock macOS.

---

## Verification Checklist

1. **Hexagonal & Cross-Platform Adversarial `git diff` Review**: Confirm zero Fyne/`ui` imports leaked into `pkg/ui/schema/`, `pkg/wallpaper/`, or `pkg/hotkey/{core,native}/`; confirm all clamping/defaults/persistence live in `Config` (`c.save()` clone + `loadFromPrefs()`); and confirm changes compile cleanly across default, `lite`, `msstore`/`appstore`, and cross-OS `go vet` targets.
2. **Unit Tests (`>= 90.0%` Per-Function)**: Add unit tests for the new `Config` methods (including clamping, defaults, `nil` receiver, and reload round-trip), service/controller wiring, and UI schema/adapter behavior achieving **`>= 90.0%` statement coverage on every individual new/modified non-syscall function** without regressing package coverage.
3. **i18n & User Documentation (`docs/user_guide.md` & `README.md`)**:
   - Update all 12 translation files in `pkg/i18n/translations/*.json` for any new `i18n.T` / `i18n.Tf` keys and verify with `make check-i18n`.
   - Update the matching Preferences / Shortcuts tables in [`docs/user_guide.md`](../../../docs/user_guide.md) (and [`README.md`](../../../README.md) when top-level features, shortcuts, or default values change), sweeping with `git grep` so no stale values remain.
4. **Full Mandatory Build & Test Gate (Never Push Unasked)**: Run the full sequential verification suite in [`.agents/skills/spice-verification-and-coverage/SKILL.md`](../spice-verification-and-coverage/SKILL.md) (`make check-i18n`, `golangci-lint` across default/`lite`/`msstore`, `make security`, dead-proxy `make test` + `-tags lite`, `go test -race` + `-coverprofile`, and `make build-win-amd64` / `make build-win-lite-dev` / `make build-msix-dev`) with **zero** post-verification file edits. **Never** `git push` unless the user explicitly asks you to push.


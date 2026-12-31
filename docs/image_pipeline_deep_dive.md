# Image Pipeline Deep Dive

> **Status**: Current as of `v3.1`
> **Scope**: Detailed walkthrough of how images flow from API fetch → master download & probing → derivative fitting/framing → `ImageStore` → `MonitorController` display.
> **Companion to**: [architecture.md](architecture.md) (system-level overview) and [internal_developer_context.md](internal_developer_context.md) (concurrency & invariants).

This document is the deep reference for Spice's image ingestion, derivative caching, and rotation pipeline — including data structures, multi-monitor compatibility gates, lossless master/derivative preservation, provenance tracking, and historical failure modes prevented by the current design.

---

## Table of Contents

1. [The Image Store (`pkg/wallpaper/store.go`)](#1-the-image-store-pkgwallpaperstorego)
2. [Resolution Buckets & Source-Balanced Rotation](#2-resolution-buckets--source-balanced-rotation)
3. [The Monitor Controller Actor](#3-the-monitor-controller-actor)
4. [The Ingestion Pipeline](#4-the-ingestion-pipeline)
5. [`ProcessImageJob`: Step-by-Step](#5-processimagejob-step-by-step)
6. [Store Mutation Discipline: `Add()` & Granular Field Mutators](#6-store-mutation-discipline-add--granular-field-mutators)
7. [Nightly Refresh & Fair Cache Grooming (`Store.Sync`)](#7-nightly-refresh--fair-cache-grooming-storesync)
8. [Historical Failure Modes & Regression Guards](#8-historical-failure-modes--regression-guards)
9. [Virtual Framer & Tune Image Overrides](#9-virtual-framer--tune-image-overrides)

---

## 1. The Image Store (`pkg/wallpaper/store.go`)

The **ImageStore** is Spice's thread-safe central repository of known images. It lives in memory under `sync.RWMutex` and persists atomically via debounced JSON snapshots to:

```text
<AppData>/Spice/wallpaper_downloads/image_cache_map.json
```

### 1.1 The `provider.Image` Struct

```go
type Image struct {
    ID               string                   // Namespaced container ID, e.g., "MetMuseum_436530"
    Path             string                   // Upstream master download URL (or local path)
    ViewURL          string                   // Canonical webpage URL for "Open Info"
    FilePath         string                   // Local path after download
    Attribution      string                   // Artist, photographer, or folder display string
    Title            string
    Artist           string
    Year             string
    Description      string                   `json:",omitempty"`
    Tags             []string                 `json:",omitempty"`
    Provider         string                   // Active container provider ID
    SourceProvider   string                   `json:"source_provider,omitempty"` // Original upstream provider when re-served via LocalFolder or Favorites
    SourceID         string                   `json:"source_id,omitempty"`       // Original namespaced upstream ID ("<ProviderID>_<RawID>")
    FileType         string
    ProcessingFlags  map[string]bool          // Processing hash & per-resolution compatibility flags
    DerivativePaths  map[string]string        // KEY FIELD: "3440x1440" -> local fitted/framed file path
    SourceQueryID    string                   // Query ID that produced this image ("" for ephemeral one-shot previews)
    Width            int                      // Ground-truth on-disk pixel width (probed from Master)
    Height           int                      // Ground-truth on-disk pixel height (probed from Master)
    Tuning           map[string]TuningOptions `json:",omitempty"` // Per-resolution ("WxH") crop anchor & framing overrides
    IsFavorited      bool
    Seen             bool
}
```

**Container Identity vs. Origin Provenance (`SourceProvider` / `SourceID`):**
When an upstream museum or community artwork is saved into **Favorites** or curated into a **`LocalFolder` `(AI Added)`** museum pack (via Ask Chilli or MCP), `Provider` and `ID` reflect the personal container (for `Source Mix` balancing and cache isolation), while `img.EffectiveProvider()` and `img.EffectiveSourceID()` preserve the original upstream museum/source identity across compatibility checks, Virtual Museum Framing style selection, processing flags, `AvoidSet` blocking, and `By:` vs. `In:` tray attribution.

### 1.2 `DerivativePaths` — Visibility Invariant

`DerivativePaths` maps each target display resolution key (`"WxH"`, e.g. `"3440x1440"`) to its local fitted or virtual-framed file on disk:

```json
{
    "3440x1440": "C:\\...\\fitted\\quality\\faceboost\\3440x1440\\MetMuseum_436530.png"
}
```

> **Invariant:** An image appears in a monitor's resolution bucket **if and only if** `img.DerivativePaths[resKey]` is non-empty. If `DerivativePaths` is empty, the image is invisible to rotation (for example, an incompatible tombstone retained only so Spice does not repeatedly re-download a rejected asset).

### 1.3 `O(1)` Internal Indexes

To keep steady-state `Next` / `Prev` rotation strictly `O(1)`, `ImageStore` maintains:
- **`idSet`** (`map[string]bool`): `O(1)` existence checks.
- **`idIndex`** (`map[string]int`): `O(1)` `GetByID(id)` and `FilterIDsExcludingQueries` lookups without scanning `s.images`.
- **`pathSet`** (`map[string]int`): `O(1)` `MarkSeen(filePath)` lookup.
- **`resolutionBuckets`** (`map[string][]string`): `"WxH"` → eligible image IDs.
- **`avoidSet`** (`map[string]bool`): Blocked image IDs (checked against both `img.ID` and `img.EffectiveSourceID()`).

### 1.4 Debounced & Atomic Persistence

1. Any store mutation calls `scheduleSaveLocked()`, arming/resetting a `2s` debounce timer.
2. When the timer fires, it deep-clones `s.images` (`cloneImage`) under `s.mu.RLock()`, releases `s.mu`, and serializes JSON writing under `saveMu` + `diskSaveMu` (atomic temp-file write + rename).

---

## 2. Resolution Buckets & Source-Balanced Rotation

Resolution buckets map `"WxH"` directly to image IDs possessing a valid derivative for that resolution.

When building or reconciling a monitor's shuffle deck, `MonitorController` combines `O(1)` resolution bucket lookup with:
1. **Per-Display Source Pinning (`TargetMonitors`)**: Filters out queries pinned exclusively to other physical monitors (`FilterIDsExcludingQueries`), skipped in `O(1)` on steady-state `Next`/`Prev` whenever `Config.QueryFilterEpoch()` and `lastRawBucketCount` have not changed.
2. **Source Mix (`RotationBalanceMode`)**: Orders the deck according to **Balance by Source** *(default — equal weight per active provider)*, **Balance by Collection** *(equal weight per active query/folder)*, or **Combined Pool** *(uniform Fisher-Yates shuffle across all eligible images)*.

---

## 3. The Monitor Controller Actor

**File**: `pkg/wallpaper/monitor_controller.go`

Each connected display is owned by an autonomous **MonitorController** actor whose `Run()` loop is the **sole writer** of `mc.State` and the **sole caller** of `mc.os.SetWallpaper(..., mc.ID)`.

### 3.1 Steady-State `next()` Flow

1. Resolve `resKey` (`"WxH"`) from `mc.Monitor.Rect` (physical pixel dimensions).
2. If **Focus Mode** is active, render/apply the lossless slate Focus canvas and pause normal rotation.
3. Fast-path check: if `Config.QueryFilterEpoch()` and bucket count match the current deck, advance `RandomPos` in **`O(1)`** without rebuilding the deck or taking `Config.mu` inside per-image loops.
4. Cross-monitor deduplication (`claimImage` under leaf lock `wp.shownMu`): prefers an image not simultaneously shown on another monitor when alternatives exist.
5. Verify derivative file exists on disk (`mc.os.Stat(path)`). If externally deleted, call `mc.Store.ClearDerivatives(img.ID)` and request a background fetch.
6. Apply wallpaper via `mc.os.SetWallpaper`, call `mc.Store.MarkSeen(path)`, and notify tray/Quick Bar listeners asynchronously.

### 3.2 Starvation & Progressive Backoff

When a monitor's eligible bucket has `< 5` images (`BucketStarvationThreshold`) or `> 80%` of its deck has been played, it invokes `mc.OnFetchRequest()` → `wp.RequestFetch()`. If upstream queries yield zero new compatible images, `RequestFetch` applies progressive starvation backoff (`1m → 5m → 15m → 60m`) while resetting immediately whenever user settings or active queries change.

---

## 4. The Ingestion Pipeline

**Files**: `pkg/wallpaper/pipeline.go`, `pkg/wallpaper/dispatcher.go`, `pkg/wallpaper/provider_cooldown.go`

```text
FetchNewImages()
      ↓ (ResolutionAwareProvider.WithResolution search hint + ID namespacing)
  Dispatcher (per-provider fair-queuing pump goroutines + PacedProvider rate limiters)
      ↓ (ProviderCooldownTracker drains/skips providers on 429 or repeated 401/403/5xx/timeouts)
  jobChan (unbuffered)
      ↓
  Worker Pool (min(max(2, NumCPU/4), 4) goroutines running ProcessImageJob)
      ↓
  resultChan (buffered)
      ↓
  stateManagerLoop (single serialized hot-path writer → store.Add)
```

### 4.1 Backlog Healing (`fetch_logic.go`)

Before submitting a job, `fetchFromProvider` checks `wp.store.GetByID(img.ID)`:
- If the image already has derivatives for **every** currently connected monitor that its query targets (`allMonitorDerivativesExist`), it is skipped.
- If a new monitor (or new resolution) was connected, `img.MergeExistingMetadata(existing)` preserves probed `Width`/`Height`, curatorial metadata, provenance, and `Tuning` overrides while re-submitting the image to generate the missing resolution derivative.

---

## 5. `ProcessImageJob`: Step-by-Step

**File**: `pkg/wallpaper/downloader.go`

`ProcessImageJob` is purely functional with respect to `ImageStore`: it never mutates the store mid-flight and returns a finalized `provider.Image` to `stateManagerLoop`.

1. **Gate 0 — Untrusted API Dimension Hint (`checkImageCompatibility`)**:
   - If the upstream API reported preliminary `Width`/`Height` > 0 and those dimensions fail compatibility (and cannot be rescued by Virtual Framing) on *every* target monitor, reject early before downloading bytes.
   - Spice **never upscales**: `imgWidth < targetW || imgHeight < targetH` fails with `"insufficient size"`, which `VirtualFramer` never rescues.
2. **Step 1 — Metadata Enrichment (`provider.EnrichImage`)**:
   - Strips the `"<ProviderID>_"` namespace prefix, calls `provider.EnrichImage(ctx, rawImg)` to populate artist/title/description/tags if needed, and restores the prefix. Soft-fails on transient enrichment errors if `Path` is already known.
3. **Step 2 — Ensure Raw Master (`FileManager.ResolveMasterPath` / download)**:
   - Checks disk across `.jpg`, `.jpeg`, `.png`, and `.webp` via `ResolveMasterPath(img.ID)`.
   - If absent, downloads untouched upstream bytes keeping the **original file extension** (`.jpg`, `.jpeg`, `.png`, `.webp`) for archival fidelity, Favorites copying, and future re-cropping.
4. **Step 2.5 — Unconditional Ground-Truth Resolution Probing (`probeDimensions`)**:
   - Always runs `image.DecodeConfig` on the on-disk Master file and **overwrites** `img.Width` and `img.Height` with ground-truth pixel dimensions (API metadata is never trusted once the file is on disk).
5. **Step 2.7 — Per-Monitor Compatibility Tagging**:
   - Evaluates compatibility against every connected monitor resolution using `framingProviderForImage(img)` (`img.EffectiveProvider()`).
   - Tags incompatible resolutions (`img.ProcessingFlags["incompatible:WxH"] = true`). If compatible with zero connected monitors, records an incompatible tombstone (or cleans up the master) so the same rejected asset is not re-downloaded in a loop.
6. **Step 3 — Format-Preserving Derivative Generation (`FitImage`)**:
   - Generates fitted crops (`SmartImageProcessor`) or 3D gallery frames (`VirtualFramer`) under `fitted/<mode>/<faceMode>/<WxH>/<ID>.<ext>`.
   - **Never Downgrade Lossless PNGs**: `.png` Masters (and extensionless fallbacks) always encode derivatives and staged MSIX desktop wallpapers as **lossless `.png`** (`png.BestSpeed`), while `.jpg`/`.jpeg` Masters encode at `imaging.JPEGQuality(95)`.

### 5.1 Provider Enrichment Summary

| Provider | `EnrichImage` Behavior |
| :--- | :--- |
| **Wallhaven** | Secondary API lookup when uploader attribution or tags are missing |
| **The Met** | Fetches object JSON (artist, title, date, medium, tags) when not cached |
| **Cleveland (CMA)** | Populates attribution & curatorial description from object payload |
| **Rijksmuseum** | Resolves IIIF / Linked Art metadata when needed |
| **Art Institute of Chicago** | Populates curatorial attribution & IIIF download path |
| **J. Paul Getty Museum** | Resolves Linked Art IIIF manifest & curatorial metadata |
| **Statens Museum for Kunst (SMK)** | Populates artist, date, medium, and open-access IIIF URL |
| **Pexels / Wikimedia / Google Photos** | Populates photographer/author metadata or fresh media download URL |
| **Local Folders / Favorites** | Reads optional `metadata.json` sidecar (`source_provider`, `source_id`, curatorial fields) |
| *(National Palace Museum)* | *(Present in repository as `.disabled`)* |

---

## 6. Store Mutation Discipline: `Add()` & Granular Field Mutators

Earlier versions (`< v3.0`) exposed a full-struct `store.Update(img)` method, which risked clobbering `DerivativePaths` whenever a caller wrote back a stale or partially populated `provider.Image` copy.

In **`v3`**, generic `store.Update()` has been **eliminated** in favor of:
- **`store.Add(img)`**: Handles both initial insertion and safe full-pipeline upserts (including backlog healing and `Favorites` promotion while preserving `Seen` state and `Tuning` overrides).
- **Granular Atomic Field Mutators**:
  - `store.SetFavorited(id, favorited)`
  - `store.SetTuningOptions(id, resKey, opts)`
  - `store.SetVirtualFramingFlags(id, resKey, framed, matted)`
  - `store.SetDerivativePath(id, resKey, path)`
  - `store.ClearDerivatives(id)` (used intentionally when `applyImage` detects an externally deleted derivative file on disk)

Because callers outside `stateManagerLoop` mutate only their specific owned fields under `store.mu.Lock()`, concurrent favoriting, crop-anchor tuning, and background ingestion can never overwrite each other's `DerivativePaths`.

---

## 7. Nightly Refresh & Fair Cache Grooming (`Store.Sync`)

**Files**: `pkg/wallpaper/scheduler.go`, `pkg/wallpaper/store.go`

1. **`syncStoreWithConfig()` → `store.Sync(cacheSize, targetFlags, activeQueryIDs)`**:
   - **Delete**: Removes images from deactivated/deleted queries, newly blocked `AvoidSet` entries (matching `ID` or `EffectiveSourceID()`), or missing master files — **while protecting** any ephemeral one-shot wallpaper (`show_wallpaper_now` / Ask Chilli `Enter`) currently displayed on a monitor (`onScreenIDFunc`).
   - **Invalidate**: Clears derivatives whose `ProcessingFlags` hash no longer matches current Smart Fit / Framing settings (preserving per-provider `MuseumFraming:<ProviderID>` flags across `EffectiveProvider()`), or whose geometry fails `DerivativeCompatibleFunc` after a mode switch.
   - **Source-Balanced Quota Eviction**: When cached images exceed `cacheSize`, `Store.Sync` evicts oldest excess entries fairly according to the active `RotationBalanceMode` so high-volume feeds cannot starve small curated museum collections.
2. **`FileManager.AsyncCleanupOrphans(knownIDs)`**: Sweeps unreferenced files on disk asynchronously.
3. **`SyncProviders()` & Optional `FetchNewImages(false)`**: Refreshes Wallhaven managed collections, Museum Collection OTA JSONs, and (when `NightlyRefresh` is enabled and `ActivityGate` is not suppressed) fetches fresh wallpapers.

---

## 8. Historical Failure Modes & Regression Guards

1. **Intermediate `DerivativePaths` Clobbering (Eliminated)**: `ProcessImageJob` never touches `ImageStore` mid-job, and full-struct `store.Update()` has been replaced by granular mutators (§6).
2. **Flag-Mismatch Invalidation Cascades**: Guarded by consistency tests in `pkg/wallpaper/store_test.go` ensuring `stampProcessingModeFlags` in `downloader.go` and `buildTargetProcessingFlags` in `wallpaper.go` stay 1:1 aligned (including `EffectiveProvider()` museum framing flags).
3. **Incompatible Re-Download Loops**: Prevented by lightweight incompatible tombstones in `ImageStore` (automatically re-evaluated and healed if the user switches from *Quality* to *Flexibility* mode or enables *Aggressive* Virtual Framing).

---

## 9. Virtual Framer & Tune Image Overrides

### 9.1 Sentinel Error Rescue (`ErrRequiresVirtualFraming`)

When an image fails aspect-ratio compatibility in `CheckCompatibility` (never `"insufficient size"` — Spice never upscales) and Virtual Framing is eligible (via global **Frame Mismatched Images**: *Balanced* / *Aggressive*, per-museum **Display as Framed Gallery**, or per-image `FrameOverrideForceOn`), the gate returns `ErrRequiresVirtualFraming`.
- All compatibility gates treat `ErrRequiresVirtualFraming` as rescuable and allow the Master through to `FitImage()`.
- `VirtualFramer` selects one of the **5 period/medium-aware procedural gallery frame styles**, renders lighting, optional bevel paper matting, and an algorithmic or neutral gallery wall at the target monitor's exact pixel dimensions, and stamps `VirtualFramed:<WxH>`.

### 9.2 Tune Image & Quick Bar Live Re-Fitting

When the user adjusts the `3×3` Crop Anchor Grid or toggles Virtual Framing via **Tune Image** or the **Floating Quick Bar**:
- If Smart Fit *Quality* mode forbids unframing an extreme aspect-ratio mismatch, Tune Image locks the frame checkbox on (while still allowing frame size `50%–90%`, paper matting, and wall color adjustments).
- Otherwise, `MonitorController` re-renders the derivative directly from the preserved lossless/raw Master (`ResolveMasterPath(img.ID)`), updates `SetTuningOptions` + `SetDerivativePath`, swaps the OS desktop wallpaper atomically, and releases the UI processing overlay once `OnWallpaperChanged` fires.

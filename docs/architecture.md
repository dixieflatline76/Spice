# Spice Architecture Documentation

> **Status**: Current as of `v3.1`
> **Scope**: System design, data flow, capability interfaces, and component roles

## 1. Executive Summary

Spice is a cross-platform wallpaper rotation engine built as a modular plugin application. Its core design separates **user interaction** (instant, non-blocking) from **background work** (downloading, processing, persisting) through a hybrid concurrency architecture.

Key design principles:
- **Actor Model**: Each monitor is an independent actor with its own state, shuffle deck, and command loop
- **Pipeline Serialization**: Image ingestion from workers flows through a single goroutine, eliminating lock contention on the hot path
- **Hexagonal & Capability-Interface Architecture**: All inner-ring domain components (`pkg/wallpaper`, `pkg/askchilli`, `pkg/hotkey/core`, `pkg/api`, `pkg/i18n`, `util`, `pkg/curation`, `pkg/wallpaper/providers/*`) are 100% pure Go with zero Fyne imports and zero `switch providerID` branches, communicating via declarative UI schemas (`pkg/ui/schema`) and polymorphic provider capability interfaces (`pkg/provider`)
- **Edition Policy (`Full` vs. `Lite`)**: Compile-time (`-tags lite`, `-tags msstore`, `-tags appstore`) and declarative `EditionPolicy` boundaries enforce Lite active-query quotas and omit heavy embedded AI weights cleanly without forks
- **Resolution Buckets & `O(1)` Hot Path**: Images are indexed by `"WxH"` bucket and `idIndex` (`map[string]int`), enabling `O(1)` steady-state `Next`/`Prev` selection
- **I18n & Multilingual NLU**: Pure Go OS locale detection (`go-locale`) delivering native UI strings and offline **Ask Chilli** natural-language understanding across **11 production languages** (`en`, `de`, `es`, `fr`, `it`, `ja`, `pt`, `ru`, `uk`, `zh`, `zh-Hant`; plus dev-only `pseudo.json`)

## 2. System Architecture (Plugin System)

Spice is built as a modular application where core functionality is delivered via plugins.

```mermaid
graph TD
    classDef core fill:#e3f2fd,stroke:#1565c0,stroke-width:2px,color:#000,font-size:16px;
    classDef plug fill:#f3e5f5,stroke:#7b1fa2,stroke-width:2px,color:#000,font-size:16px;

    App[Spice Application]:::core
    PM[Plugin Manager]:::core
    I18n[I18n Engine]:::core
    
    subgraph Plugins ["Loaded Plugins"]
        WP[Wallpaper Plugin]:::plug
        Other[Other Plugins...]:::plug
    end

    App -->|Initializes| PM
    App -->|Initializes| I18n
    PM -->|Manages Lifecycle| Plugins
    
    WP -->|Injects| SettingsUI[Settings Tab]:::core
    WP -->|Injects| TrayUI[Tray Menu Items]:::core
```

## 3. Data Flow: Image Lifecycle

An image moves through the system in four phases:

```mermaid
graph LR
    classDef fetch fill:#e3f2fd,stroke:#1565c0,stroke-width:2px,color:#000;
    classDef pipe fill:#fff3e0,stroke:#e65100,stroke-width:2px,color:#000;
    classDef store fill:#e8f5e9,stroke:#1b5e20,stroke-width:2px,color:#000;
    classDef display fill:#f3e5f5,stroke:#7b1fa2,stroke-width:2px,color:#000;

    A["1. Fetch<br/>(Provider API)"]:::fetch
    B["2. Process<br/>(SmartFit / Virtual Framer)"]:::pipe
    C["3. Store<br/>(ImageStore)"]:::store
    D["4. Display<br/>(Monitor Actor)"]:::display

    A -->|"Raw URLs"| B
    B -->|"Processed Image / Museum Frame"| C
    C -->|"Resolution Bucket Query"| D
```

1. **Fetch**: `FetchNewImages` queries active providers, namespaces image IDs, and submits jobs to the Pipeline
2. **Process**: Worker pool downloads, decodes, and smart-fits images to each monitor's resolution, producing derivatives
3. **Store**: `ImageStore` indexes images by ID and resolution bucket, persists to disk via debounced JSON writes
4. **Display**: Each `MonitorController` actor queries the store for images matching its resolution, shuffles, and applies wallpapers via OS APIs

## 4. Component Architecture

```mermaid
graph TD
    classDef ui fill:#e1f5fe,stroke:#01579b,stroke-width:2px,color:#000,font-size:16px;
    classDef actor fill:#f3e5f5,stroke:#7b1fa2,stroke-width:2px,color:#000,font-size:16px;
    classDef pipe fill:#fff3e0,stroke:#e65100,stroke-width:2px,color:#000,font-size:16px;
    classDef store fill:#e8f5e9,stroke:#1b5e20,stroke-width:2px,color:#000,font-size:16px;

    subgraph UI_Orchestration ["Plugin Manager & Plugin"]
        Plugin[Wallpaper Plugin]:::ui
    end

    subgraph Actor_Layer ["Actor Model (per Monitor)"]
        Monitor1[Monitor Controller 0]:::actor
        Monitor2[Monitor Controller 1]:::actor
    end

    subgraph Shared_Resource ["Shared Resources"]
        Store[(ImageStore)]:::store
    end

    subgraph Pipeline_Layer ["Pipeline Context"]
        Dispatcher{{"Dispatcher<br/>(Fair Bouncer)"}}:::pipe
        Workers[["Worker Pool<br/>(Download/Crop)"]]:::pipe
        Manager(("State Manager<br/>Loop")):::pipe
    end

    %% Interaction Flows
    Plugin -- "1. Dispatch Cmd" --> Monitor1
    Monitor1 -- "2. RLock (Fast)" --> Store
    
    Dispatcher -- "Paced Jobs" --> Workers
    Workers -- "Result (New Image)" --> Manager
    Manager -- "3. Lock (Exclusive)" --> Store
    
    %% Feedback
    Manager -- "Seen Counter Updates" --> Plugin
    Monitor1 -- "Current Wallpaper Change" --> Plugin
```

### 4.1 Monitor Controller — Actor Pattern (`monitor_controller.go`)

Each physical monitor is managed by an autonomous **Actor** with its own goroutine and state.

- **State**: Current image, history stack, shuffle permutation (`ShuffleIDs`, `RandomPos`), pause state
- **Command Loop**: A dedicated goroutine that `select`s on `Commands` channel and `Store.GetUpdateChannel()`
- **Resolution Isolation**: Each monitor queries the Store for images matching its specific resolution via Resolution Buckets
- **Starvation Recovery**: When a bucket is empty, the actor sets `WaitingForImages=true` and auto-retries when the Store signals new content

### 4.2 ImageStore (`store.go`)

The thread-safe data repository.

- **Primary Data**: `[]provider.Image` (sequential access) + `idSet` (`O(1)` existence) + `idIndex` (`O(1)` `GetByID` and per-display query filtering) + `pathSet` (`O(1)` `MarkSeen` by filepath)
- **Resolution Buckets**: `map[string][]string` mapping `"WxH"` → list of compatible image IDs. Enables instant per-monitor image selection
- **Granular Atomic Mutators**: Hot-path pipeline results land via `Add()`, while runtime state changes use narrow field mutators (`SetFavorited`, `SetTuningOptions`, `SetVirtualFramingFlags`, `SetDerivativePath`, `ClearDerivatives`) so concurrent operations never clobber `DerivativePaths`
- **Container vs. Origin Provenance**: `provider.Image` tracks both container routing (`Provider`, `ID`, `SourceQueryID`) and upstream origin provenance (`SourceProvider`, `SourceID` → `EffectiveProvider()`, `EffectiveSourceID()`) so artworks saved into `Favorites` or `LocalFolder` `(AI Added)` museum packs retain museum framing, `By:` attribution, and bidirectional `AvoidSet` protection
- **Persistence**: Debounced (`2s`) atomic JSON writes using deep-cloned snapshots under `RLock` (`saveMu` + `diskSaveMu`)
- **Source-Balanced Quota Management (`Sync`)**: The store enforces the user-configured cache limit via `Sync`, evicting oldest excess entries fairly across active sources/collections according to `RotationBalanceMode` (while protecting currently displayed ephemeral one-shot wallpapers and tracking lightweight incompatible tombstones to prevent re-download loops).
	- **Architectural Rule**: Because the Store relies on deterministic ingestion order, **Providers must never randomly shuffle their returned API arrays.** Providers return deterministic pages; `MonitorController` handles display shuffling.
- **Master Preservation & Format-Preserving Derivatives**: When an image is downloaded, the untouched upstream bytes and original extension (`.jpg`, `.jpeg`, `.png`, `.webp`) are preserved as a "Master" file. When processing layers (`SmartImageProcessor` or `VirtualFramer`) crop or frame the image, the monitor-specific derivative preserves lossless `.png` Masters as lossless `.png` and encodes `.jpg` Masters at quality `95`—never downgrading lossless `.png` derivatives to `.jpg`.
- **Processing Hash & Cache Invalidation**: The Store tracks a `targetFlags` map (the Processing Hash) consisting of all settings that alter image pixels (e.g., SmartFit, FaceCrop, Framing rules). When `Sync()` is called, if the current flags do not match the flags used when an image was cached, the Store automatically invalidates and deletes the stale derivative file. This forces the Pipeline to dynamically re-generate a fresh derivative from the preserved Master image using the new settings.

### 4.3 Pipeline (`pipeline.go`)

The background processing engine.

- **Dispatcher**: Creates a per-provider `pump` goroutine that enforces API rate limits *before* releasing jobs to the shared worker channel. Prevents Head-of-Line blocking between fast and slow providers
- **Worker Pool**: `min(max(2, runtime.NumCPU()/4), 4)` goroutines by default (overridable via `MaxConcurrentProcessors`), preventing `disintegration/imaging` internal goroutine fan-out from oversubscribing OS CPU threads or starving interactive hotkey wakeups
- **Source-Balanced Rotation & Fair Quota**: `MonitorController` supports `Balance by Source` *(default)*, `Balance by Collection`, and `Combined Pool` deck construction while `ImageStore.Sync` protects minority active providers from FIFO cache eviction by high-volume sources
- **State Manager Loop**: Single goroutine consuming `resultChan` and `cmdChan`, serializing writes to the Store. Calls `runtime.Gosched()` after each operation to prevent starving UI readers

### 4.4 Fetch & Pagination System

Image fetching is triggered by monitors and throttled by the plugin:

1. **MonitorController** detects starvation (bucket < 5 images) or cycle exhaustion (> 80% of shuffle list consumed)
2. **`RequestFetch()`** (centralized gatekeeper) — debounces concurrent triggers and enforces `1m → 5m → 15m → 60m` progressive starvation backoff when upstream queries yield zero new compatible wallpapers (resetting immediately on config/query edits)
3. **`ProviderCooldownTracker`** (`provider_cooldown.go`) — centralized engine-level circuit breaker (tunable via `tuning.json`) that cools down individual providers and drains queued dispatcher jobs on `429` or consecutive `401`/`403`/`5xx`/timeout failures
4. **`FetchNewImages()`** — iterates effective active queries (`EditionPolicy`-aware), pushes down component-wise `(minW, minH)` search hints via `ResolutionAwareProvider.WithResolution`, and tracks per-query `page` counters persisted to `query_pages.json`
5. **Safe Page Wrapping** — when a provider returns `0` results for `page > 1` with `err == nil`, auto-resets to page `1`

#### The Museum Provider Overlapping Stride Architecture

While standard providers (like Wallhaven) respond linearly to the global `page` variable passed by `FetchNewImages`, museum APIs often lack stable, sequential pagination. Furthermore, many museum artifacts are aggressively rejected by the SmartFit pipeline due to extreme aspect ratios. 

To ensure a steady stream of usable images without skipping IDs, museum providers employ a "Workaround Architecture":
- **`idCache`**: A localized list of pre-scraped artifact IDs.
- **`poolCache`**: An on-disk cache representing a large bucket of potentially valid artwork.

Instead of directly querying an API page-by-page, the museum provider reads the global `page` integer provided by `FetchNewImages()` and uses it as an *index multiplier* against its `idCache`. 

**The Overlapping Stride Fix:** Because the SmartFit pipeline acts as a strict gatekeeper, fetching 100 images might only yield 20 accepted wallpapers. If the global `page` simply skipped ahead by the number of *scanned* items, the system would mathematically skip over massive chunks of unscanned IDs. To solve this, museum providers use an **Overlapping Stride**. The index stride strictly matches the `targetCount` (e.g., 20) instead of the scan size (e.g., 300). This guarantees that Page 2 starts exactly where Page 1 *should* have stopped if yield was 100%, re-scanning the gap. Since previously fetched items are stored in the local `poolCache`, re-scanning this overlap is instantaneous and network-free, ensuring zero valid IDs are skipped.

### 4.5 Scheduler & Nightly Maintenance (`scheduler.go`)

A persistent goroutine (`StartNightlyRefresh`) runs unconditionally and handles:
- **Day-change detection**: Triggers maintenance on the first tick after midnight
- **Cache grooming**: `store.Sync()` with active query IDs and processing flags
- **Orphan cleanup**: `FileManager.CleanupOrphans()` removes unknown files
- **Provider sync**: Wallhaven collection sync, museum remote config refresh
- **Conditional image fetch**: Only if `NightlyRefresh` preference is enabled

## 5. Interaction Flows

### 5.1 "Next Wallpaper" Flow

```mermaid
sequenceDiagram
    participant User
    participant Plugin as Wallpaper Plugin
    participant MC as "Monitor Controller (Actor)"
    participant Store as ImageStore
    participant OS as "OS / Wallpaper API"

    User->>Plugin: Click "Next"
    activate Plugin
    Plugin->>MC: Dispatch(CmdNext)
    deactivate Plugin
    
    activate MC
    Note right of MC: 1. Query Resolution Bucket
    MC->>Store: GetIDsForResolution(resKey)
    Note right of MC: 2. Pick next from shuffled deck
    MC->>Store: GetByID(nextID)
    Store-->>MC: Image Info
    
    Note right of MC: 3. Apply wallpaper
    MC->>OS: setWallpaper(path)
    MC->>Store: MarkSeen(path)
    MC->>Plugin: Signal Change (Tray Menu update)
    deactivate MC
```

### 5.2 "Delete Wallpaper" Flow

```mermaid
sequenceDiagram
    participant User
    participant Plugin as Wallpaper Plugin
    participant MC as "Monitor Controller (Actor)"
    participant Store as ImageStore

    User->>Plugin: Click "Delete"
    activate Plugin
    Plugin->>MC: Dispatch(CmdDelete)
    deactivate Plugin
    
    activate MC
    MC->>Store: Remove(ID) [adds to AvoidSet]
    Note right of MC: FileManager: async deep delete
    MC->>MC: next() [auto-advance]
    deactivate MC
```

## 6. Schema-Driven UI — Hexagonal Architecture

Spice uses a **Hexagonal Architecture (Ports & Adapters)** for its settings UI. All providers are **100% Fyne-free** — they declare their UI via pure Go `schema.PanelSchema` structs (the **port**), and the rendering engine translates them into Fyne widgets (the **adapter**).

```mermaid
graph LR
    classDef port fill:#e8f5e9,stroke:#1b5e20,stroke-width:2px,color:#000,font-size:14px;
    classDef adapter fill:#fff3e0,stroke:#e65100,stroke-width:2px,color:#000,font-size:14px;
    classDef domain fill:#e3f2fd,stroke:#1565c0,stroke-width:2px,color:#000,font-size:14px;

    subgraph Inner ["Inner Ring (Pure Go)"]
        Schema["pkg/ui/schema<br/>PanelSchema, BoolItem,<br/>SecretItem, QueryListItem..."]:::port
        SMI["pkg/ui/setting<br/>SettingsManager interface"]:::port
        Providers["pkg/wallpaper/providers/*<br/>Zero Fyne imports"]:::domain
    end

    subgraph Outer ["Outer Ring (Fyne)"]
        Engine["ui/settings_manager.go<br/>RenderSchema() adapter"]:::adapter
    end

    Providers -- "Returns *schema.PanelSchema" --> Schema
    Providers -- "Depends on" --> SMI
    Engine -- "Implements" --> SMI
    Engine -- "Renders" --> Schema
```

- **Schema (Port)**: `pkg/ui/schema/schema.go` defines 13+ pure Go types (`BoolItem`, `TextItem`, `SelectItem`, `SecretItem`, `AsyncButtonItem`, `QueryListItem`, `OAuthPickerItem`, `FolderPickerItem`, etc.)
- **SettingsManager (Port)**: `pkg/ui/setting/setting_manager.go` defines the interface
- **Engine (Adapter)**: `ui/settings_manager.go` implements the full rendering pipeline with a **Registry Pattern** (Baseline seeding → Dirty detection → Atomic commit)

## 7. Resource Management

### 7.1 Deep Cache Cleaning

When a query is deleted, a callback chain fires: `Config.onQueryRemoved` → `store.RemoveByQueryID` → `FileManager.DeepDeleteBatch` (Master + all Derivatives).

### 7.2 Provider Strategies

| Strategy | Examples | Flow |
|:---|:---|:---|
| **API Fetch** | Wallhaven, Pexels, Wikimedia | Query API → Get URLs → Download on demand |
| **Import/Pick** | Google Photos | Launch Picker → Bulk download to local cache → Scan as local files |
| **Local Scan** | Favorites, Local Folders | Scan local directory → Index files directly |

### 7.3 Provider Categorization

Providers are categorized by `provider.ProviderType` for UI placement (**12 active providers** in production):
- **TypeMuseum**: 6 active institutional Open-Access collections (*The Met*, *Art Institute of Chicago*, *Cleveland Museum of Art*, *Rijksmuseum*, *Statens Museum for Kunst*, *J. Paul Getty Museum*; *National Palace Museum* is present in `providers/npm/` as `.disabled`). Placed under the **Museums** tab.
- **TypeCommunity**: 3 community/search APIs (*Wallhaven*, *Pexels*, *Wikimedia Commons*). Placed under the **Community** tab.
- **TypePersonal**: 3 personal libraries and local storage (*Google Photos*, *Local Folders*, *Favorites*). Placed under the **Personal** tab.

Providers optionally implement narrow **Capability Interfaces** in `pkg/provider/provider.go` (`CatalogSearchProvider`, `SearchQueryProvider`, `ExclusionQueryProvider`, `ResolutionAwareProvider`, `PacedProvider`, `Syncer`, `RemoteConfigSyncer`, `ThumbnailProvider`, `GalleryProvider`) so Ask Chilli, MCP, and the core fetch engine dispatch polymorphically with zero hardcoded provider switches.

### 7.4 Smart Fit — Image Processing Pipeline

When SmartFit is enabled, every image passes through a content-aware cropping pipeline before being saved as a monitor-specific derivative:

```mermaid
graph TD
    classDef analysis fill:#e3f2fd,stroke:#1565c0,stroke-width:2px,color:#000;
    classDef strategy fill:#fff3e0,stroke:#e65100,stroke-width:2px,color:#000;
    classDef core fill:#e8f5e9,stroke:#1b5e20,stroke-width:2px,color:#000;
    classDef frame fill:#f3e5f5,stroke:#7b1fa2,stroke-width:2px,color:#000;

    A["FitImage()"]:::core --> VF{"VirtualFramed?"}:::frame
    VF -->|"Yes"| VFF["VirtualFramer.Frame()"]:::frame
    VF -->|"No"| B["analyzeFace() — pigo"]:::analysis
    VF -->|"No"| C["calculateEnergy()"]:::analysis
    B --> D{"selectStrategy()"}:::core
    C --> D
    D -->|"Face + Crop ON"| E["FaceCropStrategy"]:::strategy
    D -->|"Face + Crop OFF"| F["SmartPanStrategy<br/>(Face Boost)"]:::strategy
    D -->|"No Face"| G["EntropyCropStrategy<br/>(smartcrop)"]:::strategy
    D -->|"Low Energy"| H["SmartPanStrategy<br/>(Center)"]:::strategy
    E --> I["smartPanAndResize()"]:::core
    F --> I
    G --> I
    H --> I
    VFF --> Out["Final Image"]:::core
    I --> Out
```

**Key design insight 1 (Virtual Framing & 5 Gallery Styles)**: The `VirtualFramer` sits in front of `SmartImageProcessor`. When an image fails aspect-ratio gates (never `"insufficient size"`, as Spice never upscales) and framing is active (*Balanced*, *Aggressive*, per-museum *Display as Framed Gallery*, or manual override), compatibility checks return `ErrRequiresVirtualFraming`, routing the uncropped artwork into one of **5 period/medium-aware procedural gallery frame styles** on an algorithmic or neutral gallery wall. *(Separately, **Focus Mode** temporarily swaps all connected displays to a clean slate canvas without altering user pause or rotation state.)*

**Key design insight 2 (Crop Strategies)**: All cropping strategies converge on `smartPanAndResize()`, which takes a center point and crops the largest possible region matching the target aspect ratio around that point. Face detection and smartcrop are **completely separate paths** — they never interact. This design makes extending the crop logic (e.g., user crop anchors) trivial: any new strategy just provides a center point.

> For the full decision tree, Sentinel Error handling, and tuning parameters, see [Internal Developer Context — Section 8](internal_developer_context.md#8-smart-fit-20--image-processing-pipeline).

## 8. ID Namespacing (Middleware)

To prevent ID collisions across providers, IDs are namespaced at the ingestion boundary:

```mermaid
sequenceDiagram
    participant P as Plugin (fetch_logic.go)
    participant Prov as ImageProvider
    participant Disp as Dispatcher
    participant Pipe as Worker/Store

    Note over P,Prov: "1. Ingestion Phase"
    P->>Prov: FetchImages()
    Prov-->>P: []Image (IDs: 123, 456)
    Note right of P: "Middleware: Prefix IDs (Provider_123)"
    P->>Disp: Submit(namespacedJob)
    Disp->>Pipe: Pace & Queue Job

    Note over Pipe,Prov: "2. Interaction Phase (Lazy Processing)"
    Pipe->>Pipe: Get namespaced ID (Provider_123)
    Note right of Pipe: "Middleware: Strip Prefix (123)"
    Pipe->>Prov: EnrichImage(raw_img)
    Prov-->>Pipe: raw_modified_img
    Note right of Pipe: "Middleware: Restore Prefix (Provider_123)"
    Pipe->>Pipe: Save enriched image to Store
```

The Store and FileManager only see namespaced IDs. Providers remain unaware of namespacing.

## 9. Configuration Management (Migration Chain)

Spice uses a **Chain of Responsibility** pattern to manage evolving configuration schemas:
- **MigrationChain**: A sequence of `MigrationStep` functions (e.g., `UnifyQueriesStep`, `EnsureFavoritesStep`)
- On startup, `loadFromPrefs` executes the chain. If any step modifies the config, a save is triggered automatically

## 10. The Curation Engine & Salon Math Gallery

Spice features a robust **Curation Engine** (`pkg/curation/manager.go`) that manages thousands of hand-picked museum masterpieces without relying on brittle search APIs.

- **The Git-Driven Content System**: Spice treats `raw.githubusercontent.com` as a CDN. The Curation Engine fetches remote JSON updates on a nightly OTA (Over-The-Air) schedule, falling back to local cache or embedded assets if offline. This allows curators to add new artworks instantly without requiring users to update the Spice binary.
- **The Salon Math Gallery** (`pkg/gallery/salon.go`): To present these collections beautifully in the UI (e.g., in `docs/collections.html` or internal previews), Spice uses a custom mathematical packer. The `PackSalon` algorithm takes an array of images of various aspect ratios and uses a deterministic spiral-collision search to pack them tightly into an organic, "Salon-style" wall arrangement (inspired by 19th-century French academies), scaling secondary pieces around a primary centerpiece.

## 11. Key Files

| Component | File Path | Responsibility |
| :--- | :--- | :--- |
| **Interfaces**| `pkg/wallpaper/interfaces.go`| `JobSubmitter` and `StoreInterface` |
| **Store** | `pkg/wallpaper/store.go` | Data repository, resolution buckets |
| **Pipeline** | `pkg/wallpaper/pipeline.go` | Worker pool, Dispatcher, State Manager |
| **Actor** | `pkg/wallpaper/monitor_controller.go`| Per-monitor state & wallpaper logic |
| **Controller**| `pkg/wallpaper/wallpaper.go` | Main plugin orchestrator |
| **Processor** | `pkg/wallpaper/smart_image_processor.go` | Face detection, cropping strategies |
| **Crop Strategies** | `pkg/wallpaper/crop_strategies.go` | FaceCrop, SmartPan, EntropyCrop strategy implementations |
| **Fetch Logic** | `pkg/wallpaper/fetch_logic.go` | Provider queries, pagination, dedup |
| **Dispatcher** | `pkg/wallpaper/dispatcher.go` | Fair queue, per-provider rate limiting |
| **Scheduler** | `pkg/wallpaper/scheduler.go` | Nightly maintenance, refresh cycles |
| **ActivityGate** | `pkg/wallpaper/activity_gate.go` | Automatic game/fullscreen/battery suppression engine |
| **Activity** | `pkg/activity/activity.go` | Pure OS fullscreen, process allowlist, battery & GPU 3D load detection |
| **Hotkey Core** | `pkg/hotkey/core/{controller,gate,hudrender,keymap}` | Pure-Go Quick Bar HUD state machine, `LeftModGate`, 4-zone vector pill renderer (with progressive 15-use label graduation), and keymap |
| **Hotkey Native** | `pkg/hotkey/native/{windows,darwin,linux}` | Dedicated Win32 `THREAD_PRIORITY_ABOVE_NORMAL` Raw Input/Layered HUD & lock-free macOS Carbon/NSPanel adapters |
| **Ask Chilli NLU** | `pkg/askchilli/` & `asset/askchilli_model_*.go` | 11-language offline Stage-1 Hassil FST + Concept-to-English FSTs & Stage-2 pure-Go Hugot INT8 `bge-micro-v2` semantic router (`!lite`) |
| **Ask Chilli UI** | `ui/chillihost/`, `ui/chillirender/`, `pkg/ui/fontstack/` | Native borderless Spotlight glass window, vector pill/Answer Drawer renderer, and shared multi-script font fallback stack |
| **Edition Policy** | `pkg/wallpaper/edition_policy.go` | Full Edition vs. Spice Lite capability flags and active-query quota enforcement |
| **Cooldowns** | `pkg/wallpaper/provider_cooldown.go` | Centralized `ProviderCooldownTracker` circuit breaker & queue drainer |
| **MCP Server** | `pkg/api/mcp*.go` & `pkg/wallpaper/mcp_*.go` | Opt-in stateless Streamable-HTTP MCP server (`49453`), capability-based search routing, one-shot museum preview, and `(AI Added)` packs |
| **Schema** | `pkg/ui/schema/schema.go` | PORT: Framework-agnostic UI contract |
| **Settings** | `pkg/ui/setting/setting_manager.go` | PORT: SettingsManager interface |
| **Engine** | `ui/settings_manager.go` | ADAPTER: Fyne rendering engine |

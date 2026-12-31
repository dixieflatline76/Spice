# How to Create a New Image Provider

A technical guide for implementing new image sources in Spice `v3.x`.

### Recommended Reading Order

1. **This guide** — `ImageProvider` contract, capability interfaces, declarative UI schemas, and `Apply Changes` lifecycle.
2. [**`architecture.md`**](architecture.md) — Ingestion pipeline, `ImageStore`, and `MonitorController` actors.
3. [**`internal_developer_context.md`**](internal_developer_context.md) — Lock hierarchy, golden engine rules, and i18n constraints.
4. [**`creating_new_museum_providers.md`**](creating_new_museum_providers.md) — Additional curation and framing conventions for open-access cultural institutions.

---

## 1. Provider Architecture & Policy-Free Boundary

Spice's core engine (`store.go`, `pipeline.go`, `monitor_controller.go`), natural-language Spotlight (**Ask Chilli**), and **MCP Server** never hardcode `switch providerID` branches. Instead, each provider lives in `pkg/wallpaper/providers/<name>/` as a **100% Fyne-free, policy-free catalog adapter**:

- **Zero Fyne Imports:** Providers return pure-Go `*schema.PanelSchema` structs (`pkg/ui/schema`) and raw `[]byte` embedded icons.
- **Zero Display or Aspect-Ratio Filtering:** Providers must **never** filter results by aspect ratio, orientation, or monitor dimensions — `SmartImageProcessor` and `VirtualFramer` evaluate compatibility per connected display downstream.
- **Zero Shuffling:** Providers return deterministic pages; `MonitorController` handles display shuffling.

### Directory Structure

```text
pkg/wallpaper/providers/example/
├── example.go       # ImageProvider + optional capability interfaces + init() registration
├── const.go         # Base URLs, URL regexes (<Name>URLRegexp for browser extension sync)
├── icon.png         # 64x64px embedded PNG icon (//go:embed icon.png)
└── example_test.go  # Hermetic offline unit tests (httptest.NewServer)
```

---

## 2. Core Interface Contract (`provider.ImageProvider`)

Every provider implements the 13-method `provider.ImageProvider` interface in `pkg/provider/provider.go`:

```go
type ImageProvider interface {
    // --- Identity & Display ---
    ID() string                   // Stable, non-localized internal ID (e.g., "Pexels"). NEVER change once shipped.
    Name() string                 // Localized full name, e.g., i18n.T("Pexels")
    Title() string                // Concise display title for tray menus & accordion headers
    GetProviderIcon() interface{} // Raw []byte (//go:embed icon.png), theme icon key string, or nil (NEVER a Fyne type!)

    // --- Provider Metadata ---
    Type() ProviderType                   // provider.TypeCommunity, provider.TypePersonal, or provider.TypeMuseum
    GetAttributionType() AttributionType  // provider.AttributionBy ("By: ...") or provider.AttributionIn ("In: ...")
    HomeURL() string                      // Canonical website URL
    SupportsUserQueries() bool            // true if users can add custom searches/URLs; false for curated-only museums

    // --- Core Capabilities ---
    ParseURL(webURL string) (string, error)
    FetchImages(ctx context.Context, apiURL string, page int) ([]Image, error)
    EnrichImage(ctx context.Context, img Image) (Image, error)

    // --- Declarative UI ---
    CreateSettingsPanel(sm setting.SettingsManager) *schema.PanelSchema
    CreateQueryPanel(sm setting.SettingsManager, pendingUrl string) *schema.PanelSchema
}
```

### Key Implementation Notes

- **`GetProviderIcon() interface{}`**: Use `//go:embed icon.png` into `var iconBytes []byte` and return `iconBytes` directly. Both `ui/settings_manager.go` and the tray adapter turn `[]byte` into framework resources in the outer ring — keeping your provider package 100% pure Go.
- **`FetchImages(ctx, apiURL, page)`**: `page` is `1`-indexed. Respect `ctx.Done()`. Return raw provider-local IDs (e.g. `"12345"`) — the ingestion middleware automatically namespaces them to `"<ProviderID>_12345"` before storing and strips the prefix before calling `EnrichImage`.
- **`EnrichImage(ctx, img)`**: Optional lazy metadata hook invoked right before downloading an image. If `FetchImages` already populated `Path`, `ViewURL`, `Attribution`, `Title`, `Artist`, and `Tags`, simply return `img, nil`.

---

## 3. Optional Capability Interfaces (`pkg/provider/provider.go`)

Implement any subset of these narrow interfaces to opt into engine, Ask Chilli, and MCP capabilities with zero core-engine edits:

| Capability Interface | Purpose |
| :--- | :--- |
| **`CatalogSearchProvider`** | Enables **Ask Chilli** (`Enter` one-shot & `(AI Added)` packs) and **MCP** (`show_wallpaper_now` / `add_wallpaper_query`) to route natural-language searches or pasted URLs to your provider via `QueryAliases()`, `IsSearchReady()`, `MatchesQueryURL()`, `MatchesNativeSyntax()`, `SupportsQueryStyle(style)`, and `BuildSearchQuery(req)`. |
| **`SearchQueryProvider`** | Extends `CatalogSearchProvider` with `SupportsPersistedSearchQueries() bool` for providers that save recurring live search queries in `Config.Queries` (e.g., Wallhaven, Pexels, Wikimedia). |
| **`ExclusionQueryProvider`** | Extends `SearchQueryProvider` with `BuildSearchQueryWithExclusions(req, exclude)` for search backends supporting native negative tag exclusion (e.g., Wallhaven `-people`). |
| **`ResolutionAwareProvider`** | `WithResolution(apiURL, minW, minH) string` — pushes component-wise minimum display dimensions into search query URLs in `fetch_logic.go` (never called on Master download URLs). |
| **`PacedProvider`** | `GetAPIPacing()` and `GetProcessPacing()` — spaces out requests in the fair-queuing `Dispatcher` before jobs reach the worker pool (`min(max(2, NumCPU/4), 4)` workers). |
| **`HeaderProvider` / `CustomClientProvider`** | Supplies custom download HTTP headers (`GetDownloadHeaders()`) or a specialized `*http.Client` (`GetClient()`). Note: Spice's engine already provides centralized `429`/`5xx`/auth circuit breaking via `ProviderCooldownTracker` (`provider_cooldown.go`), so providers do not need bespoke circuit breakers. |
| **`Syncer` / `RemoteConfigSyncer`** | Automated account synchronization (e.g., Wallhaven managed collections) or nightly remote catalog refresh. |
| **`ThumbnailProvider` / `GalleryProvider`** | Batch thumbnail resolution and static HTML Offline Salon Gallery generation for curated museum collections. |

---

## 4. Declarative Settings & Query Panels (`pkg/ui/schema`)

All domain state and persistence mutations (`Add*`, `Remove*`, `Enable*`, `Disable*`, `Get*`, `Set*`) belong on `*wallpaper.Config` (`pkg/wallpaper/config.go`). Your provider UI methods simply map `*Config` getters and handlers onto pure-Go `schema.*` structs.

### 4.1 Available Schema Items

| Schema Type | Use For | Persistence Model |
| :--- | :--- | :--- |
| `schema.SecretItem` | API keys & credentials (`OnVerify` with `10s` timeout + `OnClear`) | Transactional (immediate on Verify / Clear) |
| `schema.OAuthPickerItem` | Browser OAuth + media picker flow (e.g., Google Photos) | Transactional |
| `schema.BoolItem` | Checkboxes / toggles (`ApplyFunc`, `NeedsRefresh`) | Staged via **Apply Changes** |
| `schema.TextItem` | Text or numeric (`IsNumeric: true`) inputs with `Validator` | Staged via **Apply Changes** |
| `schema.SelectItem` | Dropdowns (`Options` wrapped in `i18n.T(...)`) | Staged via **Apply Changes** |
| `schema.SliderItem` | Stepped numeric sliders | Staged via **Apply Changes** |
| `schema.DisplayTargetItem` | Per-collection display pinning (`All Displays` or `#1..#N`) | Staged via **Apply Changes** |
| `schema.QueryListItem` | Interactive collection list (`Add New Collection`, toggle, delete, per-display pin) | Immediate row actions (quota-aware in Spice Lite) |
| `schema.FolderPickerItem` | Native OS folder picker | Immediate |
| `schema.AppPickerItem` | Native executable/app list picker | Staged via **Apply Changes** |
| `schema.ButtonItem` / `AsyncButtonItem` / `ConfirmButtonItem` | Action buttons, background tasks, and destructive confirmations | Action callback |
| `schema.HyperlinkItem` / `schema.LabelItem` | External links and descriptive copy | Read-only |

> **Never Mix Double-Persistence:** Staged items (`BoolItem`, `TextItem`, `SelectItem`, `SliderItem`) must **only** mutate `Config` inside `ApplyFunc` when the user clicks **Apply Changes**. Set `NeedsRefresh: true` whenever changing the setting requires invalidating cached derivatives or fetching new images (`RefreshImagesAndPulse`).

### 4.2 Example: Settings + Query Panels

```go
func (p *Provider) CreateSettingsPanel(sm setting.SettingsManager) *schema.PanelSchema {
    return &schema.PanelSchema{
        Sections: []schema.SectionSchema{
            {
                Title: i18n.T("Authentication"),
                Items: []schema.ItemSchema{
                    schema.SecretItem{
                        Name:         "exampleAPIKey",
                        Label:        i18n.T("API Key:"),
                        Help:         i18n.T("Enter your API key."),
                        InitialValue: p.cfg.GetExampleAPIKey(),
                        OnVerify:     p.verifyAPIKey, // Uses context.WithTimeout(ctx, 10*time.Second)
                        OnClear:      p.cfg.ClearExampleAPIKey,
                    },
                },
            },
        },
    }
}

func (p *Provider) CreateQueryPanel(sm setting.SettingsManager, pendingURL string) *schema.PanelSchema {
    return &schema.PanelSchema{
        Sections: []schema.SectionSchema{
            {
                Title: i18n.T("Collections"),
                Items: []schema.ItemSchema{
                    schema.QueryListItem{
                        ID: "exampleQueries",
                        GetQueries: func() []schema.Query {
                            raw := p.cfg.GetQueriesByProvider(p.ID())
                            out := make([]schema.Query, 0, len(raw))
                            for _, q := range raw {
                                out = append(out, schema.Query{
                                    ID:             q.ID,
                                    URL:            q.URL,
                                    Description:    q.Description,
                                    Active:         q.Active,
                                    Managed:        q.Managed,
                                    TargetMonitors: q.TargetMonitors,
                                })
                            }
                            return out
                        },
                        EnableQuery:  p.cfg.EnableQuery,
                        DisableQuery: p.cfg.DisableQuery,
                        RemoveQuery:  p.cfg.RemoveQuery,
                    },
                    schema.ButtonItem{
                        Name:       "addExampleCollection",
                        ButtonText: i18n.T("Add New Collection"),
                        OnPressed: func() {
                            sm.ShowAddQueryDialog(schema.AddQueryConfig{
                                Title:          i18n.T("Add New Collection"),
                                URLPlaceholder: i18n.T("Paste search or collection URL"),
                                AddHandler: func(desc, rawURL string, active bool) (string, error) {
                                    apiURL, err := p.ParseURL(rawURL)
                                    if err != nil {
                                        return "", err
                                    }
                                    return p.cfg.AddProviderQuery(p.ID(), desc, apiURL, active)
                                },
                            }, pendingURL, "", func() { sm.RefreshUI() })
                        },
                    },
                },
            },
        },
    }
}
```

> **Automatic Display Pinning & Edition Policy:** `PrefsPanelBuilder.buildProviderContent` (`pkg/wallpaper/ui_builder.go`) automatically attaches per-display pinning (`GetDisplays`, `GetTargetMonitors`, `SetTargetMonitors`) in Full Edition and active-query quota caps (`ApplyEditionQuotaToPanel`) in Spice Lite onto every `schema.QueryListItem`.

---

## 5. Deterministic Pagination Rule (Never Shuffle in Providers)

1. **Deterministic Ordering:** Always pass the `1`-indexed `page` parameter straight to the upstream API's native pagination (`page` or `offset = (page-1)*limit`) and return items in deterministic order.
2. **Safe Page Wrapping:** When the upstream API reaches the end of results (`len(images) == 0` with `err == nil` on `page > 1`), return `nil, nil` — `fetch_logic.go` automatically wraps the query's page counter back to Page 1. Never return `nil, nil` on transient HTTP errors (return the `error` so page counters are preserved and `ProviderCooldownTracker` can back off cleanly).
3. **No Unbounded In-Memory Caches:** Do not slurp entire remote catalogs into unbounded Go maps.

---

## 6. Automated Registration, Disabling & Browser Extension Sync

1. **Register in `init()`:** Call `wallpaper.RegisterProvider(NewProvider)` inside your package's `init()` and run `go generate ./...` (or `make generate`), which updates `cmd/spice/zz_generated_providers.go`.
2. **Edition Policy Check:** Review `pkg/wallpaper/edition_policy.go` to decide whether the new provider is unlocked in Spice Lite or restricted/quota-capped to Full Edition.
3. **Temporarily Disabling a Provider:** Place an empty `.disabled` file in `pkg/wallpaper/providers/<name>/.disabled` and re-run `go generate ./...` (for example, `pkg/wallpaper/providers/npm/.disabled`).
4. **Browser Extension LiveSync:** To let the Chrome, Firefox, and Safari extensions auto-detect your provider's URLs, export `<Name>URLRegexp` in `pkg/wallpaper/providers/<name>/const.go` and run `make sync-extension`.

---

## 7. Localization (`11` Languages) & Hermetic Testing

- **i18n (`11` Production Languages):** Wrap every user-visible string in static `i18n.T("...")` or `i18n.Tf("...", map[string]any{...})`, run `make gen-i18n`, populate translations across all files in `pkg/i18n/translations/*.json` (allowlisting legitimate proper nouns in `allowIdenticalToEnglish` in `cmd/util/gen_i18n/main.go`), and verify `make check-i18n`.
- **Hermetic Offline Tests (`>= 90%` Coverage):** Test `ParseURL`, `FetchImages`, `EnrichImage`, capability interface methods, and UI panel schemas using `httptest.NewServer` (never hit live external servers in default unit tests; gate any optional live smoke test with `if os.Getenv("SPICE_LIVE_TESTS") == "" { t.Skip(...) }`).

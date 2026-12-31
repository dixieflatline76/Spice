# How to Create a New Museum Provider

This guide explains how to add an Open-Access cultural institution (such as The Met, Art Institute of Chicago, Rijksmuseum, Cleveland Museum of Art, J. Paul Getty Museum, or Statens Museum for Kunst) to Spice `v3.x`.

Museum providers build on [**`creating_new_providers.md`**](creating_new_providers.md) (`provider.ImageProvider`) with curated tours, Offline Salon Galleries, Virtual Museum Framing, and optional natural-language catalog search.

---

## 1. Core Philosophy

1. **Curated Tours by Default (`SupportsUserQueries() == false`):** Raw museum databases contain hundreds of thousands of coins, shards, and archival fragments. Under **Preferences → Wallpaper → Museums**, Spice presents hand-curated collections (*Director's Cut*, *The Impressionists*, *Dutch Golden Age*, *Arts of Asia*) backed by `docs/collections/<id>.json`.
2. **Evangelist Museum Header:** Every museum card highlights the institution's mission, location, Open Access (CC0 / Public Domain) license link, **Plan a Visit** map button, **Visit Website**, **Donate**, and **`Display as Framed Gallery`**.
3. **Policy-Free Catalog Adapter (Zero Aspect-Ratio Filtering):** Museum providers must **never** reject artworks in Go code based on aspect ratio, orientation, or monitor dimensions (never add `ratio > 3.0 || ratio < 0.33` helpers). Scrolls, portraits, tondos, and panels are evaluated downstream per connected monitor and rescued uncropped on a lit gallery wall by `VirtualFramer` (`ErrRequiresVirtualFraming`).
4. **Optional Natural-Language Search (`CatalogSearchProvider`):** Museums that expose a high-quality public search API (such as CMA, SMK, and Art Institute of Chicago) can additionally implement `provider.CatalogSearchProvider` (`SupportsQueryStyle(provider.QueryStyleClassicArt) > 0`) while keeping `SupportsUserQueries() == false`. That allows **Ask Chilli** and **MCP** (`show_wallpaper_now` & `<Topic> (AI Added)` multi-museum Local Folders) to search their open-access paintings directly without cluttering the curated Museum Preferences UI.

---

## 2. Directory & Registration Checklist

```text
pkg/wallpaper/providers/<shortid>/
├── <shortid>.go       # ImageProvider + ThumbnailProvider (+ optional CatalogSearchProvider)
├── const.go           # Endpoints, provider ID constant
├── icon.png           # 64x64px embedded PNG icon (//go:embed icon.png)
└── <shortid>_test.go  # Hermetic httptest unit tests
```

When adding a new museum provider, wire these four touchpoints:
1. Create `docs/collections/<curation_key>.json` (the single source of truth for curated tours).
2. Add the provider ID to `canonicalMuseumProviders` in `pkg/wallpaper/config.go` (so `Display as Framed Gallery` defaults and provenance flags recognize it).
3. Register the provider via `wallpaper.RegisterProvider(...)` in `init()` and run `make generate` (`cmd/util/gen_providers`, `cmd/util/sync_collections`, `cmd/gallerygen`).
4. Verify `EditionPolicy` (`pkg/wallpaper/edition_policy.go`) automatically classifies `provider.TypeMuseum` under the `"museum"` quota group (`unlimited` in Full Edition, `1` active museum tour in Spice Lite).

---

## 3. Identity & Attribution Methods

- **`ID() string`**: Stable, non-localized identifier (e.g., `"ClevelandMuseum"`). Never change once shipped.
- **`Name() string`**: Localized full institution name via `i18n.T("Cleveland Museum of Art")`.
- **`Title() string`**: Concise display title for tray menus and compact badges (e.g., `"CMA"` or `i18n.T("The Met")`).
- **`GetProviderIcon() interface{}`**: Return raw `[]byte` from `//go:embed icon.png` (zero Fyne imports).
- **`Type() provider.ProviderType`**: Return `provider.TypeMuseum`.
- **`GetAttributionType() provider.AttributionType`**: Return `provider.AttributionBy`.
- **Attribution String Format**: Populate `img.Title`, `img.Artist`, `img.Year`, `img.Description`, and `img.Attribution` with the artist and title **without** prepending the museum's own name (e.g., `"Claude Monet — Water Lilies"`), because the tray menu already displays `Source: <Museum>` right above `By: <Attribution>`.

---

## 4. Implementing the Declarative Museum UI

### 4.1 Museum Header & `Display as Framed Gallery` (`CreateSettingsPanel`)

Use `schema.CreateMuseumSettingsPanel` (`pkg/ui/schema/museum.go`) and wire `MuseumFramingGetFunc` / `MuseumFramingSetFunc` to `*wallpaper.Config`:

```go
func (p *Provider) CreateSettingsPanel(sm setting.SettingsManager) *schema.PanelSchema {
    return schema.CreateMuseumSettingsPanel(schema.MuseumSettingsConfig{
        ID:          p.ID(),
        Title:       i18n.T("Cleveland Museum of Art"),
        Location:    i18n.T("Cleveland, OH, USA"),
        LicenseURL:  "https://www.clevelandart.org/open-access",
        Description: i18n.T("Explore Open Access masterpieces spanning 6,000 years of human creativity."),
        MapQuery:    "Cleveland Museum of Art",
        WebsiteURL:  "https://www.clevelandart.org",
        DonateURL:   "https://give.clevelandart.org",
        MuseumFramingGetFunc: func() bool {
            return p.cfg.GetMuseumFraming(p.ID())
        },
        MuseumFramingSetFunc: func(enabled bool) {
            p.cfg.SetMuseumFraming(p.ID(), enabled)
        },
    }, sm.OpenURL)
}
```

When `MuseumFramingGetFunc` and `MuseumFramingSetFunc` are provided, `CreateMuseumSettingsPanel` automatically renders the staged **`Display as Framed Gallery`** checkbox (`NeedsRefresh: true`), which presents **all** artworks from that museum in one of Spice's 5 period/medium-aware gallery frames regardless of aspect ratio.

### 4.2 Curated Tours, Per-Display Pinning & Salon `Preview` (`CreateQueryPanel`)

Use Spice's shared museum curation panel builder (`pkg/wallpaper/curation_ui.go`) so every curated tour row automatically gets:
- Staged `BoolItem` activation (`NeedsRefresh: true`, respecting Lite's 1-museum quota cleanly).
- Per-collection **`Displays`** target button (`schema.DisplayTargetItem`) in Full Edition.
- One-click **`Preview`** button opening the offline HTML Salon Gallery for that tour.

---

## 5. Centralized Curation JSON (`docs/collections/<name>.json`)

> [!IMPORTANT]
> Only edit JSON files inside `docs/collections/`. Never hand-edit `pkg/curation/zz_generated_provider_map.go`.

```json
{
  "version": "v3.1.0",
  "description": "Cleveland Museum of Art Curated Collections",
  "collections": [
    {
      "key": "highlights",
      "type": "curated",
      "name": "Director's Cut",
      "ids": ["135384", "94979", "123859"]
    }
  ]
}
```

- Always use an ordered `"collections": [...]` JSON array (never a JSON object map, which randomizes Go iteration order).
- Access your collection at runtime via `curation.GetManager().GetCollection(p.ID())`, which transparently resolves **Remote GitHub OTA** → **Local `cache/curation/`** → **Embedded `zz_generated_provider_map.go`**.
- For Linked Open Data institutions without public search APIs (such as the J. Paul Getty Museum), use `"type": "curated"` UUID arrays exclusively and return `nil, nil` for non-curated query types.

---

## 6. Pagination, Pacing & Rate Limiting

- **Deterministic Slicing (Zero Shuffling):** Slice curated `entry.IDs` deterministically by `(page - 1) * pageSize` (returning `nil, nil` when `start >= len(entry.IDs)` so `fetch_logic.go` wraps back to Page 1). Never shuffle returned slices or cache unbounded ID maps in memory.
- **Pacing & Cooldowns:** Implement `provider.PacedProvider` (and bounded `errgroup.SetLimit(3..5)` inside batch metadata lookups) to stay polite to institutional servers. When upstream endpoints return `429` or consecutive `5xx`/timeouts, wrap multi-item batch failures in `*provider.UpstreamBatchError` so the engine's centralized `ProviderCooldownTracker` enters cooldown automatically.

---

## 7. Localization (`allowIdenticalToEnglish`)

Wrap all institution titles, locations, descriptions, and tour names in `i18n.T("...")`, run `make gen-i18n`, and translate across all 11 production locales (`pkg/i18n/translations/*.json`). When an institution name or city is legitimately identical in Latin-script locales (e.g., `"J. Paul Getty Museum"`, `" Rijksmuseum"`), add it to `allowIdenticalToEnglish` in `cmd/util/gen_i18n/main.go` so `make check-i18n` passes cleanly.

# Creating New Plugins for Spice

Spice is architected around a pure-Go **Hexagonal Plugin Port** (`pkg/ui/plugin.go`). Plugins declare their system tray menus and Preferences tabs entirely through framework-agnostic schemas (`pkg/ui/schema`), while the outer Fyne adapter (`ui/`) renders widgets, windows, and native dialogs.

---

## 1. The `ui.Plugin` Interface (`pkg/ui/plugin.go`)

Every plugin implements `ui.Plugin` with **zero Fyne imports**:

```go
package ui

import (
    "time"

    "github.com/dixieflatline76/Spice/v3/pkg/ui/schema"
    "github.com/dixieflatline76/Spice/v3/pkg/ui/setting"
)

type Plugin interface {
    ID() string                                                   // Stable, non-localized plugin ID (e.g., "wallpaper")
    Name() string                                                 // Localized tab/display name, e.g., i18n.T("Wallpaper")
    Init(PluginManager)                                           // Dependency injection of the host PluginManager port
    Activate()                                                    // Start background actors/workers (must return quickly)
    Deactivate()                                                  // Gracefully stop background workers and drain resources
    CreateTrayMenu() *schema.MenuSchema                           // Declarative system tray / menu bar items
    CreatePrefsSchema(setting.SettingsManager) *schema.TabsSchema // Declarative Preferences tabs & accordions
}
```

### Optional Plugin Capability Interfaces

Plugins may also implement narrow optional interfaces in `pkg/ui/plugin.go`:
- **`ui.PreferencesCloseListener`** (`OnPreferencesClosed()`): Release any live `setting.SettingsManager` reference when the Preferences window closes.
- **`ui.StoreRatingAdvisor`** (`ClaimStoreRatingPrompt`, `CompleteStoreRatingPrompt`): Coordinate milestone-gated, non-intrusive App Store / Microsoft Store rating prompts.

---

## 2. Declarative Schemas & Staged "Apply Changes"

Plugins **never** import `fyne.io/fyne/v2/*` to build settings panels or tray menus. Instead:

1. **`CreateTrayMenu()`** returns a `*schema.MenuSchema` containing `schema.MenuItemSchema` entries (labels, icon names or raw `[]byte` icons, separators, nested `SubMenu` trees, and `Action` closures).
2. **`CreatePrefsSchema(sm)`** returns a `*schema.TabsSchema` composed of sub-tabs (`schema.TabItemSchema`) and panels/accordions (`schema.PanelSchema` / `schema.AccordionSchema`).

### Staged Persistence Lifecycle (Registry Pattern)

`ui/settings_manager.go` manages baseline seeding and dirty tracking automatically:
- When `RenderSchema` renders a `BoolItem`, `TextItem`, `SelectItem`, `SliderItem`, `AppPickerItem`, or `DisplayTargetItem`, it records `InitialValue` as the baseline.
- User edits stay **staged in UI memory** and light up **"Apply Changes"** whenever any widget differs from baseline (or disable **"Apply Changes"** if the user reverts back to baseline).
- Clicking **"Apply Changes"** executes queued `ApplyFunc` callbacks, invokes `OnSettingsSaved` (`sm.RegisterOnSettingsSaved(cfg.Save)`), and triggers any registered refresh callback (`sm.RegisterRefreshFunc(...)`) if a modified item had `NeedsRefresh: true`.

---

## 3. Complete Pure-Go "Hello World" Plugin Example

```go
package hello

import (
    "sync"

    "github.com/dixieflatline76/Spice/v3/pkg/i18n"
    "github.com/dixieflatline76/Spice/v3/pkg/ui"
    "github.com/dixieflatline76/Spice/v3/pkg/ui/schema"
    "github.com/dixieflatline76/Spice/v3/pkg/ui/setting"
)

type HelloPlugin struct {
    mu               sync.RWMutex
    manager          ui.PluginManager
    greetingsEnabled bool
    greetingStyle    int
}

func New() *HelloPlugin {
    return &HelloPlugin{greetingsEnabled: true}
}

func (p *HelloPlugin) ID() string   { return "hello-world" }
func (p *HelloPlugin) Name() string { return i18n.T("Hello World") }

func (p *HelloPlugin) Init(mgr ui.PluginManager) {
    p.manager = mgr
}

func (p *HelloPlugin) Activate() {}

func (p *HelloPlugin) Deactivate() {}

func (p *HelloPlugin) isEnabled() bool {
    p.mu.RLock()
    defer p.mu.RUnlock()
    return p.greetingsEnabled
}

func (p *HelloPlugin) CreateTrayMenu() *schema.MenuSchema {
    if !p.isEnabled() {
        return &schema.MenuSchema{}
    }
    return &schema.MenuSchema{
        Items: []schema.MenuItemSchema{
            {
                Label: i18n.T("Say Hello"),
                Action: func() {
                    if p.manager != nil {
                        p.manager.NotifyUser("Spice", i18n.T("Hello from the tray!"))
                    }
                },
            },
        },
    }
}

func (p *HelloPlugin) CreatePrefsSchema(sm setting.SettingsManager) *schema.TabsSchema {
    p.mu.RLock()
    enabled := p.greetingsEnabled
    style := p.greetingStyle
    p.mu.RUnlock()

    panel := &schema.PanelSchema{
        Sections: []schema.SectionSchema{
            {
                Title: i18n.T("Hello World Settings"),
                Items: []schema.ItemSchema{
                    schema.BoolItem{
                        Name:         "helloEnableGreetings",
                        Label:        i18n.T("Enable Greetings"),
                        InitialValue: enabled,
                        ApplyFunc: func(on bool) {
                            p.mu.Lock()
                            p.greetingsEnabled = on
                            p.mu.Unlock()
                            if p.manager != nil {
                                p.manager.RebuildTrayMenu()
                            }
                        },
                    },
                    schema.SelectItem{
                        Name:         "helloGreetingStyle",
                        Label:        i18n.T("Greeting Style"),
                        Options:      []string{i18n.T("Formal"), i18n.T("Casual")},
                        InitialValue: style,
                        ApplyFunc: func(val interface{}) {
                            if idx, ok := val.(int); ok {
                                p.mu.Lock()
                                p.greetingStyle = idx
                                p.mu.Unlock()
                            }
                        },
                    },
                },
            },
        },
    }

    return &schema.TabsSchema{
        Location: schema.TabLocationLeading,
        Items: []schema.TabItemSchema{
            {
                Title:    i18n.T("General"),
                IconName: "settings",
                Panel:    panel,
            },
        },
    }
}
```

---

## 4. Registering & Best Practices

- **Registration:** Register the plugin instance with the host `PluginManager` during startup in `cmd/spice/` (`ui.NewApp` / plugin bootstrap).
- **Zero Fyne in Inner Ring:** Keep all plugin logic 100% pure Go so unit tests run headlessly in milliseconds without an OpenGL/Metal display server. (If you ever extend the outer Fyne adapter in `ui/` itself, marshal background goroutine UI mutations via `fyne.Do(...)` and never hold domain locks across UI calls.)
- **Non-Blocking Lifecycle:** `Activate()` and `Deactivate()` run on the startup/shutdown path — spawn tracked goroutines for long-running work and wait for clean shutdown in `Deactivate()`.
- **Localization:** Wrap every label, dropdown option, notification, and tray string in static `i18n.T(...)` / `i18n.Tf(...)` literals, run `make gen-i18n`, update all 11 production language JSONs, and verify `make check-i18n`.

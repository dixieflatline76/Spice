<!-- markdownlint-disable MD033 MD041 -->
<p align="center"><img src="images/readme-banner.webp" height="400" alt="Spice logo" /></p>

<h1 align="center">Spice 🌶️ | A highly-concurrent, plugin-driven desktop environment engine for macOS and Windows, written in Go.</h1>

<p align="center">
  <a href="https://apps.apple.com/us/app/spice-wallpaper-manager/id6760980759?mt=12"><img src="https://img.shields.io/badge/Mac_App_Store-Download-0D96F6?style=flat&logo=apple&logoColor=white" alt="Mac App Store"></a>
  <a href="https://apps.microsoft.com/detail/9NPBQ3C91WPF"><img src="https://img.shields.io/badge/Microsoft_Store-Download-0078D4?style=flat&logo=windows&logoColor=white" alt="Microsoft Store"></a>
  <a href="https://spicebox.dev"><img src="https://img.shields.io/badge/Website-spicebox.dev-ff4d00?style=flat" alt="Website"></a>
  <a href="https://github.com/dixieflatline76/Spice/actions/workflows/ci.yml"><img src="https://github.com/dixieflatline76/Spice/actions/workflows/ci.yml/badge.svg" alt="Build Status"></a>
  <a href="https://pkg.go.dev/github.com/dixieflatline76/Spice/v3"><img src="https://pkg.go.dev/badge/github.com/dixieflatline76/Spice/v3.svg" alt="Go Reference"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-Source--Available-blue.svg" alt="License"></a>
  <a href="https://github.com/dixieflatline76/Spice/releases/latest"><img src="https://img.shields.io/github/v/release/dixieflatline76/Spice?include_prereleases&color=blue" alt="Latest Release"></a>
  <a href="https://chromewebstore.google.com/detail/ekodikedjmhnganfcfleabcfohdjkoeb"><img src="https://img.shields.io/chrome-web-store/v/ekodikedjmhnganfcfleabcfohdjkoeb?style=flat&color=blue&label=Chrome%20Web%20Store" alt="Chrome Web Store"></a>
  <a href="https://addons.mozilla.org/en-US/firefox/addon/spice-wallpaper-manager/"><img src="https://img.shields.io/amo/v/spice-wallpaper-manager?style=flat&color=orange&label=Firefox%20Add-ons" alt="Firefox Add-ons"></a>
</p>

Spice is a premium wallpaper manager that automatically cycles high-quality wallpapers from 12 sources: Wallhaven, Pexels, curated world museum collections (The Met, Art Institute of Chicago, Cleveland Museum of Art, Rijksmuseum, Statens Museum for Kunst, J. Paul Getty Museum), your personal Google Photos, Wikimedia Commons, local folders, and favorites. Official builds are available on the [**Mac App Store**](https://apps.apple.com/us/app/spice-wallpaper-manager/id6760980759?mt=12) and [**Microsoft Store**](https://apps.microsoft.com/detail/9NPBQ3C91WPF) and run quietly in the background, keeping every display fresh without interrupting your flow.

**Note:** Spice lives in your **Windows system tray** or **macOS menu bar**, giving you instant control over your desktop environment.

> [!IMPORTANT]
> **How Spice Is Distributed Starting in `v3.0` (`v2.8.1` Was the Last Free Full GitHub Download)**
> Keeping Spice fast, signed, notarized, and reliable across Windows and macOS takes ongoing development time and annual developer/certificate costs. Starting with **`v3.0.0`**, **Spice Full Edition** is a **one-time purchase (no subscriptions)** on the official app stores:
> * **Windows:** Standalone `.exe` / WinGet downloads ended at `v2.8.1`. Get **Spice Full Edition** on the [**Microsoft Store**](https://apps.microsoft.com/detail/9NPBQ3C91WPF) *(your existing `v2.8.1` settings and Favorites carry over automatically — just uninstall your old standalone copy afterward so both don't launch at login)*.
> * **macOS:** Direct `.dmg` downloads on GitHub Releases and `brew install --cask spice` now install **Spice Lite** (`Spice Lite.app`) — free forever with core sources and Virtual Framing, while preserving your saved settings intact. For all 6 museum collections simultaneously, **Ask Chilli** (11-language on-device command bar), Google Photos, Pexels, Wallhaven account sync, Per-Display Source Pinning, Focus Mode, and Local & LAN MCP automation, get **Spice Full Edition** on the [**Mac App Store**](https://apps.apple.com/us/app/spice-wallpaper-manager/id6760980759?mt=12).
> * **Staying on `v2.8.1`?** `v2.8.1` remains available in [past GitHub releases](https://github.com/dixieflatline76/Spice/releases/tag/v2.8.1) — simply uncheck **Enable New Version Check** in `App` Preferences to turn off update reminders.

<p align="center">
  <img src="images/screen4-jwst.webp" alt="Spice Screenshot" width="1000">
</p>

## ⚙️ Built for Performance (A Modular Engine)

Spice isn't just a basic script; it's a high-performance, multi-threaded desktop engine written in Go.

*   **Zero UI Lag:** Heavy 4K image processing is completely separated from the user interface, meaning the app stays lightning-fast even under heavy loads.
*   **Decoupled Hexagonal Architecture:** Engine core, REST server, localization engine, and image providers are 100% pure Go standard library with zero GUI dependencies, communicating via declarative UI schemas.
*   **True Multi-Monitor:** Each of your displays is managed independently in the background via autonomous Actor controllers, meaning rotation on one screen will never block or freeze another.
*   **Plugin-Ready:** Built with a modular architecture that allows new museum integrations, custom preference panels, and tray menus to be safely plugged into the core engine.

## ✨ Key Features

### 🌎 Infinite Sources
*   **🔗 Browser Companion:** Use our [**Chrome Extension**](https://chromewebstore.google.com/detail/ekodikedjmhnganfcfleabcfohdjkoeb), [**Firefox Add-on**](https://addons.mozilla.org/en-US/firefox/addon/spice-wallpaper-manager/), or **Safari Web Extension** (bundled inside `Spice.app` on macOS and included in the Lite DMG) to add Wallhaven, Pexels, and Wikimedia Commons searches or collections in one click.
*   **🏛️ The Museum Experience:** Turn your desk into a gallery with 4K+ Open Access masterpieces from **The Met**, **Art Institute of Chicago**, **Cleveland Museum of Art**, the **Rijksmuseum** (Amsterdam), **Statens Museum for Kunst** (Denmark), and the **J. Paul Getty Museum**.
    *   **Offline Salon Galleries:** Browse curated collections directly in your browser with our stunning, locally-generated masonry preview galleries—available offline with a single click from the preferences panel.
*   **📸 Curated Sources:** Native support for **Wallhaven**, **Pexels**, and **Wikimedia Commons**.
*   **☁️ Personal Collections:** Seamlessly cycle your own memories with **Google Photos** integration.
*   **📁 Local Folders:** Point Spice to any directory on your computer to use your existing wallpaper library.
*   **❤️ Local Favorites:** Build your own curated collection that works offline.

### 🧠 Smart Technology
*   **📏 Smart Fit 2.0:** A custom heuristic pipeline utilizing `pigo` cascade detection and luminance entropy calculations to override strict aspect-ratio gates.
    *   **Quality Mode (Strict):** Ensures perfect composition by rejecting images that don't fit your screen, unless a clear face is detected.
    *   **Flexibility Mode:** Accepts high-res images with a "Safe Fallback" for ultrawide monitors.
*   **🧑‍🤝‍🧑 Face Boost:** Uses confidence-weighted scaling to ensure subjects are perfectly framed without zooming in on phantom shadows or knees.
*   **⚡ Ultra-Responsive:** Engineered for zero-lag performance, ensuring the UI stays snappy even while handling high-resolution 4K content.
*   **⚖️ Balanced Source Mix:** Choose **Balance by Source** *(default)*, **Balance by Collection**, or **Combined Pool** so massive local folders or community feeds never drown out curated museum artworks or personal Favorites—applied instantly without re-downloading.
*   **🖥️ Independent Multi-Monitor Suite & Per-Display Sources:** Detects every connected display with its hardware name (e.g., `Display 1 (U34G2G1)` or `Display 2 (Studio Display)`), assigns each display an autonomous controller, and lets you pin specific collections, folders, or moods to individual monitors (*Full Edition*).
*   **🎮 Activity Gate & Battery Saver:** Automatically pauses wallpaper rotation and background downloads whenever you are playing fullscreen or borderless-windowed games, presenting, driving sustained 3D GPU load, running allowlisted apps, or on low battery—without ever overwriting your manual per-display pause state.
*   **🎯 Focus Mode:** Swap every connected display in an instant to a clean, understated slate-gray backdrop and pause wallpaper changes for calls, presentations, or focused work, then restore your exact prior wallpapers when done (*Full Edition*).
*   **📐 Orientation Intelligence:** Spice understands the difference between landscape and portrait monitors. It picks images that match your screen's orientation before applying **SmartCrop**, so your vertical monitors get true portrait compositions.
*   **🖼️ Virtual Museum Frame (5 Gallery Styles):** Display the entire uncropped artwork on a lit gallery wall using five tailored frame styles (Dark Sculpted Cabinet Wood, Gilded Museum Frame with Woven Linen Trim, Walnut & Gold Shadow-Box, Modern Floating Frame, and Archival Paper Mat / Woven Silk Mount) with 3-mode **Balanced / Aggressive / Disabled** framing.
*   **🎯 Tune Image:** Open the Tune Image popup to hint which region to keep when cropping using a 9-direction anchor grid, or manually override Virtual Framing, frame size, paper matting, and wall color per image.
*   **🌶️ Ask Chilli (On-Device Command Bar, 11 Languages):** Click **Ask Chilli...** in the tray menu—or press **`Space`** (`[🌶 Space]`) inside the Quick Bar—to summon a borderless floating glass bar powered by an embedded on-device Hassil FST + semantic model across all 11 languages (`en`, `de`, `es`, `fr`, `it`, `pt`, `ja`, `ru`, `uk`, `zh`, `zh-Hant`, with automatic Concept-to-English catalog mapping and bilingual English fallback) with zero cloud AI calls. Find wallpapers (*"Monet water lilies on my ultrawide"*, *"cyberpunk without people"*, *"ディスプレイ1にモネの睡蓮を表示"*), ask about what's on screen (*"who painted this?"*, *"what can you do?"*), or control displays (*"pause right monitor"*; **`Tab`** switches target display, **`Shift+Enter`** saves to rotation, click outside or **`Esc`** to dismiss) (*Full Edition*).
*   **🔌 Opt-In MCP Server (Local & LAN):** Dedicated stateless Streamable-HTTP Model Context Protocol endpoint (default port `49453`, disabled by default; configurable in **Preferences → App → AI & MCP** for This Machine `127.0.0.1` or Local Network `0.0.0.0`) so AI clients (OpenWebUI, AnythingLLM, `llama.cpp`, Claude Desktop, Cursor, Antigravity, LM Studio) can inspect displays, preview wallpapers visually with vision-capable models, control rotation, show one-off wallpapers or open-access museum artworks instantly without cluttering saved collections (`show_wallpaper_now`), and curate recurring topics—including multi-museum `(AI Added)` Local Folders and negative exclusions—in plain language without naming providers (e.g., *"Put a Renoir painting on Display 1 right now"*, *"Add Renoir paintings to my rotation"*, or *"I want to see only waterfalls, no people"*) (*Full Edition*).
*   **🍃 Organic Staggering:** Handled via decentralized monitor Actor loops to prevent sudden CPU spikes across all displays.

### 🎮 Control & Experience
*   **⌨️ Floating Quick Bar Shortcuts:** Control all displays or individual monitors instantly from anywhere without cluttering global OS hotkeys.
*   **🌐 Multilingual Support:** Fully localized in 11 languages (English, German, Spanish, French, Italian, Portuguese, Japanese, Russian, Ukrainian, Chinese Simplified, and Chinese Traditional) across both the desktop UI and Ask Chilli on-device natural-language understanding.

#### Floating Quick Bar & 9-Way Crop Grid
Summon a non-activating floating quick bar at the bottom-center of the monitor under your cursor (**`Option + Tab` (`⌥⇥`)** on macOS · **Tap `Left Ctrl + Left Alt`** on Windows) without stealing window focus. On `2+` displays, it opens on **`ALL`** (with per-wallpaper controls dimmed until you press **`Tab`** or **`1`–`9`**); on `1` display, it opens directly on **`#1`**:

| Key Inside Quick Bar | Scope | Action |
| :--- | :--- | :--- |
| **`Tab` / `Shift + Tab`** *(or `1`–`9`, `0` = `ALL`)* | `2+` displays | Cycle target **`ALL → #1 → #2 → … → ALL`** on the spatial mini-map |
| **`←` / `→`** *(or `V` / `B`)* · **`P` / `R` / `Y`** | `ALL` or `#N` | Previous / Next · Pause / Shuffle / Sync Displays |
| **`O` / `H`** | `ALL` or `#N` | Open Preferences / Toggle Focus Mode *(closes bar; **`H`** lights Warm Amber while Focus Mode is active)* |
| **`Q W E` / `A S D` / `Z X C`** *(physical grid)* + **`G`** | `#N` only | **9-way Crop Anchor Grid** (`S` = Center, `G` = Auto; preserves `3×3` geometry on QWERTZ & AZERTY) |
| **`↑` / `↓`** · **`F`** *(or `M`)* · **`I`** | `#N` only | Favorite / Delete & Block · Toggle Frame · Open Info *(closes bar)* |
| **`Space`** | `ALL` or `#N` | *(Full Edition)* Open **Ask Chilli** pre-targeted to the active display *(in Lite, closes Quick Bar)* |
| **`Enter` / `Esc`** *(or re-trigger)* | All | Commit & close immediately *(also closes on outside click, `Alt+Tab`/`⌘Tab`, or idle timeout: configurable 2.0s–5.0s, default 3.5s)* |

> [!TIP]
> **Zero macOS Permissions & Progressive Onboarding:** Spice's Quick Bar runs natively inside the Mac App Store Sandbox with **zero** Accessibility or Input Monitoring prompts (and ignores European right-hand `AltGr` on Windows). By default (**Auto** style), it displays subtle zone helper labels while you learn the keys and automatically graduates to compact glass after 15 uses. You can enable/disable the shortcut, switch the trigger, adjust the auto-close delay (`2.0s`–`5.0s`), pick a **Quick bar style** (*Auto*, *Compact*, or *Always show labels*), or view the built-in offline key reference in **Preferences → App → Shortcuts**.
*   **🏷️ Instant Attribution:** See the artist/photographer name via the tray menu in real-time.
*   **⏯️ Per-Display Pause:** Pause rotation on a specific monitor while keeping others moving, or stop all rotation via the "Never" frequency setting.
*   **⛔ Blocklist:** Trash a wallpaper once, and it's gone forever.

## 📚 Documentation

* **User Guide:** For a comprehensive look at all settings and features, see our [**Detailed User Guide**](docs/user_guide.md).
* **Architecture:** Curious how Spice works under the hood? Read our [**Architecture Documentation**](docs/architecture.md) for a deep dive into the data flow and actor-based multi-monitor management.
* **Developer Context:** For concurrency rules, lock hierarchy, and implementation constraints, see the [**Internal Developer Guide**](docs/internal_developer_context.md).
* **New Providers:** Want to add your own wallpaper source? Check out our [**Provider Creation Guide**](docs/creating_new_providers.md) to learn how to implement the `ImageProvider` interface in minutes.
* **New Plugins:** Want to extend Spice with completely new features? Read our [**Plugin Development Guide**](docs/creating_new_plugins.md).

## 📦 Installation

### For macOS
* **Spice Full Edition (Recommended):** Install the official signed & sandboxed build (`Spice.app`) from the [**Mac App Store**](https://apps.apple.com/us/app/spice-wallpaper-manager/id6760980759?mt=12) — one-time purchase (no subscriptions) with automatic updates, all 6 simultaneous museum collections, **Ask Chilli** (11-language on-device command bar), Google Photos, Pexels, Wallhaven account sync, Per-Display Source Pinning, Focus Mode, bundled Safari Web Extension, and Local & LAN MCP support.
* **Spice Lite (Free):** Download `Spice-Lite-<version>-macos-arm64.dmg` (`Spice Lite.app`) from [GitHub Releases](https://github.com/dixieflatline76/Spice/releases/latest) or install via Homebrew:
  ```bash
  brew install --cask spice
  ```

### For Windows
* **Spice Full Edition:** Install the official signed build directly from the [**Microsoft Store**](https://apps.microsoft.com/detail/9NPBQ3C91WPF) — one-time purchase (no subscriptions) with automatic updates, Ask Chilli on-device command bar, Local & LAN MCP support, and pre-configured cloud OAuth credentials. *(Standalone Windows `.exe` and WinGet releases ended at `v2.8.1`.)*

### Edition Comparison (Full Edition vs. Spice Lite)

| Capability | Spice Full Edition *(Mac App Store & Microsoft Store)* | Spice Lite *(Free macOS DMG / Homebrew)* |
| :--- | :--- | :--- |
| **Pricing** | One-time purchase (no subscriptions) | Free forever |
| **Open-Access Museums (6 Museums, 38 Collections)** | Unlimited active collections simultaneously | Up to **1** active museum collection at a time |
| **Local Folders** | Unlimited active folders + `(AI Added)` museum packs | Up to **1** active local folder |
| **Wallhaven** | Unlimited searches + API key & **Favorites Sync** | Up to **1** active public search |
| **Wikimedia Commons & Local Favorites** | Included (Unlimited) | Included (Unlimited) |
| **Smart Fit 2.0 & Virtual Museum Framing (5 Styles)** | Included | Included |
| **Floating Quick Bar & 9-Way Crop Grid** | Included (`Space` launches **Ask Chilli**) | Included (`Space` closes Quick Bar) |
| **Ask Chilli (11-Language Command Bar)** | Included (Zero cloud AI, 0 MB idle RAM) | — |
| **Pexels & Google Photos** | Included | — |
| **Per-Display Source Pinning & Focus Mode** | Included | — |
| **Local & LAN MCP Server (11 AI Tools)** | Included (Opt-in, port `49453`) | — |
| **Safari Web Extension (macOS)** | Embedded directly inside `Spice.app` | Bundled `.app` in Lite DMG |

### 🌐 Browser Companion Extension

*   **Chrome / Brave / Edge:** [**Install from Chrome Web Store**](https://chromewebstore.google.com/detail/ekodikedjmhnganfcfleabcfohdjkoeb)
*   **Firefox:** [**Install from Firefox Add-ons**](https://addons.mozilla.org/en-US/firefox/addon/spice-wallpaper-manager/)
*   **Safari (macOS):**
    *   **Mac App Store (Spice Full Edition):** Bundled directly inside **Spice.app** — launch Spice once, then enable **Spice Wallpaper Manager** in **Safari → Settings → Extensions**. *(Upgrading from v3.0? Delete any old standalone `Spice Wallpaper Manager Extension.app` from `/Applications` so Safari does not list duplicate entries.)*
    *   **GitHub Releases (Spice Lite DMG):** Included inside `Spice-Lite-<version>-macos-arm64.dmg` on [GitHub Releases](https://github.com/dixieflatline76/Spice/releases/latest) as **`Spice Wallpaper Manager Extension.app`**. Drag it into `/Applications`, open it once, and enable it in **Safari → Settings → Extensions**.

## 🚀 Usage

For a comprehensive walkthrough of all features, keyboard shortcuts, and configuration options, please refer to the [**Detailed User Guide**](docs/user_guide.md).

### 🔑 Developer Setup & Secrets

Note: The compiled App Store releases include production OAuth credentials. If you are building from source, you must provide your own API keys (e.g., Google GCP, Pexels, Wikimedia) via a `.spice_secrets` file. See the included `load_secrets` scripts for details.

### Tips

* **Wallhaven Favorites:** To use your private collection, use the URL format with your User ID: `https://wallhaven.cc/user/<username>/favorites/<id>`, rather than the generic favorites link.
* **Disable Local Favorites:** To turn off the **Favorites** provider, uncheck the **Active** box next to **Personal Collection** in **Spice Preferences → Wallpaper → Personal**, then click **Apply Changes**.

## 🔮 Roadmap

We have big plans for Spice!

* **Linux & Intel Mac Support:** While we currently focus on Apple Silicon (arm64) and Windows (x64), we plan to expand our official builds to Intel Macs and Linux.
* **More Providers:** Adding support for additional open-access museums and wallpaper sources like **Pixabay**.

## ⚠️ Known Limitations

* **Blocklist Editing:** You can currently reset the whole blocklist, but removing single images is coming soon.

## 💬 Feedback

Found a bug or have an idea? Please open an issue on [GitHub](https://github.com/dixieflatline76/Spice/issues).

---
<p align="center"><a href="https://spicebox.dev/user_guide.html">User Guide</a> | <a href="https://spicebox.dev/support.html">Support</a> | <a href="https://spicebox.dev/privacy.html">Privacy Policy</a> | <a href="https://spicebox.dev/terms.html">Terms of Service</a> | PolyForm Noncommercial 1.0.0 - Copyright (c) 2026 Karl Kwong</p>

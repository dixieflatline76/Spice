# Spice User Guide

**Spice** is a premium wallpaper manager for Windows and macOS that keeps your desktop fresh, dynamic, and beautiful. It runs quietly in the background as a system tray or menu bar application — no windows to manage, just great wallpapers.

---

## Table of Contents
1. [The System Tray](#the-system-tray)
2. [Keyboard Shortcuts](#keyboard-shortcuts)
3. [Ask Chilli Command Bar (Full Edition)](#ask-chilli-command-bar-full-edition)
4. [Spice Full Edition vs. Spice Lite](#spice-full-edition-vs-spice-lite)
5. [Preferences: App Tab](#preferences-app-tab)
6. [Preferences: Wallpaper Tab](#preferences-wallpaper-tab)
   - [General Settings](#general-settings)
   - [Virtual Museum Framing](#virtual-museum-framing)
   - [Activity & Power (Automatic Pausing)](#activity--power-automatic-pausing)
   - [Tune Image & Virtual Museum Frame](#tune-image--virtual-museum-frame)
   - [Online Sources](#online-sources)
   - [Local Sources](#local-sources)
     - [Local Favorites](#local-favorites)
     - [Local Folders](#local-folders)
7. [Multi-Display Setup](#multi-display-setup)
   - [Per-Display Source Pinning (Full Edition)](#per-display-source-pinning-full-edition)
8. [Browser Extensions](#browser-extensions)
9. [Model Context Protocol (MCP) Server](#model-context-protocol-mcp-server)

---

## The System Tray

Spice lives entirely in your system tray (Windows) or menu bar (macOS). Click the Spice icon to open the menu.

### Single Display Menu

When one display is connected, the tray menu shows actions directly:

| Item | Description |
| :--- | :--- |
| **Next Wallpaper** | Immediately advance to the next wallpaper |
| **Prev Wallpaper** | Go back to the previous wallpaper |
| **Pause Play** | Pause automatic rotation (changes to **Resume Play** when paused; hidden when frequency is set to *Never*) |
| **Shuffle** | Reshuffle the upcoming wallpaper rotation order on this display |
| *(separator)* | |
| **Source:** | Shows the active image provider (e.g., *Wallhaven*, *Metropolitan Museum of Art*) — click to open **Preferences → Wallpaper** directly on that provider |
| **By:** / **In:** | Shows artist or institution attribution (**By:** for museums, community sources, and AI-curated museum artworks) or folder/album location (**In:** for personal Local Folders and Google Photos) — click to open the original source on the web or reveal the local file |
| **Add to Favorites** | Save a permanent local copy of the current wallpaper (changes to **Remove from Favorites** when already favorited; visible when Favorites is active) |
| **Tune Image** | Open the Tune Image popup to manually toggle the Virtual Museum Frame or fine-tune crop anchors *(visible when Smart Fit is active)* |
| **Delete And Block** | Delete the image from cache and add it to the permanent blocklist so it never appears again |
| *(separator)* | |
| **Ask Chilli...** | *(Full Edition)* Summon the borderless floating Ask Chilli command bar in any of Spice's 11 languages to find wallpapers, inspect active artwork, or control screens |
| **Enter Focus Mode** | *(Full Edition)* Instantly swap every connected display (including hot-plugged projectors) to a calm, distraction-free neutral slate backdrop and collapse wallpaper controls to **Focus Mode Active** and **Exit Focus Mode** |
| *(separator)* | |
| **Preferences** | Open the settings window |
| **About Spice** | Version info and credits |
| **Quit** | Exit Spice completely |

### Multiple Displays

When two or more displays are connected, Spice adapts its tray menu to your operating system and labels every monitor with its hardware/localized name (e.g., **Display 1 (U34G2G1)** or **Display 2 (Studio Display)**):

* **macOS (Separate Spaces enabled — default):** Each display has its own menu bar. Clicking the Spice icon on any display opens a **flat, context-aware menu** scoped directly to that display, headed by its **Display *N* (*Name*)** label — plus an **All Displays** submenu for synchronized multi-screen playback.
* **Windows (and macOS with Separate Spaces disabled):** A single tray icon lives on the primary display. **Display 1 (Primary)** controls appear at the top level of the menu under a **Display 1 (*Name*)** header, while **Display 2, Display 3, …** each get their own **submenu** containing the full set of per-display controls (*Next*, *Prev*, *Pause Play*, *Shuffle*, *Source*, *By:/In:*, *Add to Favorites*, *Tune Image*, and *Delete And Block*).
* **All Displays Submenu (`2+` Displays):** On all multi-monitor setups, an **All Displays** submenu provides global **Next Wallpaper**, **Prev Wallpaper**, **Pause Play** / **Resume Play**, and **Shuffle** commands across every connected screen at once.
* **Active-Display Window Placement:** Opening **Preferences**, **Tune Image**, or **About Spice** centers the window directly on the display you are actively using (the display under your cursor), rather than always jumping back to the primary monitor.

> **Tip:** When Spice starts with multiple monitors, it staggers wallpaper changes by a random offset so they don't all flash at the same time (configurable in Settings).

---

## Keyboard Shortcuts

Spice gives you fast keyboard control through a lightweight **Floating Quick Bar** that pops up on whichever screen your mouse is on — without stealing focus from your active app or conflicting with other apps' shortcuts, and with **zero macOS Accessibility permissions required**.

> **Upgrading from `v3.0` or earlier?** Starting in `v3.1`, the older direct global shortcuts (`Ctrl+Alt+Arrow`, `⌃⌘Arrow`, etc.) were replaced by the single Floating Quick Bar below so Spice never clashes with other apps or European `AltGr` keys.

### Summoning & Dismissing the Quick Bar
Summon the floating Quick Bar near the bottom-center of whichever monitor your mouse cursor is on (without stealing focus from your active app or game):

* **Windows (default):** Quick tap and release of physical **`Left Ctrl` + `Left Alt`** (`<= 650ms`; ignores right-hand `AltGr`)
* **macOS (default):** **`Option` + `Tab`** (`⌥` + `⇥`; zero background polling / zero idle battery impact)

Once open:
* **Move to another monitor:** Move your cursor to a different display and trigger the shortcut again to relocate the Quick Bar onto that display (only one Quick Bar is ever open at a time).
* **Close immediately:** Press **`Enter`** or **`Esc`** *(in Spice Lite, **`Space`** also closes the Quick Bar; in Full Edition, **`Space`** opens **Ask Chilli**)*, re-trigger on the same display, click anywhere outside the bar, switch apps (`Alt+Tab`/`⌘Tab`), or let the bottom Warm Amber countdown bar finish (default `3.5s`, configurable `2.0s`–`5.0s`).

### Reading the 4 Zones of the Quick Bar (Left to Right)

1. **Spatial Monitor Mini-Map (Left):** Shows your physical display arrangement.
   * On **`2+` displays**, the Quick Bar opens targeting **`ALL`** (a Warm Amber halo wraps all screens in the mini-map and the top-right badge shows a solid Warm Amber **`ALL`** chip). All-display actions (`←`, `→`, `P`, `R`, `Y`, `H`, `O`) work immediately, while per-wallpaper controls (`3×3` Crop Grid, `G`, `↑`, `↓`, `F`, `I`) are dimmed and safely ignored until you pick a single display.
   * Press **`Tab`** / **`Shift + Tab`** (or number keys **`1`–`9`**, **`0`** for **`ALL`**) to cycle **`ALL → #1 → #2 → … → ALL`**. When a single display is targeted (the default on `1`-display setups), the mini-map highlights only that screen, the top-right chip switches to an outlined **`#1`** / **`#2`**, and all per-wallpaper controls light up with that display's live state.
2. **9-Way Crop Anchor Grid + `G` Auto (Center-Left):** Physical **`Q W E` / `A S D` / `Z X C`** keys plus **`G`** (Auto smart crop). Active only when targeting a single display (`#N`); the current crop anchor is highlighted in Warm Amber.
3. **Directional Arrow Cluster (`← ↑ ↓ →`) (Center-Right):**
   * **`←` / `→`** *(or left-hand **`V` / `B`**)* — Previous / Next wallpaper on **`ALL`** or `#N`. As you flip through wallpapers while the Quick Bar stays open, the Heart, Frame, and Crop Grid badges automatically sync to the newly displayed image.
   * **`↑` / `↓`** — Favorite / Delete & Block on the targeted display (`#N` only; dimmed on **`ALL`**).
4. **Status Badges & Core Action Chips (Right):**
   * **Top row:** Live vector indicators for **Virtual Frame** (Warm Amber), **Favorite** (Chili Red heart), and **Pause** (Warm Amber), followed by the **`[🌶 Space]`** *(Ask Chilli, Full Edition)* bridge pill and the **`ALL` / `#N`** target chip. *(On `ALL` with mixed pause states, the Pause icon stays unlit until all displays are paused — pressing **`P`** once pauses all displays, and pressing **`P`** again resumes them.)*
   * **Progressive Zone Helper Labels:** By default (**Auto** style), the Quick Bar shows subtle zone headers (*SCREENS*, *CROP*, *CYCLE / RATE*, *MODES*) and an `ALL`-mode hint (*"Press Tab or 1–2 for crop & frame"*) while you learn the keys, then automatically graduates to compact glass after 15 completed actions.
   * **Bottom row:** **`TAB`** (cycle target), **`F`** (toggle Virtual Museum Frame, `#N` only), **`P`** (pause/resume rotation), **`R`** (reshuffle upcoming wallpaper order without replacing the image currently on screen), **`I`** (open image source webpage, `#N` only), and **`H`** (toggle Focus Mode — lights up **Warm Amber** while Focus Mode is active and dims wallpaper controls until you press **`H`** again to exit).

### Quick Bar Key Reference

Once the Quick Bar is open, tap plain single keys:

| Key | Scope | Action |
| :--- | :--- | :--- |
| **`Tab`** / **`Shift + Tab`** | `2+` displays | Cycle target **`ALL → #1 → #2 → … → ALL`** (mini-map highlights active target) |
| **`1`–`9`** / **`0`** | Any | Jump to Display **`1`–`9`** (`0` = **`ALL`** on `2+` displays, `#1` on 1 display) |
| **`←` / `→`** *(or `V` / `B`)* | `ALL` or `#N` | Previous / Next wallpaper *(live-syncs HUD badges as the new wallpaper loads)* |
| **`P` / `R` / `Y`** | `ALL` or `#N` | Pause or resume rotation / Reshuffle upcoming queue / Sync displays |
| **`O` / `H`** | `ALL` or `#N` | Open Preferences / Toggle Focus Mode *(closes bar; **`H`** lights Warm Amber while Focus Mode is active)* |
| **`Q W E` / `A S D` / `Z X C`** *(physical grid)* | `#N` only | **9-way Crop Anchor Grid** (`S` = Center; preserves `3×3` shape on QWERTZ & AZERTY) |
| **`G`** | `#N` only | **Auto** Crop Anchor (Smart Fit / Face Crop) |
| **`↑` / `↓`** | `#N` only | Favorite or unfavorite / Delete & Block current wallpaper |
| **`F`** or **`M`** | `#N` only | Toggle Virtual Museum Frame |
| **`I`** | `#N` only | Open Info Page for targeted display *(closes bar)* |
| **`Space`** | `ALL` or `#N` | *(Full Edition)* Open **Ask Chilli** pre-targeted to the active Quick Bar selection *(in Spice Lite, closes Quick Bar)* |
| **`Enter` / `Esc`** *(or re-trigger)* | Any | Close Quick Bar immediately *(all actions apply live as you press them)* |

> **Processing Lockout:** While Spice re-renders a Virtual Museum Frame toggle (**`F`**/**`M`**) or Crop Anchor adjustment on a high-resolution image (including when triggered from the **Tune Image** popup), the Quick Bar stays pinned in a dimmed **"Processing, please wait..."** state with a full Warm Amber bar and ignores extra inputs until rendering completes.

### Customizing Shortcuts
Open **Preferences → App → Shortcuts** to:
- Enable or disable the floating **Quick bar shortcut**.
- Choose an alternate **Quick bar trigger** preset (`Tap Left Ctrl + Left Alt`, `Ctrl + Alt + \`, or `Ctrl + Alt + Space` on Windows; `Option + Tab`, `⌃⌥Space`, or `⌃⌘\` on macOS — useful inside VMs or if you run a third-party `Option+Tab` window switcher).
- Adjust the **Quick bar auto-close delay** (`2.0s`–`5.0s` in `0.5s` increments, default `3.5s`).
- Choose a **Quick bar style** (**Auto (Hide labels after 15 uses)** *(default)*, **Compact**, or **Always show labels**).
- View the built-in **Quick Bar Key Reference** table directly inside Preferences (works offline without opening a browser).

---

## Ask Chilli Command Bar (Full Edition)

**Ask Chilli** is Spice's built-in, borderless natural-language command bar for searching wallpapers, asking curatorial questions about what is currently on screen, and controlling displays — parsing your intent **directly on your device** with zero cloud LLM calls and zero AI account setup.

### Summoning & Keyboard Flow

* **From the Quick Bar:** Summon the Quick Bar and press **`Space`** (`[🌶 Space]`). Ask Chilli opens immediately on the same display and inherits your active target (**`ALL`** or **`#1`–`#N`**).
* **From the System Tray / Menu Bar:** Click **Ask Chilli...** in the Spice menu.

As you type, Chilli evaluates your intent in milliseconds and shows live preview pills (action, parsed query, style/exclusions, and target screen) right below the input field so you know what will happen before pressing **`Enter`**:

| Key Inside Ask Chilli | Behavior |
| :--- | :--- |
| **`Tab`** / **`Shift + Tab`** | Cycle the target display chip (**`ALL → #1 → #2 → … → ALL`**) on multi-monitor setups without editing your text |
| **`Enter`** | **Show Now / Execute** — runs screen controls, opens the Answer Drawer for questions, or fetches and displays a one-shot matching wallpaper without modifying your saved collections |
| **`Shift + Enter`** | **Add to Rotation** — saves a search topic into your ongoing rotation (or curates an offline **`<Topic> (AI Added)`** museum pack under Local Folders for classic art) |
| **`Esc`** *(or click outside)* | Dismiss Ask Chilli cleanly |

### What You Can Ask Chilli

| Category | Example Prompts |
| :--- | :--- |
| **One-Shot & Saved Searches** | *"Monet water lilies on my ultrawide"*, *"cyberpunk 2077 without people on display 1"*, *"misty pine forest photo"*, *"add Renoir paintings to my rotation"* |
| **Contextual Follow-Ups** | *"more by this artist"*, *"more like this"*, *"another painting from this museum"* *(uses the active display's on-screen artwork provenance)* |
| **Artwork Q&A & Status** | *"who painted this?"*, *"tell me about the image on display 2"*, *"what active sources do I have?"*, *"what can you do?"* *(unfolds an interactive glass Answer Drawer below the bar)* |
| **Playback, Framing & Crop** | *"next wallpaper"*, *"pause vertical monitor"*, *"frame display 1"*, *"remove frame"*, *"crop top"*, *"favorite this"*, *"block this wallpaper"*, *"enter focus mode"* |

### 11-Language On-Device Engine & Privacy

* **Full 11-Language Parity + Bilingual English Fallback:** Ask Chilli understands all **11** Spice languages (`English`, `Deutsch`, `Español`, `Français`, `Italiano`, `日本語`, `Português`, `Русский`, `Українська`, `简体中文`, `繁體中文`), automatically maps localized art/subject concepts to English catalog search terms where upstream museum APIs expect English, and accepts English prompts even when your UI is set to another language.
* **Zero Cloud AI & `0 MB` Idle RAM:** Stage 1 uses a compiled Hassil finite-state transducer (`< 5 ms`, `0 MB` extra memory) for instant keystroke preview. Stage 2 uses an embedded `~18 MB` INT8 `bge-micro-v2` 3-layer semantic bi-encoder loaded lazily in pure Go only when an ambiguous phrase needs disambiguation. Nothing you type is ever sent to a cloud AI service (network requests occur only when your command fetches matching wallpapers from one of Spice's supported catalogs). *(Spice Lite omits the embedded model to keep the free download lightweight; pressing **`Space`** in Lite closes the Quick Bar.)*

---

## Spice Full Edition vs. Spice Lite

**Spice Full Edition** is a one-time purchase (no subscriptions) on the [**Mac App Store**](https://apps.apple.com/us/app/spice-wallpaper-manager/id6760980759?mt=12) and [**Microsoft Store**](https://apps.microsoft.com/detail/9NPBQ3C91WPF). **Spice Lite** is a free macOS build distributed via [GitHub Releases](https://github.com/dixieflatline76/Spice/releases/latest) and Homebrew (`brew install --cask spice`). Upgrading or switching between editions preserves all of your existing settings and Favorites intact.

| Feature / Source | Spice Full Edition *(Mac App Store & Microsoft Store)* | Spice Lite *(Free macOS DMG / Homebrew)* |
| :--- | :--- | :--- |
| **Open-Access Museums (6 Museums, 38 Collections)** | Unlimited active collections simultaneously | Up to **1** active museum collection at a time |
| **Local Folders** | Unlimited active folders + `(AI Added)` museum packs | Up to **1** active local folder |
| **Wallhaven** | Unlimited searches + API key & **Favorites Sync** | Up to **1** active public search |
| **Wikimedia Commons & Local Favorites** | Included (Unlimited) | Included (Unlimited) |
| **Smart Fit 2.0, Tune Image & Virtual Museum Framing (5 Styles)** | Included | Included |
| **Activity Gate, Battery Saver & Balanced Source Mix** | Included | Included |
| **Floating Quick Bar & 9-Way Crop Grid** | Included (`Space` opens **Ask Chilli**) | Included (`Space` closes Quick Bar) |
| **Ask Chilli (11-Language Command Bar)** | Included | — |
| **Pexels & Google Photos** | Included | — |
| **Per-Display Source Pinning** | Included | — |
| **Focus Mode** | Included | — |
| **Local & LAN MCP Server (11 AI Tools)** | Included (Opt-in, port `49453`) | — |
| **Safari Web Extension (macOS)** | Embedded directly inside `Spice.app` | Bundled `Spice Wallpaper Manager Extension.app` in DMG |

---

## Preferences: App Tab

Open via **Tray → Preferences** or summon the Quick Bar and press **`O`**.

The **App** tab controls application-wide behaviour, independent of any wallpaper source. It uses a side navigation bar with three sections: **General** (*Appearance & Language*, *Startup & System*), **Shortcuts** (*Keyboard Shortcuts & Quick Bar*), and **AI & MCP** *(Full Edition)*.

> **Managing Startup (Windows & macOS):**
> * **Windows**: Click **Manage in Windows Settings** to open Windows Startup Apps (`ms-settings:startupapps`) and toggle Spice on or off.
> * **macOS**: Click **Manage in macOS Settings** to open System Settings Login Items (`LoginItems-Settings.extension`) to add or remove Spice.

| Setting | Section | Description |
| :--- | :--- | :--- |
| **Theme** | General | Choose between *System* (follows OS dark/light mode), *Dark*, or *Light*. Changes apply immediately. |
| **Language** | General | Select between 11 supported languages (English, German, Spanish, French, Italian, Portuguese, Japanese, Russian, Ukrainian, Chinese Simplified, or Chinese Traditional). Choosing **System Default** follows your OS language. |
| **Start with Windows / Start at Login** | General | Quick button opening your operating system's native startup settings. |
| **Enable System Notifications** | General | Toggle desktop toast notifications (e.g., "Paused Play", "Next Wallpaper"). Useful to turn off if they become distracting. |
| **Enable New Version Check** | General | *(Standalone / Spice Lite builds only)* Checks GitHub Releases once on startup and once per day, showing a tray indicator when a newer version is available. Omitted on Mac App Store and Microsoft Store builds where store updates are automatic. |
| **Enable Debug Logging** | General | Write verbose debug entries to the log file for troubleshooting. |
| **Enable quick bar shortcut** | Shortcuts | Enable or disable the floating quick bar shortcut on the monitor under your pointer for all-display actions, per-display targeting, and the 9-way crop grid. |
| **Quick bar trigger** | Shortcuts | Choose how to summon the floating quick bar (`Tap Left Ctrl + Left Alt` on Windows, `Option + Tab (⌥⇥)` on macOS, or an alternate chord preset). |
| **Quick bar auto-close delay (sec)** | Shortcuts | Slider (`2.0s`–`5.0s` in `0.5s` steps, default `3.5s`) controlling how long the floating quick bar stays open when idle. |
| **Quick bar style** | Shortcuts | Choose **Auto (Hide labels after 15 uses)** *(default — shows zone helper headers during onboarding, then graduates to compact glass)*, **Compact**, or **Always show labels**. |
| **MCP server access** *(Full Edition)* | AI & MCP | Choose whether the built-in MCP server is **Disabled** *(default)*, reachable on **This Machine Only (127.0.0.1)**, or reachable across your **Local Network (0.0.0.0)** for home servers running OpenWebUI, AnythingLLM, or `llama.cpp`. |
| **MCP port** *(Full Edition)* | AI & MCP | Dedicated TCP port for the MCP server (`1024–65535`, default **`49453`**; port `49452` is reserved for Spice's local browser extension bridge). Shown when MCP access is enabled, along with one-click **Copy Local URL** / **Copy Network URL** buttons. |

---

## Preferences: Wallpaper Tab

The **Wallpaper** plugin tab appears immediately after the App tab. It contains four sub-sections accessed via a side navigation bar: **General**, **Museums**, **Community**, and **Personal**.

### General Settings

The **General** sub-tab organizes core rotation, cropping, framing, power, and maintenance options into six expandable accordions (**Wallpaper Cycle & Cache**, **Smart Fit & Face Detection**, **Virtual Museum Framing**, **Toggles**, **Activity & Power**, and **Actions**):

| Setting | Accordion | Description |
| :--- | :--- | :--- |
| **Wallpaper Change Frequency (Minutes)** | Wallpaper Cycle & Cache | Freeform minutes input determining how often Spice automatically rotates (`15` = 15 minutes, `1440` = daily, `0` = never), paired with one-click preset buttons (**Never**, **1 Hour**, **3 Hours**, **6 Hours**, **12 Hours**, **Daily**). |
| **Cache Size** | Wallpaper Cycle & Cache | How many images to keep on disk. A larger cache means faster display and fewer network requests at startup. Set to *None* to disable caching. |
| **Source Mix** | Wallpaper Cycle & Cache | Control how screen time and cache slots are shared across your active sources (applied instantly without re-downloading):<br>• **Balance by Source** *(default)*: Every active source (each museum, Wallhaven, Local Folders) gets equal screen time, no matter how many topics you add to it.<br>• **Balance by Collection**: Every individual folder, search topic, or museum collection gets equal screen time, no matter how many images are inside.<br>• **Combined Pool**: Shuffles all available wallpapers together as one pile, so larger folders and feeds appear more often. |
| **Smart Fit Mode** | Smart Fit & Face Detection | Choose **Disabled** (raw image), **Quality** (strict composition & aspect-ratio checks), or **Flexibility** (allows aggressive cropping for variety) — see the matrix below. |
| **Enable Face Crop** | Smart Fit & Face Detection | When Smart Fit is active, aggressively centers crops on the largest detected face (mutually exclusive with Face Boost; disabled when Smart Fit Mode is *Disabled*). |
| **Enable Face Boost** | Smart Fit & Face Detection | When Smart Fit is active, hints toward detected faces while balancing overall scene composition (disabled when Smart Fit Mode is *Disabled*). |
| **Stagger monitor changes** | Toggles | Adds a small random delay between wallpaper changes on each display during automatic rotation, preventing a simultaneous flash across all screens. |
| **Museum Collection OTA** | Toggles | Over-the-Air updates for museum collections. Occasionally synchronizes curation files from the cloud to receive newly curated collections without updating the app. |
| **Change wallpaper on start** | Toggles | Immediately advances wallpapers when Spice launches. Disable to keep your last-seen wallpaper until the next scheduled timer tick. |
| **Refresh wallpapers nightly** | Toggles | Quietly downloads fresh images from active sources once per night (cache cleanup and metadata sync always run regardless of this toggle). |
| **Display Configuration → Refresh Displays** | Actions | Manually re-detects all connected monitors if you hot-plugged or unplugged a display while Spice was running. |
| **Clear Wallpaper Cache → Clear Cache** | Actions | Deletes all downloaded source images and fitted derivatives from disk (requires confirmation). |
| **Blocked Images → Reset** | Actions | Clears the permanent blocklist so previously deleted images can appear again on future refreshes (requires confirmation). |

#### Smart Fit Feature Matrix

The following table breaks down how the engine processes images and controls the Tune Image UI depending on your chosen mode:

| Feature / Processing Stage | Quality Mode | Flexibility Mode |
| :--- | :--- | :--- |
| **Core Philosophy** | **Pristine Fit:** "Protect me from bad crops at all costs. Skip images if they don't fit perfectly." | **Maximum Variety:** "I accept aggressive crops and missing details to see more variety." |
| **Aspect Ratio Limits** | **Strict:** Rejects images unless they closely match your monitor's physical aspect ratio. | **Dynamic / Loose:** Accepts wide mismatches (e.g. a square image on an ultrawide monitor). |
| **Orientation Safety** | **Strict:** Immediately rejects portrait images on a landscape monitor (unless rescued by Virtual Museum Framing). | **Loose:** Attempts to crop a portrait image to fit a landscape monitor (resulting in an extreme slice). |
| **Face Detection Crop** | **Conservative:** Shifts the crop slightly to keep a face in view without ruining composition. | **Aggressive:** Heavily crops the image to center the primary face. |
| **Entropy / Saliency Crop** | **Minimal:** Uses edge-detection to avoid cutting off the most interesting 10% of edges. | **Maximum:** Scans the full image for visual energy and crops tightly around the busiest region. |
| **Auto-Salvage (Framing)** | **High Frequency:** Mismatched images fail the strict crop gate and are rescued in a Virtual Museum Frame (per your *Frame Mismatched Images* mode). | **Low Frequency:** Because crop limits are loose, images rarely fail, so auto-framing triggers less often. |
| **Museum Gallery Mode** | Frames all art from museums where **Display as Framed Gallery** is enabled, regardless of aspect ratio. | Frames all art from museums where **Display as Framed Gallery** is enabled, regardless of aspect ratio. |
| **Tune Image: Unframe** | **Contextual Lock:** Cannot remove the frame if cropping the raw image would violate strict Quality limits. | **Always Unlocked:** Can remove the frame on any image and let Smart Fit crop aggressively. |
| **Tune Image: Frame Styling** | **Unlocked:** Can adjust frame size, paper matting, and wall color even when unframing is locked. | **Unlocked:** Can adjust all frame properties. |
| **Tune Image: Manual Anchor** | Adjusts crop within safe boundaries. | Allows wide panning across heavily cropped images. |
| **Processing Speed** | **Fastest:** Instantly skips incompatible images before heavy pixel analysis. | **Slower:** Runs entropy/face scanning on almost every image to find a viable crop. |

### Virtual Museum Framing

Located in **Preferences → Wallpaper → General → Virtual Museum Framing**, Spice's framing engine displays uncropped artworks and mismatched photographs on a lit gallery wall instead of discarding or over-cropping them:

| Setting | Description |
| :--- | :--- |
| **Frame Mismatched Images** | Controls automatic framing rescue:<br>• **Disabled**: Never auto-frame mismatched aspect ratios (incompatible images are skipped).<br>• **Balanced** *(default)*: Rescues same-orientation aspect-ratio mismatches and square artworks in a gallery frame.<br>• **Aggressive**: Frames *all* aspect-ratio mismatches, including portrait artworks on landscape displays and vice versa. |
| **Virtual Wall Color** | Choose **Dynamic Algorithmic** (derives a harmonious, softly lit gallery wall palette from the artwork itself) or **Neutral Gallery** (classic museum neutral backdrop). |
| **Virtual Paper Matting** | Adds an archival beveled white paper mat between the frame molding and the image. |
| **Frame Size (%)** | Slider (**`50%–100%`**) controlling the height of the framed artwork relative to the screen. |

**5 Automatic Gallery Frame Styles:**
When framing an artwork or photograph, Spice automatically selects among five period- and medium-aware procedural gallery styles based on curatorial metadata (oil on canvas, Golden Age panel, modern photography, works on paper, or East Asian silk/scroll works):
1. **Dark Sculpted Cabinet Wood** — Dutch Golden Age & Old Master panels
2. **Gilded Museum Frame with Woven Linen Trim** — 18th–19th century European & Impressionist canvases
3. **Walnut & Gold Shadow-Box** — Classic museum Paintings & decorative arts
4. **Modern Floating Frame** — Contemporary works & fine-art photography
5. **Archival Paper Mat / Woven Silk Mount** — Prints, drawings, watercolors, and Asian works on paper or silk

### Activity & Power (Automatic Pausing)

Located in **Preferences → Wallpaper → General → Activity & Power**, Spice's **Activity Gate** pauses wallpaper rotation and background downloads to save battery, preserve frame rates during games, and prevent distractions during presentations:

| Setting | Description | Default |
| :--- | :--- | :--- |
| **Pause when busy** | Automatically pauses rotation and downloads when a fullscreen application, borderless fullscreen window, game, video, or presentation is active (and on Windows, when the foreground app drives sustained 3D GPU load). | On |
| **Battery saver** | Pauses rotation and background processing when running on battery below the chosen threshold. Automatically resumes once connected to AC or charged 10% above the threshold. | On |
| **Battery threshold** | The charge percentage (`10%`, `15%`, `20%`, or `25%`) that triggers battery saver mode. | `20%` |
| **Pause for specific apps & games** | Click **Add App or Game...** to pick any `.exe` or `.app` via the native file dialog. Added entries appear with individual **Delete** buttons and pause rotation whenever that app is in the foreground (even in windowed mode), resuming once you switch away or close it. *(Staged — click **Apply Changes** to save.)* | *(empty)* |
| **Manual resume grace period (mins)** | Minutes to keep wallpaper rotation active after you manually click **Resume Play** while a fullscreen app or game is active. | `2` |

> **Ownership Guarantee:** If you manually pause a display before or during a game, the Activity Gate will **never** unpause that display when your game ends. It only resumes displays that it paused itself.

---

### Tune Image & Virtual Museum Frame

The **Tune Image** popup (**Tray → Tune Image**) provides per-wallpaper manual overrides over how Spice frames and crops the image currently on screen.

**Virtual Museum Frame (Auto Salvage vs. Manual Override):**
- **Auto Salvage:** Rescues mismatched aspect ratios according to your global **Frame Mismatched Images** setting (or frames every image from museums where **Display as Framed Gallery** is checked).
- **Manual Framing:** Toggle **Enable Frame** on *any* image in the Tune Image popup (or press **`F`** in the Quick Bar). Inside Tune Image, you can override **Frame Size** (**`50%–90%`**), toggle **Paper Matting**, and choose a **Wall Color** (*Dynamic Algorithmic* or *Neutral Gallery*) for that specific wallpaper.

**Manual Crop Anchors:**
If you prefer cropping instead of framing, Tune Image provides a `3×3` crop anchor grid (matching **`Q W E` / `A S D` / `Z X C`** in the Quick Bar) to hint which region to preserve:
- Click a direction to immediately re-crop toward that region.
- Select **Auto** (or **`G`** in the Quick Bar) to return to intelligent face/saliency cropping.

> **Note:** Tune Image requires **Smart Fit Mode** to be set to *Quality* or *Flexibility*. When Smart Fit is *Disabled*, images are passed straight to the OS without cropping or framing.

---

### Online Sources

The **Museums**, **Community**, and **Personal** sub-tabs list each provider as an expandable accordion card showing how many collections are currently active (e.g., `(2 active)`). Click a provider name to expand its settings.

#### Wallhaven

*(Unlimited searches & Account Sync in Full Edition; up to 1 active public search in Spice Lite)*

Wallhaven is a premier destination for high-resolution photography, digital art, and anime wallpapers.

**Authentication *(Full Edition)*:**
Entering your Wallhaven API Key enables private collections, account synchronization, and higher API quotas:
- **Verification:** Paste your key and click **Verify & Connect**. Spice performs an immediate live check, masks the key, and locks it in your OS keychain.
- **Change / Remove:** Click **Clear API Key** to perform an [Account Reset](#account-reset).

**Favorites Synchronization *(Full Edition)*:**
Mirror your Wallhaven favorite collections automatically without pasting individual URLs:
1. Verify your API Key first, then enter your **Wallhaven Username** and click **Verify Username**.
2. Enable **`Keep Favorites (collections) Synced:`** and click **Apply Changes**.
3. Spice automatically imports and keeps your Wallhaven collections updated as **Managed** queries.

**Adding Manual Queries:**
1. Search for any topic on [wallhaven.cc](https://wallhaven.cc) and copy the browser URL (e.g., `https://wallhaven.cc/search?q=nature&categories=110`), or use the Spice Browser Extension.
2. In Spice, click **`Add New Collection`**, paste the URL, and give it a descriptive title.

<a name="account-reset"></a>
**Account Reset:**
Clicking **Clear API Key** clears your stored API Key and Username, disables collection sync, and removes **Managed** collections so no orphaned account entries remain (your manually added collections are preserved).

#### Pexels *(Full Edition)*

Pexels provides curated, high-resolution modern photography.
- **Verification:** Paste your free Pexels API key and click **Verify & Connect** (or use the pre-configured key included in official Mac App Store & Microsoft Store builds where applicable).
- **Adding Collections:** Click **`Add New Collection`** to paste a search or collection URL from [pexels.com](https://www.pexels.com), or add topics directly via **Ask Chilli**, **MCP**, or the **Browser Extension**.

#### Wikimedia Commons

*(Included in both Full Edition and Spice Lite)*

Wikimedia Commons offers millions of freely licensed photographs, astronomical captures, and historical artworks.
- **Search:** Enter `search:nature` or paste a Commons MediaSearch URL, then click **`Add New Collection`**.
- **Categories:** Follow curated categories such as `category:Featured pictures on Wikimedia Commons` or `category:Impressionist paintings`.
- **Specific Files:** Track an individual file via `file:File:Earth_Eastern_Hemisphere.jpg`.

> **Tip:** You can support the Commons community directly via the **Donate to Wikimedia** link in the provider card.

#### Museum Sources (Online)

*(Unlimited simultaneous collections across all 6 museums in Full Edition; up to 1 active museum collection at a time in Spice Lite)*

Spice integrates directly with six world-renowned Open Access (CC0 / Public Domain) institutions, offering **38 curated collections**:
- **Metropolitan Museum of Art** (New York City, USA)
- **Art Institute of Chicago** (Chicago, IL, USA)
- **Cleveland Museum of Art** (Cleveland, OH, USA)
- **Rijksmuseum** (Amsterdam, Netherlands)
- **Statens Museum for Kunst** (Copenhagen, Denmark)
- **J. Paul Getty Museum** (Los Angeles, CA, USA)

**How to Use:**
1. Open **Preferences → Wallpaper → Museums** and expand any museum card.
2. Use the **Map** link to explore the institution's physical location.
3. *(Optional)* Enable **`Display as Framed Gallery`** to display **all** artwork from that museum inside a Virtual Museum Frame on a lit gallery wall — even when an artwork's aspect ratio already matches your screen.
4. **Offline Salon Galleries (`Preview`):** Click the **`Preview`** button next to any curated collection to open a locally generated masonry contact sheet of masterpieces in your browser — available completely offline.
5. Toggle the collections you want (and optionally pin each collection to specific screens in Full Edition), then click **Apply Changes**.

#### Google Photos *(Full Edition)*

Cycle your personal albums and memories through the privacy-preserving **Google Photos Picker API**:
- **Selective Access:** Instead of granting broad read access to your entire photo library, Google's official browser Picker lets you hand-pick the exact photos or album items Spice may use.
- **Original Resolution:** Selected photos are fetched locally at high resolution and fitted/framed entirely on your device.

**How to Use:**
1. Open **Preferences → Wallpaper → Personal → Google Photos**.
2. Click **`Authorize Application`** to complete Google sign-in in your default browser and launch the Google Photos Picker.
3. Select the photos you want to include, return to Spice, ensure your Google Photos collection is active, and click **Apply Changes**.

---

### Local Sources

Manage offline personal archives and local directories under **Preferences → Wallpaper → Personal**.

#### Local Favorites

*(Included in both Full Edition and Spice Lite)*

The **Favorites** provider is a permanent offline archive of wallpapers you have "hearted" from any source:
- **Permanent Local Archive:** Favoriting an image (via **Tray → Add to Favorites**, Quick Bar **`↑`**, Ask Chilli *"favorite this"*, or MCP `favorite_wallpaper`) saves a lossless/raw copy of the original master file and its curatorial provenance locally. Even if an online post is later deleted, your favorite stays intact.
- **Active by Default:** Listed under **Personal → Favorites** as **`Personal Collection`**. Uncheck its **Active** box and click **Apply Changes** if you want to keep saving favorites without mixing them into active rotation.
- **Quick Folder Access & Management:** Click **`Personal Collection`** in the list to open your local Favorites directory directly in File Explorer or Finder. Remove individual wallpapers anytime via **Tray → Remove from Favorites** or Quick Bar **`↑`** while viewing the image.

#### Local Folders

*(Unlimited active folders in Full Edition; up to 1 active folder in Spice Lite)*

1. Open **Preferences → Wallpaper → Personal → Local Folders**.
2. Click **Add Folder** to pick any directory on your computer containing high-resolution `.jpg`, `.jpeg`, `.png`, or `.webp` images.
3. **AI-Curated Museum Packs (`(AI Added)`):** *(Full Edition)* When you save a recurring classic-art or museum artist topic through **Ask Chilli** (`Shift+Enter` or *"add Renoir paintings to my rotation"*) or an **MCP** AI assistant (`add_wallpaper_query`), Spice curates compatible high-resolution artworks across open-access museums (Cleveland Museum of Art, SMK Denmark, Art Institute of Chicago) into a local folder complete with curatorial metadata (`By:` attribution and automatic museum framing), appearing right here as **`<Collection Name> (AI Added)`**. Deleting an `(AI Added)` entry cleans up its managed directory on disk without ever touching your personal photo folders.
4. **Tip:** Click any folder name in the list to open that directory directly in File Explorer or Finder.

---

## Multi-Display Setup

Spice manages every connected monitor through its own independent background controller so rotation or 4K framing on one screen never blocks another.

### Automatic Detection

Spice detects connected displays on launch and tracks hot-plug changes. You can also manually resynchronize displays anytime:
1. Open **Preferences → Wallpaper → General → Actions → Refresh Displays**, or
2. Summon the Quick Bar (**Tap `Left Ctrl + Left Alt`** on Windows / **`Option + Tab`** on macOS) and press **`Y`**.

### Per-Display Control

- **Independent Queues & Cross-Screen Deduplication:** Each display maintains its own shuffle history while ensuring the exact same wallpaper isn't duplicated across two screens simultaneously when alternatives exist.
- **Per-Display Pause, Favorite & Block:** Pausing Display 2 leaves Display 1 rotating normally, and Favoriting/Blocking applies solely to the targeted display.

### Per-Display Source Pinning (Full Edition)

Want panoramic landscapes on your ultrawide monitor, dark minimalist art on your laptop screen, and vertical paintings on a portrait display?

- **In Preferences:** Whenever `2+` displays are connected (or a source was previously pinned to an external monitor), every museum collection, community search, and local folder row displays a compact **Displays** target button (defaulting to **All Displays**; hidden automatically on single-display setups when set to **All Displays**). Click it to assign that collection to one or more specific monitors by hardware name — Spice even remembers disconnected external monitors so your desk setup restores automatically when you dock.
- **Via Ask Chilli or MCP:** Include a display target naturally (*"add cyberpunk wallpapers on display 1"*, or press **`Tab`** in Ask Chilli before hitting **`Shift + Enter`**), or call `manage_wallpaper_query` with `action: "set_displays"`.

### Tray Menu & Window Placement with Multiple Displays

- **Hardware Display Names:** Spice queries each display's hardware/localized name (e.g., *Display 1 (DELL U2723QE)*, *Display 2 (Built-in Retina Display)*) across the tray menu, **Displays** pinning modal, and **Tune Image** popup.
- **macOS Per-Screen Menu Bar + `All Displays`:** When *"Displays have separate Spaces"* is enabled in macOS System Settings, clicking the Spice icon on any monitor controls **that monitor** directly at the top level, paired with an **All Displays** submenu for synchronized actions.
- **Windows Single-Tray Submenus + `All Displays`:** On Windows, **Display 1** (your OS primary display) appears at the top level, **Display 2, 3, …** each appear in their own submenu, and **All Displays** lets you advance, pause/resume, or shuffle every screen together.
- **Active-Display Windows:** **Preferences**, **Tune Image**, **Ask Chilli**, and **About Spice** open centered on the display under your cursor rather than jumping back to Display 1.

### Stagger Setting

With **Stagger monitor changes** enabled (recommended for `2+` displays), Spice introduces a subtle random offset between each display's scheduled rotation so all screens don't flash at the exact same instant.

---

## Browser Extensions

The Spice Browser Extension lets you add high-resolution searches and collections from your browser straight into Spice with one click.

### Key Capabilities
- **LiveSync Discovery:** As you browse supported sites, the extension detects compatible search, category, and collection URLs and **pulses green** in your browser toolbar.
- **One-Click Collection Sync:** Click the toolbar icon to send the discovered collection directly into Spice — no manual URL copying required.
- **Strictly Local Bridge:** Communicates exclusively with your running desktop app over `127.0.0.1:49452`. Your browsing history never leaves your machine.

### Installation
- **Chrome / Edge / Brave:** Install from the [Chrome Web Store](https://chromewebstore.google.com/detail/ekodikedjmhnganfcfleabcfohdjkoeb).
- **Firefox:** Install from [Firefox Add-ons](https://addons.mozilla.org/en-US/firefox/addon/spice-wallpaper-manager/).
- **Safari (macOS):**
  - **Mac App Store (Spice Full Edition):** Bundled directly inside **Spice.app** — launch Spice once, then enable **Spice Wallpaper Manager** in **Safari → Settings → Extensions**. *(If you previously installed the standalone `Spice Wallpaper Manager Extension.app` in `v3.0`, delete it from `/Applications` so Safari does not list duplicate extensions.)*
  - **GitHub Releases (Spice Lite DMG):** Included inside `Spice-Lite-<version>-macos-arm64.dmg` on [GitHub Releases](https://github.com/dixieflatline76/Spice/releases/latest) as **`Spice Wallpaper Manager Extension.app`**. Drag it into `/Applications`, open it once, and enable it in **Safari → Settings → Extensions**.

### Supported Sites
- **Wallhaven:** Search results, tag queries, top lists, and favorite collections.
- **Pexels:** Curated photography collections and search topics *(Full Edition)*.
- **Wikimedia Commons:** Categories, MediaSearch queries, and individual file pages.

> **Pro Tip:** Keep Spice running in your system tray or menu bar so the browser extension can connect to it immediately.

---

## Model Context Protocol (MCP) Server

*(Spice Full Edition)*

Spice includes an opt-in **Model Context Protocol (MCP)** server over **stateless Streamable HTTP** on its own dedicated port (default **`49453`**), letting MCP-compatible clients (OpenWebUI, AnythingLLM, `llama.cpp` WebUI, Claude Desktop, Claude Code, Cursor, Antigravity, LM Studio, VS Code) inspect displays, preview wallpapers visually with vision-capable models, control rotation/framing, and add custom collections in plain language.

### Enabling & Configuring MCP Access

MCP is **Disabled by default** so fresh installs expose no MCP endpoint and trigger no unsolicited OS firewall prompts. To turn it on, open **Preferences → App → AI & MCP**:

1. **MCP server access:**
   - **Disabled** *(default)* — No MCP TCP listener is opened.
   - **This Machine Only (`127.0.0.1`)** — Listens on `http://127.0.0.1:49453/mcp` for local desktop clients (Claude Desktop, Cursor, Antigravity, LM Studio).
   - **Local Network (`0.0.0.0`)** — Listens on `http://<your-lan-ip>:49453/mcp` so AI servers on another machine on your private network (e.g., an Ubuntu GPU box running OpenWebUI, AnythingLLM, or `llama.cpp`) can reach Spice. Only private LAN / Tailscale source IPs are accepted, Spice's internal `/local/` folders remain strictly locked to `127.0.0.1:49452`, and you should approve the OS firewall prompt only on trusted private networks.
2. **MCP port:** Defaults to **`49453`** (leaving it blank uses `49453`), or enter any custom port from `1024`–`65535` (port `49452` is reserved for Spice's local browser extension bridge).
3. Click **Copy Local URL** or **Copy Network URL**, then click **Apply Changes**.

### Client Configuration

Point any Streamable-HTTP MCP client at your copied URL (`http://127.0.0.1:49453/mcp` locally or `http://<your-lan-ip>:49453/mcp` over LAN) while Spice is running. Because `/mcp` uses **stateless Streamable HTTP**, active chat sessions automatically reconnect across long idle breaks or Spice restarts without needing to start a new chat:

```json
{
  "mcpServers": {
    "spice": {
      "type": "http",
      "url": "http://127.0.0.1:49453/mcp"
    }
  }
}
```

### Available MCP Tools (11 Tools)

| Tool | Description |
| :--- | :--- |
| `get_wallpapers` | Inspect all connected displays (or filter to a specific `display: 1..N`), active wallpapers, sources, title, artist, year, curatorial/photo description, subject tags, rotation pause state, and Focus Mode |
| `get_wallpaper_image` | Fetch a compact (`<= 640px`) JPEG pixel preview of a display's on-screen fitted/framed wallpaper (or uncropped original master via `original: true`) when explicitly requesting visual analysis of an untitled photo or crop-anchor framing advice with a vision-enabled LLM |
| `control_rotation` | Control wallpaper playback with `action`: `next`, `previous`, `shuffle`, `pause`, or `resume` on a specific display (`display: 1..N`) or all displays (`0` / omitted) |
| `set_focus_mode` | Enter (`enabled: true`) or exit (`enabled: false`) Focus Mode across all connected displays |
| `favorite_wallpaper` | Add, remove, or toggle the current wallpaper on a display in Local Favorites |
| `block_wallpaper` | Delete the current wallpaper on a display, add it to the permanent block list, and advance |
| `tune_wallpaper` | Toggle the Virtual Museum Frame (`virtual_frame: true/false`) and/or adjust the crop anchor (`auto`, `center`, `top`, `bottom`, `left`, `right`, `top_left`, `top_right`, `bottom_left`, `bottom_right`) |
| `list_wallpaper_queries` | List configured wallpaper queries and collections (optionally filtered by `provider` or `active_only: true`), including query IDs, `available_search_providers`, removable flags, and pinned displays |
| `show_wallpaper_now` | Fetch and immediately display **one** matching wallpaper on a display (`display` / `displays`) or all displays **without** saving a permanent query or altering your ongoing rotation mix — including direct high-resolution museum searches across Cleveland Museum of Art, SMK Denmark, and Art Institute of Chicago (with Wikimedia fallback) for `classic_art`. Ideal for one-off requests like *"Put a Renoir painting on Display 1 right now"* or *"Put a misty pine forest photo on Display 2 right now"*. Supports `style`, `exclude`, automatic display orientation matching, and full `Tune Image` / `Favorite` / `Block` support while displayed; because one-shot wallpapers are temporary until the next rotation, favorite any image you want to keep permanently (preserving full museum curatorial metadata in Favorites) |
| `add_wallpaper_query` | Save a recurring wallpaper topic, vibe, or browser URL into Spice's ongoing rotation with automatic capability-based source selection (`provider` defaults to `auto` based on `style`: `photo`, `digital_art`, `anime`, `classic_art`, or pasted URL). For `classic_art` or museum requests (`cleveland`, `smk`, `artic`), Spice curates compatible high-resolution artworks across open-access museums into an offline-ready **`<Title> (AI Added)`** entry under **Preferences → Wallpaper → Personal → Local Folders** (falling back to Wikimedia Commons if museums have no matches). Also supports negative tag exclusions (`exclude: ["people", "text"]`, routing to Wallhaven), automatic Pexels orientation matching, pre-flight zero-result verification, optional per-display pinning (`displays: [1, 2]`), idempotent re-activation, and optional `show_when_ready: true` immediate display promotion |
| `manage_wallpaper_query` | Enable, disable, pin to specific displays (`set_displays`), or remove a user-added query or `(AI Added)` local collection by `query_id` (built-in museum presets and managed collections are protected from deletion) |

> **Example Prompts:** Try asking your MCP client *"Put a Renoir painting on Display 1 right now"* (one-shot museum lookup via `show_wallpaper_now` — favorite it if you want to keep it!), *"Add Renoir paintings to my rotation"* (curates a multi-museum `Renoir Paintings (AI Added)` Local Folder), *"I want to see only waterfalls, no people"*, *"Describe the painting currently on Display 2"*, or *"Check if the crop on Display 1 is cutting off the subject and adjust the anchor."*

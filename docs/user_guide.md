# Spice User Guide

**Spice** is a premium wallpaper manager for Windows and macOS that keeps your desktop fresh, dynamic, and beautiful. It runs in the background as a system tray application — no windows to manage, just great wallpapers.

---

## Table of Contents
1. [The System Tray](#the-system-tray)
2. [Keyboard Shortcuts](#keyboard-shortcuts)
3. [Preferences: App Tab](#preferences-app-tab)
4. [Preferences: Wallpaper Tab](#preferences-wallpaper-tab)
   - [Activity & Power (Automatic Pausing)](#activity--power-automatic-pausing)
   - [General](#general-settings)
   - [Tune Image & Virtual Museum Frame](#tune-image--virtual-museum-frame)
   - [Online Sources (Museums & Community)](#online-sources)
   - [Local Sources (Personal)](#local-sources)
     - [Local Favorites](#local-favorites)
5. [Multi-Display Setup](#multi-display-setup)
6. [Browser Extensions](#browser-extensions)
7. [Model Context Protocol (MCP) Server](#model-context-protocol-mcp-server)

---

## The System Tray

Spice lives entirely in your system tray (Windows) or menu bar (macOS). Click the Spice icon to open the menu.

### Single Display Menu

When one display is connected, the tray menu shows actions directly:

| Item | Description |
| :--- | :--- |
| **Next Wallpaper** | Immediately advance to the next wallpaper |
| **Prev Wallpaper** | Go back to the previous wallpaper |
| **Shuffle** | Reshuffle the wallpaper rotation order on this display |
| **Pause Play** | Pause automatic rotation (changes to **Resume Play** when paused) |
| *(separator)* | |
| **Source:** | Shows the image provider (e.g., *Wallhaven*, *Met Museum*) |
| **By:** | Shows attribution — click to open the original image on the web |
| **Add to Favorites** | Save the current wallpaper locally *(only visible when Favorites is enabled)* |
| **Tune Image** | Open the Tune Image popup to manually toggle the Virtual Museum Frame or fine-tune crop anchors *(only visible when Smart Fit is active)* |
| **Delete And Block** | Delete the image from cache and prevent it from ever appearing again |
| *(separator)* | |
| **Ask Chilli...** | *(Full Edition)* Summon the borderless floating Ask Chilli Spotlight bar in any of Spice's 11 languages (with automatic English catalog query mapping and bilingual English fallback) to find wallpapers (*"Monet water lilies on my ultrawide"*, *"more by this artist"*, *"cyberpunk without people"*, *"ディスプレイ1にモネの睡蓮を表示"*), inspect active artwork (*"who painted this?"*, *"what can you do?"*), or control screens (*"pause vertical monitor"*; press **`Tab`** to cycle target display, **`Shift+Enter`** to save to recurring rotation, or click outside / **`Esc`** to dismiss) |
| **Enter Focus Mode** | *(Full Edition)* Instantly swap every connected display (including hot-plugged projectors) to a calm, distraction-free neutral slate backdrop and collapse wallpaper controls; click **Exit Focus Mode** to restore your wallpapers |
| *(separator)* | |
| **Preferences** | Open the settings window |
| **About Spice** | Version info and credits |
| **Quit** | Exit Spice completely |

### Multiple Displays

When two or more displays are connected, Spice adapts its tray menu to your operating system and labels every monitor with its hardware/localized name (e.g., **Display 1 (U34G2G1)** or **Display 2 (Studio Display)**):

* **macOS (Separate Spaces enabled — default):** Each display has its own menu bar. Clicking the Spice icon on any display opens a **flat, context-aware menu** scoped directly to that display, headed by its **Display *N* (*Name*)** label—no submenus required.
* **Windows (and macOS with Separate Spaces disabled):** A single tray icon lives on the primary display. **Display 1 (Primary)** controls appear at the top level of the menu under a **Display 1 (*Name*)** header, while **Display 2, Display 3, …** each get their own **submenu** containing the same full set of controls (*Next*, *Prev*, *Pause Play*, *Shuffle*, *Source*, *Attribution*, *Add to Favorites*, *Tune Image*, and *Delete And Block*).
* **Active-Display Window Placement:** Opening **Preferences**, **Tune Image**, or **About Spice** centers the window directly on the display you are actively using (the display under your cursor), rather than always jumping back to the primary monitor.

> **Tip:** When Spice starts with multiple monitors, it staggers wallpaper changes by a random offset so they don't all flash at the same time (configurable in Settings).

---

## Keyboard Shortcuts

Spice gives you fast keyboard control through a lightweight **Floating Quick Bar** that pops up on whichever screen your mouse is on—without stealing focus from your active app or conflicting with other apps' shortcuts, and with **zero macOS Accessibility permissions required**.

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

## Preferences: App Tab

Open via **Tray → Preferences** or summon the Quick Bar and press **`O`**.

The **App** tab controls application-wide behaviour, independent of any wallpaper source. It uses a side navigation bar with three sections: **General** (*Appearance & Language*, *Startup & System*), **Shortcuts** (*Keyboard Shortcuts & Quick Bar*), and **AI & MCP** *(Full Edition)*.

> **Managing Startup (Windows & macOS):**
> * **Windows**: Click **Manage in Windows Settings** to open Windows Startup Apps (`ms-settings:startupapps`) and toggle Spice on or off.
> * **macOS**: Click **Manage in macOS Settings** to open System Settings Login Items (`LoginItems-Settings.extension`) to add or remove Spice.

| Setting | Section | Description |
| :--- | :--- | :--- |
| **Theme** | General | Choose between *System* (follows OS dark/light mode), *Dark*, or *Light*. Changes apply immediately. |
| **Language** | General | Select between 12 supported languages (English, German, Spanish, French, Italian, Portuguese, Japanese, Russian, Ukrainian, Chinese Simplified, or Chinese Traditional). Choosing **System Default** follows your OS language. |
| **Start with Windows / Start at Login** | General | Quick button opening your operating system's native startup settings. |
| **Enable System Notifications** | General | Toggle desktop toast notifications (e.g., "Paused Play", "Next Wallpaper"). Useful to turn off if they become distracting. |
| **Enable New Version Check** | General | Spice checks for updates once on startup and once per day. A tray indicator appears when a newer version is available. |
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

### Activity & Power (Automatic Pausing)

Spice includes an intelligent **Activity Gate** that pauses wallpaper rotation and background downloads to save battery, preserve performance during games, and prevent distractions during presentations:

| Setting | Description | Default |
| :--- | :--- | :--- |
| **Pause when busy** | Automatically pauses rotation and downloads when a fullscreen application, borderless fullscreen window, game, video, or presentation is active (and on Windows, when the foreground app drives sustained 3D GPU load). | On |
| **Battery saver** | Pauses rotation and background processing when running on battery below the chosen threshold. Automatically resumes once connected to AC or charged 10% above the threshold. | On |
| **Battery threshold** | The charge percentage (10%, 15%, 20%, or 25%) that triggers battery saver mode. | 20% |
| **Pause for specific apps & games** | Click **Add App or Game...** to pick any `.exe` or `.app` via the native file dialog. Added entries appear in a list with individual **Delete** buttons and immediately pause rotation whenever that app is in the foreground (even in windowed mode), automatically resuming once you switch away or close it. | *(empty)* |
| **Manual resume grace period (mins)** | Minutes to keep wallpaper rotation active after you manually click **Resume Play** while a fullscreen app or game is active. | 2 |

> **Ownership Guarantee**: If you manually pause a display before or during a game, the Activity Gate will **never** unpause that display when your game ends. It only resumes displays that it paused itself.

### General Settings

| Setting | Description |
| :--- | :--- |
| **Wallpaper Change Frequency** | A flexible freeform minutes input that determines how often Spice automatically rotates. Type `15` for 15 minutes, or `1440` for daily. Set to `0` to disable automatic rotation entirely (you can still change manually via the tray or the Quick Bar). |
| **Cache Size** | How many images to keep on disk. A larger cache means faster display and fewer network requests at startup. Set to *None* to disable caching (images are fetched fresh each time). |
| **Source Mix** | Control how screen time and cache slots are shared across your active sources (changes apply instantly without re-downloading):<br>• **Balance by Source** *(default)*: Every active source (each museum, Wallhaven, Local Folders) gets equal screen time, no matter how many topics you add to it.<br>• **Balance by Collection**: Every individual folder, search topic, or museum collection gets equal screen time, no matter how many images are inside.<br>• **Combined Pool**: Shuffles all available wallpapers together as one pile, so larger folders and feeds appear more often. |
| **Smart Fit Mode** | Controls how Spice fits images to your screen — see below. |
| **Enable Face Crop** | When Smart Fit is active, the cropper aggressively centers on the largest detected face. **Note**: This setting is automatically disabled if Smart Fit Mode is "Disabled". |
| **Enable Face Boost** | When Smart Fit is active, the cropper *hints* toward faces but also considers overall composition. **Note**: This setting is automatically disabled if Smart Fit Mode is "Disabled". |
| **Stagger monitor changes** | Adds a small random delay between wallpaper changes on each display during automatic rotation, preventing a distracting simultaneous flash across all screens. |
| **Museum Collection OTA** | Over-the-Air updates for museum collections. If enabled, occasionally synchronizes curation files from the cloud to receive new curated collections without updating the app. |
| **Change wallpaper on start** | When enabled, Spice immediately changes the wallpaper when the app launches. Disable this to show the last-seen wallpaper until the timer fires. |
| **Refresh wallpapers nightly** | Spice quietly re-fetches images from all active sources once per night, keeping the cache fresh with new content without interrupting your day. |
| **Display Configuration → Refresh Displays** | Manually tell Spice to re-detect all connected monitors. Use this if you plug in or unplug a display while Spice is running. |
| **Clear Wallpaper Cache** | Deletes all downloaded images from disk. You will need an internet connection before new wallpapers appear again. Requires confirmation. |
| **Blocked Images → Reset** | Clears the list of blocked images, allowing previously deleted images to be re-downloaded. Requires confirmation. |

#### Smart Fit Feature Matrix

The following table breaks down exactly how the engine processes images and controls the Tune Image UI depending on your chosen mode:

| Feature / Processing Stage | Quality Mode | Flexibility Mode |
| :--- | :--- | :--- |
| **Core Philosophy** | **Pristine Fit:** "Protect me from bad crops at all costs. Skip images if they don't fit perfectly." | **Maximum Variety:** "I accept aggressive crops and missing details to see more variety." |
| **Aspect Ratio Limits** | **Strict:** Rejects images unless they closely match your monitor's physical aspect ratio. | **Dynamic / Loose:** Accepts wide mismatches (e.g. a square image on an ultrawide monitor). |
| **Orientation Safety** | **Strict:** Will immediately reject portrait images on a landscape monitor (unless rescued by Museum Frame). | **Loose:** Will attempt to crop a portrait image to fit a landscape monitor (resulting in an extreme "slice"). |
| **Face Detection Crop** | **Conservative:** Will shift the crop slightly to keep a face in view, but refuses to ruin the composition. | **Aggressive:** Will ruthlessly crop out the rest of the image just to center the primary face. |
| **Entropy / Saliency Crop** | **Minimal:** Uses edge-detection just to avoid cropping out the most interesting 10% of the edges. | **Maximum:** Will scan the entire image for energy (complexity) and heavily crop to focus on the busiest region. |
| **Auto-Salvage (Framing)** | **High Frequency:** Many images fail the strict check and are automatically wrapped in a Museum Frame to prevent skipping them. | **Low Frequency:** Because limits are loose, images rarely fail, so auto-framing almost never triggers. |
| **Museum Mode Auto-Frame** | Applies to all museum art regardless of aspect ratio. | Applies to all museum art regardless of aspect ratio. |
| **Tune Image: Unframe** | **Contextual Lock:** You *cannot* remove the frame from an image if cropping it would violate your strict Quality limit. The checkbox is disabled. | **Always Unlocked:** You can rip the frame off *any* image and let the system aggressively chop it to pieces. |
| **Tune Image: Frame Styling**| **Unlocked:** You can adjust the frame size, paper matting, and wall color (even if the frame toggle is locked). | **Unlocked:** You can adjust all frame properties. |
| **Tune Image: Manual Anchor**| Adjusts the crop within safe, minor boundaries. | Allows extreme panning across the heavily cropped image (e.g. pan to the bottom of a portrait). |
| **Processing Speed** | **Fastest:** Instantly skips incompatible images before doing heavy processing. | **Slower:** Performs heavy math (entropy/face scanning) on almost every image to find a viable crop. |

---

### Tune Image & Virtual Museum Frame

The **Tune Image** popup provides manual control over how Spice frames and crops your wallpaper. 

By default, Spice uses a combination of face detection and entropy analysis to find the best crop region, and will automatically reject extreme aspect ratios (like portraits on a landscape monitor) unless the image can be salvaged via the Virtual Museum Frame. The Tune Image popup lets you override these automated pipeline decisions.

**Virtual Museum Frame (Auto Salvage vs Manual):**
- **Auto Salvage**: The pipeline automatically rescues extreme portraits and landscapes by displaying the entire uncropped image on a generated background, preserving the original aspect ratio. (You can enable this automatically for all art from a specific museum in the Museum settings).
- **Manual Framing**: You can manually toggle the Virtual Museum Frame on *any* image by clicking **Enable Frame** in the Tune popup. You can adjust the **Frame Size** (e.g. 85%), toggle **Paper Matting**, and choose a **Wall Color** (e.g. Algorithmic).

**Manual Crop Anchors:**
If you prefer cropping instead of framing, the Tune popup provides a 3×3 crop anchor grid to hint which region to keep when cropping.
- Select a direction: the wallpaper is immediately re-cropped to emphasize that region.
- Select **Auto** to return to the intelligent default.

> **Note:** Tune Image features require **Smart Fit Mode** to be set to either *Quality* or *Flexibility*. When Smart Fit is *Disabled*, images are not processed.

---

### Online Sources

The **Museums**, **Community**, and **Personal** sub-tabs list each cloud and institutional image provider as an expandable accordion card. Click a provider name to expand its settings.

#### Wallhaven
 
Wallhaven is a premier destination for high-quality wallpapers. Spice integrates deeply with the Wallhaven API to provide a seamless search and synchronization experience.

**Authentication:**
Entering your API Key is highly recommended as it enables access to your private favorite collections and higher search quotas.
- **Verification**: Paste your key and click **Verify & Connect**. Spice performs an immediate live check.
- **Security**: Once verified, the key is masked (dots) and permanently **locked**.
- **Change/Remove**: To update the key, you must use the **Clear API Key** button, which performs a [Full Reset](#account-reset).

**Favorites Synchronization:**
This is the "killer feature" for Wallhaven power users. Instead of manually adding individual search URLs, Spice can mirror your entire Wallhaven account.
- **Setting it up**:
  1. Enter your **Wallhaven Username**.
  2. Click **Verify Username**. (Note: An API Key must be verified first).
  3. Once verified, the **Keep Favorites Synced** checkbox will become available.
- **The Magic**: When "Keep Favorites Synced" is enabled, Spice will automatically discover all your public favorite collections and add them as **Managed** queries.
- **Live Sync**: As you add or remove favorite collections on the Wallhaven website, Spice will detect the changes and automatically update its source list to match.

**Adding Manual Queries:**
If you want to track a specific search that isn't in your favorites:
1. Go to [wallhaven.cc](https://wallhaven.cc) and search for a topic.
2. Copy the browser URL (e.g., `https://wallhaven.cc/search?q=nature&categories=110`).
3. Back in Spice, click **Add Wallhaven URL**, paste the link, and give it a descriptive name.

<a name="account-reset"></a>
**Account Reset:**
Clicking **Clear API Key** is a destructive but necessary action if you wish to change accounts. It will:
1. Clear the stored API Key and Username.
2. Disable the synchronization engine.
3. **Remove all Managed collections** from your list to prevent data orphans.
*Note: Your manually added queries are left untouched.*

#### Pexels
 
Pexels is a high-quality stock photography provider known for its vibrant, modern imagery. Spice leverages the Pexels API to bring these professional photos directly to your desktop.

**How to Use:**
- **Verification**: Paste your free API key and click **Verify & Connect**. Like Wallhaven, Spice ensures the key is active before locking it for security.
- **Adding Queries**: Use the **Add Pexels Search** button to paste a URL from the [Pexels website](https://pexels.com). You can track specific search terms (e.g., "Minimalist Interiors") or follow hand-picked collections from top photographers.

#### Wikimedia Commons
 
Wikimedia Commons is a vast, dynamic repository of freely-licensed media from millions of contributors. Unlike static museum collections, Commons allows you to tap into a live stream of real-world history and discovery.

**The Power of Discovery:**
- **Search**: Use `search:nature` or paste a MediaSearch URL to fetch images matching specific topics.
- **Category Power**: Follow deep categories like `category:Deep space` or `category:Impressionist paintings` for a focused rotation.
- **Specific Files**: Want to stick with a single masterpiece? Enter a direct File URL (e.g., `file:File:Earth_Eastern_Hemisphere.jpg`).

> **Tip:** Support the community! You can contribute to their mission via the **Donate to Wikimedia** link in the provider settings.

#### Museum Sources (Online)
 
Art has no borders. Spice integrates with the world’s leading cultural institutions to transform your screen into a rotating gallery of historical masterpieces, all provided under Open Access (CC0) licenses.

**Available Museums:**
- **Metropolitan Museum of Art** (New York City, USA)
- **Art Institute of Chicago** (Chicago, IL, USA)
- **Cleveland Museum of Art** (Cleveland, OH, USA)
- **Rijksmuseum** (Amsterdam, Netherlands)
- **Statens Museum for Kunst** (Copenhagen, Denmark)
- **J. Paul Getty Museum** (Los Angeles, CA, USA)

**The "Director's Cut" Collections:**
Each museum provides curated collections designed to showcase institutional highlights:
- **Arts of Asia**: From ancient ceramics to modern prints.
- **The Impressionists**: Iconic works from Monet, Degas, and Renoir.
- **High Resolution Art**: Masterpieces chosen for their exceptional detail and scale.

**How to Use:**
1. Open **Preferences → Wallpaper → Museums**.
2. Expand a museum card.
3. Use the **Map** link to "Plan a Visit" and explore the institution's location.
4. (Optional) Check **"Download & Frame Mismatched Images"** to automatically salvage extreme portraits/landscapes for this specific museum by wrapping them in the Virtual Museum Frame.
5. Toggle the collections you want and click **Apply**.

#### Google Photos
 
Google Photos is for your personal memories. Spice uses the **Google Photos Picker API**, ensuring a high-privacy integration.

**Why it's cool:**
- **Manual Picker**: Instead of giving Spice access to your entire library, the browser-based Picker flow lets you hand-select exactly which albums or media items are available.
- **Privacy First**: Spice never sees your credentials; authorization is handled securely through the official Google Auth flow in your default browser.
- **High Resolution**: Images are downloaded at their original resolution (where supported) to ensure your memories look stunning on high-DPI displays.

**How to Use:**
1. Open **Preferences → Wallpaper → Personal → Google Photos**. (Note: May require beta allowlisting).
2. Click **Connect to Google Photos**.
3. In your browser, select the albums or specific photos you want to use.
4. Back in Spice, toggle your Google Photos source and click **Apply**.

---

### Local Sources
 
Sometimes the best wallpapers are the ones you already own or have carefully curated into your favorites. These can be managed in the **Personal** sub-tab of the Spice Preferences.

#### Local Favorites
The "Favorites" provider is the heart of Spice's localized content. It acts as a persistent archive of images you've "loved" from other providers.

**The "Killer" Features:**
- **Persistent Storage**: When you favorite an image (via the Tray Menu or Keyboard Shortcut), Spice downloads a permanent copy to your local storage. Even if the original collection on Wallhaven or Pexels is deleted, your favorite remains.
- **Auto-Syncing**: Your Favorites source is active by default. As soon as you "heart" an image, it's added to your rotation instantly.
- **Deep Integration**: Favorited images preserve their original metadata, so you can still use the "Open in Browser" feature to visit the original source.

**How to Use:**
- **Adding**: Click the Heart icon in the tray menu or summon the Quick Bar, select your display (automatic on 1-display setups, or press `Tab` / `1`–`9` on multi-display setups), and tap **`↑`**.
- **Managing**: Go to the **Personal** sub-tab to see your library. You can toggle your favorites on/off or clear your entire collection using the **Clear** button.
- **Quick-Access**: Click the **"❤️ Personal Favorites"** name in the list to immediately open your local favorites folder in the OS file explorer.

#### Local Folders
Want to use your own photography or personal collection?
1. Open **Preferences → Wallpaper → Personal**.
2. Click **Add Folder** to select a directory on your computer using the native OS folder dialog.
3. Spice will search for high-resolution images (`.jpg`, `.png`, `.webp`) and add them to your rotation.
4. **AI-Curated Museum Packs (`(AI Added)`):** When you ask an MCP AI assistant to add a recurring classic-art or museum artist collection (e.g., *"Add Renoir paintings to my rotation"*), Spice curates compatible high-resolution artworks across open-access museums (Cleveland Museum of Art, SMK Denmark, Art Institute of Chicago) into a local folder with full curatorial metadata and museum framing, appearing right here as **`<Collection Name> (AI Added)`**. Deleting an `(AI Added)` folder removes its managed directory on disk without touching any of your personal folders.
5. **Tip**: Click any folder name in the list to open that directory directly in your file explorer.

---

## Multi-Display Setup

Spice fully supports any number of connected monitors. Each display is managed independently.

### Automatic Detection

When Spice starts, it detects all connected displays automatically. If you connect or disconnect a display while Spice is running:

1. Open **Preferences → Wallpaper → General → Refresh Displays**, or
2. Summon the Quick Bar (**Tap `Left Ctrl + Left Alt`** on Windows / **`Option + Tab`** on macOS) and press **`Y`**.

### Per-Display Control

- **Each display gets its own wallpaper queue.** Spice fetches from your active sources and distributes images across monitors.
- **Pausing is per-display.** You can pause Display 2 while Display 1 keeps rotating.
- **Favorites and Delete are per-display.** The action always applies to the wallpaper currently shown on the targeted display.

### Tray Menu & Window Placement with Multiple Displays

- **Hardware Display Names:** Spice automatically queries your display's hardware/localized name (e.g., *Display 1 (DELL U2723QE)*, *Display 2 (Built-in Retina Display)*) and displays it in the tray menu header, display submenus, and the **Tune Image** window title and subtitle.
- **macOS Per-Screen Menu Bar:** When *"Displays have separate Spaces"* is enabled in macOS System Settings, clicking the Spice menu bar icon on any monitor controls **that specific monitor** directly at the top level of the menu.
- **Windows / Single-Tray Submenus:** On Windows, **Display 1** (always your OS primary display) appears at the top level of the tray menu, and **Display 2, 3, …** each have their own **submenu** with identical controls.
- **Active-Display Windows:** **Preferences**, **Tune Image**, and **About Spice** open centered on the display under your cursor rather than defaulting to Display 1.

### Stagger Setting

With the **Stagger monitor changes** option enabled (recommended for 2+ displays), Spice introduces a random delay between each display's automatic rotation. This prevents all screens from flashing at the same moment, creating a more pleasant, natural feel.

---

## Browser Extensions
 
The Spice Browser Extension is the ultimate companion for discovery. It bridges the gap between your web browser and your desktop, allowing you to sync new collections with zero configuration.

### Why it's cool:
- **LiveSync Discovery**: The extension is "alive." As you browse supported sites like Wallhaven or Pexels, it silently scans the page for compatible search and collection URLs.
- **The Pulsing Signal**: When a valid source is found, the Spice icon in your toolbar will **pulse green**. This is your immediate visual signal that a "Masterpiece Collection" has been detected.
- **One-Click Synchronization**: Clicking the extension opens a small popup where you can instantly add the discovered URL as a new Spice query. No copying, pasting, or manual setup required.
- **Zero Privacy Sacrifice**: The extension communicates with Spice over a secure local WebSocket (`localhost`). Your browsing habits and selected images are never sent to a cloud server.

### Installation
Spice is available for all major desktop browsers:
- **Chrome / Edge / Brave**: Install from the [Chrome Web Store](https://chromewebstore.google.com).
- **Firefox**: Install from [Firefox AMO](https://addons.mozilla.org).
- **Safari (macOS)**:
  - **Mac App Store (Spice Full Edition)**: Bundled directly inside **Spice.app** — launch Spice once, then enable **Spice Wallpaper Manager** in **Safari → Settings → Extensions**. *(If you previously installed the standalone `Spice Wallpaper Manager Extension.app` in v3.0, delete it from `/Applications` so Safari does not list duplicate extensions.)*
  - **GitHub Releases (Spice Lite DMG)**: Included inside `Spice-Lite-<version>-macos-arm64.dmg` as **`Spice Wallpaper Manager Extension.app`**. Drag it into `/Applications`, open it once, and activate it in **Safari → Settings → Extensions**.

### Supported Sites
The extension is pre-tuned for high-resolution discovery on:
- **Wallhaven**: Search results, top lists, and personal favorites.
- **Pexels**: Curated collections and modern photography searches.
- **Wikimedia Commons**: Specific categories and MediaSearch topics.

> **Pro Tip:** Keep Spice running in your system tray! The extension needs the desktop app to be open to receive its synchronization signals.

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


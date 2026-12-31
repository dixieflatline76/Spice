# Privacy Policy

**Effective Date:** December 31, 2026

## Introduction

This Privacy Policy describes how **Spice Wallpaper Manager** (including **Spice Full Edition** and **Spice Lite**, collectively the "Application") and the **Spice Wallpaper Manager Extension** for Chrome, Firefox, and Safari (the "Extension") handle your information. We are committed to protecting your privacy and ensuring that your data remains strictly under your control.

## Data Collection and Usage

### 1. No Personal Identifiable Information (PII)
We **do not** collect, store, or transmit any personally identifiable information (PII) such as your name, email address, physical address, or phone number, and the Application includes **zero** analytics SDKs, crash telemetry beacons, or advertising trackers.

### 2. Local-Only Operation (No Central Server)
Spice is a **100% client-side application**. We do not operate a central backend server.
- **Spice Wallpaper Manager (Desktop App):** Stores your wallpaper configuration, rotation history, favorites, and cached image derivatives locally on your computer's file system. API keys and OAuth tokens are stored locally using your operating system's native credential store (macOS Keychain or Windows Credential Manager).
- **Spice Wallpaper Manager Extension (Chrome, Firefox & Safari):** Communicates **only** with the locally running Desktop App via a local loopback connection (`127.0.0.1:49452` / `localhost`).
- **Opt-In MCP Server (Full Edition):** Disabled by default. When explicitly enabled by you in **Preferences → App → AI & MCP**, it listens locally on `127.0.0.1:49453` (or on your private LAN / Tailscale interface if you explicitly select Local Network mode) so your own AI clients can control Spice directly with zero cloud relay or telemetry.
- **No Remote Storage:** Because we operate no central server, we have no technical means to collect, view, or store your personal configurations, prompts, or selected images remotely.

### 3. On-Device AI — Ask Chilli Command Bar (Zero Cloud AI)
In **Spice Full Edition**, the built-in **Ask Chilli** natural-language command bar parses your requests **directly on your device with zero cloud AI calls**:
- **Local Execution Only:** Every prompt you type into Ask Chilli is parsed locally in memory using a compiled finite-state grammar and an embedded on-device semantic model (`bge-micro-v2` ONNX).
- **Zero Cloud LLM Calls:** Ask Chilli never sends your text prompts, display names, or desktop metadata to OpenAI, Google, Anthropic, or any external AI server.
- **Search Queries Only When Requested:** Network requests occur only when your command asks Spice to fetch matching wallpapers from one of Spice's supported wallpaper or open-access museum catalogs (see Section 6).

### 4. Website Content and Web History (Browser Extensions Only)
The Extension (on Chrome/Chromium browsers, Firefox, and Safari on macOS) requests permission to read the URL of your active browser tab (`activeTab` or supported host permissions) for the sole purpose of:
1. **Detection:** Identifying locally whether you are currently viewing a compatible wallpaper search, category, or collection page on a supported site (Wallhaven, Pexels, or Wikimedia Commons).
2. **Functionality:** Enabling the one-click **"Add to Spice"** action to send that specific collection URL to your locally running Desktop App.

**Crucially:**
- All URL pattern matching occurs locally inside your browser.
- Browsing history and tab URLs are **never** transmitted to us or to any third-party analytics service.
- A URL is sent to your local Spice Desktop App (`127.0.0.1:49452`) **only** when you explicitly click the Extension action to add it.

### 5. Google Photos API Data (Photos Picker API)
In **Spice Full Edition**, the Application uses the **Google Photos Picker API** to let you display your own selected photos as desktop wallpapers:
- **Selective Access:** We only access the specific media items that you explicitly pick inside Google's official browser-based Picker dialog. Spice never requests or receives read access to your entire Google Photos library.
- **Storage:** Spice stores local references and downloaded image copies strictly on your personal computer's local file system so they can be fitted and applied to your displays.
- **Usage:** Your Google Photos data is used solely to provide wallpaper rotation and framing on your local machine.
- **Data Retention:** Because Spice operates entirely on your local device, we never retain Google user data on any remote server or database. Local references and cached files remain on your device only for as long as you keep Google Photos active in your wallpaper rotation.
- **Data Deletion:** You have complete control over deletion at any time — unauthorize or remove Google Photos in **Preferences → Wallpaper → Personal → Google Photos**, clear the wallpaper cache in **Preferences → Wallpaper → General → Actions**, or uninstall the Application to permanently delete all local copies and credentials.
- **Limited Use Disclosure:** Spice's use and transfer to any other app of information received from Google APIs will adhere to the [Google API Services User Data Policy](https://developers.google.com/terms/api-services-user-data-policy), including the Limited Use requirements.

### 6. Other Third-Party Content Providers
The Application connects directly from your device to third-party wallpaper and open-access museum providers (**Wallhaven**, **Pexels**, **Wikimedia Commons**, **The Metropolitan Museum of Art**, **Art Institute of Chicago**, **Cleveland Museum of Art**, **Rijksmuseum**, **Statens Museum for Kunst**, and the **J. Paul Getty Museum**) to search and download images *at your request* (as well as GitHub when checking for optional Museum Collection OTA curation updates or standalone Lite version updates).
- Standard HTTP requests made directly from your computer to those services expose your IP address and request parameters to the respective provider under standard internet protocols.
- Each third-party service is governed by its own terms and privacy policy.

## Data Selling and Sharing
We **do not** sell, rent, trade, or share personal data or Google User Data with third parties, nor is any user data ever used for advertising, profiling, or external AI model training.

## Data Security
Sensitive API keys and OAuth tokens are stored in your operating system's native encrypted credential vault (macOS Keychain / Windows Credential Manager), and local extension communication is restricted to loopback (`127.0.0.1`). Because all application state resides on your device, protecting your user account and computer also protects your local Spice data.

## Source-Available Transparency
Spice is source-available so you can verify these guarantees directly:
- **Source Code:** Inspect the full codebase on [GitHub](https://github.com/dixieflatline76/Spice).
- **Automated Builds:** Official releases are built through automated GitHub Actions workflows, with SHA-256 checksums published for standalone artifacts.

## Changes to This Policy
We may update this Privacy Policy from time to time to reflect new features or compliance requirements. Updates will be posted at [https://spicebox.dev/privacy.html](https://spicebox.dev/privacy.html) with a revised Effective Date.

## Contact Us
If you have any questions about this Privacy Policy, please contact: [karl.kwong@gmail.com](mailto:karl.kwong@gmail.com)

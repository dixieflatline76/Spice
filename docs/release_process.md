# Release Process & Distribution

This document outlines the end-to-end release pipeline for **Spice `v3.x`** across the **Mac App Store**, **Microsoft Store**, **GitHub Releases (Spice Lite)**, **Homebrew**, and **Browser Extension Stores**.

---

## 1. Distribution Matrix (`v3.0+`)

| Artifact / Channel | Edition | Build Tags | Distribution Target |
| :--- | :--- | :--- | :--- |
| `dist/Spice-<ver>-macos-arm64-AppStore.pkg` | **Full Edition** | `release appstore` | **Mac App Store** (`id6760980759`, includes embedded Safari `.appex`) |
| `dist/Spice.msix` | **Full Edition** | `release msstore` | **Microsoft Store** (`9NPBQ3C91WPF`) |
| `dist/Spice-Lite-<ver>-macos-arm64.dmg` | **Spice Lite** (Free) | `release lite` | **GitHub Releases** & **Homebrew Tap** (`dixieflatline76/homebrew-spice`) |
| `dist/Spice-Extension-<ver>-chrome.zip` | Companion Extension | — | GitHub Releases & **Chrome Web Store** |
| `dist/Spice-Extension-<ver>-firefox.zip` | Companion Extension | — | GitHub Releases & **Firefox Add-ons (AMO)** |

> **Note:** Standalone Windows `.exe` (Inno Setup) and `winget-pkgs` releases ended after `v2.8.1`. Windows `v3.0+` ships exclusively as an MSIX package through the Microsoft Store.

---

## 2. Pre-Release Verification

Before bumping the version on `main`, ensure the full local verification gate is green:

```bash
make check-i18n
make lint
make security
make test-extended
go test -tags lite ./...
```

Also verify museum curation catalogs (`docs/collections/*.json`) and browser extension regexes (`make sync-extension`) are clean and committed.

---

## 3. Version Bumping (`make bump-*`)

Run one of the Makefile version-bump targets from a clean checkout:

```bash
make bump-patch  # e.g., v3.1.0 -> v3.1.1
make bump-minor  # e.g., v3.0.0 -> v3.1.0
make bump-major  # e.g., v3.1.0 -> v4.0.0
```

`cmd/util/version_bump.go` automatically:
1. Switches to `main` and pulls latest `origin/main`.
2. Updates `version.txt` (with `v` prefix, e.g., `v3.1.0`) and `extension/manifest.json` (without `v` prefix, e.g., `"3.1"` or `"3.1.1"`).
3. Commits both files (`Bump version to vX.Y.Z`), creates annotated Git tag `vX.Y.Z`, and pushes both the commit and tag to `origin`.

---

## 4. Publishing the GitHub Release & Automated CI Pipeline

1. Go to **GitHub → Releases → Draft a new release** and select tag `vX.Y.Z`.
2. Write release notes (or keep **Pre-release** checked while verifying Store submissions) and click **Publish release**.

Publishing the release triggers `.github/workflows/ci.yml`:

### 4.1 Windows Build (`build-win`)
- Runs `make build-msix`: compiles `bin/Spice-msstore.exe` (`-tags "release msstore"`), verifies injected Google Photos OAuth credentials, stamps dynamic version + `BUILD_NUMBER` into `AppxManifest.xml` (`cmd/util/bump_msix`), and packs `dist/Spice.msix` via `makeappx.exe`.
- Runs `make pack-extension`: packages Chrome and Firefox extension `.zip` archives.
- Uploads `spice-win-artifacts` as a private workflow artifact (MSIX is **not** attached to public GitHub Releases).

### 4.2 macOS Build (`build-mac`)
- **Safari Web Extension (`xcodebuild`)**: Builds `Spice Wallpaper Manager Extension.app` once in Release configuration.
- **Spice Lite DMG (`make build-darwin-lite-arm64` + `make notarize-mac-arm64`)**:
  - Compiles `Spice Lite.app` with `-tags "release lite"` (excluding Ask Chilli's `~18 MB` ONNX model, MCP, and OAuth secrets; CI asserts zero `GOCSPX` strings in the binary).
  - Bundles `Spice Lite.app` + standalone `Spice Wallpaper Manager Extension.app` into `Spice-Lite-vX.Y.Z-arm64.dmg`, signs with `Developer ID Application`, submits to Apple `notarytool`, and staples the notarization ticket.
- **Mac App Store Package (`make build-darwin-appstore-arm64` + `xcrun altool`)**:
  - Compiles `Spice.app` with `-tags "release appstore"`, injects App Sandbox entitlements (`Spice-AppStore.entitlements`) and `MAC_PROVISIONING_PROFILE_BASE64`.
  - **Embeds the Safari `.appex`** directly into `Spice.app/Contents/PlugIns/Spice Wallpaper Manager Extension Extension.appex` (preserving Xcode's `CFBundleExecutable`-matching bundle directory name for App Store `ITMS-90362` validation) with bundle ID `com.dixieflatline76.spice.safari-extension`, sandbox entitlements (`Spice-AppStore-Extension.entitlements`), and `MAC_EXTENSION_PROVISIONING_PROFILE_BASE64`.
  - Signs with `3rd Party Mac Developer Application`, packages `dist/Spice-vX.Y.Z-macos-arm64-AppStore.pkg` with `3rd Party Mac Developer Installer`, and uploads directly to App Store Connect via `xcrun altool` when `APP_STORE_API_KEY*` secrets are configured.

### 4.3 Public Release Assets & Automated Homebrew Tap (`publish-release`)
`cmd/util/spice_releaser/main.go` automatically:
1. Attaches `Spice-Lite-<ver>-macos-arm64.dmg`, `Spice-Extension-<ver>-chrome.zip`, `Spice-Extension-<ver>-firefox.zip`, and `checksums.txt` (SHA-256) to the GitHub Release.
2. When the release is **not** marked as a pre-release (or when a pre-release is promoted to latest via `distribute-release`), computes the DMG SHA-256 and automatically updates `Casks/spice.rb` in the **`dixieflatline76/homebrew-spice`** tap (`brew install --cask dixieflatline76/spice/spice` / `brew install --cask spice`).

---

## 5. Store & Extension Submissions

- **Mac App Store (App Store Connect):** Select the uploaded build (`CFBundleVersion = github.run_number`) in App Store Connect, verify localized release notes across supported locales, and submit for review.
- **Microsoft Store (Partner Center):** Download `dist/Spice.msix` from the `spice-win-artifacts` GitHub Actions artifact (or build locally via `make build-msix BUILD_NUMBER=<N>`) and upload to Microsoft Partner Center (`9NPBQ3C91WPF`).
- **Chrome Web Store & Firefox Add-ons:** Upload `Spice-Extension-<ver>-chrome.zip` and `Spice-Extension-<ver>-firefox.zip` to their respective developer dashboards when extension files or `manifest.json` changed.

---

## 6. Post-Release Checklist

- [ ] GitHub Release published with `Spice-Lite-<ver>-macos-arm64.dmg`, extension `.zip` files, and `checksums.txt`
- [ ] `dixieflatline76/homebrew-spice` cask automatically updated by `spice_releaser` (verify `brew info --cask spice`)
- [ ] Mac App Store `.pkg` visible in App Store Connect TestFlight / App Review
- [ ] Microsoft Store `Spice.msix` uploaded and submitted in Partner Center
- [ ] Chrome Web Store & Firefox Add-ons updated (if extension changed)

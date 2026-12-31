# --- Extract version needed for EULA hash ---
# Windows: GNU Make >= 4.2 (choco/winget) supports $(file <).
# macOS ships GNU Make 3.81, which does NOT support $(file <), so use cat there.
ifeq ($(OS),Windows_NT)
VERSION := $(strip $(file < version.txt))
WIN_SDK_VERSION := $(shell pwsh -NoProfile -Command "try { (Get-ChildItem 'C:/Program Files (x86)/Windows Kits/10/bin/10.*' -Directory | Sort-Object Name -Descending | Select-Object -First 1).Name } catch { '10.0.28000.0' }")
else
VERSION := $(strip $(shell cat version.txt))
WIN_SDK_VERSION := 10.0.28000.0
endif

# --- Build flags ---
LDFLAGS_SECRETS := $(shell go run cmd/util/load_secrets/main.go)
LDFLAGS_COMMON := -X main.version=$(VERSION) $(LDFLAGS_SECRETS)
BUILD_NUMBER ?= 1
MAKEAPPX := "C:\Program Files (x86)\Windows Kits\10\bin\$(WIN_SDK_VERSION)\x64\makeappx.exe"
SIGNTOOL := "C:\Program Files (x86)\Windows Kits\10\bin\$(WIN_SDK_VERSION)\x64\signtool.exe"
PFX_PATH ?= 
PFX_PASSWORD ?= SpicePassword123

# Prevent MSYS2/Git-for-Windows bash from converting /d to D:/ etc.
export MSYS_NO_PATHCONV := 1

# --- Extension Utils ---
sync-extension:
	go run cmd/util/sync_regex/main.go

pack-extension:
	go run cmd/util/pack_extension/main.go

# --- Code Generation ---
gen-i18n:
	go run cmd/util/gen_i18n/main.go

check-i18n:
	go run cmd/util/gen_i18n/main.go --check

generate: gen-i18n
	go generate ./...
	go run cmd/gallerygen/main.go

# --- Build targets ---
build-extension:
	@echo "Checking if we should build Safari Extension..."
ifneq ($(SKIP_EXTENSION_BUILD),)
	@echo "SKIP_EXTENSION_BUILD is set. Skipping xcodebuild (assuming CI or manual skip)..."
	@echo "Ensuring artifact exists..."
	@if [ ! -d "Spice Wallpaper Manager Extension.app" ]; then echo "Warning: Extension app not found. Building without it."; fi
else
	@echo "Building Safari Extension..."
	xcodebuild -project "Spice Wallpaper Manager Extension/Spice Wallpaper Manager Extension.xcodeproj" \
		-scheme "Spice Wallpaper Manager Extension (macOS)" \
		-configuration Release \
		-derivedDataPath "build/extension" \
		clean build
	@echo "Moving built extension to root for packaging..."
	rm -rf "Spice Wallpaper Manager Extension.app"
	cp -R "build/extension/Build/Products/Release/Spice Wallpaper Manager Extension.app" .
endif

build-win-amd64:
	set GOOS=windows&& set GOARCH=amd64&& go build -tags release -o bin/Spice.exe -ldflags "-H=windowsgui $(LDFLAGS_COMMON)" ./cmd/spice

build-win-console-amd64:
	set GOOS=windows&& set GOARCH=amd64&& go build -tags release -o bin/Spice-console.exe -ldflags "$(LDFLAGS_COMMON)" ./cmd/spice

build-win-arm64:
	set GOOS=windows&& set GOARCH=arm64&& go build -tags release -o bin/Spice-arm64.exe -ldflags "-H=windowsgui $(LDFLAGS_COMMON)" ./cmd/spice

build-linux-amd64:
	GOOS=linux GOARCH=amd64 go build -tags release -o bin/Spice-amd64 -ldflags "$(LDFLAGS_COMMON)" ./cmd/spice

build-linux-arm64:
	GOOS=linux GOARCH=arm64 go build -tags release -o bin/Spice-arm64 -ldflags "$(LDFLAGS_COMMON)" ./cmd/spice

build-darwin-amd64: build-extension
	@echo "Building Go executable for darwin/amd64..."
	GOOS=darwin GOARCH=amd64 go build -tags release -o bin/Spice-darwin-amd64 -ldflags "$(LDFLAGS_COMMON)" ./cmd/spice

	@echo "Cleaning previous Spice.app bundle..."
	rm -rf Spice.app
	@echo "Packaging Spice.app..."
	fyne package --os darwin --executable ./bin/Spice-darwin-amd64 --icon asset/icons/tray.png --name Spice --app-id com.dixieflatline76.spice

	@echo "Modifying Info.plist to set LSUIElement=true..."
	plutil -insert LSUIElement -bool true Spice.app/Contents/Info.plist

	@echo "Moving final Spice.app to ./bin/..."
	rm -rf ./bin/Spice.app && mv Spice.app ./bin/

build-darwin-arm64: build-extension
	@echo "Building Go executable for darwin/arm64..."
	GOOS=darwin GOARCH=arm64 go build -tags release -o bin/Spice-darwin-arm64 -ldflags "$(LDFLAGS_COMMON)" ./cmd/spice

	@echo "Cleaning previous Spice.app bundle..."
	rm -rf Spice.app
	@echo "Packaging Spice.app..."
	fyne package --os darwin --executable ./bin/Spice-darwin-arm64 --icon asset/icons/tray.png --name Spice --app-id com.dixieflatline76.spice

	@echo "Modifying Info.plist to set LSUIElement=true..."
	plutil -insert LSUIElement -bool true Spice.app/Contents/Info.plist

ifneq ($(SIGNING_IDENTITY),)
	@echo "Signing image processor binary..."
	codesign --force --options=runtime --sign "$(SIGNING_IDENTITY)" --timestamp bin/Spice-darwin-arm64
	@echo "Signing the application bundle..."
	codesign --force --options=runtime --sign "$(SIGNING_IDENTITY)" --timestamp Spice.app
	@echo "Verifying application bundle signature..."
	codesign -dv --verbose=4 Spice.app
else
	@echo "No SIGNING_IDENTITY set, skipping code signing."
endif

	@echo "Creating styled DMG..."
	mkdir -p dist/dmg-staging
	rm -rf dist/dmg-staging/*

	# Copy Main App to Staging
	cp -R "Spice.app" dist/dmg-staging/

	# Copy and Sign Extension in Staging if it exists
ifneq ($(SIGNING_IDENTITY),)
	if [ -d "Spice Wallpaper Manager Extension.app" ]; then \
		echo "Found Safari Extension, verifying paths..."; \
		ls -la "Spice Wallpaper Manager Extension.app/Contents/"; \
		cp -R "Spice Wallpaper Manager Extension.app" dist/dmg-staging/; \
		if [ -d "dist/dmg-staging/Spice Wallpaper Manager Extension.app/Contents/Frameworks" ]; then \
			echo "Signing Extension Frameworks..."; \
			codesign --force --options=runtime --sign "$(SIGNING_IDENTITY)" --timestamp "dist/dmg-staging/Spice Wallpaper Manager Extension.app/Contents/Frameworks/"*.dylib; \
		fi; \
		echo "Signing Extension Appex..."; \
		codesign --force --options=runtime --entitlements "Spice Wallpaper Manager Extension/macOS (Extension)/Spice Wallpaper Manager Extension.entitlements" --sign "$(SIGNING_IDENTITY)" --timestamp "dist/dmg-staging/Spice Wallpaper Manager Extension.app/Contents/PlugIns/Spice Wallpaper Manager Extension Extension.appex"; \
		echo "Signing Extension Wrapper..."; \
		codesign --force --options=runtime --entitlements "Spice Wallpaper Manager Extension/macOS (App)/Spice Wallpaper Manager Extension.entitlements" --sign "$(SIGNING_IDENTITY)" --timestamp "dist/dmg-staging/Spice Wallpaper Manager Extension.app"; \
	fi
else
	if [ -d "Spice Wallpaper Manager Extension.app" ]; then \
		echo "Found Safari Extension but no SIGNING_IDENTITY, skipping extension signing..."; \
		cp -R "Spice Wallpaper Manager Extension.app" dist/dmg-staging/; \
	fi
endif
	
	rm -f "dist/Spice-$(VERSION)-arm64.dmg"
	
	@echo "Constructing create-dmg command..."
	CMD="create-dmg --volname 'Spice Installer' --background 'images/Spice-dmg-bg.png' --window-pos 200 120 --window-size 640 480 --icon-size 130 --icon 'Spice.app' 175 200 --hide-extension 'Spice.app' --app-drop-link 465 200"; \
	if [ -d "dist/dmg-staging/Spice Wallpaper Manager Extension.app" ]; then \
		CMD="$$CMD --icon 'Spice Wallpaper Manager Extension.app' 175 350"; \
	fi; \
	CMD="$$CMD 'dist/Spice-$(VERSION)-arm64.dmg' 'dist/dmg-staging/'"; \
	eval $$CMD

	@echo "Moving final Spice.app to ./bin/..."
	rm -rf ./bin/Spice.app && mv Spice.app ./bin/

build-darwin-lite-arm64: build-extension
	@echo "Building Go executable for darwin/arm64 (Spice Lite - zero OAuth secrets)..."
	GOOS=darwin GOARCH=arm64 go build -tags "release lite" -o bin/Spice-darwin-lite-arm64 -ldflags "-X main.version=$(VERSION)" ./cmd/spice
	@if strings bin/Spice-darwin-lite-arm64 | grep -q "GOCSPX"; then echo "ERROR: Google OAuth secret leaked into Spice Lite binary!" && exit 1; fi
	@echo "Verified zero Google OAuth secrets in bin/Spice-darwin-lite-arm64."

	@echo "Cleaning previous Spice Lite.app bundle..."
	rm -rf "Spice Lite.app"
	@echo "Packaging Spice Lite.app..."
	fyne package --os darwin --executable ./bin/Spice-darwin-lite-arm64 --icon asset/icons/tray.png --name "Spice Lite" --app-id com.dixieflatline76.spice

	@echo "Modifying Info.plist to set LSUIElement=true..."
	plutil -insert LSUIElement -bool true "Spice Lite.app/Contents/Info.plist"

ifneq ($(SIGNING_IDENTITY),)
	@echo "Signing Spice Lite binary and application bundle..."
	codesign --force --options=runtime --sign "$(SIGNING_IDENTITY)" --timestamp "Spice Lite.app/Contents/MacOS/"*
	codesign --force --options=runtime --sign "$(SIGNING_IDENTITY)" --timestamp "Spice Lite.app"
	@echo "Verifying application bundle signature..."
	codesign -dv --verbose=4 "Spice Lite.app"
else
	@echo "No SIGNING_IDENTITY set, skipping code signing."
endif

	@echo "Creating styled DMG..."
	mkdir -p dist/dmg-staging
	rm -rf dist/dmg-staging/*

	# Copy Main App to Staging
	cp -R "Spice Lite.app" dist/dmg-staging/

	# Copy and Sign Extension in Staging if it exists
ifneq ($(SIGNING_IDENTITY),)
	if [ -d "Spice Wallpaper Manager Extension.app" ]; then \
		echo "Found Safari Extension, verifying paths..."; \
		ls -la "Spice Wallpaper Manager Extension.app/Contents/"; \
		cp -R "Spice Wallpaper Manager Extension.app" dist/dmg-staging/; \
		if [ -d "dist/dmg-staging/Spice Wallpaper Manager Extension.app/Contents/Frameworks" ]; then \
			echo "Signing Extension Frameworks..."; \
			codesign --force --options=runtime --sign "$(SIGNING_IDENTITY)" --timestamp "dist/dmg-staging/Spice Wallpaper Manager Extension.app/Contents/Frameworks/"*.dylib; \
		fi; \
		echo "Signing Extension Appex..."; \
		codesign --force --options=runtime --entitlements "Spice Wallpaper Manager Extension/macOS (Extension)/Spice Wallpaper Manager Extension.entitlements" --sign "$(SIGNING_IDENTITY)" --timestamp "dist/dmg-staging/Spice Wallpaper Manager Extension.app/Contents/PlugIns/Spice Wallpaper Manager Extension Extension.appex"; \
		echo "Signing Extension Wrapper..."; \
		codesign --force --options=runtime --entitlements "Spice Wallpaper Manager Extension/macOS (App)/Spice Wallpaper Manager Extension.entitlements" --sign "$(SIGNING_IDENTITY)" --timestamp "dist/dmg-staging/Spice Wallpaper Manager Extension.app"; \
	fi
else
	if [ -d "Spice Wallpaper Manager Extension.app" ]; then \
		echo "Found Safari Extension but no SIGNING_IDENTITY, skipping extension signing..."; \
		cp -R "Spice Wallpaper Manager Extension.app" dist/dmg-staging/; \
	fi
endif

	rm -f "dist/Spice-Lite-$(VERSION)-arm64.dmg"

	@echo "Constructing create-dmg command..."
	CMD="create-dmg --volname 'Spice Lite Installer' --background 'images/Spice-dmg-bg.png' --window-pos 200 120 --window-size 640 480 --icon-size 130 --icon 'Spice Lite.app' 175 200 --hide-extension 'Spice Lite.app' --app-drop-link 465 200"; \
	if [ -d "dist/dmg-staging/Spice Wallpaper Manager Extension.app" ]; then \
		CMD="$$CMD --icon 'Spice Wallpaper Manager Extension.app' 175 350"; \
	fi; \
	CMD="$$CMD 'dist/Spice-Lite-$(VERSION)-arm64.dmg' 'dist/dmg-staging/'"; \
	eval $$CMD

	@echo "Moving final Spice Lite.app to ./bin/..."
	rm -rf "./bin/Spice Lite.app" && mv "Spice Lite.app" ./bin/

build-darwin-appstore-arm64: build-extension
	@echo "Building Go executable for macOS App Store (arm64)..."
	export MACOSX_DEPLOYMENT_TARGET=12.0; GOOS=darwin GOARCH=arm64 go build -tags "release appstore" -o bin/Spice-darwin-appstore-arm64 -ldflags "$(LDFLAGS_COMMON)" ./cmd/spice
	
	@echo "Cleaning previous Spice.app bundle..."
	rm -rf Spice.app
	@echo "Packaging .app for App Store..."
	fyne package -os darwin --executable ./bin/Spice-darwin-appstore-arm64 -icon asset/icons/tray.png -name Spice --app-id com.dixieflatline76.spice
	
	@echo "Modifying Info.plist for App Store compliance..."
	go run cmd/util/plist_modify/main.go Spice.app/Contents/Info.plist \
		"LSApplicationCategoryType=string:public.app-category.utilities" \
		"LSMinimumSystemVersion=string:12.0" \
		"CFBundleVersion=string:$(BUILD_NUMBER)" \
		"CFBundleShortVersionString=string:$(shell echo $(VERSION) | sed 's/^v//')" \
		"ITSAppUsesNonExemptEncryption=bool:false" \
		"NSAppleEventsUsageDescription=string:Spice requires permission to send Apple Events to System Events in order to actively change your desktop wallpaper." \
		"LSUIElement=bool:true"


	@echo "Injecting identifiers into entitlements..."
	@if [ -n "$(APPLE_TEAM_ID)" ]; then \
		/usr/libexec/PlistBuddy -c "Set :com.apple.application-identifier $(APPLE_TEAM_ID).com.dixieflatline76.spice" Spice-AppStore.entitlements || \
		/usr/libexec/PlistBuddy -c "Add :com.apple.application-identifier string $(APPLE_TEAM_ID).com.dixieflatline76.spice" Spice-AppStore.entitlements; \
		/usr/libexec/PlistBuddy -c "Set :com.apple.developer.team-identifier $(APPLE_TEAM_ID)" Spice-AppStore.entitlements || \
		/usr/libexec/PlistBuddy -c "Add :com.apple.developer.team-identifier string $(APPLE_TEAM_ID)" Spice-AppStore.entitlements; \
	fi

	@if [ -f "embedded.provisionprofile" ]; then \
		echo "Embedding provisioning profile..."; \
		cp embedded.provisionprofile "Spice.app/Contents/embedded.provisionprofile"; \
	fi

	@mkdir -p build
	@cp Spice-AppStore-Extension.entitlements build/Spice-AppStore-Extension.resolved.entitlements
	@if [ -n "$(APPLE_TEAM_ID)" ]; then \
		/usr/libexec/PlistBuddy -c "Set :com.apple.application-identifier $(APPLE_TEAM_ID).com.dixieflatline76.spice.safari-extension" build/Spice-AppStore-Extension.resolved.entitlements || \
		/usr/libexec/PlistBuddy -c "Add :com.apple.application-identifier string $(APPLE_TEAM_ID).com.dixieflatline76.spice.safari-extension" build/Spice-AppStore-Extension.resolved.entitlements; \
		/usr/libexec/PlistBuddy -c "Set :com.apple.developer.team-identifier $(APPLE_TEAM_ID)" build/Spice-AppStore-Extension.resolved.entitlements || \
		/usr/libexec/PlistBuddy -c "Add :com.apple.developer.team-identifier string $(APPLE_TEAM_ID)" build/Spice-AppStore-Extension.resolved.entitlements; \
	fi

	@if [ -d "Spice Wallpaper Manager Extension.app/Contents/PlugIns/Spice Wallpaper Manager Extension Extension.appex" ]; then \
		echo "Embedding Safari Web Extension (.appex) into Spice.app/Contents/PlugIns/..."; \
		mkdir -p "Spice.app/Contents/PlugIns"; \
		cp -R "Spice Wallpaper Manager Extension.app/Contents/PlugIns/Spice Wallpaper Manager Extension Extension.appex" "Spice.app/Contents/PlugIns/Spice Wallpaper Manager Extension Extension.appex"; \
		APPEX_PLIST="Spice.app/Contents/PlugIns/Spice Wallpaper Manager Extension Extension.appex/Contents/Info.plist"; \
		SHORT_VER="$$(echo $(VERSION) | sed 's/^v//')"; \
		/usr/libexec/PlistBuddy -c "Set :CFBundleIdentifier com.dixieflatline76.spice.safari-extension" "$$APPEX_PLIST"; \
		/usr/libexec/PlistBuddy -c "Set :CFBundleShortVersionString $$SHORT_VER" "$$APPEX_PLIST"; \
		/usr/libexec/PlistBuddy -c "Set :CFBundleVersion $(BUILD_NUMBER)" "$$APPEX_PLIST"; \
		/usr/libexec/PlistBuddy -c "Set :LSMinimumSystemVersion 12.0" "$$APPEX_PLIST" || \
		/usr/libexec/PlistBuddy -c "Add :LSMinimumSystemVersion string 12.0" "$$APPEX_PLIST"; \
		/usr/libexec/PlistBuddy -c "Set :CFBundleDisplayName Spice Wallpaper Manager" "$$APPEX_PLIST" || \
		/usr/libexec/PlistBuddy -c "Add :CFBundleDisplayName string Spice Wallpaper Manager" "$$APPEX_PLIST"; \
		if [ -f "embedded_extension.provisionprofile" ]; then \
			echo "Embedding Safari Extension provisioning profile..."; \
			cp embedded_extension.provisionprofile "Spice.app/Contents/PlugIns/Spice Wallpaper Manager Extension Extension.appex/Contents/embedded.provisionprofile"; \
		fi; \
	else \
		echo "Warning: Safari Extension .appex not found; building Spice.app without embedded Safari extension."; \
	fi

	@if [ -n "$(SIGNING_IDENTITY)" ]; then \
		if [ -d "Spice.app/Contents/PlugIns/Spice Wallpaper Manager Extension Extension.appex" ]; then \
			if [ -d "Spice.app/Contents/PlugIns/Spice Wallpaper Manager Extension Extension.appex/Contents/Frameworks" ]; then \
				echo "Signing embedded Safari Extension frameworks..."; \
				codesign --force --options=runtime --sign "$(SIGNING_IDENTITY)" --timestamp "Spice.app/Contents/PlugIns/Spice Wallpaper Manager Extension Extension.appex/Contents/Frameworks/"*.dylib; \
			fi; \
			echo "Signing embedded Safari Extension (.appex) with sandbox..."; \
			codesign --force --options=runtime --entitlements build/Spice-AppStore-Extension.resolved.entitlements --sign "$(SIGNING_IDENTITY)" --timestamp "Spice.app/Contents/PlugIns/Spice Wallpaper Manager Extension Extension.appex"; \
		fi; \
		echo "Signing the inner binary with sandbox..."; \
		codesign --force --options=runtime --entitlements Spice-AppStore.entitlements --sign "$(SIGNING_IDENTITY)" --timestamp Spice.app/Contents/MacOS/Spice-darwin-appstore-arm64; \
		echo "Signing the application bundle with sandbox..."; \
		codesign --force --options=runtime --entitlements Spice-AppStore.entitlements --sign "$(SIGNING_IDENTITY)" --timestamp Spice.app; \
		echo "Verifying signed App Store bundle..."; \
		codesign --verify --deep --strict --verbose=2 Spice.app; \
	fi
	@rm -f build/Spice-AppStore-Extension.resolved.entitlements

	@echo "Creating final .pkg for App Store..."
	@if [ -n "$(INSTALLER_IDENTITY)" ]; then \
		productbuild --component Spice.app /Applications --sign "$(INSTALLER_IDENTITY)" Spice.pkg; \
	else \
		productbuild --component Spice.app /Applications Spice.pkg; \
	fi

	@echo "Moving final Spice.pkg to ./dist/..."
	mkdir -p dist
	mv Spice.pkg dist/Spice-$(VERSION)-macos-arm64-AppStore.pkg

build-msix:
	@echo "Preparing MSIX staging directory..."
	pwsh -Command "if (Test-Path dist/msix-staging) { Remove-Item -Recurse -Force dist/msix-staging }"
	pwsh -Command "New-Item -ItemType Directory -Force -Path dist/msix-staging/Assets"
	
	@echo "Building MSIX binary with msstore tag..."
	set GOOS=windows&& set GOARCH=amd64&& go build -tags "release msstore" -o bin/Spice-msstore.exe -ldflags "-H=windowsgui $(LDFLAGS_COMMON)" ./cmd/spice
	pwsh -NoProfile -Command "if ([System.Text.Encoding]::ASCII.GetString([System.IO.File]::ReadAllBytes('bin/Spice-msstore.exe')).Contains('apps.googleusercontent.com') -and [System.Text.Encoding]::ASCII.GetString([System.IO.File]::ReadAllBytes('bin/Spice-msstore.exe')).Contains('GOCSPX-')) { Write-Host '[OAuth] Verified Google Photos OAuth credentials injected into bin/Spice-msstore.exe' } else { Write-Warning '[OAuth] Google Photos OAuth credentials NOT found in bin/Spice-msstore.exe (set GOOGLE_PHOTOS_CLIENT_ID/SECRET in ~/.spice-secrets/store.env or .spice_secrets)' }"

	@echo "Copying application and assets..."
	pwsh -Command "Copy-Item bin/Spice-msstore.exe dist/msix-staging/Spice.exe"
	pwsh -Command "Copy-Item msix/AppxManifest.xml dist/msix-staging/"
	pwsh -Command "Copy-Item msix/Assets/* dist/msix-staging/Assets/"
	
	@echo "Injecting Dynamic Version and Build Number into AppxManifest..."
	go run cmd/util/bump_msix/main.go $(VERSION) $(BUILD_NUMBER) dist/msix-staging/AppxManifest.xml
	
	@echo "Creating MSIX package..."
	pwsh -Command "if (Test-Path dist/Spice.msix) { Remove-Item -Force dist/Spice.msix }"
	$(MAKEAPPX) pack /d dist/msix-staging /p dist/Spice.msix /nv
	
	@echo "MSIX package created: dist/Spice.msix"

build-msix-dev: build-msix create-test-cert sign-msix

install-msix-dev: build-msix-dev
	@echo "Sideloading signed local MSIX package..."
	pwsh -NoProfile -Command "Add-AppxPackage -ForceApplicationShutdown -Path dist/Spice.msix"

sign-msix:
	@echo "Signing MSIX package with local test cert..."
	$(SIGNTOOL) sign /f SpiceTestCert.pfx /p $(PFX_PASSWORD) /fd SHA256 /v dist/Spice.msix

create-test-cert:
	@echo "Creating self-signed certificate for MSIX testing..."
	pwsh -Command "if (-not (Test-Path 'SpiceTestCert.pfx')) { $$cert = New-SelfSignedCertificate -Type Custom -Subject 'CN=5F50AF71-B542-4430-94AC-30B112715346' -KeyUsage DigitalSignature -FriendlyName 'Spice MSIX Test Cert' -CertStoreLocation 'Cert:\CurrentUser\My'; $$password = ConvertTo-SecureString -String '$(PFX_PASSWORD)' -Force -AsPlainText; Export-PfxCertificate -Cert $$cert -FilePath 'SpiceTestCert.pfx' -Password $$password; Write-Host 'Certificate created: SpiceTestCert.pfx'; Write-Host 'IMPORTANT: You must double-click SpiceTestCert.pfx and install it to \"Trusted Root Certification Authorities\" before sideloading.' } else { Write-Host 'SpiceTestCert.pfx already exists, skipping creation.' }"

upload-ms-store:
	@echo "Installing Microsoft Store CLI..."
	pwsh -Command "dotnet tool install --global Microsoft.Store.PartnerCenter.CLI" || true
	@echo "Uploading MSIX to Microsoft Store..."
	msstore publish --app-id 9NPBQ3C91WPF --package-path dist/Spice.msix

# --- Development build targets ---
build-win-amd64-dev:
	set GOOS=windows&& set GOARCH=amd64&& go build -o bin/Spice.exe -ldflags "-H=windowsgui $(LDFLAGS_COMMON)" ./cmd/spice

build-win-console-amd64-dev:
	set GOOS=windows&& set GOARCH=amd64&& go build -o bin/Spice-console.exe -ldflags "$(LDFLAGS_COMMON)" ./cmd/spice

build-win-lite-dev:
	set GOOS=windows&& set GOARCH=amd64&& go build -tags lite -o bin/Spice-lite.exe -ldflags "-H=windowsgui -X main.version=$(VERSION)" ./cmd/spice
	pwsh -NoProfile -Command "if ([System.Text.Encoding]::ASCII.GetString([System.IO.File]::ReadAllBytes('bin/Spice-lite.exe')).Contains('GOCSPX')) { Write-Error 'ERROR: Google OAuth secret leaked into bin/Spice-lite.exe!'; exit 1 }; Write-Host '[Lite] Built bin/Spice-lite.exe (verified zero Google OAuth secrets)'"

build-win-console-lite-dev:
	set GOOS=windows&& set GOARCH=amd64&& go build -tags lite -o bin/Spice-console-lite.exe -ldflags "-X main.version=$(VERSION)" ./cmd/spice
	pwsh -NoProfile -Command "if ([System.Text.Encoding]::ASCII.GetString([System.IO.File]::ReadAllBytes('bin/Spice-console-lite.exe')).Contains('GOCSPX')) { Write-Error 'ERROR: Google OAuth secret leaked into bin/Spice-console-lite.exe!'; exit 1 }; Write-Host '[Lite] Built bin/Spice-console-lite.exe (verified zero Google OAuth secrets)'"

run-win-lite-sandbox: build-win-console-lite-dev
	@echo "Launching Spice Lite in an isolated fresh-install sandbox (%TEMP%/spice-lite-qa)..."
	pwsh -NoProfile -Command "$$qa = Join-Path $$env:TEMP 'spice-lite-qa'; Remove-Item -Recurse -Force $$qa -ErrorAction SilentlyContinue; New-Item -ItemType Directory -Force $$qa | Out-Null; $$env:APPDATA = $$qa; $$env:LOCALAPPDATA = $$qa; Write-Host \"[Sandbox] Isolated profile: $$qa\"; & '.\bin\Spice-console-lite.exe'"

build-linux-amd64-dev:
	GOOS=linux GOARCH=amd64 go build -o bin/Spice-amd64 -ldflags "$(LDFLAGS_COMMON)" ./cmd/spice

build-linux-arm64-dev:
	GOOS=linux GOARCH=arm64 go build -o bin/Spice-arm64 -ldflags "$(LDFLAGS_COMMON)" ./cmd/spice

build-darwin-amd64-dev:
	@echo "Building Go executable for darwin/amd64..."
	GOOS=darwin GOARCH=amd64 go build -o bin/Spice-darwin-amd64 -ldflags "$(LDFLAGS_COMMON)" ./cmd/spice

	@echo "Packaging Spice.app..."
	fyne package --os darwin --executable ./bin/Spice-darwin-amd64 --icon asset/icons/tray.png --name Spice --app-id com.dixieflatline76.spice

	@echo "Modifying Info.plist to set LSUIElement=true..."
	plutil -insert LSUIElement -bool true Spice.app/Contents/Info.plist

	@echo "Moving final Spice.app to ./bin/..."
	rm -rf ./bin/Spice.app && mv Spice.app ./bin/

build-darwin-arm64-dev:
	@echo "Building Go executable for darwin/arm64..."
	GOOS=darwin GOARCH=arm64 go build -o bin/Spice-darwin-arm64 -ldflags "$(LDFLAGS_COMMON)" ./cmd/spice

	@echo "Packaging Spice.app..."
	fyne package --os darwin --executable ./bin/Spice-darwin-arm64 --icon asset/icons/tray.png --name Spice --app-id com.dixieflatline76.spice

	@echo "Modifying Info.plist to set LSUIElement=true..."
	plutil -insert LSUIElement -bool true Spice.app/Contents/Info.plist

	@echo "Moving final Spice.app to ./bin/..."
	rm -rf ./bin/Spice.app && mv Spice.app ./bin/

build-darwin-lite-arm64-dev:
	@echo "Building Go executable for darwin/arm64 (Spice Lite dev - zero OAuth secrets)..."
	GOOS=darwin GOARCH=arm64 go build -tags lite -o bin/Spice-darwin-lite-arm64 -ldflags "-X main.version=$(VERSION)" ./cmd/spice
	@if strings bin/Spice-darwin-lite-arm64 | grep -q "GOCSPX"; then echo "ERROR: Google OAuth secret leaked into Spice Lite binary!" && exit 1; fi
	@echo "[Lite] Verified zero Google OAuth secrets in bin/Spice-darwin-lite-arm64."

	@echo "Cleaning previous Spice Lite.app bundle..."
	rm -rf "Spice Lite.app"
	@echo "Packaging Spice Lite.app (Lite dev)..."
	fyne package --os darwin --executable ./bin/Spice-darwin-lite-arm64 --icon asset/icons/tray.png --name "Spice Lite" --app-id com.dixieflatline76.spice

	@echo "Modifying Info.plist to set LSUIElement=true..."
	plutil -insert LSUIElement -bool true "Spice Lite.app/Contents/Info.plist"

	@echo "Moving final Spice Lite.app to ./bin/..."
	rm -rf "./bin/Spice Lite.app" && mv "Spice Lite.app" ./bin/

run-darwin-lite-sandbox: build-darwin-lite-arm64-dev
	@echo "Launching Spice Lite in an isolated fresh-install sandbox (/tmp/spice-lite-qa)..."
	rm -rf /tmp/spice-lite-qa && mkdir -p /tmp/spice-lite-qa
	HOME=/tmp/spice-lite-qa "./bin/Spice Lite.app/Contents/MacOS/Spice-darwin-lite-arm64"

# --- Other targets ---
lint:
	gofmt -w .
	go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0 run --timeout=10m ./...

security:
	go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0 run --timeout=10m --enable gosec --tests=false ./...

test:
	go test -short ./...

test-extended:
	go test ./...

test-coverage:
	go test -coverprofile=coverage.out ./...
	go tool cover -html=coverage.out -o coverage.html

update-patch-deps:
	go get -u=patch ./... 
	go mod tidy

update-minor-deps:
	go get -u ./...
	go mod tidy

list-updates:
	@echo "Checking for all available updates (including major)..."
	go list -m -u all
	@echo "Review the list above. Update major versions manually using 'go get module/vX@latest'."

# --- Main build targets ---
win-amd64: generate update-patch-deps check-i18n lint test build-win-amd64 build-win-console-amd64

win-amd64-dev: generate update-patch-deps lint test build-win-amd64-dev build-win-console-amd64-dev

linux-amd64: generate update-patch-deps check-i18n lint test build-linux-amd64

linux-amd64-dev: generate update-patch-deps lint test build-linux-amd64-dev

darwin-amd64: generate update-patch-deps check-i18n lint test build-darwin-amd64

darwin-amd64-dev: generate update-patch-deps lint test build-darwin-amd64-dev

darwin-arm64: generate update-patch-deps check-i18n lint test build-darwin-arm64

darwin-arm64-dev: generate update-patch-deps lint test build-darwin-arm64-dev

# --- Clean target (cross-platform) ---
clean:
ifeq ($(OS),Windows_NT)
	if exist bin rmdir /s /q bin
	if exist coverage* del /q coverage*
	if exist *.out del /q *.out
	if exist coverage.html del /q coverage.html
	-del /s /q asset\galleries\*.html >nul 2>&1
	-del /s /q asset\galleries\*.json >nul 2>&1
	if not exist asset\galleries\dummy mkdir asset\galleries\dummy
	type nul > asset\galleries\dummy\keep.html
else
	$(RM) -r bin coverage* *.out coverage.html asset/galleries/*/*.html asset/galleries/*/*.json asset/galleries/*.json
	mkdir -p asset/galleries/dummy
	touch asset/galleries/dummy/keep.html
endif
	go clean

# Combined coverage target
coverage:
	go test -v -coverprofile=coverage.out ./...
	@echo "Filtering coverage report..."
	@grep -v "cmd/util" coverage.out > coverage.filtered.out
	@move /Y coverage.filtered.out coverage.out
	go tool cover -html=coverage.out -o coverage.html
	go tool cover -func=coverage.out > docs/coverage_report.md
	@echo "Coverage report generated: coverage.html & docs/coverage_report.md"
	@echo "Summary:"
	@go tool cover -func=coverage.out

# Legacy aliases
test-coverage: coverage
coverage-report: coverage

# Define the command based on OS
# Default for Linux/macOS
CREATE_DIR_CMD := mkdir -p bin/util

# Override for Windows
ifeq ($(OS),Windows_NT)
  # Use cmd /c for native Windows commands. Use backslashes inside the cmd string for safety.
  CREATE_DIR_CMD := cmd /c "(if not exist bin mkdir bin) && (if not exist bin\util mkdir bin\util)"
endif

# Build rule for the version_bump utility
bin/util/version_bump: ./cmd/util/version_bump.go
	@echo "Building version_bump utility..."
	$(CREATE_DIR_CMD)
	go build -o $@ $<

build-version-bump: bin/util/version_bump
	@echo "version_bump utility is up-to-date."

# Bump rules, now depending on build-version-bump
bump-patch: build-version-bump
	@echo "Bumping patch version..."
	./bin/util/version_bump patch

bump-minor: build-version-bump
	@echo "Bumping minor version..."
	./bin/util/version_bump minor

bump-major: build-version-bump
	@echo "Bumping major version..."
	./bin/util/version_bump major

notarize-mac-arm64:
	@echo "Uploading DMG for notarization..."
	xcrun notarytool submit "dist/Spice-Lite-$(VERSION)-arm64.dmg" --keychain-profile "AC_PASSWORD" --wait
	@echo "Stapling notarization ticket to DMG..."
	xcrun stapler staple "dist/Spice-Lite-$(VERSION)-arm64.dmg"

.PHONY: build-win-amd64 build-win-console-amd64 build-win-arm64 build-linux-amd64 build-darwin-amd64 build-darwin-arm64 build-darwin-lite-arm64 build-msix build-msix-dev install-msix-dev build-win-amd64-dev build-win-console-amd64-dev build-win-lite-dev build-win-console-lite-dev run-win-lite-sandbox build-darwin-lite-arm64-dev run-darwin-lite-sandbox build-linux-amd64-dev gen-i18n check-i18n lint test test-extended update-patch-deps update-minor-deps list-updates win-amd64 win-amd64-dev linux-amd64 linux-amd64-dev darwin-amd64 darwin-amd64-dev darwin-arm64 darwin-arm64-dev clean build-version-bump bump-patch bump-minor bump-major notarize-mac-arm64 coverage

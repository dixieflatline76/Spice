---
name: spice-verification-and-coverage
description: >-
  Mandatory pre-completion verification workflow, make build/lint/security/test
  suite, hermetic dead-proxy race checks, and >= 90% statement coverage gate for
  Spice. Activate this skill before declaring any code modification task complete.
---

# Spice Verification & 90% Coverage Gate Skill

Never declare a code task complete based on targeted `go test` or `go build` invocations alone. Every code change in Spice must pass the full `make` verification suite and the **`>= 90%` coverage gate** as the **final** action before reporting completion.

---

## 1. Zero Post-Verification Edits Rule

- Run `gofmt -w` on modified `.go` files **before** running the verification suite — **never** run `gofmt -w` or edit any file after the suite passes.
- If **any** file is modified or formatted after verification, re-run the verification suite from step 1.
- Never place temporary `.go` scripts inside the repository tree (e.g., `<repo>/scratch/`), because `make lint`, `make security`, and `make test` scan `./...`. Store all scratch code and coverage profiles in `<artifactDir>/scratch/`.

---

## 2. Mandatory Full `make` Verification Suite

Execute these checks sequentially (do **not** run multiple `golangci-lint` invocations in parallel, as `golangci-lint` holds an exclusive process lock):

1. **i18n Parity (`12` Locales)**:
   ```powershell
   make check-i18n
   ```
2. **Full-Repository Lint (`golangci-lint`)**:
   ```powershell
   gofmt -l <modified_go_files>
   go run github.com/golangci/golangci-lint/cmd/golangci-lint@latest run --timeout=10m ./...
   ```
3. **Security Static Analysis (`gosec`)**:
   ```powershell
   make security
   ```
4. **Hermetic Dead-Proxy Full Test Suite (`./...`)**:
   ```powershell
   $env:HTTP_PROXY="http://127.0.0.1:1"
   $env:HTTPS_PROXY="http://127.0.0.1:1"
   $env:NO_PROXY="127.0.0.1,localhost"
   make test
   ```
5. **Race Detector on Modified Packages**:
   ```powershell
   go test -race <modified_packages>
   ```
   *(When Store build tags `msstore` or `appstore` are touched, also run `go test -race -tags msstore <modified_packages>` on Windows or `-tags appstore` on macOS.)*
6. **Production & Store Binary Packaging via `make`**:
   - **On Windows**:
     ```powershell
     make build-win-amd64
     make build-msix
     ```
     *(Or `make build-msix-dev` when local test-cert signing is configured.)*
   - **On macOS**:
     ```bash
     SKIP_EXTENSION_BUILD=1 make build-darwin-arm64
     SKIP_EXTENSION_BUILD=1 make build-darwin-appstore-arm64
     ```

---

## 3. Mandatory `>= 90%` Coverage Gate

Before finishing any feature, refactor, or bug fix:

1. **Measure Statement Coverage** (writing the profile outside the repo tree):
   ```powershell
   $cov = "<artifactDir>/scratch/coverage.out"
   $env:HTTP_PROXY="http://127.0.0.1:1"
   $env:HTTPS_PROXY="http://127.0.0.1:1"
   $env:NO_PROXY="127.0.1.1,127.0.0.1,localhost"
   go test -coverprofile="$cov" <modified_packages>
   go tool cover -func="$cov"
   ```
2. **Enforce the `90%` Threshold**:
   - **New & Modified Logic (`>= 90%` Patch Coverage)**: Every newly added or modified non-OS-syscall Go file and function must achieve **`>= 90%` statement coverage**. Keep Win32/WinRT COM and Darwin Objective-C CGO wrappers thin so all decision, state, and orchestration logic resides in pure, hermetic, `>= 90%`-tested Go functions.
   - **Package Non-Regression**: Never allow a package at or above `90%` coverage (e.g., `pkg/ui/setting`, `pkg/wallpaper/providers/favorites`) to drop below **`90.0%`**, and never regress package-level statement coverage on legacy packages (`pkg/wallpaper`, `ui`, providers) below their pre-change baseline.

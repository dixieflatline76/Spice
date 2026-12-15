package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestExpectedReleaseArtifacts_V3ExcludesWindowsExeAndInstaller(t *testing.T) {
	arts := expectedReleaseArtifacts("3.0.0")
	require.Len(t, arts, 3)

	names := make([]string, len(arts))
	for i, a := range arts {
		names[i] = a.BaseName
		assert.False(t, strings.HasSuffix(a.BaseName, ".exe"), "Public GitHub Release must not ship Windows .exe: %s", a.BaseName)
		assert.False(t, strings.HasSuffix(a.BaseName, ".msix"), "Public GitHub Release must not ship Windows .msix: %s", a.BaseName)
	}
	assert.Equal(t, []string{
		"Spice-Lite-3.0.0-macos-arm64.dmg",
		"Spice-Extension-3.0.0-chrome.zip",
		"Spice-Extension-3.0.0-firefox.zip",
	}, names)
}

func TestHashAndWriteChecksums_AndHomebrewCaskRender(t *testing.T) {
	tmp := t.TempDir()
	dmg := filepath.Join(tmp, "Spice-Lite-3.0.0-macos-arm64.dmg")
	chrome := filepath.Join(tmp, "Spice-Extension-3.0.0-chrome.zip")
	require.NoError(t, os.WriteFile(dmg, []byte("dmg-bytes"), 0o600))
	require.NoError(t, os.WriteFile(chrome, []byte("chrome-bytes"), 0o600))

	arts := []releaseArtifact{
		{Path: dmg, BaseName: filepath.Base(dmg)},
		{Path: chrome, BaseName: filepath.Base(chrome)},
	}
	checksumPath := filepath.Join(tmp, "checksums.txt")
	hashes, err := hashAndWriteChecksums(arts, checksumPath)
	require.NoError(t, err)
	assert.Len(t, hashes, 2)

	raw, err := os.ReadFile(checksumPath)
	require.NoError(t, err)
	assert.Contains(t, string(raw), "Spice-Lite-3.0.0-macos-arm64.dmg")
	assert.Contains(t, string(raw), "Spice-Extension-3.0.0-chrome.zip")

	// Missing artifact and unwritable destination return errors
	_, err = hashAndWriteChecksums([]releaseArtifact{{Path: filepath.Join(tmp, "missing.dmg"), BaseName: "missing.dmg"}}, checksumPath)
	assert.Error(t, err)
	_, err = hashAndWriteChecksums(arts, tmp)
	assert.Error(t, err)

	// Invalid template syntax and execution error return errors
	_, err = renderTemplate("{{.Unclosed", nil)
	assert.Error(t, err)
	_, err = renderTemplate("{{.Missing}}", struct{}{})
	assert.Error(t, err)

	// Homebrew Cask template renders cleanly with Spice Lite.app & Spice-Lite DMG URL
	cask, err := renderTemplate(homebrewCaskTmpl, struct {
		Version string
		DMGHash string
	}{"3.0.0", hashes["Spice-Lite-3.0.0-macos-arm64.dmg"]})
	require.NoError(t, err)
	assert.Contains(t, cask, `version "3.0.0"`)
	assert.Contains(t, cask, `Spice-Lite-#{version}-macos-#{arch}.dmg`)
	assert.Contains(t, cask, `app "Spice Lite.app"`)
	assert.Contains(t, cask, hashes["Spice-Lite-3.0.0-macos-arm64.dmg"])
}

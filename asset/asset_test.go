package asset

import (
	"bytes"
	"image"
	_ "image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAssetManager(t *testing.T) {
	am := NewManager()

	t.Run("GetImage", func(t *testing.T) {
		// Test loading an existing image
		img, err := am.GetImage("splash.png")
		assert.NoError(t, err)
		assert.NotNil(t, img)

		emblemImg, err := am.GetImage("focus_emblem.png")
		require.NoError(t, err)
		require.NotNil(t, emblemImg)
		assert.Equal(t, 1024, emblemImg.Bounds().Dx())
		assert.Equal(t, 1024, emblemImg.Bounds().Dy())

		// Test loading a non-existent image
		_, err = am.GetImage("non_existent.png")
		assert.Error(t, err)
	})

	t.Run("GetIcon", func(t *testing.T) {
		// Test loading an existing icon
		icon, err := am.GetIcon("tray.png")
		assert.NoError(t, err)
		assert.NotNil(t, icon)
		assert.Equal(t, "tray.png", icon.Name())
		assert.NotEmpty(t, icon.Content())

		// Test loading a non-existent icon
		_, err = am.GetIcon("non_existent.png")
		assert.Error(t, err)
	})

	t.Run("GetIconImage", func(t *testing.T) {
		trayImg, err := am.GetIconImage("tray.png")
		require.NoError(t, err)
		require.NotNil(t, trayImg)
		assert.Greater(t, trayImg.Bounds().Dx(), 0)

		focusIcon, err := am.GetIconImage("focus.png")
		require.NoError(t, err)
		require.NotNil(t, focusIcon)
		assert.Equal(t, 64, focusIcon.Bounds().Dx())
		assert.Equal(t, 64, focusIcon.Bounds().Dy())

		_, err = am.GetIconImage("")
		assert.Error(t, err)

		_, err = am.GetIconImage("non_existent.png")
		assert.Error(t, err)
	})

	t.Run("GetText", func(t *testing.T) {
		// Test loading an existing text file
		text, err := am.GetText("eula.txt")
		assert.NoError(t, err)
		assert.NotEmpty(t, text)

		// Test loading a non-existent text file
		_, err = am.GetText("non_existent.txt")
		assert.Error(t, err)
	})
}

func TestTrayIcons_BoundedDimensionsAndSize(t *testing.T) {
	entries, err := os.ReadDir("icons")
	require.NoError(t, err)
	require.NotEmpty(t, entries)

	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".png" {
			continue
		}
		data, err := os.ReadFile(filepath.Join("icons", e.Name()))
		require.NoError(t, err, "icon %s", e.Name())
		assert.LessOrEqual(t, len(data), 64*1024, "tray icon %s must stay small to avoid multi-second Win32 SetSystemTrayMenu stalls", e.Name())

		cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
		require.NoError(t, err, "decode icon %s", e.Name())
		assert.LessOrEqual(t, cfg.Width, 256, "tray icon %s width", e.Name())
		assert.LessOrEqual(t, cfg.Height, 256, "tray icon %s height", e.Name())
	}
}

//go:build windows
// +build windows

package wallpaper

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dixieflatline76/Spice/v3/config"
)

func TestMSIXStagingPaths(t *testing.T) {
	// Setup temp directories for testing staging
	tmpDir, err := os.MkdirTemp("", "spice_msix_test_*")
	require.NoError(t, err)
	defer os.RemoveAll(tmpDir)

	picStaging := filepath.Join(tmpDir, "Pictures", "SpiceWallpapers")
	docStaging := filepath.Join(tmpDir, "Documents", "Spice")

	// Save original vars and restore after test
	origFamily := msixPackageFamilyName
	origPicStaging := msixPictureStaging
	origDocStaging := msixDocumentStaging

	defer func() {
		msixPackageFamilyName = origFamily
		msixPictureStaging = origPicStaging
		msixDocumentStaging = origDocStaging
	}()

	t.Run("Non-MSIX environment returns original paths unchanged", func(t *testing.T) {
		msixPackageFamilyName = ""
		msixPictureStaging = ""
		msixDocumentStaging = ""

		samplePath := filepath.Join(tmpDir, "sample.jpg")
		assert.Equal(t, samplePath, resolveMSIXPicturePath(samplePath))
		assert.Equal(t, samplePath, resolveMSIXDocumentPath(samplePath))
		assert.Equal(t, samplePath, resolveMSIXWallpaperPath(samplePath, 0))
	})

	t.Run("MSIX environment stages pictures and documents to distinct locations preserving relative structure", func(t *testing.T) {
		msixPackageFamilyName = "TestPackage_123"
		msixPictureStaging = picStaging
		msixDocumentStaging = docStaging

		// Create source file inside working dir
		workingDir := config.GetWorkingDir()
		require.NoError(t, os.MkdirAll(filepath.Join(workingDir, "cache", "metmuseum"), 0755))

		srcPic := filepath.Join(workingDir, "sample_wallpaper.jpg")
		srcDoc := filepath.Join(workingDir, "cache", "metmuseum", "american_art.html")

		require.NoError(t, os.WriteFile(srcPic, []byte("fake image data"), 0600))
		require.NoError(t, os.WriteFile(srcDoc, []byte("<html>fake gallery</html>"), 0600))
		defer os.Remove(srcPic)
		defer os.Remove(srcDoc)

		// Test Picture Staging
		stagedPic := resolveMSIXPicturePath(srcPic)
		expectedPic := filepath.Join(picStaging, "sample_wallpaper.jpg")
		assert.Equal(t, expectedPic, stagedPic)
		assert.FileExists(t, stagedPic)

		// Test Document Staging with subfolder structure
		stagedDoc := resolveMSIXDocumentPath(srcDoc)
		expectedDoc := filepath.Join(docStaging, "cache", "metmuseum", "american_art.html")
		assert.Equal(t, expectedDoc, stagedDoc)
		assert.FileExists(t, stagedDoc)
	})

	t.Run("Per-monitor A/B ping-pong slots isolate 3+ monitors, preserve paused displays, stay under MAX_PATH, and sweep legacy files", func(t *testing.T) {
		resetMSIXStagingStateForTest()
		pingPongDir := filepath.Join(tmpDir, "Pictures", "SpiceWallpapersPingPong")
		require.NoError(t, os.MkdirAll(pingPongDir, 0755))

		msixPackageFamilyName = "TestPackage_123"
		msixPictureStaging = pingPongDir
		msixDocumentStaging = docStaging

		// Seed legacy accumulated files and stale .tmp files
		legacy1 := filepath.Join(pingPongDir, "Wallhaven_old_1.jpg")
		legacy2 := filepath.Join(pingPongDir, "Pexels_old_2.jpeg")
		staleTmp := filepath.Join(pingPongDir, "Wallhaven_old_1.jpg.tmp")
		require.NoError(t, os.WriteFile(legacy1, []byte("legacy1"), 0600))
		require.NoError(t, os.WriteFile(legacy2, []byte("legacy2"), 0600))
		require.NoError(t, os.WriteFile(staleTmp, []byte("tmp"), 0600))

		srcDir := filepath.Join(tmpDir, "fitted")
		require.NoError(t, os.MkdirAll(filepath.Join(srcDir, "3440x1440"), 0755))
		require.NoError(t, os.MkdirAll(filepath.Join(srcDir, "1600x2560"), 0755))
		require.NoError(t, os.MkdirAll(filepath.Join(srcDir, "2560x1440"), 0755))

		longID := "GooglePhotos_LocalFolder_e40951a1-f9ce-4b4f-afc3-67ad0b5cd859_010_PXL_20261128_112548955_extra_long_identifier_for_max_path_guard"
		m0Img1 := filepath.Join(srcDir, "3440x1440", longID+".jpg")
		m0Img2 := filepath.Join(srcDir, "3440x1440", "Wallhaven_2.png")
		m0Img3 := filepath.Join(srcDir, "3440x1440", "Wallhaven_3.jpg")
		m1Paused := filepath.Join(srcDir, "1600x2560", "MetMuseum_Paused.jpg")

		require.NoError(t, os.WriteFile(m0Img1, []byte("m0-first-jpg"), 0600))
		require.NoError(t, os.WriteFile(m0Img2, []byte("m0-second-png"), 0600))
		require.NoError(t, os.WriteFile(m0Img3, []byte("m0-third-jpg"), 0600))
		require.NoError(t, os.WriteFile(m1Paused, []byte("m1-paused-masterpiece"), 0600))

		// Monitor 0 alternates slot a -> slot b -> slot a
		s0a := resolveMSIXWallpaperPath(m0Img1, 0)
		s0b := resolveMSIXWallpaperPath(m0Img2, 0)
		assert.NotEqual(t, s0a, s0b, "Consecutive rotations on Monitor 0 must alternate A/B slot paths")
		assert.Contains(t, filepath.Base(s0a), "monitor_0_")
		assert.Contains(t, filepath.Base(s0b), "monitor_0_")
		assert.Less(t, len(s0a), 180, "A/B slot path must stay compact and immune to MAX_PATH even for 130+ char image IDs")

		// Monitor 1 sets one wallpaper and then stays paused
		s1Paused := resolveMSIXWallpaperPath(m1Paused, 1)
		assert.Contains(t, filepath.Base(s1Paused), "monitor_1_")

		// Monitor 2 (3rd display) rotates 40 times across .jpg and .png
		for i := 0; i < 40; i++ {
			ext := ".jpg"
			if i%2 == 1 {
				ext = ".png"
			}
			src2 := filepath.Join(srcDir, "2560x1440", "rot_"+ext)
			require.NoError(t, os.WriteFile(src2, []byte("m2-frame"), 0600))
			s2 := resolveMSIXWallpaperPath(src2, 2)
			assert.Contains(t, filepath.Base(s2), "monitor_2_")
		}

		// Monitor 0 rotates a 3rd time (reusing slot a with .jpg)
		s0a2 := resolveMSIXWallpaperPath(m0Img3, 0)
		assert.Equal(t, filepath.Base(s0a), filepath.Base(s0a2), "3rd rotation on Monitor 0 must reuse slot A")

		// Paused Monitor 1's active wallpaper must remain untouched with exact bytes
		pausedBytes, err := os.ReadFile(s1Paused)
		require.NoError(t, err, "Paused Monitor 1 staged file must never be evicted by Monitor 0/2 rotations")
		assert.Equal(t, "m1-paused-masterpiece", string(pausedBytes))

		// Legacy sweep runs asynchronously via sync.Once; wait briefly and verify total files <= 6 (2 * 3 monitors)
		assert.Eventually(t, func() bool {
			_, err1 := os.Stat(legacy1)
			_, err2 := os.Stat(legacy2)
			_, errTmp := os.Stat(staleTmp)
			return os.IsNotExist(err1) && os.IsNotExist(err2) && os.IsNotExist(errTmp)
		}, 2*time.Second, 20*time.Millisecond, "One-time legacy sweep must delete old accumulated wallpapers and .tmp files")

		entries, err := os.ReadDir(pingPongDir)
		require.NoError(t, err)
		assert.LessOrEqual(t, len(entries), 6, "3 monitors must keep at most 2*3 = 6 staged slot files on disk")

		// Lossless PNG slot upgrade & extensionless fallback to .png
		oldSlotJPG := filepath.Join(pingPongDir, "monitor_7_a.jpg")
		require.NoError(t, os.WriteFile(oldSlotJPG, []byte("legacy-jpg"), 0600))
		noExtPNG := filepath.Join(srcDir, "3440x1440", "extensionless_png_derivative")
		require.NoError(t, os.WriteFile(noExtPNG, []byte("\x89PNG\r\n\x1a\n"), 0600))
		stagedNoExt := resolveMSIXWallpaperPath(noExtPNG, 7)
		assert.Equal(t, filepath.Join(pingPongDir, "monitor_7_a.png"), stagedNoExt)
		_, oldJPGStat := os.Stat(oldSlotJPG)
		assert.True(t, os.IsNotExist(oldJPGStat), "Upgrading slot monitor_7_a to .png must remove old monitor_7_a.jpg")

		missingSrc := filepath.Join(srcDir, "does_not_exist.png")
		assert.Equal(t, missingSrc, resolveMSIXWallpaperPath(missingSrc, 7))

		// MkdirAll error branch when staging path collides with a regular file
		blockedStagingFile := filepath.Join(tmpDir, "file_not_dir")
		require.NoError(t, os.WriteFile(blockedStagingFile, []byte("x"), 0600))
		msixPictureStaging = blockedStagingFile
		assert.Equal(t, noExtPNG, resolveMSIXWallpaperPath(noExtPNG, 8))
	})
}

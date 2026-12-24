//go:build windows
// +build windows

package wallpaper

import (
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"github.com/dixieflatline76/Spice/v3/config"
)

var (
	modKernel32                     = syscall.NewLazyDLL("kernel32.dll")
	procGetCurrentPackageFamilyName = modKernel32.NewProc("GetCurrentPackageFamilyName")
)

const (
	appmodelErrorNoPackage = 15700
)

// msixPackageFamilyName holds the cached package family name.
// Empty string means "not running in MSIX" (or detection failed).
var msixPackageFamilyName string

// Staging directories outside the MSIX container boundary.
var (
	msixPictureStaging  string // %USERPROFILE%\Pictures\SpiceWallpapers
	msixDocumentStaging string // %USERPROFILE%\Documents\Spice
	msixMonitorSlots    sync.Map
	msixLegacySweepOnce sync.Once
)

var knownWallpaperExts = []string{".jpg", ".jpeg", ".png", ".bmp", ".webp"}

func init() {
	msixPackageFamilyName = detectMSIXFamilyName()
	if msixPackageFamilyName != "" {
		home, err := os.UserHomeDir()
		if err == nil {
			msixPictureStaging = filepath.Join(home, "Pictures", "SpiceWallpapers")
			_ = os.MkdirAll(msixPictureStaging, 0755)

			msixDocumentStaging = filepath.Join(home, "Documents", "Spice")
			_ = os.MkdirAll(msixDocumentStaging, 0755)
		}
		log.Printf("MSIX: Running in package %s", msixPackageFamilyName)
		log.Printf("MSIX: Picture staging dir: %s", msixPictureStaging)
		log.Printf("MSIX: Document staging dir: %s", msixDocumentStaging)
	}
}

// detectMSIXFamilyName calls GetCurrentPackageFamilyName to determine
// if this process is running inside an MSIX/AppX container. Returns the
// package family name, or "" if not packaged.
func detectMSIXFamilyName() string {
	var length uint32
	r, _, _ := procGetCurrentPackageFamilyName.Call(
		uintptr(unsafe.Pointer(&length)),
		0,
	)

	if r == appmodelErrorNoPackage {
		return ""
	}

	if length == 0 {
		return ""
	}

	buf := make([]uint16, length)
	r, _, _ = procGetCurrentPackageFamilyName.Call(
		uintptr(unsafe.Pointer(&length)),
		uintptr(unsafe.Pointer(&buf[0])),
	)
	if r != 0 {
		return ""
	}

	return syscall.UTF16ToString(buf)
}

// resolveMSIXPicturePath ensures image/wallpaper files are accessible by explorer.exe or Windows APIs
// outside the MSIX container by staging them into %USERPROFILE%\Pictures\SpiceWallpapers.
func resolveMSIXPicturePath(imagePath string) string {
	return resolveMSIXStagedPath(imagePath, msixPictureStaging, true)
}

// resolveMSIXWallpaperPath stages a wallpaper derivative into a fixed per-monitor
// alternating A/B slot (monitor_<ID>_a.<ext> <-> monitor_<ID>_b.<ext>, preserving .png
// for lossless masters and defaulting extensionless fallbacks to .png) so:
//   - N monitors stage concurrently with zero cross-monitor lock or file collision,
//   - Paused monitors retain their active slot untouched across thousands of rotations on other displays,
//   - Staged paths remain ~55 chars (immune to Win32 MAX_PATH 260), and
//   - Disk usage stays bounded at <= 2*N files forever without periodic directory scans.
func resolveMSIXWallpaperPath(imagePath string, monitorID int) string {
	if msixPackageFamilyName == "" || msixPictureStaging == "" {
		return imagePath
	}

	if _, err := os.Stat(imagePath); err != nil {
		log.Printf("MSIX: Source wallpaper does not exist: %s", imagePath)
		return imagePath
	}

	if err := os.MkdirAll(msixPictureStaging, 0755); err != nil {
		log.Printf("MSIX: Failed to create wallpaper staging dir %s: %v", msixPictureStaging, err)
		return imagePath
	}

	stagingDir := msixPictureStaging
	msixLegacySweepOnce.Do(func() {
		go cleanupLegacyMSIXWallpapers(stagingDir)
	})

	actual, _ := msixMonitorSlots.LoadOrStore(monitorID, &atomic.Uint64{})
	seq := actual.(*atomic.Uint64).Add(1)
	slot := "b"
	if seq&1 == 1 {
		slot = "a"
	}

	ext := strings.ToLower(filepath.Ext(imagePath))
	if ext == "" {
		ext = DerivativeExt
	}
	slotBase := fmt.Sprintf("monitor_%d_%s", monitorID, slot)
	stagedPath := filepath.Join(stagingDir, slotBase+ext)

	if err := copyFile(imagePath, stagedPath); err != nil {
		log.Printf("MSIX: Failed to stage wallpaper %s -> %s: %v", imagePath, stagedPath, err)
		return imagePath
	}

	// Remove any previous file on this exact (monitorID, slot) that had a different image extension.
	for _, candidateExt := range knownWallpaperExts {
		if candidateExt != ext {
			_ = os.Remove(filepath.Join(stagingDir, slotBase+candidateExt))
		}
	}

	return stagedPath
}

func cleanupLegacyMSIXWallpapers(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	now := time.Now()
	removed := 0
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if strings.HasPrefix(name, "monitor_") && !strings.HasSuffix(name, ".tmp") {
			continue
		}
		if strings.HasPrefix(name, ".spice_stage_") {
			if info, infoErr := e.Info(); infoErr == nil && now.Sub(info.ModTime()) < 5*time.Minute {
				continue
			}
		}
		if os.Remove(filepath.Join(dir, name)) == nil {
			removed++
		}
	}
	if removed > 0 {
		log.Printf("MSIX: Cleaned up %d legacy staged wallpaper file(s) from %s", removed, dir)
	}
}

func resetMSIXStagingStateForTest() {
	msixMonitorSlots = sync.Map{}
	msixLegacySweepOnce = sync.Once{}
}

// resolveMSIXDocumentPath ensures HTML/document files are accessible by external applications (e.g. web browsers)
// outside the MSIX container by staging them into %USERPROFILE%\Documents\Spice.
func resolveMSIXDocumentPath(docPath string) string {
	return resolveMSIXStagedPath(docPath, msixDocumentStaging, false)
}

// resolveMSIXStagedPath performs the generic staging copy logic relative to baseStagingDir.
func resolveMSIXStagedPath(srcPath, baseStagingDir string, flat bool) string {
	if msixPackageFamilyName == "" || baseStagingDir == "" {
		return srcPath // Not in MSIX, nothing to do
	}

	// Verify the source file exists before copying
	if _, err := os.Stat(srcPath); err != nil {
		log.Printf("MSIX: Source file does not exist: %s", srcPath)
		return srcPath
	}

	// Preserve directory structure relative to WorkingDir if applicable
	var stagedPath string
	if flat {
		stagedPath = filepath.Join(baseStagingDir, filepath.Base(srcPath))
	} else {
		workingDir := config.GetWorkingDir()
		cleanSrc := filepath.Clean(srcPath)
		cleanWork := filepath.Clean(workingDir)
		if strings.HasPrefix(cleanSrc, cleanWork) {
			relPath, err := filepath.Rel(cleanWork, cleanSrc)
			if err == nil {
				stagedPath = filepath.Join(baseStagingDir, relPath)
			} else {
				stagedPath = filepath.Join(baseStagingDir, filepath.Base(srcPath))
			}
		} else {
			stagedPath = filepath.Join(baseStagingDir, filepath.Base(srcPath))
		}
	}

	// Ensure destination directory exists
	if err := os.MkdirAll(filepath.Dir(stagedPath), 0755); err != nil {
		log.Printf("MSIX: Failed to create parent directory for %s: %v", stagedPath, err)
		return srcPath
	}

	// Skip if already staged and same size
	srcInfo, _ := os.Stat(srcPath)
	if dstInfo, err := os.Stat(stagedPath); err == nil {
		if srcInfo != nil && dstInfo.Size() == srcInfo.Size() {
			return stagedPath
		}
	}

	if err := copyFile(srcPath, stagedPath); err != nil {
		log.Printf("MSIX: Failed to stage file %s -> %s: %v", srcPath, stagedPath, err)
		return srcPath
	}

	return stagedPath
}

// copyFile copies src to dst atomically using a unique temp file + rename.
func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return fmt.Errorf("open source: %w", err)
	}
	defer in.Close()

	out, err := os.CreateTemp(filepath.Dir(dst), ".spice_stage_*")
	if err != nil {
		return fmt.Errorf("create temp: %w", err)
	}
	tmp := out.Name()

	_, err = io.Copy(out, in)
	closeErr := out.Close()
	if err != nil {
		os.Remove(tmp)
		return fmt.Errorf("copy: %w", err)
	}
	if closeErr != nil {
		os.Remove(tmp)
		return fmt.Errorf("close: %w", closeErr)
	}

	if err := os.Rename(tmp, dst); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("rename: %w", err)
	}

	return nil
}

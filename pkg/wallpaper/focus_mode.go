package wallpaper

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"
	"os"
	"path/filepath"
	"sync"

	"github.com/disintegration/imaging"
	"github.com/dixieflatline76/Spice/v3/asset"
	"github.com/dixieflatline76/Spice/v3/pkg/i18n"
	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/dixieflatline76/Spice/v3/util/log"
)

// FocusModeDir is the subdirectory under the wallpaper downloads folder storing
// pre-rendered, resolution-matched Focus Mode PNG canvases.
// Placing Focus Mode assets in their own directory keeps them out of ImageStore
// and immune to FileManager.CleanupOrphans / Store.Wipe.
const FocusModeDir = "focus_mode"

// focusModeBackgroundColor is a neutral, understated architectural slate gray (#2E3034).
var focusModeBackgroundColor = color.NRGBA{R: 46, G: 48, B: 52, A: 255}

var (
	focusEmblemOnce sync.Once
	focusEmblemImg  image.Image
	focusFileMu     sync.Mutex
)

func loadFocusModeEmblem() image.Image {
	focusEmblemOnce.Do(func() {
		img, _ := asset.NewManager().GetImage("focus_emblem.png")
		focusEmblemImg = img
	})
	return focusEmblemImg
}

func renderFocusModeCanvas(width, height int, emblemImg image.Image) *image.NRGBA {
	canvas := image.NewNRGBA(image.Rect(0, 0, width, height))
	draw.Draw(canvas, canvas.Bounds(), &image.Uniform{C: focusModeBackgroundColor}, image.Point{}, draw.Src)

	if emblemImg != nil {
		minDim := min(width, height)
		// Downscale from 1024x1024 pure-vector emblem (~12.5% of short display edge; never upscaled).
		targetDim := min(1024, max(28, int(math.Round(float64(minDim)*0.125))))
		scaled := imaging.Resize(emblemImg, targetDim, targetDim, imaging.Lanczos)
		eb := scaled.Bounds()
		ox := (width - eb.Dx()) / 2
		oy := (height - eb.Dy()) / 2
		draw.Draw(canvas, image.Rect(ox, oy, ox+eb.Dx(), oy+eb.Dy()), scaled, eb.Min, draw.Over)
	}

	return canvas
}

func ensureFocusModeImageFile(fm *FileManager, width, height int) (string, error) {
	if fm == nil || width <= 0 || height <= 0 {
		return "", fmt.Errorf("invalid focus mode dimensions (%dx%d) or file manager", width, height)
	}

	targetPath := filepath.Join(fm.GetDownloadDir(), FocusModeDir, fmt.Sprintf("focus_%dx%d.png", width, height))
	if info, err := os.Stat(targetPath); err == nil && !info.IsDir() && info.Size() > 0 {
		return targetPath, nil
	}

	focusFileMu.Lock()
	defer focusFileMu.Unlock()

	if info, err := os.Stat(targetPath); err == nil && !info.IsDir() && info.Size() > 0 {
		return targetPath, nil
	}

	if err := os.MkdirAll(filepath.Dir(targetPath), 0750); err != nil {
		return "", fmt.Errorf("creating focus mode directory: %w", err)
	}

	canvas := renderFocusModeCanvas(width, height, loadFocusModeEmblem())
	if err := saveImageAtomic(context.Background(), canvas, targetPath); err != nil {
		return "", fmt.Errorf("saving focus mode wallpaper: %w", err)
	}
	return targetPath, nil
}

func (wp *Plugin) editionPolicy() EditionPolicy {
	if wp == nil || wp.cfg == nil {
		return DefaultEditionPolicy()
	}
	return wp.cfg.GetEditionPolicy()
}

// IsFrameToggleShortcutAllowed reports whether the per-display virtual frame toggle hotkey is enabled in this edition.
func (wp *Plugin) IsFrameToggleShortcutAllowed() bool {
	return wp.editionPolicy().IsFrameToggleShortcutAllowed()
}

// IsFocusModeAllowed reports whether Focus Mode is enabled in this edition.
func (wp *Plugin) IsFocusModeAllowed() bool {
	return wp.editionPolicy().IsFocusModeAllowed()
}

// IsFocusModeActive reports whether Focus Mode is currently active across connected displays.
func (wp *Plugin) IsFocusModeActive() bool {
	return wp != nil && wp.focusModeActive.Load()
}

// PrewarmFocusModeWallpapers pre-renders and caches Focus Mode PNG files on disk for all active
// monitor resolutions so that entering Focus Mode swaps every display in < 15ms.
func (wp *Plugin) PrewarmFocusModeWallpapers() {
	if wp == nil || !wp.IsFocusModeAllowed() || wp.fm == nil {
		return
	}

	type dim struct{ w, h int }
	seen := make(map[dim]bool)
	var targets []dim

	wp.monMu.RLock()
	for _, mc := range wp.Monitors {
		mc.mu.RLock()
		d := dim{w: mc.Monitor.Rect.Dx(), h: mc.Monitor.Rect.Dy()}
		mc.mu.RUnlock()
		if d.w > 0 && d.h > 0 && !seen[d] {
			seen[d] = true
			targets = append(targets, d)
		}
	}
	wp.monMu.RUnlock()

	if len(targets) == 0 && wp.os != nil {
		if mons, err := wp.os.GetMonitors(); err == nil {
			for _, m := range mons {
				d := dim{w: m.Rect.Dx(), h: m.Rect.Dy()}
				if d.w > 0 && d.h > 0 && !seen[d] {
					seen[d] = true
					targets = append(targets, d)
				}
			}
		}
	}

	for _, d := range targets {
		if wp.fm.closing.Load() {
			return
		}
		if _, err := ensureFocusModeImageFile(wp.fm, d.w, d.h); err != nil {
			log.Printf("[FocusMode] Warning: failed to pre-warm %dx%d canvas: %v", d.w, d.h, err)
		}
	}
}

func (wp *Plugin) asyncPrewarmFocusModeWallpapers() {
	if wp == nil || !wp.IsFocusModeAllowed() || wp.fm == nil || wp.fm.closing.Load() {
		return
	}
	wp.fm.wg.Add(1)
	go func() {
		defer wp.fm.wg.Done()
		wp.PrewarmFocusModeWallpapers()
	}()
}

// SetFocusMode enters or exits Focus Mode across all connected monitor actors without mutating
// saved per-monitor pause states or emitting any OS toast notification.
func (wp *Plugin) SetFocusMode(enabled bool) error {
	if !wp.IsFocusModeAllowed() {
		return ErrEditionLimit
	}

	wp.focusModeActive.Store(enabled)

	cmd := CmdFocusModeOff
	if enabled {
		cmd = CmdFocusModeOn
	}
	wp.dispatch(-1, cmd)

	if wp.manager != nil {
		wp.manager.RebuildTrayMenu()
	}
	return nil
}

// ToggleFocusMode toggles Focus Mode on or off in Spice Full Edition.
func (wp *Plugin) ToggleFocusMode() error {
	if !wp.IsFocusModeAllowed() {
		return ErrEditionLimit
	}
	return wp.SetFocusMode(!wp.IsFocusModeActive())
}

// ToggleVirtualFrame toggles the Virtual Museum Frame on or off for the targeted display's
// current wallpaper (Alt + [1-9] + F / Cmd + [1-9] + F), honoring Smart Fit compatibility
// rules (lockFrame) so images that require framing cannot be aggressively distorted or upscaled.
func (wp *Plugin) ToggleVirtualFrame(monitorID int) string {
	if !wp.IsFrameToggleShortcutAllowed() || wp.IsFocusModeActive() {
		return ""
	}
	if wp.cfg != nil && wp.cfg.GetSmartFitMode() == SmartFitOff {
		return i18n.T("Enable Smart Fit to use Virtual Framing")
	}

	wp.monMu.RLock()
	mc, ok := wp.Monitors[monitorID]
	wp.monMu.RUnlock()
	if !ok || mc == nil {
		return ""
	}

	mc.mu.RLock()
	monW, monH := mc.Monitor.Rect.Dx(), mc.Monitor.Rect.Dy()
	imgID := mc.State.CurrentImage.ID
	imgW, imgH := mc.State.CurrentImage.Width, mc.State.CurrentImage.Height
	resKey := fmt.Sprintf("%dx%d", monW, monH)
	opts := mc.State.CurrentImage.GetTuning(resKey)
	autoFramed := mc.State.CurrentImage.ProcessingFlags["VirtualFramed:"+resKey]
	mc.mu.RUnlock()

	if imgID == "" || monW <= 0 || monH <= 0 {
		return ""
	}

	currentlyFramed := opts.FrameOverride == provider.FrameOverrideForceOn ||
		(opts.FrameOverride == provider.FrameOverrideInherit && autoFramed)

	if currentlyFramed {
		if wp.imgProcessor != nil {
			if err := wp.imgProcessor.CheckCompatibility(imgW, imgH, monW, monH); err != nil {
				return i18n.Tf("Display {{.ID}}: Frame Required (Aspect Ratio)", map[string]any{"ID": monitorID + 1})
			}
		}
		opts.FrameOverride = provider.FrameOverrideForceOff
		wp.SetTuningOptions(monitorID, opts)
		return i18n.Tf("Display {{.ID}}: Virtual Frame Off", map[string]any{"ID": monitorID + 1})
	}

	opts.FrameOverride = provider.FrameOverrideForceOn
	wp.SetTuningOptions(monitorID, opts)
	return i18n.Tf("Display {{.ID}}: Virtual Frame On", map[string]any{"ID": monitorID + 1})
}

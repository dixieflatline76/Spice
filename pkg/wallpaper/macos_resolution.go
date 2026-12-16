package wallpaper

import "math"

// resolveMacOSMonitorPixels resolves the target wallpaper pixel dimensions for a macOS display.
//
// macOS HiDPI ("Retina") scaled presets such as "More Space" (e.g. 1800x1169 @ 2x -> 3600x2338
// on a 3024x1964 MacBook Pro) or a 4K display set to "Looks like 2560x1440" (5120x2880 @ 2x
// on a 3840x2160 panel) report an oversampled backing framebuffer via NSScreen.frame * scale.
// Passing that oversampled framebuffer into SmartFit's Never-Upscale gate rejects genuine 4K
// wallpapers on 4K/Retina panels and bloats fitted derivatives.
//
// When HiDPI scaling is active (scale > 1.0) and CoreGraphics reports the panel's native physical
// pixel mode (nativeW x nativeH):
//   - If the active backing mode matches the physical panel's aspect ratio (within 2%), we target
//     the panel's native physical resolution (orientation-aligned for rotated displays).
//   - If the user selected a different-aspect HiDPI mode (e.g. a 16:10 notchless mode on a notched
//     MacBook Pro or a letterboxed mode), we preserve the active aspect ratio while clamping
//     oversampled backing dimensions so they never exceed the physical panel.
//
// Non-HiDPI (scale <= 1.0) and virtual/Sidecar displays without a native mode fall back directly
// to backingW x backingH. Monitor.Bounds (logical points for UI window sizing/placement) is
// completely unaffected by this calculation.
func resolveMacOSMonitorPixels(backingW, backingH, nativeW, nativeH int, scale float64) (int, int) {
	if backingW <= 0 || backingH <= 0 {
		return 0, 0
	}
	if nativeW <= 0 || nativeH <= 0 || scale <= 1.0 {
		return backingW, backingH
	}

	// Align native hardware panel dimensions to the active display orientation (e.g. 90/270 deg rotation).
	if (nativeW > nativeH) != (backingW > backingH) {
		nativeW, nativeH = nativeH, nativeW
	}

	backingAspect := float64(backingW) / float64(backingH)
	nativeAspect := float64(nativeW) / float64(nativeH)
	aspectDiff := math.Abs(backingAspect-nativeAspect) / math.Max(backingAspect, nativeAspect)
	if aspectDiff <= 0.02 {
		return nativeW, nativeH
	}

	// Different-aspect HiDPI mode (e.g. notchless 16:10 or letterboxed): preserve active aspect,
	// only clamping downward if the virtual backing store exceeds the physical panel.
	if backingW <= nativeW && backingH <= nativeH {
		return backingW, backingH
	}
	fitScale := math.Min(float64(nativeW)/float64(backingW), float64(nativeH)/float64(backingH))
	return max(1, int(math.Round(float64(backingW)*fitScale))), max(1, int(math.Round(float64(backingH)*fitScale)))
}

package wallpaper

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"
	"strings"

	"github.com/disintegration/imaging"
	"github.com/dixieflatline76/Spice/v2/pkg/provider"
	"github.com/dixieflatline76/Spice/v2/util/log"
)

// ErrRequiresVirtualFraming is returned when an image is mathematically incompatible
// with the monitor dimensions, but it can be rescued by the Virtual Framer.
var ErrRequiresVirtualFraming = errors.New("incompatible but rescued by virtual framer")

type FrameStyle int

const (
	FrameStyleWhite FrameStyle = iota
	FrameStyleBlack
	FrameStyleWood
	FrameStyleGold
)

// VirtualFramer is a Decorator for ImageProcessor that dynamically adds
// virtual gallery frames to art pieces that don't fit the monitor aspect ratio.
type VirtualFramer struct {
	next ImageProcessor
	cfg  *Config
}

// NewVirtualFramer creates a new VirtualFramer decorator.
func NewVirtualFramer(next ImageProcessor, cfg *Config) *VirtualFramer {
	return &VirtualFramer{
		next: next,
		cfg:  cfg,
	}
}

// DecodeImage delegates to the underlying processor
func (v *VirtualFramer) DecodeImage(ctx context.Context, imgBytes []byte, contentType string) (image.Image, string, error) {
	return v.next.DecodeImage(ctx, imgBytes, contentType)
}

// EncodeImage delegates to the underlying processor
func (v *VirtualFramer) EncodeImage(ctx context.Context, img image.Image, contentType string) ([]byte, error) {
	return v.next.EncodeImage(ctx, img, contentType)
}

// framingOrientationSign classifies display/artwork orientation with a ±5% physical-canvas square
// deadband so scanned square artworks (e.g. 3600x3636 or 4543x4678 = 0.97:1) remain square-neutral
// for Balanced framing on 16:9 / 10:16 displays, while horizontal landscapes (>1.05:1, e.g. 6:5 & 5:4)
// never leak onto vertical portrait monitors (and vice versa).
func framingOrientationSign(w, h int) int {
	aspect := float64(w) / float64(h)
	if aspect > 1.05 {
		return 1
	}
	if aspect < (1.0 / 1.05) {
		return -1
	}
	return 0
}

func canRescueWithFraming(mode VirtualFramingMode, tuning TuningConfig, imgWidth, imgHeight, targetWidth, targetHeight int) bool {
	if imgWidth <= 0 || imgHeight <= 0 || targetWidth <= 0 || targetHeight <= 0 {
		return false
	}
	shapeFit := calculateShapeFit(imgWidth, imgHeight, targetWidth, targetHeight)
	switch mode {
	case FramingOff:
		return false
	case FramingBalanced:
		if framingOrientationSign(imgWidth, imgHeight)*framingOrientationSign(targetWidth, targetHeight) < 0 {
			return false
		}
		return shapeFit >= tuning.effectiveBalancedFramingMinShapeFit()
	case FramingAggressive:
		return shapeFit >= tuning.effectiveAggressiveFramingMinShapeFit()
	default:
		return false
	}
}

func (v *VirtualFramer) framingModeAndTuning() (VirtualFramingMode, TuningConfig) {
	if v.cfg == nil {
		return FramingOff, DefaultTuningConfig()
	}
	return v.cfg.GetVirtualFramingMode(), v.cfg.GetTuning()
}

// CheckCompatibility intercepts the compatibility check to "rescue" images that would be rejected
// by SmartFit Quality mode, IF those images are eligible for Virtual Framing.
func (v *VirtualFramer) CheckCompatibility(imgWidth, imgHeight, targetWidth, targetHeight int) error {
	err := v.next.CheckCompatibility(imgWidth, imgHeight, targetWidth, targetHeight)

	if err != nil {
		// Do NOT rescue images that are too small. Virtual framing can't fix low resolution.
		if strings.Contains(err.Error(), "insufficient size") {
			return err
		}

		mode, tuning := v.framingModeAndTuning()
		if canRescueWithFraming(mode, tuning, imgWidth, imgHeight, targetWidth, targetHeight) {
			return ErrRequiresVirtualFraming // Rescue eligible aspect ratio mismatches
		}

		if v.cfg != nil {
			v.cfg.mu.RLock()
			hasMuseumMode := false
			for _, enabled := range v.cfg.MuseumFraming {
				if enabled {
					hasMuseumMode = true
					break
				}
			}
			v.cfg.mu.RUnlock()

			if hasMuseumMode {
				return ErrRequiresVirtualFraming
			}
		}
	}

	return err
}

// aspectCompatibilityChecker is an optional capability implemented by processors that separate
// aspect/crop-loss evaluation from the pre-flight resolution floor.
type aspectCompatibilityChecker interface {
	checkAspectCompatibility(imgWidth, imgHeight, systemWidth, systemHeight int) error
}

func (v *VirtualFramer) checkNextAspectCompatibility(imgWidth, imgHeight, targetWidth, targetHeight int) error {
	if ac, ok := v.next.(aspectCompatibilityChecker); ok {
		return ac.checkAspectCompatibility(imgWidth, imgHeight, targetWidth, targetHeight)
	}
	return v.next.CheckCompatibility(imgWidth, imgHeight, targetWidth, targetHeight)
}

// FitImage intercepts the fit process to apply virtual framing if necessary
func (v *VirtualFramer) FitImage(ctx context.Context, img image.Image, targetWidth, targetHeight int, opts provider.TuningOptions) (image.Image, error) {
	if targetWidth <= 0 || targetHeight <= 0 || img.Bounds().Dx() <= 10 || img.Bounds().Dy() <= 10 {
		return v.next.FitImage(ctx, img, targetWidth, targetHeight, opts)
	}

	shouldFrame := false
	frameReason := ""

	// 1. User Override (Tune Image Popup)
	switch opts.FrameOverride {
	case provider.FrameOverrideForceOn:
		shouldFrame = true
		frameReason = "User Override Force On"
	case provider.FrameOverrideForceOff:
		shouldFrame = false
		frameReason = "User Override Force Off"
	default:
		// 2. Museum Mode (Always Frame for specific providers)
		if providerID, ok := ctx.Value(provider.ProviderIDKey).(string); ok && providerID != "" {
			if v.cfg.GetMuseumFraming(providerID) {
				shouldFrame = true
				frameReason = "Museum Mode for provider " + providerID
			}
		}

		// 3. Fallback Mode (Rescue Misfit Images according to VirtualFramingMode)
		mode, tuning := v.framingModeAndTuning()
		if !shouldFrame && canRescueWithFraming(mode, tuning, img.Bounds().Dx(), img.Bounds().Dy(), targetWidth, targetHeight) {
			if err := v.checkNextAspectCompatibility(img.Bounds().Dx(), img.Bounds().Dy(), targetWidth, targetHeight); err != nil {
				shouldFrame = true
				frameReason = "Next processor rejected aspect compatibility: " + err.Error()
			}
		}
	}

	if !shouldFrame {
		if opts.FrameOverride != provider.FrameOverrideForceOff {
			if err := v.checkNextAspectCompatibility(img.Bounds().Dx(), img.Bounds().Dy(), targetWidth, targetHeight); err != nil {
				return nil, fmt.Errorf("incompatible: %w", err)
			}
		}
		log.Debugf("VirtualFramer: Bypassing framing, passing to SmartFit. (Reason: %s)", frameReason)
		return v.next.FitImage(ctx, img, targetWidth, targetHeight, opts)
	}

	log.Debugf("VirtualFramer: Applying Gallery Wall frame (Reason: %s)", frameReason)
	if ptr, ok := ctx.Value(provider.VirtualFramedKey).(*bool); ok && ptr != nil {
		*ptr = true
	}
	return v.renderGalleryWall(img, targetWidth, targetHeight, opts)
}

type museumMoldingPalette struct {
	style                FrameStyle
	baseR, baseG, baseB  float64
	grainAmp             float64
	specBoost            float64
	hasGiltLip           bool
	lipR, lipG, lipB     float64
}

func paletteForFrameStyle(style FrameStyle) museumMoldingPalette {
	switch style {
	case FrameStyleGold:
		// Espresso Walnut with Muted Antique Bronze Sight Lip (Old Master chiaroscuro)
		return museumMoldingPalette{
			style:      FrameStyleGold,
			baseR:      62,
			baseG:      42,
			baseB:      27,
			grainAmp:   0.11,
			specBoost:  0.22,
			hasGiltLip: true,
			lipR:       164,
			lipG:       134,
			lipB:       76,
		}
	case FrameStyleWood:
		// American Walnut with Warm Sight Lip
		return museumMoldingPalette{
			style:      FrameStyleWood,
			baseR:      92,
			baseG:      60,
			baseB:      35,
			grainAmp:   0.13,
			specBoost:  0.20,
			hasGiltLip: true,
			lipR:       172,
			lipG:       142,
			lipB:       84,
		}
	case FrameStyleWhite:
		// Warm Gallery Chalk / Linen (soft warm museum off-white, never harsh plastic #F0F0F0)
		return museumMoldingPalette{
			style:     FrameStyleWhite,
			baseR:     228,
			baseG:     223,
			baseB:     214,
			grainAmp:  0.03,
			specBoost: 0.14,
		}
	default:
		// Satin Ebonized Gallery Ash
		return museumMoldingPalette{
			style:     FrameStyleBlack,
			baseR:     38,
			baseG:     38,
			baseB:     42,
			grainAmp:  0.07,
			specBoost: 0.24,
		}
	}
}

func (v *VirtualFramer) determineFrameStyle(avgColor color.Color) FrameStyle {
	r, g, b, _ := avgColor.RGBA()
	r8, g8, b8 := float64(r>>8), float64(g>>8), float64(b>>8)

	luminance := (0.299*r8 + 0.587*g8 + 0.114*b8) / 255.0
	isWarm := r8 > b8*1.18 && r8 > g8*1.08 && (r8-b8) > 18

	// 1. Dark / low-key works: never put glaring stark white around dark studio shots or Old Masters.
	if luminance < 0.30 {
		if isWarm {
			return FrameStyleGold // Espresso walnut + muted antique bronze lip
		}
		return FrameStyleBlack // Satin ebonized ash
	}

	// 2. Very bright high-key works: crisp charcoal-black gallery frame for contrast.
	if luminance > 0.80 {
		return FrameStyleBlack
	}

	// 3. Mid-tone warm works: American walnut.
	if isWarm {
		return FrameStyleWood
	}

	// 4. Airy light-neutral works (soft pastel / chalk range with low color cast): warm gallery chalk.
	maxC := math.Max(r8, math.Max(g8, b8))
	minC := math.Min(r8, math.Min(g8, b8))
	if luminance >= 0.68 && (maxC-minC) <= 25 {
		return FrameStyleWhite
	}

	return FrameStyleBlack
}

func (v *VirtualFramer) selectMuseumPalette(img image.Image) museumMoldingPalette {
	small := imaging.Resize(img, 32, 32, imaging.Linear)
	bounds := small.Bounds()
	var sumR, sumG, sumB float64
	var warmPixels, total float64
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			pr, pg, pb, _ := small.At(x, y).RGBA()
			r, g, b := float64(pr>>8), float64(pg>>8), float64(pb>>8)
			sumR += r
			sumG += g
			sumB += b
			if r > b*1.22 && r > g*1.06 && (r-b) > 18 {
				warmPixels++
			}
			total++
		}
	}
	if total == 0 {
		return paletteForFrameStyle(FrameStyleBlack)
	}
	avgR, avgG, avgB := sumR/total, sumG/total, sumB/total
	lum := (0.299*avgR + 0.587*avgG + 0.114*avgB) / 255.0
	warmFrac := warmPixels / total

	// Paintings with dark chiaroscuro backgrounds but rich golden/ochre highlights (e.g. Night Watch)
	if lum < 0.30 && warmFrac > 0.26 {
		return paletteForFrameStyle(FrameStyleGold)
	}
	if lum >= 0.30 && lum <= 0.80 && warmFrac > 0.30 {
		return paletteForFrameStyle(FrameStyleWood)
	}

	avgColor := color.RGBA{
		R: clampFrameU8(int(math.Round(avgR))),
		G: clampFrameU8(int(math.Round(avgG))),
		B: clampFrameU8(int(math.Round(avgB))),
		A: 255,
	}
	return paletteForFrameStyle(v.determineFrameStyle(avgColor))
}

func (v *VirtualFramer) calculateWallColor(img image.Image, opts provider.TuningOptions) color.Color {
	setting := v.cfg.GetVirtualWallColor()
	switch opts.WallColor {
	case provider.WallColorOverrideNeutral:
		setting = WallNeutral
	case provider.WallColorOverrideAlgorithmic:
		setting = WallAlgorithmic
	}

	avgPixel := imaging.Resize(img, 1, 1, imaging.Linear)
	r, g, b, _ := avgPixel.At(0, 0).RGBA()

	if setting == WallNeutral {
		luminance := (0.299*float64(r>>8) + 0.587*float64(g>>8) + 0.114*float64(b>>8)) / 255.0
		if luminance > 0.5 {
			return color.RGBA{40, 40, 45, 255} // Charcoal
		}
		return color.RGBA{220, 220, 225, 255} // Slate White
	}

	// Algorithmic (Dominant Muted Hue)
	// Extract the most colorful pixels to avoid "mud" average, then scale brightness to a moody gallery tone.
	small := imaging.Resize(img, 32, 32, imaging.Linear)
	bounds := small.Bounds()

	var sumR, sumG, sumB, count uint32
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			pr, pg, pb, _ := small.At(x, y).RGBA()
			pr >>= 8
			pg >>= 8
			pb >>= 8

			maxC := pr
			if pg > maxC {
				maxC = pg
			}
			if pb > maxC {
				maxC = pb
			}

			minC := pr
			if pg < minC {
				minC = pg
			}
			if pb < minC {
				minC = pb
			}

			// If it's somewhat colorful, add to average
			if (maxC - minC) > 20 {
				sumR += pr
				sumG += pg
				sumB += pb
				count++
			}
		}
	}

	if count == 0 {
		// Fallback to overall average if the image is mostly greyscale
		sumR = r >> 8
		sumG = g >> 8
		sumB = b >> 8
		count = 1
	}

	domR := float64(sumR / count)
	domG := float64(sumG / count)
	domB := float64(sumB / count)

	// Dim the color to a "wall" brightness (e.g. moody gallery feel)
	lum := 0.299*domR + 0.587*domG + 0.114*domB
	targetLum := 50.0 // Out of 255, this is a dark, moody value

	var scale float64
	if lum > 0 {
		scale = targetLum / lum
	} else {
		scale = 1.0
	}

	// Cap scale so we don't turn dark images into blinding neon noise
	if scale > 3.0 {
		scale = 3.0
	}

	valR := uint8(math.Min(255, domR*scale))
	valG := uint8(math.Min(255, domG*scale))
	valB := uint8(math.Min(255, domB*scale))

	return color.RGBA{valR, valG, valB, 255}
}

func (v *VirtualFramer) renderGalleryWall(img image.Image, targetW, targetH int, opts provider.TuningOptions) (image.Image, error) {
	frameSize := v.cfg.GetVirtualFrameSize()
	if opts.FrameSize > 0 {
		frameSize = opts.FrameSize
	}

	useMatting := v.cfg.GetVirtualPaperMatting()
	switch opts.Matting {
	case provider.MattingOverrideOn:
		useMatting = true
	case provider.MattingOverrideOff:
		useMatting = false
	}

	imgW := float64(img.Bounds().Dx())
	imgH := float64(img.Bounds().Dy())

	// Museum Molding & Archival Mat Proportions (2.2% molding, 4.8% cotton rag mat -> 7.0% total border)
	frameProp := 0.022
	matProp := 0.048

	borderProp := frameProp
	if useMatting {
		borderProp += matProp
	}

	maxDim := math.Max(imgW, imgH)
	totalW := imgW + 2*borderProp*maxDim
	totalH := imgH + 2*borderProp*maxDim

	maxAllowedW := float64(targetW) * frameSize
	maxAllowedH := float64(targetH) * frameSize

	scale := math.Min(maxAllowedW/totalW, maxAllowedH/totalH)
	if opts.TightCrop {
		scale = 1.0
	}

	artW := int(imgW * scale)
	artH := int(imgH * scale)
	if artW <= 0 || artH <= 0 {
		artW, artH = 1, 1
	}

	artResized := imaging.Resize(img, artW, artH, imaging.Lanczos)

	frameThickness := int(maxDim * scale * frameProp)
	if frameThickness < 18 {
		frameThickness = 18
	}

	pal := v.selectMuseumPalette(img)

	// 1. Build Interior (Archival 8-Ply Cotton Rag Mat + 45° Cream Core Bevel, or direct canvas)
	matW := artW
	matH := artH
	var interior *image.RGBA

	if useMatting {
		matThickness := int(maxDim * scale * matProp)
		if matThickness < 38 {
			matThickness = 38
		}
		matW = artW + matThickness*2
		matH = artH + matThickness*2
		interior = image.NewRGBA(image.Rect(0, 0, matW, matH))

		// Lock-free deterministic 2-scale cotton fiber grain (zero math/rand global mutex contention)
		for y := 0; y < matH; y++ {
			for x := 0; x < matW; x++ {
				if x >= matThickness && x < matW-matThickness && y >= matThickness && y < matH-matThickness {
					continue
				}
				h1 := frameHash2D(x, y)
				h2 := frameHash2D(x/2, y/2)
				n := (float64(h1%7)-3.0)*0.7 + (float64(h2%5)-2.0)*0.6
				interior.SetRGBA(x, y, color.RGBA{
					R: clampFrameU8(int(243 + n)),
					G: clampFrameU8(int(239 + n)),
					B: clampFrameU8(int(231 + n)),
					A: 255,
				})
			}
		}

		draw.Draw(interior, image.Rect(matThickness, matThickness, matThickness+artW, matThickness+artH), artResized, image.Point{}, draw.Src)

		// Subtle 3px shadow cast by the 8-ply mat window onto top & left edges of the recessed artwork
		for s := 0; s < 3; s++ {
			alpha := float64(3-s) / 3.0 * 0.20
			darkenFrameRect(interior, matThickness+s, matThickness+s, matThickness+artW, matThickness+s+1, alpha)
			darkenFrameRect(interior, matThickness+s, matThickness+s+1, matThickness+s+1, matThickness+artH, alpha*0.85)
		}

		// Optically accurate 45° mat bevel cut under overhead-left light:
		// Top & left cut faces point down/right (shaded core); bottom & right cut faces catch overhead light (bright cream core).
		bevelLit := color.RGBA{255, 253, 247, 255}
		bevelShade := color.RGBA{204, 198, 188, 255}
		bevelW := matThickness / 16
		if bevelW < 2 {
			bevelW = 2
		} else if bevelW > 4 {
			bevelW = 4
		}
		for i := 0; i < bevelW; i++ {
			x0, y0 := matThickness-i-1, matThickness-i-1
			x1, y1 := matW-matThickness+i, matH-matThickness+i
			for x := x0; x <= x1; x++ {
				interior.SetRGBA(x, y0, bevelShade)
			}
			for y := y0; y <= y1; y++ {
				interior.SetRGBA(x0, y, bevelShade)
			}
			for x := x0 + 1; x <= x1; x++ {
				interior.SetRGBA(x, y1, bevelLit)
			}
			for y := y0 + 1; y <= y1; y++ {
				interior.SetRGBA(x1, y, bevelLit)
			}
		}
	} else {
		interior = image.NewRGBA(image.Rect(0, 0, artW, artH))
		draw.Draw(interior, interior.Bounds(), artResized, image.Point{}, draw.Src)
	}

	// 2. Cast Inner Rabbet Shadow from Frame Sight Lip onto Mat / Canvas
	rabbetDepth := int(float64(frameThickness) * 0.42)
	if rabbetDepth < 6 {
		rabbetDepth = 6
	}
	applyRabbetShadow(interior, rabbetDepth)

	// 3. Render 3D Mitered & Longitudinally Grained Frame Rails
	frameW := matW + frameThickness*2
	frameH := matH + frameThickness*2
	frame := image.NewRGBA(image.Rect(0, 0, frameW, frameH))
	ft := float64(frameThickness)
	const lx, ly, lz = -0.46, -0.69, 0.56 // Overhead-left museum track light

	for y := 0; y < frameH; y++ {
		if y >= frameThickness && y < frameH-frameThickness {
			for x := 0; x < frameThickness; x++ {
				frame.SetRGBA(x, y, shadeMoldingPixel(x, y, frameW, frameH, ft, lx, ly, lz, pal))
			}
			for x := frameW - frameThickness; x < frameW; x++ {
				frame.SetRGBA(x, y, shadeMoldingPixel(x, y, frameW, frameH, ft, lx, ly, lz, pal))
			}
			continue
		}
		for x := 0; x < frameW; x++ {
			frame.SetRGBA(x, y, shadeMoldingPixel(x, y, frameW, frameH, ft, lx, ly, lz, pal))
		}
	}

	draw.Draw(frame, image.Rect(frameThickness, frameThickness, frameThickness+matW, frameThickness+matH), interior, image.Point{}, draw.Src)

	if opts.TightCrop {
		return frame, nil
	}

	// 4. Lit Plaster Gallery Wall with Subtle Overhead Track-Light Vignette
	wallColor := v.calculateWallColor(img, opts)
	wall := renderLitGalleryWall(targetW, targetH, wallColor)

	// 5. Dual Wall Drop Shadow (Tight Contact Shadow + Soft Downward Ambient Cast Shadow)
	ambRad := math.Max(12, float64(frameW)*0.017)
	ambOffX := int(ambRad * 0.42)
	ambOffY := int(ambRad * 0.88)
	pad := int(ambRad*3) + 12
	shadowW := frameW + pad*2
	shadowH := frameH + pad*2

	ambMask := image.NewRGBA(image.Rect(0, 0, shadowW, shadowH))
	draw.Draw(ambMask, image.Rect(pad, pad, pad+frameW, pad+frameH), &image.Uniform{color.RGBA{0, 0, 0, 145}}, image.Point{}, draw.Src)
	ambBlurred := imaging.Blur(ambMask, ambRad)

	contactRad := math.Max(2.5, float64(frameThickness)*0.16)
	contactMask := image.NewRGBA(image.Rect(0, 0, shadowW, shadowH))
	draw.Draw(contactMask, image.Rect(pad, pad, pad+frameW, pad+frameH), &image.Uniform{color.RGBA{0, 0, 0, 185}}, image.Point{}, draw.Src)
	contactBlurred := imaging.Blur(contactMask, contactRad)

	var canvas image.Image = imaging.Overlay(wall, ambBlurred, image.Pt((targetW-shadowW)/2+ambOffX, (targetH-shadowH)/2+ambOffY), 1.0)
	canvas = imaging.Overlay(canvas, contactBlurred, image.Pt((targetW-shadowW)/2+2, (targetH-shadowH)/2+4), 1.0)
	canvas = imaging.OverlayCenter(canvas, frame, 1.0)

	return canvas, nil
}

func renderLitGalleryWall(tw, th int, baseColor color.Color) *image.RGBA {
	r, g, b, _ := baseColor.RGBA()
	wr, wg, wb := float64(r>>8), float64(g>>8), float64(b>>8)
	lum := (0.299*wr + 0.587*wg + 0.114*wb) / 255.0

	topBoost := 1.07
	falloff := 0.16
	if lum > 0.70 {
		// Gentle vignette on bright Slate-White neutral walls to avoid clipping to pure 255
		topBoost = 1.03
		falloff = 0.09
	}

	wall := image.NewRGBA(image.Rect(0, 0, tw, th))
	lightCX := float64(tw) * 0.50
	lightCY := float64(th) * 0.34
	maxDist := math.Hypot(float64(tw)*0.65, float64(th)*0.75)
	if maxDist < 1 {
		maxDist = 1
	}

	for y := 0; y < th; y++ {
		dy := (float64(y) - lightCY) * 1.15
		for x := 0; x < tw; x++ {
			dx := float64(x) - lightCX
			d := math.Hypot(dx, dy) / maxDist
			vig := topBoost - falloff*math.Min(1.2, d*d)
			// Micro-dither prevents 8-bit gradient banding on large ultrawide displays
			h := uint32(x*73856093 ^ y*19349663) //nolint:gosec // intentional deterministic pixel hash
			dither := (float64(h&3) - 1.5) * 0.45
			wall.SetRGBA(x, y, color.RGBA{
				R: clampFrameU8(int(math.Round(wr*vig + dither))),
				G: clampFrameU8(int(math.Round(wg*vig + dither))),
				B: clampFrameU8(int(math.Round(wb*vig + dither))),
				A: 255,
			})
		}
	}
	return wall
}

func shadeMoldingPixel(x, y, fw, fh int, ft, lx, ly, lz float64, pal museumMoldingPalette) color.RGBA {
	dTop := y
	dBot := fh - 1 - y
	dLeft := x
	dRight := fw - 1 - x

	minV := dTop
	if dBot < minV {
		minV = dBot
	}
	minH := dLeft
	if dRight < minH {
		minH = dRight
	}

	// Rail membership split cleanly along the 45° corner miter diagonals (0=top, 1=bottom, 2=left, 3=right)
	var rail, d, along, across int
	if minV < minH {
		d = minV
		along = x
		across = d
		if dTop <= dBot {
			rail = 0
		} else {
			rail = 1
		}
	} else {
		d = minH
		along = y
		across = d
		if dLeft <= dRight {
			rail = 2
		} else {
			rail = 3
		}
	}

	t := (float64(d) + 0.5) / ft
	if t > 1.0 {
		t = 1.0
	}

	// Continuous museum ogee + satin frieze + stepped sight-lip cross-section
	var outSlope float64
	isInnerLip := false
	switch {
	case t < 0.11:
		u := (0.11 - t) / 0.11
		outSlope = 0.82 * u
	case t < 0.36:
		u := (t - 0.11) / 0.25
		outSlope = 0.42 * math.Cos(u*math.Pi)
	case t < 0.78:
		u := (t - 0.36) / 0.42
		outSlope = 0.06 * (0.5 - u)
	case t < 0.92:
		u := (t - 0.78) / 0.14
		outSlope = -0.68 * math.Sin(u*math.Pi)
	default:
		isInnerLip = true
		u := (t - 0.92) / 0.08
		outSlope = 0.25 * (1.0 - 2.0*u)
	}

	var nx, ny float64
	switch rail {
	case 0:
		ny = -outSlope
	case 1:
		ny = outSlope
	case 2:
		nx = -outSlope
	case 3:
		nx = outSlope
	}
	nz := 1.0
	invLen := 1.0 / math.Sqrt(nx*nx+ny*ny+nz*nz)
	nx *= invLen
	ny *= invLen
	nz *= invLen

	ndotl := nx*lx + ny*ly + nz*lz
	if ndotl < 0 {
		ndotl = 0
	}

	hx, hy, hz := lx, ly, lz+1.0
	hInv := 1.0 / math.Sqrt(hx*hx+hy*hy+hz*hz)
	ndoth := math.Max(0, nx*hx*hInv+ny*hy*hInv+nz*hz*hInv)
	spec := math.Pow(ndoth, 18.0) * pal.specBoost

	// Anisotropic longitudinal wood/satin grain stretched parallel to each rail
	grain := moldingGrainNoise(float64(along)*0.045, float64(across)*0.62+float64(rail)*31.7)
	grainMod := 1.0 + (grain-0.5)*2.0*pal.grainAmp

	rBase, gBase, bBase := pal.baseR, pal.baseG, pal.baseB
	if isInnerLip && pal.hasGiltLip {
		rBase, gBase, bBase = pal.lipR, pal.lipG, pal.lipB
		spec = math.Pow(ndoth, 12.0) * 0.34
		grainMod = 1.0 + (grain-0.5)*0.08
	}

	diffuse := (0.48 + 0.94*ndotl) * grainMod

	// 45° corner miter joint hairline seam
	miterDist := math.Abs(float64(minV - minH))
	if miterDist < 1.25 {
		diffuse *= 1.0 - 0.22*(1.25-miterDist)/1.25
		spec *= 0.4
	}

	if d == 0 || d == int(ft)-1 {
		diffuse *= 0.88
	}

	return color.RGBA{
		R: clampFrameU8(int(math.Round(rBase*diffuse + 255.0*spec))),
		G: clampFrameU8(int(math.Round(gBase*diffuse + 250.0*spec))),
		B: clampFrameU8(int(math.Round(bBase*diffuse + 240.0*spec))),
		A: 255,
	}
}

func moldingGrainNoise(u, v float64) float64 {
	n1 := smoothFrameNoise2D(u, v)
	n2 := smoothFrameNoise2D(u*2.3+11.3, v*2.1+5.7)
	wave := 0.5 + 0.5*math.Sin(v*0.55+n1*2.6)
	return 0.45*n1 + 0.25*n2 + 0.30*wave
}

func smoothFrameNoise2D(x, y float64) float64 {
	xi := int(math.Floor(x))
	yi := int(math.Floor(y))
	xf := x - math.Floor(x)
	yf := y - math.Floor(y)
	u := xf * xf * (3.0 - 2.0*xf)
	v := yf * yf * (3.0 - 2.0*yf)

	n00 := float64(frameHash2D(xi, yi)&1023) / 1023.0
	n10 := float64(frameHash2D(xi+1, yi)&1023) / 1023.0
	n01 := float64(frameHash2D(xi, yi+1)&1023) / 1023.0
	n11 := float64(frameHash2D(xi+1, yi+1)&1023) / 1023.0

	nx0 := n00*(1-u) + n10*u
	nx1 := n01*(1-u) + n11*u
	return nx0*(1-v) + nx1*v
}

func frameHash2D(x, y int) uint32 {
	//nolint:gosec // intentional deterministic hash for procedural visual grain
	h := uint32(x)*374761393 + uint32(y)*668265263
	h = (h ^ (h >> 13)) * 1274126177
	return h ^ (h >> 16)
}

func applyRabbetShadow(interior *image.RGBA, depth int) {
	w := interior.Bounds().Dx()
	h := interior.Bounds().Dy()
	aoStrip := 4
	if aoStrip > h {
		aoStrip = h
	}

	applyPixel := func(x, y int) {
		var sx, sy float64
		if y < depth {
			u := 1.0 - float64(y)/float64(depth)
			sy = 0.26 * u * u
		} else if h-1-y < 4 {
			u := 1.0 - float64(h-1-y)/4.0
			sy = 0.08 * u
		}
		if x < depth {
			u := 1.0 - float64(x)/float64(depth)
			sx = 0.20 * u * u
		} else if w-1-x < 4 {
			u := 1.0 - float64(w-1-x)/4.0
			sx = 0.07 * u
		}
		ao := 1.0 - (1.0-sx)*(1.0-sy)
		if ao <= 0 {
			return
		}
		c := interior.RGBAAt(x, y)
		f := 1.0 - ao
		interior.SetRGBA(x, y, color.RGBA{
			R: clampFrameU8(int(float64(c.R) * f)),
			G: clampFrameU8(int(float64(c.G) * f)),
			B: clampFrameU8(int(float64(c.B) * f)),
			A: 255,
		})
	}

	topLim := depth
	if topLim > h {
		topLim = h
	}
	for y := 0; y < topLim; y++ {
		for x := 0; x < w; x++ {
			applyPixel(x, y)
		}
	}
	botStart := h - aoStrip
	if botStart < topLim {
		botStart = topLim
	}
	for y := topLim; y < botStart; y++ {
		leftLim := depth
		if leftLim > w {
			leftLim = w
		}
		for x := 0; x < leftLim; x++ {
			applyPixel(x, y)
		}
		rightStart := w - 4
		if rightStart < leftLim {
			rightStart = leftLim
		}
		for x := rightStart; x < w; x++ {
			applyPixel(x, y)
		}
	}
	for y := botStart; y < h; y++ {
		for x := 0; x < w; x++ {
			applyPixel(x, y)
		}
	}
}

func darkenFrameRect(img *image.RGBA, x0, y0, x1, y1 int, alpha float64) {
	f := 1.0 - alpha
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			c := img.RGBAAt(x, y)
			img.SetRGBA(x, y, color.RGBA{
				R: clampFrameU8(int(float64(c.R) * f)),
				G: clampFrameU8(int(float64(c.G) * f)),
				B: clampFrameU8(int(float64(c.B) * f)),
				A: 255,
			})
		}
	}
}

func clampFrameU8(v int) uint8 {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return uint8(v)
}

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
	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/dixieflatline76/Spice/v3/util/log"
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

// MuseumArchetype identifies one of the 5 procedural museum frame architectures.
type MuseumArchetype int

const (
	ArchetypeDutchCabinet    MuseumArchetype = iota // 17th-C. Rijksmuseum stepped & wave-ripple ebony + oxidized bronze sight bead
	ArchetypeFrenchSalon                            // 19th-C. Met/Orsay 3-flute antique bronze-gilt + woven Belgian linen slip liner
	ArchetypeItalianCassetta                        // Renaissance 3-band sunken-frieze walnut/slate cassetta + gilt astragals
	ArchetypeModernFloater                          // Contemporary L-box hardwood/pewter cap + recessed dark shadow-gap trench
	ArchetypeArchivalMat                            // Slim flat-chamfered hardwood + 8-ply archival mat (Rag / Vellum / Mulberry Silk)
)

func (a MuseumArchetype) String() string {
	switch a {
	case ArchetypeDutchCabinet:
		return "DutchCabinet"
	case ArchetypeFrenchSalon:
		return "FrenchSalon"
	case ArchetypeItalianCassetta:
		return "ItalianCassetta"
	case ArchetypeModernFloater:
		return "ModernFloater"
	case ArchetypeArchivalMat:
		return "ArchivalMat"
	default:
		return "Unknown"
	}
}

// ArchivalMatStock identifies the archival paper or woven silk mount stock inside ArchetypeArchivalMat.
type ArchivalMatStock int

const (
	MatStockCoolRag ArchivalMatStock = iota
	MatStockWarmVellum
	MatStockAsianSilk
)

// FloaterFinish identifies the outer architectural box finish for ArchetypeModernFloater.
type FloaterFinish int

const (
	FloaterPewterGraphite FloaterFinish = iota
	FloaterWhiteOak
	FloaterWalnut
)

type artworkVisualStats struct {
	lum              float64
	warmFrac         float64
	darkFrac         float64
	chromaAvg        float64
	borderLight      float64
	borderChroma     float64
	domR, domG, domB float64
	hash             uint32
}

// framingProviderForImage resolves the effective provider ID governing virtual-frame
// compatibility, rendering, and MuseumFraming:<ProviderID> flag invalidation for img.
func framingProviderForImage(img provider.Image) string {
	return effectiveFramingProviderID(img.EffectiveProvider(), img.ID)
}

// effectiveFramingProviderID returns providerID directly when non-personal provenance is present
// (e.g. via img.EffectiveProvider()), falling back to legacy Favorites filename token detection.
func effectiveFramingProviderID(providerID, imageID string) string {
	norm := strings.ToLower(strings.TrimSpace(providerID))
	if norm != "" && norm != "favorites" && norm != "localfolder" {
		return providerID
	}
	idLower := strings.ToLower(imageID)
	for _, legacy := range []struct {
		token string
		id    string
	}{
		{"statensmuseumforkunst_", "StatensMuseumForKunst"},
		{"nationalpalacemuseum_", "NationalPalaceMuseum"},
		{"artinstitutechicago_", "ArtInstituteChicago"},
		{"clevelandmuseum_", "ClevelandMuseum"},
		{"rijksmuseum_", "Rijksmuseum"},
		{"metmuseum_", "MetMuseum"},
		{"getty_", "Getty"},
		{"artic_", "ArtInstituteChicago"},
		{"smk_", "StatensMuseumForKunst"},
		{"npm_", "NationalPalaceMuseum"},
	} {
		if strings.Contains(idLower, legacy.token) {
			return legacy.id
		}
	}
	return providerID
}

func isClassicalMuseumProvider(providerID string) bool {
	switch strings.ToLower(strings.TrimSpace(providerID)) {
	case "metmuseum", "rijksmuseum", "artinstitutechicago", "artic",
		"clevelandmuseum", "cleveland", "getty", "statensmuseumforkunst", "smk",
		"nationalpalacemuseum", "npm":
		return true
	default:
		return false
	}
}

func isEastAsianMuseumProvider(providerID string) bool {
	p := strings.ToLower(strings.TrimSpace(providerID))
	return p == "nationalpalacemuseum" || p == "npm"
}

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
	providerID, _ := ctx.Value(provider.ProviderIDKey).(string)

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
		if providerID != "" && v.cfg != nil && v.cfg.GetMuseumFraming(providerID) {
			shouldFrame = true
			frameReason = "Museum Mode for provider " + providerID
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

	if ptr, ok := ctx.Value(provider.VirtualFramedKey).(*bool); ok && ptr != nil {
		*ptr = true
	}
	outImg, matted, arch, err := v.renderGalleryWall(img, targetWidth, targetHeight, providerID, opts)
	if err == nil {
		if mPtr, ok := ctx.Value(provider.VirtualMattedKey).(*bool); ok && mPtr != nil {
			*mPtr = matted
		}
		log.Debugf("VirtualFramer: Applied %s frame (matted=%v, reason=%s)", arch.String(), matted, frameReason)
	}
	return outImg, err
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

func analyzeArtworkStats(img image.Image) artworkVisualStats {
	small := imaging.Resize(img, 32, 32, imaging.Linear)
	b := small.Bounds()
	w, h := b.Dx(), b.Dy()
	var sumR, sumG, sumB, total float64
	var warmPx, darkPx, sumChroma float64
	var borderLumSum, borderChromaSum, borderCount float64
	var cSumR, cSumG, cSumB, cCount float64
	var hash uint32 = 2166136261

	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			pr, pg, pb, _ := small.At(b.Min.X+x, b.Min.Y+y).RGBA()
			r8, g8, b8 := pr>>8, pg>>8, pb>>8
			hash = (hash ^ r8) * 16777619
			hash = (hash ^ g8) * 16777619
			hash = (hash ^ b8) * 16777619

			rf, gf, bf := float64(r8), float64(g8), float64(b8)
			lum := (0.299*rf + 0.587*gf + 0.114*bf) / 255.0
			maxC := math.Max(rf, math.Max(gf, bf))
			minC := math.Min(rf, math.Min(gf, bf))
			chroma := (maxC - minC) / 255.0

			sumR += rf
			sumG += gf
			sumB += bf
			sumChroma += chroma
			total++

			if rf > bf*1.20 && rf > gf*1.06 && (rf-bf) > 18 {
				warmPx++
			}
			if lum < 0.24 {
				darkPx++
			}
			if chroma > 0.08 {
				cSumR += rf
				cSumG += gf
				cSumB += bf
				cCount++
			}
			if x <= 2 || x >= w-3 || y <= 2 || y >= h-3 {
				borderLumSum += lum
				borderChromaSum += chroma
				borderCount++
			}
		}
	}
	if total == 0 {
		return artworkVisualStats{lum: 0.5}
	}

	// Murmur3 32-bit avalanche finalizer so hash % N distributes uniformly across similar palettes
	hash ^= hash >> 16
	hash *= 0x85ebca6b
	hash ^= hash >> 13
	hash *= 0xc2b2ae35
	hash ^= hash >> 16

	avgR, avgG, avgB := sumR/total, sumG/total, sumB/total
	domR, domG, domB := avgR, avgG, avgB
	if cCount > 0 {
		domR, domG, domB = cSumR/cCount, cSumG/cCount, cSumB/cCount
	}
	bLum := 0.5
	bChr := 0.2
	if borderCount > 0 {
		bLum = borderLumSum / borderCount
		bChr = borderChromaSum / borderCount
	}
	return artworkVisualStats{
		lum:          (0.299*avgR + 0.587*avgG + 0.114*avgB) / 255.0,
		warmFrac:     warmPx / total,
		darkFrac:     darkPx / total,
		chromaAvg:    sumChroma / total,
		borderLight:  bLum,
		borderChroma: bChr,
		domR:         domR,
		domG:         domG,
		domB:         domB,
		hash:         hash,
	}
}

func selectMatStockForStats(st artworkVisualStats, isAsian bool) ArchivalMatStock {
	if isAsian {
		return MatStockAsianSilk
	}
	if st.warmFrac > 0.22 || (st.domR-st.domB) > 16 {
		return MatStockWarmVellum
	}
	return MatStockCoolRag
}

func selectMuseumArchetype(
	st artworkVisualStats,
	providerID string,
	globalAllowMat bool,
	matOverride provider.MattingOverrideMode,
) (MuseumArchetype, ArchivalMatStock, FloaterFinish) {
	isMuseum := isClassicalMuseumProvider(providerID)
	isAsian := isEastAsianMuseumProvider(providerID)

	// Explicit per-image user override in Tune Image (or Gallery Generator preview)
	if matOverride == provider.MattingOverrideOn {
		return ArchetypeArchivalMat, selectMatStockForStats(st, isAsian), FloaterWalnut
	}
	allowMat := globalAllowMat && matOverride != provider.MattingOverrideOff

	// 1. East Asian museum scroll / silk / album leaf -> Archival Mulberry Silk Mount (when matting allowed)
	if isAsian && allowMat {
		return ArchetypeArchivalMat, MatStockAsianSilk, FloaterWalnut
	}

	// 2. Works on Paper / Botanical Prints / Watercolors / Aged Parchment Albums with light margins
	isPaperLike := (st.borderLight >= 0.66 && st.borderChroma <= 0.16) ||
		(st.borderLight >= 0.60 && st.borderChroma <= 0.23 && st.warmFrac >= 0.50 && st.lum >= 0.58)
	if isPaperLike && allowMat {
		return ArchetypeArchivalMat, selectMatStockForStats(st, false), FloaterWalnut
	}

	// 3. Non-museum contemporary photography / digital art (Pexels, Wallhaven, Google Photos, etc.)
	if !isMuseum {
		if allowMat && (st.chromaAvg < 0.07 || (st.lum > 0.64 && st.hash%3 == 0)) {
			return ArchetypeArchivalMat, selectMatStockForStats(st, false), FloaterPewterGraphite
		}
		var fin FloaterFinish
		switch {
		case st.warmFrac > 0.28:
			fin = FloaterWalnut
		case st.hash%2 == 0:
			fin = FloaterWhiteOak
		default:
			fin = FloaterPewterGraphite
		}
		return ArchetypeModernFloater, MatStockCoolRag, fin
	}

	// 4. Classical Museum Paintings & Masterworks (never slap a white paper mat onto oil canvases!)
	// 4a. Low-key chiaroscuro / Dutch Golden Age dark ground -> Dutch Baroque Stepped & Ripple Ebony
	if st.lum < 0.33 || st.darkFrac > 0.46 {
		return ArchetypeDutchCabinet, MatStockCoolRag, FloaterPewterGraphite
	}

	// 4b. Mid-tone & bright classical / Impressionist canvases
	if st.chromaAvg > 0.22 || st.lum > 0.44 {
		if st.hash%2 == 0 {
			return ArchetypeFrenchSalon, MatStockWarmVellum, FloaterWalnut
		}
		return ArchetypeItalianCassetta, MatStockWarmVellum, FloaterWalnut
	}

	switch st.hash % 3 {
	case 0:
		return ArchetypeItalianCassetta, MatStockWarmVellum, FloaterWalnut
	case 1:
		return ArchetypeFrenchSalon, MatStockWarmVellum, FloaterWalnut
	default:
		return ArchetypeDutchCabinet, MatStockCoolRag, FloaterPewterGraphite
	}
}

func (v *VirtualFramer) calculateWallColorFromStats(st artworkVisualStats, opts provider.TuningOptions) color.Color {
	setting := WallAlgorithmic
	if v.cfg != nil {
		setting = v.cfg.GetVirtualWallColor()
	}
	switch opts.WallColor {
	case provider.WallColorOverrideNeutral:
		setting = WallNeutral
	case provider.WallColorOverrideAlgorithmic:
		setting = WallAlgorithmic
	}

	if setting == WallNeutral {
		if st.lum > 0.5 {
			return color.RGBA{40, 40, 45, 255} // Charcoal
		}
		return color.RGBA{220, 220, 225, 255} // Slate White
	}

	lum := 0.299*st.domR + 0.587*st.domG + 0.114*st.domB
	const targetLum = 50.0
	scale := 1.0
	if lum > 0 {
		scale = targetLum / lum
	}
	if scale > 3.0 {
		scale = 3.0
	}

	return color.RGBA{
		R: clampFrameU8(int(math.Min(255, st.domR*scale))),
		G: clampFrameU8(int(math.Min(255, st.domG*scale))),
		B: clampFrameU8(int(math.Min(255, st.domB*scale))),
		A: 255,
	}
}

func (v *VirtualFramer) renderGalleryWall(
	img image.Image,
	targetW, targetH int,
	providerID string,
	opts provider.TuningOptions,
) (image.Image, bool, MuseumArchetype, error) {
	frameSize := 0.88
	globalAllowMat := true
	if v.cfg != nil {
		frameSize = v.cfg.GetVirtualFrameSize()
		globalAllowMat = v.cfg.GetVirtualPaperMatting()
	}
	if frameSize <= 0 {
		frameSize = 0.88
	}
	if opts.FrameSize > 0 {
		frameSize = opts.FrameSize
	}

	st := analyzeArtworkStats(img)
	arch, matStock, floaterFin := selectMuseumArchetype(st, providerID, globalAllowMat, opts.Matting)
	isMatted := arch == ArchetypeArchivalMat

	imgW := float64(img.Bounds().Dx())
	imgH := float64(img.Bounds().Dy())
	maxDim := math.Max(imgW, imgH)

	var frameProp, innerProp float64
	switch arch {
	case ArchetypeDutchCabinet:
		frameProp = 0.044
		innerProp = 0.0
	case ArchetypeFrenchSalon:
		frameProp = 0.036
		innerProp = 0.0135 // Woven Belgian linen slip liner + gilt sight fillet
	case ArchetypeItalianCassetta:
		frameProp = 0.042
		innerProp = 0.0
	case ArchetypeModernFloater:
		frameProp = 0.018
		innerProp = 0.0085 // Recessed dark shadow-gap trench
	default: // ArchetypeArchivalMat
		frameProp = 0.019
		innerProp = 0.048 // 8-ply archival rag/vellum/silk mount
	}

	borderProp := frameProp + innerProp
	totalW := imgW + 2*borderProp*maxDim
	totalH := imgH + 2*borderProp*maxDim

	maxAllowedW := float64(targetW) * frameSize
	maxAllowedH := float64(targetH) * frameSize

	scale := math.Min(maxAllowedW/totalW, maxAllowedH/totalH)
	if opts.TightCrop {
		scale = 1.0
	}

	artW := int(math.Round(imgW * scale))
	artH := int(math.Round(imgH * scale))
	if artW <= 0 || artH <= 0 {
		artW, artH = 1, 1
	}

	artResized := imaging.Resize(img, artW, artH, imaging.Lanczos)

	frameThick := int(math.Round(maxDim * scale * frameProp))
	minFrameThick := 16
	if arch == ArchetypeArchivalMat {
		minFrameThick = 18
	}
	if frameThick < minFrameThick {
		frameThick = minFrameThick
	}

	innerThick := int(math.Round(maxDim * scale * innerProp))
	if arch == ArchetypeArchivalMat && innerThick < 38 {
		innerThick = 38
	} else if innerProp > 0 && innerThick < 10 {
		innerThick = 10
	}

	// 1. Build Interior (direct deep-rabbet canvas, Belgian linen slip liner, recessed float trench, or 8-ply mat)
	interior := buildArchetypeInterior(artResized, arch, innerThick, frameThick, matStock, st)
	intW, intH := interior.Bounds().Dx(), interior.Bounds().Dy()

	// 2. Render 3D Mitered & Sculpted Outer Frame Rails
	frameW := intW + frameThick*2
	frameH := intH + frameThick*2
	frame := image.NewRGBA(image.Rect(0, 0, frameW, frameH))
	ft := float64(frameThick)
	const lx, ly, lz = -0.46, -0.69, 0.56 // Overhead-left museum track light

	for y := 0; y < frameH; y++ {
		if y >= frameThick && y < frameH-frameThick {
			for x := 0; x < frameThick; x++ {
				frame.SetRGBA(x, y, shadeArchetypeRailPixel(x, y, frameW, frameH, ft, lx, ly, lz, arch, matStock, floaterFin, st))
			}
			for x := frameW - frameThick; x < frameW; x++ {
				frame.SetRGBA(x, y, shadeArchetypeRailPixel(x, y, frameW, frameH, ft, lx, ly, lz, arch, matStock, floaterFin, st))
			}
			continue
		}
		for x := 0; x < frameW; x++ {
			frame.SetRGBA(x, y, shadeArchetypeRailPixel(x, y, frameW, frameH, ft, lx, ly, lz, arch, matStock, floaterFin, st))
		}
	}

	draw.Draw(frame, image.Rect(frameThick, frameThick, frameThick+intW, frameThick+intH), interior, image.Point{}, draw.Src)

	if opts.TightCrop {
		return frame, isMatted, arch, nil
	}

	// 3. Lit Plaster Gallery Wall with Subtle Overhead Track-Light Vignette
	wallColor := v.calculateWallColorFromStats(st, opts)
	wall := renderLitGalleryWall(targetW, targetH, wallColor)

	// 4. Dual Wall Drop Shadow (Tight Contact Shadow + Soft Downward Ambient Cast Shadow)
	ambRad := math.Max(12, float64(frameW)*0.017)
	ambOffX := int(ambRad * 0.42)
	ambOffY := int(ambRad * 0.88)
	pad := int(ambRad*3) + 12
	shadowW := frameW + pad*2
	shadowH := frameH + pad*2

	ambMask := image.NewRGBA(image.Rect(0, 0, shadowW, shadowH))
	draw.Draw(ambMask, image.Rect(pad, pad, pad+frameW, pad+frameH), &image.Uniform{color.RGBA{0, 0, 0, 150}}, image.Point{}, draw.Src)
	ambBlurred := imaging.Blur(ambMask, ambRad)

	contactRad := math.Max(2.5, float64(frameThick)*0.16)
	contactMask := image.NewRGBA(image.Rect(0, 0, shadowW, shadowH))
	draw.Draw(contactMask, image.Rect(pad, pad, pad+frameW, pad+frameH), &image.Uniform{color.RGBA{0, 0, 0, 190}}, image.Point{}, draw.Src)
	contactBlurred := imaging.Blur(contactMask, contactRad)

	var canvas image.Image = imaging.Overlay(wall, ambBlurred, image.Pt((targetW-shadowW)/2+ambOffX, (targetH-shadowH)/2+ambOffY), 1.0)
	canvas = imaging.Overlay(canvas, contactBlurred, image.Pt((targetW-shadowW)/2+2, (targetH-shadowH)/2+4), 1.0)
	canvas = imaging.OverlayCenter(canvas, frame, 1.0)

	return canvas, isMatted, arch, nil
}

func buildArchetypeInterior(
	art *image.NRGBA,
	arch MuseumArchetype,
	innerThick, frameThick int,
	matStock ArchivalMatStock,
	st artworkVisualStats,
) *image.RGBA {
	artW, artH := art.Bounds().Dx(), art.Bounds().Dy()

	switch arch {
	case ArchetypeFrenchSalon:
		// Woven Raw Belgian Linen Slip Liner + 3D Antique-Gilt Sight Fillet
		w, h := artW+innerThick*2, artH+innerThick*2
		out := image.NewRGBA(image.Rect(0, 0, w, h))
		filletW := innerThick / 5
		if filletW < 3 {
			filletW = 3
		} else if filletW > 6 {
			filletW = 6
		}

		baseR, baseG, baseB := 204.0, 193.0, 172.0
		if st.lum < 0.34 {
			baseR, baseG, baseB = 180.0, 170.0, 151.0
		}

		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				if x >= innerThick && x < w-innerThick && y >= innerThick && y < h-innerThick {
					continue
				}
				dxArt := 0
				if x < innerThick {
					dxArt = innerThick - 1 - x
				} else if x >= w-innerThick {
					dxArt = x - (w - innerThick)
				}
				dyArt := 0
				if y < innerThick {
					dyArt = innerThick - 1 - y
				} else if y >= h-innerThick {
					dyArt = y - (h - innerThick)
				}
				dArt := dxArt
				if dyArt > dArt {
					dArt = dyArt
				}

				if dArt < filletW {
					u := (float64(dArt) + 0.5) / float64(filletW)
					topOrLeft := (y < innerThick && dyArt >= dxArt) || (x < innerThick && dxArt > dyArt)
					lit := 1.18 - 0.16*u
					if topOrLeft {
						lit = 0.80 + 0.22*u
					}
					if (x < innerThick || x >= w-innerThick) && (y < innerThick || y >= h-innerThick) && math.Abs(float64(dxArt-dyArt)) < 1.1 {
						lit *= 0.78
					}
					out.SetRGBA(x, y, color.RGBA{
						R: clampFrameU8(int(166.0 * lit)),
						G: clampFrameU8(int(135.0 * lit)),
						B: clampFrameU8(int(76.0 * lit)),
						A: 255,
					})
					continue
				}

				// Orthogonal warp-and-weft woven Belgian flax linen texture
				warp := math.Sin(float64(x) * 1.35)
				weft := math.Sin(float64(y) * 1.35)
				slubH := smoothFrameNoise2D(float64(x)*0.09, float64(y)*0.75) - 0.5
				slubV := smoothFrameNoise2D(float64(x)*0.75+19.1, float64(y)*0.09+7.3) - 0.5
				weave := (warp+weft)*4.2 + (slubH+slubV)*14.0
				out.SetRGBA(x, y, color.RGBA{
					R: clampFrameU8(int(baseR + weave)),
					G: clampFrameU8(int(baseG + weave*0.95)),
					B: clampFrameU8(int(baseB + weave*0.85)),
					A: 255,
				})
			}
		}
		draw.Draw(out, image.Rect(innerThick, innerThick, innerThick+artW, innerThick+artH), art, image.Point{}, draw.Src)
		applyRabbetRegion(out, innerThick, innerThick, artW, artH, 5, 0.22)
		applyRabbetRegion(out, 0, 0, w, h, int(math.Max(6, float64(frameThick)*0.34)), 0.26)
		return out

	case ArchetypeModernFloater:
		// Deep Dark Recessed L-Channel Shadow-Gap Trench around Floating Stretched Canvas
		w, h := artW+innerThick*2, artH+innerThick*2
		out := image.NewRGBA(image.Rect(0, 0, w, h))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				if x >= innerThick && x < w-innerThick && y >= innerThick && y < h-innerThick {
					continue
				}
				h1 := frameHash2D(x, y)
				dither := float64(h1&3) - 1.5
				base := 18.0 + dither*0.5
				if y < innerThick/2 || x < innerThick/2 {
					base *= 0.72
				}
				if (y >= innerThick+artH && y < innerThick+artH+innerThick*2/3 && x >= innerThick) ||
					(x >= innerThick+artW && x < innerThick+artW+innerThick*2/3 && y >= innerThick) {
					base *= 0.62
				}
				out.SetRGBA(x, y, color.RGBA{
					R: clampFrameU8(int(base)),
					G: clampFrameU8(int(base)),
					B: clampFrameU8(int(base + 2)),
					A: 255,
				})
			}
		}
		draw.Draw(out, image.Rect(innerThick, innerThick, innerThick+artW, innerThick+artH), art, image.Point{}, draw.Src)
		brightenFrameRectEdge(out, innerThick, innerThick, innerThick+artW, innerThick+1, 1.14)
		brightenFrameRectEdge(out, innerThick, innerThick+1, innerThick+1, innerThick+artH, 1.10)
		darkenFrameRect(out, innerThick, innerThick+artH-1, innerThick+artW, innerThick+artH, 0.18)
		darkenFrameRect(out, innerThick+artW-1, innerThick, innerThick+artW, innerThick+artH-1, 0.18)
		return out

	case ArchetypeArchivalMat:
		w, h := artW+innerThick*2, artH+innerThick*2
		out := image.NewRGBA(image.Rect(0, 0, w, h))
		var mr, mg, mb float64
		var bevelLit, bevelShade color.RGBA
		switch matStock {
		case MatStockWarmVellum:
			mr, mg, mb = 233, 223, 204
			bevelLit = color.RGBA{252, 247, 236, 255}
			bevelShade = color.RGBA{190, 180, 162, 255}
		case MatStockAsianSilk:
			mr, mg, mb = 216, 205, 182
			bevelLit = color.RGBA{192, 162, 102, 255}
			bevelShade = color.RGBA{148, 122, 74, 255}
		default:
			mr, mg, mb = 242, 239, 233
			bevelLit = color.RGBA{255, 253, 248, 255}
			bevelShade = color.RGBA{201, 196, 187, 255}
		}

		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				if x >= innerThick && x < w-innerThick && y >= innerThick && y < h-innerThick {
					continue
				}
				var n float64
				if matStock == MatStockAsianSilk {
					slub := smoothFrameNoise2D(float64(x)*0.06, float64(y)*1.15) - 0.5
					cross := math.Sin(float64(y)*1.9)*1.4 + math.Sin(float64(x)*1.9)*0.6
					n = slub*9.0 + cross
				} else {
					h1 := frameHash2D(x, y)
					h2 := frameHash2D(x/2, y/2)
					n = (float64(h1%7)-3.0)*0.75 + (float64(h2%5)-2.0)*0.65
				}
				out.SetRGBA(x, y, color.RGBA{
					R: clampFrameU8(int(mr + n)),
					G: clampFrameU8(int(mg + n*0.97)),
					B: clampFrameU8(int(mb + n*0.92)),
					A: 255,
				})
			}
		}

		draw.Draw(out, image.Rect(innerThick, innerThick, innerThick+artW, innerThick+artH), art, image.Point{}, draw.Src)

		for s := 0; s < 3; s++ {
			alpha := float64(3-s) / 3.0 * 0.20
			darkenFrameRect(out, innerThick+s, innerThick+s, innerThick+artW, innerThick+s+1, alpha)
			darkenFrameRect(out, innerThick+s, innerThick+s+1, innerThick+s+1, innerThick+artH, alpha*0.85)
		}

		bevelW := innerThick / 16
		if bevelW < 2 {
			bevelW = 2
		} else if bevelW > 4 {
			bevelW = 4
		}
		for i := 0; i < bevelW; i++ {
			x0, y0 := innerThick-i-1, innerThick-i-1
			x1, y1 := w-innerThick+i, h-innerThick+i
			for x := x0; x <= x1; x++ {
				out.SetRGBA(x, y0, bevelShade)
			}
			for y := y0; y <= y1; y++ {
				out.SetRGBA(x0, y, bevelShade)
			}
			for x := x0 + 1; x <= x1; x++ {
				out.SetRGBA(x, y1, bevelLit)
			}
			for y := y0 + 1; y <= y1; y++ {
				out.SetRGBA(x1, y, bevelLit)
			}
		}
		applyRabbetRegion(out, 0, 0, w, h, int(math.Max(6, float64(frameThick)*0.42)), 0.26)
		return out

	default:
		// Direct Deep-Rabbet Canvas Mount (Dutch Baroque Cabinet & Italian Renaissance Cassetta)
		out := image.NewRGBA(image.Rect(0, 0, artW, artH))
		draw.Draw(out, out.Bounds(), art, image.Point{}, draw.Src)
		rabbet := int(math.Max(8, float64(frameThick)*0.48))
		applyRabbetRegion(out, 0, 0, artW, artH, rabbet, 0.34)
		return out
	}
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

func shadeArchetypeRailPixel(
	x, y, fw, fh int,
	ft, lx, ly, lz float64,
	arch MuseumArchetype,
	matStock ArchivalMatStock,
	floaterFin FloaterFinish,
	st artworkVisualStats,
) color.RGBA {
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
	var rail, d, along int
	if minV < minH {
		d = minV
		along = x
		if dTop <= dBot {
			rail = 0
		} else {
			rail = 1
		}
	} else {
		d = minH
		along = y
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
	miterDist := math.Abs(float64(minV - minH))
	// Smooth taper near 45° corner miters so carved ripples & pearl beads meet cleanly at corners
	miterFade := math.Min(1.0, miterDist/math.Max(4.0, ft*0.28))

	var outSlope, alongSlope float64
	ao := 1.0
	var rBase, gBase, bBase float64
	specPow := 18.0
	specBoost := 0.22
	grainAmp := 0.08

	switch arch {
	case ArchetypeDutchCabinet:
		// Satin Ebonized Pearwood/Rosewood with deep architectural steps, wave-ripple guilloché & oxidized brass sight bead
		rBase, gBase, bBase = 34, 29, 28
		grainAmp = 0.07
		specPow = 22.0
		specBoost = 0.26

		switch {
		case t < 0.10:
			outSlope = 1.15 * (1.0 - t/0.10*0.4)
		case t < 0.23:
			u := (t - 0.10) / 0.13
			outSlope = 0.78 * math.Cos(u*math.Pi)
		case t < 0.30:
			u := (t - 0.23) / 0.07
			outSlope = -1.10 * math.Sin(u*math.Pi)
			ao = 0.50 + 0.50*math.Abs(u-0.5)*2.0
		case t < 0.60:
			u := (t - 0.30) / 0.30
			outSlope = 0.28 * math.Cos(u*math.Pi)
			rBase, gBase, bBase = 42, 33, 30
		case t < 0.66:
			u := (t - 0.60) / 0.06
			outSlope = -0.95 * math.Sin(u*math.Pi)
			ao = 0.52
		case t < 0.87:
			// 17th-C. Dutch Golfjeslijst Wave-Ripple Guilloché Band
			u := (t - 0.66) / 0.21
			outSlope = -0.18 * u
			ripplePitch := math.Max(5.0, ft*0.16)
			phase := (float64(along) / ripplePitch) * 2.0 * math.Pi
			alongSlope = 0.68 * math.Sin(phase) * miterFade
			waveVal := 0.5 + 0.5*math.Cos(phase)
			ao = 1.0 - 0.28*(1.0-waveVal)*miterFade
			specBoost = 0.32
		case t < 0.95:
			// Hairline oxidized antique-bronze sight bead
			u := (t - 0.87) / 0.08
			outSlope = 0.65 * math.Cos(u*math.Pi)
			rBase, gBase, bBase = 134, 105, 58
			specPow = 14.0
			specBoost = 0.34
			grainAmp = 0.04
		default:
			outSlope = -1.15
			ao = 0.68
		}

	case ArchetypeFrenchSalon:
		// Water-gilded antique museum gold/bronze over Venetian red bole, 3 parallel carved hollow flutes + pearl-bead sight edge
		rBase, gBase, bBase = 158, 128, 70
		grainAmp = 0.05
		specPow = 14.0
		specBoost = 0.32
		boleMix := 0.0

		switch {
		case t < 0.17:
			u := t / 0.17
			outSlope = 0.90 * math.Cos(u*math.Pi)
			boleMix = 0.20 * math.Sin(u*math.Pi)
			specBoost = 0.38
		case t < 0.75:
			uAll := (t - 0.17) / 0.58
			flutePos := uAll * 3.0
			f := flutePos - math.Floor(flutePos)
			if f < 0.13 || f > 0.87 {
				outSlope = 0.22
				boleMix = 0.18
				specBoost = 0.40
			} else {
				uf := (f - 0.13) / 0.74
				outSlope = -0.95 * math.Cos(uf*math.Pi)
				depth := math.Sin(uf * math.Pi)
				ao = 1.0 - 0.36*depth
				rBase = rBase*(1.0-0.25*depth) + 68.0*(0.25*depth)
				gBase = gBase*(1.0-0.25*depth) + 50.0*(0.25*depth)
				bBase = bBase*(1.0-0.25*depth) + 28.0*(0.25*depth)
				specBoost = 0.20
			}
		case t < 0.87:
			u := (t - 0.75) / 0.12
			outSlope = -0.72 * math.Sin(u*math.Pi)
			ao = 0.76
		default:
			u := (t - 0.87) / 0.13
			beadPitch := math.Max(6.0, ft*0.20)
			bu := math.Mod(float64(along)+beadPitch*0.5, beadPitch)/beadPitch - 0.5
			by := u - 0.5
			r2 := (bu*bu)/(0.42*0.42) + (by*by)/(0.46*0.46)
			if r2 < 1.0 {
				outSlope = (by / 0.46) * -1.10
				alongSlope = (bu / 0.42) * 1.10 * miterFade
				specBoost = 0.44
				boleMix = 0.14
			} else {
				outSlope = -0.5
				ao = 0.56 + 0.44*(1.0-miterFade)
			}
		}

		if boleMix > 0 {
			rBase = rBase*(1.0-boleMix) + 132.0*boleMix
			gBase = gBase*(1.0-boleMix) + 60.0*boleMix
			bBase = bBase*(1.0-boleMix) + 42.0*boleMix
		}

	case ArchetypeItalianCassetta:
		// Renaissance 3-Band Architectural Cassetta: Raised Gilt-Edged Outer Cornice + Wide Sunken Panel + Raised Gilt Inner Astragal
		switch {
		case t < 0.08:
			rBase, gBase, bBase = 68, 43, 26
			outSlope = 0.95
			grainAmp = 0.10
		case t < 0.21:
			u := (t - 0.08) / 0.13
			rBase, gBase, bBase = 164, 132, 72
			outSlope = 0.78 * math.Cos(u*math.Pi)
			specPow = 15.0
			specBoost = 0.36
			grainAmp = 0.04
		case t < 0.26:
			rBase, gBase, bBase = 52, 33, 20
			outSlope = -1.20
			ao = 0.55
		case t < 0.76:
			u := (t - 0.26) / 0.50
			outSlope = 0.03 * (0.5 - u)
			switch {
			case st.domB > st.domR*1.06:
				rBase, gBase, bBase = 42, 54, 62
			case st.warmFrac > 0.45:
				rBase, gBase, bBase = 76, 46, 28
			default:
				rBase, gBase, bBase = 54, 38, 27
			}
			grainAmp = 0.13
			specPow = 24.0
			specBoost = 0.15
			if u < 0.12 {
				ao = 0.68 + 0.32*(u/0.12)
			} else if u > 0.90 {
				ao = 0.78 + 0.22*((1.0-u)/0.10)
			}
		case t < 0.82:
			rBase, gBase, bBase = 95, 72, 38
			outSlope = 1.05
			ao = 0.78
		default:
			u := (t - 0.82) / 0.18
			rBase, gBase, bBase = 170, 138, 76
			outSlope = 0.72 * math.Cos(u*math.Pi)
			specPow = 14.0
			specBoost = 0.38
			grainAmp = 0.04
		}

	case ArchetypeModernFloater:
		// Crisp Architectural Flat-Top Contemporary Cap Rail (White Oak, Walnut, or Brushed Pewter-Graphite)
		switch floaterFin {
		case FloaterWhiteOak:
			rBase, gBase, bBase = 178, 149, 108
			grainAmp = 0.11
			specBoost = 0.16
		case FloaterWalnut:
			rBase, gBase, bBase = 96, 63, 38
			grainAmp = 0.12
			specBoost = 0.18
		default:
			rBase, gBase, bBase = 62, 64, 70
			grainAmp = 0.05
			specBoost = 0.28
		}
		specPow = 26.0
		switch {
		case t < 0.12:
			outSlope = 0.75 * (1.0 - t/0.12)
		case t < 0.86:
			outSlope = 0.02
		default:
			outSlope = -1.25
			ao = 0.72
		}

	default: // ArchetypeArchivalMat
		// Clean Contemporary Flat-Chamfer Gallery Hardwood Rail
		switch {
		case matStock == MatStockAsianSilk:
			rBase, gBase, bBase = 62, 31, 25
			grainAmp = 0.10
			specBoost = 0.22
		case matStock == MatStockWarmVellum && st.lum >= 0.32:
			rBase, gBase, bBase = 94, 61, 36
			grainAmp = 0.12
			specBoost = 0.19
		case st.lum >= 0.68 && st.chromaAvg <= 0.10 && st.lum <= 0.80:
			rBase, gBase, bBase = 216, 206, 188
			grainAmp = 0.05
			specBoost = 0.14
		default:
			rBase, gBase, bBase = 36, 36, 40
			grainAmp = 0.07
			specBoost = 0.22
		}
		specPow = 22.0
		switch {
		case t < 0.10:
			outSlope = 0.65 * (1.0 - t/0.10)
		case t < 0.78:
			outSlope = 0.04 * (0.5 - (t-0.10)/0.68)
		default:
			outSlope = -0.78
		}
	}

	var nx, ny float64
	switch rail {
	case 0:
		ny = -outSlope
		nx = -alongSlope
	case 1:
		ny = outSlope
		nx = -alongSlope
	case 2:
		nx = -outSlope
		ny = -alongSlope
	case 3:
		nx = outSlope
		ny = -alongSlope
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
	spec := math.Pow(ndoth, specPow) * specBoost * ao

	grain := moldingGrainNoise(float64(along)*0.045, float64(d)*0.62+float64(rail)*31.7)
	grainMod := 1.0 + (grain-0.5)*2.0*grainAmp

	diffuse := (0.48 + 0.94*ndotl) * grainMod * ao

	// 45° corner miter joint hairline seam
	if miterDist < 1.30 {
		diffuse *= 1.0 - 0.24*(1.30-miterDist)/1.30
		spec *= 0.35
	}

	if d == 0 || d == int(ft)-1 {
		diffuse *= 0.88
	}

	return color.RGBA{
		R: clampFrameU8(int(math.Round(rBase*diffuse + 255.0*spec))),
		G: clampFrameU8(int(math.Round(gBase*diffuse + 248.0*spec))),
		B: clampFrameU8(int(math.Round(bBase*diffuse + 235.0*spec))),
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

func applyRabbetRegion(img *image.RGBA, ox, oy, w, h, depth int, strength float64) {
	if depth <= 0 || w <= 0 || h <= 0 {
		return
	}
	for y := 0; y < h; y++ {
		if y >= depth && y < h-4 {
			for x := 0; x < depth && x < w; x++ {
				u := 1.0 - float64(x)/float64(depth)
				ao := strength * 0.78 * u * u
				c := img.RGBAAt(ox+x, oy+y)
				img.SetRGBA(ox+x, oy+y, color.RGBA{
					R: clampFrameU8(int(float64(c.R) * (1.0 - ao))),
					G: clampFrameU8(int(float64(c.G) * (1.0 - ao))),
					B: clampFrameU8(int(float64(c.B) * (1.0 - ao))),
					A: 255,
				})
			}
			rightStart := w - 4
			if rightStart < depth {
				rightStart = depth
			}
			for x := rightStart; x < w; x++ {
				sx := 0.07 * (1.0 - float64(w-1-x)/4.0)
				c := img.RGBAAt(ox+x, oy+y)
				img.SetRGBA(ox+x, oy+y, color.RGBA{
					R: clampFrameU8(int(float64(c.R) * (1.0 - sx))),
					G: clampFrameU8(int(float64(c.G) * (1.0 - sx))),
					B: clampFrameU8(int(float64(c.B) * (1.0 - sx))),
					A: 255,
				})
			}
			continue
		}
		for x := 0; x < w; x++ {
			var sx, sy float64
			if y < depth {
				u := 1.0 - float64(y)/float64(depth)
				sy = strength * u * u
			} else if h-1-y < 4 {
				sy = 0.08 * (1.0 - float64(h-1-y)/4.0)
			}
			if x < depth {
				u := 1.0 - float64(x)/float64(depth)
				sx = strength * 0.78 * u * u
			} else if w-1-x < 4 {
				sx = 0.07 * (1.0 - float64(w-1-x)/4.0)
			}
			ao := 1.0 - (1.0-sx)*(1.0-sy)
			if ao <= 0 {
				continue
			}
			c := img.RGBAAt(ox+x, oy+y)
			img.SetRGBA(ox+x, oy+y, color.RGBA{
				R: clampFrameU8(int(float64(c.R) * (1.0 - ao))),
				G: clampFrameU8(int(float64(c.G) * (1.0 - ao))),
				B: clampFrameU8(int(float64(c.B) * (1.0 - ao))),
				A: 255,
			})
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

func brightenFrameRectEdge(img *image.RGBA, x0, y0, x1, y1 int, mult float64) {
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			c := img.RGBAAt(x, y)
			img.SetRGBA(x, y, color.RGBA{
				R: clampFrameU8(int(float64(c.R)*mult + 6)),
				G: clampFrameU8(int(float64(c.G)*mult + 6)),
				B: clampFrameU8(int(float64(c.B)*mult + 6)),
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

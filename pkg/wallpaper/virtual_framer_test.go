package wallpaper

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"testing"

	"github.com/disintegration/imaging"
	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
)

// createColoredTestImage generates a blank image of a specific size and uniform color
func createColoredTestImage(width, height int, col color.Color) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			img.Set(x, y, col)
		}
	}
	return img
}

func TestVirtualFramer_Passthrough(t *testing.T) {
	mockProcessor := new(MockImageProcessor)
	cfg := &Config{
		VirtualFramingFallback: false,
	}

	framer := NewVirtualFramer(mockProcessor, cfg)

	srcImg := createColoredTestImage(100, 100, color.Black)
	expectedImg := createColoredTestImage(1920, 1080, color.Black)

	// We expect the mock processor to be called because framing is off
	mockProcessor.On("CheckCompatibility", 100, 100, 1920, 1080).Return(nil)
	mockProcessor.On("FitImage", mock.Anything, srcImg, 1920, 1080, provider.TuningOptions{Anchor: provider.AnchorAuto}).Return(expectedImg, nil)

	outImg, err := framer.FitImage(context.Background(), srcImg, 1920, 1080, provider.TuningOptions{Anchor: provider.AnchorAuto})
	assert.NoError(t, err)
	assert.Equal(t, expectedImg, outImg)
	mockProcessor.AssertExpectations(t)
}

func TestVirtualFramer_Passthrough_TinyImage(t *testing.T) {
	mockProcessor := new(MockImageProcessor)
	cfg := &Config{VirtualFramingFallback: true}

	framer := NewVirtualFramer(mockProcessor, cfg)

	srcImg := createColoredTestImage(5, 5, color.Black) // Impossibly small image
	expectedImg := createColoredTestImage(1920, 1080, color.Black)

	// Even though framing is on, the image is too small to frame, so it should passthrough
	mockProcessor.On("FitImage", mock.Anything, srcImg, 1920, 1080, provider.TuningOptions{Anchor: provider.AnchorAuto}).Return(expectedImg, nil)

	outImg, err := framer.FitImage(context.Background(), srcImg, 1920, 1080, provider.TuningOptions{Anchor: provider.AnchorAuto})
	assert.NoError(t, err)
	assert.Equal(t, expectedImg, outImg)
	mockProcessor.AssertExpectations(t)
}

func TestVirtualFramer_ThresholdLogic(t *testing.T) {
	tests := []struct {
		name               string
		maxQualityCropLoss float64
		srcW, srcH         int
		targetW, targetH   int
		shouldFrame        bool
	}{
		{
			name:               "Square on Ultrawide with 38% Default MaxCropLoss -> Frames (blocked by no-square rule)",
			maxQualityCropLoss: 0.38,
			srcW:               360, srcH: 360,
			targetW: 344, targetH: 144,
			shouldFrame: true,
		},
		{
			name:               "3:2 DSLR on Ultrawide with 38% Default MaxCropLoss -> Bypasses (37.2% <= 38%)",
			maxQualityCropLoss: 0.38,
			srcW:               360, srcH: 240,
			targetW: 344, targetH: 144,
			shouldFrame: false,
		},
		{
			name:               "3:2 DSLR on Ultrawide with Custom 30% MaxCropLoss -> Frames (37.2% > 30%)",
			maxQualityCropLoss: 0.30,
			srcW:               360, srcH: 240,
			targetW: 344, targetH: 144,
			shouldFrame: true,
		},
		{
			name:               "1.43:1 Wide Landscape on Ultrawide with 41% Default MaxCropLoss -> Bypasses full-bleed (40.1% <= 41%)",
			maxQualityCropLoss: 0.41,
			srcW:               372, srcH: 260,
			targetW: 344, targetH: 144,
			shouldFrame: false,
		},
		{
			name:               "4:3 Painting on Ultrawide with 41% Default MaxCropLoss -> Frames (44.2% > 41%)",
			maxQualityCropLoss: 0.41,
			srcW:               360, srcH: 270,
			targetW: 344, targetH: 144,
			shouldFrame: true,
		},
		{
			name:               "4:3 Painting on Ultrawide with Custom 45% MaxCropLoss -> Bypasses full-bleed (44.2% <= 45%)",
			maxQualityCropLoss: 0.45,
			srcW:               360, srcH: 270,
			targetW: 344, targetH: 144,
			shouldFrame: false,
		},
		{
			name:               "5:4 Painting on Ultrawide with 41% Default MaxCropLoss -> Frames (47.7% > 41%)",
			maxQualityCropLoss: 0.41,
			srcW:               360, srcH: 288,
			targetW: 344, targetH: 144,
			shouldFrame: true,
		},
		{
			name:               "16:9 Landscape on Ultrawide with 38% Default MaxCropLoss -> Bypasses (25.6% <= 38%)",
			maxQualityCropLoss: 0.38,
			srcW:               384, srcH: 216,
			targetW: 344, targetH: 144,
			shouldFrame: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := &Config{
				Preferences:            NewMockPreferences(),
				VirtualFramingFallback: true,
				Tuning: TuningConfig{
					MaxQualityCropLoss: tt.maxQualityCropLoss,
				},
			}
			cfg.SetSmartFitMode(SmartFitNormal)
			baseProcessor := &SmartImageProcessor{
				os:        new(MockOS),
				config:    cfg,
				resampler: imaging.NearestNeighbor,
			}
			framer := NewVirtualFramer(baseProcessor, cfg)

			srcImg := createNoisyImage(tt.srcW, tt.srcH)
			var wasFramed bool
			ctx := context.WithValue(context.Background(), provider.VirtualFramedKey, &wasFramed)

			outImg, err := framer.FitImage(ctx, srcImg, tt.targetW, tt.targetH, provider.TuningOptions{Anchor: provider.AnchorAuto})
			assert.NoError(t, err)
			assert.NotNil(t, outImg)
			assert.Equal(t, tt.targetW, outImg.Bounds().Dx())
			assert.Equal(t, tt.targetH, outImg.Bounds().Dy())
			assert.Equal(t, tt.shouldFrame, wasFramed)
		})
	}
}

// createNoisyImage generates an image with high pixel variance (like a painting)
// using large blocks of color to avoid downsampling aliasing to 0 variance.
func createNoisyImage(width, height int) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			if x < width/2 && y < height/2 {
				img.Set(x, y, color.RGBA{255, 0, 0, 255})
			} else if x >= width/2 && y < height/2 {
				img.Set(x, y, color.RGBA{0, 255, 0, 255})
			} else if x < width/2 && y >= height/2 {
				img.Set(x, y, color.RGBA{0, 0, 255, 255})
			} else {
				img.Set(x, y, color.RGBA{255, 255, 0, 255})
			}
		}
	}
	return img
}

func TestVirtualFramer_ObjectHeuristic(t *testing.T) {
	cfg := &Config{
		VirtualFramingFallback: true,
	}

	t.Run("Solid Grey Border (simulating studio object) -> Bypasses", func(t *testing.T) {
		mockProcessor := new(MockImageProcessor)
		framer := NewVirtualFramer(mockProcessor, cfg)

		studioImg := createColoredTestImage(1000, 2000, color.RGBA{128, 128, 128, 255})
		mockProcessor.On("CheckCompatibility", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil)
		mockProcessor.On("FitImage", mock.Anything, studioImg, 1920, 1080, provider.TuningOptions{Anchor: provider.AnchorAuto}).Return(createColoredTestImage(1920, 1080, color.Black), nil)

		_, err := framer.FitImage(context.Background(), studioImg, 1920, 1080, provider.TuningOptions{Anchor: provider.AnchorAuto})
		assert.NoError(t, err)
		mockProcessor.AssertExpectations(t)
	})

	t.Run("Noisy Paint Strokes -> Frames", func(t *testing.T) {
		mockProcessor := new(MockImageProcessor)
		framer := NewVirtualFramer(mockProcessor, cfg)

		noisyImg := createNoisyImage(1000, 2000)
		mockProcessor.On("CheckCompatibility", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(fmt.Errorf("incompatible"))

		outImg, err := framer.FitImage(context.Background(), noisyImg, 1920, 1080, provider.TuningOptions{Anchor: provider.AnchorAuto})
		assert.NoError(t, err)
		assert.NotNil(t, outImg)
		mockProcessor.AssertNotCalled(t, "FitImage", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything)
	})
}

func TestVirtualFramer_FrameStyleSelection(t *testing.T) {
	framer := &VirtualFramer{}

	// Dark neutral / studio low-key -> Satin Ebonized Ash (Black), never glaring stark white
	style := framer.determineFrameStyle(color.RGBA{40, 40, 45, 255})
	assert.Equal(t, FrameStyleBlack, style)

	// Dark warm chiaroscuro (Old Master oil) -> Espresso Walnut + Antique Bronze Lip (FrameStyleGold)
	style = framer.determineFrameStyle(color.RGBA{90, 52, 22, 255})
	assert.Equal(t, FrameStyleGold, style)

	// Airy light neutral pastel -> Warm Gallery Chalk (FrameStyleWhite)
	style = framer.determineFrameStyle(color.RGBA{192, 190, 184, 255})
	assert.Equal(t, FrameStyleWhite, style)

	// Very bright high-key -> Satin Charcoal Ash (Black) for crisp contrast
	style = framer.determineFrameStyle(color.RGBA{235, 235, 235, 255})
	assert.Equal(t, FrameStyleBlack, style)

	// Mid-tone warm saturated -> American Walnut (FrameStyleWood)
	style = framer.determineFrameStyle(color.RGBA{200, 100, 50, 255})
	assert.Equal(t, FrameStyleWood, style)

	// Cool / blue mid-tone -> Ebonized Gallery Ash (Black)
	style = framer.determineFrameStyle(color.RGBA{50, 100, 200, 255})
	assert.Equal(t, FrameStyleBlack, style)
}

func TestVirtualFramer_Realistic3DMoldingMiterAndRabbetShadow(t *testing.T) {
	cfg := &Config{
		Preferences:            NewMockPreferences(),
		VirtualFramingFallback: true,
		VirtualPaperMatting:    true,
		VirtualFrameSize:       0.88,
	}
	cfg.SetVirtualFramingMode(FramingBalanced)

	mockProc := new(MockImageProcessor)
	framer := NewVirtualFramer(mockProc, cfg)

	// Dark studio image (similar to Pexels_7377536): dark backdrop with warm center subject
	darkStudio := createColoredTestImage(360, 270, color.RGBA{12, 12, 14, 255}).(*image.RGBA)
	for y := 80; y < 190; y++ {
		for x := 130; x < 230; x++ {
			darkStudio.SetRGBA(x, y, color.RGBA{190, 145, 120, 255})
		}
	}

	out, err := framer.FitImage(context.Background(), darkStudio, 688, 288, provider.TuningOptions{
		FrameOverride: provider.FrameOverrideForceOn,
		Matting:       provider.MattingOverrideOn,
		TightCrop:     true,
	})
	assert.NoError(t, err)
	assert.NotNil(t, out)

	// 1. Frame molding on dark low-key shot must be dark Satin Ebonized Ash (not stark RGB(240,240,240) white!)
	topRailMid := out.At(out.Bounds().Dx()/2, 8)
	r8, _, _, _ := topRailMid.RGBA()
	assert.Less(t, int(r8>>8), 110, "Dark low-key image must use dark satin ash/walnut molding rather than glaring stark white")

	// 2. True 45-degree corner miter seam at (6, 6) must be darker than adjacent top/left rail pixels
	seamR, _, _, _ := out.At(6, 6).RGBA()
	adjTopR, _, _, _ := out.At(12, 6).RGBA()
	assert.Less(t, int(seamR>>8), int(adjTopR>>8), "45-degree miter corner joint should have a darkened hairline seam")

	// 3. Inner rabbet shadow cast onto the top-left of the paper mat must be darker than the unshaded mat interior
	// TightCrop bounds: frameThickness = max(18, 360*1.0*0.022=7) -> 18px; matThickness = max(38, 360*0.048=17) -> 38px
	rabbetMatR, _, _, _ := out.At(19, 19).RGBA()
	centerMatR, _, _, _ := out.At(out.Bounds().Dx()/2, 18+22).RGBA()
	assert.Less(t, int(rabbetMatR>>8), int(centerMatR>>8)-15, "Frame sight lip must cast a soft directional rabbet shadow onto the top-left paper mat")
}

func TestVirtualFramer_Integration(t *testing.T) {
	mockProcessor := new(MockImageProcessor)
	cfg := &Config{
		VirtualFramingFallback: true,
		VirtualWallColor:       WallAlgorithmic,
	}

	framer := NewVirtualFramer(mockProcessor, cfg)

	srcImg := createNoisyImage(1000, 2000) // Portrait noisy image
	mockProcessor.On("CheckCompatibility", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(fmt.Errorf("incompatible"))

	// Should frame.
	outImg, err := framer.FitImage(context.Background(), srcImg, 1920, 1080, provider.TuningOptions{Anchor: provider.AnchorAuto})
	assert.NoError(t, err)
	assert.NotNil(t, outImg)
	assert.Equal(t, 1920, outImg.Bounds().Dx())
	assert.Equal(t, 1080, outImg.Bounds().Dy())
}

func TestVirtualFramer_CheckCompatibility_ReturnsSentinelError(t *testing.T) {
	mockProcessor := new(MockImageProcessor)
	cfg := &Config{VirtualFramingFallback: true}
	framer := NewVirtualFramer(mockProcessor, cfg)

	// SmartFit says incompatible
	mockProcessor.On("CheckCompatibility", 1000, 2000, 1920, 1080).Return(fmt.Errorf("incompatible aspect ratio"))

	err := framer.CheckCompatibility(1000, 2000, 1920, 1080)
	assert.Error(t, err)
	assert.ErrorIs(t, err, ErrRequiresVirtualFraming)
	mockProcessor.AssertExpectations(t)
}

func TestVirtualFramer_CheckCompatibility_PassesThroughSizeError(t *testing.T) {
	mockProcessor := new(MockImageProcessor)
	cfg := &Config{VirtualFramingFallback: true}
	framer := NewVirtualFramer(mockProcessor, cfg)

	// SmartFit says too small
	originalErr := fmt.Errorf("insufficient size")
	mockProcessor.On("CheckCompatibility", 5, 5, 1920, 1080).Return(originalErr)

	err := framer.CheckCompatibility(5, 5, 1920, 1080)
	assert.Error(t, err)
	assert.Equal(t, originalErr, err) // Should be original error, NOT sentinel
	mockProcessor.AssertExpectations(t)
}

func TestVirtualFramer_CheckCompatibility_PassesThroughCompatible(t *testing.T) {
	mockProcessor := new(MockImageProcessor)
	cfg := &Config{VirtualFramingFallback: true}
	framer := NewVirtualFramer(mockProcessor, cfg)

	mockProcessor.On("CheckCompatibility", 1920, 1080, 1920, 1080).Return(nil)

	err := framer.CheckCompatibility(1920, 1080, 1920, 1080)
	assert.NoError(t, err)
	mockProcessor.AssertExpectations(t)
}

func TestVirtualFramer_FiveMuseumArchetypesAndCuratorialSelection(t *testing.T) {
	// 1. Archetype String labels & provenance extraction
	assert.Equal(t, "DutchCabinet", ArchetypeDutchCabinet.String())
	assert.Equal(t, "FrenchSalon", ArchetypeFrenchSalon.String())
	assert.Equal(t, "ItalianCassetta", ArchetypeItalianCassetta.String())
	assert.Equal(t, "ModernFloater", ArchetypeModernFloater.String())
	assert.Equal(t, "ArchivalMat", ArchetypeArchivalMat.String())
	assert.Equal(t, "Unknown", MuseumArchetype(99).String())

	assert.Equal(t, "MetMuseum", effectiveFramingProviderID("MetMuseum", "MetMuseum_436535"))
	assert.Equal(t, "StatensMuseumForKunst", effectiveFramingProviderID("StatensMuseumForKunst", "StatensMuseumForKunst_KMS1"))
	assert.Equal(t, "StatensMuseumForKunst", effectiveFramingProviderID("Favorites", "LocalFolder_favorite_images_StatensMuseumForKunst_KMS1"))
	assert.Equal(t, "Rijksmuseum", effectiveFramingProviderID("Favorites", "LocalFolder_favorite_images_Rijksmuseum_200107928"))
	assert.Equal(t, "NationalPalaceMuseum", effectiveFramingProviderID("LocalFolder", "LocalFolder_fav_NationalPalaceMuseum_223"))
	assert.Equal(t, "LocalFolder", effectiveFramingProviderID("LocalFolder", "LocalFolder_vacation_DSC001"))
	assert.Equal(t, "FutureLouvreMuseum", effectiveFramingProviderID("FutureLouvreMuseum", "LocalFolder_pack_123"))
	assert.Equal(t, "Wallhaven", effectiveFramingProviderID("Wallhaven", "Wallhaven_12345"))

	// 2. Curatorial auto-selection across all 5 archetypes, 3 mat stocks, and 3 floater finishes
	darkChiaroscuro := artworkVisualStats{lum: 0.16, darkFrac: 0.65, warmFrac: 0.40, chromaAvg: 0.18, borderLight: 0.14, borderChroma: 0.10}
	arch, _, _ := selectMuseumArchetype(darkChiaroscuro, "Rijksmuseum", true, provider.MattingOverrideInherit)
	assert.Equal(t, ArchetypeDutchCabinet, arch)

	impressionistEven := artworkVisualStats{lum: 0.52, chromaAvg: 0.28, warmFrac: 0.25, borderLight: 0.48, borderChroma: 0.24, hash: 10}
	arch, _, _ = selectMuseumArchetype(impressionistEven, "MetMuseum", true, provider.MattingOverrideInherit)
	assert.Equal(t, ArchetypeFrenchSalon, arch)

	renaissanceOdd := artworkVisualStats{lum: 0.50, chromaAvg: 0.26, warmFrac: 0.48, borderLight: 0.46, borderChroma: 0.20, hash: 11}
	arch, _, _ = selectMuseumArchetype(renaissanceOdd, "ClevelandMuseum", true, provider.MattingOverrideInherit)
	assert.Equal(t, ArchetypeItalianCassetta, arch)

	// Mid-tone subtle museum canvas branches (hash % 3 == 0, 1, 2)
	subtleMuseum := artworkVisualStats{lum: 0.38, darkFrac: 0.20, chromaAvg: 0.14, borderLight: 0.40, borderChroma: 0.20}
	subtleMuseum.hash = 0
	arch, _, _ = selectMuseumArchetype(subtleMuseum, "Getty", true, provider.MattingOverrideInherit)
	assert.Equal(t, ArchetypeItalianCassetta, arch)
	subtleMuseum.hash = 1
	arch, _, _ = selectMuseumArchetype(subtleMuseum, "Getty", true, provider.MattingOverrideInherit)
	assert.Equal(t, ArchetypeFrenchSalon, arch)
	subtleMuseum.hash = 2
	arch, _, _ = selectMuseumArchetype(subtleMuseum, "Getty", true, provider.MattingOverrideInherit)
	assert.Equal(t, ArchetypeDutchCabinet, arch)

	// East Asian silk mount vs MattingOverrideOff
	asianScroll := artworkVisualStats{lum: 0.42, warmFrac: 0.18, borderLight: 0.45, borderChroma: 0.04, hash: 2}
	arch, stock, _ := selectMuseumArchetype(asianScroll, "NationalPalaceMuseum", true, provider.MattingOverrideInherit)
	assert.Equal(t, ArchetypeArchivalMat, arch)
	assert.Equal(t, MatStockAsianSilk, stock)
	archNoMat, _, _ := selectMuseumArchetype(asianScroll, "NationalPalaceMuseum", true, provider.MattingOverrideOff)
	assert.NotEqual(t, ArchetypeArchivalMat, archNoMat)

	// Works on paper: cool cotton rag vs warm antique vellum
	coolPaper := artworkVisualStats{lum: 0.78, warmFrac: 0.02, borderLight: 0.90, borderChroma: 0.04, domR: 210, domG: 210, domB: 212}
	arch, stock, _ = selectMuseumArchetype(coolPaper, "Rijksmuseum", true, provider.MattingOverrideInherit)
	assert.Equal(t, ArchetypeArchivalMat, arch)
	assert.Equal(t, MatStockCoolRag, stock)

	warmParchment := artworkVisualStats{lum: 0.62, warmFrac: 0.58, borderLight: 0.63, borderChroma: 0.20, domR: 195, domG: 168, domB: 120}
	arch, stock, _ = selectMuseumArchetype(warmParchment, "MetMuseum", true, provider.MattingOverrideInherit)
	assert.Equal(t, ArchetypeArchivalMat, arch)
	assert.Equal(t, MatStockWarmVellum, stock)

	// Non-museum sources: Monochrome photo -> ArchivalMat; color photos -> ModernFloater (Walnut / WhiteOak / PewterGraphite)
	monoPhoto := artworkVisualStats{lum: 0.48, chromaAvg: 0.02, borderLight: 0.45, borderChroma: 0.02}
	arch, _, _ = selectMuseumArchetype(monoPhoto, "Pexels", true, provider.MattingOverrideInherit)
	assert.Equal(t, ArchetypeArchivalMat, arch)

	warmPhoto := artworkVisualStats{lum: 0.40, chromaAvg: 0.22, warmFrac: 0.45, borderLight: 0.35, borderChroma: 0.25}
	arch, _, fin := selectMuseumArchetype(warmPhoto, "Pexels", true, provider.MattingOverrideInherit)
	assert.Equal(t, ArchetypeModernFloater, arch)
	assert.Equal(t, FloaterWalnut, fin)

	coolPhotoOak := artworkVisualStats{lum: 0.45, chromaAvg: 0.20, warmFrac: 0.10, borderLight: 0.40, borderChroma: 0.20, hash: 4}
	arch, _, fin = selectMuseumArchetype(coolPhotoOak, "Wallhaven", true, provider.MattingOverrideInherit)
	assert.Equal(t, ArchetypeModernFloater, arch)
	assert.Equal(t, FloaterWhiteOak, fin)

	coolPhotoPewter := artworkVisualStats{lum: 0.45, chromaAvg: 0.20, warmFrac: 0.10, borderLight: 0.40, borderChroma: 0.20, hash: 5}
	arch, _, fin = selectMuseumArchetype(coolPhotoPewter, "Wallhaven", true, provider.MattingOverrideInherit)
	assert.Equal(t, ArchetypeModernFloater, arch)
	assert.Equal(t, FloaterPewterGraphite, fin)

	// Explicit MattingOverrideOn forces ArchivalMat (including MatStockAsianSilk on Asian providers)
	arch, _, _ = selectMuseumArchetype(darkChiaroscuro, "Rijksmuseum", false, provider.MattingOverrideOn)
	assert.Equal(t, ArchetypeArchivalMat, arch)
	arch, stock, _ = selectMuseumArchetype(asianScroll, "NationalPalaceMuseum", false, provider.MattingOverrideOn)
	assert.Equal(t, ArchetypeArchivalMat, arch)
	assert.Equal(t, MatStockAsianSilk, stock)

	// Edge helpers: clampFrameU8 (<0, >255), nil-cfg VirtualFramer, WallColorOverrideAlgorithmic & lum==0
	assert.Equal(t, uint8(0), clampFrameU8(-5))
	assert.Equal(t, uint8(255), clampFrameU8(300))
	nilCfgFramer := NewVirtualFramer(new(MockImageProcessor), nil)
	m, _ := nilCfgFramer.framingModeAndTuning()
	assert.Equal(t, FramingOff, m)
	wc := nilCfgFramer.calculateWallColorFromStats(artworkVisualStats{}, provider.TuningOptions{WallColor: provider.WallColorOverrideAlgorithmic})
	assert.NotNil(t, wc)
	wcHiNeutral := nilCfgFramer.calculateWallColorFromStats(artworkVisualStats{lum: 0.8}, provider.TuningOptions{WallColor: provider.WallColorOverrideNeutral})
	assert.Equal(t, color.RGBA{40, 40, 45, 255}, wcHiNeutral)
}

func TestVirtualFramer_RenderAllFiveArchetypesEndToEnd(t *testing.T) {
	ResetConfig()
	cfg := newConfig(NewMockPreferences(), EditionPolicy{Lite: false})
	cfg.SetVirtualFramingMode(FramingBalanced)
	cfg.SetVirtualPaperMatting(true)
	cfg.SetVirtualFrameSize(0.88)
	cfg.SetVirtualWallColor(WallAlgorithmic)
	cfg.SetMuseumFraming("NationalPalaceMuseum", true)

	mockProc := new(MockImageProcessor)
	framer := NewVirtualFramer(mockProc, cfg)

	// Passthrough DecodeImage / EncodeImage coverage
	mockProc.On("DecodeImage", mock.Anything, []byte("abc"), "image/jpeg").Return(createColoredTestImage(16, 16, color.Black), "jpeg", nil).Once()
	_, fmtStr, decErr := framer.DecodeImage(context.Background(), []byte("abc"), "image/jpeg")
	assert.NoError(t, decErr)
	assert.Equal(t, "jpeg", fmtStr)

	sample16 := createColoredTestImage(16, 16, color.White)
	mockProc.On("EncodeImage", mock.Anything, sample16, "image/png").Return([]byte("png"), nil).Once()
	encBytes, encErr := framer.EncodeImage(context.Background(), sample16, "image/png")
	assert.NoError(t, encErr)
	assert.Equal(t, []byte("png"), encBytes)

	// CheckCompatibility rescue when MuseumFraming is enabled even if fallback mode is Off
	cfg.SetVirtualFramingMode(FramingOff)
	mockProc.On("CheckCompatibility", 400, 400, 688, 288).Return(fmt.Errorf("aspect mismatch")).Once()
	assert.ErrorIs(t, framer.CheckCompatibility(400, 400, 688, 288), ErrRequiresVirtualFraming)
	cfg.SetVirtualFramingMode(FramingBalanced)

	// Helper to render an image with provider context and capture VirtualFramed + VirtualMatted flags
	renderWithProvider := func(src image.Image, prov string, opts provider.TuningOptions) (image.Image, bool, bool) {
		var framed, matted bool
		ctx := context.WithValue(context.Background(), provider.ProviderIDKey, prov)
		ctx = context.WithValue(ctx, provider.VirtualFramedKey, &framed)
		ctx = context.WithValue(ctx, provider.VirtualMattedKey, &matted)
		out, err := framer.FitImage(ctx, src, 320, 200, opts)
		assert.NoError(t, err)
		assert.NotNil(t, out)
		return out, framed, matted
	}

	// 1. Dutch Cabinet (low-key dark Rijksmuseum canvas, WallNeutral -> bright Slate White wall vignette branch)
	darkCanvas := createColoredTestImage(220, 220, color.RGBA{22, 18, 16, 255}).(*image.RGBA)
	for y := 70; y < 150; y++ {
		for x := 70; x < 150; x++ {
			darkCanvas.SetRGBA(x, y, color.RGBA{110, 75, 42, 255})
		}
	}
	outDutch, framed, matted := renderWithProvider(darkCanvas, "Rijksmuseum", provider.TuningOptions{
		FrameOverride: provider.FrameOverrideForceOn,
		WallColor:     provider.WallColorOverrideNeutral,
	})
	assert.True(t, framed)
	assert.False(t, matted)
	assert.Equal(t, 320, outDutch.Bounds().Dx())

	// 2. French Salon & Italian Cassetta (exercise both blue-dominant Prussian cassetta, warm sienna cassetta, and French 3-flute + Belgian linen)
	blueCanvas := createColoredTestImage(220, 220, color.RGBA{95, 130, 185, 255}).(*image.RGBA)
	warmCanvas := createColoredTestImage(220, 220, color.RGBA{185, 118, 72, 255}).(*image.RGBA)
	// Deterministically render both FrenchSalon and ItalianCassetta directly via renderGalleryWall
	outFrench, fMat, fArch, err := framer.renderGalleryWall(warmCanvas, 320, 200, "MetMuseum", provider.TuningOptions{
		FrameOverride: provider.FrameOverrideForceOn,
		WallColor:     provider.WallColorOverrideNeutral,
	})
	assert.NoError(t, err)
	assert.False(t, fMat)
	assert.Contains(t, []MuseumArchetype{ArchetypeFrenchSalon, ArchetypeItalianCassetta}, fArch)
	assert.NotNil(t, outFrench)

	// Explicitly exercise shadeArchetypeRailPixel & buildArchetypeInterior across all 5 archetypes and sub-variants
	blueStats := analyzeArtworkStats(blueCanvas)
	warmStats := analyzeArtworkStats(warmCanvas)
	darkStats := analyzeArtworkStats(darkCanvas)
	smallArt := imaging.Resize(warmCanvas, 120, 100, imaging.Linear)

	for _, tc := range []struct {
		arch MuseumArchetype
		mat  ArchivalMatStock
		fin  FloaterFinish
		st   artworkVisualStats
	}{
		{ArchetypeDutchCabinet, MatStockCoolRag, FloaterPewterGraphite, darkStats},
		{ArchetypeFrenchSalon, MatStockWarmVellum, FloaterWalnut, darkStats},
		{ArchetypeFrenchSalon, MatStockWarmVellum, FloaterWalnut, warmStats},
		{ArchetypeItalianCassetta, MatStockWarmVellum, FloaterWalnut, blueStats},
		{ArchetypeItalianCassetta, MatStockWarmVellum, FloaterWalnut, warmStats},
		{ArchetypeItalianCassetta, MatStockCoolRag, FloaterPewterGraphite, artworkVisualStats{lum: 0.45, warmFrac: 0.10, domR: 120, domG: 120, domB: 120}},
		{ArchetypeModernFloater, MatStockCoolRag, FloaterWhiteOak, warmStats},
		{ArchetypeModernFloater, MatStockCoolRag, FloaterWalnut, warmStats},
		{ArchetypeModernFloater, MatStockCoolRag, FloaterPewterGraphite, blueStats},
		{ArchetypeArchivalMat, MatStockAsianSilk, FloaterWalnut, warmStats},
		{ArchetypeArchivalMat, MatStockWarmVellum, FloaterWalnut, warmStats},
		{ArchetypeArchivalMat, MatStockCoolRag, FloaterPewterGraphite, artworkVisualStats{lum: 0.74, chromaAvg: 0.04}},
	} {
		inter := buildArchetypeInterior(smallArt, tc.arch, 24, 24, tc.mat, tc.st)
		assert.NotNil(t, inter)
		// Sample top, bottom, left, right rails and 45-degree corner miter
		for _, pt := range [][2]int{{60, 2}, {60, 12}, {60, 22}, {60, 145}, {4, 70}, {164, 70}, {8, 8}} {
			c := shadeArchetypeRailPixel(pt[0], pt[1], 168, 148, 24.0, -0.46, -0.69, 0.56, tc.arch, tc.mat, tc.fin, tc.st)
			assert.Equal(t, uint8(255), c.A)
		}
	}

	// 3. East Asian NationalPalaceMuseum triggers MuseumFraming mode automatically (FrameOverrideInherit) + Mulberry Silk Mount
	npmScroll := createColoredTestImage(220, 180, color.RGBA{150, 138, 112, 255})
	_, npmFramed, npmMatted := renderWithProvider(npmScroll, "NationalPalaceMuseum", provider.TuningOptions{})
	assert.True(t, npmFramed)
	assert.True(t, npmMatted)

	// 4. Non-museum Pexels color image -> ModernFloater (unmatted)
	pexelsColor := createColoredTestImage(220, 220, color.RGBA{180, 60, 50, 255})
	_, pexFramed, pexMatted := renderWithProvider(pexelsColor, "Pexels", provider.TuningOptions{FrameOverride: provider.FrameOverrideForceOn})
	assert.True(t, pexFramed)
	assert.False(t, pexMatted)

	// 5. Store FrameArchetypesV1 appearance flag triggers derivative healing on framed images while syncing unframed in-place
	assert.True(t, isFrameAppearanceFlag("FrameArchetypesV1"))
	assert.True(t, isProcessingMetadataFlag("VirtualMatted:3440x1440"))
}

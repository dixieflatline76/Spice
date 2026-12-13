package wallpaper

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"testing"

	"github.com/disintegration/imaging"
	"github.com/dixieflatline76/Spice/v2/pkg/provider"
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

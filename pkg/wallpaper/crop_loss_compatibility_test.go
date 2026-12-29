package wallpaper

import (
	"context"
	"image"
	"os"
	"path/filepath"
	"testing"

	"github.com/dixieflatline76/Spice/v3/asset"
	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	pigo "github.com/esimov/pigo/core"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCropLoss_QualityModeMatrixAcrossAllMonitorGeometries(t *testing.T) {
	ResetConfig()
	cfg := GetConfig(NewMockPreferences())
	cfg.SetSmartFit(true)
	cfg.SetSmartFitMode(SmartFitNormal)
	cfg.SetVirtualFramingMode(FramingBalanced)

	mockOS := new(MockOS)
	baseProc := NewSmartImageProcessor(mockOS, cfg, nil)
	framer := NewVirtualFramer(baseProc, cfg)

	tests := []struct {
		name             string
		imgW, imgH       int
		monW, monH       int
		wantDirectCropOK bool // SmartImageProcessor.CheckCompatibility == nil
		wantFramedRescue bool // VirtualFramer.CheckCompatibility == ErrRequiresVirtualFraming
	}{
		// --- 21.5:9 Ultrawide (3440x1440): Quality supports landscape down to 3:2 (<=38%, no squares/portraits) ---
		{
			name: "Ultrawide 3440x1440 + 16:9 4K (25.6% loss) -> Full-Bleed Crop",
			imgW: 3840, imgH: 2160, monW: 3440, monH: 1440,
			wantDirectCropOK: true, wantFramedRescue: false,
		},
		{
			name: "Ultrawide 3440x1440 + 16:10 (33.0% loss) -> Full-Bleed Crop",
			imgW: 3840, imgH: 2400, monW: 3440, monH: 1440,
			wantDirectCropOK: true, wantFramedRescue: false,
		},
		{
			name: "Ultrawide 3440x1440 + 3:2 DSLR (37.2% loss) -> Full-Bleed Crop",
			imgW: 5472, imgH: 3648, monW: 3440, monH: 1440,
			wantDirectCropOK: true, wantFramedRescue: false,
		},
		{
			name: "Ultrawide 3440x1440 + The Oxbow (4000x2733, 38.7% loss <= 41%) -> Full-Bleed Crop",
			imgW: 4000, imgH: 2733, monW: 3440, monH: 1440,
			wantDirectCropOK: true, wantFramedRescue: false,
		},
		{
			name: "Ultrawide 3440x1440 + Eakins Single Sculls (3811x2667, 40.2% loss <= 41%) -> Full-Bleed Crop",
			imgW: 3811, imgH: 2667, monW: 3440, monH: 1440,
			wantDirectCropOK: true, wantFramedRescue: false,
		},
		{
			name: "Ultrawide 3440x1440 + Chambrette Lidded Box (10453x7597, 42.4% loss > 41%, shapeFit 0.576 >= 0.50) -> Framed in Balanced",
			imgW: 10453, imgH: 7597, monW: 3440, monH: 1440,
			wantDirectCropOK: false, wantFramedRescue: true,
		},
		{
			name: "Ultrawide 3440x1440 + 4:3 Art (44.2% loss > 41%, shapeFit 0.558 >= 0.50) -> Framed in Balanced",
			imgW: 3600, imgH: 2700, monW: 3440, monH: 1440,
			wantDirectCropOK: false, wantFramedRescue: true,
		},
		{
			name: "Ultrawide 3440x1440 + 5:4 Art (47.7% loss > 41%, shapeFit 0.523 >= 0.50) -> Framed in Balanced",
			imgW: 3811, imgH: 3049, monW: 3440, monH: 1440,
			wantDirectCropOK: false, wantFramedRescue: true,
		},
		{
			name: "Ultrawide 3440x1440 + 6:5 Night Watch (49.6% loss > 41%, shapeFit 0.504 >= 0.50) -> Framed in Balanced",
			imgW: 7133, imgH: 5922, monW: 3440, monH: 1440,
			wantDirectCropOK: false, wantFramedRescue: true,
		},
		{
			name: "Ultrawide 3440x1440 + 1:1 Square (shapeFit 0.419 < 0.50) -> Rejected in Balanced",
			imgW: 4000, imgH: 4000, monW: 3440, monH: 1440,
			wantDirectCropOK: false, wantFramedRescue: false,
		},
		{
			name: "Ultrawide 3440x1440 + 0.97:1 White Kimono (4543x4678, shapeFit 0.406 < 0.50) -> Rejected in Balanced",
			imgW: 4543, imgH: 4678, monW: 3440, monH: 1440,
			wantDirectCropOK: false, wantFramedRescue: false,
		},
		{
			name: "Ultrawide 3440x1440 + 2:3 Portrait (shapeFit 0.279 < 0.52) -> Rejected in Balanced",
			imgW: 3440, imgH: 5160, monW: 3440, monH: 1440,
			wantDirectCropOK: false, wantFramedRescue: false,
		},

		// --- 16:9 Standard (3840x2160) ---
		{
			name: "16:9 4K + 3:2 DSLR (15.6% loss) -> Full-Bleed Crop",
			imgW: 5472, imgH: 3648, monW: 3840, monH: 2160,
			wantDirectCropOK: true, wantFramedRescue: false,
		},
		{
			name: "16:9 4K + 4:3 (25.0% loss) -> Full-Bleed Crop",
			imgW: 3840, imgH: 2880, monW: 3840, monH: 2160,
			wantDirectCropOK: true, wantFramedRescue: false,
		},
		{
			name: "16:9 4K + 5:4 (29.7% loss) -> Full-Bleed Crop",
			imgW: 3840, imgH: 3072, monW: 3840, monH: 2160,
			wantDirectCropOK: true, wantFramedRescue: false,
		},
		{
			name: "16:9 4K + 1:1 Square (shapeFit 0.563 >= 0.52) -> Framed in Balanced",
			imgW: 4000, imgH: 4000, monW: 3840, monH: 2160,
			wantDirectCropOK: false, wantFramedRescue: true,
		},
		{
			name: "16:9 4K + 0.97:1 White Kimono (4543x4678, shapeFit 0.546 >= 0.52) -> Framed in Balanced",
			imgW: 4543, imgH: 4678, monW: 3840, monH: 2160,
			wantDirectCropOK: false, wantFramedRescue: true,
		},

		// --- 16:10 MacBook (2560x1600) ---
		{
			name: "16:10 MacBook + 4:3 (16.7% loss) -> Full-Bleed Crop",
			imgW: 3200, imgH: 2400, monW: 2560, monH: 1600,
			wantDirectCropOK: true, wantFramedRescue: false,
		},
		{
			name: "16:10 MacBook + 1:1 Square (37.5% loss, blocked by no-square rule in Quality) -> Framed",
			imgW: 3000, imgH: 3000, monW: 2560, monH: 1600,
			wantDirectCropOK: false, wantFramedRescue: true,
		},

		// --- 10:16 Vertical Portrait Display 2 (1600x2560) ---
		{
			name: "10:16 Portrait + 2:3 DSLR Portrait (6.3% loss) -> Full-Bleed Crop",
			imgW: 2000, imgH: 3000, monW: 1600, monH: 2560,
			wantDirectCropOK: true, wantFramedRescue: false,
		},
		{
			name: "10:16 Portrait + 3:4 Smartphone Portrait (16.7% loss) -> Full-Bleed Crop",
			imgW: 3072, imgH: 4080, monW: 1600, monH: 2560,
			wantDirectCropOK: true, wantFramedRescue: false,
		},
		{
			name: "10:16 Portrait + 4:5 Portrait (21.9% loss) -> Full-Bleed Crop",
			imgW: 2400, imgH: 3000, monW: 1600, monH: 2560,
			wantDirectCropOK: true, wantFramedRescue: false,
		},
		{
			name: "10:16 Portrait + 1:2.5 Hanging Scroll (36.0% loss <= 38%) -> Full-Bleed Crop",
			imgW: 1600, imgH: 4000, monW: 1600, monH: 2560,
			wantDirectCropOK: true, wantFramedRescue: false,
		},
		{
			name: "10:16 Portrait + 1:2.65 Hanging Scroll (39.6% loss <= 41%) -> Full-Bleed Crop",
			imgW: 1600, imgH: 4240, monW: 1600, monH: 2560,
			wantDirectCropOK: true, wantFramedRescue: false,
		},
		{
			name: "10:16 Portrait + 1:2.8 Tall Scroll (42.9% loss > 41%, shapeFit 0.571 >= 0.50) -> Framed in Balanced",
			imgW: 1600, imgH: 4480, monW: 1600, monH: 2560,
			wantDirectCropOK: false, wantFramedRescue: true,
		},
		{
			name: "10:16 Portrait + 1:3.0 Tall Scroll (46.7% loss > 41%, shapeFit 0.533 >= 0.50) -> Framed in Balanced",
			imgW: 1600, imgH: 4800, monW: 1600, monH: 2560,
			wantDirectCropOK: false, wantFramedRescue: true,
		},
		{
			name: "10:16 Portrait + 1:1 Square (37.5% loss, blocked by no-square rule in Quality) -> Framed",
			imgW: 3000, imgH: 3000, monW: 1600, monH: 2560,
			wantDirectCropOK: false, wantFramedRescue: true,
		},
		{
			name: "10:16 Portrait + 3:2 Landscape (opposite orientation) -> Rejected in Balanced",
			imgW: 3840, imgH: 2560, monW: 1600, monH: 2560,
			wantDirectCropOK: false, wantFramedRescue: false,
		},
		{
			name: "10:16 Portrait + 5:4 Fur Traders Landscape (3811x3049, opposite orientation) -> Rejected in Balanced",
			imgW: 3811, imgH: 3049, monW: 1600, monH: 2560,
			wantDirectCropOK: false, wantFramedRescue: false,
		},
		{
			name: "10:16 Portrait + 6:5 Night Watch Landscape (7133x5922, opposite orientation) -> Rejected in Balanced",
			imgW: 7133, imgH: 5922, monW: 1600, monH: 2560,
			wantDirectCropOK: false, wantFramedRescue: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg.SetVirtualFramingMode(FramingBalanced)
			directErr := baseProc.CheckCompatibility(tc.imgW, tc.imgH, tc.monW, tc.monH)
			frameErr := framer.CheckCompatibility(tc.imgW, tc.imgH, tc.monW, tc.monH)

			if tc.wantDirectCropOK {
				assert.NoError(t, directErr)
				assert.NoError(t, frameErr)
			} else {
				require.Error(t, directErr, "Expected SmartFit Quality mode to reject non-conforming aspect/orientation")
				if tc.wantFramedRescue {
					assert.ErrorIs(t, frameErr, ErrRequiresVirtualFraming)
				} else {
					assert.Error(t, frameErr)
					assert.NotErrorIs(t, frameErr, ErrRequiresVirtualFraming)
				}
				cfg.SetVirtualFramingMode(FramingOff)
				offErr := framer.CheckCompatibility(tc.imgW, tc.imgH, tc.monW, tc.monH)
				assert.Error(t, offErr)
				assert.NotErrorIs(t, offErr, ErrRequiresVirtualFraming)
			}
		})
	}

	// Verify VirtualFramer.FitImage allows <= 41% wide landscapes full-bleed in Quality, while framing 4:3 (44.2%) and 5:4 (47.7%) paintings
	cfg.SetVirtualFramingMode(FramingBalanced)
	oxbowLandscape := createNoisyImage(572, 391) // ~1.463:1 The Oxbow on 21.5:9 (382x160) -> 38.7% <= 41% -> full-bleed
	var oxbowFramed bool
	_, err := framer.FitImage(context.WithValue(context.Background(), provider.VirtualFramedKey, &oxbowFramed), oxbowLandscape, 382, 160, provider.TuningOptions{})
	require.NoError(t, err)
	assert.False(t, oxbowFramed, "Wide 1.46:1 landscape on 21.5:9 ultrawide must pass full-bleed in Quality mode (38.7%% <= 41%%)")

	art4x3 := createNoisyImage(600, 450) // 4:3 on 21.5:9 (382x160) -> 44.2% > 41%, shapeFit 0.558 >= 0.50 -> framed
	var art4x3Framed bool
	_, err = framer.FitImage(context.WithValue(context.Background(), provider.VirtualFramedKey, &art4x3Framed), art4x3, 382, 160, provider.TuningOptions{})
	require.NoError(t, err)
	assert.True(t, art4x3Framed, "4:3 canvas on 21.5:9 ultrawide must be framed in Quality+Balanced mode (44.2%% > 41%%)")

	art5x4 := createNoisyImage(600, 480) // 5:4 on 21.5:9 (382x160) -> 47.7% > 41%, shapeFit 0.524 >= 0.50 -> framed
	var art5x4Framed bool
	_, err = framer.FitImage(context.WithValue(context.Background(), provider.VirtualFramedKey, &art5x4Framed), art5x4, 382, 160, provider.TuningOptions{})
	require.NoError(t, err)
	assert.True(t, art5x4Framed, "5:4 museum canvas on 21.5:9 ultrawide must be framed in Quality+Balanced mode (47.7%% > 41%%)")

	// Aggressive Virtual Framing loosens shapeFit to 0.28 (rescuing squares & 3:4 portraits on ultrawide,
	// while still blocking extreme < 0.28 ribbon scrolls).
	cfg.SetVirtualFramingMode(FramingAggressive)
	assert.ErrorIs(t, framer.CheckCompatibility(4543, 4678, 3440, 1440), ErrRequiresVirtualFraming,
		"Aggressive framing must rescue 0.97:1 White Kimono (shapeFit 0.406 >= 0.28) on 3440x1440")
	assert.ErrorIs(t, framer.CheckCompatibility(4500, 6000, 3440, 1440), ErrRequiresVirtualFraming,
		"Aggressive framing must rescue 3:4 portrait (shapeFit 0.314 >= 0.28) on 3440x1440")
	assert.ErrorIs(t, framer.CheckCompatibility(7133, 5922, 1600, 2560), ErrRequiresVirtualFraming,
		"Aggressive framing must rescue 6:5 Night Watch landscape (shapeFit 0.519 >= 0.28) on 1600x2560 portrait")
	ribbonErr := framer.CheckCompatibility(3440, 17200, 3440, 1440) // 1:5 scroll -> shapeFit 0.084 < 0.28
	require.Error(t, ribbonErr)
	assert.NotErrorIs(t, ribbonErr, ErrRequiresVirtualFraming,
		"Aggressive framing must reject extreme 1:5 ribbon aspect ratios (shapeFit 0.084 < 0.28)")
}

func TestCropLoss_FlexibilityModeAllowsUpToSquareAndBlocksOppositeOrientation(t *testing.T) {
	ResetConfig()
	cfg := GetConfig(NewMockPreferences())
	cfg.SetSmartFit(true)
	cfg.SetSmartFitMode(SmartFitAggressive)
	cfg.SetVirtualFramingMode(FramingBalanced)

	mockOS := new(MockOS)
	baseProc := NewSmartImageProcessor(mockOS, cfg, nil)
	framer := NewVirtualFramer(baseProc, cfg)

	// 1. 4:3 & 5:4 Museum canvases on 3440x1440 -> full-bleed in Flexibility mode
	assert.NoError(t, baseProc.CheckCompatibility(8903, 6643, 3440, 1440), "4:3 painting must crop full-bleed in Flexibility")
	assert.NoError(t, baseProc.CheckCompatibility(16482, 12821, 3440, 1440), "5:4 painting must crop full-bleed in Flexibility")

	// 2. 1:1 Square on 3440x1440 (even at exact 3440x3440 zero surplus: 58.1% <= 65%) and 1600x2560 -> full-bleed in Flexibility!
	assert.NoError(t, baseProc.CheckCompatibility(3440, 3440, 3440, 1440), "Exact 3440x3440 1:1 square (zero surplus) must crop full-bleed on 21.5:9 in Flexibility")
	assert.NoError(t, framer.CheckCompatibility(3440, 3440, 3440, 1440))
	assert.NoError(t, baseProc.CheckCompatibility(3000, 3000, 1600, 2560), "1:1 square must crop full-bleed on 10:16 portrait in Flexibility")

	// 2b. 32:9 Super-Ultrawide (5120x1440): 4:3 (62.5% loss) and 5:4 (64.8% loss) pass Flexibility (<= 65%)!
	assert.NoError(t, baseProc.CheckCompatibility(5120, 3840, 5120, 1440), "4:3 landscape on 32:9 super-ultrawide (62.5% <= 65%) must pass Flexibility")
	assert.NoError(t, baseProc.CheckCompatibility(5120, 4096, 5120, 1440), "5:4 landscape on 32:9 super-ultrawide (64.8% <= 65%) must pass Flexibility")
	assert.Error(t, baseProc.CheckCompatibility(5120, 5120, 5120, 1440), "1:1 square on 32:9 super-ultrawide (71.9% > 65%) must fail Flexibility")

	squareImg := createNoisyImage(600, 600)
	var squareFramed bool
	_, err := framer.FitImage(context.WithValue(context.Background(), provider.VirtualFramedKey, &squareFramed), squareImg, 382, 160, provider.TuningOptions{})
	require.NoError(t, err)
	assert.False(t, squareFramed, "Flexibility mode must allow high-surplus 1:1 square full-bleed without forcing a frame")

	// 3. Opposite orientation MUST be rejected even with huge resolution surplus!
	assert.Error(t, baseProc.CheckCompatibility(4000, 5000, 3440, 1440), "Portrait (4:5) on 21.5:9 landscape must be rejected in Flexibility")
	assert.Error(t, baseProc.CheckCompatibility(4800, 3200, 1600, 2560), "Landscape (3:2) on 10:16 portrait must be rejected in Flexibility")
}

func TestFaceDetection_ConfidenceFloorPreservesGoldenFacesAndBlocksLowConfidenceNoise(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping golden corpus face-confidence scan in -short mode; run make test-extended")
	}
	am := asset.NewManager()
	modelData, err := am.GetModel("facefinder")
	if err != nil {
		t.Skip("Facefinder model not available")
	}
	p := pigo.NewPigo()
	pigoInstance, err := p.Unpack(modelData)
	require.NoError(t, err)

	ResetConfig()
	cfg := GetConfig(NewMockPreferences())
	cfg.SetFaceCropEnabled(true)
	proc := NewSmartImageProcessor(new(MockOS), cfg, pigoInstance)

	assert.GreaterOrEqual(t, cfg.GetTuning().FaceDetectConfidence, 16.0,
		"Compiled FaceDetectConfidence must sit above Q 10.3-13.5 foliage/porcelain phantom face detections")

	for _, relPath := range []string{
		filepath.Join("testdata", "face.png"),
		filepath.Join("testdata", "golden", "ClevelandMuseum_135428.jpg"),
		filepath.Join("testdata", "golden", "wallhaven-k8l1w6.jpg"),
		filepath.Join("testdata", "golden", "wallhaven-z8wxyy.jpg"),
	} {
		f, openErr := os.Open(relPath)
		if openErr != nil {
			continue
		}
		img, _, decErr := image.Decode(f)
		_ = f.Close()
		require.NoError(t, decErr)

		box, q, scale, faceErr := proc.findBestFaceWithStats(img)
		t.Logf("%s -> err=%v Q=%.2f scale=%d box=%v", relPath, faceErr, q, scale, box)
		require.NoError(t, faceErr, "Expected real face in %s to survive FaceDetectConfidence", relPath)
		assert.False(t, box.Empty())
	}
}

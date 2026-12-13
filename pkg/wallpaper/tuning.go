package wallpaper

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/dixieflatline76/Spice/v2/util/log"
)

// TuningFileName is the optional local JSON override file read from Spice's working directory
// (e.g. %LOCALAPPDATA%\Spice\tuning.json or ~/Library/Application Support/Spice/tuning.json).
const TuningFileName = "tuning.json"

// TuningConfig holds internal engine thresholds for image compatibility, face detection, and cropping.
// Compiled defaults live in DefaultTuningConfig() and are never persisted into user preferences.json;
// developers or power users may drop an optional tuning.json into Spice's working directory to override fields.
type TuningConfig struct {
	// Smart Fit 2.1 (Orientation-symmetric multiplicative crop-loss fractions in (0.0, 1.0))
	MaxQualityCropLoss         float64 `json:"max_quality_crop_loss"`         // Default: 0.41 (Admits matching-orientation down to 1.41:1 wide landscapes [3:2 37.2%, Oxbow 38.7%, Eakins 40.2%] on 21.5:9 ultrawide; routes 4:3 [44.2%] to Balanced framing)
	FlexibilityAbsoluteMaxLoss float64 `json:"flexibility_absolute_max_loss"` // Default: 0.65 (Admits non-opposite orientation down to 1:1 Square [58.1%] on 21.5:9 and 5:4 [64.8%] on 32:9 super-ultrawide)

	// Virtual Framing Rescue (Unified display-relative shapeFit = min(A_img/A_sys, A_sys/A_img) in (0.0, 1.0))
	BalancedFramingMinShapeFit   float64 `json:"balanced_framing_min_shape_fit"`   // Default: 0.50 (Frames 4:3 [0.558], 5:4 [0.523] & 6:5 [0.504] on 21.5:9 while skipping 1:1 squares [0.419]; frames 1:1 squares on 16:9 [0.563] & 10:16 [0.625])
	AggressiveFramingMinShapeFit float64 `json:"aggressive_framing_min_shape_fit"` // Default: 0.28 (Rescues squares & portraits on ultrawide while blocking < 28% ribbon/scroll aspect ratios)

	// Engine Provider Cooldown / Circuit Breaker
	ProviderFailureThreshold int `json:"provider_failure_threshold"` // Default: 3 consecutive upstream errors (HTTP 403/5xx or remote timeout; HTTP 429 trips on 1st hit)
	ProviderCooldownSeconds  int `json:"provider_cooldown_seconds"`  // Default: 900 (15 minutes)

	// Dual Safety (v1.6.2)
	MinEnergyThreshold           float64 `json:"min_energy_threshold"`             // Default: 0.05
	FeetGuardRatio               float64 `json:"feet_guard_ratio"`                 // Default: 0.5
	FeetGuardSlackThreshold      float64 `json:"feet_guard_slack_threshold"`       // Default: 0.8
	FeetGuardSlackRelaxed        float64 `json:"feet_guard_slack_relaxed"`         // Default: 1.0
	FeetGuardHighEnergyThreshold float64 `json:"feet_guard_high_energy_threshold"` // Default: 0.2
	EnergyThumbSize              int     `json:"energy_thumb_size"`                // Default: 128

	// Face Logic (v1.6.1+)
	FaceRescueQThreshold    float32 `json:"face_rescue_q_threshold"`    // Default: 20.0
	FaceBottomEdgeThreshold float64 `json:"face_bottom_edge_threshold"` // Default: 0.7 (Bottom 30% danger zone)
	FaceBottomEdgeMinQ      float32 `json:"face_bottom_edge_min_q"`     // Default: 20.0
	FaceIoUThreshold        float64 `json:"face_iou_threshold"`         // Default: 0.2
	FaceScaleFactor         float64 `json:"face_scale_factor"`          // Default: 1.1
	FaceDetectConfidence    float64 `json:"face_detect_confidence"`     // Default: 17.5 (Filters Q 10-14 foliage/ceramic phantom detections while preserving Q>=19.3 painted 3/4 faces)
	FaceDetectMinSizePct    int     `json:"face_detect_min_size_pct"`   // Default: 1 (1% of min dim)
	FaceDetectShift         float64 `json:"face_detect_shift"`          // Default: 0.1

	// Encoding
	EncodingQuality int `json:"encoding_quality"` // Default: 95

	// Crop Anchor
	AnchorBlendFace   float64 `json:"anchor_blend_face"`    // Default: 0.6 (60% anchor, 40% face)
	AnchorBlendNoFace float64 `json:"anchor_blend_no_face"` // Default: 0.85 (85% anchor, 15% center)
}

// DefaultTuningConfig returns the compiled baseline tuning values.
func DefaultTuningConfig() TuningConfig {
	return TuningConfig{
		MaxQualityCropLoss:           0.41,
		FlexibilityAbsoluteMaxLoss:   0.65,
		BalancedFramingMinShapeFit:   0.50,
		AggressiveFramingMinShapeFit: 0.28,
		ProviderFailureThreshold:     3,
		ProviderCooldownSeconds:      900,
		MinEnergyThreshold:           0.05,
		FeetGuardRatio:               0.5,
		FeetGuardSlackThreshold:      0.8,
		FeetGuardSlackRelaxed:        1.0,
		FeetGuardHighEnergyThreshold: 0.2,
		EnergyThumbSize:              128,
		FaceRescueQThreshold:         20.0,
		FaceBottomEdgeThreshold:      0.7,
		FaceBottomEdgeMinQ:           20.0,
		FaceIoUThreshold:             0.2,
		FaceScaleFactor:              1.1,
		FaceDetectConfidence:         17.5,
		FaceDetectMinSizePct:         1,
		FaceDetectShift:              0.1,
		EncodingQuality:              95,
		AnchorBlendFace:              0.6,
		AnchorBlendNoFace:            0.85,
	}
}

// LoadTuningConfig returns DefaultTuningConfig() overlaid with any optional <dir>/tuning.json file.
// Missing files silently use defaults; malformed files or out-of-range fields fall back safely.
func LoadTuningConfig(dir string) TuningConfig {
	cfg := DefaultTuningConfig()
	if dir == "" {
		return cfg
	}

	path := filepath.Join(dir, TuningFileName)
	data, err := os.ReadFile(path) //nolint:gosec // G304: Intentional read of tuning.json from Spice working directory
	if err != nil {
		if !os.IsNotExist(err) {
			log.Printf("Warning: Failed to read %s: %v (using compiled tuning defaults)", path, err)
		}
		return cfg
	}

	if err := json.Unmarshal(data, &cfg); err != nil {
		log.Printf("Warning: Malformed %s: %v (using compiled tuning defaults)", path, err)
		return DefaultTuningConfig()
	}

	cfg.sanitize()
	log.Printf("Loaded tuning overrides from %s (MaxQualityCropLoss=%.2f, FlexibilityAbsoluteMaxLoss=%.2f)",
		path, cfg.MaxQualityCropLoss, cfg.FlexibilityAbsoluteMaxLoss)
	return cfg
}

func (t *TuningConfig) sanitize() {
	def := DefaultTuningConfig()
	if t.MaxQualityCropLoss <= 0 || t.MaxQualityCropLoss >= 1.0 {
		t.MaxQualityCropLoss = def.MaxQualityCropLoss
	}
	if t.FlexibilityAbsoluteMaxLoss <= 0 || t.FlexibilityAbsoluteMaxLoss >= 1.0 {
		t.FlexibilityAbsoluteMaxLoss = def.FlexibilityAbsoluteMaxLoss
	}
	if t.BalancedFramingMinShapeFit <= 0 || t.BalancedFramingMinShapeFit >= 1.0 {
		t.BalancedFramingMinShapeFit = def.BalancedFramingMinShapeFit
	}
	if t.AggressiveFramingMinShapeFit <= 0 || t.AggressiveFramingMinShapeFit >= 1.0 {
		t.AggressiveFramingMinShapeFit = def.AggressiveFramingMinShapeFit
	}
	if t.ProviderFailureThreshold <= 0 || t.ProviderFailureThreshold > 100 {
		t.ProviderFailureThreshold = def.ProviderFailureThreshold
	}
	if t.ProviderCooldownSeconds <= 0 || t.ProviderCooldownSeconds > 86400 {
		t.ProviderCooldownSeconds = def.ProviderCooldownSeconds
	}
	if t.MinEnergyThreshold < 0 || t.MinEnergyThreshold > 1.0 {
		t.MinEnergyThreshold = def.MinEnergyThreshold
	}
	if t.FeetGuardRatio <= 0 || t.FeetGuardRatio > 1.0 {
		t.FeetGuardRatio = def.FeetGuardRatio
	}
	if t.FeetGuardSlackThreshold <= 0 || t.FeetGuardSlackThreshold > 1.0 {
		t.FeetGuardSlackThreshold = def.FeetGuardSlackThreshold
	}
	if t.FeetGuardSlackRelaxed <= 0 || t.FeetGuardSlackRelaxed > 1.0 {
		t.FeetGuardSlackRelaxed = def.FeetGuardSlackRelaxed
	}
	if t.FeetGuardHighEnergyThreshold < 0 || t.FeetGuardHighEnergyThreshold > 1.0 {
		t.FeetGuardHighEnergyThreshold = def.FeetGuardHighEnergyThreshold
	}
	if t.EnergyThumbSize <= 0 || t.EnergyThumbSize > 2048 {
		t.EnergyThumbSize = def.EnergyThumbSize
	}
	if t.FaceRescueQThreshold <= 0 {
		t.FaceRescueQThreshold = def.FaceRescueQThreshold
	}
	if t.FaceBottomEdgeThreshold <= 0 || t.FaceBottomEdgeThreshold > 1.0 {
		t.FaceBottomEdgeThreshold = def.FaceBottomEdgeThreshold
	}
	if t.FaceBottomEdgeMinQ <= 0 {
		t.FaceBottomEdgeMinQ = def.FaceBottomEdgeMinQ
	}
	if t.FaceIoUThreshold <= 0 || t.FaceIoUThreshold > 1.0 {
		t.FaceIoUThreshold = def.FaceIoUThreshold
	}
	if t.FaceScaleFactor <= 1.0 || t.FaceScaleFactor > 2.0 {
		t.FaceScaleFactor = def.FaceScaleFactor
	}
	if t.FaceDetectConfidence <= 0 {
		t.FaceDetectConfidence = def.FaceDetectConfidence
	}
	if t.FaceDetectMinSizePct <= 0 || t.FaceDetectMinSizePct > 100 {
		t.FaceDetectMinSizePct = def.FaceDetectMinSizePct
	}
	if t.FaceDetectShift <= 0 || t.FaceDetectShift > 1.0 {
		t.FaceDetectShift = def.FaceDetectShift
	}
	if t.EncodingQuality <= 0 || t.EncodingQuality > 100 {
		t.EncodingQuality = def.EncodingQuality
	}
	if t.AnchorBlendFace <= 0 || t.AnchorBlendFace > 1.0 {
		t.AnchorBlendFace = def.AnchorBlendFace
	}
	if t.AnchorBlendNoFace <= 0 || t.AnchorBlendNoFace > 1.0 {
		t.AnchorBlendNoFace = def.AnchorBlendNoFace
	}
}

func (t TuningConfig) effectiveMaxQualityCropLoss() float64 {
	if t.MaxQualityCropLoss > 0 && t.MaxQualityCropLoss < 1.0 {
		return t.MaxQualityCropLoss
	}
	return 0.41
}

func (t TuningConfig) effectiveFaceDetectConfidence() float64 {
	if t.FaceDetectConfidence > 0 {
		return t.FaceDetectConfidence
	}
	return 17.5
}

func (t TuningConfig) effectiveFlexibilityAbsoluteMaxLoss() float64 {
	if t.FlexibilityAbsoluteMaxLoss > 0 && t.FlexibilityAbsoluteMaxLoss < 1.0 {
		return t.FlexibilityAbsoluteMaxLoss
	}
	return 0.65
}

func (t TuningConfig) effectiveEncodingQuality() int {
	if t.EncodingQuality > 0 && t.EncodingQuality <= 100 {
		return t.EncodingQuality
	}
	return 95
}

func (t TuningConfig) effectiveEnergyThumbSize() int {
	if t.EnergyThumbSize > 0 {
		return t.EnergyThumbSize
	}
	return 128
}

func (t TuningConfig) effectiveBalancedFramingMinShapeFit() float64 {
	if t.BalancedFramingMinShapeFit > 0 && t.BalancedFramingMinShapeFit < 1.0 {
		return t.BalancedFramingMinShapeFit
	}
	return 0.50
}

func (t TuningConfig) effectiveAggressiveFramingMinShapeFit() float64 {
	if t.AggressiveFramingMinShapeFit > 0 && t.AggressiveFramingMinShapeFit < 1.0 {
		return t.AggressiveFramingMinShapeFit
	}
	return 0.28
}

func (t TuningConfig) effectiveProviderFailureThreshold() int {
	if t.ProviderFailureThreshold > 0 && t.ProviderFailureThreshold <= 100 {
		return t.ProviderFailureThreshold
	}
	return 3
}

func (t TuningConfig) effectiveProviderCooldownDuration() time.Duration {
	if t.ProviderCooldownSeconds > 0 && t.ProviderCooldownSeconds <= 86400 {
		return time.Duration(t.ProviderCooldownSeconds) * time.Second
	}
	return 900 * time.Second
}

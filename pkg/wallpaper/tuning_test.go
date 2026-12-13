package wallpaper

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDefaultTuningConfig(t *testing.T) {
	cfg := DefaultTuningConfig()

	// Verify defaults for refactored params
	assert.Equal(t, 17.5, cfg.FaceDetectConfidence, "FaceDetectConfidence should be 17.5 (rejecting Q 10-14 foliage/ceramic hallucinations while preserving Q>=19.3 painted 3/4 faces)")
	assert.Equal(t, 1, cfg.FaceDetectMinSizePct, "FaceDetectMinSizePct should be 1")
	assert.Equal(t, 0.1, cfg.FaceDetectShift, "FaceDetectShift should be 0.1")

	// Verify crop-loss, framing shapeFit, cooldown & energy defaults
	assert.InDelta(t, 0.41, cfg.MaxQualityCropLoss, 0.001, "MaxQualityCropLoss should be 0.41 (down to 1.41:1 wide landscapes on 21.5:9, routing 4:3 to framing)")
	assert.InDelta(t, 0.65, cfg.FlexibilityAbsoluteMaxLoss, 0.001, "FlexibilityAbsoluteMaxLoss should be 0.65 (down to 1:1 on 21.5:9 and 5:4 on 32:9)")
	assert.InDelta(t, 0.50, cfg.BalancedFramingMinShapeFit, 0.001, "BalancedFramingMinShapeFit should be 0.50")
	assert.InDelta(t, 0.28, cfg.AggressiveFramingMinShapeFit, 0.001, "AggressiveFramingMinShapeFit should be 0.28")
	assert.Equal(t, 3, cfg.ProviderFailureThreshold, "ProviderFailureThreshold should be 3")
	assert.Equal(t, 900, cfg.ProviderCooldownSeconds, "ProviderCooldownSeconds should be 900")
	assert.Equal(t, 0.05, cfg.MinEnergyThreshold, "MinEnergyThreshold should be 0.05")
	assert.Equal(t, 0.2, cfg.FeetGuardHighEnergyThreshold, "FeetGuardHighEnergyThreshold should be 0.2")
}

func TestTuningConfig_IgnoresStalePreferencesAndNeverPersistsTuningToPrefs(t *testing.T) {
	prefs := NewMockPreferences()
	prefs.SetString(WallhavenConfigPrefKey, `{
		"virtual_frame_size": 0.85,
		"virtual_framing_fallback": true,
		"tuning": {
			"aspect_threshold": 0.9,
			"max_quality_crop_loss": 0.12,
			"face_detect_confidence": 2.0
		}
	}`)

	ResetConfig()
	cfg := GetConfig(prefs)

	got := cfg.GetTuning()
	assert.InDelta(t, 0.41, got.MaxQualityCropLoss, 0.001,
		"Stale tuning block inside preferences.json must be ignored so app upgrades receive new compiled defaults")
	assert.InDelta(t, 17.5, got.FaceDetectConfidence, 0.001,
		"Stale face_detect_confidence in preferences.json must not override compiled default")

	cfg.Save()
	savedJSON := prefs.String(WallhavenConfigPrefKey)
	assert.NotContains(t, savedJSON, `"tuning"`,
		"Config.Save must not serialize internal TuningConfig constants into user preferences.json")
}

func TestTuningConfig_LoadFromDirOverlayAndBoundsClamping(t *testing.T) {
	t.Run("Missing tuning.json returns DefaultTuningConfig", func(t *testing.T) {
		got := LoadTuningConfig(t.TempDir())
		def := DefaultTuningConfig()
		assert.Equal(t, def, got)
		assert.InDelta(t, 0.41, got.MaxQualityCropLoss, 0.001)
		assert.InDelta(t, 0.65, got.FlexibilityAbsoluteMaxLoss, 0.001)
		assert.InDelta(t, 17.5, got.FaceDetectConfidence, 0.001)
	})

	t.Run("Partial tuning.json overlays specified fields and preserves remaining defaults", func(t *testing.T) {
		dir := t.TempDir()
		overridePath := filepath.Join(dir, TuningFileName)
		require.NoError(t, os.WriteFile(overridePath, []byte(`{
			"max_quality_crop_loss": 0.42,
			"face_detect_confidence": 14.5
		}`), 0644))

		got := LoadTuningConfig(dir)
		assert.InDelta(t, 0.42, got.MaxQualityCropLoss, 0.001)
		assert.InDelta(t, 14.5, got.FaceDetectConfidence, 0.001)
		assert.InDelta(t, 0.65, got.FlexibilityAbsoluteMaxLoss, 0.001)
		assert.Equal(t, 95, got.EncodingQuality)
	})

	t.Run("Out-of-range values are clamped back to safe defaults", func(t *testing.T) {
		dir := t.TempDir()
		overridePath := filepath.Join(dir, TuningFileName)
		require.NoError(t, os.WriteFile(overridePath, []byte(`{
			"max_quality_crop_loss": -0.25,
			"flexibility_absolute_max_loss": 1.80,
			"balanced_framing_min_shape_fit": 1.40,
			"aggressive_framing_min_shape_fit": -0.10,
			"provider_failure_threshold": -1,
			"provider_cooldown_seconds": -5,
			"encoding_quality": 0,
			"energy_thumb_size": -10
		}`), 0644))

		got := LoadTuningConfig(dir)
		assert.InDelta(t, 0.41, got.MaxQualityCropLoss, 0.001)
		assert.InDelta(t, 0.65, got.FlexibilityAbsoluteMaxLoss, 0.001)
		assert.InDelta(t, 0.50, got.BalancedFramingMinShapeFit, 0.001)
		assert.InDelta(t, 0.28, got.AggressiveFramingMinShapeFit, 0.001)
		assert.Equal(t, 3, got.ProviderFailureThreshold)
		assert.Equal(t, 900, got.ProviderCooldownSeconds)
		assert.Equal(t, 95, got.EncodingQuality)
		assert.Equal(t, 128, got.EnergyThumbSize)
	})

	t.Run("Malformed tuning.json falls back cleanly to defaults", func(t *testing.T) {
		dir := t.TempDir()
		overridePath := filepath.Join(dir, TuningFileName)
		require.NoError(t, os.WriteFile(overridePath, []byte(`{"max_quality_crop_loss": broken`), 0644))

		got := LoadTuningConfig(dir)
		assert.Equal(t, DefaultTuningConfig(), got)
	})

	t.Run("Config.ReloadTuningFromDir updates live tuning thread-safely", func(t *testing.T) {
		ResetConfig()
		cfg := GetConfig(NewMockPreferences())
		dir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(dir, TuningFileName), []byte(`{"max_quality_crop_loss": 0.44}`), 0644))

		cfg.ReloadTuningFromDir(dir)
		assert.InDelta(t, 0.44, cfg.GetTuning().MaxQualityCropLoss, 0.001)
	})

	t.Run("BuildProcessingFlags only emits TuningFrame flag when framing shapeFit overrides defaults", func(t *testing.T) {
		ResetConfig()
		cfg := GetConfig(NewMockPreferences())
		baseFlags := cfg.BuildProcessingFlags()
		for k := range baseFlags {
			assert.NotContains(t, k, "TuningFrame_", "Default compiled framing bounds must not add cache-busting flags")
		}

		dir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(dir, TuningFileName), []byte(`{"balanced_framing_min_shape_fit": 0.45}`), 0644))
		cfg.ReloadTuningFromDir(dir)

		overriddenFlags := cfg.BuildProcessingFlags()
		foundFrameFlag := false
		for k := range overriddenFlags {
			if len(k) > 12 && k[:12] == "TuningFrame_" {
				foundFrameFlag = true
			}
		}
		assert.True(t, foundFrameFlag, "Custom framing shapeFit in tuning.json must emit TuningFrame_* flag")
	})

	t.Run("BuildProcessingFlags only emits TuningFace flag when face_detect_confidence overrides default", func(t *testing.T) {
		ResetConfig()
		cfg := GetConfig(NewMockPreferences())
		baseFlags := cfg.BuildProcessingFlags()
		for k := range baseFlags {
			assert.NotContains(t, k, "TuningFace_", "Default compiled face confidence must not add cache-busting flags")
		}

		dir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(dir, TuningFileName), []byte(`{"face_detect_confidence": 24.0}`), 0644))
		cfg.ReloadTuningFromDir(dir)

		overriddenFlags := cfg.BuildProcessingFlags()
		foundFaceFlag := false
		for k := range overriddenFlags {
			if len(k) > 11 && k[:11] == "TuningFace_" {
				foundFaceFlag = true
			}
		}
		assert.True(t, foundFaceFlag, "Custom face_detect_confidence in tuning.json must emit TuningFace_* flag")
	})
}

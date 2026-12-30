package asset

import (
	"bytes"
	"image/gif"
	"io/fs"
	"testing"

	"github.com/dixieflatline76/Spice/v3/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAskChilliMascotAssets_DecodeCleanly(t *testing.T) {
	mgr := NewManager()

	iconImg, err := mgr.GetIconImage("chilli.png")
	require.NoError(t, err)
	assert.Equal(t, 64, iconImg.Bounds().Dx())
	assert.Equal(t, 64, iconImg.Bounds().Dy())

	for _, name := range []string{"chilli_idle.gif", "chilli_thinking.gif", "chilli_confused.gif", "chilli_aha.gif"} {
		raw, err := mgr.GetRawImage(name)
		require.NoError(t, err, name)
		decoded, err := gif.DecodeAll(bytes.NewReader(raw))
		require.NoError(t, err, name)
		assert.NotEmpty(t, decoded.Image, name)
	}
}

func TestAskChilliModelFS_BuildTagIsolation(t *testing.T) {
	modelFS, ok := AskChilliModelFS()
	if config.IsLite() {
		assert.False(t, ok)
		assert.Nil(t, modelFS)
		return
	}

	require.True(t, ok)
	require.NotNil(t, modelFS)

	required := []string{
		"config.json",
		"tokenizer.json",
		"tokenizer_config.json",
		"special_tokens_map.json",
		"onnx/model_quantized.onnx",
	}
	for _, rel := range required {
		info, err := fs.Stat(modelFS, rel)
		require.NoError(t, err, "missing embedded model file %s", rel)
		assert.Greater(t, info.Size(), int64(0), "empty embedded model file %s", rel)
	}
}

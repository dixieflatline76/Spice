//go:build !lite

package asset

import (
	"embed"
	"io/fs"
)

//go:embed models/askchilli/config.json models/askchilli/tokenizer.json models/askchilli/tokenizer_config.json models/askchilli/special_tokens_map.json models/askchilli/onnx/model_quantized.onnx
var askChilliModelRaw embed.FS

// AskChilliModelFS returns the embedded Ask Chilli ONNX model filesystem in Full Edition builds.
func AskChilliModelFS() (fs.FS, bool) {
	sub, err := fs.Sub(askChilliModelRaw, "models/askchilli")
	return sub, err == nil
}

//go:build lite

package asset

import "io/fs"

// AskChilliModelFS reports unavailable in Spice Lite builds so ONNX weights are excluded (0 MB overhead).
func AskChilliModelFS() (fs.FS, bool) {
	return nil, false
}

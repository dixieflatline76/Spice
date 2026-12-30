//go:build lite

package askchilli

import (
	"context"
	"io/fs"
)

// HugotClassifier is a zero-dependency stub in Spice Lite builds so ONNX dependencies
// and model weights are completely excluded.
type HugotClassifier struct{}

// NewHugotClassifier returns a no-op classifier in Spice Lite builds.
func NewHugotClassifier(_ string, _ fs.FS) *HugotClassifier {
	return &HugotClassifier{}
}

// Warmup is a no-op in Spice Lite builds.
func (c *HugotClassifier) Warmup() error {
	return nil
}

// Classify returns empty scores in Spice Lite builds, preserving Stage-1 Hassil results.
func (c *HugotClassifier) Classify(_ context.Context, _ string) (SemanticScores, error) {
	return SemanticScores{}, nil
}

// Close is a no-op in Spice Lite builds.
func (c *HugotClassifier) Close() error {
	return nil
}

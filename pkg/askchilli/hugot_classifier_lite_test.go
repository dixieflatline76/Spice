//go:build lite

package askchilli

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHugotClassifier_LiteStub(t *testing.T) {
	cls := NewHugotClassifier(t.TempDir(), nil)
	require.NoError(t, cls.Warmup())
	scores, err := cls.Classify(context.Background(), "monet water lilies")
	require.NoError(t, err)
	assert.Equal(t, SemanticScores{}, scores)
	require.NoError(t, cls.Close())
}

//go:build !lite

package askchilli

import (
	"context"
	"errors"
	"testing"
	"testing/fstest"

	"github.com/dixieflatline76/Spice/v3/asset"
	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/knights-analytics/hugot"
	"github.com/knights-analytics/hugot/options"
	"github.com/knights-analytics/hugot/pipelines"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeTextEmbedder struct {
	fn     func(inputs []string) ([][]float32, error)
	closed bool
}

func (f *fakeTextEmbedder) Embed(inputs []string) ([][]float32, error) { return f.fn(inputs) }
func (f *fakeTextEmbedder) Close() error                               { f.closed = true; return nil }

func TestHugotClassifier_EndToEndOffline(t *testing.T) {
	modelFS, ok := asset.AskChilliModelFS()
	require.True(t, ok, "Full edition build must embed Ask Chilli ONNX weights")

	cacheDir := t.TempDir()
	cls := NewHugotClassifier(cacheDir, modelFS)
	require.NoError(t, cls.Warmup())
	defer func() { assert.NoError(t, cls.Close()) }()

	// Empty text returns zero scores cleanly.
	zero, err := cls.Classify(context.Background(), "   ")
	require.NoError(t, err)
	assert.Equal(t, SemanticScores{}, zero)

	// Canceled context short-circuits without running inference.
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = cls.Classify(cctx, "monet")
	assert.ErrorIs(t, err, context.Canceled)

	// Verify real 6-layer self-attention style classification on bare subjects.
	styleCases := []struct {
		input string
		want  provider.QueryStyle
	}{
		{"edward hopper nighthawks", provider.QueryStyleClassicArt},
		{"monet water lilies", provider.QueryStyleClassicArt},
		{"dolomites mountain sunrise photography", provider.QueryStylePhoto},
		{"cyberpunk neon city 4k", provider.QueryStyleDigitalArt},
		{"studio ghibli totoro", provider.QueryStyleAnime},
	}
	for _, tc := range styleCases {
		scores, err := cls.Classify(context.Background(), tc.input)
		require.NoError(t, err, tc.input)
		assert.Equal(t, tc.want, scores.Style, "input=%q score=%.3f margin=%.3f", tc.input, scores.StyleScore, scores.StyleMargin)
		assert.GreaterOrEqual(t, scores.StyleScore, semanticStyleMinScore, tc.input)
		assert.GreaterOrEqual(t, scores.StyleMargin, semanticStyleMinMargin, tc.input)
	}

	// Verify fuzzy control intent recovery through full Engine (Stage 1 + Stage 2).
	eng, err := NewEngine(cls)
	require.NoError(t, err)
	pCtx := sampleParseContext()

	fastBlock := eng.ParseFast("ditch this image on display 2", false, pCtx)
	refinedBlock := eng.RefineSemantic(context.Background(), fastBlock, pCtx)
	require.Len(t, refinedBlock.Clauses, 1)
	assert.Equal(t, ActionBlock, refinedBlock.Clauses[0].Action)
	assert.Equal(t, []int{2}, refinedBlock.Clauses[0].Displays)

	fastArt := eng.ParseFast("edward hopper nighthawks on display 1", false, pCtx)
	refinedArt := eng.RefineSemantic(context.Background(), fastArt, pCtx)
	require.Len(t, refinedArt.Clauses, 1)
	assert.Equal(t, ActionShowNow, refinedArt.Clauses[0].Action)
	assert.Equal(t, provider.QueryStyleClassicArt, refinedArt.Clauses[0].Style)
	assert.Equal(t, []int{1}, refinedArt.Clauses[0].Displays)

	// Close is idempotent and rejects subsequent Classify calls.
	require.NoError(t, cls.Close())
	require.NoError(t, cls.Close())
	_, err = cls.Classify(context.Background(), "monet")
	assert.Error(t, err)

	// Nil receiver Close is safe.
	var nilCls *HugotClassifier
	assert.NoError(t, nilCls.Close())

	// Broken modelFS reports clear initialization errors.
	badCls := NewHugotClassifier(t.TempDir(), fstest.MapFS{
		"config.json": {Data: []byte(`{}`)},
	})
	assert.Error(t, badCls.Warmup())
	_, err = badCls.Classify(context.Background(), "test")
	assert.Error(t, err)

	// Edge cases on vector math helpers.
	assert.Nil(t, meanNormalize(nil))
	assert.Equal(t, float32(11), dotProduct([]float32{1, 2, 3}, []float32{1, 2, 2}))
	assert.Equal(t, float32(5), dotProduct([]float32{1, 2, 3}, []float32{1, 2}))
	act, sc, mg := scoreIntentExemplars([]float32{1, 0}, map[ActionKind][][]float32{ActionNext: {{1, 0}}})
	assert.Equal(t, ActionNext, act)
	assert.InDelta(t, 1.0, sc, 0.001)
	assert.InDelta(t, 1.0, mg, 0.001)
	st, ssc, smg := scoreStyleCentroids([]float32{1, 0}, map[provider.QueryStyle][]float32{provider.QueryStylePhoto: {1, 0}})
	assert.Equal(t, provider.QueryStylePhoto, st)
	assert.InDelta(t, 1.0, ssc, 0.001)
	assert.InDelta(t, 1.0, smg, 0.001)

	// Cover injected backend error branches (stage error, intent encode error, style encode error, inference error, empty embedding).
	miniFS := fstest.MapFS{"config.json": {Data: []byte(`{}`)}}
	errStage := NewHugotClassifier("", miniFS)
	assert.Error(t, errStage.Warmup())

	callCount := 0
	clsIntentFail := NewHugotClassifier(t.TempDir(), miniFS)
	clsIntentFail.openBackend = func(_ string) (textEmbedder, error) {
		return &fakeTextEmbedder{fn: func(_ []string) ([][]float32, error) {
			return nil, errors.New("intent encode boom")
		}}, nil
	}
	assert.Error(t, clsIntentFail.Warmup())

	clsStyleFail := NewHugotClassifier(t.TempDir(), miniFS)
	clsStyleFail.openBackend = func(_ string) (textEmbedder, error) {
		return &fakeTextEmbedder{fn: func(in []string) ([][]float32, error) {
			callCount++
			if callCount > len(defaultIntentPrototypes) {
				return nil, errors.New("style encode boom")
			}
			vecs := make([][]float32, len(in))
			for i := range vecs {
				vecs[i] = []float32{1, 0}
			}
			return vecs, nil
		}}, nil
	}
	assert.Error(t, clsStyleFail.Warmup())

	clsRunErr := NewHugotClassifier(t.TempDir(), miniFS)
	initCalls := 0
	totalProtoCalls := len(defaultIntentPrototypes) + len(defaultStylePrototypes)
	clsRunErr.openBackend = func(_ string) (textEmbedder, error) {
		return &fakeTextEmbedder{fn: func(in []string) ([][]float32, error) {
			initCalls++
			if initCalls <= totalProtoCalls {
				vecs := make([][]float32, len(in))
				for i := range vecs {
					vecs[i] = []float32{1, 0}
				}
				return vecs, nil
			}
			if initCalls == totalProtoCalls+1 {
				return nil, errors.New("run boom")
			}
			return nil, nil // empty embedding
		}}, nil
	}
	require.NoError(t, clsRunErr.Warmup())
	_, err = clsRunErr.Classify(context.Background(), "hello")
	assert.Error(t, err)
	_, err = clsRunErr.Classify(context.Background(), "hello")
	assert.Error(t, err)
	assert.NoError(t, clsRunErr.Close())

	// Cover openHugotEmbedderWith session error & hugotPipeEmbedder nil-session Close & empty Embed error.
	_, err = openHugotEmbedderWith(func(...options.WithOption) (*hugot.Session, error) {
		return nil, errors.New("session init failed")
	}, t.TempDir())
	assert.Error(t, err)
	assert.NoError(t, (&hugotPipeEmbedder{}).Close())

	// Calling Embed with an empty slice, nil pipeline, or failing pipeline returns a clean error.
	_, err = (&hugotPipeEmbedder{}).Embed(nil)
	assert.Error(t, err)
	_, err = (&hugotPipeEmbedder{}).Embed([]string{"x"})
	assert.Error(t, err)
	_, err = (&hugotPipeEmbedder{
		runPipeline: func([]string) (*pipelines.FeatureExtractionOutput, error) {
			return nil, errors.New("pipeline run failed")
		},
	}).Embed([]string{"x"})
	assert.Error(t, err)
}

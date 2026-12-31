//go:build !lite

package askchilli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"strings"
	"sync"

	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/knights-analytics/hugot"
	"github.com/knights-analytics/hugot/options"
	"github.com/knights-analytics/hugot/pipelines"
)

type intentPrototype struct {
	action    ActionKind
	exemplars []string
}

type stylePrototype struct {
	style     provider.QueryStyle
	exemplars []string
}

var (
	defaultIntentPrototypes = []intentPrototype{
		{
			action: ActionNext,
			exemplars: []string{
				"give me another wallpaper",
				"skip to a different image",
				"switch to the next picture",
				"show something else next",
			},
		},
		{
			action: ActionPrev,
			exemplars: []string{
				"go back to the previous wallpaper",
				"undo wallpaper change",
				"restore the last picture",
			},
		},
		{
			action: ActionShuffle,
			exemplars: []string{
				"randomize the wallpaper deck",
				"mix up my wallpapers",
				"shuffle all pictures",
			},
		},
		{
			action: ActionPause,
			exemplars: []string{
				"freeze the wallpaper rotation",
				"stop changing backgrounds",
				"hold this screen right here",
				"freeze my screen",
			},
		},
		{
			action: ActionResume,
			exemplars: []string{
				"unfreeze wallpaper rotation",
				"start rotating backgrounds again",
				"continue changing wallpapers",
			},
		},
		{
			action: ActionFocusOn,
			exemplars: []string{
				"hide distractions with a blank screen",
				"turn on distraction free focus mode",
				"enter boss mode zen screen",
			},
		},
		{
			action: ActionFocusOff,
			exemplars: []string{
				"bring my wallpapers back",
				"exit focus mode and restore desktop",
				"turn focus mode off",
				"turn off distraction free mode",
			},
		},
		{
			action: ActionFavoriteAdd,
			exemplars: []string{
				"bookmark this wallpaper",
				"save this picture to favorites",
				"keep this image I love it",
				"star this wallpaper",
			},
		},
		{
			action: ActionFavoriteRemove,
			exemplars: []string{
				"remove this image from my bookmarks",
				"unstar current wallpaper",
				"take this out of favorites",
			},
		},
		{
			action: ActionBlock,
			exemplars: []string{
				"trash this wallpaper",
				"ditch this image",
				"never show this picture again",
				"get rid of this background",
				"delete and block current image",
			},
		},
		{
			action: ActionFrameOn,
			exemplars: []string{
				"put a museum frame around this artwork",
				"turn on gallery framing",
				"add virtual frame border",
			},
		},
		{
			action: ActionFrameOff,
			exemplars: []string{
				"remove the gallery frame border",
				"turn off virtual framing",
				"hide museum frame",
			},
		},
		{
			action: ActionOpenPrefs,
			exemplars: []string{
				"open spice settings window",
				"configure app preferences",
				"show wallpaper options",
			},
		},
		{
			action: ActionHelp,
			exemplars: []string{
				"what capabilities and commands do you support",
				"show help guide and example prompts",
				"explain how to use ask chilli assistant",
				"which museums and wallpaper sources can you search",
				"how do I save searches or exclude tags",
			},
		},
		{
			action: ActionInspect,
			exemplars: []string{
				"which artist painted the artwork on my screen",
				"identify current desktop wallpaper title and museum",
				"tell me credits for the picture on my monitor",
				"when was this painting made and what year is it from",
				"which museum or gallery did this artwork come from",
				"tell me more about this wallpaper or image",
				"what is the story and background behind this painting",
				"give me details and info on the current wallpaper",
			},
		},
		{
			action: ActionStatus,
			exemplars: []string{
				"is wallpaper rotation currently paused or active",
				"how often do backgrounds rotate and change",
				"which wallpaper catalogs and collections are enabled",
				"what sources and collections am I currently using",
				"when does the wallpaper change next",
			},
		},
		{
			action: ActionOpenSource,
			exemplars: []string{
				"open current wallpaper webpage in my browser",
				"visit museum source url for this image",
			},
		},
	}

	defaultStylePrototypes = []stylePrototype{
		{
			style: provider.QueryStyleClassicArt,
			exemplars: []string{
				"oil painting on canvas in an art museum",
				"Claude Monet impressionist water lilies painting",
				"Edward Hopper Nighthawks realist American painting",
				"Rembrandt Vermeer Dutch Golden Age portrait painting",
				"Vincent van Gogh Renoir Cezanne museum masterwork",
				"Renaissance baroque classical fine art gallery artwork",
				"Japanese ukiyo-e woodblock print Hokusai Hiroshige",
			},
		},
		{
			style: provider.QueryStylePhoto,
			exemplars: []string{
				"nature landscape photograph taken with DSLR camera",
				"mountain sunrise valley national park photography",
				"wildlife animal portrait nature photography",
				"architectural cityscape street photography at sunset",
				"ocean waves forest waterfall real world photograph",
				"aerial drone photography of autumn mountains",
			},
		},
		{
			style: provider.QueryStyleDigitalArt,
			exemplars: []string{
				"cyberpunk neon futuristic sci-fi city digital wallpaper",
				"3D rendered synthwave retrowave fantasy concept art",
				"video game environment art sci-fi spaceship render",
				"abstract geometric minimalist 4k desktop wallpaper",
				"dark futuristic neon megacity digital illustration",
			},
		},
		{
			style: provider.QueryStyleAnime,
			exemplars: []string{
				"Japanese anime scene Studio Ghibli Totoro Spirited Away",
				"anime manga character art Makoto Shinkai sky",
				"cel shaded Japanese animation fantasy anime art",
				"anime girl scenery cherry blossom manga illustration",
			},
		},
	}
)

type textEmbedder interface {
	Embed(inputs []string) ([][]float32, error)
	Close() error
}

type hugotPipeEmbedder struct {
	session     *hugot.Session
	runPipeline func([]string) (*pipelines.FeatureExtractionOutput, error)
}

func (h *hugotPipeEmbedder) Embed(inputs []string) ([][]float32, error) {
	if len(inputs) == 0 || h.runPipeline == nil {
		return nil, errors.New("empty inputs or uninitialized pipeline")
	}
	out, err := h.runPipeline(inputs)
	if err != nil {
		return nil, err
	}
	return out.Embeddings, nil
}

func (h *hugotPipeEmbedder) Close() error {
	var err error
	if h.session != nil {
		err = h.session.Destroy()
		h.session = nil
		h.runPipeline = nil
	}
	return err
}

func openHugotEmbedder(modelDir string) (textEmbedder, error) {
	return openHugotEmbedderWith(hugot.NewGoSession, modelDir)
}

func openHugotEmbedderWith(newSession func(...options.WithOption) (*hugot.Session, error), modelDir string) (textEmbedder, error) {
	sess, err := newSession()
	if err != nil {
		return nil, fmt.Errorf("create hugot go session: %w", err)
	}
	pipe, err := hugot.NewPipeline(sess, hugot.FeatureExtractionConfig{
		ModelPath:    modelDir,
		Name:         "askchilli_semantic",
		OnnxFilename: modelOnnxRelPath,
		Options:      []hugot.FeatureExtractionOption{pipelines.WithNormalization()},
	})
	if err != nil {
		_ = sess.Destroy()
		return nil, fmt.Errorf("create hugot feature pipeline: %w", err)
	}
	return &hugotPipeEmbedder{session: sess, runPipeline: pipe.RunPipeline}, nil
}

// HugotClassifier runs a pure-Go 6-layer self-attention BERT bi-encoder (via hugot.NewGoSession)
// to perform single-pass semantic intent recovery and visual QueryStyle routing completely offline.
type HugotClassifier struct {
	cacheRoot   string
	modelFS     fs.FS
	openBackend func(modelDir string) (textEmbedder, error)

	mu             sync.Mutex
	initialized    bool
	closed         bool
	embedder       textEmbedder
	intentVectors  map[ActionKind][][]float32
	styleCentroids map[provider.QueryStyle][]float32
}

// NewHugotClassifier creates a lazy, zero-idle-RAM classifier backed by embedded ONNX weights.
// Neither disk extraction nor model loading occurs until Warmup or Classify is called.
func NewHugotClassifier(cacheRoot string, modelFS fs.FS) *HugotClassifier {
	return &HugotClassifier{
		cacheRoot:   cacheRoot,
		modelFS:     modelFS,
		openBackend: openHugotEmbedder,
	}
}

// Warmup lazily stages the embedded ONNX model and initializes the pure-Go Transformer session.
func (c *HugotClassifier) Warmup() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ensureInitializedLocked()
}

// Classify encodes text in a single self-attention forward pass and scores both control intents
// (max-exemplar cosine similarity) and visual QueryStyle centroids.
func (c *HugotClassifier) Classify(ctx context.Context, text string) (SemanticScores, error) {
	if ctx != nil && ctx.Err() != nil {
		return SemanticScores{}, ctx.Err()
	}
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return SemanticScores{}, nil
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if err := c.ensureInitializedLocked(); err != nil {
		return SemanticScores{}, err
	}

	embeddings, err := c.embedder.Embed([]string{trimmed})
	if err != nil {
		return SemanticScores{}, fmt.Errorf("hugot inference: %w", err)
	}
	if len(embeddings) == 0 || len(embeddings[0]) == 0 {
		return SemanticScores{}, errors.New("hugot returned empty embedding")
	}

	vec := embeddings[0]
	bestIntent, intentScore, intentMargin := scoreIntentExemplars(vec, c.intentVectors)
	bestStyle, styleScore, styleMargin := scoreStyleCentroids(vec, c.styleCentroids)

	return SemanticScores{
		Intent:       bestIntent,
		IntentScore:  intentScore,
		IntentMargin: intentMargin,
		Style:        bestStyle,
		StyleScore:   styleScore,
		StyleMargin:  styleMargin,
	}, nil
}

// Close destroys the underlying pure-Go Hugot session cleanly and is safe to call multiple times.
func (c *HugotClassifier) Close() error {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	c.closed = true
	if c.embedder == nil {
		return nil
	}
	err := c.embedder.Close()
	c.embedder = nil
	c.initialized = false
	return err
}

func (c *HugotClassifier) ensureInitializedLocked() error {
	if c.closed {
		return errors.New("hugot classifier is closed")
	}
	if c.initialized {
		return nil
	}

	modelDir, err := StageEmbeddedModel(c.cacheRoot, c.modelFS)
	if err != nil {
		return fmt.Errorf("stage askchilli model: %w", err)
	}

	emb, err := c.openBackend(modelDir)
	if err != nil {
		return err
	}

	intentVecs, err := encodeIntentPrototypes(emb, defaultIntentPrototypes)
	if err != nil {
		_ = emb.Close()
		return err
	}
	styleVecs, err := encodeStyleCentroids(emb, defaultStylePrototypes)
	if err != nil {
		_ = emb.Close()
		return err
	}

	c.embedder = emb
	c.intentVectors = intentVecs
	c.styleCentroids = styleVecs
	c.initialized = true
	return nil
}

func encodeIntentPrototypes(emb textEmbedder, protos []intentPrototype) (map[ActionKind][][]float32, error) {
	result := make(map[ActionKind][][]float32, len(protos))
	for _, p := range protos {
		vecs, err := emb.Embed(p.exemplars)
		if err != nil {
			return nil, fmt.Errorf("encode intent prototype %s: %w", p.action, err)
		}
		result[p.action] = vecs
	}
	return result, nil
}

func encodeStyleCentroids(emb textEmbedder, protos []stylePrototype) (map[provider.QueryStyle][]float32, error) {
	result := make(map[provider.QueryStyle][]float32, len(protos))
	for _, p := range protos {
		vecs, err := emb.Embed(p.exemplars)
		if err != nil {
			return nil, fmt.Errorf("encode style prototype %s: %w", p.style, err)
		}
		result[p.style] = meanNormalize(vecs)
	}
	return result, nil
}

func scoreIntentExemplars(vec []float32, intentVecs map[ActionKind][][]float32) (ActionKind, float32, float32) {
	var bestAction ActionKind
	bestScore := float32(-1)
	secondScore := float32(-1)

	for action, exemplars := range intentVecs {
		maxSim := float32(-1)
		for _, ex := range exemplars {
			if s := dotProduct(vec, ex); s > maxSim {
				maxSim = s
			}
		}
		if maxSim > bestScore {
			secondScore = bestScore
			bestScore = maxSim
			bestAction = action
		} else if maxSim > secondScore {
			secondScore = maxSim
		}
	}
	if secondScore < 0 {
		secondScore = 0
	}
	return bestAction, bestScore, bestScore - secondScore
}

func scoreStyleCentroids(vec []float32, centroids map[provider.QueryStyle][]float32) (provider.QueryStyle, float32, float32) {
	bestStyle := provider.QueryStyleAuto
	bestScore := float32(-1)
	secondScore := float32(-1)

	for style, centroid := range centroids {
		s := dotProduct(vec, centroid)
		if s > bestScore {
			secondScore = bestScore
			bestScore = s
			bestStyle = style
		} else if s > secondScore {
			secondScore = s
		}
	}
	if secondScore < 0 {
		secondScore = 0
	}
	return bestStyle, bestScore, bestScore - secondScore
}

func meanNormalize(vecs [][]float32) []float32 {
	if len(vecs) == 0 || len(vecs[0]) == 0 {
		return nil
	}
	dim := len(vecs[0])
	out := make([]float32, dim)
	for _, v := range vecs {
		for i := 0; i < dim && i < len(v); i++ {
			out[i] += v[i]
		}
	}
	var sumSq float64
	for _, x := range out {
		sumSq += float64(x) * float64(x)
	}
	norm := float32(math.Sqrt(sumSq))
	if norm > 0 {
		for i := range out {
			out[i] /= norm
		}
	}
	return out
}

func dotProduct(a, b []float32) float32 {
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	var sum float32
	for i := 0; i < n; i++ {
		sum += a[i] * b[i]
	}
	return sum
}

package fontstack

import (
	"image"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

func TestFontStack_UnhintedMeasureEllipsizeAndCJKFallback(t *testing.T) {
	WithFace(false, 0, func(font.Face) { t.Fatal("must not invoke for non-positive pt") })
	WithFace(false, 12, nil)
	assert.Equal(t, float64(0), MeasureWidth(false, 12, ""))
	assert.Equal(t, float64(0), MeasureWidth(false, 0, "abc"))
	assert.True(t, SupportsAllRunes(true, 11, ""))
	assert.True(t, SupportsAllRunes(true, 11, "Processing, please wait..."))
	assert.False(t, SupportsAllRunes(true, 11, "\U0010FFFD"))

	// Unhinted Latin + Cyrillic + CJK measurement & rendering
	wTab := MeasureWidth(false, 11.5, "Tab switches screen")
	assert.Greater(t, wTab, 40.0)
	wCJK := MeasureWidth(true, 13.0, "浮世絵 · 故宮博物院 · 山水画 · ЭКРАНЫ")
	assert.Greater(t, wCJK, 40.0)

	dst := image.NewNRGBA(image.Rect(0, 0, 320, 48))
	WithFace(false, 14.5, func(face font.Face) {
		d := &font.Drawer{
			Dst:  dst,
			Src:  image.White,
			Face: face,
			Dot:  fixed.P(8, 28),
		}
		d.DrawString("Tab · 浮世絵 · Моне")
	})

	// Ellipsize edge cases
	assert.Equal(t, "", Ellipsize(false, 12, "", 100))
	assert.Equal(t, "", Ellipsize(false, 12, "hello", 0))
	assert.Equal(t, "", Ellipsize(false, 12, "hello world", 3))
	assert.Equal(t, "short", Ellipsize(false, 12, "short", 300))
	trunc := Ellipsize(false, 12, "a very long sentence that definitely exceeds sixty pixels", 60)
	assert.Contains(t, trunc, "…")

	// OS font candidates & collection/fallback tier unit coverage
	assert.NotEmpty(t, fontCandidatesForOS("windows", false))
	assert.NotEmpty(t, fontCandidatesForOS("windows", true))
	assert.NotEmpty(t, fontCandidatesForOS("darwin", false))
	assert.NotEmpty(t, fontCandidatesForOS("darwin", true))
	assert.Nil(t, fontCandidatesForOS("linux", false))
	assert.NotEmpty(t, cjkFontCandidatesForOS("windows", false))
	assert.NotEmpty(t, cjkFontCandidatesForOS("windows", true))
	assert.NotEmpty(t, cjkFontCandidatesForOS("darwin", false))
	assert.NotEmpty(t, cjkFontCandidatesForOS("linux", false))
	assert.NotNil(t, loadPreferredFont([]string{"/nonexistent/font.ttf"}, goregular.TTF))
	_, err := parseFontOrCollection([]byte("invalid-font-bytes"))
	assert.Error(t, err)
	regEmpty, boldEmpty := resolveCJKFontPair(nil, nil)
	assert.Empty(t, regEmpty)
	assert.Empty(t, boldEmpty)
	assert.NotNil(t, loadCJKFallbackFonts(true))
	assert.NotNil(t, loadCJKFallbackFonts(false))

	fReg, err := parseFontOrCollection(goregular.TTF)
	require.NoError(t, err)
	fBold, err := parseFontOrCollection(gobold.TTF)
	require.NoError(t, err)
	faceReg, err := opentype.NewFace(fReg, &opentype.FaceOptions{Size: 12, DPI: 72, Hinting: font.HintingNone})
	require.NoError(t, err)
	faceBold, err := opentype.NewFace(fBold, &opentype.FaceOptions{Size: 12, DPI: 72, Hinting: font.HintingNone})
	require.NoError(t, err)
	ff := &fallbackFace{
		bold: true,
		pt:   12,
		tiers: []fontTier{
			{sfnt: fReg, face: faceReg},
			{sfnt: fBold, face: faceBold},
		},
	}
	_, _, gbOK := ff.GlyphBounds('A')
	assert.True(t, gbOK)
	_, gaOK := ff.GlyphAdvance('A')
	assert.True(t, gaOK)
	_ = ff.Metrics()
	_ = ff.Kern('A', 'V')
	_ = ff.Kern('A', '\u4e2d')
	assert.NoError(t, ff.Close())

	// Concurrent face cache stress test
	var wg sync.WaitGroup
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 12; i++ {
				w := MeasureWidth(id%2 == 0, 11.5+float64(id%3), "Tab · 画面 · ALL")
				assert.Greater(t, w, 0.0)
			}
		}(g)
	}
	wg.Wait()
}

package fontstack

import (
	"image"
	"math"
	"os"
	"runtime"
	"strings"
	"sync"
	"unicode/utf8"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
)

type faceKey struct {
	bold  bool
	pt100 int // point size * 100 for exact fractional caching (e.g. 16.5pt -> 1650)
}

type fontTier struct {
	sfnt *opentype.Font
	face font.Face
}

// fallbackFace chains primary native OS sans (Segoe UI / Arial / Go Sans) with lazy CJK
// (.ttf + .ttc OpenType Collection) fallbacks using HintingNone so subpixel glyph spacing
// never squishes pairs like "Tab" and Kanji/Hanzi/Kana/Cyrillic never render as □ tofu.
type fallbackFace struct {
	bold  bool
	pt    float64
	tiers []fontTier
	buf   sfnt.Buffer
}

func (f *fallbackFace) selectFace(r rune) font.Face {
	for i := range f.tiers {
		if idx, err := f.tiers[i].sfnt.GlyphIndex(&f.buf, r); err == nil && idx != 0 {
			return f.tiers[i].face
		}
	}
	if len(f.tiers) == 1 {
		for _, fb := range loadCJKFallbackFonts(f.bold) {
			face, err := opentype.NewFace(fb, &opentype.FaceOptions{
				Size:    f.pt,
				DPI:     72,
				Hinting: font.HintingNone,
			})
			if err == nil {
				f.tiers = append(f.tiers, fontTier{sfnt: fb, face: face})
			}
		}
		for i := 1; i < len(f.tiers); i++ {
			if idx, err := f.tiers[i].sfnt.GlyphIndex(&f.buf, r); err == nil && idx != 0 {
				return f.tiers[i].face
			}
		}
	}
	return f.tiers[0].face
}

func (f *fallbackFace) Close() error {
	for _, t := range f.tiers {
		_ = t.face.Close()
	}
	return nil
}

func (f *fallbackFace) Glyph(dot fixed.Point26_6, r rune) (image.Rectangle, image.Image, image.Point, fixed.Int26_6, bool) {
	return f.selectFace(r).Glyph(dot, r)
}

func (f *fallbackFace) GlyphBounds(r rune) (fixed.Rectangle26_6, fixed.Int26_6, bool) {
	return f.selectFace(r).GlyphBounds(r)
}

func (f *fallbackFace) GlyphAdvance(r rune) (fixed.Int26_6, bool) {
	return f.selectFace(r).GlyphAdvance(r)
}

func (f *fallbackFace) Kern(r0, r1 rune) fixed.Int26_6 {
	f0 := f.selectFace(r0)
	if f0 == f.selectFace(r1) {
		return f0.Kern(r0, r1)
	}
	return 0
}

func (f *fallbackFace) Metrics() font.Metrics {
	return f.tiers[0].face.Metrics()
}

var (
	fontsOnce   sync.Once
	regularFont *opentype.Font
	boldFont    *opentype.Font

	cjkOnce        sync.Once
	cjkRegularFont []*opentype.Font
	cjkBoldFont    []*opentype.Font

	faceMu    sync.Mutex
	faceCache = map[faceKey]font.Face{}
)

func initFonts() {
	fontsOnce.Do(func() {
		regularFont = loadPreferredFont(fontCandidatesForOS(runtime.GOOS, false), goregular.TTF)
		boldFont = loadPreferredFont(fontCandidatesForOS(runtime.GOOS, true), gobold.TTF)
	})
}

func loadCJKFallbackFonts(bold bool) []*opentype.Font {
	cjkOnce.Do(func() {
		cjkRegularFont, cjkBoldFont = resolveCJKFontPair(
			cjkFontCandidatesForOS(runtime.GOOS, false),
			cjkFontCandidatesForOS(runtime.GOOS, true),
		)
	})
	if bold {
		return cjkBoldFont
	}
	return cjkRegularFont
}

func resolveCJKFontPair(regPaths, boldPaths []string) (reg, bold []*opentype.Font) {
	reg = loadFontList(regPaths)
	bold = loadFontList(boldPaths)
	if len(bold) == 0 {
		bold = reg
	}
	return reg, bold
}

func fontCandidatesForOS(goos string, bold bool) []string {
	switch goos {
	case "windows":
		if bold {
			return []string{`C:\Windows\Fonts\segoeuib.ttf`}
		}
		return []string{`C:\Windows\Fonts\segoeui.ttf`}
	case "darwin":
		if bold {
			return []string{`/System/Library/Fonts/Supplemental/Arial Bold.ttf`}
		}
		return []string{`/System/Library/Fonts/Supplemental/Arial.ttf`}
	default:
		return nil
	}
}

func cjkFontCandidatesForOS(goos string, bold bool) []string {
	switch goos {
	case "windows":
		if bold {
			return []string{
				`C:\Windows\Fonts\msyhbd.ttc`,
				`C:\Windows\Fonts\YuGothB.ttc`,
				`C:\Windows\Fonts\msyh.ttc`,
			}
		}
		return []string{
			`C:\Windows\Fonts\msyh.ttc`,
			`C:\Windows\Fonts\YuGothM.ttc`,
			`C:\Windows\Fonts\simhei.ttf`,
		}
	case "darwin":
		return []string{
			`/System/Library/Fonts/PingFang.ttc`,
			`/System/Library/Fonts/Hiragino Sans GB.ttc`,
			`/System/Library/Fonts/Supplemental/Arial Unicode.ttf`,
		}
	default:
		return []string{
			`/usr/share/fonts/opentype/noto/NotoSansCJK-Regular.ttc`,
			`/usr/share/fonts/truetype/noto/NotoSansCJK-Regular.ttc`,
		}
	}
}

func parseFontOrCollection(data []byte) (*opentype.Font, error) {
	if f, err := opentype.Parse(data); err == nil {
		return f, nil
	}
	col, err := opentype.ParseCollection(data)
	if err != nil {
		return nil, err
	}
	return col.Font(0)
}

func loadFontList(paths []string) []*opentype.Font {
	var out []*opentype.Font
	for _, p := range paths {
		if data, err := os.ReadFile(p); err == nil { // #nosec G304 -- fixed OS system font paths only
			if f, parseErr := parseFontOrCollection(data); parseErr == nil {
				out = append(out, f)
			}
		}
	}
	return out
}

func loadPreferredFont(paths []string, fallbackTTF []byte) *opentype.Font {
	if list := loadFontList(paths); len(list) > 0 {
		return list[0]
	}
	f, _ := opentype.Parse(fallbackTTF)
	return f
}

// WithFace executes fn under an exclusive lock with a cached unhinted native + CJK fallback font.Face.
func WithFace(bold bool, pt float64, fn func(font.Face)) {
	if pt <= 0 || fn == nil {
		return
	}
	initFonts()
	faceMu.Lock()
	defer faceMu.Unlock()

	pt100 := max(400, int(math.Round(pt*100)))
	k := faceKey{bold: bold, pt100: pt100}
	face, ok := faceCache[k]
	if !ok {
		src := regularFont
		if bold && boldFont != nil {
			src = boldFont
		}
		exactPt := float64(pt100) / 100.0
		primary, err := opentype.NewFace(src, &opentype.FaceOptions{
			Size:    exactPt,
			DPI:     72,
			Hinting: font.HintingNone,
		})
		if err != nil {
			return
		}
		face = &fallbackFace{
			bold:  bold,
			pt:    exactPt,
			tiers: []fontTier{{sfnt: src, face: primary}},
		}
		faceCache[k] = face
	}
	fn(face)
}

func (f *fallbackFace) hasGlyph(r rune) bool {
	if r == ' ' || r == '\t' {
		return true
	}
	for i := range f.tiers {
		if idx, err := f.tiers[i].sfnt.GlyphIndex(&f.buf, r); err == nil && idx != 0 {
			return true
		}
	}
	if len(f.tiers) == 1 {
		_ = f.selectFace(r)
		for i := 1; i < len(f.tiers); i++ {
			if idx, err := f.tiers[i].sfnt.GlyphIndex(&f.buf, r); err == nil && idx != 0 {
				return true
			}
		}
	}
	return false
}

// SupportsAllRunes reports whether every rune in text has a real non-.notdef glyph
// in either the primary OS font or any available CJK fallback font on this machine.
func SupportsAllRunes(bold bool, pt float64, text string) bool {
	if text == "" {
		return true
	}
	ok := true
	WithFace(bold, pt, func(face font.Face) {
		ff, isFF := face.(*fallbackFace)
		if !isFF {
			return
		}
		for _, r := range text {
			if !ff.hasGlyph(r) {
				ok = false
				return
			}
		}
	})
	return ok
}

// MeasureWidth returns the pixel advance width of text at point size pt.
func MeasureWidth(bold bool, pt float64, text string) float64 {
	if text == "" || pt <= 0 {
		return 0
	}
	var w float64
	WithFace(bold, pt, func(face font.Face) {
		adv := font.MeasureString(face, text)
		w = float64(adv) / 64.0
	})
	return w
}

// Ellipsize truncates text with a trailing "…" so its measured width fits within maxWidth.
func Ellipsize(bold bool, pt float64, text string, maxWidth float64) string {
	if text == "" || maxWidth <= 0 || pt <= 0 {
		return ""
	}
	if MeasureWidth(bold, pt, text) <= maxWidth {
		return text
	}
	runes := []rune(text)
	lo, hi := 0, len(runes)
	best := "…"
	for lo <= hi {
		mid := (lo + hi) / 2
		cand := strings.TrimSpace(string(runes[:mid])) + "…"
		if MeasureWidth(bold, pt, cand) <= maxWidth {
			best = cand
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	if utf8.RuneCountInString(best) == 1 && len(runes) > 0 && maxWidth < 8 {
		return ""
	}
	return best
}

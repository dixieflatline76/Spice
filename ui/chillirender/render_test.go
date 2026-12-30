package chillirender

import (
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	pkgui "github.com/dixieflatline76/Spice/v3/pkg/ui"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRenderCard_AllStatesHitTestingCJKAndPalettes(t *testing.T) {
	mascot := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	for y := 16; y < 48; y++ {
		for x := 20; x < 44; x++ {
			mascot.SetNRGBA(x, y, color.NRGBA{R: 220, G: 60, B: 40, A: 255})
		}
	}

	helpCard := &pkgui.AskChilliAnswerCard{
		Heading: "Hi! I'm Chilli — your offline wallpaper sidekick. Try asking:",
		Rows: []pkgui.AskChilliAnswerRow{
			{Badge: "ART", Title: `"Monet water lilies on my ultrawide"`, Subtitle: "Show art or photos right now", ActionHint: "Try ->"},
			{Badge: "INFO", Title: `"Who painted this?" · 浮世絵 · 故宮博物院`, Subtitle: "Inspect artist, museum & year", ActionHint: "Try ->"},
			{Title: "Simple row without subtitle or badge"},
		},
	}

	inspectCard := &pkgui.AskChilliAnswerCard{
		Heading:     "Display 1 (3440x1440) — Currently Showing:",
		ActionLabel: "Open Source",
		Rows: []pkgui.AskChilliAnswerRow{
			{Badge: "NOW", Title: "神奈川沖浪裏 · 葛飾北斎", Subtitle: "Katsushika Hokusai · 1831 · The Metropolitan Museum of Art"},
		},
	}

	// 1. Empty idle card (Dark Glass, 640px wide, zero-clip placeholder)
	emptyVM := ViewModel{
		DarkTheme:    true,
		Scale:        1.25,
		CaretVisible: true,
		TargetChip:   "#1",
		TargetHover:  true,
		Whisper:      `Try "Monet water lilies", "who painted this?", or "?" · Tab switches screen`,
		MascotFrame:  mascot,
		SelectedRow:  -1,
		HoverRow:     -1,
	}
	img, premul, w, h := RenderCard(emptyVM)
	require.NotNil(t, img)
	assert.Equal(t, w*h*4, len(premul))
	assert.Equal(t, uint8(0), img.NRGBAAt(0, 0).A)

	// 2. Typing long multilingual input (Latin + Cyrillic + CJK) with selection, ALL badge, and clamping
	longInput := strings.Repeat("cyberpunk 2077 浮世絵 山水画 киберпанк ", 5)
	typingVM := ViewModel{
		DarkTheme:    false,
		Scale:        0.5, // clamps to 1.0
		Input:        longInput,
		CursorRunes:  9999, // clamps to len
		SelectedAll:  true,
		CaretVisible: true,
		TargetChip:   "ALL",
		TargetAll:    true,
		Whisper:      strings.Repeat("Show cyberpunk 2077 now on All Displays · ", 5),
		IsError:      true,
		Executing:    false,
		MascotFrame:  mascot,
	}
	img2, _, _, _ := RenderCard(typingVM)
	require.NotNil(t, img2)

	// 3. Help Drawer + Hover/Active rows + Executing shimmer
	drawerVM := ViewModel{
		DarkTheme:    true,
		Scale:        1.0,
		Input:        "what can you do?",
		CursorRunes:  -3, // clamps to 0
		Executing:    true,
		ShimmerPhase: 0.45,
		MascotFrame:  mascot,
		Answer:       helpCard,
		SelectedRow:  0,
		HoverRow:     1,
	}
	img3, _, _, h3 := RenderCard(drawerVM)
	require.NotNil(t, img3)
	assert.Greater(t, h3, HeaderLogicalH+100)

	// 4. Inspect Drawer with CJK title & CTA button
	inspectVM := ViewModel{
		DarkTheme:   true,
		Scale:       1.0,
		Input:       "who painted this?",
		TargetChip:  "#1",
		Whisper:     "Live screen info",
		MascotFrame: mascot,
		Answer:      inspectCard,
		SelectedRow: 0,
	}
	img4, _, _, _ := RenderCard(inspectVM)
	require.NotNil(t, img4)

	// 5. HitTesting across all interactive zones
	assert.Equal(t, HitOutside, HitTest(drawerVM, 2, 2).Zone)
	bx, by, bw, bh := targetBadgeRectLogical()
	assert.Equal(t, HitTargetBadge, HitTest(emptyVM, bx+bw*0.5, by+bh*0.5).Zone)
	assert.Equal(t, HitInput, HitTest(emptyVM, float64(ShadowPadX)+120, float64(ShadowPadTop)+24).Zone)
	assert.Equal(t, HitCardBody, HitTest(emptyVM, float64(ShadowPadX)+20, float64(ShadowPadTop)+60).Zone)

	row0Y := float64(ShadowPadTop + HeaderLogicalH + 1 + DrawerHeaderH + 15)
	hr := HitTest(drawerVM, float64(ShadowPadX)+100, row0Y)
	assert.Equal(t, HitDrawerRow, hr.Zone)
	assert.Equal(t, 0, hr.RowIndex)

	// 6. Helper edge cases
	assert.Equal(t, float64(0), clamp01(-1))
	assert.Equal(t, float64(1), clamp01(2))
	assert.Equal(t, uint8(38), addClampedUint8(10, 28))
	assert.Equal(t, uint8(255), addClampedUint8(240, 28))
	assert.Equal(t, color.NRGBA{}, alphaOver(color.NRGBA{}, color.NRGBA{}))
	drawTextAt(img4, false, 12, "", 0, 0, color.NRGBA{A: 255})
	drawTextClipped(img4, false, 12, "", 0, 0, color.NRGBA{A: 255}, image.Rect(0, 0, 10, 10))
	drawTextClipped(img4, false, 12, "out", 0, 0, color.NRGBA{A: 255}, image.Rect(-50, -50, -10, -10))
	drawTextCentered(img4, false, 12, "", 0, 0, color.NRGBA{A: 255})
	_, _, clampW, _ := RenderCard(ViewModel{Scale: 5.0})
	assert.Equal(t, CanvasLogicalWidth*4, clampW)
}

// TestRenderConceptAPreviewSheet writes a visual contact sheet when SPICE_RENDER_PREVIEW_OUT is set.
func TestRenderConceptAPreviewSheet(t *testing.T) {
	outPath := os.Getenv("SPICE_RENDER_PREVIEW_OUT")
	if outPath == "" {
		return
	}
	loadSprite := func(rel string) image.Image {
		f, err := os.Open(filepath.Join("..", "..", "asset", "images", rel))
		require.NoError(t, err)
		defer func() { _ = f.Close() }()
		g, err := gif.DecodeAll(f)
		require.NoError(t, err)
		return g.Image[len(g.Image)/2]
	}

	idleImg := loadSprite("chilli_idle.gif")
	ahaImg := loadSprite("chilli_aha.gif")

	states := []ViewModel{
		{
			DarkTheme: true, Scale: 1.5, CaretVisible: true, TargetChip: "#1",
			Whisper: "Live screen info · Click a row or press ↓/Enter", MascotFrame: ahaImg,
			Answer: &pkgui.AskChilliAnswerCard{
				Heading:     "Display 1 (3440x1440) — Currently Showing:",
				ActionLabel: "Open Source",
				Rows: []pkgui.AskChilliAnswerRow{
					{Badge: "NOW", Title: "Water Lilies · 睡蓮", Subtitle: "Claude Monet · 1906 · Art Institute of Chicago"},
				},
			},
			SelectedRow: 0, Input: "who painted this wallpaper?", CursorRunes: 27,
		},
		{
			DarkTheme: false, Scale: 1.5, CaretVisible: true, TargetChip: "#2",
			Whisper:     `Try "Monet water lilies", "who painted this?", or "?" · Tab switches screen`,
			MascotFrame: idleImg, Input: "", SelectedRow: -1, HoverRow: -1,
		},
	}

	var panels []*image.NRGBA
	totalH := 30
	maxW := 0
	for _, st := range states {
		p, _, pw, ph := RenderCard(st)
		panels = append(panels, p)
		if pw+60 > maxW {
			maxW = pw + 60
		}
		totalH += ph + 16
	}

	sheet := image.NewNRGBA(image.Rect(0, 0, maxW, totalH))
	curY := 16
	for _, p := range panels {
		pb := p.Bounds()
		ox := (maxW - pb.Dx()) / 2
		for y := 0; y < pb.Dy(); y++ {
			for x := 0; x < pb.Dx(); x++ {
				blendPixelOver(sheet, ox+x, curY+y, p.NRGBAAt(x, y))
			}
		}
		curY += pb.Dy() + 16
	}

	f, err := os.Create(outPath)
	require.NoError(t, err)
	defer func() { _ = f.Close() }()
	require.NoError(t, png.Encode(f, sheet))
}

package chillirender

import (
	"image"
	"image/color"
	"math"
	"strings"

	"github.com/dixieflatline76/Spice/v3/pkg/i18n"
	pkgui "github.com/dixieflatline76/Spice/v3/pkg/ui"
	"github.com/dixieflatline76/Spice/v3/pkg/ui/fontstack"
	"golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/math/fixed"
)

const (
	CardLogicalWidth   = 640
	HeaderLogicalH     = 76
	ShadowPadX         = 22
	ShadowPadTop       = 14
	ShadowPadBottom    = 26
	CardCornerRadius   = 16.0
	TargetPillLogicalW = 46.0
	TargetPillLogicalH = 24.0
	DrawerHeaderH      = 30
	DrawerRowH         = 50
	DrawerRowGap       = 4
	DrawerBottomPad    = 12
	CanvasLogicalWidth = CardLogicalWidth + ShadowPadX*2
)

// HitZone identifies which interactive region of the Concept A card lies at (x, y).
type HitZone uint8

const (
	HitOutside HitZone = iota
	HitCardBody
	HitInput
	HitTargetBadge
	HitDrawerRow
)

// HitResult describes the interactive target under a logical cursor coordinate.
type HitResult struct {
	Zone     HitZone
	RowIndex int
}

// ViewModel contains the complete immutable visual state needed to render one frame
// of the Concept A Spotlight Whisper overlay in pure Go.
type ViewModel struct {
	DarkTheme    bool
	Scale        float64
	Input        string
	Placeholder  string
	CursorRunes  int // Rune index of text insertion caret (0..utf8.RuneCountInString(Input))
	SelectedAll  bool
	CaretVisible bool
	TargetChip   string // "#1", "#2", "ALL", or "" on single-monitor setups
	TargetAll    bool
	TargetHover  bool
	Whisper      string
	IsError      bool
	Executing    bool
	ShimmerPhase float64 // [0.0, 1.0) animated progress phase while Executing
	MascotFrame  image.Image
	Answer       *pkgui.AskChilliAnswerCard
	SelectedRow  int // -1 for none
	HoverRow     int // -1 for none
}

// Palette holds theme-aware Unified Obsidian / Frost Glass and typography colors.
type Palette struct {
	CardBg          color.NRGBA
	Border          color.NRGBA
	TopHighlight    color.NRGBA
	Divider         color.NRGBA
	TextPrimary     color.NRGBA
	TextPlaceholder color.NRGBA
	TextMuted       color.NRGBA
	TextError       color.NRGBA
	Amber           color.NRGBA
	AmberText       color.NRGBA
	AmberSoftBg     color.NRGBA
	SelectionBg     color.NRGBA
	RowBg           color.NRGBA
	RowHoverBg      color.NRGBA
	RowActiveBg     color.NRGBA
	BadgeBg         color.NRGBA
}

// PaletteForTheme returns Spice's harmonized Obsidian Dark Glass or Frost Light Glass palette.
func PaletteForTheme(dark bool) Palette {
	amber := color.NRGBA{R: 0xFF, G: 0x98, B: 0x00, A: 255}
	darkInk := color.NRGBA{R: 24, G: 24, B: 30, A: 255}
	if dark {
		return Palette{
			CardBg:          color.NRGBA{R: 24, G: 24, B: 30, A: 236},
			Border:          color.NRGBA{R: 255, G: 255, B: 255, A: 28},
			TopHighlight:    color.NRGBA{R: 255, G: 255, B: 255, A: 22},
			Divider:         color.NRGBA{R: 255, G: 255, B: 255, A: 24},
			TextPrimary:     color.NRGBA{R: 246, G: 246, B: 250, A: 255},
			TextPlaceholder: color.NRGBA{R: 142, G: 142, B: 156, A: 255},
			TextMuted:       color.NRGBA{R: 166, G: 166, B: 180, A: 255},
			TextError:       color.NRGBA{R: 251, G: 113, B: 133, A: 255},
			Amber:           amber,
			AmberText:       darkInk,
			AmberSoftBg:     color.NRGBA{R: 0xFF, G: 0x98, B: 0x00, A: 36},
			SelectionBg:     color.NRGBA{R: 0xFF, G: 0x98, B: 0x00, A: 68},
			RowBg:           color.NRGBA{R: 255, G: 255, B: 255, A: 11},
			RowHoverBg:      color.NRGBA{R: 255, G: 255, B: 255, A: 24},
			RowActiveBg:     color.NRGBA{R: 0xFF, G: 0x98, B: 0x00, A: 38},
			BadgeBg:         color.NRGBA{R: 255, G: 255, B: 255, A: 20},
		}
	}
	return Palette{
		CardBg:          color.NRGBA{R: 248, G: 248, B: 252, A: 244},
		Border:          color.NRGBA{R: 20, G: 20, B: 30, A: 28},
		TopHighlight:    color.NRGBA{R: 255, G: 255, B: 255, A: 175},
		Divider:         color.NRGBA{R: 20, G: 20, B: 30, A: 22},
		TextPrimary:     color.NRGBA{R: 24, G: 24, B: 30, A: 255},
		TextPlaceholder: color.NRGBA{R: 130, G: 130, B: 144, A: 255},
		TextMuted:       color.NRGBA{R: 98, G: 98, B: 112, A: 255},
		TextError:       color.NRGBA{R: 225, G: 29, B: 72, A: 255},
		Amber:           amber,
		AmberText:       darkInk,
		AmberSoftBg:     color.NRGBA{R: 0xFF, G: 0x98, B: 0x00, A: 38},
		SelectionBg:     color.NRGBA{R: 0xFF, G: 0x98, B: 0x00, A: 64},
		RowBg:           color.NRGBA{R: 0, G: 0, B: 0, A: 10},
		RowHoverBg:      color.NRGBA{R: 0, G: 0, B: 0, A: 20},
		RowActiveBg:     color.NRGBA{R: 0xFF, G: 0x98, B: 0x00, A: 42},
		BadgeBg:         color.NRGBA{R: 0, G: 0, B: 0, A: 16},
	}
}

// LogicalSize returns the full logical window dimensions (including soft shadow margins)
// for the current ViewModel state.
func LogicalSize(vm ViewModel) (w, h int) {
	cardH := CardLogicalHeight(vm)
	return CanvasLogicalWidth, ShadowPadTop + cardH + ShadowPadBottom
}

// CardLogicalHeight returns the logical height of the rounded glass card (excluding shadow margins).
func CardLogicalHeight(vm ViewModel) int {
	h := HeaderLogicalH
	if vm.Answer != nil && len(vm.Answer.Rows) > 0 {
		rows := len(vm.Answer.Rows)
		h += 1 + DrawerHeaderH + rows*DrawerRowH + max(0, rows-1)*DrawerRowGap + DrawerBottomPad
	}
	return h
}

// HitTest maps logical window coordinates (relative to top-left of the layered window)
// onto interactive Concept A zones.
func HitTest(vm ViewModel, lx, ly float64) HitResult {
	cardH := float64(CardLogicalHeight(vm))
	cx0 := float64(ShadowPadX)
	cy0 := float64(ShadowPadTop)
	cx1 := cx0 + CardLogicalWidth
	cy1 := cy0 + cardH

	if lx < cx0 || lx > cx1 || ly < cy0 || ly > cy1 {
		return HitResult{Zone: HitOutside, RowIndex: -1}
	}

	if vm.TargetChip != "" {
		bx0, by0, bw, bh := targetBadgeRectLogical()
		if lx >= bx0 && lx <= bx0+bw && ly >= by0 && ly <= by0+bh {
			return HitResult{Zone: HitTargetBadge, RowIndex: -1}
		}
	}

	inX0 := cx0 + 72
	inX1 := cx1 - 16
	if vm.TargetChip != "" {
		bx0, _, _, _ := targetBadgeRectLogical()
		inX1 = bx0 - 10
	}
	if lx >= inX0 && lx <= inX1 && ly >= cy0+10 && ly <= cy0+46 {
		return HitResult{Zone: HitInput, RowIndex: -1}
	}

	if vm.Answer != nil && len(vm.Answer.Rows) > 0 {
		rowStartY := cy0 + HeaderLogicalH + 1 + DrawerHeaderH
		rx0 := cx0 + 14
		rx1 := cx1 - 14
		for i := range vm.Answer.Rows {
			ry0 := rowStartY + float64(i*(DrawerRowH+DrawerRowGap))
			ry1 := ry0 + DrawerRowH
			if lx >= rx0 && lx <= rx1 && ly >= ry0 && ly <= ry1 {
				return HitResult{Zone: HitDrawerRow, RowIndex: i}
			}
		}
	}

	return HitResult{Zone: HitCardBody, RowIndex: -1}
}

func targetBadgeRectLogical() (x, y, w, h float64) {
	w = TargetPillLogicalW
	h = TargetPillLogicalH
	x = float64(ShadowPadX+CardLogicalWidth) - 16.0 - w
	y = float64(ShadowPadTop) + 16.0
	return x, y, w, h
}

// RenderCard rasterizes the Concept A glass card at the requested HiDPI scale into
// straight-alpha *image.NRGBA and also returns tightly-packed premultiplied RGBA bytes
// ready for Win32 UpdateLayeredWindow / Cocoa CGImageAlphaPremultipliedLast.
func RenderCard(vm ViewModel) (nrgba *image.NRGBA, premul []byte, pixW, pixH int) {
	scale := vm.Scale
	if scale < 1.0 {
		scale = 1.0
	}
	if scale > 4.0 {
		scale = 4.0
	}

	logW, logH := LogicalSize(vm)
	pixW = int(math.Round(float64(logW) * scale))
	pixH = int(math.Round(float64(logH) * scale))
	img := image.NewNRGBA(image.Rect(0, 0, pixW, pixH))
	pal := PaletteForTheme(vm.DarkTheme)

	cardX := float64(ShadowPadX) * scale
	cardY := float64(ShadowPadTop) * scale
	cardW := float64(CardLogicalWidth) * scale
	cardH := float64(CardLogicalHeight(vm)) * scale
	rad := CardCornerRadius * scale

	// 1. Soft analytical SDF drop shadow + anti-aliased glass card + inner specular border
	drawGlassCardWithShadow(img, cardX, cardY, cardW, cardH, rad, scale, pal, vm.DarkTheme)

	// 2. Animated Chilli mascot (48x48 logical, left-aligned in header)
	if vm.MascotFrame != nil {
		mSize := int(math.Round(48 * scale))
		mx := int(math.Round(cardX + 14*scale))
		my := int(math.Round(cardY + (float64(HeaderLogicalH)*scale-float64(mSize))*0.5))
		dstRect := image.Rect(mx, my, mx+mSize, my+mSize)
		draw.CatmullRom.Scale(img, dstRect, vm.MascotFrame, vm.MascotFrame.Bounds(), draw.Over, nil)
	}

	// 3. Harmonized 46x24 Target display pill (#1 / #2 / ALL) on top-right
	inputRight := cardX + cardW - 18*scale
	if vm.TargetChip != "" {
		bx, by, bw, bh := targetBadgeRectLogical()
		px, py, pw, ph := bx*scale, by*scale, bw*scale, bh*scale
		inputRight = px - 12*scale

		var fillCol, borderCol, txtCol color.NRGBA
		if vm.TargetAll {
			fillCol = pal.Amber
			borderCol = pal.Amber
			txtCol = pal.AmberText
		} else {
			fillCol = pal.AmberSoftBg
			if vm.TargetHover {
				fillCol.A = addClampedUint8(fillCol.A, 28)
			}
			borderCol = color.NRGBA{R: pal.Amber.R, G: pal.Amber.G, B: pal.Amber.B, A: 210}
			txtCol = pal.Amber
		}
		drawRoundedBox(img, px, py, pw, ph, 6*scale, fillCol, borderCol, 1.15*scale)
		badgePt := math.Max(9.0, 11.5*scale)
		drawTextCentered(img, true, badgePt, vm.TargetChip, px+pw*0.5, py+ph*0.5, txtCol)
	}

	// 4. Borderless 16.5pt input text + selection + blinking Warm Amber caret
	inputLeft := cardX + 74*scale
	inputBaselineY := cardY + 33*scale
	inputPt := math.Max(12.0, 16.5*scale)
	renderInputLine(img, vm, pal, inputPt, inputLeft, inputRight, cardY+13*scale, inputBaselineY, scale)

	// 5. Calm 11.5pt localized example whisper subtitle beneath input
	whisperPt := math.Max(9.0, 11.5*scale)
	whisperCol := pal.TextMuted
	if vm.IsError {
		whisperCol = pal.TextError
	}
	whisperMaxW := (cardX + cardW - 18*scale) - inputLeft
	whisperTxt := fontstack.Ellipsize(false, whisperPt, strings.TrimSpace(vm.Whisper), whisperMaxW)
	drawTextAt(img, false, whisperPt, whisperTxt, inputLeft, cardY+57*scale, whisperCol)

	// 6. Expandable Answer Drawer (for "what can you do?", "who painted this?", "status")
	if vm.Answer != nil && len(vm.Answer.Rows) > 0 {
		divY := int(math.Round(cardY + float64(HeaderLogicalH)*scale))
		fillRectOver(img, int(math.Round(cardX+1)), divY, int(math.Round(cardW-2)), max(1, int(math.Round(scale))), pal.Divider)

		headPt := math.Max(9.0, 11.5*scale)
		headY := float64(divY) + 20*scale
		headMaxW := cardW - 32*scale
		headTxt := fontstack.Ellipsize(true, headPt, vm.Answer.Heading, headMaxW)
		drawTextAt(img, true, headPt, headTxt, cardX+16*scale, headY, pal.TextMuted)

		rowStartY := float64(divY) + float64(DrawerHeaderH)*scale
		for i, row := range vm.Answer.Rows {
			ry := rowStartY + float64(i)*float64(DrawerRowH+DrawerRowGap)*scale
			rh := float64(DrawerRowH) * scale
			rx := cardX + 14*scale
			rw := cardW - 28*scale

			rowFill := pal.RowBg
			rowBorder := color.NRGBA{}
			borderW := 0.0
			if i == vm.SelectedRow {
				rowFill = pal.RowActiveBg
				rowBorder = color.NRGBA{R: pal.Amber.R, G: pal.Amber.G, B: pal.Amber.B, A: 140}
				borderW = 1.1 * scale
			} else if i == vm.HoverRow {
				rowFill = pal.RowHoverBg
			}
			drawRoundedBox(img, rx, ry, rw, rh, 10*scale, rowFill, rowBorder, borderW)

			textLeft := rx + 12*scale
			if row.Badge != "" {
				tagW := 42 * scale
				tagH := 20 * scale
				tagX := rx + 10*scale
				tagY := ry + (rh-tagH)*0.5
				drawRoundedBox(img, tagX, tagY, tagW, tagH, 5*scale, pal.BadgeBg, color.NRGBA{}, 0)
				tagPt := math.Max(8.0, 9.5*scale)
				drawTextCentered(img, true, tagPt, row.Badge, tagX+tagW*0.5, tagY+tagH*0.5, pal.Amber)
				textLeft = tagX + tagW + 10*scale
			}

			textRight := rx + rw - 12*scale
			hint := strings.TrimSpace(row.ActionHint)
			cta := strings.TrimSpace(row.PrimaryCTA)
			if cta == "" && i == 0 && vm.Answer.ActionLabel != "" {
				cta = strings.TrimSpace(vm.Answer.ActionLabel)
			}
			if cta != "" {
				ctaPt := math.Max(9.0, 11.0*scale)
				ctaW := fontstack.MeasureWidth(true, ctaPt, cta) + 20*scale
				ctaH := 26 * scale
				ctaX := rx + rw - 10*scale - ctaW
				ctaY := ry + (rh-ctaH)*0.5
				drawRoundedBox(img, ctaX, ctaY, ctaW, ctaH, 7*scale, pal.Amber, pal.Amber, 0)
				drawTextCentered(img, true, ctaPt, cta, ctaX+ctaW*0.5, ctaY+ctaH*0.5, pal.AmberText)
				textRight = ctaX - 10*scale
			} else if hint != "" {
				hintPt := math.Max(9.0, 11.0*scale)
				hw := fontstack.MeasureWidth(true, hintPt, hint)
				drawTextAt(img, true, hintPt, hint, rx+rw-12*scale-hw, ry+rh*0.5+4*scale, pal.Amber)
				textRight = rx + rw - 18*scale - hw
			}

			availW := max(40*scale, textRight-textLeft)
			titlePt := math.Max(10.0, 12.5*scale)
			subPt := math.Max(9.0, 11.0*scale)
			if strings.TrimSpace(row.Subtitle) != "" {
				tTxt := fontstack.Ellipsize(true, titlePt, row.Title, availW)
				sTxt := fontstack.Ellipsize(false, subPt, row.Subtitle, availW)
				drawTextAt(img, true, titlePt, tTxt, textLeft, ry+20*scale, pal.TextPrimary)
				drawTextAt(img, false, subPt, sTxt, textLeft, ry+38*scale, pal.TextMuted)
			} else {
				tTxt := fontstack.Ellipsize(true, titlePt, row.Title, availW)
				drawTextAt(img, true, titlePt, tTxt, textLeft, ry+rh*0.5+4*scale, pal.TextPrimary)
			}
		}
	}

	// 7. Animated 2.5px Warm Amber bottom shimmer bar while Executing
	if vm.Executing {
		drawBottomShimmer(img, cardX, cardY, cardW, cardH, rad, scale, vm.ShimmerPhase, pal.Amber)
	}

	premul = packPremultipliedRGBA(img)
	return img, premul, pixW, pixH
}

func renderInputLine(
	img *image.NRGBA,
	vm ViewModel,
	pal Palette,
	pt float64,
	leftX, rightX, topY, baselineY, scale float64,
) {
	maxW := max(20.0, rightX-leftX)
	runes := []rune(vm.Input)
	cursor := vm.CursorRunes
	if cursor < 0 {
		cursor = 0
	}
	if cursor > len(runes) {
		cursor = len(runes)
	}

	if len(runes) == 0 {
		ph := vm.Placeholder
		if ph == "" {
			ph = i18n.T("Ask Chilli for art, moods, or screen controls…")
		}
		phFit := fontstack.Ellipsize(false, pt, ph, maxW)
		drawTextAt(img, false, pt, phFit, leftX, baselineY, pal.TextPlaceholder)
		if vm.CaretVisible && !vm.Executing {
			caretW := max(2, int(math.Round(2*scale)))
			caretH := int(math.Round(21 * scale))
			fillRectOver(img, int(math.Round(leftX)), int(math.Round(topY+2*scale)), caretW, caretH, pal.Amber)
		}
		return
	}

	prefixW := fontstack.MeasureWidth(false, pt, string(runes[:cursor]))
	totalW := fontstack.MeasureWidth(false, pt, vm.Input)
	scrollX := 0.0
	if prefixW > maxW-6*scale {
		scrollX = prefixW - (maxW - 6*scale)
	}
	if totalW-scrollX < maxW && totalW > maxW {
		scrollX = max(0, totalW-maxW+6*scale)
	}

	clipRect := image.Rect(
		int(math.Round(leftX)),
		int(math.Round(topY)),
		int(math.Round(rightX+2*scale)),
		int(math.Round(topY+32*scale)),
	)

	if vm.SelectedAll {
		selW := min(maxW, totalW)
		fillRectOver(img, clipRect.Min.X, int(math.Round(topY+2*scale)), int(math.Round(selW)), int(math.Round(22*scale)), pal.SelectionBg)
	}

	drawTextClipped(img, false, pt, vm.Input, leftX-scrollX, baselineY, pal.TextPrimary, clipRect)

	if vm.CaretVisible && !vm.Executing {
		cx := int(math.Round(leftX + prefixW - scrollX))
		if cx >= clipRect.Min.X && cx <= clipRect.Max.X {
			caretW := max(2, int(math.Round(2*scale)))
			caretH := int(math.Round(21 * scale))
			fillRectOver(img, cx, int(math.Round(topY+2*scale)), caretW, caretH, pal.Amber)
		}
	}
}

func drawGlassCardWithShadow(
	img *image.NRGBA,
	x, y, w, h, r, scale float64,
	pal Palette,
	dark bool,
) {
	b := img.Bounds()
	halfW := w * 0.5
	halfH := h * 0.5
	cx := x + halfW
	cy := y + halfH

	shOffY := 6.0 * scale
	shBlur := 16.5 * scale
	shMaxA := 92.0
	if !dark {
		shMaxA = 56.0
	}
	borderW := max(1.0, 1.05*scale)

	for py := b.Min.Y; py < b.Max.Y; py++ {
		fy := float64(py) + 0.5
		rowOff := py * img.Stride
		for px := b.Min.X; px < b.Max.X; px++ {
			fx := float64(px) + 0.5
			dCard := roundedBoxSDF(fx-cx, fy-cy, halfW, halfH, r)

			if dCard > 0.65 {
				dSh := roundedBoxSDF(fx-cx, fy-(cy+shOffY), halfW, halfH, r+2*scale)
				if dSh < shBlur {
					t := clamp01(1.0 - max(0.0, dSh)/shBlur)
					a := uint8(math.Round(shMaxA * t * t * (3 - 2*t)))
					if a > 0 {
						idx := rowOff + px*4
						img.Pix[idx+0] = 0
						img.Pix[idx+1] = 0
						img.Pix[idx+2] = 0
						img.Pix[idx+3] = a
					}
				}
				continue
			}

			cov := clamp01(0.5 - dCard)
			col := pal.CardBg

			// Inset inner specular 1px border (centered 0.65px inside edge so zero outer chalk halo appears)
			if dCard <= -0.15 && dCard > -borderW-0.8 {
				bt := clamp01(1.0 - math.Abs(dCard+0.35+borderW*0.5)/(borderW*0.5+0.45))
				col = blendColor(col, pal.Border, bt)
				if fy < y+r*0.55 && dCard < -borderW*0.5 {
					ht := clamp01(1.0 - (fy-y)/(2.0*scale))
					col = blendColor(col, pal.TopHighlight, ht*0.65)
				}
			}

			outA := uint8(math.Round(float64(col.A) * cov))
			if cov < 1.0 {
				dSh := roundedBoxSDF(fx-cx, fy-(cy+shOffY), halfW, halfH, r+2*scale)
				if dSh < shBlur {
					t := clamp01(1.0 - max(0.0, dSh)/shBlur)
					shA := uint8(math.Round(shMaxA * t * t * (3 - 2*t)))
					if shA > 0 {
						bg := color.NRGBA{R: 0, G: 0, B: 0, A: shA}
						fg := color.NRGBA{R: col.R, G: col.G, B: col.B, A: outA}
						comp := alphaOver(bg, fg)
						idx := rowOff + px*4
						img.Pix[idx+0] = comp.R
						img.Pix[idx+1] = comp.G
						img.Pix[idx+2] = comp.B
						img.Pix[idx+3] = comp.A
						continue
					}
				}
			}

			idx := rowOff + px*4
			img.Pix[idx+0] = col.R
			img.Pix[idx+1] = col.G
			img.Pix[idx+2] = col.B
			img.Pix[idx+3] = outA
		}
	}
}

func drawRoundedBox(
	img *image.NRGBA,
	x, y, w, h, r float64,
	fill, border color.NRGBA,
	borderW float64,
) {
	b := img.Bounds()
	x0 := max(b.Min.X, int(math.Floor(x-1)))
	y0 := max(b.Min.Y, int(math.Floor(y-1)))
	x1 := min(b.Max.X, int(math.Ceil(x+w+1)))
	y1 := min(b.Max.Y, int(math.Ceil(y+h+1)))

	halfW := w * 0.5
	halfH := h * 0.5
	cx := x + halfW
	cy := y + halfH

	for py := y0; py < y1; py++ {
		fy := float64(py) + 0.5
		for px := x0; px < x1; px++ {
			fx := float64(px) + 0.5
			d := roundedBoxSDF(fx-cx, fy-cy, halfW, halfH, r)
			if d >= 0.6 {
				continue
			}
			cov := clamp01(0.5 - d)
			col := fill
			if borderW > 0 && border.A > 0 && d > -borderW-0.5 {
				bt := clamp01(1.0 - math.Abs(d+borderW*0.5)/(borderW*0.5+0.5))
				col = blendColor(col, border, bt)
			}
			fg := color.NRGBA{R: col.R, G: col.G, B: col.B, A: uint8(math.Round(float64(col.A) * cov))}
			blendPixelOver(img, px, py, fg)
		}
	}
}

func drawBottomShimmer(
	img *image.NRGBA,
	cardX, cardY, cardW, cardH, rad, scale, phase float64,
	amber color.NRGBA,
) {
	p := phase - math.Floor(phase)
	bandW := cardW * 0.42
	center := (cardX - bandW*0.5) + p*(cardW+bandW)
	barH := max(2.0, 2.6*scale)

	b := img.Bounds()
	y0 := max(b.Min.Y, int(math.Floor(cardY+cardH-barH-1)))
	y1 := min(b.Max.Y, int(math.Ceil(cardY+cardH)))
	x0 := max(b.Min.X, int(math.Floor(cardX)))
	x1 := min(b.Max.X, int(math.Ceil(cardX+cardW)))

	halfW := cardW * 0.5
	halfH := cardH * 0.5
	cx := cardX + halfW
	cy := cardY + halfH

	for py := y0; py < y1; py++ {
		fy := float64(py) + 0.5
		for px := x0; px < x1; px++ {
			fx := float64(px) + 0.5
			if roundedBoxSDF(fx-cx, fy-cy, halfW, halfH, rad) > -0.5 {
				continue
			}
			dist := math.Abs(fx-center) / (bandW * 0.5)
			if dist >= 1.0 {
				continue
			}
			alpha := uint8(math.Round(240.0 * (1.0 - dist) * (1.0 - dist)))
			blendPixelOver(img, px, py, color.NRGBA{R: amber.R, G: amber.G, B: amber.B, A: alpha})
		}
	}
}

func roundedBoxSDF(px, py, halfW, halfH, r float64) float64 {
	qx := math.Abs(px) - (halfW - r)
	qy := math.Abs(py) - (halfH - r)
	outX := max(qx, 0.0)
	outY := max(qy, 0.0)
	outside := math.Hypot(outX, outY)
	inside := min(max(qx, qy), 0.0)
	return outside + inside - r
}

func fillRectOver(img *image.NRGBA, x, y, w, h int, col color.NRGBA) {
	b := img.Bounds()
	x0 := max(b.Min.X, x)
	y0 := max(b.Min.Y, y)
	x1 := min(b.Max.X, x+w)
	y1 := min(b.Max.Y, y+h)
	for py := y0; py < y1; py++ {
		for px := x0; px < x1; px++ {
			blendPixelOver(img, px, py, col)
		}
	}
}

func blendPixelOver(img *image.NRGBA, px, py int, fg color.NRGBA) {
	if fg.A == 0 {
		return
	}
	idx := py*img.Stride + px*4
	if fg.A == 255 || img.Pix[idx+3] == 0 {
		img.Pix[idx+0] = fg.R
		img.Pix[idx+1] = fg.G
		img.Pix[idx+2] = fg.B
		img.Pix[idx+3] = fg.A
		return
	}
	bg := color.NRGBA{R: img.Pix[idx+0], G: img.Pix[idx+1], B: img.Pix[idx+2], A: img.Pix[idx+3]}
	out := alphaOver(bg, fg)
	img.Pix[idx+0] = out.R
	img.Pix[idx+1] = out.G
	img.Pix[idx+2] = out.B
	img.Pix[idx+3] = out.A
}

func alphaOver(bg, fg color.NRGBA) color.NRGBA {
	fa := float64(fg.A) / 255.0
	ba := float64(bg.A) / 255.0
	oa := fa + ba*(1.0-fa)
	if oa <= 1e-6 {
		return color.NRGBA{}
	}
	r := (float64(fg.R)*fa + float64(bg.R)*ba*(1.0-fa)) / oa
	g := (float64(fg.G)*fa + float64(bg.G)*ba*(1.0-fa)) / oa
	bl := (float64(fg.B)*fa + float64(bg.B)*ba*(1.0-fa)) / oa
	return color.NRGBA{
		R: uint8(math.Round(r)),
		G: uint8(math.Round(g)),
		B: uint8(math.Round(bl)),
		A: uint8(math.Round(oa * 255.0)),
	}
}

func blendColor(a, b color.NRGBA, t float64) color.NRGBA {
	t = clamp01(t)
	return color.NRGBA{
		R: uint8(math.Round(float64(a.R)*(1-t) + float64(b.R)*t)),
		G: uint8(math.Round(float64(a.G)*(1-t) + float64(b.G)*t)),
		B: uint8(math.Round(float64(a.B)*(1-t) + float64(b.B)*t)),
		A: uint8(math.Round(float64(a.A)*(1-t) + float64(b.A)*t)),
	}
}

func packPremultipliedRGBA(src *image.NRGBA) []byte {
	w := src.Bounds().Dx()
	h := src.Bounds().Dy()
	out := make([]byte, w*h*4)
	di := 0
	for y := 0; y < h; y++ {
		si := y * src.Stride
		for x := 0; x < w; x++ {
			r := uint32(src.Pix[si+0])
			g := uint32(src.Pix[si+1])
			b := uint32(src.Pix[si+2])
			a := uint32(src.Pix[si+3])
			out[di+0] = uint8((r*a + 127) / 255) //nolint:gosec // G115: r,a in [0,255] => (r*a+127)/255 in [0,255]
			out[di+1] = uint8((g*a + 127) / 255) //nolint:gosec // G115: g,a in [0,255] => (g*a+127)/255 in [0,255]
			out[di+2] = uint8((b*a + 127) / 255) //nolint:gosec // G115: b,a in [0,255] => (b*a+127)/255 in [0,255]
			out[di+3] = src.Pix[si+3]
			si += 4
			di += 4
		}
	}
	return out
}

func drawTextAt(img *image.NRGBA, bold bool, pt float64, text string, x, baselineY float64, col color.NRGBA) {
	if text == "" {
		return
	}
	fontstack.WithFace(bold, pt, func(face font.Face) {
		d := &font.Drawer{
			Dst:  img,
			Src:  image.NewUniform(col),
			Face: face,
			Dot: fixed.Point26_6{
				X: fixed.I(int(math.Round(x))),
				Y: fixed.I(int(math.Round(baselineY))),
			},
		}
		d.DrawString(text)
	})
}

func drawTextCentered(img *image.NRGBA, bold bool, pt float64, text string, cx, cy float64, col color.NRGBA) {
	if text == "" {
		return
	}
	fontstack.WithFace(bold, pt, func(face font.Face) {
		adv := font.MeasureString(face, text)
		m := face.Metrics()
		asc := float64(m.Ascent) / 64.0
		desc := float64(m.Descent) / 64.0
		x := cx - (float64(adv)/64.0)*0.5
		y := cy + (asc-desc)*0.46
		d := &font.Drawer{
			Dst:  img,
			Src:  image.NewUniform(col),
			Face: face,
			Dot: fixed.Point26_6{
				X: fixed.I(int(math.Round(x))),
				Y: fixed.I(int(math.Round(y))),
			},
		}
		d.DrawString(text)
	})
}

func drawTextClipped(
	img *image.NRGBA,
	bold bool,
	pt float64,
	text string,
	x, baselineY float64,
	col color.NRGBA,
	clip image.Rectangle,
) {
	if text == "" {
		return
	}
	clipped := clip.Intersect(img.Bounds())
	if clipped.Empty() {
		return
	}
	sub := img.SubImage(clipped).(*image.NRGBA)
	fontstack.WithFace(bold, pt, func(face font.Face) {
		d := &font.Drawer{
			Dst:  sub,
			Src:  image.NewUniform(col),
			Face: face,
			Dot: fixed.Point26_6{
				X: fixed.I(int(math.Round(x))),
				Y: fixed.I(int(math.Round(baselineY))),
			},
		}
		d.DrawString(text)
	})
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func addClampedUint8(a, delta uint8) uint8 {
	if a > 255-delta {
		return 255
	}
	return a + delta
}

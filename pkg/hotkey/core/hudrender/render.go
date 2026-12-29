package hudrender

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"sync"

	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/core/keymap"
	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/native"
	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

const (
	PillLogicalWidth          = 462
	PillLogicalHeight         = 60
	MiniMapWidth              = 84.0
	MiniMapHeight             = 38.0
	DefaultProcessingFallback = "Processing, please wait..."
)

type arrowDir uint8

const (
	arrowUp arrowDir = iota
	arrowDown
	arrowLeft
	arrowRight
)

// Palette defines Spice's theme-aware HUD colors matching ui/ui.go's Tune Image palette
// (kept strictly inside core/hudrender with zero Fyne or ui imports).
type Palette struct {
	Surface       color.NRGBA
	Border        color.NRGBA
	BumpBorder    color.NRGBA
	CellInactive  color.NRGBA
	CellTextInact color.NRGBA
	CellDisabled  color.NRGBA
	TextDisabled  color.NRGBA
	Accent        color.NRGBA // Spice Warm Amber #FF9800
	AccentText    color.NRGBA // Deep charcoal #1E1E23 on Amber
	HeartActive   color.NRGBA // Spice Chili Red #DC3C28
	BadgeInactive color.NRGBA
	BarTrack      color.NRGBA
}

// PaletteForTheme returns Spice's official Dark or Light HUD color scheme.
func PaletteForTheme(dark bool) Palette {
	amber := color.NRGBA{R: 0xFF, G: 0x98, B: 0x00, A: 255}
	chili := color.NRGBA{R: 0xDC, G: 0x3C, B: 0x28, A: 255}
	darkText := color.NRGBA{R: 30, G: 30, B: 35, A: 255}

	if dark {
		return Palette{
			Surface:       color.NRGBA{R: 30, G: 30, B: 35, A: 236},
			Border:        color.NRGBA{R: 70, G: 70, B: 80, A: 255},
			BumpBorder:    chili,
			CellInactive:  color.NRGBA{R: 50, G: 50, B: 58, A: 255},
			CellTextInact: color.NRGBA{R: 200, G: 200, B: 210, A: 255},
			CellDisabled:  color.NRGBA{R: 38, G: 38, B: 44, A: 255},
			TextDisabled:  color.NRGBA{R: 78, G: 78, B: 90, A: 255},
			Accent:        amber,
			AccentText:    darkText,
			HeartActive:   chili,
			BadgeInactive: color.NRGBA{R: 95, G: 95, B: 108, A: 255},
			BarTrack:      color.NRGBA{R: 55, G: 55, B: 65, A: 200},
		}
	}
	return Palette{
		Surface:       color.NRGBA{R: 244, G: 244, B: 247, A: 240},
		Border:        color.NRGBA{R: 200, G: 200, B: 210, A: 255},
		BumpBorder:    chili,
		CellInactive:  color.NRGBA{R: 220, G: 220, B: 225, A: 255},
		CellTextInact: color.NRGBA{R: 50, G: 50, B: 58, A: 255},
		CellDisabled:  color.NRGBA{R: 232, G: 232, B: 237, A: 255},
		TextDisabled:  color.NRGBA{R: 176, G: 176, B: 186, A: 255},
		Accent:        amber,
		AccentText:    darkText,
		HeartActive:   chili,
		BadgeInactive: color.NRGBA{R: 150, G: 150, B: 162, A: 255},
		BarTrack:      color.NRGBA{R: 210, G: 210, B: 218, A: 220},
	}
}

var (
	parsedFontOnce sync.Once
	parsedBoldFont *opentype.Font

	fontFaceMu    sync.Mutex
	fontFaceCache = map[int]font.Face{}
)

func getBoldFont() *opentype.Font {
	parsedFontOnce.Do(func() {
		f, err := opentype.Parse(gobold.TTF)
		if err == nil {
			parsedBoldFont = f
		}
	})
	return parsedBoldFont
}

func getCachedFaceLocked(ptSize float64) font.Face {
	key := int(math.Round(ptSize * 100))
	if face, ok := fontFaceCache[key]; ok {
		return face
	}
	f := getBoldFont()
	if f == nil {
		return nil
	}
	face, err := opentype.NewFace(f, &opentype.FaceOptions{
		Size:    ptSize,
		DPI:     72,
		Hinting: font.HintingFull,
	})
	if err != nil {
		return nil
	}
	fontFaceCache[key] = face
	return face
}

// RenderPill renders a premultiplied DPI-scaled *image.RGBA of the Spice Power HUD pill.
// All text is strictly ASCII/Latin digits and sanitized keycaps so zero CJK tofu boxes occur.
func RenderPill(vm native.HUDViewModel, scale float64) *image.RGBA {
	if scale <= 0 {
		scale = 1.0
	}
	w := int(math.Round(float64(PillLogicalWidth) * scale))
	h := int(math.Round(float64(PillLogicalHeight) * scale))
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	pal := PaletteForTheme(vm.DarkTheme)

	// 1. Rounded pill backdrop + subtle 1pt border
	borderCol := pal.Border
	if vm.OutOfRangeBump {
		borderCol = pal.BumpBorder
	}
	drawRoundedRect(img, 0, 0, float64(w), float64(h), 14*scale, pal.Surface, borderCol, 1.2*scale)

	smallPt := 9.0 * scale
	badgePt := 8.5 * scale
	focusDim := vm.FocusModeActive
	perImgDim := vm.PerImageControlsDisabled || vm.FocusModeActive

	// 2. Left Zone: Spatial Monitor Mini-Map (x: 12..96, y: 10..48)
	// When ALL is active across 2+ displays, wrap the Mini-Map in a Warm Amber group halo.
	if !vm.Processing && !focusDim && vm.TargetID == -1 && len(vm.MiniMapRects) > 1 {
		drawRoundedRect(img, 8*scale, 6*scale, 92*scale, 46*scale, 6*scale, color.NRGBA{}, pal.Accent, 1.2*scale)
	}
	mmX := 12.0 * scale
	mmY := 10.0 * scale
	for i, r := range vm.MiniMapRects {
		targeted := !vm.Processing && !focusDim && (vm.TargetID == -1 || vm.TargetID == r.ID)
		fill := pal.CellInactive
		txt := pal.CellTextInact
		if vm.Processing {
			txt = pal.BadgeInactive
		} else if focusDim {
			fill = pal.CellDisabled
			txt = pal.TextDisabled
		} else if targeted {
			fill = pal.Accent
			txt = pal.AccentText
		}
		rx := mmX + r.X*scale
		ry := mmY + r.Y*scale
		rw := r.W * scale
		rh := r.H * scale
		drawRoundedRect(img, rx, ry, rw, rh, 3.0*scale, fill, pal.Border, 0.8*scale)
		label := fmt.Sprintf("%d", i+1)
		if i < 9 {
			drawCenteredText(img, smallPt, label, rx+rw*0.5, ry+rh*0.5, txt)
		}
	}

	// Vertical divider 1
	fillSolidRect(img, int(math.Round(104*scale)), int(math.Round(12*scale)), max(1, int(math.Round(scale))), int(math.Round(34*scale)), pal.Border)

	// 3. Crop Zone: Positional 3x3 Crop Grid + [G] Auto cell (x: 114..184)
	labels := keymap.SanitizeGridLabels(vm.GridLabels)
	cell := 13.0 * scale
	gap := 2.5 * scale
	gx0 := 114.0 * scale
	gy0 := 7.0 * scale

	for row := 0; row < 3; row++ {
		for col := 0; col < 3; col++ {
			idx := row*3 + col
			anchorVal := keymap.AnchorTopLeft + idx
			fill := pal.CellInactive
			txt := pal.CellTextInact
			if vm.Processing {
				txt = pal.BadgeInactive
			} else if perImgDim {
				fill = pal.CellDisabled
				txt = pal.TextDisabled
			} else if vm.ActiveAnchor == anchorVal {
				fill = pal.Accent
				txt = pal.AccentText
			}
			cx := gx0 + float64(col)*(cell+gap)
			cy := gy0 + float64(row)*(cell+gap)
			drawRoundedRect(img, cx, cy, cell, cell, 3.0*scale, fill, color.NRGBA{}, 0)
			drawCenteredText(img, smallPt, labels[idx], cx+cell*0.5, cy+cell*0.5, txt)
		}
	}

	// [G] Auto pill directly beside the 3x3 grid
	autoX := gx0 + 3*(cell+gap) + 3*scale
	autoY := gy0 + (3*cell+2*gap-18*scale)*0.5
	autoW := 22.0 * scale
	autoH := 18.0 * scale
	autoFill := pal.CellInactive
	autoTxt := pal.CellTextInact
	if vm.Processing {
		autoTxt = pal.BadgeInactive
	} else if perImgDim {
		autoFill = pal.CellDisabled
		autoTxt = pal.TextDisabled
	} else if vm.ActiveAnchor == keymap.AnchorAuto || vm.ActiveAnchor == 0 {
		autoFill = pal.Accent
		autoTxt = pal.AccentText
	}
	drawRoundedRect(img, autoX, autoY, autoW, autoH, 4.0*scale, autoFill, color.NRGBA{}, 0)
	drawCenteredText(img, smallPt, "G", autoX+autoW*0.5, autoY+autoH*0.5, autoTxt)

	// Vertical divider 2
	fillSolidRect(img, int(math.Round(192*scale)), int(math.Round(12*scale)), max(1, int(math.Round(scale))), int(math.Round(34*scale)), pal.Border)

	// 4. Navigation & Rating Zone: Inverted-T Arrow Key Cluster (x: 202..274)
	// Left/Right (Prev/Next) remain active on ALL; Up (Favorite) & Down (Delete & Block) dim when perImgDim.
	chipStyle := func(disabled bool) (fill, border, txt color.NRGBA) {
		if vm.Processing {
			return pal.CellInactive, pal.Border, pal.BadgeInactive
		}
		if disabled {
			return pal.CellDisabled, pal.CellDisabled, pal.TextDisabled
		}
		return pal.CellInactive, pal.Border, pal.CellTextInact
	}

	aw := 22.0 * scale
	ah := 18.0 * scale
	lrFill, lrBorder, lrGlyph := chipStyle(focusDim)
	udFill, udBorder, udGlyph := chipStyle(perImgDim)
	drawArrowKeyChip(img, 227*scale, 9*scale, aw, ah, arrowUp, udFill, udBorder, udGlyph, scale)
	drawArrowKeyChip(img, 202*scale, 30*scale, aw, ah, arrowLeft, lrFill, lrBorder, lrGlyph, scale)
	drawArrowKeyChip(img, 227*scale, 30*scale, aw, ah, arrowDown, udFill, udBorder, udGlyph, scale)
	drawArrowKeyChip(img, 252*scale, 30*scale, aw, ah, arrowRight, lrFill, lrBorder, lrGlyph, scale)

	// Vertical divider 3
	fillSolidRect(img, int(math.Round(284*scale)), int(math.Round(12*scale)), max(1, int(math.Round(scale))), int(math.Round(34*scale)), pal.Border)

	// 5. Right Zone: Pure Vector Status Badges (Frame, Heart, Pause) + Target Pill + Core Action Chips (x: 294..450)
	badgeY := 12.0 * scale
	frameCol := pal.BadgeInactive
	if !vm.Processing {
		if perImgDim {
			frameCol = pal.TextDisabled
		} else if vm.FrameActive {
			frameCol = pal.Accent
		}
	}
	drawFrameIcon(img, 296*scale, badgeY, 15*scale, 12*scale, frameCol, scale)

	heartCol := pal.BadgeInactive
	if !vm.Processing {
		if perImgDim {
			heartCol = pal.TextDisabled
		} else if vm.Favorited {
			heartCol = pal.HeartActive
		}
	}
	drawHeartIcon(img, 320*scale, badgeY, 13*scale, heartCol)

	pauseCol := pal.BadgeInactive
	if !vm.Processing {
		if focusDim {
			pauseCol = pal.TextDisabled
		} else if vm.Paused {
			pauseCol = pal.Accent
		}
	}
	drawPauseIcon(img, 342*scale, badgeY, 11*scale, 12*scale, pauseCol, scale)

	// Target indicator chip on top-right ("ALL" solid Warm Amber pill vs "#N" outlined Warm Amber pill)
	targetChip := "ALL"
	if vm.TargetID >= 0 {
		slot := vm.TargetID + 1
		for i, m := range vm.Monitors {
			if m.ID == vm.TargetID {
				slot = i + 1
				break
			}
		}
		targetChip = fmt.Sprintf("#%d", slot)
	}
	targetFill := pal.CellInactive
	targetBorder := pal.Accent
	targetBorderW := 1.2 * scale
	targetChipCol := pal.Accent
	if vm.Processing {
		targetBorder = pal.Border
		targetBorderW = 0.8 * scale
		targetChipCol = pal.BadgeInactive
	} else if vm.TargetID == -1 {
		targetFill = pal.Accent
		targetBorder = pal.Accent
		targetChipCol = pal.AccentText
	}
	drawRoundedRect(img, 408*scale, 9*scale, 42*scale, 17*scale, 4*scale, targetFill, targetBorder, targetBorderW)
	drawCenteredText(img, badgePt, targetChip, 429*scale, 17.5*scale, targetChipCol)

	// Bottom row: core action keycaps ("TAB" / "F" / "P" / "R" / "I" / "H")
	chipY := 32.0 * scale
	chipH := 15.0 * scale
	tabFill, tabBorder, tabTxt := chipStyle(false)
	perFill, perBorder, perTxt := chipStyle(perImgDim)
	glbFill, glbBorder, glbTxt := chipStyle(focusDim)
	hFill, hBorder, hTxt := chipStyle(false)
	if !vm.Processing && vm.FocusModeActive {
		hFill = pal.Accent
		hBorder = pal.Accent
		hTxt = pal.AccentText
	}
	drawKeyChipStyled(img, badgePt, 294*scale, chipY, 32*scale, chipH, "TAB", tabFill, tabBorder, tabTxt, scale)
	drawKeyChipStyled(img, badgePt, 330*scale, chipY, 20*scale, chipH, "F", perFill, perBorder, perTxt, scale)
	drawKeyChipStyled(img, badgePt, 354*scale, chipY, 20*scale, chipH, "P", glbFill, glbBorder, glbTxt, scale)
	drawKeyChipStyled(img, badgePt, 378*scale, chipY, 20*scale, chipH, "R", glbFill, glbBorder, glbTxt, scale)
	drawKeyChipStyled(img, badgePt, 402*scale, chipY, 20*scale, chipH, "I", perFill, perBorder, perTxt, scale)
	drawKeyChipStyled(img, badgePt, 426*scale, chipY, 24*scale, chipH, "H", hFill, hBorder, hTxt, scale)

	// 4b. Blocking Processing Overlay (dims controls behind a translucent scrim + centered status message)
	if vm.Processing {
		inset := 1.4 * scale
		scrimCol := color.NRGBA{R: 22, G: 22, B: 27, A: 204}
		statusTxtCol := color.NRGBA{R: 242, G: 242, B: 247, A: 255}
		if !vm.DarkTheme {
			scrimCol = color.NRGBA{R: 242, G: 242, B: 246, A: 212}
			statusTxtCol = color.NRGBA{R: 30, G: 30, B: 35, A: 255}
		}
		drawRoundedRect(img, inset, inset, float64(w)-2*inset, float64(h)-2*inset, 12.6*scale, scrimCol, color.NRGBA{}, 0)
		drawFittedStatusText(img, scale, vm.StatusText, float64(w)*0.5, float64(h)*0.46, float64(w)-28*scale, statusTxtCol)
	}

	// 5. Bottom 2px countdown hairline (full Warm Amber bar while Processing, drains to 0 when idle)
	barH := max(2, int(math.Round(2*scale)))
	barPadX := int(math.Round(16 * scale))
	barMaxW := w - 2*barPadX
	barY := h - barH - int(math.Round(2*scale))
	if barMaxW > 0 {
		fillSolidRect(img, barPadX, barY, barMaxW, barH, pal.BarTrack)
		frac := vm.IdleFraction
		if vm.Processing {
			frac = 1.0
		}
		if frac < 0 {
			frac = 0
		}
		if frac > 1 {
			frac = 1
		}
		fillW := int(math.Round(float64(barMaxW) * frac))
		if fillW > 0 {
			fillSolidRect(img, barPadX, barY, fillW, barH, pal.Accent)
		}
	}

	return img
}

func drawKeyChipStyled(img *image.RGBA, ptSize, x, y, w, h float64, label string, fill, border, txtCol color.NRGBA, scale float64) {
	drawRoundedRect(img, x, y, w, h, 3*scale, fill, border, 0.7*scale)
	drawCenteredText(img, ptSize, label, x+w*0.5, y+h*0.5, txtCol)
}

func drawArrowKeyChip(img *image.RGBA, x, y, w, h float64, dir arrowDir, fill, border, glyphCol color.NRGBA, scale float64) {
	drawRoundedRect(img, x, y, w, h, 3.5*scale, fill, border, 0.7*scale)
	cx := x + w*0.5
	cy := y + h*0.5
	arm := 4.0 * scale
	wing := 2.9 * scale
	radius := math.Max(0.72, 0.82*scale)

	var sx0, sy0, sx1, sy1 float64
	var wx0, wy0, wx1, wy1 float64
	var vx0, vy0, vx1, vy1 float64
	switch dir {
	case arrowLeft:
		sx0, sy0, sx1, sy1 = cx-arm, cy, cx+arm, cy
		wx0, wy0, wx1, wy1 = cx-arm, cy, cx-arm+wing, cy-wing
		vx0, vy0, vx1, vy1 = cx-arm, cy, cx-arm+wing, cy+wing
	case arrowRight:
		sx0, sy0, sx1, sy1 = cx-arm, cy, cx+arm, cy
		wx0, wy0, wx1, wy1 = cx+arm, cy, cx+arm-wing, cy-wing
		vx0, vy0, vx1, vy1 = cx+arm, cy, cx+arm-wing, cy+wing
	case arrowUp:
		sx0, sy0, sx1, sy1 = cx, cy-arm, cx, cy+arm
		wx0, wy0, wx1, wy1 = cx, cy-arm, cx-wing, cy-arm+wing
		vx0, vy0, vx1, vy1 = cx, cy-arm, cx+wing, cy-arm+wing
	default: // arrowDown
		sx0, sy0, sx1, sy1 = cx, cy-arm, cx, cy+arm
		wx0, wy0, wx1, wy1 = cx, cy+arm, cx-wing, cy+arm-wing
		vx0, vy0, vx1, vy1 = cx, cy+arm, cx+wing, cy+arm-wing
	}

	pad := arm + radius + 2
	x0 := max(0, int(math.Floor(cx-pad)))
	y0 := max(0, int(math.Floor(cy-pad)))
	x1 := min(img.Bounds().Dx()-1, int(math.Ceil(cx+pad)))
	y1 := min(img.Bounds().Dy()-1, int(math.Ceil(cy+pad)))
	for py := y0; py <= y1; py++ {
		for px := x0; px <= x1; px++ {
			fx := float64(px) + 0.5
			fy := float64(py) + 0.5
			d := math.Min(
				distPointToSegment(fx, fy, sx0, sy0, sx1, sy1),
				math.Min(
					distPointToSegment(fx, fy, wx0, wy0, wx1, wy1),
					distPointToSegment(fx, fy, vx0, vy0, vx1, vy1),
				),
			) - radius
			if d > 0.75 {
				continue
			}
			col := glyphCol
			col.A = uint8(math.Round(float64(col.A) * clamp01(0.5-d)))
			blendPixel(img, px, py, col)
		}
	}
}

func distPointToSegment(px, py, ax, ay, bx, by float64) float64 {
	dx := bx - ax
	dy := by - ay
	lenSq := dx*dx + dy*dy
	if lenSq <= 1e-9 {
		return math.Hypot(px-ax, py-ay)
	}
	t := ((px-ax)*dx + (py-ay)*dy) / lenSq
	t = math.Max(0, math.Min(1, t))
	return math.Hypot(px-(ax+t*dx), py-(ay+t*dy))
}

func drawFrameIcon(img *image.RGBA, x, y, w, h float64, c color.NRGBA, scale float64) {
	t := math.Max(1.5, 1.8*scale)
	drawRoundedRect(img, x, y, w, h, 2*scale, color.NRGBA{}, c, t)
	pad := 3.5 * scale
	if w > 2*pad && h > 2*pad {
		drawRoundedRect(img, x+pad, y+pad, w-2*pad, h-2*pad, 1*scale, c, color.NRGBA{}, 0)
	}
}

func drawPauseIcon(img *image.RGBA, x, y, w, h float64, c color.NRGBA, scale float64) {
	barW := math.Max(2, w*0.32)
	drawRoundedRect(img, x, y, barW, h, 1.2*scale, c, color.NRGBA{}, 0)
	drawRoundedRect(img, x+w-barW, y, barW, h, 1.2*scale, c, color.NRGBA{}, 0)
}

func drawHeartIcon(img *image.RGBA, x, y, size float64, c color.NRGBA) {
	x0 := int(math.Floor(x))
	y0 := int(math.Floor(y))
	x1 := int(math.Ceil(x + size))
	y1 := int(math.Ceil(y + size))
	for py := y0; py <= y1; py++ {
		for px := x0; px <= x1; px++ {
			// Normalized [-1.2..1.2] implicit heart curve: (nx^2 + ny^2 - 1)^3 - nx^2*ny^3 <= 0
			nx := ((float64(px)+0.5-x)/size*2.0 - 1.0) * 1.25
			ny := -(((float64(py)+0.5-y)/size*2.0 - 1.0) * 1.25) + 0.1
			v := nx*nx + ny*ny - 1.0
			if v*v*v-nx*nx*ny*ny*ny <= 0 {
				blendPixel(img, px, py, c)
			}
		}
	}
}

func drawRoundedRect(img *image.RGBA, x, y, w, h, r float64, fill, border color.NRGBA, borderW float64) {
	if w <= 0 || h <= 0 {
		return
	}
	if r > w*0.5 {
		r = w * 0.5
	}
	if r > h*0.5 {
		r = h * 0.5
	}
	x0 := max(0, int(math.Floor(x)))
	y0 := max(0, int(math.Floor(y)))
	x1 := min(img.Bounds().Dx()-1, int(math.Ceil(x+w)))
	y1 := min(img.Bounds().Dy()-1, int(math.Ceil(y+h)))

	for py := y0; py <= y1; py++ {
		for px := x0; px <= x1; px++ {
			lx := float64(px) + 0.5 - x
			ly := float64(py) + 0.5 - y
			dx := math.Max(math.Max(r-lx, lx-(w-r)), 0)
			dy := math.Max(math.Max(r-ly, ly-(h-r)), 0)
			dist := math.Hypot(dx, dy) - r
			if dist > 0.75 {
				continue
			}
			cov := clamp01(0.5 - dist)
			col := fill
			if border.A > 0 && borderW > 0 && dist > -borderW {
				col = border
			}
			if col.A == 0 {
				continue
			}
			col.A = uint8(math.Round(float64(col.A) * cov))
			blendPixel(img, px, py, col)
		}
	}
}

func fillSolidRect(img *image.RGBA, rx, ry, rw, rh int, c color.NRGBA) {
	b := img.Bounds()
	x0 := max(b.Min.X, rx)
	y0 := max(b.Min.Y, ry)
	x1 := min(b.Max.X, rx+rw)
	y1 := min(b.Max.Y, ry+rh)
	for py := y0; py < y1; py++ {
		for px := x0; px < x1; px++ {
			blendPixel(img, px, py, c)
		}
	}
}

func faceSupportsAllRunes(face font.Face, s string) bool {
	for _, r := range s {
		if _, _, ok := face.GlyphBounds(r); !ok {
			return false
		}
	}
	return true
}

func drawFittedStatusText(img *image.RGBA, scale float64, rawText string, cx, cy, maxWidth float64, c color.NRGBA) {
	fontFaceMu.Lock()
	defer fontFaceMu.Unlock()

	probeFace := getCachedFaceLocked(10.5 * scale)
	if probeFace == nil {
		return
	}
	text := rawText
	if text == "" || !faceSupportsAllRunes(probeFace, text) {
		text = DefaultProcessingFallback
	}

	selectedFace := probeFace
	for _, basePt := range []float64{10.5, 9.5, 8.5, 7.5} {
		selectedFace = getCachedFaceLocked(basePt * scale)
		_, adv := font.BoundString(selectedFace, text)
		if float64(adv)/64.0 <= maxWidth || maxWidth <= 0 {
			break
		}
	}

	bounds, adv := font.BoundString(selectedFace, text)
	textW := float64(adv) / 64.0
	ascent := float64(-bounds.Min.Y) / 64.0
	descent := float64(bounds.Max.Y) / 64.0
	dotX := cx - textW*0.5
	dotY := cy + (ascent-descent)*0.5

	d := &font.Drawer{
		Dst:  img,
		Src:  image.NewUniform(c),
		Face: selectedFace,
		Dot:  fixed.P(int(math.Round(dotX)), int(math.Round(dotY))),
	}
	d.DrawString(text)
}

func drawCenteredText(img *image.RGBA, ptSize float64, text string, cx, cy float64, c color.NRGBA) {
	if text == "" || ptSize <= 0 {
		return
	}
	fontFaceMu.Lock()
	defer fontFaceMu.Unlock()

	face := getCachedFaceLocked(ptSize)
	if face == nil {
		return
	}
	bounds, adv := font.BoundString(face, text)
	textW := float64(adv) / 64.0
	ascent := float64(-bounds.Min.Y) / 64.0
	descent := float64(bounds.Max.Y) / 64.0
	dotX := cx - textW*0.5
	dotY := cy + (ascent-descent)*0.5

	d := &font.Drawer{
		Dst:  img,
		Src:  image.NewUniform(c),
		Face: face,
		Dot:  fixed.P(int(math.Round(dotX)), int(math.Round(dotY))),
	}
	d.DrawString(text)
}

func blendPixel(img *image.RGBA, x, y int, src color.NRGBA) {
	if !image.Pt(x, y).In(img.Bounds()) || src.A == 0 {
		return
	}
	sa := float64(src.A) / 255.0
	sr := float64(src.R) * sa
	sg := float64(src.G) * sa
	sb := float64(src.B) * sa

	i := img.PixOffset(x, y)
	inv := 1.0 - sa
	img.Pix[i+0] = uint8(math.Min(255, math.Round(sr+float64(img.Pix[i+0])*inv)))
	img.Pix[i+1] = uint8(math.Min(255, math.Round(sg+float64(img.Pix[i+1])*inv)))
	img.Pix[i+2] = uint8(math.Min(255, math.Round(sb+float64(img.Pix[i+2])*inv)))
	img.Pix[i+3] = uint8(math.Min(255, math.Round(float64(src.A)+float64(img.Pix[i+3])*inv)))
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

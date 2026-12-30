package hudrender

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"strings"

	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/core/keymap"
	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/native"
	"github.com/dixieflatline76/Spice/v3/pkg/ui/fontstack"
	"golang.org/x/image/font"
	"golang.org/x/image/math/fixed"
)

const (
	CardLogicalWidth          = 536
	CompactCardHeight         = 62
	ZoneHeaderRowHeight       = 15
	AllHintRowHeight          = 14
	ShadowPadX                = 16
	ShadowPadTop              = 10
	ShadowPadBottom           = 18
	CardCornerRadius          = 16.0
	PillLogicalWidth          = CardLogicalWidth + ShadowPadX*2
	PillLogicalHeight         = ShadowPadTop + CompactCardHeight + ShadowPadBottom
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

// Palette defines Spice's harmonized Obsidian Dark / Frost Light HUD glass colors,
// matching Ask Chilli (ui/chillirender) 1:1 while keeping zero Fyne/ui imports.
type Palette struct {
	Surface       color.NRGBA
	Border        color.NRGBA
	TopHighlight  color.NRGBA
	Divider       color.NRGBA
	BumpBorder    color.NRGBA
	CellInactive  color.NRGBA
	CellBorder    color.NRGBA
	CellTextInact color.NRGBA
	CellDisabled  color.NRGBA
	TextDisabled  color.NRGBA
	TextMuted     color.NRGBA
	Accent        color.NRGBA // Spice Warm Amber #FF9800
	AccentText    color.NRGBA // Deep charcoal #18181E on Amber
	AccentSoftBg  color.NRGBA // Translucent Warm Amber tint
	HeartActive   color.NRGBA // Spice Chili Red #DC3C28
	StemGreen     color.NRGBA // Chilli stem green
	BadgeInactive color.NRGBA
	BarTrack      color.NRGBA
}

// PaletteForTheme returns Spice's harmonized Dark or Light glass HUD color scheme.
func PaletteForTheme(dark bool) Palette {
	amber := color.NRGBA{R: 0xFF, G: 0x98, B: 0x00, A: 255}
	chili := color.NRGBA{R: 0xDC, G: 0x3C, B: 0x28, A: 255}
	stem := color.NRGBA{R: 0x43, G: 0xA0, B: 0x47, A: 255}
	darkInk := color.NRGBA{R: 24, G: 24, B: 30, A: 255}

	if dark {
		return Palette{
			Surface:       color.NRGBA{R: 24, G: 24, B: 30, A: 236},
			Border:        color.NRGBA{R: 255, G: 255, B: 255, A: 28},
			TopHighlight:  color.NRGBA{R: 255, G: 255, B: 255, A: 22},
			Divider:       color.NRGBA{R: 255, G: 255, B: 255, A: 26},
			BumpBorder:    chili,
			CellInactive:  color.NRGBA{R: 255, G: 255, B: 255, A: 22},
			CellBorder:    color.NRGBA{R: 255, G: 255, B: 255, A: 36},
			CellTextInact: color.NRGBA{R: 232, G: 232, B: 242, A: 255},
			CellDisabled:  color.NRGBA{R: 255, G: 255, B: 255, A: 9},
			TextDisabled:  color.NRGBA{R: 255, G: 255, B: 255, A: 72},
			TextMuted:     color.NRGBA{R: 166, G: 166, B: 180, A: 255},
			Accent:        amber,
			AccentText:    darkInk,
			AccentSoftBg:  color.NRGBA{R: 0xFF, G: 0x98, B: 0x00, A: 36},
			HeartActive:   chili,
			StemGreen:     stem,
			BadgeInactive: color.NRGBA{R: 132, G: 132, B: 148, A: 255},
			BarTrack:      color.NRGBA{R: 255, G: 255, B: 255, A: 32},
		}
	}
	return Palette{
		Surface:       color.NRGBA{R: 248, G: 248, B: 252, A: 244},
		Border:        color.NRGBA{R: 20, G: 20, B: 30, A: 28},
		TopHighlight:  color.NRGBA{R: 255, G: 255, B: 255, A: 175},
		Divider:       color.NRGBA{R: 20, G: 20, B: 30, A: 24},
		BumpBorder:    chili,
		CellInactive:  color.NRGBA{R: 20, G: 20, B: 30, A: 16},
		CellBorder:    color.NRGBA{R: 20, G: 20, B: 30, A: 34},
		CellTextInact: color.NRGBA{R: 30, G: 30, B: 38, A: 255},
		CellDisabled:  color.NRGBA{R: 20, G: 20, B: 30, A: 7},
		TextDisabled:  color.NRGBA{R: 20, G: 20, B: 30, A: 74},
		TextMuted:     color.NRGBA{R: 98, G: 98, B: 112, A: 255},
		Accent:        amber,
		AccentText:    darkInk,
		AccentSoftBg:  color.NRGBA{R: 0xFF, G: 0x98, B: 0x00, A: 38},
		HeartActive:   chili,
		StemGreen:     stem,
		BadgeInactive: color.NRGBA{R: 138, G: 138, B: 152, A: 255},
		BarTrack:      color.NRGBA{R: 20, G: 20, B: 30, A: 32},
	}
}

// CardLogicalHeight returns the logical height of the rounded Quick Bar glass card
// (excluding soft shadow margins) for Compact vs. Progressive Labeled mode.
func CardLogicalHeight(vm native.HUDViewModel) int {
	h := CompactCardHeight
	if vm.ShowZoneLabels {
		h += ZoneHeaderRowHeight
		if vm.PerImageControlsDisabled && !vm.FocusModeActive {
			h += AllHintRowHeight
		}
	}
	return h
}

// LogicalSize returns the full logical HUD window dimensions (including soft shadow margins).
func LogicalSize(vm native.HUDViewModel) (w, h int) {
	return PillLogicalWidth, ShadowPadTop + CardLogicalHeight(vm) + ShadowPadBottom
}

// RenderPill renders a premultiplied DPI-scaled *image.RGBA of the harmonized Spice Quick Bar HUD.
func RenderPill(vm native.HUDViewModel, scale float64) *image.RGBA {
	if scale <= 0 {
		scale = 1.0
	}
	logW, logH := LogicalSize(vm)
	w := int(math.Round(float64(logW) * scale))
	h := int(math.Round(float64(logH) * scale))
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	pal := PaletteForTheme(vm.DarkTheme)

	cardX := float64(ShadowPadX) * scale
	cardY := float64(ShadowPadTop) * scale
	cardW := float64(CardLogicalWidth) * scale
	cardH := float64(CardLogicalHeight(vm)) * scale
	rad := CardCornerRadius * scale

	// 1. Soft analytical SDF drop shadow + Obsidian/Frost glass card + inner specular border
	drawGlassPillWithShadow(img, cardX, cardY, cardW, cardH, rad, scale, pal, vm.DarkTheme, vm.OutOfRangeBump)

	contentY := cardY
	if vm.ShowZoneLabels {
		headers := vm.ZoneHeaders
		defaults := [4]string{"SCREENS", "CROP", "CYCLE / RATE", "MODES"}
		for i := range headers {
			if strings.TrimSpace(headers[i]) == "" {
				headers[i] = defaults[i]
			}
		}
		hdrPt := math.Max(8.0, 9.0*scale)
		hdrBaseY := cardY + 15.0*scale
		hdrCol := pal.TextMuted
		drawLeftText(img, true, hdrPt, fontstack.Ellipsize(true, hdrPt, headers[0], 92*scale), cardX+14*scale, hdrBaseY, hdrCol)
		drawLeftText(img, true, hdrPt, fontstack.Ellipsize(true, hdrPt, headers[1], 80*scale), cardX+120*scale, hdrBaseY, hdrCol)
		drawLeftText(img, true, hdrPt, fontstack.Ellipsize(true, hdrPt, headers[2], 78*scale), cardX+216*scale, hdrBaseY, hdrCol)
		drawLeftText(img, true, hdrPt, fontstack.Ellipsize(true, hdrPt, headers[3], 208*scale), cardX+310*scale, hdrBaseY, hdrCol)
		contentY += float64(ZoneHeaderRowHeight) * scale
	}

	smallPt := math.Max(8.5, 9.5*scale)
	badgePt := math.Max(8.5, 9.5*scale)
	focusDim := vm.FocusModeActive
	perImgDim := vm.PerImageControlsDisabled || vm.FocusModeActive

	// 2. Zone 1: Spatial Monitor Mini-Map (cardX+14..cardX+98)
	if !vm.Processing && !focusDim && vm.TargetID == -1 && len(vm.MiniMapRects) > 1 {
		drawRoundedRect(img, cardX+10*scale, contentY+5*scale, 92*scale, 46*scale, 6*scale, color.NRGBA{}, pal.Accent, 1.2*scale)
	}
	mmX := cardX + 14.0*scale
	mmY := contentY + 9.0*scale
	for i, r := range vm.MiniMapRects {
		targeted := !vm.Processing && !focusDim && (vm.TargetID == -1 || vm.TargetID == r.ID)
		fill := pal.CellInactive
		border := pal.CellBorder
		txt := pal.CellTextInact
		if vm.Processing {
			txt = pal.BadgeInactive
		} else if focusDim {
			fill = pal.CellDisabled
			border = pal.CellDisabled
			txt = pal.TextDisabled
		} else if targeted {
			fill = pal.Accent
			border = pal.Accent
			txt = pal.AccentText
		}
		rx := mmX + r.X*scale
		ry := mmY + r.Y*scale
		rw := r.W * scale
		rh := r.H * scale
		drawRoundedRect(img, rx, ry, rw, rh, 3.5*scale, fill, border, 0.85*scale)
		if i < 9 {
			drawCenteredText(img, true, smallPt, fmt.Sprintf("%d", i+1), rx+rw*0.5, ry+rh*0.5, txt)
		}
	}

	// Vertical divider 1
	fillSolidRect(img, int(math.Round(cardX+110*scale)), int(math.Round(contentY+10*scale)), max(1, int(math.Round(scale))), int(math.Round(38*scale)), pal.Divider)

	// 3. Zone 2: Positional 3x3 Crop Grid + [G] Auto cell (cardX+120..cardX+196)
	labels := keymap.SanitizeGridLabels(vm.GridLabels)
	cell := 14.0 * scale
	gap := 2.5 * scale
	gx0 := cardX + 120.0*scale
	gy0 := contentY + 6.5*scale

	for row := 0; row < 3; row++ {
		for col := 0; col < 3; col++ {
			idx := row*3 + col
			anchorVal := keymap.AnchorTopLeft + idx
			fill := pal.CellInactive
			border := pal.CellBorder
			txt := pal.CellTextInact
			if vm.Processing {
				txt = pal.BadgeInactive
			} else if perImgDim {
				fill = pal.CellDisabled
				border = pal.CellDisabled
				txt = pal.TextDisabled
			} else if vm.ActiveAnchor == anchorVal {
				fill = pal.Accent
				border = pal.Accent
				txt = pal.AccentText
			}
			cx := gx0 + float64(col)*(cell+gap)
			cy := gy0 + float64(row)*(cell+gap)
			drawRoundedRect(img, cx, cy, cell, cell, 3.0*scale, fill, border, 0.65*scale)
			drawCenteredText(img, true, math.Max(8.0, 8.8*scale), labels[idx], cx+cell*0.5, cy+cell*0.5, txt)
		}
	}

	autoX := gx0 + 3*(cell+gap) + 3.5*scale
	autoY := gy0 + (3*cell+2*gap-19*scale)*0.5
	autoW := 23.0 * scale
	autoH := 19.0 * scale
	autoFill := pal.CellInactive
	autoBorder := pal.CellBorder
	autoTxt := pal.CellTextInact
	if vm.Processing {
		autoTxt = pal.BadgeInactive
	} else if perImgDim {
		autoFill = pal.CellDisabled
		autoBorder = pal.CellDisabled
		autoTxt = pal.TextDisabled
	} else if vm.ActiveAnchor == keymap.AnchorAuto || vm.ActiveAnchor == 0 {
		autoFill = pal.Accent
		autoBorder = pal.Accent
		autoTxt = pal.AccentText
	}
	drawRoundedRect(img, autoX, autoY, autoW, autoH, 4.0*scale, autoFill, autoBorder, 0.75*scale)
	drawCenteredText(img, true, smallPt, "G", autoX+autoW*0.5, autoY+autoH*0.5, autoTxt)

	// Vertical divider 2
	fillSolidRect(img, int(math.Round(cardX+206*scale)), int(math.Round(contentY+10*scale)), max(1, int(math.Round(scale))), int(math.Round(38*scale)), pal.Divider)

	// 4. Zone 3: Inverted-T Arrow Key Cluster (cardX+216..cardX+288)
	chipStyle := func(disabled bool) (fill, border, txt color.NRGBA) {
		if vm.Processing {
			return pal.CellInactive, pal.CellBorder, pal.BadgeInactive
		}
		if disabled {
			return pal.CellDisabled, pal.CellDisabled, pal.TextDisabled
		}
		return pal.CellInactive, pal.CellBorder, pal.CellTextInact
	}

	aw := 22.0 * scale
	ah := 18.0 * scale
	lrFill, lrBorder, lrGlyph := chipStyle(focusDim)
	udFill, udBorder, udGlyph := chipStyle(perImgDim)
	drawArrowKeyChip(img, cardX+241*scale, contentY+8*scale, aw, ah, arrowUp, udFill, udBorder, udGlyph, scale)
	drawArrowKeyChip(img, cardX+216*scale, contentY+29*scale, aw, ah, arrowLeft, lrFill, lrBorder, lrGlyph, scale)
	drawArrowKeyChip(img, cardX+241*scale, contentY+29*scale, aw, ah, arrowDown, udFill, udBorder, udGlyph, scale)
	drawArrowKeyChip(img, cardX+266*scale, contentY+29*scale, aw, ah, arrowRight, lrFill, lrBorder, lrGlyph, scale)

	// Vertical divider 3
	fillSolidRect(img, int(math.Round(cardX+299*scale)), int(math.Round(contentY+10*scale)), max(1, int(math.Round(scale))), int(math.Round(38*scale)), pal.Divider)

	// 5. Zone 4: Status Badges + [🌶 Space] Ask Chilli Bridge Pill + Harmonized 46x24 [ALL/#1/#2] Target Pill
	badgeY := contentY + 12.0*scale
	frameCol := pal.BadgeInactive
	if !vm.Processing {
		if perImgDim {
			frameCol = pal.TextDisabled
		} else if vm.FrameActive {
			frameCol = pal.Accent
		}
	}
	drawFrameIcon(img, cardX+312*scale, badgeY, 15*scale, 12*scale, frameCol, scale)

	heartCol := pal.BadgeInactive
	if !vm.Processing {
		if perImgDim {
			heartCol = pal.TextDisabled
		} else if vm.Favorited {
			heartCol = pal.HeartActive
		}
	}
	drawHeartIcon(img, cardX+333*scale, badgeY, 13*scale, heartCol)

	pauseCol := pal.BadgeInactive
	if !vm.Processing {
		if focusDim {
			pauseCol = pal.TextDisabled
		} else if vm.Paused {
			pauseCol = pal.Accent
		}
	}
	drawPauseIcon(img, cardX+352*scale, badgeY, 11*scale, 12*scale, pauseCol, scale)

	// Harmonized [🌶 Space] Ask Chilli Bridge Pill (Full Edition only)
	if vm.AskChilliAllowed {
		spcX := cardX + 372*scale
		spcY := contentY + 6*scale
		spcW := 96 * scale
		spcH := 24 * scale
		spcLbl := strings.TrimSpace(vm.SpaceLabel)
		if spcLbl == "" {
			spcLbl = "Space"
		}
		spcFill := pal.AccentSoftBg
		spcBorder := color.NRGBA{R: pal.Accent.R, G: pal.Accent.G, B: pal.Accent.B, A: 155}
		spcTxt := pal.Accent
		if !vm.DarkTheme {
			spcTxt = color.NRGBA{R: 154, G: 82, B: 0, A: 255}
		}
		pepperCol := pal.HeartActive
		stemCol := pal.StemGreen
		if vm.Processing {
			spcFill = pal.CellInactive
			spcBorder = pal.CellBorder
			spcTxt = pal.BadgeInactive
			pepperCol = pal.BadgeInactive
			stemCol = pal.BadgeInactive
		}
		drawRoundedRect(img, spcX, spcY, spcW, spcH, 6*scale, spcFill, spcBorder, 1.0*scale)
		drawChilliIcon(img, spcX+13*scale, spcY+spcH*0.5, 11*scale, pepperCol, stemCol)
		lblPt := math.Max(8.5, 10.0*scale)
		fitLbl := fontstack.Ellipsize(true, lblPt, spcLbl, spcW-26*scale)
		drawCenteredText(img, true, lblPt, fitLbl, spcX+22*scale+(spcW-26*scale)*0.5, spcY+spcH*0.5, spcTxt)
	}

	// Harmonized 46x24, 6px-radius Target indicator pill ("ALL" solid Warm Amber vs "#N" tinted Warm Amber)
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
	targetFill := pal.AccentSoftBg
	targetBorder := color.NRGBA{R: pal.Accent.R, G: pal.Accent.G, B: pal.Accent.B, A: 210}
	targetBorderW := 1.15 * scale
	targetChipCol := pal.Accent
	if vm.Processing {
		targetFill = pal.CellInactive
		targetBorder = pal.CellBorder
		targetBorderW = 0.85 * scale
		targetChipCol = pal.BadgeInactive
	} else if vm.TargetID == -1 {
		targetFill = pal.Accent
		targetBorder = pal.Accent
		targetChipCol = pal.AccentText
	}
	drawRoundedRect(img, cardX+476*scale, contentY+6*scale, 46*scale, 24*scale, 6*scale, targetFill, targetBorder, targetBorderW)
	drawCenteredText(img, true, math.Max(9.0, 11.5*scale), targetChip, cardX+499*scale, contentY+18*scale, targetChipCol)

	// Bottom row: core action keycaps ("TAB" / "F" / "P" / "R" / "I" / "H") flush-aligned 310..522
	chipY := contentY + 33.5*scale
	chipH := 16.0 * scale
	tabFill, tabBorder, tabTxt := chipStyle(false)
	perFill, perBorder, perTxt := chipStyle(perImgDim)
	glbFill, glbBorder, glbTxt := chipStyle(focusDim)
	hFill, hBorder, hTxt := chipStyle(false)
	if !vm.Processing && vm.FocusModeActive {
		hFill = pal.Accent
		hBorder = pal.Accent
		hTxt = pal.AccentText
	}
	drawKeyChipStyled(img, badgePt, cardX+310*scale, chipY, 38*scale, chipH, "TAB", tabFill, tabBorder, tabTxt, scale)
	drawKeyChipStyled(img, badgePt, cardX+355*scale, chipY, 26*scale, chipH, "F", perFill, perBorder, perTxt, scale)
	drawKeyChipStyled(img, badgePt, cardX+388*scale, chipY, 26*scale, chipH, "P", glbFill, glbBorder, glbTxt, scale)
	drawKeyChipStyled(img, badgePt, cardX+421*scale, chipY, 26*scale, chipH, "R", glbFill, glbBorder, glbTxt, scale)
	drawKeyChipStyled(img, badgePt, cardX+454*scale, chipY, 26*scale, chipH, "I", perFill, perBorder, perTxt, scale)
	drawKeyChipStyled(img, badgePt, cardX+487*scale, chipY, 35*scale, chipH, "H", hFill, hBorder, hTxt, scale)

	// Optional 1-line ALL-displays crop/frame hint in Labeled Mode
	if vm.ShowZoneLabels && vm.PerImageControlsDisabled && !vm.FocusModeActive && !vm.Processing {
		hint := strings.TrimSpace(vm.AllDisplaysHint)
		if hint == "" {
			hint = "Press Tab or 1–2 for crop & frame"
		}
		hintPt := math.Max(8.5, 9.5*scale)
		fitHint := fontstack.Ellipsize(false, hintPt, hint, cardW-32*scale)
		drawCenteredText(img, false, hintPt, fitHint, cardX+cardW*0.5, contentY+59*scale, pal.TextMuted)
	}

	// Blocking Processing Overlay (dims controls behind a translucent scrim + centered status message)
	if vm.Processing {
		inset := 1.4 * scale
		scrimCol := color.NRGBA{R: 22, G: 22, B: 27, A: 208}
		statusTxtCol := color.NRGBA{R: 244, G: 244, B: 249, A: 255}
		if !vm.DarkTheme {
			scrimCol = color.NRGBA{R: 244, G: 244, B: 248, A: 216}
			statusTxtCol = color.NRGBA{R: 24, G: 24, B: 30, A: 255}
		}
		drawRoundedRect(img, cardX+inset, cardY+inset, cardW-2*inset, cardH-2*inset, (CardCornerRadius-1.2)*scale, scrimCol, color.NRGBA{}, 0)
		drawFittedStatusText(img, scale, vm.StatusText, cardX+cardW*0.5, cardY+cardH*0.47, cardW-32*scale, statusTxtCol)
	}

	// Bottom 2px countdown hairline inside the glass card
	barH := max(2, int(math.Round(2*scale)))
	barPadX := int(math.Round(cardX + 16*scale))
	barMaxW := int(math.Round(cardW - 32*scale))
	barY := int(math.Round(cardY+cardH)) - barH - max(2, int(math.Round(3*scale)))
	if barMaxW > 0 {
		fillSolidRect(img, barPadX, barY, barMaxW, barH, pal.BarTrack)
		frac := vm.IdleFraction
		if vm.Processing {
			frac = 1.0
		}
		frac = clamp01(frac)
		fillW := int(math.Round(float64(barMaxW) * frac))
		if fillW > 0 {
			fillSolidRect(img, barPadX, barY, fillW, barH, pal.Accent)
		}
	}

	return nrgbaToPremulRGBA(img)
}

func drawGlassPillWithShadow(
	img *image.NRGBA,
	x, y, w, h, r, scale float64,
	pal Palette,
	dark, bump bool,
) {
	b := img.Bounds()
	halfW := w * 0.5
	halfH := h * 0.5
	cx := x + halfW
	cy := y + halfH

	shOffY := 5.5 * scale
	shBlur := 14.5 * scale
	shMaxA := 92.0
	if !dark {
		shMaxA = 56.0
	}
	borderCol := pal.Border
	borderW := max(1.0, 1.05*scale)
	if bump {
		borderCol = pal.BumpBorder
		borderW = max(1.3, 1.45*scale)
	}

	for py := b.Min.Y; py < b.Max.Y; py++ {
		fy := float64(py) + 0.5
		rowOff := py * img.Stride
		for px := b.Min.X; px < b.Max.X; px++ {
			fx := float64(px) + 0.5
			dCard := roundedBoxSDF(fx-cx, fy-cy, halfW, halfH, r)

			if dCard > 0.65 {
				dSh := roundedBoxSDF(fx-cx, fy-(cy+shOffY), halfW, halfH, r+1.8*scale)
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
			col := pal.Surface

			if dCard <= -0.15 && dCard > -borderW-0.8 {
				bt := clamp01(1.0 - math.Abs(dCard+0.35+borderW*0.5)/(borderW*0.5+0.45))
				col = blendColor(col, borderCol, bt)
				if !bump && fy < y+r*0.55 && dCard < -borderW*0.5 {
					ht := clamp01(1.0 - (fy-y)/(2.0*scale))
					col = blendColor(col, pal.TopHighlight, ht*0.65)
				}
			}

			outA := uint8(math.Round(float64(col.A) * cov))
			if cov < 1.0 {
				dSh := roundedBoxSDF(fx-cx, fy-(cy+shOffY), halfW, halfH, r+1.8*scale)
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

func drawChilliIcon(img *image.NRGBA, cx, cy, size float64, bodyCol, stemCol color.NRGBA) {
	// Crisp analytical SDF curved tapered Chilli pepper + green stem cap
	pad := size + 3
	x0 := max(0, int(math.Floor(cx-pad)))
	y0 := max(0, int(math.Floor(cy-pad)))
	x1 := min(img.Bounds().Dx()-1, int(math.Ceil(cx+pad)))
	y1 := min(img.Bounds().Dy()-1, int(math.Ceil(cy+pad)))

	topX, topY := cx+size*0.14, cy-size*0.34
	botX, botY := cx-size*0.24, cy+size*0.44
	stemEndX, stemEndY := cx+size*0.28, cy-size*0.52

	for py := y0; py <= y1; py++ {
		fy := float64(py) + 0.5
		for px := x0; px <= x1; px++ {
			fx := float64(px) + 0.5

			// Stem segment
			dStem := distPointToSegment(fx, fy, topX, topY-size*0.04, stemEndX, stemEndY) - size*0.085
			if dStem < 0.6 {
				c := stemCol
				c.A = uint8(math.Round(float64(c.A) * clamp01(0.5-dStem)))
				blendPixelOver(img, px, py, c)
			}

			// Tapered pepper body along segment top -> bot (wider at shoulder, pointed at tip)
			dx := botX - topX
			dy := botY - topY
			lenSq := dx*dx + dy*dy
			t := clamp01(((fx-topX)*dx + (fy-topY)*dy) / lenSq)
			// Slight curve bow to the right
			bowX := topX + t*dx + math.Sin(t*math.Pi)*size*0.12
			bowY := topY + t*dy
			rad := size * (0.25*(1.0-t) + 0.06*t)
			dBody := math.Hypot(fx-bowX, fy-bowY) - rad
			if dBody < 0.6 {
				c := bodyCol
				c.A = uint8(math.Round(float64(c.A) * clamp01(0.5-dBody)))
				blendPixelOver(img, px, py, c)
			}
		}
	}
}

func drawKeyChipStyled(img *image.NRGBA, ptSize, x, y, w, h float64, label string, fill, border, txtCol color.NRGBA, scale float64) {
	drawRoundedRect(img, x, y, w, h, 3.5*scale, fill, border, 0.75*scale)
	drawCenteredText(img, true, ptSize, label, x+w*0.5, y+h*0.5, txtCol)
}

func drawArrowKeyChip(img *image.NRGBA, x, y, w, h float64, dir arrowDir, fill, border, glyphCol color.NRGBA, scale float64) {
	drawRoundedRect(img, x, y, w, h, 3.5*scale, fill, border, 0.75*scale)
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
	default:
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
			blendPixelOver(img, px, py, col)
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

func drawFrameIcon(img *image.NRGBA, x, y, w, h float64, c color.NRGBA, scale float64) {
	t := math.Max(1.5, 1.8*scale)
	drawRoundedRect(img, x, y, w, h, 2*scale, color.NRGBA{}, c, t)
	pad := 3.5 * scale
	if w > 2*pad && h > 2*pad {
		drawRoundedRect(img, x+pad, y+pad, w-2*pad, h-2*pad, 1*scale, c, color.NRGBA{}, 0)
	}
}

func drawPauseIcon(img *image.NRGBA, x, y, w, h float64, c color.NRGBA, scale float64) {
	barW := math.Max(2, w*0.32)
	drawRoundedRect(img, x, y, barW, h, 1.2*scale, c, color.NRGBA{}, 0)
	drawRoundedRect(img, x+w-barW, y, barW, h, 1.2*scale, c, color.NRGBA{}, 0)
}

func drawHeartIcon(img *image.NRGBA, x, y, size float64, c color.NRGBA) {
	x0 := max(0, int(math.Floor(x)))
	y0 := max(0, int(math.Floor(y)))
	x1 := min(img.Bounds().Dx()-1, int(math.Ceil(x+size)))
	y1 := min(img.Bounds().Dy()-1, int(math.Ceil(y+size)))
	for py := y0; py <= y1; py++ {
		for px := x0; px <= x1; px++ {
			nx := ((float64(px)+0.5-x)/size*2.0 - 1.0) * 1.25
			ny := -(((float64(py)+0.5-y)/size*2.0 - 1.0) * 1.25) + 0.1
			v := nx*nx + ny*ny - 1.0
			if v*v*v-nx*nx*ny*ny*ny <= 0 {
				blendPixelOver(img, px, py, c)
			}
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

func drawRoundedRect(img *image.NRGBA, x, y, w, h, r float64, fill, border color.NRGBA, borderW float64) {
	if w <= 0 || h <= 0 {
		return
	}
	if r > w*0.5 {
		r = w * 0.5
	}
	if r > h*0.5 {
		r = h * 0.5
	}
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
			if col.A == 0 {
				continue
			}
			fg := color.NRGBA{R: col.R, G: col.G, B: col.B, A: uint8(math.Round(float64(col.A) * cov))}
			blendPixelOver(img, px, py, fg)
		}
	}
}

func fillSolidRect(img *image.NRGBA, rx, ry, rw, rh int, c color.NRGBA) {
	b := img.Bounds()
	x0 := max(b.Min.X, rx)
	y0 := max(b.Min.Y, ry)
	x1 := min(b.Max.X, rx+rw)
	y1 := min(b.Max.Y, ry+rh)
	for py := y0; py < y1; py++ {
		for px := x0; px < x1; px++ {
			blendPixelOver(img, px, py, c)
		}
	}
}

func drawFittedStatusText(img *image.NRGBA, scale float64, rawText string, cx, cy, maxWidth float64, c color.NRGBA) {
	text := strings.TrimSpace(rawText)
	if text == "" || !fontstack.SupportsAllRunes(true, 10.5*scale, text) {
		text = DefaultProcessingFallback
	}
	chosenPt := 7.5 * scale
	for _, basePt := range []float64{10.5, 9.5, 8.5, 7.5} {
		candPt := basePt * scale
		if fontstack.MeasureWidth(true, candPt, text) <= maxWidth || maxWidth <= 0 {
			chosenPt = candPt
			break
		}
	}
	drawCenteredText(img, true, chosenPt, text, cx, cy, c)
}

func drawLeftText(img *image.NRGBA, bold bool, ptSize float64, text string, x, baselineY float64, c color.NRGBA) {
	if text == "" || ptSize <= 0 {
		return
	}
	fontstack.WithFace(bold, ptSize, func(face font.Face) {
		d := &font.Drawer{
			Dst:  img,
			Src:  image.NewUniform(c),
			Face: face,
			Dot:  fixed.P(int(math.Round(x)), int(math.Round(baselineY))),
		}
		d.DrawString(text)
	})
}

func drawCenteredText(img *image.NRGBA, bold bool, ptSize float64, text string, cx, cy float64, c color.NRGBA) {
	if text == "" || ptSize <= 0 {
		return
	}
	fontstack.WithFace(bold, ptSize, func(face font.Face) {
		adv := font.MeasureString(face, text)
		m := face.Metrics()
		asc := float64(m.Ascent) / 64.0
		desc := float64(m.Descent) / 64.0
		dotX := cx - (float64(adv)/64.0)*0.5
		dotY := cy + (asc-desc)*0.45

		d := &font.Drawer{
			Dst:  img,
			Src:  image.NewUniform(c),
			Face: face,
			Dot:  fixed.P(int(math.Round(dotX)), int(math.Round(dotY))),
		}
		d.DrawString(text)
	})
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

func nrgbaToPremulRGBA(src *image.NRGBA) *image.RGBA {
	w := src.Bounds().Dx()
	h := src.Bounds().Dy()
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		si := y * src.Stride
		di := y * dst.Stride
		for x := 0; x < w; x++ {
			r := uint32(src.Pix[si+0])
			g := uint32(src.Pix[si+1])
			b := uint32(src.Pix[si+2])
			a := uint32(src.Pix[si+3])
			dst.Pix[di+0] = uint8((r*a + 127) / 255) //nolint:gosec // G115: [0,255]
			dst.Pix[di+1] = uint8((g*a + 127) / 255) //nolint:gosec // G115: [0,255]
			dst.Pix[di+2] = uint8((b*a + 127) / 255) //nolint:gosec // G115: [0,255]
			dst.Pix[di+3] = src.Pix[si+3]
			si += 4
			di += 4
		}
	}
	return dst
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

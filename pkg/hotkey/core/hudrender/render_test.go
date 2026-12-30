package hudrender

import (
	"image"
	"image/color"
	"sync"
	"testing"

	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/core/keymap"
	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/core/minimap"
	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/native"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func sampleHUDViewModel(dark bool, anchor int, idleFrac float64) native.HUDViewModel {
	monitors := []native.MonitorSnapshot{
		{ID: 0, Primary: true, Bounds: image.Rect(0, 0, 1728, 1117)},
		{ID: 1, Primary: false, Bounds: image.Rect(1728, 0, 5168, 1440)},
	}
	return native.HUDViewModel{
		Visible:        true,
		DarkTheme:      dark,
		SpawnMonitorID: 0,
		TargetID:       1,
		Monitors:       monitors,
		MiniMapRects: minimap.Normalize([]minimap.DisplayBounds{
			{ID: 0, Rect: monitors[0].Bounds},
			{ID: 1, Rect: monitors[1].Bounds},
		}, MiniMapWidth, MiniMapHeight, 3),
		GridLabels:   keymap.DefaultGridLabels(),
		ActiveAnchor: anchor,
		FrameActive:  true,
		Paused:       true,
		Favorited:    true,
		IdleFraction: idleFrac,
	}
}

func TestPaletteColorsMatchSpiceTheme(t *testing.T) {
	dark := PaletteForTheme(true)
	light := PaletteForTheme(false)

	assert.Equal(t, color.NRGBA{R: 0xFF, G: 0x98, B: 0x00, A: 255}, dark.Accent)
	assert.Equal(t, color.NRGBA{R: 0xFF, G: 0x98, B: 0x00, A: 255}, light.Accent)
	assert.Equal(t, color.NRGBA{R: 0xDC, G: 0x3C, B: 0x28, A: 255}, dark.HeartActive)
	assert.Equal(t, color.NRGBA{R: 0xDC, G: 0x3C, B: 0x28, A: 255}, light.HeartActive)

	assert.Less(t, dark.Surface.R, uint8(60))
	assert.Greater(t, light.Surface.R, uint8(220))
}

func TestRenderPill_ScalesShadowRoundedCornersAndProgressiveLabeledMode(t *testing.T) {
	for _, scale := range []float64{1.0, 1.5, 2.0} {
		vm := sampleHUDViewModel(true, keymap.AnchorTopLeft, 1.0)
		img := RenderPill(vm, scale)
		require.NotNil(t, img)
		assert.Equal(t, int(float64(PillLogicalWidth)*scale+0.5), img.Bounds().Dx())
		assert.Equal(t, int(float64(PillLogicalHeight)*scale+0.5), img.Bounds().Dy())

		// Outer shadow corner (0,0) must be 100% transparent
		assert.Equal(t, uint8(0), img.RGBAAt(0, 0).A)
		// Soft drop shadow beneath card center must have translucent shadow alpha (> 0 and < 120)
		shY := int(float64(ShadowPadTop+CompactCardHeight)*scale) + int(4*scale)
		shPix := img.RGBAAt(img.Bounds().Dx()/2, shY)
		assert.Greater(t, shPix.A, uint8(5))
		assert.Less(t, shPix.A, uint8(120))
		// Center pixel inside card must be opaque/translucent glass surface
		mid := img.RGBAAt(img.Bounds().Dx()/2, int(float64(ShadowPadTop+CompactCardHeight/2)*scale))
		assert.Greater(t, mid.A, uint8(200))
	}

	// Non-positive scale defaults cleanly to 1.0
	imgDefault := RenderPill(sampleHUDViewModel(false, keymap.AnchorAuto, 0.5), 0)
	assert.Equal(t, PillLogicalWidth, imgDefault.Bounds().Dx())
	assert.Equal(t, PillLogicalHeight, imgDefault.Bounds().Dy())

	// Progressive Labeled Mode (Direction 2) expands height for Zone Headers and ALL-mode hint
	labeledSingle := sampleHUDViewModel(true, keymap.AnchorAuto, 0.8)
	labeledSingle.ShowZoneLabels = true
	w1, h1 := LogicalSize(labeledSingle)
	assert.Equal(t, PillLogicalWidth, w1)
	assert.Equal(t, PillLogicalHeight+ZoneHeaderRowHeight, h1)
	imgLabeled1 := RenderPill(labeledSingle, 1.0)
	assert.Equal(t, h1, imgLabeled1.Bounds().Dy())

	labeledAll := labeledSingle
	labeledAll.TargetID = -1
	labeledAll.PerImageControlsDisabled = true
	_, h2 := LogicalSize(labeledAll)
	assert.Equal(t, PillLogicalHeight+ZoneHeaderRowHeight+AllHintRowHeight, h2)
	imgLabeledAll := RenderPill(labeledAll, 1.0)
	assert.Equal(t, h2, imgLabeledAll.Bounds().Dy())
}

func TestRenderPill_AnchorHighlightAndCountdownBarAndNonLatinSafety(t *testing.T) {
	vmTL := sampleHUDViewModel(true, keymap.AnchorTopLeft, 1.0)
	vmBR := sampleHUDViewModel(true, keymap.AnchorBottomRight, 0.0)
	vmAll := sampleHUDViewModel(true, keymap.AnchorAuto, 0.5)
	vmAll.TargetID = -1
	vmAll.OutOfRangeBump = true
	vmAll.GridLabels = [9]string{"あ", "い", "う", "え", "お", "か", "き", "く", "け"}

	imgTL := RenderPill(vmTL, 1.0)
	imgBR := RenderPill(vmBR, 1.0)
	imgAll := RenderPill(vmAll, 1.0)

	assert.NotEqual(t, imgTL.Pix, imgBR.Pix)
	assert.NotEqual(t, imgTL.Pix, imgAll.Pix)

	// Countdown bar inside card bottom (ShadowPadTop + CompactCardHeight - 4)
	barY := ShadowPadTop + CompactCardHeight - 4
	rightBarX := ShadowPadX + CardLogicalWidth - 24
	pixFull := imgTL.RGBAAt(rightBarX, barY)
	pixZero := imgBR.RGBAAt(rightBarX, barY)
	assert.Greater(t, pixFull.R, uint8(200), "full countdown bar should show Warm Amber on right")
	assert.Less(t, pixZero.R, uint8(100), "zero countdown bar should not show Warm Amber on right")
}

func TestRenderPill_ConcurrentCachedFontFaces_ThreadSafe(t *testing.T) {
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			scale := 1.0
			if id%2 == 1 {
				scale = 2.0
			}
			vm := sampleHUDViewModel(id%3 == 0, keymap.AnchorMiddleCenter, 0.75)
			for i := 0; i < 12; i++ {
				img := RenderPill(vm, scale)
				assert.NotNil(t, img)
			}
		}(g)
	}
	wg.Wait()
}

func TestRenderPill_ProcessingOverlayDimsControlsFitsLongTextAndUnsupportedFallback(t *testing.T) {
	normalVM := sampleHUDViewModel(true, keymap.AnchorTopLeft, 0.2)
	imgNormal := RenderPill(normalVM, 1.0)

	busyVM := normalVM
	busyVM.Processing = true
	busyVM.StatusText = "Traitement en cours, veuillez patienter..."
	imgBusy := RenderPill(busyVM, 1.0)
	assert.NotEqual(t, imgNormal.Pix, imgBusy.Pix)

	barY := ShadowPadTop + CompactCardHeight - 4
	rightBarX := ShadowPadX + CardLogicalWidth - 24
	assert.Less(t, imgNormal.RGBAAt(rightBarX, barY).R, uint8(100))
	assert.Greater(t, imgBusy.RGBAAt(rightBarX, barY).R, uint8(200))

	// Private-use rune missing from all fonts falls back cleanly to DefaultProcessingFallback
	lightUnsupported := sampleHUDViewModel(false, keymap.AnchorAuto, 0.5)
	lightUnsupported.Processing = true
	lightUnsupported.StatusText = "\U0010FFFD"
	imgUnsupported := RenderPill(lightUnsupported, 1.25)

	lightEmpty := lightUnsupported
	lightEmpty.StatusText = ""
	imgEmpty := RenderPill(lightEmpty, 1.25)
	assert.Equal(t, imgUnsupported.Pix, imgEmpty.Pix)

	// Very long localized text steps down through 10.5 -> 9.5 -> 8.5 -> 7.5pt cleanly
	veryLong := busyVM
	veryLong.StatusText = "Elaborazione di un capolavoro museale ad altissima risoluzione in corso, attendere prego..."
	imgVeryLong := RenderPill(veryLong, 1.0)
	assert.NotNil(t, imgVeryLong)
}

func TestRenderPill_AllDisplaysVisualHaloAndDisabledPerImageControls(t *testing.T) {
	cx := ShadowPadX
	cy := ShadowPadTop
	for _, dark := range []bool{true, false} {
		vmSingle := sampleHUDViewModel(dark, keymap.AnchorTopLeft, 1.0)
		vmSingle.TargetID = 0
		vmSingle.PerImageControlsDisabled = false

		vmAll := sampleHUDViewModel(dark, -1, 1.0)
		vmAll.TargetID = -1
		vmAll.PerImageControlsDisabled = true
		vmAll.FrameActive = true
		vmAll.Favorited = true

		imgSingle := RenderPill(vmSingle, 1.0)
		imgAll := RenderPill(vmAll, 1.0)
		assert.NotEqual(t, imgSingle.Pix, imgAll.Pix)

		// 1. ALL mode draws Warm Amber group halo around Mini-Map at top edge (cx+54, cy+5)
		haloSingle := imgSingle.RGBAAt(cx+54, cy+5)
		haloAll := imgAll.RGBAAt(cx+54, cy+5)
		assert.Greater(t, haloAll.R, uint8(180), "ALL mode must draw Warm Amber group halo around Mini-Map")
		assert.NotEqual(t, haloSingle, haloAll)

		// 2. Top-right 46x24 ALL badge is solid Warm Amber fill at interior corner (cx+482, cy+12), whereas #1 is tinted
		pillAll := imgAll.RGBAAt(cx+482, cy+12)
		pillSingle := imgSingle.RGBAAt(cx+482, cy+12)
		assert.Greater(t, pillAll.R, uint8(220), "ALL target pill interior must be solid Warm Amber")
		assert.NotEqual(t, pillAll, pillSingle)

		// 3. Top-left crop cell (cx+123, cy+10) is dimmed in ALL mode, Warm Amber when targeted #1
		cellAll := imgAll.RGBAAt(cx+123, cy+10)
		cellSingle := imgSingle.RGBAAt(cx+123, cy+10)
		assert.Greater(t, cellSingle.R, uint8(220), "targeted #1 active crop cell must be Warm Amber")
		assert.NotEqual(t, cellSingle, cellAll)

		// 4. Inverted-T Arrow Cluster: Left (cx+220, cy+34) & Right (cx+270, cy+34) stay active in ALL mode,
		// while Up (cx+245, cy+13), Down (cx+245, cy+34), and Info chip I (cx+458, cy+38) dim!
		assert.Equal(t, imgSingle.RGBAAt(cx+220, cy+34), imgAll.RGBAAt(cx+220, cy+34), "Left arrow must stay active on ALL")
		assert.Equal(t, imgSingle.RGBAAt(cx+270, cy+34), imgAll.RGBAAt(cx+270, cy+34), "Right arrow must stay active on ALL")
		assert.NotEqual(t, imgSingle.RGBAAt(cx+245, cy+13), imgAll.RGBAAt(cx+245, cy+13), "Up arrow must dim on ALL")
		assert.NotEqual(t, imgSingle.RGBAAt(cx+245, cy+34), imgAll.RGBAAt(cx+245, cy+34), "Down arrow must dim on ALL")
		assert.NotEqual(t, imgSingle.RGBAAt(cx+458, cy+38), imgAll.RGBAAt(cx+458, cy+38), "Info (I) chip must dim on ALL")

		// 5. FocusModeActive lights the H chip (cx+492, cy+38) in solid Warm Amber and dims wallpaper arrows
		vmFocus := vmSingle
		vmFocus.FocusModeActive = true
		imgFocus := RenderPill(vmFocus, 1.0)
		assert.Greater(t, imgFocus.RGBAAt(cx+492, cy+38).R, uint8(220), "H chip must light Warm Amber while Focus Mode is active")
		assert.NotEqual(t, imgSingle.RGBAAt(cx+492, cy+38), imgFocus.RGBAAt(cx+492, cy+38))
		assert.NotEqual(t, imgSingle.RGBAAt(cx+220, cy+34), imgFocus.RGBAAt(cx+220, cy+34))
	}

	// Edge cases on helper primitives
	nrgba := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	drawRoundedRect(nrgba, 0, 0, -2, 5, 4, color.NRGBA{A: 255}, color.NRGBA{}, 0)
	drawRoundedRect(nrgba, 0, 0, 6, 6, 20, color.NRGBA{R: 10, A: 120}, color.NRGBA{R: 200, A: 120}, 1)
	drawLeftText(nrgba, true, 0, "skip", 0, 0, color.NRGBA{A: 255})
	drawCenteredText(nrgba, true, 0, "skip", 0, 0, color.NRGBA{A: 255})
	assert.Equal(t, color.NRGBA{}, alphaOver(color.NRGBA{}, color.NRGBA{}))
	assert.Equal(t, float64(0), clamp01(-0.5))
	assert.Equal(t, float64(1), clamp01(1.5))
	assert.InDelta(t, 5.0, distPointToSegment(3, 4, 0, 0, 0, 0), 1e-6)
}

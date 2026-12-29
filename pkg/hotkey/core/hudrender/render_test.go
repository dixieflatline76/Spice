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

	// Both themes use Spice Warm Amber (#FF9800) accent and Chili Red (#DC3C28) heart
	assert.Equal(t, color.NRGBA{R: 0xFF, G: 0x98, B: 0x00, A: 255}, dark.Accent)
	assert.Equal(t, color.NRGBA{R: 0xFF, G: 0x98, B: 0x00, A: 255}, light.Accent)
	assert.Equal(t, color.NRGBA{R: 0xDC, G: 0x3C, B: 0x28, A: 255}, dark.HeartActive)
	assert.Equal(t, color.NRGBA{R: 0xDC, G: 0x3C, B: 0x28, A: 255}, light.HeartActive)

	// Dark vs Light surfaces differ cleanly
	assert.Less(t, dark.Surface.R, uint8(60))
	assert.Greater(t, light.Surface.R, uint8(220))
}

func TestRenderPill_ScalesAndRoundedCornersAndThemes(t *testing.T) {
	for _, scale := range []float64{1.0, 1.5, 2.0} {
		vm := sampleHUDViewModel(true, keymap.AnchorTopLeft, 1.0)
		img := RenderPill(vm, scale)
		require.NotNil(t, img)
		assert.Equal(t, int(float64(PillLogicalWidth)*scale+0.5), img.Bounds().Dx())
		assert.Equal(t, int(float64(PillLogicalHeight)*scale+0.5), img.Bounds().Dy())

		// Outer corner (0,0) must be fully transparent (rounded corner clipping)
		assert.Equal(t, uint8(0), img.RGBAAt(0, 0).A)
		// Center pixel must be opaque/translucent surface
		mid := img.RGBAAt(img.Bounds().Dx()/2, img.Bounds().Dy()/2)
		assert.Greater(t, mid.A, uint8(200))
	}

	// Non-positive scale defaults cleanly to 1.0
	imgDefault := RenderPill(sampleHUDViewModel(false, keymap.AnchorAuto, 0.5), 0)
	assert.Equal(t, PillLogicalWidth, imgDefault.Bounds().Dx())
	assert.Equal(t, PillLogicalHeight, imgDefault.Bounds().Dy())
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

	// TL vs BR renders different highlighted cells
	assert.NotEqual(t, imgTL.Pix, imgBR.Pix)
	// All-displays + Auto + OutOfRangeBump + CJK labels renders cleanly without panicking
	assert.NotEqual(t, imgTL.Pix, imgAll.Pix)

	// Countdown bar at IdleFraction=1.0 has Spice Warm Amber near the right end, whereas IdleFraction=0.0 does not
	barY := PillLogicalHeight - 3
	rightBarX := PillLogicalWidth - 24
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
			for i := 0; i < 15; i++ {
				img := RenderPill(vm, scale)
				require.NotNil(t, img)
			}
		}(g)
	}
	wg.Wait()
}

func TestRenderPill_ProcessingOverlayDimsControlsFitsLongTextAndFallbacksCJK(t *testing.T) {
	normalVM := sampleHUDViewModel(true, keymap.AnchorTopLeft, 0.2)
	imgNormal := RenderPill(normalVM, 1.0)

	busyVM := normalVM
	busyVM.Processing = true
	busyVM.StatusText = "Traitement en cours, veuillez patienter..."
	imgBusy := RenderPill(busyVM, 1.0)
	assert.NotEqual(t, imgNormal.Pix, imgBusy.Pix)

	// While Processing is true, bottom bar renders full 100% Warm Amber even if IdleFraction was 0.2
	barY := PillLogicalHeight - 3
	rightBarX := PillLogicalWidth - 24
	assert.Less(t, imgNormal.RGBAAt(rightBarX, barY).R, uint8(100))
	assert.Greater(t, imgBusy.RGBAAt(rightBarX, barY).R, uint8(200))

	// Light theme + CJK StatusText falls back cleanly to DefaultProcessingFallback without tofu boxes
	lightCJK := sampleHUDViewModel(false, keymap.AnchorAuto, 0.5)
	lightCJK.Processing = true
	lightCJK.StatusText = "正在處理，請稍候..."
	imgLightCJK := RenderPill(lightCJK, 1.5)

	lightEmpty := lightCJK
	lightEmpty.StatusText = ""
	imgLightEmpty := RenderPill(lightEmpty, 1.5)
	assert.Equal(t, imgLightCJK.Pix, imgLightEmpty.Pix, "CJK text missing from gobold.TTF must fall back to DefaultProcessingFallback")

	// Very long Latin translation steps down through 10.5 -> 9.5 -> 8.5 -> 7.5pt cleanly
	veryLong := busyVM
	veryLong.StatusText = "Elaborazione di un capolavoro ad altissima risoluzione, attendere..."
	imgVeryLong := RenderPill(veryLong, 1.0)
	assert.NotNil(t, imgVeryLong)
}

func TestRenderPill_AllDisplaysVisualHaloAndDisabledPerImageControls(t *testing.T) {
	// Compare targeted #1 vs ALL (with PerImageControlsDisabled=true) in both Dark & Light themes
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

		// 1. ALL mode draws Warm Amber group halo around Mini-Map at top edge (x=54, y=6)
		haloSingle := imgSingle.RGBAAt(54, 6)
		haloAll := imgAll.RGBAAt(54, 6)
		assert.Greater(t, haloAll.R, uint8(200), "ALL mode must draw Warm Amber group halo around Mini-Map")
		assert.NotEqual(t, haloSingle, haloAll)

		// 2. Top-right ALL badge is solid Warm Amber fill at interior corner (412, 12), whereas #1 is outlined dark/light cell
		pillAll := imgAll.RGBAAt(412, 12)
		pillSingle := imgSingle.RGBAAt(412, 12)
		assert.Greater(t, pillAll.R, uint8(220), "ALL target pill interior must be solid Warm Amber")
		assert.NotEqual(t, pillAll, pillSingle)

		// 3. Top-left crop cell (116, 9) is dimmed in ALL mode (no Warm Amber highlight even if AnchorTopLeft)
		cellAll := imgAll.RGBAAt(116, 9)
		cellSingle := imgSingle.RGBAAt(116, 9)
		assert.Greater(t, cellSingle.R, uint8(220), "targeted #1 active crop cell must be Warm Amber")
		assert.NotEqual(t, cellSingle, cellAll)
		if dark {
			assert.Less(t, cellAll.R, uint8(60), "disabled crop cell on Dark ALL must be dimly muted")
		}

		// 4. Inverted-T Arrow Cluster: Left (205, 33) & Right (255, 33) stay active in ALL mode,
		// while Up (230, 12), Down (230, 33), and Info chip I (404, 34) dim when PerImageControlsDisabled!
		assert.Equal(t, imgSingle.RGBAAt(205, 33), imgAll.RGBAAt(205, 33), "Left arrow must stay active on ALL")
		assert.Equal(t, imgSingle.RGBAAt(255, 33), imgAll.RGBAAt(255, 33), "Right arrow must stay active on ALL")
		assert.NotEqual(t, imgSingle.RGBAAt(230, 12), imgAll.RGBAAt(230, 12), "Up (Favorite) arrow must dim on ALL")
		assert.NotEqual(t, imgSingle.RGBAAt(230, 33), imgAll.RGBAAt(230, 33), "Down (Block) arrow must dim on ALL")
		assert.NotEqual(t, imgSingle.RGBAAt(404, 34), imgAll.RGBAAt(404, 34), "Info (I) chip must dim on ALL")

		// 5. FocusModeActive lights the H chip (429, 34) in solid Warm Amber and dims wallpaper arrows
		vmFocus := vmSingle
		vmFocus.FocusModeActive = true
		imgFocus := RenderPill(vmFocus, 1.0)
		assert.Greater(t, imgFocus.RGBAAt(429, 34).R, uint8(220), "H chip must light Warm Amber while Focus Mode is active")
		assert.NotEqual(t, imgSingle.RGBAAt(429, 34), imgFocus.RGBAAt(429, 34))
		assert.NotEqual(t, imgSingle.RGBAAt(205, 33), imgFocus.RGBAAt(205, 33), "Left arrow must dim while Focus Mode is active")
	}
	assert.InDelta(t, 5.0, distPointToSegment(3, 4, 0, 0, 0, 0), 1e-6)
}

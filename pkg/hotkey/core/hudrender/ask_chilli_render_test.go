package hudrender

import (
	"testing"

	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/native"
	"github.com/stretchr/testify/assert"
)

func TestRenderPill_AskChilliBadgeFullVsLite(t *testing.T) {
	base := native.HUDViewModel{
		Visible:      true,
		DarkTheme:    true,
		TargetID:     -1,
		IdleFraction: 1.0,
	}
	imgLite := RenderPill(base, 1.0)

	full := base
	full.AskChilliAllowed = true
	imgFull := RenderPill(full, 1.0)

	// Verify the harmonized [🌶 Space] bridge pill region (cardX+372..468, cardY+6..30) renders visibly.
	cx := ShadowPadX
	cy := ShadowPadTop
	diffs := 0
	for y := cy + 6; y <= cy+30; y++ {
		for x := cx + 372; x <= cx+468; x++ {
			if imgLite.RGBAAt(x, y) != imgFull.RGBAAt(x, y) {
				diffs++
			}
		}
	}
	assert.Greater(t, diffs, 120, "[🌶 Space] Ask Chilli bridge pill must render visibly when AskChilliAllowed is true")

	// Light theme & Processing overlay dim [🌶 Space] badge cleanly without panic.
	fullLight := full
	fullLight.DarkTheme = false
	fullLight.SpaceLabel = "Leertaste"
	assert.NotNil(t, RenderPill(fullLight, 1.0))

	full.Processing = true
	full.StatusText = "Processing..."
	assert.NotNil(t, RenderPill(full, 1.0))
}

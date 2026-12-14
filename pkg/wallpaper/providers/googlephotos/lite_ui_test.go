package googlephotos

import (
	"net/http"
	"testing"

	"github.com/dixieflatline76/Spice/v3/pkg/ui/schema"
	"github.com/dixieflatline76/Spice/v3/pkg/wallpaper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGooglePhotosPanels_LiteShowsLockedUpgradeCardAndHidesPicker(t *testing.T) {
	cfg := &wallpaper.Config{}
	cfg.SetEditionPolicy(wallpaper.EditionPolicy{Lite: true})

	p := NewProvider(cfg, &http.Client{})

	settings := p.CreateSettingsPanel(nil)
	require.NotNil(t, settings)
	require.Len(t, settings.Sections, 1)

	var hasUpgradeBtn bool
	for _, item := range settings.Sections[0].Items {
		if btn, ok := item.(schema.ButtonItem); ok && btn.Name == "googlephotos_lite_upgrade" {
			hasUpgradeBtn = true
			require.NotNil(t, btn.OnPressed)
			btn.OnPressed()
		}
	}
	assert.True(t, hasUpgradeBtn, "Google Photos Lite settings panel must show Full Edition CTA")
	assert.Nil(t, p.CreateQueryPanel(nil, ""), "Google Photos query/OAuth picker panel must be hidden in Lite")

	// Full restores OAuth query panel
	cfg.SetEditionPolicy(wallpaper.EditionPolicy{Lite: false})
	fullQuery := p.CreateQueryPanel(nil, "")
	require.NotNil(t, fullQuery)
	assert.NotEmpty(t, fullQuery.Sections)
}

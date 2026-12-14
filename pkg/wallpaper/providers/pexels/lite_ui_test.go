package pexels

import (
	"net/http"
	"testing"

	"github.com/dixieflatline76/Spice/v3/pkg/ui/schema"
	"github.com/dixieflatline76/Spice/v3/pkg/wallpaper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPexelsPanels_LiteShowsLockedUpgradeCardAndHidesSecretsAndQueries(t *testing.T) {
	cfg := &wallpaper.Config{}
	cfg.SetEditionPolicy(wallpaper.EditionPolicy{Lite: true})

	p := NewProvider(cfg, &http.Client{})

	settings := p.CreateSettingsPanel(nil)
	require.NotNil(t, settings)
	require.Len(t, settings.Sections, 1)

	var hasUpgradeBtn bool
	for _, item := range settings.Sections[0].Items {
		if _, isSecret := item.(schema.SecretItem); isSecret {
			t.Fatal("Pexels Lite settings must not expose API key SecretItem")
		}
		if btn, ok := item.(schema.ButtonItem); ok && btn.Name == "pexels_lite_upgrade" {
			hasUpgradeBtn = true
			require.NotNil(t, btn.OnPressed)
			btn.OnPressed()
		}
	}
	assert.True(t, hasUpgradeBtn, "Pexels Lite settings panel must show Full Edition CTA")
	assert.Nil(t, p.CreateQueryPanel(nil, "https://www.pexels.com/search/sea/"), "Pexels query panel must be hidden in Lite")

	// Full restores SecretItem and QueryPanel
	cfg.SetEditionPolicy(wallpaper.EditionPolicy{Lite: false})
	fullSettings := p.CreateSettingsPanel(nil)
	var hasSecret bool
	for _, item := range fullSettings.Sections[0].Items {
		if _, ok := item.(schema.SecretItem); ok {
			hasSecret = true
		}
	}
	assert.True(t, hasSecret)
	assert.NotNil(t, p.CreateQueryPanel(nil, ""))
}

package schema

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCreateMuseumSettingsPanel_MuseumFramingNeedsRefresh(t *testing.T) {
	saved := false
	panel := CreateMuseumSettingsPanel(MuseumSettingsConfig{
		ID:          "Met",
		Title:       "The Metropolitan Museum of Art",
		Location:    "New York, USA",
		LicenseURL:  "https://creativecommons.org/publicdomain/zero/1.0/",
		Description: "Open Access collection",
		MapQuery:    "The Met Fifth Avenue",
		WebsiteURL:  "https://www.metmuseum.org",
		DonateURL:   "https://engage.metmuseum.org/support",
		MuseumFramingGetFunc: func() bool {
			return saved
		},
		MuseumFramingSetFunc: func(val bool) {
			saved = val
		},
	}, func(string) {})

	require.NotNil(t, panel)
	require.NotEmpty(t, panel.Sections)

	var found *BoolItem
	for _, item := range panel.Sections[0].Items {
		if b, ok := item.(BoolItem); ok && b.Name == "met_museum_framing" {
			bCopy := b
			found = &bCopy
			break
		}
	}

	require.NotNil(t, found, "expected met_museum_framing BoolItem in museum settings panel")
	assert.True(t, found.NeedsRefresh, "Display as Framed Gallery must trigger RefreshImagesAndPulse on Apply")
	assert.False(t, found.InitialValue)

	found.ApplyFunc(true)
	assert.True(t, saved, "ApplyFunc must persist the new MuseumFraming state")
}

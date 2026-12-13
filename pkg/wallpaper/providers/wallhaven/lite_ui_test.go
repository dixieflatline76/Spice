package wallhaven

import (
	"net/http"
	"strings"
	"testing"

	"github.com/dixieflatline76/Spice/v3/pkg/ui/schema"
	"github.com/dixieflatline76/Spice/v3/pkg/wallpaper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type memPrefs struct {
	vals map[string]string
	b    map[string]bool
}

func newMemPrefs() *memPrefs {
	return &memPrefs{vals: map[string]string{}, b: map[string]bool{}}
}
func (m *memPrefs) Bool(k string) bool { return m.b[k] }
func (m *memPrefs) BoolWithFallback(k string, fb bool) bool {
	if v, ok := m.b[k]; ok {
		return v
	}
	return fb
}
func (m *memPrefs) SetBool(k string, v bool)                       { m.b[k] = v }
func (m *memPrefs) Float(string) float64                           { return 0 }
func (m *memPrefs) FloatWithFallback(_ string, fb float64) float64 { return fb }
func (m *memPrefs) SetFloat(string, float64)                       {}
func (m *memPrefs) Int(string) int                                 { return 0 }
func (m *memPrefs) IntWithFallback(_ string, fb int) int           { return fb }
func (m *memPrefs) SetInt(string, int)                             {}
func (m *memPrefs) String(k string) string                         { return m.vals[k] }
func (m *memPrefs) StringWithFallback(k, fb string) string {
	if v, ok := m.vals[k]; ok {
		return v
	}
	return fb
}
func (m *memPrefs) SetString(k, v string)                                 { m.vals[k] = v }
func (m *memPrefs) StringList(string) []string                            { return nil }
func (m *memPrefs) StringListWithFallback(_ string, fb []string) []string { return fb }
func (m *memPrefs) SetStringList(string, []string)                        {}
func (m *memPrefs) RemoveValue(k string)                                  { delete(m.vals, k); delete(m.b, k) }

func TestWallhavenPanels_LiteHidesAPIKeyAndSyncButKeepsPublicSearch(t *testing.T) {
	cfg := &wallpaper.Config{Preferences: newMemPrefs()}
	cfg.Queries = []wallpaper.ImageQuery{
		{ID: "pub1", Description: "Public Landscapes", URL: "https://wallhaven.cc/api/v1/search?q=landscape", Active: true, Provider: "Wallhaven", Managed: false},
		{ID: "pub2", Description: "Public Minimal", URL: "https://wallhaven.cc/api/v1/search?q=minimal", Active: true, Provider: "Wallhaven", Managed: false},
		{ID: "col1", Description: "♥ Collection: Saved", URL: "https://wallhaven.cc/api/v1/collections/user/1", Active: true, Provider: "Wallhaven", Managed: true},
	}
	cfg.SetEditionPolicy(wallpaper.EditionPolicy{Lite: true})

	p := NewProvider(cfg, &http.Client{})

	// 1. Settings panel in Lite: no SecretItem, no Username TextItem, no Sync BoolItem; has Store CTA button; zero NSFW/Sketchy copy
	settings := p.CreateSettingsPanel(nil)
	require.NotNil(t, settings)
	require.Len(t, settings.Sections, 1)
	var hasUpgradeBtn bool
	for _, item := range settings.Sections[0].Items {
		switch v := item.(type) {
		case schema.SecretItem:
			t.Fatal("Wallhaven Lite settings must not expose API key SecretItem")
		case schema.TextItem:
			t.Fatal("Wallhaven Lite settings must not expose Username TextItem")
		case schema.BoolItem:
			t.Fatal("Wallhaven Lite settings must not expose Collection Sync BoolItem")
		case schema.LabelItem:
			lower := strings.ToLower(v.Text)
			assert.NotContains(t, lower, "nsfw")
			assert.NotContains(t, lower, "sketchy")
		case schema.ButtonItem:
			if v.Name == "wallhaven_lite_upgrade" {
				hasUpgradeBtn = true
				require.NotNil(t, v.OnPressed)
				v.OnPressed() // Safe when sm == nil
			}
		}
	}
	assert.True(t, hasUpgradeBtn, "Expected Store upgrade ButtonItem in Wallhaven Lite settings")

	// 2. Query panel in Lite: remains open for public searches while hiding managed ♥ Collection rows
	qp := p.CreateQueryPanel(nil, "")
	require.NotNil(t, qp)
	require.Len(t, qp.Sections, 1)
	var qli *schema.QueryListItem
	for _, item := range qp.Sections[0].Items {
		if list, ok := item.(schema.QueryListItem); ok {
			cp := list
			qli = &cp
		}
	}
	require.NotNil(t, qli)
	assert.Equal(t, wallpaper.LiteMaxActiveWallhavenQueries, qli.MaxActive, "Lite Wallhaven QueryListItem must enforce MaxActive=1")
	rows := qli.GetQueries()
	require.Len(t, rows, 2, "Lite query table must show public searches and hide managed collection")
	assert.Equal(t, "pub1", rows[0].ID)
	assert.True(t, rows[0].Active, "1st public Wallhaven search must show active")
	assert.Equal(t, "pub2", rows[1].ID)
	assert.False(t, rows[1].Active, "2nd public Wallhaven search must show inactive in Lite effective view")

	// Swap active search in Lite even when col1 (Managed: true, Active: true) is preserved in raw Config!
	require.NoError(t, qli.DisableQuery("pub1"))
	require.NoError(t, qli.EnableQuery("pub2"))
	swapped := qli.GetQueries()
	assert.False(t, swapped[0].Active)
	assert.True(t, swapped[1].Active)

	// 3. Full mode restores SecretItem, MaxActive=0, and shows both public & managed queries (preserving col1.Active == true!)
	cfg.SetEditionPolicy(wallpaper.EditionPolicy{Lite: false})
	fullSettings := p.CreateSettingsPanel(nil)
	var hasSecret bool
	for _, item := range fullSettings.Sections[0].Items {
		if _, ok := item.(schema.SecretItem); ok {
			hasSecret = true
		}
	}
	assert.True(t, hasSecret)
	fullQP := p.CreateQueryPanel(nil, "")
	var fullQLI *schema.QueryListItem
	for _, item := range fullQP.Sections[0].Items {
		if list, ok := item.(schema.QueryListItem); ok {
			cp := list
			fullQLI = &cp
		}
	}
	require.NotNil(t, fullQLI)
	assert.Zero(t, fullQLI.MaxActive)
	fullRows := fullQLI.GetQueries()
	require.Len(t, fullRows, 3)
	assert.True(t, fullRows[2].Active, "Managed Wallhaven collection Active state must survive Lite swap untouched")
}

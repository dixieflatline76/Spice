package localfolder

import (
	"testing"

	"github.com/dixieflatline76/Spice/v3/pkg/ui/schema"
	"github.com/dixieflatline76/Spice/v3/pkg/wallpaper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type lfMemPrefs struct {
	s map[string]string
}

func (m *lfMemPrefs) Bool(string) bool                               { return false }
func (m *lfMemPrefs) BoolWithFallback(_ string, fb bool) bool        { return fb }
func (m *lfMemPrefs) SetBool(string, bool)                           {}
func (m *lfMemPrefs) Float(string) float64                           { return 0 }
func (m *lfMemPrefs) FloatWithFallback(_ string, fb float64) float64 { return fb }
func (m *lfMemPrefs) SetFloat(string, float64)                       {}
func (m *lfMemPrefs) Int(string) int                                 { return 0 }
func (m *lfMemPrefs) IntWithFallback(_ string, fb int) int           { return fb }
func (m *lfMemPrefs) SetInt(string, int)                             {}
func (m *lfMemPrefs) String(k string) string                         { return m.s[k] }
func (m *lfMemPrefs) StringWithFallback(k, fb string) string {
	if v, ok := m.s[k]; ok {
		return v
	}
	return fb
}
func (m *lfMemPrefs) SetString(k, v string) {
	if m.s == nil {
		m.s = map[string]string{}
	}
	m.s[k] = v
}
func (m *lfMemPrefs) StringList(string) []string                            { return nil }
func (m *lfMemPrefs) StringListWithFallback(_ string, fb []string) []string { return fb }
func (m *lfMemPrefs) SetStringList(string, []string)                        {}
func (m *lfMemPrefs) RemoveValue(k string)                                  { delete(m.s, k) }

func TestLocalFolderPanels_LiteEnforcesOneFolderEnabledIfAndUpgradeCTA(t *testing.T) {
	cfg := &wallpaper.Config{Preferences: &lfMemPrefs{}}
	cfg.SetEditionPolicy(wallpaper.EditionPolicy{Lite: true})

	p := NewProvider(cfg)

	settings := p.CreateSettingsPanel(nil)
	require.NotNil(t, settings)
	var hasUpgradeBtn bool
	for _, item := range settings.Sections[0].Items {
		if btn, ok := item.(schema.ButtonItem); ok && btn.Name == "localfolder_lite_upgrade" {
			hasUpgradeBtn = true
			require.NotNil(t, btn.OnPressed)
			btn.OnPressed()
		}
	}
	assert.True(t, hasUpgradeBtn, "LocalFolder Lite settings must include Full Edition CTA")

	qp := p.CreateQueryPanel(nil, "")
	require.NotNil(t, qp)
	var picker *schema.FolderPickerItem
	var qli *schema.QueryListItem
	for _, item := range qp.Sections[0].Items {
		switch v := item.(type) {
		case schema.FolderPickerItem:
			cp := v
			picker = &cp
		case schema.QueryListItem:
			cp := v
			qli = &cp
		}
	}
	require.NotNil(t, picker)
	require.NotNil(t, picker.EnabledIf, "Lite FolderPickerItem must set EnabledIf")
	require.NotNil(t, qli)

	// 0 local folders -> Add Folder enabled
	assert.True(t, picker.EnabledIf())

	// Add 1 folder -> Add Folder disabled!
	id1, err := picker.OnFolderSelected(t.TempDir())
	require.NoError(t, err)
	require.NoError(t, picker.EnableQuery(id1))
	assert.False(t, picker.EnabledIf(), "Add Folder must disable once 1 local folder is configured in Lite")

	// Remove folder -> Add Folder re-enables!
	require.NoError(t, qli.RemoveQuery(id1))
	assert.True(t, picker.EnabledIf(), "Removing the folder must re-enable Add Folder in Lite")
}

func TestLocalFolderPanels_LiteSetsMaxActiveAndSwapsUpgradedMultiFolders(t *testing.T) {
	cfg := &wallpaper.Config{Preferences: &lfMemPrefs{}}
	// Simulate v2.8 user upgrading with 2 local folders already saved and marked Active in raw config
	cfg.SetEditionPolicy(wallpaper.EditionPolicy{Lite: false})
	id1, err := cfg.AddLocalFolderQuery("SFW", t.TempDir(), true)
	require.NoError(t, err)
	id2, err := cfg.AddLocalFolderQuery("NSFW", t.TempDir(), true)
	require.NoError(t, err)

	// Boot in Lite: id2 (prepended first in Queries) is effective-active; id1 is effective-inactive
	cfg.SetEditionPolicy(wallpaper.EditionPolicy{Lite: true})
	p := NewProvider(cfg)
	qp := p.CreateQueryPanel(nil, "")
	require.NotNil(t, qp)

	var qli *schema.QueryListItem
	for _, item := range qp.Sections[0].Items {
		if v, ok := item.(schema.QueryListItem); ok {
			cp := v
			qli = &cp
		}
	}
	require.NotNil(t, qli)
	assert.Equal(t, wallpaper.LiteMaxActiveLocalFolders, qli.MaxActive, "Lite LocalFolder QueryListItem must enforce MaxActive=1")

	queries := qli.GetQueries()
	require.Len(t, queries, 2)
	assert.True(t, queries[0].Active, "First effective folder (id2) should be active")
	assert.False(t, queries[1].Active, "Second folder (id1) should be inactive in Lite")

	// Swap in Lite: disable active id2, then enable id1
	require.NoError(t, qli.DisableQuery(id2))
	require.NoError(t, qli.EnableQuery(id1))

	after := qli.GetQueries()
	require.Len(t, after, 2)
	assert.False(t, after[0].Active)
	assert.True(t, after[1].Active)

	// Full Edition sets MaxActive=0 (unlimited)
	cfg.SetEditionPolicy(wallpaper.EditionPolicy{Lite: false})
	qpFull := p.CreateQueryPanel(nil, "")
	for _, item := range qpFull.Sections[0].Items {
		if v, ok := item.(schema.QueryListItem); ok {
			assert.Equal(t, 0, v.MaxActive, "Full Edition must not cap MaxActive on LocalFolder QueryListItem")
		}
	}
}

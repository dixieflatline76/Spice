package wallpaper

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/dixieflatline76/Spice/v3/config"
	"github.com/dixieflatline76/Spice/v3/pkg/curation"
	"github.com/dixieflatline76/Spice/v3/pkg/i18n"
	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/dixieflatline76/Spice/v3/pkg/ui/schema"
	"github.com/dixieflatline76/Spice/v3/pkg/ui/setting"
)

// CreateCuratedQueryPanel generates a standard panel schema for any museum provider
// that uses the central curation.Manager.
func CreateCuratedQueryPanel(p provider.ImageProvider, sm setting.SettingsManager, cfg *Config) *schema.PanelSchema {
	mgr := curation.GetManager()

	// Get the collection from the manager using the provider's ID.
	col := mgr.GetCollection(p.ID())
	if col == nil {
		return &schema.PanelSchema{}
	}

	var items []schema.ItemSchema
	if cfg != nil && cfg.IsLiteEdition() {
		items = append(items, schema.HorizontalRowItem{
			ID: p.ID() + "_lite_banner_row",
			Items: []schema.ItemSchema{
				schema.LabelItem{
					Text:       i18n.T("Spice Lite allows 1 active museum collection at a time across all museums. Uncheck your active collection to switch, or upgrade to Spice Full Edition to enable multiple museums and per-display pinning."),
					Importance: schema.ImportanceLow,
				},
				schema.ButtonItem{
					Name:       p.ID() + "_lite_upgrade",
					ButtonText: i18n.T("Get Spice Full Edition"),
					Importance: schema.ImportanceHigh,
					OnPressed: func() {
						if sm != nil {
							sm.OpenURL(config.StoreUpgradeURL())
						}
					},
				},
			},
			Layout:        schema.RowLayoutHBoxSpacer,
			ShowSeparator: true,
		})
	}
	for _, entry := range col.Entries {
		items = append(items, buildCuratedUIItem(p, sm, cfg, entry))
	}

	return &schema.PanelSchema{
		Sections: []schema.SectionSchema{
			{
				Title: i18n.T("Curated Collections"),
				Items: items,
			},
		},
	}
}

func isCuratedEntryEnabledInLite(sm setting.SettingsManager, cfg *Config, selfProviderID, selfEntryKey string) bool {
	if cfg == nil || !cfg.IsLiteEdition() {
		return true
	}

	effective := cfg.GetEffectiveQueries(nil)
	isChecked := func(provID, entryKey string) bool {
		settingName := provID + "_" + entryKey
		if sm != nil {
			if val := sm.GetValue(settingName); val != nil {
				if b, ok := val.(bool); ok {
					return b
				}
			}
		}
		for _, q := range effective {
			if q.Provider == provID && q.URL == entryKey {
				return q.Active
			}
		}
		return false
	}

	// Keep the currently checked museum enabled so the user can uncheck it.
	if isChecked(selfProviderID, selfEntryKey) {
		return true
	}

	mgr := curation.GetManager()
	checkedCount := 0
	seen := make(map[string]bool)

	checkProvider := func(provID string) {
		col := mgr.GetCollection(provID)
		if col == nil {
			return
		}
		for _, e := range col.Entries {
			k := provID + ":" + e.Key
			if seen[k] {
				continue
			}
			seen[k] = true
			if isChecked(provID, e.Key) {
				checkedCount++
			}
		}
	}

	for provID := range curation.ProviderIDToFilename {
		checkProvider(provID)
	}
	checkProvider(selfProviderID)

	for _, q := range effective {
		if !cfg.GetEditionPolicy().IsMuseumProvider(q.Provider, nil) {
			continue
		}
		k := q.Provider + ":" + q.URL
		if seen[k] {
			continue
		}
		seen[k] = true
		if isChecked(q.Provider, q.URL) {
			checkedCount++
		}
	}

	return checkedCount < LiteMaxActiveMuseums
}

func buildCuratedUIItem(p provider.ImageProvider, sm setting.SettingsManager, cfg *Config, entry curation.CollectionEntry) schema.ItemSchema {
	// Helper to find existing effective query state
	getQuery := func(key string) (bool, []string) {
		for _, q := range cfg.GetEffectiveQueries(nil) {
			if q.Provider == p.ID() && q.URL == key {
				return q.Active, q.TargetMonitors
			}
		}
		return false, nil
	}

	active, targetMonitors := getQuery(entry.Key)

	actionText := ""
	var actionFunc func()
	baseTitle := i18n.TMap(entry.Name, entry.NameTranslations)
	label := baseTitle

	if entry.Type == "curated" && len(entry.IDs) > 0 {
		actionText = i18n.T("Preview")
		label = fmt.Sprintf("%s (%d Pieces)", label, len(entry.IDs))

		actionFunc = func() {
			safeName := strings.ReplaceAll(strings.ToLower(entry.Key), " ", "_")
			fileName := fmt.Sprintf("%s.html", safeName)
			providerCacheDir := filepath.Join(config.GetWorkingDir(), "cache", strings.ToLower(p.ID()))
			outPath := filepath.Join(providerCacheDir, fileName)

			langParam := i18n.GetLanguage()
			localeJSPath := filepath.Join(providerCacheDir, "current_locale.js")
			_ = os.WriteFile(localeJSPath, fmt.Appendf(nil, "window.spiceAppLocale = '%s';", langParam), 0600)

			// Stage files outside the MSIX sandbox so the browser can access them.
			outPath = resolveMSIXDocumentPath(outPath)
			_ = resolveMSIXDocumentPath(localeJSPath)

			fileURL := fmt.Sprintf("file:///%s", filepath.ToSlash(outPath))
			if u, err := url.Parse(fileURL); err == nil {
				_ = u
				sm.OpenURL(fileURL)
			}
		}
	} else if entry.Type == "curated" && len(entry.Items) > 0 {
		// Pre-resolved items (e.g. Rijksmuseum)
		actionText = i18n.T("Preview")
		label = fmt.Sprintf("%s (%d Pieces)", label, len(entry.Items))

		actionFunc = func() {
			safeName := strings.ReplaceAll(strings.ToLower(entry.Key), " ", "_")
			fileName := fmt.Sprintf("%s.html", safeName)
			providerCacheDir := filepath.Join(config.GetWorkingDir(), "cache", strings.ToLower(p.ID()))
			outPath := filepath.Join(providerCacheDir, fileName)

			langParam := i18n.GetLanguage()
			localeJSPath := filepath.Join(providerCacheDir, "current_locale.js")
			_ = os.WriteFile(localeJSPath, fmt.Appendf(nil, "window.spiceAppLocale = '%s';", langParam), 0600)

			// Stage files outside the MSIX sandbox so the browser can access them.
			outPath = resolveMSIXDocumentPath(outPath)
			_ = resolveMSIXDocumentPath(localeJSPath)

			fileURL := fmt.Sprintf("file:///%s", filepath.ToSlash(outPath))
			if u, err := url.Parse(fileURL); err == nil {
				_ = u
				sm.OpenURL(fileURL)
			}
		}
	}

	boolItem := schema.BoolItem{
		Name:         p.ID() + "_" + entry.Key,
		Label:        label,
		ActionText:   "",
		ActionFunc:   nil,
		InitialValue: active,
		NeedsRefresh: true,
		EnabledIf: func() bool {
			return isCuratedEntryEnabledInLite(sm, cfg, p.ID(), entry.Key)
		},
		OnChanged: func(_ bool) {
			if sm != nil {
				sm.RefreshUI()
			}
		},
		ApplyFunc: func(b bool) {
			if !b && cfg != nil && cfg.IsLiteEdition() {
				cfg.DisableAllMuseumQueries()
				return
			}
			_, _ = cfg.SetOrCreateCuratedQueryActive(entry.Name, entry.Key, p.ID(), b)
		},
	}

	rowItems := []schema.ItemSchema{boolItem}
	if cfg == nil || cfg.GetEditionPolicy().IsDisplayPinningAllowed() {
		displayItem := schema.DisplayTargetItem{
			Name:         p.ID() + "_" + entry.Key + "_displays",
			SourceTitle:  baseTitle,
			InitialValue: targetMonitors,
			NeedsRefresh: true,
			ApplyFunc: func(targets []string) {
				_, _ = cfg.SetOrCreateCuratedQueryTargets(entry.Name, entry.Key, p.ID(), targets)
			},
		}
		rowItems = append(rowItems, displayItem)
	}
	if actionFunc != nil {
		btnItem := schema.ButtonItem{
			Name:       p.ID() + "_" + entry.Key + "_preview",
			ButtonText: actionText,
			OnPressed:  actionFunc,
		}
		rowItems = append(rowItems, btnItem)
	}

	return schema.HorizontalRowItem{
		ID:            p.ID() + "_" + entry.Key + "_row",
		Items:         rowItems,
		Layout:        schema.RowLayoutHBoxSpacer,
		ShowSeparator: true,
	}
}

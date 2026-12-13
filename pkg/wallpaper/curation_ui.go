package wallpaper

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/dixieflatline76/Spice/v2/config"
	"github.com/dixieflatline76/Spice/v2/pkg/curation"
	"github.com/dixieflatline76/Spice/v2/pkg/i18n"
	"github.com/dixieflatline76/Spice/v2/pkg/provider"
	"github.com/dixieflatline76/Spice/v2/pkg/ui/schema"
	"github.com/dixieflatline76/Spice/v2/pkg/ui/setting"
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

func buildCuratedUIItem(p provider.ImageProvider, sm setting.SettingsManager, cfg *Config, entry curation.CollectionEntry) schema.ItemSchema {
	// Helper to find existing query state
	getQuery := func(key string) (bool, []string) {
		for _, q := range cfg.GetQueries() {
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
		ApplyFunc: func(b bool) {
			_, _ = cfg.SetOrCreateCuratedQueryActive(entry.Name, entry.Key, p.ID(), b)
		},
	}

	displayItem := schema.DisplayTargetItem{
		Name:         p.ID() + "_" + entry.Key + "_displays",
		SourceTitle:  baseTitle,
		InitialValue: targetMonitors,
		NeedsRefresh: true,
		ApplyFunc: func(targets []string) {
			_, _ = cfg.SetOrCreateCuratedQueryTargets(entry.Name, entry.Key, p.ID(), targets)
		},
	}

	rowItems := []schema.ItemSchema{boolItem, displayItem}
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

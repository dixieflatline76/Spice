package wallpaper

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/dixieflatline76/Spice/v3/pkg/curation"
	"github.com/dixieflatline76/Spice/v3/pkg/i18n"
	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/dixieflatline76/Spice/v3/pkg/ui/schema"
	"github.com/dixieflatline76/Spice/v3/pkg/ui/setting"
)

// PrefsPanelBuilder constructs the preferences UI.
type PrefsPanelBuilder struct {
	plugin *Plugin
	sm     setting.SettingsManager
}

func NewPrefsPanelBuilder(p *Plugin, sm setting.SettingsManager) *PrefsPanelBuilder {
	if sm != nil {
		if p != nil {
			p.setActiveSettingsManager(sm)
		}
		sm.RegisterOnSettingsSaved(func() {
			p.cfg.Save()
		})
	}
	return &PrefsPanelBuilder{
		plugin: p,
		sm:     sm,
	}
}

// BuildGeneralTabSchema creates the General settings tab schema.
func (b *PrefsPanelBuilder) BuildGeneralTabSchema() *schema.PanelSchema {
	return &schema.PanelSchema{
		Sections: []schema.SectionSchema{
			{
				Title:       i18n.T("Wallpaper Cycle & Cache"),
				Description: i18n.T("Configure how often wallpapers change and how many images are kept locally."),
				Items: []schema.ItemSchema{
					schema.TextItem{
						Name:         "changeFrequency",
						Label:        i18n.T("Wallpaper Change Frequency (Minutes):"),
						Help:         i18n.T("Set how often the wallpaper changes in minutes. Set to 0 for Never."),
						InitialValue: fmt.Sprintf("%d", b.plugin.cfg.GetWallpaperChangeFrequency()),
						IsNumeric:    true,
						Validator: func(s string) error {
							val, err := strconv.Atoi(s)
							if err != nil || val < 0 {
								return errors.New(i18n.T("Must be a positive integer or 0"))
							}
							return nil
						},
						ApplyFunc: func(val string) {
							freq, _ := strconv.Atoi(val)
							b.plugin.ChangeWallpaperFrequency(Frequency(freq), true)
						},
						NeedsRefresh: true,
					},
					schema.HorizontalRowItem{
						ID: "freq_shortcuts",
						Items: []schema.ItemSchema{
							schema.ButtonItem{
								Name:       "freqNever",
								ButtonText: i18n.T("Never"),
								OnPressed: func() {
									b.sm.SetValue("changeFrequency", "0")
								},
							},
							schema.ButtonItem{
								Name:       "freq1h",
								ButtonText: i18n.T("1 Hour"),
								OnPressed: func() {
									b.sm.SetValue("changeFrequency", "60")
								},
							},
							schema.ButtonItem{
								Name:       "freq3h",
								ButtonText: i18n.T("3 Hours"),
								OnPressed: func() {
									b.sm.SetValue("changeFrequency", "180")
								},
							},
							schema.ButtonItem{
								Name:       "freq6h",
								ButtonText: i18n.T("6 Hours"),
								OnPressed: func() {
									b.sm.SetValue("changeFrequency", "360")
								},
							},
							schema.ButtonItem{
								Name:       "freq12h",
								ButtonText: i18n.T("12 Hours"),
								OnPressed: func() {
									b.sm.SetValue("changeFrequency", "720")
								},
							},
							schema.ButtonItem{
								Name:       "freqDaily",
								ButtonText: i18n.T("Daily"),
								OnPressed: func() {
									b.sm.SetValue("changeFrequency", "1440")
								},
							},
						},
					},
					schema.SelectItem{
						Name:         "cacheSize",
						Label:        i18n.T("Cache Size:"),
						Help:         i18n.T("Set how many images to cache for faster startup and less network usage. Set to \"None\" to disable caching."),
						Options:      setting.StringOptions(GetCacheSizes()),
						InitialValue: int(b.plugin.cfg.GetCacheSize()),
						ApplyFunc: func(val interface{}) {
							size := CacheSize(val.(int))
							b.plugin.cfg.SetCacheSize(size)
						},
					},
					b.buildSourceMixItem(),
				},
			},
			{
				Title:       i18n.T("Smart Fit & Face Detection"),
				Description: i18n.T("Control how images are fitted to your screen and optimized for faces."),
				Items: []schema.ItemSchema{
					schema.SelectItem{
						Name:         "smartFitMode",
						Label:        i18n.T("Smart Fit Mode:"),
						Help:         i18n.T("Control how images are fitted to your screen:\n- Disabled: Original image.\n- Quality: Rejects images with mismatched aspect ratio.\n- Flexibility: Allows high-res images to crop aggressively."),
						Options:      GetSmartFitModes(),
						InitialValue: int(b.plugin.cfg.GetSmartFitMode()),
						ApplyFunc: func(val interface{}) {
							mode := SmartFitMode(val.(int))
							b.plugin.cfg.SetSmartFitMode(mode)
						},
						NeedsRefresh: true,
					},
					schema.BoolItem{
						Name:         "faceCrop",
						Label:        i18n.T("Enable Face Crop:"),
						Help:         i18n.T("Aggressively crops the image to center on the largest face found. Good for portraits."),
						InitialValue: b.plugin.cfg.GetFaceCropEnabled(),
						NeedsRefresh: true,
						EnabledIf: func() bool {
							val := b.sm.GetValue("smartFitMode")
							if val == nil {
								return true
							}
							return SmartFitMode(val.(int)) != SmartFitOff
						},
						OnChanged: func(val bool) {
							if val {
								b.sm.SetValue("faceBoost", false)
							}
						},
						ApplyFunc: func(val bool) {
							b.plugin.cfg.SetFaceCropEnabled(val)
							if val {
								b.plugin.cfg.SetFaceBoostEnabled(false)
							}
						},
					},
					schema.BoolItem{
						Name:         "faceBoost",
						Label:        i18n.T("Enable Face Boost:"),
						Help:         i18n.T("Uses face detection to hint the smart cropper. Keeps faces in frame but balances with other image details."),
						InitialValue: b.plugin.cfg.GetFaceBoostEnabled(),
						NeedsRefresh: true,
						EnabledIf: func() bool {
							val := b.sm.GetValue("smartFitMode")
							if val == nil {
								return true
							}
							return SmartFitMode(val.(int)) != SmartFitOff
						},
						OnChanged: func(val bool) {
							if val {
								b.sm.SetValue("faceCrop", false)
							}
						},
						ApplyFunc: func(val bool) {
							b.plugin.cfg.SetFaceBoostEnabled(val)
							if val {
								b.plugin.cfg.SetFaceCropEnabled(false)
							}
						},
					},
				},
			},
			{
				Title:       i18n.T("Virtual Museum Framing"),
				Description: i18n.T("Dynamically generate a museum-style frame and matting for artwork."),
				Items: []schema.ItemSchema{
					schema.SelectItem{
						Name:         "virtualFramingMode",
						Label:        i18n.T("Frame Mismatched Images:"),
						Help:         i18n.T("Control how mismatched aspect ratios are rescued with a gallery frame:\n- Disabled: Skip mismatched images.\n- Balanced: Frame same-orientation mismatches and squares.\n- Aggressive: Frame all aspect ratios, including opposite orientations."),
						Options:      GetVirtualFramingModes(),
						InitialValue: int(b.plugin.cfg.GetVirtualFramingMode()),
						ApplyFunc: func(val interface{}) {
							b.plugin.cfg.SetVirtualFramingMode(VirtualFramingMode(val.(int)))
						},
						NeedsRefresh: true,
					},
					schema.SelectItem{
						Name:         "virtualWallColor",
						Label:        i18n.T("Virtual Wall Color:"),
						Help:         i18n.T("Control the background wall behind the frame."),
						Options:      []string{"Dynamic Algorithmic", "Neutral Gallery"},
						InitialValue: int(b.plugin.cfg.GetVirtualWallColor()),
						ApplyFunc: func(val interface{}) {
							b.plugin.cfg.SetVirtualWallColor(VirtualWallMode(val.(int)))
						},
						NeedsRefresh: true,
					},
					schema.BoolItem{
						Name:         "virtualPaperMatting",
						Label:        i18n.T("Virtual Paper Matting:"),
						Help:         i18n.T("Add a white paper mat between the frame and the artwork."),
						InitialValue: b.plugin.cfg.GetVirtualPaperMatting(),
						ApplyFunc: func(val bool) {
							b.plugin.cfg.SetVirtualPaperMatting(val)
						},
						NeedsRefresh: true,
					},
					schema.SliderItem{
						Name:         "virtualFrameSize",
						Label:        i18n.T("Frame Size (%):"),
						Help:         i18n.T("The size of the framed artwork relative to the total screen height."),
						Min:          50,
						Max:          100,
						Step:         1,
						Format:       "%.0f%%",
						InitialValue: b.plugin.cfg.GetVirtualFrameSize() * 100.0,
						ApplyFunc: func(val float64) {
							b.plugin.cfg.SetVirtualFrameSize(val / 100.0)
						},
						NeedsRefresh: true,
					},
				},
			},
			{
				Title:       i18n.T("Toggles"),
				Description: i18n.T("Miscellaneous behavioral settings."),
				Items: []schema.ItemSchema{
					schema.BoolItem{
						Name:         "staggerChanges",
						Label:        i18n.T("Stagger monitor changes:"),
						Help:         i18n.T("Introduces a random delay when changing wallpapers across multiple screens to prevent a jarring simultaneous flash."),
						InitialValue: b.plugin.cfg.GetStaggerMonitorChanges(),
						ApplyFunc: func(val bool) {
							b.plugin.cfg.SetStaggerMonitorChanges(val)
						},
					},
					schema.BoolItem{
						Name:         "museumCollectionOTA",
						Label:        i18n.T("Museum Collection OTA:"),
						Help:         i18n.T("Over-the-Air updates for museum collections. If enabled, occasionally synchronizes curation files from the cloud to receive new curated collections without updating the app."),
						InitialValue: b.plugin.cfg.GetMuseumCollectionOTA(),
						ApplyFunc: func(val bool) {
							b.plugin.cfg.SetMuseumCollectionOTA(val)
						},
					},
					schema.BoolItem{
						Name:         "chgImgOnStart",
						Label:        i18n.T("Change wallpaper on start:"),
						Help:         i18n.T("Disable if you prefer the wallpaper to change only based on its timer or a manual refresh."),
						InitialValue: b.plugin.cfg.GetChgImgOnStart(),
						ApplyFunc: func(val bool) {
							b.plugin.cfg.SetChgImgOnStart(val)
						},
					},
					schema.BoolItem{
						Name:         "nightlyRefresh",
						Label:        i18n.T("Refresh wallpapers nightly:"),
						Help:         i18n.T("Controls whether Spice automatically downloads new wallpapers each night. Background maintenance tasks (cache cleanup, metadata sync) always run regardless of this setting."),
						InitialValue: b.plugin.cfg.GetNightlyRefresh(),
						ApplyFunc: func(val bool) {
							b.plugin.cfg.SetNightlyRefresh(val)
						},
					},
				},
			},
			{
				Title:       i18n.T("Activity & Power"),
				Description: i18n.T("Automatically pause wallpaper rotation and downloads during games, presentations, or low battery."),
				Items: []schema.ItemSchema{
					schema.BoolItem{
						Name:         "pauseWhenBusy",
						Label:        i18n.T("Pause when busy:"),
						Help:         i18n.T("Pauses rotation and downloads when a fullscreen game, video, or presentation is detected."),
						InitialValue: b.plugin.cfg.GetPauseWhenBusy(),
						ApplyFunc: func(val bool) {
							b.plugin.cfg.SetPauseWhenBusy(val)
							if b.plugin.gate != nil {
								b.plugin.gate.Wakeup()
							}
						},
					},
					schema.BoolItem{
						Name:         "batterySaver",
						Label:        i18n.T("Battery saver:"),
						Help:         i18n.T("Pauses rotation and background activity when running on battery below the chosen threshold."),
						InitialValue: b.plugin.cfg.GetBatterySaver(),
						ApplyFunc: func(val bool) {
							b.plugin.cfg.SetBatterySaver(val)
							if b.plugin.gate != nil {
								b.plugin.gate.Wakeup()
							}
						},
					},
					schema.SelectItem{
						Name:         "batterySaverLevel",
						Label:        i18n.T("Battery threshold:"),
						Help:         i18n.T("Engage battery saver when charge drops to or below this percentage."),
						Options:      []string{"10%", "15%", "20%", "25%"},
						InitialValue: b.plugin.cfg.GetBatterySaverLevel(),
						ApplyFunc: func(val interface{}) {
							b.plugin.cfg.SetBatterySaverLevel(val.(int))
							if b.plugin.gate != nil {
								b.plugin.gate.Wakeup()
							}
						},
					},
					schema.AppPickerItem{
						Name:         "gateGameProcesses",
						Label:        i18n.T("Pause for specific apps & games:"),
						Help:         i18n.T("Automatically pause wallpaper changes whenever one of these apps or games is running in the foreground."),
						ButtonText:   i18n.T("Add App or Game..."),
						InitialValue: b.plugin.cfg.GetGameProcesses(),
						ApplyFunc: func(val []string) {
							b.plugin.cfg.SetGameProcesses(val)
							if b.plugin.gate != nil {
								b.plugin.gate.Wakeup()
							}
						},
					},
					schema.TextItem{
						Name:         "gateGraceMinutes",
						Label:        i18n.T("Manual resume grace period (mins):"),
						Help:         i18n.T("Minutes to keep rotation active after you manually resume play while busy."),
						InitialValue: strconv.Itoa(b.plugin.cfg.GetGateGraceMinutes()),
						IsNumeric:    true,
						Validator: func(s string) error {
							val, err := strconv.Atoi(strings.TrimSpace(s))
							if err != nil || val < 0 {
								return errors.New(i18n.T("Must be a positive integer or 0"))
							}
							return nil
						},
						ApplyFunc: func(val string) {
							if mins, err := strconv.Atoi(strings.TrimSpace(val)); err == nil && mins >= 0 {
								b.plugin.cfg.SetGateGraceMinutes(mins)
								if b.plugin.gate != nil {
									b.plugin.gate.Wakeup()
								}
							}
						},
					},
				},
			},
			{
				Title:       i18n.T("Actions"),
				Description: i18n.T("Manual maintenance and display synchronization."),
				Items: []schema.ItemSchema{
					schema.ButtonItem{
						Name:       "refreshDisplays",
						Label:      i18n.T("Display Configuration:"),
						Help:       i18n.T("Synchronize Spice with currently connected monitors. Use this if you plugged or unplugged a monitor while Spice was running."),
						ButtonText: i18n.T("Refresh Displays"),
						OnPressed: func() {
							b.plugin.SyncMonitors(true)
						},
					},
					schema.ConfirmButtonItem{
						Name:           "clearCache",
						Label:          i18n.T("Clear Wallpaper Cache:"),
						Help:           i18n.T("Delete all downloaded wallpapers (Source and Derivatives). This is a safety feature."),
						ButtonText:     i18n.T("Clear Cache"),
						ConfirmTitle:   i18n.T("Clear Cache?"),
						ConfirmMessage: i18n.T("Are you sure? This will delete ALL downloaded images from disk. You will need internet to see new wallpapers."),
						Importance:     schema.ImportanceDanger,
						OnPressed:      b.plugin.ClearCache,
					},
					schema.ConfirmButtonItem{
						Name:           "resetAvoidSet",
						Label:          i18n.T("Blocked Images:"),
						Help:           i18n.T("Clear the blocked images list. Blocked images may be downloaded next time wallpapers are refreshed."),
						ButtonText:     i18n.T("Reset"),
						ConfirmTitle:   i18n.T("Please Confirm"),
						ConfirmMessage: i18n.T("This cannot be undone. Are you sure?"),
						Importance:     schema.ImportanceMedium,
						OnPressed:      b.plugin.cfg.ResetAvoidSet,
					},
				},
			},
		},
	}
}

func (b *PrefsPanelBuilder) buildSourceMixItem() schema.SelectItem {
	return schema.SelectItem{
		Name:         "rotationBalance",
		Label:        i18n.T("Source Mix:"),
		Help:         i18n.T("Control how screen time is shared across your active wallpaper sources:\n- Balance by Source: Every active source (each museum, Wallhaven, Local Folders) gets equal screen time, no matter how many topics you add to it.\n- Balance by Collection: Every individual folder, search topic, or museum collection gets equal screen time, no matter how many images are inside.\n- Combined Pool: Shuffles all available wallpapers together as one pile, so larger folders and feeds appear more often."),
		Options:      GetRotationBalanceModes(),
		InitialValue: int(b.plugin.cfg.GetRotationBalanceMode()),
		ApplyFunc: func(val interface{}) {
			mode := RotationBalanceMode(val.(int))
			b.plugin.cfg.SetRotationBalanceMode(mode)
			b.plugin.dispatch(-1, CmdUpdateShuffle)
		},
	}
}

// BuildGeneralTabAccordion splits the general settings schema into accordion items.
func (b *PrefsPanelBuilder) BuildGeneralTabAccordion() schema.AccordionSchema {
	generalSchema := b.BuildGeneralTabSchema()
	var items []schema.AccordionItemSchema

	sectionIcons := []string{
		"history",
		"fullscreen",
		"color_palette",
		"computer",
		"pause",
		"refresh",
	}

	for i, section := range generalSchema.Sections {
		title := section.Title
		sectionCopy := section
		sectionCopy.Title = ""
		sectionCopy.Description = ""

		sectionPanel := &schema.PanelSchema{Sections: []schema.SectionSchema{sectionCopy}}

		var icon string
		if i < len(sectionIcons) {
			icon = sectionIcons[i]
		}

		items = append(items, schema.AccordionItemSchema{
			Title:    title,
			Content:  sectionPanel,
			Open:     i == 0,
			IconName: icon,
		})
	}

	return schema.AccordionSchema{Items: items}
}

// BuildPrefsTabsSchema constructs the full preferences navigation schema.
func (b *PrefsPanelBuilder) BuildPrefsTabsSchema() *schema.TabsSchema {
	generalAccordion := b.BuildGeneralTabAccordion()
	onlineAccordion, localAccordion, museumAccordion, targetTabIndex := b.BuildProviderTabs()

	return &schema.TabsSchema{
		Location: schema.TabLocationLeading,
		Selected: targetTabIndex,
		Items: []schema.TabItemSchema{
			{
				Title:     i18n.T("General"),
				IconName:  "settings",
				Accordion: &generalAccordion,
			},
			{
				Title:     i18n.T("Museums"),
				IconName:  "color_palette",
				Accordion: &museumAccordion,
			},
			{
				Title:     i18n.T("Community"),
				IconName:  "grid",
				Accordion: &onlineAccordion,
			},
			{
				Title:     i18n.T("Personal"),
				IconName:  "folder",
				Accordion: &localAccordion,
			},
		},
	}
}

// BuildProviderTabs creates the provider accordions (Community, Personal, Museums).
func (b *PrefsPanelBuilder) BuildProviderTabs() (schema.AccordionSchema, schema.AccordionSchema, schema.AccordionSchema, int) {
	var onlineItems []schema.AccordionItemSchema
	var localItems []schema.AccordionItemSchema
	var museumItems []schema.AccordionItemSchema
	targetTabIndex := 0

	names := b.getSortedProviderIDs()

	for _, name := range names {
		p := b.plugin.providers[name]
		if p == nil {
			continue
		}

		item, tabIdx := b.createProviderAccordionItem(p)
		if tabIdx > 0 {
			targetTabIndex = tabIdx
		}
		if item == nil {
			continue
		}

		switch p.Type() {
		case provider.TypePersonal:
			localItems = append(localItems, *item)
		case provider.TypeMuseum:
			museumItems = append(museumItems, *item)
		default:
			onlineItems = append(onlineItems, *item)
		}
	}

	// Clear any unconsumed pending state so stale values never linger across rebuilds.
	b.plugin.pendingAddUrl = ""
	b.plugin.focusProviderName = ""

	return schema.AccordionSchema{Items: onlineItems, EmptyMessage: i18n.T("No providers in this category.")},
		schema.AccordionSchema{Items: localItems, EmptyMessage: i18n.T("No providers in this category.")},
		schema.AccordionSchema{Items: museumItems, EmptyMessage: i18n.T("No providers in this category.")},
		targetTabIndex
}

func (b *PrefsPanelBuilder) getSortedProviderIDs() []string {
	var names []string
	for n := range b.plugin.providers {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

func (b *PrefsPanelBuilder) createProviderAccordionItem(p provider.ImageProvider) (*schema.AccordionItemSchema, int) {
	tabIndex := 0
	isPending := false
	pendingURL := ""

	// Check pending state: only providers that support user queries (and match focusProviderName if set)
	// may consume pendingAddUrl. This prevents non-query providers (e.g. Getty, NPM) from stealing
	// pendingAddUrl when BuildProviderTabs iterates alphabetically.
	if b.plugin.pendingAddUrl != "" && p.SupportsUserQueries() && (b.plugin.focusProviderName == "" || b.plugin.focusProviderName == p.ID()) {
		if _, err := p.ParseURL(b.plugin.pendingAddUrl); err == nil {
			pendingURL = b.plugin.pendingAddUrl
			isPending = true
			b.plugin.pendingAddUrl = ""
		}
	}
	if b.plugin.focusProviderName == p.ID() {
		isPending = true
		b.plugin.focusProviderName = ""
	}

	if isPending {
		switch p.Type() {
		case provider.TypeMuseum:
			tabIndex = 1
		case provider.TypePersonal:
			tabIndex = 3
		default:
			tabIndex = 2
		}
	}

	content := b.buildProviderContent(p, pendingURL)
	if content == nil {
		return nil, tabIndex
	}

	titleFunc := b.createTitleFunc(p)

	iconName := p.ID()
	var iconBytes []byte
	if iconStr, ok := p.GetProviderIcon().(string); ok {
		iconName = iconStr
	} else if b, ok := p.GetProviderIcon().([]byte); ok {
		iconBytes = b
	}

	return &schema.AccordionItemSchema{
		Title:     titleFunc(),
		TitleFunc: titleFunc,
		Content:   content,
		Open:      isPending,
		IconName:  iconName,
		IconBytes: iconBytes,
	}, tabIndex
}

func (b *PrefsPanelBuilder) buildProviderContent(p provider.ImageProvider, pendingURL string) *schema.PanelSchema {
	settingsPanel := p.CreateSettingsPanel(b.sm)
	queryPanel := p.CreateQueryPanel(b.sm, pendingURL)
	b.attachDisplayTargeting(queryPanel)
	if b.plugin != nil {
		ApplyEditionQuotaToPanel(b.plugin.cfg, p.ID(), queryPanel)
	}

	if settingsPanel != nil && queryPanel != nil {
		return &schema.PanelSchema{
			Sections: append(append([]schema.SectionSchema{}, settingsPanel.Sections...), queryPanel.Sections...),
		}
	} else if settingsPanel != nil {
		return settingsPanel
	} else if queryPanel != nil {
		return queryPanel
	}
	return nil
}

// GetDisplayOptions builds the declarative list of currently connected and previously
// known physical displays for per-query display selection in Preferences.
func (wp *Plugin) GetDisplayOptions() []schema.DisplayOption {
	connected := wp.getConnectedMonitorsSnapshot()
	connectedKeys := make(map[string]bool, len(connected))
	options := make([]schema.DisplayOption, 0, len(connected))

	for _, m := range connected {
		key := m.DeviceKey()
		connectedKeys[key] = true
		options = append(options, schema.DisplayOption{
			ID:        key,
			Label:     i18n.Tf("Display {{.ID}}", map[string]any{"ID": m.ID + 1}),
			Detail:    m.DetailedDisplayLabel(),
			Connected: true,
		})
	}

	if wp.cfg != nil {
		known := wp.cfg.GetKnownMonitors()
		var offlineKeys []string
		for key := range known {
			if !connectedKeys[key] {
				offlineKeys = append(offlineKeys, key)
			}
		}
		sort.Strings(offlineKeys)
		for _, key := range offlineKeys {
			lbl := known[key]
			if strings.TrimSpace(lbl) == "" {
				lbl = key
			}
			shortLbl := lbl
			if idx := strings.Index(shortLbl, " ("); idx > 0 {
				shortLbl = shortLbl[:idx]
			}
			options = append(options, schema.DisplayOption{
				ID:        key,
				Label:     shortLbl,
				Detail:    i18n.Tf("{{.Label}} (Disconnected)", map[string]any{"Label": lbl}),
				Connected: false,
			})
		}
	}

	return options
}

// attachDisplayTargeting declaratively binds live display options and Config target
// persistence hooks onto QueryListItem and DisplayTargetItem schemas across all providers.
func (b *PrefsPanelBuilder) attachDisplayTargeting(panel *schema.PanelSchema) {
	if panel == nil || b.plugin == nil || b.plugin.cfg == nil || !b.plugin.cfg.GetEditionPolicy().IsDisplayPinningAllowed() {
		return
	}
	for sIdx := range panel.Sections {
		items := panel.Sections[sIdx].Items
		for iIdx := range items {
			items[iIdx] = b.bindItemDisplayTargeting(items[iIdx])
		}
	}
}

func (b *PrefsPanelBuilder) bindItemDisplayTargeting(item schema.ItemSchema) schema.ItemSchema {
	switch v := item.(type) {
	case schema.QueryListItem:
		if v.GetDisplays == nil {
			v.GetDisplays = b.plugin.GetDisplayOptions
		}
		if v.GetTargetMonitors == nil {
			v.GetTargetMonitors = b.plugin.cfg.GetQueryTargetMonitors
		}
		if v.SetTargetMonitors == nil {
			v.SetTargetMonitors = b.plugin.cfg.SetQueryTargetMonitors
		}
		return v
	case schema.DisplayTargetItem:
		if v.GetDisplays == nil {
			v.GetDisplays = b.plugin.GetDisplayOptions
		}
		return v
	case schema.HorizontalRowItem:
		copied := make([]schema.ItemSchema, len(v.Items))
		for i, sub := range v.Items {
			copied[i] = b.bindItemDisplayTargeting(sub)
		}
		v.Items = copied
		return v
	default:
		return item
	}
}

// ApplyEditionQuotaToPanel declaratively normalizes any schema.QueryListItem in panel
// for providerID according to cfg's active EditionPolicy.
// In Full Edition or for uncapped providers (e.g. Wikimedia, Favorites) it is a no-op.
// In Spice Lite for capped providers (e.g. LocalFolder, Wallhaven), it binds MaxActive,
// masks row Active flags against EffectiveActiveQueryIDs, and wires DisableQuery to
// DisableQuotaGroupQueries so multi-entry upgraded configs swap cleanly via Apply Changes.
func ApplyEditionQuotaToPanel(cfg *Config, providerID string, panel *schema.PanelSchema) {
	if cfg == nil || panel == nil {
		return
	}
	group, maxActive := cfg.GetEditionPolicy().QuotaGroup(providerID, nil)
	if maxActive <= 0 {
		return
	}
	for sIdx := range panel.Sections {
		items := panel.Sections[sIdx].Items
		for iIdx := range items {
			items[iIdx] = bindItemEditionQuota(cfg, items[iIdx], group, maxActive)
		}
	}
}

func bindItemEditionQuota(cfg *Config, item schema.ItemSchema, group string, maxActive int) schema.ItemSchema {
	switch v := item.(type) {
	case schema.QueryListItem:
		v.MaxActive = maxActive
		if origGet := v.GetQueries; origGet != nil {
			v.GetQueries = func() []schema.Query {
				rows := origGet()
				if !cfg.IsLiteEdition() {
					return rows
				}
				activeIDs := cfg.GetActiveQueryIDs()
				out := make([]schema.Query, len(rows))
				for i, r := range rows {
					r.Active = activeIDs[r.ID]
					out[i] = r
				}
				return out
			}
		}
		v.DisableQuery = func(_ string) error {
			cfg.DisableQuotaGroupQueries(group)
			return nil
		}
		return v
	case schema.HorizontalRowItem:
		copied := make([]schema.ItemSchema, len(v.Items))
		for i, sub := range v.Items {
			copied[i] = bindItemEditionQuota(cfg, sub, group, maxActive)
		}
		v.Items = copied
		return v
	default:
		return item
	}
}

func (b *PrefsPanelBuilder) createTitleFunc(p provider.ImageProvider) func() string {
	return func() string {
		title := p.Title()
		if title == "" {
			title = i18n.Tf("Image Sources ({{.Name}})", map[string]any{"Name": p.Name()}) + "..."
		}
		activeCount := 0

		col := curation.GetManager().GetCollection(p.ID())
		effectiveQueries := b.plugin.cfg.GetEffectiveQueries(b.plugin.providerTypeMap())
		if col != nil {
			// Curated museum provider: count effective active curated collection entries
			for _, entry := range col.Entries {
				settingKey := p.ID() + "_" + entry.Key
				isActive := false
				for _, q := range effectiveQueries {
					if q.Provider == p.ID() && q.URL == entry.Key {
						if q.Active {
							isActive = true
							break
						}
					}
				}
				if b.sm != nil && b.sm.HasPendingChange(settingKey) {
					isActive = !isActive
				}
				if isActive {
					activeCount++
				}
			}
		} else {
			// General query list provider (Wallhaven, Pexels, etc.)
			for _, q := range effectiveQueries {
				if q.Provider == p.ID() {
					isActive := q.Active
					if b.sm != nil && b.sm.HasPendingChange(q.ID) {
						isActive = !q.Active
					}
					if isActive {
						activeCount++
					}
				}
			}
		}

		if activeCount > 0 {
			if activeCount == 1 {
				return i18n.Tf("{{.Title}} (1 active)", map[string]any{"Title": title})
			}
			return i18n.Tf("{{.Title}} ({{.Count}} active)", map[string]any{"Title": title, "Count": activeCount})
		}
		return title
	}
}

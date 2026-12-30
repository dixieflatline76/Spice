package wallpaper

import (
	"image"
	"sort"
	"strings"
	"unicode"

	"github.com/dixieflatline76/Spice/v3/pkg/i18n"
	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/dixieflatline76/Spice/v3/pkg/ui/schema"
	"github.com/dixieflatline76/Spice/v3/pkg/ui/setting"
	utilLog "github.com/dixieflatline76/Spice/v3/util/log"
)

// actionBinder wires tray actions to a monitor ID.
//
// On per-screen tray platforms (live=true), the menu was built for the monitor
// under the cursor at build time, but the user may flick to another display and
// click before the rebuild lands. At click time the cursor is on the menu, which
// is on the display whose tray icon was clicked, so the live cursor monitor is
// the true target.
//
//	follow: stateless actions (Next, Prev, Shuffle, Tune, View on Web) retarget
//	        to the live monitor.
//	guard:  actions whose label reflects snapshot state (Pause/Resume,
//	        Add/Remove Favorite, Delete And Block) fail closed on mismatch and
//	        trigger an immediate rebuild instead of acting on the wrong image.
//
// When live=false both simply use the snapshot ID.
type actionBinder struct {
	wp   *Plugin
	id   int
	live bool
}

func (wp *Plugin) newActionBinder(id int, live bool) actionBinder {
	return actionBinder{wp: wp, id: id, live: live}
}

func (b actionBinder) follow(fn func(id int)) func() {
	return func() {
		if b.live {
			if cur, ok := b.wp.cursorMonitorID(); ok {
				fn(cur)
				return
			}
		}
		fn(b.id)
	}
}

func (b actionBinder) guard(fn func(id int)) func() {
	return func() {
		if b.live {
			if cur, ok := b.wp.cursorMonitorID(); ok && cur != b.id {
				utilLog.Printf("[Tray] Ignoring action for monitor %d: cursor is on monitor %d. Rebuilding menu.", b.id, cur)
				b.wp.activeTrayMonitorID.Store(int64(cur))
				if b.wp.manager != nil {
					b.wp.manager.RebuildTrayMenuImmediate()
				}
				return
			}
		}
		fn(b.id)
	}
}

const (
	// Cross-platform tray menu width bounds (in visual columns; CJK/fullwidth = 2, Latin = 1).
	// Floor 28 keeps compact single-monitor menus readable; ceiling 38 fits "Display 1 (Built-in Retina Display)"
	// (35) and long museum titles (32) while keeping root+submenu menus comfortable on macOS, Windows (150-175% DPI),
	// and Linux (GTK/Qt) screens.
	trayMenuMinWidthCols = 28
	trayMenuMaxWidthCols = 38
)

func runeVisualWidth(r rune) int {
	if unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) {
		return 0
	}
	if unicode.Is(unicode.Han, r) ||
		unicode.Is(unicode.Hiragana, r) ||
		unicode.Is(unicode.Katakana, r) ||
		unicode.Is(unicode.Hangul, r) ||
		(r >= 0x3000 && r <= 0x303F) ||
		(r >= 0xFF01 && r <= 0xFF60) ||
		(r >= 0xFFE0 && r <= 0xFFE6) {
		return 2
	}
	return 1
}

func menuVisualWidth(s string) int {
	w := 0
	for _, r := range s {
		w += runeVisualWidth(r)
	}
	return w
}

func truncateMenuLabel(s string, maxCols int) string {
	if maxCols <= 0 {
		return ""
	}
	if menuVisualWidth(s) <= maxCols {
		return s
	}
	if maxCols == 1 {
		return "…"
	}
	budget := maxCols - 1 // reserve 1 visual column for "…"
	var b strings.Builder
	used := 0
	for _, r := range s {
		rw := runeVisualWidth(r)
		if used+rw > budget {
			break
		}
		b.WriteRune(r)
		used += rw
	}
	return strings.TrimRight(b.String(), " ") + "…"
}

func truncateDisplayMenuLabel(s string, maxCols int) string {
	if menuVisualWidth(s) <= maxCols {
		return s
	}
	if strings.HasSuffix(s, ")") && maxCols >= 3 {
		inner := strings.TrimSuffix(s, ")")
		return truncateMenuLabel(inner, maxCols-1) + ")"
	}
	return truncateMenuLabel(s, maxCols)
}

func computeTrayMenuTargetCols(siblingLabels []string) int {
	maxW := 0
	for _, lbl := range siblingLabels {
		if w := menuVisualWidth(lbl); w > maxW {
			maxW = w
		}
	}
	if maxW < trayMenuMinWidthCols {
		return trayMenuMinWidthCols
	}
	if maxW > trayMenuMaxWidthCols {
		return trayMenuMaxWidthCols
	}
	return maxW
}

func formatAttributionLabel(rawAttribution string, attrType provider.AttributionType, targetCols int) string {
	attribution := SanitizeMenuString(rawAttribution)
	if attribution == "" {
		return i18n.T("By: Unknown")
	}
	key := "attribution_by"
	if attrType == provider.AttributionIn {
		key = "attribution_in"
	}
	// Measure prefix width with a 1-col sentinel so i18n.Tf's TrimSpace does not strip
	// a trailing space between the localized prefix and the attribution value (e.g. "By: ").
	prefixCols := menuVisualWidth(i18n.Tf(key, map[string]any{"Attribution": "x"})) - 1
	availCols := targetCols - prefixCols
	if availCols < 1 {
		availCols = 1
	}
	return i18n.Tf(key, map[string]any{"Attribution": truncateMenuLabel(attribution, availCols)})
}

// CreateTrayMenu creates the declarative schema for the tray menu.
// All monMu usage is confined to a fast snapshot at the top; the rest is lock-free.
func (wp *Plugin) CreateTrayMenu() *schema.MenuSchema {
	// Locked Focus Mode menu (mirrors LockTrayMenu during Tune Image): strip all
	// wallpaper/display actions so unavailable options cannot be clicked.
	if wp.IsFocusModeAllowed() && wp.IsFocusModeActive() {
		return &schema.MenuSchema{
			Items: []schema.MenuItemSchema{
				{
					Label:      i18n.T("Focus Mode Active"),
					IconName:   "focus.png",
					IsDisabled: true,
				},
				{
					Label: i18n.T("Exit Focus Mode"),
					Action: func() {
						_ = wp.SetFocusMode(false)
					},
				},
			},
		}
	}

	// ── Snapshot phase: read all needed monitor data under monMu ──
	type monSnap struct {
		id          int
		mon         Monitor
		mc          *MonitorController
		image       provider.Image
		initialized bool
		paused      bool
		displayName string
	}

	wp.monMu.RLock()
	snaps := make([]monSnap, 0, len(wp.Monitors))
	for id, mc := range wp.Monitors {
		mc.mu.RLock()
		s := monSnap{
			id:          id,
			mon:         mc.Monitor,
			mc:          mc,
			image:       mc.State.CurrentImage,
			initialized: mc.State.CurrentID != "" || mc.State.CurrentImage.ID != "",
			paused:      mc.State.Paused,
		}
		mc.mu.RUnlock()

		// Build display name while we have the monitor reference
		s.mon.ID = id
		s.displayName = truncateDisplayMenuLabel(s.mon.DisplayLabel(), trayMenuMaxWidthCols)

		snaps = append(snaps, s)
	}
	wp.monMu.RUnlock()
	// ── monMu released. Everything below is lock-free. ──

	sort.Slice(snaps, func(i, j int) bool { return snaps[i].id < snaps[j].id })

	var items []schema.MenuItemSchema

	// --- HELPER: Create Monitor Section Items ---
	createMonitorItems := func(snap monSnap, live bool, extraSiblings []string) []schema.MenuItemSchema {
		b := wp.newActionBinder(snap.id, live)
		currentImage := snap.image
		isInitialized := snap.initialized
		isPaused := snap.paused

		// Actions
		nextLabel := i18n.T("Next Wallpaper")
		prevLabel := i18n.T("Prev Wallpaper")
		nextItem := schema.MenuItemSchema{
			Label:    nextLabel,
			IconName: "next.png",
			Action:   b.follow(func(id int) { go wp.SetNextWallpaper(id, true) }),
		}
		prevItem := schema.MenuItemSchema{
			Label:    prevLabel,
			IconName: "prev.png",
			Action:   b.follow(func(id int) { go wp.SetPreviousWallpaper(id, true) }),
		}

		// Initial Labels with state awareness
		providerLabel := i18n.T("Source: Initializing...")
		artistLabel := i18n.T("By: Unknown")
		favoriteLabel := i18n.T("Add to Favorites")
		favoriteIcon := "favorite.png"
		pauseLabel := i18n.T("Pause Play")
		pauseIcon := "pause.png"
		deleteLabel := i18n.T("Delete And Block")
		shuffleLabel := i18n.T("Shuffle")
		tuneLabel := i18n.T("Tune Image")

		providerIcon := ""
		var providerIconBytes []byte
		attrType := provider.AttributionBy
		if isInitialized {
			providerLabel = i18n.Tf("Source: {{.Provider}}", map[string]any{"Provider": wp.GetProviderTitle(currentImage.Provider)})

			if p, exists := wp.providers[currentImage.Provider]; exists {
				attrType = p.GetAttributionType()
				if iconStr, ok := p.GetProviderIcon().(string); ok {
					providerIcon = iconStr
				} else if b, ok := p.GetProviderIcon().([]byte); ok {
					providerIconBytes = b
					providerIcon = currentImage.Provider
				} else {
					providerIcon = currentImage.Provider
				}
			}
			if effProv := currentImage.EffectiveProvider(); effProv != "" && effProv != currentImage.Provider {
				if pEff, exists := wp.providers[effProv]; exists {
					attrType = pEff.GetAttributionType()
				}
			}

			if currentImage.IsFavorited || currentImage.Provider == "Favorites" {
				favoriteLabel = i18n.T("Remove from Favorites")
				favoriteIcon = "unfavorite.png"
			}
		}

		if isPaused || wp.IsGateSuppressed() {
			pauseLabel = i18n.T("Resume Play")
			pauseIcon = "play.png"
		}

		showPause := wp.cfg.GetWallpaperChangeFrequency() != FrequencyNever
		showFavorite := false
		if q, exists := wp.cfg.GetQuery(FavoritesQueryID); exists && q.Active {
			showFavorite = true
		}
		showTune := wp.cfg.GetSmartFitMode() != SmartFitOff

		if isInitialized {
			siblings := make([]string, 0, len(extraSiblings)+8)
			siblings = append(siblings, extraSiblings...)
			siblings = append(siblings, nextLabel, prevLabel, shuffleLabel, providerLabel, deleteLabel)
			if showPause {
				siblings = append(siblings, pauseLabel)
			}
			if showFavorite {
				siblings = append(siblings, favoriteLabel)
			}
			if showTune {
				siblings = append(siblings, tuneLabel)
			}
			artistLabel = formatAttributionLabel(currentImage.Attribution, attrType, computeTrayMenuTargetCols(siblings))
		}

		pauseItem := schema.MenuItemSchema{
			Label:    pauseLabel,
			IconName: pauseIcon,
			Action: b.guard(func(id int) {
				wp.TogglePauseMonitorAction(id)
			}),
		}

		var providerAction func()
		if isInitialized {
			providerAction = b.follow(func(id int) {
				provName := currentImage.Provider
				wp.monMu.RLock()
				mc, ok := wp.Monitors[id]
				wp.monMu.RUnlock()
				if ok && mc != nil {
					mc.mu.RLock()
					if mc.State != nil && mc.State.CurrentImage.Provider != "" {
						provName = mc.State.CurrentImage.Provider
					}
					mc.mu.RUnlock()
				}
				wp.focusProviderName = provName
				wp.manager.OpenPreferences("Wallpaper")
			})
		}

		providerMenuItem := schema.MenuItemSchema{
			Label:     providerLabel,
			IconName:  providerIcon,
			IconBytes: providerIconBytes,
			Action:    providerAction,
		}

		artistMenuItem := schema.MenuItemSchema{
			Label:    artistLabel,
			IconName: "view.png",
			Action: b.follow(func(id int) {
				go wp.ViewCurrentImageOnWeb(id)
			}),
		}

		deleteItem := schema.MenuItemSchema{
			Label:    deleteLabel,
			IconName: "delete.png",
			Action: b.guard(func(id int) {
				go wp.DeleteCurrentImage(id)
			}),
		}

		shuffleItem := schema.MenuItemSchema{
			Label:    shuffleLabel,
			IconName: "shuffle.png",
			Action: b.follow(func(id int) {
				go wp.TriggerShuffle(id)
			}),
		}

		res := []schema.MenuItemSchema{
			nextItem,
			prevItem,
		}
		if showPause {
			res = append(res, pauseItem)
		}
		res = append(res, shuffleItem)
		res = append(res, schema.MenuItemSchema{IsSeparator: true})
		res = append(res, providerMenuItem)
		res = append(res, artistMenuItem)
		if showFavorite {
			res = append(res, schema.MenuItemSchema{
				Label:    favoriteLabel,
				IconName: favoriteIcon,
				Action: b.guard(func(id int) {
					go wp.TriggerFavorite(id)
				}),
			})
		}
		if showTune {
			anchorItem := schema.MenuItemSchema{
				Label:    tuneLabel,
				IconName: "anchor.png",
				Action: b.follow(func(id int) {
					wp.showTuneImagePopup(id)
				}),
			}
			res = append(res, anchorItem)
		}
		res = append(res, deleteItem)

		return res
	}

	if len(snaps) == 0 {
		return &schema.MenuSchema{Items: items}
	}

	monitors := make([]Monitor, len(snaps))
	byID := make(map[int]monSnap, len(snaps))
	for i, s := range snaps {
		monitors[i] = s.mon
		byID[s.id] = s
	}

	perScreen := wp.hasPerScreenTray()
	rootID, submenuMonitors := PlanTrayMonitors(monitors, perScreen, int(wp.activeTrayMonitorID.Load()))
	allDisplaysLabel := i18n.T("All Displays")
	askChilliLabel := i18n.T("Ask Chilli...")
	enterFocusLabel := i18n.T("Enter Focus Mode")

	if root, ok := byID[rootID]; ok {
		var rootExtraSiblings []string
		if len(snaps) > 1 {
			rootExtraSiblings = append(rootExtraSiblings, root.displayName, allDisplaysLabel)
			for _, m := range submenuMonitors {
				if subSnap, exists := byID[m.ID]; exists {
					rootExtraSiblings = append(rootExtraSiblings, subSnap.displayName)
				}
			}
			items = append(items, schema.MenuItemSchema{
				Label:      root.displayName,
				IconName:   "display.png",
				IsDisabled: true,
			})
		}
		if wp.IsAskChilliAllowed() {
			rootExtraSiblings = append(rootExtraSiblings, askChilliLabel)
		}
		if wp.IsFocusModeAllowed() {
			rootExtraSiblings = append(rootExtraSiblings, enterFocusLabel)
		}
		items = append(items, createMonitorItems(root, perScreen, rootExtraSiblings)...)
	}

	if len(snaps) > 1 {
		items = append(items, schema.MenuItemSchema{IsSeparator: true})
		for _, m := range submenuMonitors {
			snap, ok := byID[m.ID]
			if !ok {
				continue
			}
			items = append(items, schema.MenuItemSchema{
				Label:    snap.displayName,
				IconName: "display.png",
				SubMenu: &schema.MenuSchema{
					Label: snap.displayName,
					Items: createMonitorItems(snap, false, nil),
				},
			})
		}

		allPaused := true
		for _, s := range snaps {
			if !s.paused {
				allPaused = false
				break
			}
		}
		allPauseLabel := i18n.T("Pause Play")
		allPauseIcon := "pause.png"
		if allPaused || wp.IsGateSuppressed() {
			allPauseLabel = i18n.T("Resume Play")
			allPauseIcon = "play.png"
		}

		allDisplaysItems := []schema.MenuItemSchema{
			{
				Label:    i18n.T("Next Wallpaper"),
				IconName: "next.png",
				Action:   func() { go wp.SetNextWallpaper(-1, true) },
			},
			{
				Label:    i18n.T("Prev Wallpaper"),
				IconName: "prev.png",
				Action:   func() { go wp.SetPreviousWallpaper(-1, true) },
			},
		}
		if wp.cfg.GetWallpaperChangeFrequency() != FrequencyNever {
			allDisplaysItems = append(allDisplaysItems, schema.MenuItemSchema{
				Label:    allPauseLabel,
				IconName: allPauseIcon,
				Action:   func() { wp.TogglePauseMonitorAction(-1) },
			})
		}
		allDisplaysItems = append(allDisplaysItems, schema.MenuItemSchema{
			Label:    i18n.T("Shuffle"),
			IconName: "shuffle.png",
			Action:   func() { go wp.TriggerShuffle(-1) },
		})

		items = append(items, schema.MenuItemSchema{
			Label:    allDisplaysLabel,
			IconName: "display.png",
			SubMenu: &schema.MenuSchema{
				Label: allDisplaysLabel,
				Items: allDisplaysItems,
			},
		})
	}

	if wp.IsAskChilliAllowed() || wp.IsFocusModeAllowed() {
		if len(items) > 0 {
			items = append(items, schema.MenuItemSchema{IsSeparator: true})
		}
		if wp.IsAskChilliAllowed() {
			var spawnBounds image.Rectangle
			if rootSnap, ok := byID[rootID]; ok {
				spawnBounds = rootSnap.mon.Bounds
			}
			items = append(items, schema.MenuItemSchema{
				Label:    askChilliLabel,
				IconName: "chilli.png",
				Action: func() {
					wp.TriggerAskChilli(-1, spawnBounds)
				},
			})
		}
		if wp.IsFocusModeAllowed() {
			items = append(items, schema.MenuItemSchema{
				Label:    enterFocusLabel,
				IconName: "focus.png",
				Action: func() {
					_ = wp.SetFocusMode(true)
				},
			})
		}
	}

	utilLog.Debugf("Finished Generating Tray Menu Schema for %d monitors.", len(snaps))
	return &schema.MenuSchema{
		Items: items,
	}
}

// CreatePrefsSchema creates a declarative preferences tabs schema for wallpaper settings.
func (wp *Plugin) CreatePrefsSchema(sm setting.SettingsManager) *schema.TabsSchema {
	builder := NewPrefsPanelBuilder(wp, sm)

	// Register the wallpaper refresh function
	sm.RegisterRefreshFunc(wp.RefreshImagesAndPulse)

	return builder.BuildPrefsTabsSchema()
}

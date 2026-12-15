package ui

import (
	"image/color"
	"net/url"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"
	"github.com/dixieflatline76/Spice/v3/config"
	"github.com/dixieflatline76/Spice/v3/pkg/i18n"
)

const firstLaunchLiteNoticePrefKey = "lite_notice_shown_v3"

// claimFirstLaunchLiteNotice atomically claims and marks the one-time Spice Lite welcome
// notice when running a Lite build for the first time. Full builds always return false.
func claimFirstLaunchLiteNotice(isLite bool, prefs fyne.Preferences) bool {
	if !isLite || prefs == nil {
		return false
	}
	if prefs.Bool(firstLaunchLiteNoticePrefKey) {
		return false
	}
	prefs.SetBool(firstLaunchLiteNoticePrefKey, true)
	return true
}

func showFirstLaunchLiteNotice(isLite bool, prefs fyne.Preferences, parent fyne.Window, openURL func(*url.URL) error) (bool, func(bool)) {
	if parent == nil || !claimFirstLaunchLiteNotice(isLite, prefs) {
		return false, nil
	}
	body := widget.NewLabel(i18n.T("Spice Lite includes unlimited Wikimedia Commons, unlimited Favorites, 1 active wallhaven search, 1 active museum collection, and 1 local folder. Upgrade to Spice Full Edition for all 6 museums simultaneously, multiple wallhaven searches and local folders, Google Photos, Pexels, wallhaven account sync, and per-display source pinning."))
	body.Wrapping = fyne.TextWrapWord

	onAction := func(upgrade bool) {
		if !upgrade || openURL == nil {
			return
		}
		if u, err := url.Parse(config.StoreUpgradeURL()); err == nil && u != nil {
			_ = openURL(u)
		}
	}

	d := dialog.NewCustomConfirm(
		i18n.T("Welcome to Spice Lite"),
		i18n.T("Get Spice Full Edition"),
		i18n.T("Continue with Lite"),
		body,
		onAction,
		parent,
	)
	d.Resize(fyne.NewSize(460, 240))
	d.Show()
	return true, onAction
}

func (sa *SpiceApp) maybeShowFirstLaunchLiteNotice(parent fyne.Window) {
	if sa == nil {
		return
	}
	showFirstLaunchLiteNotice(config.IsLite(), sa.Preferences(), parent, sa.OpenURL)
}

func newSplashOverlayText(text string) *canvas.Text {
	lbl := canvas.NewText(text, color.RGBA{100, 50, 0, 200})
	lbl.TextSize = 18
	lbl.TextStyle = fyne.TextStyle{Bold: true}
	lbl.Alignment = fyne.TextAlignTrailing
	return lbl
}

// buildSplashOverlay renders the bottom-right version string on all editions and
// adds a matching top-right "Lite" badge on Spice Lite builds.
func buildSplashOverlay(version string, isLite bool) *fyne.Container {
	versionLabel := newSplashOverlayText(version)
	var topOverlay fyne.CanvasObject
	if isLite {
		topOverlay = newSplashOverlayText("Lite")
	}
	return container.NewPadded(container.NewBorder(topOverlay, versionLabel, nil, nil))
}

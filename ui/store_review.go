package ui

import (
	"net/url"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver"
	"github.com/dixieflatline76/Spice/v2/config"
	"github.com/dixieflatline76/Spice/v2/pkg/ui"
	utilLog "github.com/dixieflatline76/Spice/v2/util/log"
)

const defaultStoreReviewSettleDelay = 1200 * time.Millisecond

type storeReviewHooks struct {
	isStoreDistribution func() bool
	settleDelay         time.Duration
	extractHandle       func() uintptr
	requestNative       func(nativeWindowHandle uintptr) (bool, error)
	appVersion          string
}

// scheduleStoreReviewForWindow schedules a polite, non-blocking check for the native OS
// App Store / Microsoft Store in-app rating sheet while win remains open in the foreground.
func (sa *SpiceApp) scheduleStoreReviewForWindow(win fyne.Window, isWindowOpen func() bool) {
	if sa == nil || win == nil || !config.IsStoreDistribution() {
		return
	}
	hooks := storeReviewHooks{
		isStoreDistribution: config.IsStoreDistribution,
		settleDelay:         defaultStoreReviewSettleDelay,
		extractHandle: func() uintptr {
			return sa.extractNativeWindowHandle(win)
		},
		requestNative: platformRequestInAppStoreReview,
		appVersion:    config.AppVersion,
	}
	go sa.runStoreReviewCheckWithHooks(isWindowOpen, hooks)
}

func (sa *SpiceApp) runStoreReviewCheckWithHooks(isWindowOpen func() bool, hooks storeReviewHooks) {
	if sa == nil || hooks.isStoreDistribution == nil || !hooks.isStoreDistribution() {
		return
	}
	if hooks.settleDelay > 0 {
		time.Sleep(hooks.settleDelay)
	}
	if isWindowOpen != nil && !isWindowOpen() {
		return
	}

	var handle uintptr
	if hooks.extractHandle != nil {
		handle = hooks.extractHandle()
	}
	if handle == 0 {
		return
	}
	if isWindowOpen != nil && !isWindowOpen() {
		return
	}

	advisor := sa.findStoreRatingAdvisor()
	if advisor == nil {
		return
	}

	now := time.Now()
	if !advisor.ClaimStoreRatingPrompt(hooks.appVersion, now) {
		return
	}

	var shownOrDismissed bool
	if hooks.requestNative != nil {
		var err error
		shownOrDismissed, err = hooks.requestNative(handle)
		if err != nil {
			utilLog.Debugf("[StoreReview] Native in-app review request returned transient error: %v", err)
		}
	}
	advisor.CompleteStoreRatingPrompt(hooks.appVersion, time.Now(), shownOrDismissed)
}

func (sa *SpiceApp) findStoreRatingAdvisor() ui.StoreRatingAdvisor {
	if sa == nil {
		return nil
	}
	for _, p := range sa.plugins {
		if advisor, ok := p.(ui.StoreRatingAdvisor); ok {
			return advisor
		}
	}
	return nil
}

func (sa *SpiceApp) extractNativeWindowHandle(win fyne.Window) uintptr {
	if sa == nil || win == nil {
		return 0
	}
	nw, ok := win.(driver.NativeWindow)
	if !ok {
		return 0
	}

	readCtx := func() uintptr {
		var h uintptr
		nw.RunNative(func(ctx any) {
			switch c := ctx.(type) {
			case driver.WindowsWindowContext:
				h = c.HWND
			case driver.MacWindowContext:
				h = c.NSWindow
			}
		})
		return h
	}

	if sa.App == nil {
		return readCtx()
	}

	done := make(chan uintptr, 1)
	fyne.Do(func() {
		done <- readCtx()
	})
	select {
	case h := <-done:
		return h
	case <-time.After(1 * time.Second):
		return 0
	}
}

// openManualStoreReview opens the official Store review composer when the user clicks "Rate Spice"
// in the system tray menu and marks the current version series as prompted.
func (sa *SpiceApp) openManualStoreReview() {
	if sa == nil || !config.IsStoreDistribution() {
		return
	}
	sa.openManualStoreReviewWith(storeManualReviewURI, config.AppVersion, sa.OpenURL)
}

func (sa *SpiceApp) openManualStoreReviewWith(rawURI string, appVersion string, opener func(*url.URL) error) {
	if sa == nil || rawURI == "" {
		return
	}
	u, err := url.Parse(rawURI)
	if err != nil || u == nil {
		return
	}
	if advisor := sa.findStoreRatingAdvisor(); advisor != nil {
		advisor.CompleteStoreRatingPrompt(appVersion, time.Now(), true)
	}
	if opener != nil {
		if err := opener(u); err != nil {
			utilLog.Printf("[StoreReview] Failed to open Store review URI %s: %v", rawURI, err)
		}
	}
}

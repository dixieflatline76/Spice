package ui

import (
	"errors"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver"
	"fyne.io/fyne/v2/test"
	"github.com/dixieflatline76/Spice/v2/asset"
	"github.com/dixieflatline76/Spice/v2/config"
	"github.com/dixieflatline76/Spice/v2/pkg/i18n"
	"github.com/dixieflatline76/Spice/v2/pkg/ui"
	"github.com/dixieflatline76/Spice/v2/pkg/ui/schema"
	"github.com/dixieflatline76/Spice/v2/pkg/ui/setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeNativeWindow struct {
	fyne.Window
	nativeCtx any
}

func (f *fakeNativeWindow) RunNative(fn func(context any)) {
	fn(f.nativeCtx)
}

type stubRatingAdvisorPlugin struct {
	mu               sync.Mutex
	allowClaim       bool
	claimCount       int
	completeCount    int
	lastShownOutcome bool
	lastVersion      string
}

func (s *stubRatingAdvisorPlugin) ID() string                         { return "StubAdvisor" }
func (s *stubRatingAdvisorPlugin) Name() string                       { return "StubAdvisor" }
func (s *stubRatingAdvisorPlugin) Activate()                          {}
func (s *stubRatingAdvisorPlugin) Deactivate()                        {}
func (s *stubRatingAdvisorPlugin) CreateTrayMenu() *schema.MenuSchema { return nil }
func (s *stubRatingAdvisorPlugin) CreatePrefsSchema(setting.SettingsManager) *schema.TabsSchema {
	return nil
}
func (s *stubRatingAdvisorPlugin) Init(ui.PluginManager) {}

func (s *stubRatingAdvisorPlugin) ClaimStoreRatingPrompt(appVersion string, _ time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.claimCount++
	s.lastVersion = appVersion
	if !s.allowClaim {
		return false
	}
	s.allowClaim = false // mirror atomic reservation
	return true
}

func (s *stubRatingAdvisorPlugin) CompleteStoreRatingPrompt(appVersion string, _ time.Time, shownOrDismissed bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.completeCount++
	s.lastVersion = appVersion
	s.lastShownOutcome = shownOrDismissed
}

func TestStoreReviewOrchestrator_SkipsNonStoreAndClosedWindows(t *testing.T) {
	advisor := &stubRatingAdvisorPlugin{allowClaim: true}
	sa := &SpiceApp{plugins: []ui.Plugin{advisor}}

	var nativeCalls atomic.Int32
	orch := storeReviewHooks{
		isStoreDistribution: func() bool { return false },
		settleDelay:         1 * time.Millisecond,
		extractHandle:       func() uintptr { return 0x1234 },
		requestNative: func(h uintptr) (bool, error) {
			nativeCalls.Add(1)
			return true, nil
		},
		appVersion: "v2.9.0",
	}

	// 1. Non-store build must be a complete no-op.
	sa.runStoreReviewCheckWithHooks(func() bool { return true }, orch)
	assert.Equal(t, int32(0), nativeCalls.Load())
	assert.Equal(t, 0, advisor.claimCount)

	// 2. Store build where window closes before settle completes must NOT claim or burn quota.
	orch.isStoreDistribution = func() bool { return true }
	sa.runStoreReviewCheckWithHooks(func() bool { return false }, orch)
	assert.Equal(t, int32(0), nativeCalls.Load())
	assert.Equal(t, 0, advisor.claimCount)
}

func TestStoreReviewOrchestrator_ForwardsShownAndTransientFailureOutcomes(t *testing.T) {
	t.Run("transient native failure preserves version eligibility", func(t *testing.T) {
		advisor := &stubRatingAdvisorPlugin{allowClaim: true}
		sa := &SpiceApp{plugins: []ui.Plugin{advisor}}

		var gotHandle uintptr
		orch := storeReviewHooks{
			isStoreDistribution: func() bool { return true },
			settleDelay:         1 * time.Millisecond,
			extractHandle:       func() uintptr { return 0xCAFE },
			requestNative: func(h uintptr) (bool, error) {
				gotHandle = h
				return false, errors.New("offline")
			},
			appVersion: "v2.9.0",
		}

		sa.runStoreReviewCheckWithHooks(func() bool { return true }, orch)
		assert.Equal(t, uintptr(0xCAFE), gotHandle)
		assert.Equal(t, 1, advisor.claimCount)
		assert.Equal(t, 1, advisor.completeCount)
		assert.False(t, advisor.lastShownOutcome)
	})

	t.Run("shown or dismissed marks version completed", func(t *testing.T) {
		advisor := &stubRatingAdvisorPlugin{allowClaim: true}
		sa := &SpiceApp{plugins: []ui.Plugin{advisor}}

		orch := storeReviewHooks{
			isStoreDistribution: func() bool { return true },
			settleDelay:         1 * time.Millisecond,
			extractHandle:       func() uintptr { return 0xBEEF },
			requestNative: func(h uintptr) (bool, error) {
				return true, nil
			},
			appVersion: "v2.9.0",
		}

		sa.runStoreReviewCheckWithHooks(func() bool { return true }, orch)
		assert.Equal(t, 1, advisor.claimCount)
		assert.Equal(t, 1, advisor.completeCount)
		assert.True(t, advisor.lastShownOutcome)
		assert.Equal(t, "v2.9.0", advisor.lastVersion)
	})
}

func TestManualStoreReview_MarksPromptedAndOpensReviewURI(t *testing.T) {
	advisor := &stubRatingAdvisorPlugin{allowClaim: true}
	sa := &SpiceApp{plugins: []ui.Plugin{advisor}}

	var opened string
	sa.openManualStoreReviewWith("ms-windows-store://review/?ProductId=9NPBQ3C91WPF", "v2.9.0", func(u *url.URL) error {
		opened = u.String()
		return nil
	})

	require.Equal(t, "ms-windows-store://review/?ProductId=9NPBQ3C91WPF", opened)
	assert.Equal(t, 1, advisor.completeCount)
	assert.True(t, advisor.lastShownOutcome)
}

func TestTrayMenu_StoreRatingItemMatchesDistributionTag(t *testing.T) {
	am := asset.NewManager()
	rateIcon, err := am.GetIcon("rate.png")
	require.NoError(t, err, "embedded rate.png icon must exist")
	require.NotNil(t, rateIcon)

	spy := newSpyDesktopApp(t)
	sa := &SpiceApp{
		App:      spy,
		assetMgr: am,
		os:       &spyOS{},
	}
	sa.CreateTrayMenu()
	require.NotEmpty(t, spy.menus)

	rateLabel := i18n.T("Rate Spice")
	var matchedItem *fyne.MenuItem
	for _, item := range spy.menus[len(spy.menus)-1].Items {
		if item != nil && item.Label == rateLabel {
			matchedItem = item
			break
		}
	}
	if config.IsStoreDistribution() {
		require.NotNil(t, matchedItem, "Rate Spice tray item must exist on Store builds")
		require.NotNil(t, matchedItem.Icon)
		assert.Equal(t, "rate.png", matchedItem.Icon.Name(), "Rate Spice must use distinct rate.png star icon")
	} else {
		assert.Nil(t, matchedItem, "Rate Spice tray item must be omitted on non-Store builds")
	}
}

func TestStoreReview_ExtractNativeWindowHandleAndEdgeGuards(t *testing.T) {
	spy := newSpyDesktopApp(t)
	baseWin := test.NewWindow(nil)
	defer baseWin.Close()

	saWithApp := &SpiceApp{App: spy}
	saBare := &SpiceApp{}

	// Nil & non-NativeWindow guards
	var nilSA *SpiceApp
	assert.Zero(t, nilSA.extractNativeWindowHandle(baseWin))
	assert.Nil(t, nilSA.findStoreRatingAdvisor())
	nilSA.scheduleStoreReviewForWindow(baseWin, nil)
	nilSA.openManualStoreReview()
	assert.Zero(t, saWithApp.extractNativeWindowHandle(nil))
	assert.Zero(t, saWithApp.extractNativeWindowHandle(baseWin))

	// Windows HWND extraction via fyne.Do and bare fallback
	winWin := &fakeNativeWindow{Window: baseWin, nativeCtx: driver.WindowsWindowContext{HWND: 0xABCD}}
	assert.Equal(t, uintptr(0xABCD), saWithApp.extractNativeWindowHandle(winWin))
	assert.Equal(t, uintptr(0xABCD), saBare.extractNativeWindowHandle(winWin))

	// macOS NSWindow extraction
	macWin := &fakeNativeWindow{Window: baseWin, nativeCtx: driver.MacWindowContext{NSWindow: 0x7788}}
	assert.Equal(t, uintptr(0x7788), saWithApp.extractNativeWindowHandle(macWin))

	// Zero handle, closed-after-extract, no-advisor, and advisor-declined guards
	hooksZeroHandle := storeReviewHooks{
		isStoreDistribution: func() bool { return true },
		extractHandle:       func() uintptr { return 0 },
	}
	saBare.runStoreReviewCheckWithHooks(func() bool { return true }, hooksZeroHandle)

	calls := 0
	hooksClosedMidway := storeReviewHooks{
		isStoreDistribution: func() bool { return true },
		extractHandle:       func() uintptr { return 0x1111 },
	}
	saBare.runStoreReviewCheckWithHooks(func() bool {
		calls++
		return calls == 1
	}, hooksClosedMidway)

	// No advisor plugin registered
	saBare.runStoreReviewCheckWithHooks(func() bool { return true }, storeReviewHooks{
		isStoreDistribution: func() bool { return true },
		extractHandle:       func() uintptr { return 0x1111 },
	})

	// Advisor declines claim
	declining := &stubRatingAdvisorPlugin{allowClaim: false}
	saDecline := &SpiceApp{plugins: []ui.Plugin{declining}}
	saDecline.runStoreReviewCheckWithHooks(func() bool { return true }, storeReviewHooks{
		isStoreDistribution: func() bool { return true },
		extractHandle:       func() uintptr { return 0x1111 },
	})
	assert.Equal(t, 1, declining.claimCount)
	assert.Equal(t, 0, declining.completeCount)

	// Manual store review edge cases (empty URI, bad URI, opener error, scheduleStoreReviewForWindow guard)
	saDecline.openManualStoreReviewWith("", "v2.9.0", nil)
	saDecline.openManualStoreReviewWith("://bad-url", "v2.9.0", nil)
	saDecline.openManualStoreReviewWith("ms-windows-store://review/?ProductId=9NPBQ3C91WPF", "v2.9.0", func(*url.URL) error {
		return errors.New("launch failed")
	})
	assert.Equal(t, 1, declining.completeCount)

	saWithApp.scheduleStoreReviewForWindow(nil, nil)
	saWithApp.openManualStoreReview()
	_, _ = platformRequestInAppStoreReview(0)
}

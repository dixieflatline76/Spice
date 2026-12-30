package wallpaper

import (
	"context"
	"image"
	"testing"
	"time"

	"github.com/dixieflatline76/Spice/v3/pkg/askchilli"
	"github.com/dixieflatline76/Spice/v3/pkg/i18n"
	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	pkgui "github.com/dixieflatline76/Spice/v3/pkg/ui"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

type askChilliStubFavoriter struct{ favs map[string]bool }

func (f *askChilliStubFavoriter) IsFavorited(img provider.Image) bool { return f.favs[img.ID] }
func (f *askChilliStubFavoriter) AddFavorite(img provider.Image) error {
	f.favs[img.ID] = true
	return nil
}
func (f *askChilliStubFavoriter) RemoveFavorite(img provider.Image) error {
	delete(f.favs, img.ID)
	return nil
}
func (f *askChilliStubFavoriter) GetSourceQueryID() string { return FavoritesQueryID }

func TestAskChilli_HeadlessLifecycleAndExecution(t *testing.T) {
	i18n.SetLanguage("en")
	t.Cleanup(func() { i18n.SetLanguage("") })

	monitors := []Monitor{
		{ID: 0, Name: "Dell 4K", Primary: true, Rect: image.Rect(0, 0, 800, 400), Bounds: image.Rect(0, 0, 800, 400)},
		{ID: 1, Name: "LG Vertical", Primary: false, Rect: image.Rect(0, 0, 320, 560), Bounds: image.Rect(800, 0, 1120, 560)},
	}
	wp, store, cfg, _, _, srv := newOneShotTestHarness(t, monitors)
	wp.askChilliCache = t.TempDir()
	mockMgr := &MockPluginManager{}
	mockMgr.On("NotifyUser", mock.Anything, mock.Anything).Return().Maybe()
	mockMgr.On("RefreshTrayMenu").Return().Maybe()
	mockMgr.On("RebuildTrayMenu").Return().Maybe()
	mockMgr.On("OpenPreferences", mock.Anything).Return().Maybe()
	mockMgr.On("OpenURL", mock.Anything).Return(nil).Maybe()
	wp.manager = mockMgr
	wp.favoriter = &askChilliStubFavoriter{favs: make(map[string]bool)}

	artProv := newOneShotSearchProvider("ArtInstituteChicago", "Art Institute of Chicago", "artic",
		map[provider.QueryStyle]int{provider.QueryStyleClassicArt: 100},
		func(_ context.Context, _ string, _ int) ([]provider.Image, error) {
			return []provider.Image{
				{ID: "ArtInstituteChicago_101", Path: srv.URL + "/port.jpg", Width: 400, Height: 640, Provider: "ArtInstituteChicago", Title: "Nighthawks"},
				{ID: "ArtInstituteChicago_102", Path: srv.URL + "/wide.jpg", Width: 1200, Height: 500, Provider: "ArtInstituteChicago", Title: "Water Lilies"},
			}, nil
		})
	whProv := newOneShotSearchProvider("Wallhaven", "Wallhaven", "wallhaven",
		map[provider.QueryStyle]int{provider.QueryStyleAuto: 80, provider.QueryStyleDigitalArt: 100, provider.QueryStylePhoto: 60},
		func(_ context.Context, _ string, _ int) ([]provider.Image, error) {
			return []provider.Image{
				{ID: "Wallhaven_201", Path: srv.URL + "/wide.jpg", Width: 1200, Height: 500, Provider: "Wallhaven", Title: "Cyberpunk"},
			}, nil
		})
	wp.providers["ArtInstituteChicago"] = artProv
	wp.providers["Wallhaven"] = whProv

	seedImg := provider.Image{
		ID:       "Wallhaven_seed",
		Provider: "Wallhaven",
		Path:     srv.URL + "/wide.jpg",
		ViewURL:  "https://wallhaven.cc/w/seed",
		Width:    1200,
		Height:   500,
	}
	assert.True(t, store.Add(seedImg))
	wp.Monitors[0].mu.Lock()
	wp.Monitors[0].State.CurrentID = seedImg.ID
	wp.Monitors[0].State.CurrentImage = seedImg
	wp.Monitors[0].mu.Unlock()
	wp.Monitors[1].mu.Lock()
	wp.Monitors[1].State.CurrentID = seedImg.ID
	wp.Monitors[1].State.CurrentImage = seedImg
	wp.Monitors[1].mu.Unlock()

	// 1. Edition gate & nil safety
	var nilWP *Plugin
	assert.False(t, nilWP.IsAskChilliAllowed())
	_, err := nilWP.AskChilliEngine()
	assert.ErrorIs(t, err, ErrEditionLimit)
	nilWP.WarmAskChilliSemantic()
	nilWP.closeAskChilliEngine()
	assert.Empty(t, nilWP.BuildAskChilliContext(-1).Displays)

	assert.True(t, wp.IsAskChilliAllowed())
	eng, err := wp.AskChilliEngine()
	require.NoError(t, err)
	eng2, err := wp.AskChilliEngine()
	require.NoError(t, err)
	assert.Same(t, eng, eng2)

	// 2. BuildAskChilliContext snapshots displays (portrait detection + locale!) and dynamic providers
	pCtx := wp.BuildAskChilliContext(-1)
	assert.Equal(t, "en", pCtx.Language)
	require.Len(t, pCtx.Displays, 2)
	assert.True(t, pCtx.Displays[0].Primary)
	assert.False(t, pCtx.Displays[0].Portrait)
	assert.True(t, pCtx.Displays[1].Portrait)
	assert.Len(t, pCtx.Providers, 2)

	// 3. One-shot ShowWallpaperNow via natural language (does not mutate Config.Queries)
	initialQueries := len(cfg.GetQueries())
	fastShow := eng.ParseFast("show water lilies from artic on display 2", false, pCtx)
	summary, err := wp.ExecuteAskChilliPlan(context.Background(), fastShow)
	require.NoError(t, err)
	assert.Contains(t, summary, "water lilies")
	assert.Equal(t, initialQueries, len(cfg.GetQueries()))

	// 4. Persistent AddWallpaperQuery with exclusions
	fastAdd := eng.ParseFast("add misty pine forest without people on display 1", false, pCtx)
	summary, err = wp.ExecuteAskChilliPlan(context.Background(), fastAdd)
	require.NoError(t, err)
	assert.Contains(t, summary, "Added")
	assert.Greater(t, len(cfg.GetQueries()), initialQueries)

	// 5. Compound control command ("pause display 1 and next on display 2")
	fastCompound := eng.ParseFast("pause display 1 and next on display 2", false, pCtx)
	require.Len(t, fastCompound.Clauses, 2)
	summary, err = wp.ExecuteAskChilliPlan(context.Background(), fastCompound)
	require.NoError(t, err)
	assert.Contains(t, summary, "Paused")
	assert.Contains(t, summary, "Next")

	// 6. Exercise all remaining control actions cleanly
	controlInputs := []string{
		"resume display 1",
		"previous wallpaper on display 1",
		"shuffle all displays",
		"add to favorites on display 1",
		"remove favorite on display 1",
		"turn on frame on display 1",
		"crop top left on display 1",
		"turn off frame on display 1",
		"block this wallpaper on display 1",
		"open preferences",
		"open this wallpaper in browser on display 1",
		"enter focus mode",
		"exit focus mode",
	}
	for _, in := range controlInputs {
		curCtx := wp.BuildAskChilliContext(-1)
		plan := eng.ParseFast(in, false, curCtx)
		require.True(t, plan.Executable(), "input=%q err=%q", in, plan.Error)
		_, execErr := wp.ExecuteAskChilliPlan(context.Background(), plan)
		require.NoError(t, execErr, "input=%q", in)
	}

	// 7. Validation, cancellation, unknown action, and Lite edition rejection
	_, err = wp.ExecuteAskChilliPlan(context.Background(), askchilli.CommandPlan{})
	assert.Error(t, err)
	_, err = wp.ExecuteAskChilliPlan(context.Background(), askchilli.CommandPlan{Error: "bad input"})
	assert.Error(t, err)
	_, err = wp.ExecuteAskChilliPlan(context.Background(), askchilli.CommandPlan{
		Clauses: []askchilli.ParsedClause{{Action: askchilli.ActionKind("bogus")}},
	})
	assert.Error(t, err)

	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = wp.ExecuteAskChilliPlan(cctx, eng.ParseFast("next wallpaper", false, pCtx))
	assert.ErrorIs(t, err, context.Canceled)

	liteWP := &Plugin{cfg: newConfig(NewMockPreferences(), EditionPolicy{Lite: true})}
	assert.False(t, liteWP.IsAskChilliAllowed())
	_, err = liteWP.ExecuteAskChilliPlan(context.Background(), eng.ParseFast("next wallpaper", false, pCtx))
	assert.ErrorIs(t, err, ErrEditionLimit)

	// 8. Cover All-Displays per-monitor iteration & empty-monitor fallback in forEachClauseMonitor.
	var visited []int
	require.NoError(t, wp.forEachClauseMonitor(nil, false, func(mid int) error {
		visited = append(visited, mid)
		return nil
	}))
	assert.Equal(t, []int{0, 1}, visited)
	assert.Error(t, wp.forEachClauseMonitor(nil, false, func(mid int) error {
		assert.Equal(t, 0, mid)
		return assert.AnError
	}))
	emptyWP := &Plugin{}
	assert.Error(t, emptyWP.forEachClauseMonitor(nil, false, func(mid int) error {
		assert.Equal(t, 0, mid)
		return assert.AnError
	}))
	for _, failClause := range []askchilli.ParsedClause{
		{Action: askchilli.ActionShowNow, Query: "x", Provider: "nonexistent"},
		{Action: askchilli.ActionAddQuery, Query: "x", Provider: "nonexistent"},
		{Action: askchilli.ActionNext, Displays: []int{9}},
		{Action: askchilli.ActionPrev, Displays: []int{9}},
		{Action: askchilli.ActionShuffle, Displays: []int{9}},
		{Action: askchilli.ActionPause, Displays: []int{9}},
		{Action: askchilli.ActionResume, Displays: []int{9}},
		{Action: askchilli.ActionFavoriteAdd, Displays: []int{9}},
		{Action: askchilli.ActionFavoriteRemove, Displays: []int{9}},
		{Action: askchilli.ActionBlock, Displays: []int{9}},
		{Action: askchilli.ActionFrameOn, Displays: []int{9}},
		{Action: askchilli.ActionFrameOff, Displays: []int{9}},
		{Action: askchilli.ActionOpenSource, Displays: []int{9}},
		{Action: askchilli.ActionCropAnchor, Anchor: "invalid_anchor", Displays: []int{1}},
	} {
		_, err = wp.ExecuteAskChilliPlan(context.Background(), askchilli.CommandPlan{Clauses: []askchilli.ParsedClause{failClause}})
		assert.Error(t, err, "expected error for action=%s", failClause.Action)
	}
	_, err = wp.ExecuteAskChilliPlan(nil, askchilli.CommandPlan{
		Clauses: []askchilli.ParsedClause{{Action: askchilli.ActionOpenPrefs}},
	})
	assert.NoError(t, err)

	// 9. TriggerAskChilli port dispatch, NewAskChilliPopupSpec closures, and Tray Menu integration
	var capturedSpec pkgui.AskChilliPopupSpec
	mockMgr.On("ShowAskChilliPopup", mock.Anything).Run(func(args mock.Arguments) {
		capturedSpec = args.Get(0).(pkgui.AskChilliPopupSpec)
	}).Return().Maybe()

	wp.TriggerAskChilli(1, image.Rectangle{})
	assert.Equal(t, 1, capturedSpec.DefaultMonitorID)
	assert.Equal(t, monitors[1].Bounds, capturedSpec.SpawnBounds)
	require.Len(t, capturedSpec.Displays, 2)
	assert.NotEmpty(t, capturedSpec.IdleWhisper)
	require.NotNil(t, capturedSpec.EvaluateFast)
	require.NotNil(t, capturedSpec.RefineSemantic)
	require.NotNil(t, capturedSpec.Execute)
	require.NotNil(t, capturedSpec.OpenDisplayURL)

	// Exercise port adapter closures end-to-end
	helpEval := capturedSpec.EvaluateFast("what can you do?", false, 0)
	assert.Equal(t, pkgui.AskChilliMoodAha, helpEval.Mood)
	require.NotNil(t, helpEval.Answer)

	errEval := capturedSpec.EvaluateFast("monet on display 9", false, 0)
	assert.Equal(t, pkgui.AskChilliMoodConfused, errEval.Mood)
	assert.Equal(t, pkgui.AskChilliMoodThinking, toUIAskChilliMood(askchilli.MoodThinking))
	assert.Equal(t, pkgui.AskChilliMoodIdle, toUIAskChilliMood(askchilli.MoodIdle))

	nextEval := capturedSpec.EvaluateFast("next wallpaper", false, 0)
	refEval := capturedSpec.RefineSemantic(context.Background(), nextEval, 0)
	assert.True(t, refEval.Executable)
	assert.Equal(t, pkgui.AskChilliEval{Whisper: "noop"}, capturedSpec.RefineSemantic(context.Background(), pkgui.AskChilliEval{Whisper: "noop"}, 0))

	execSum, err := capturedSpec.Execute(context.Background(), nextEval)
	require.NoError(t, err)
	assert.NotEmpty(t, execSum)
	_, err = capturedSpec.Execute(context.Background(), pkgui.AskChilliEval{})
	assert.Error(t, err)

	openSum, err := capturedSpec.OpenDisplayURL(context.Background(), 1)
	require.NoError(t, err)
	assert.NotEmpty(t, openSum)

	// Tray menu includes "Ask Chilli..." in normal mode and stays strictly 2-item locked in Focus Mode
	trayMenu := wp.CreateTrayMenu()
	askItem, found := findMenuItemByLabel(trayMenu.Items, i18n.T("Ask Chilli..."))
	require.True(t, found)
	assert.Equal(t, "chilli.png", askItem.IconName)
	require.NotNil(t, askItem.Action)
	askItem.Action()

	require.NoError(t, wp.SetFocusMode(true))
	focusMenu := wp.CreateTrayMenu()
	assert.Len(t, focusMenu.Items, 2)
	require.NoError(t, wp.SetFocusMode(false))

	// Lite Edition suppresses TriggerAskChilli
	liteWP.TriggerAskChilli(0, image.Rectangle{})

	// 10. Multilingual headless E2E execution (de, ru, ja, zh -> rewritten English catalog query + canonical exclusions)
	var lastArtURL, lastWhURL string
	artProv.fetchFn = func(_ context.Context, qURL string, _ int) ([]provider.Image, error) {
		lastArtURL = qURL
		return []provider.Image{
			{ID: "ArtInstituteChicago_ml1", Path: srv.URL + "/wide.jpg", Width: 1200, Height: 500, Provider: "ArtInstituteChicago", Title: "Water Lilies"},
		}, nil
	}
	whProv.fetchFn = func(_ context.Context, qURL string, _ int) ([]provider.Image, error) {
		lastWhURL = qURL
		return []provider.Image{
			{ID: "Wallhaven_ml2", Path: srv.URL + "/port.jpg", Width: 400, Height: 640, Provider: "Wallhaven", Title: "Cyberpunk"},
		}, nil
	}

	i18n.SetLanguage("de")
	specDE := wp.NewAskChilliPopupSpec(eng, wp.BuildAskChilliContext(-1), -1, monitors[0].Bounds)
	evalDE := specDE.EvaluateFast("zeig mir Monet Seerosen auf Bildschirm 1", false, -1)
	require.True(t, evalDE.Executable, "de whisper=%s", evalDE.Whisper)
	_, err = specDE.Execute(context.Background(), evalDE)
	require.NoError(t, err)
	assert.Contains(t, lastArtURL, "q=Claude Monet Water Lilies")

	i18n.SetLanguage("ru")
	specRU := wp.NewAskChilliPopupSpec(eng, wp.BuildAskChilliContext(-1), -1, monitors[0].Bounds)
	evalRU := specRU.EvaluateFast("покажи киберпанк без людей на втором экране", false, -1)
	require.True(t, evalRU.Executable, "ru whisper=%s", evalRU.Whisper)
	_, err = specRU.Execute(context.Background(), evalRU)
	require.NoError(t, err)
	assert.Contains(t, lastWhURL, "q=cyberpunk")
	assert.Contains(t, lastWhURL, "excl=people")

	i18n.SetLanguage("ja")
	wp.Monitors[0].mu.Lock()
	wp.Monitors[0].State.Paused = false
	wp.Monitors[0].mu.Unlock()
	wp.Monitors[1].mu.Lock()
	wp.Monitors[1].State.Paused = false
	wp.Monitors[1].mu.Unlock()
	specJA := wp.NewAskChilliPopupSpec(eng, wp.BuildAskChilliContext(-1), -1, monitors[0].Bounds)
	evalJA := specJA.EvaluateFast("縦画面を一時停止してください", false, -1)
	require.True(t, evalJA.Executable, "ja whisper=%s", evalJA.Whisper)
	_, err = specJA.Execute(context.Background(), evalJA)
	require.NoError(t, err)
	assert.Eventually(t, func() bool {
		wp.Monitors[1].mu.RLock()
		defer wp.Monitors[1].mu.RUnlock()
		return wp.Monitors[1].State.Paused
	}, 2*time.Second, 15*time.Millisecond)
	wp.Monitors[0].mu.RLock()
	assert.False(t, wp.Monitors[0].State.Paused, "Display 1 must remain unpaused")
	wp.Monitors[0].mu.RUnlock()

	i18n.SetLanguage("zh")
	lastArtURL = ""
	specZH := wp.NewAskChilliPopupSpec(eng, wp.BuildAskChilliContext(-1), -1, monitors[0].Bounds)
	evalZH := specZH.EvaluateFast("在显示器1上显示莫奈睡莲", false, -1)
	require.True(t, evalZH.Executable, "zh whisper=%s", evalZH.Whisper)
	_, err = specZH.Execute(context.Background(), evalZH)
	require.NoError(t, err)
	assert.Contains(t, lastArtURL, "q=Claude Monet Water Lilies")
	i18n.SetLanguage("en")

	// 11. Warmup + clean closeAskChilliEngine
	wp.WarmAskChilliSemantic()
	wp.closeAskChilliEngine()
	assert.Nil(t, wp.askChilliEngine)
}

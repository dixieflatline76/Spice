package wallpaper

import (
	"context"
	"errors"
	"fmt"
	"image"
	"sort"
	"strings"

	"github.com/dixieflatline76/Spice/v3/asset"
	"github.com/dixieflatline76/Spice/v3/config"
	"github.com/dixieflatline76/Spice/v3/pkg/api"
	"github.com/dixieflatline76/Spice/v3/pkg/askchilli"
	"github.com/dixieflatline76/Spice/v3/pkg/i18n"
	"github.com/dixieflatline76/Spice/v3/pkg/provider"
	"github.com/dixieflatline76/Spice/v3/pkg/ui"
	utilLog "github.com/dixieflatline76/Spice/v3/util/log"
)

// IsAskChilliAllowed reports whether Ask Chilli is enabled in the active edition (Full Edition only).
func (wp *Plugin) IsAskChilliAllowed() bool {
	if wp == nil {
		return false
	}
	return wp.editionPolicy().IsAskChilliAllowed()
}

// AskChilliEngine lazily constructs the shared Stage-1 (Hassil) + Stage-2 (Hugot) NLU engine.
// Zero model extraction or Transformer memory allocation occurs until this method is called.
func (wp *Plugin) AskChilliEngine() (*askchilli.Engine, error) {
	if wp == nil || !wp.IsAskChilliAllowed() {
		return nil, ErrEditionLimit
	}
	wp.askChilliMu.Lock()
	defer wp.askChilliMu.Unlock()

	if wp.askChilliEngine != nil {
		return wp.askChilliEngine, nil
	}

	var cls askchilli.SemanticClassifier
	if modelFS, ok := asset.AskChilliModelFS(); ok {
		cacheRoot := wp.askChilliCache
		if cacheRoot == "" {
			cacheRoot = config.GetWorkingDir()
		}
		hcls := askchilli.NewHugotClassifier(cacheRoot, modelFS)
		wp.askChilliCls = hcls
		cls = hcls
	}

	eng, err := askchilli.NewEngine(cls)
	wp.askChilliEngine = eng
	return eng, err
}

// WarmAskChilliSemantic pre-warms the embedded pure-Go Transformer model in the background
// when the user opens Ask Chilli, keeping startup idle RAM at 0 MB.
func (wp *Plugin) WarmAskChilliSemantic() {
	if _, err := wp.AskChilliEngine(); err != nil {
		return
	}
	wp.askChilliMu.Lock()
	cls := wp.askChilliCls
	wp.askChilliMu.Unlock()
	if cls != nil {
		_ = cls.Warmup()
	}
}

func (wp *Plugin) closeAskChilliEngine() {
	if wp == nil {
		return
	}
	wp.askChilliMu.Lock()
	eng := wp.askChilliEngine
	wp.askChilliEngine = nil
	wp.askChilliCls = nil
	wp.askChilliMu.Unlock()
	if eng != nil {
		_ = eng.Close()
	}
}

// BuildAskChilliContext snapshots connected displays, active locale, and dynamically registered
// CatalogSearchProvider capabilities lock-free (strictly obeying wp.monMu -> mc.mu).
func (wp *Plugin) BuildAskChilliContext(defaultMonitorID int) askchilli.ParseContext {
	ctx := askchilli.ParseContext{
		Language:         i18n.EffectiveLanguage(),
		DefaultMonitorID: defaultMonitorID,
	}
	if wp == nil {
		return ctx
	}
	ctx.FocusModeActive = wp.IsFocusModeActive()
	ctx.ActivitySuppressed = wp.IsGateSuppressed()
	if wp.cfg != nil {
		ctx.FrequencyMinutes = int(wp.cfg.GetWallpaperChangeFrequency())
		for _, q := range wp.cfg.GetQueries() {
			if q.Active {
				ctx.ActiveQueryCount++
			}
		}
	}

	wp.monMu.RLock()
	type monEntry struct {
		id         int
		mon        Monitor
		providerID string
		status     api.MCPMonitorStatus
	}
	entries := make([]monEntry, 0, len(wp.Monitors))
	for id, mc := range wp.Monitors {
		if mc == nil {
			continue
		}
		mc.mu.RLock()
		mon := mc.Monitor
		curImg := mc.State.CurrentImage
		imgID := curImg.ID
		rawProvider := curImg.Provider
		effProvider := curImg.EffectiveProvider()
		imgTitle := curImg.Title
		imgArtist := curImg.Artist
		imgYear := curImg.Year
		imgViewURL := curImg.ViewURL
		imgFav := curImg.IsFavorited
		resKey := fmt.Sprintf("%dx%d", mon.Rect.Dx(), mon.Rect.Dy())
		opts := curImg.GetTuning(resKey)
		autoFramed := curImg.ProcessingFlags["VirtualFramed:"+resKey]
		paused := mc.State.Paused
		mc.mu.RUnlock()

		mon.ID = id
		framed := opts.FrameOverride == provider.FrameOverrideForceOn ||
			(opts.FrameOverride == provider.FrameOverrideInherit && autoFramed)
		provTitle := effProvider
		if effProvider != "" {
			provTitle = wp.GetProviderTitle(effProvider)
		}
		entries = append(entries, monEntry{
			id:         id,
			mon:        mon,
			providerID: effProvider,
			status: api.MCPMonitorStatus{
				WallpaperID:   imgID,
				Provider:      provTitle,
				Title:         imgTitle,
				Artist:        imgArtist,
				Year:          imgYear,
				ViewURL:       imgViewURL,
				Favorited:     imgFav || rawProvider == "Favorites",
				VirtualFramed: framed,
				Paused:        paused,
			},
		})
	}
	wp.monMu.RUnlock()

	for i := range entries {
		backfillMCPMonitorMetadata(&entries[i].status, wp.store)
	}

	sort.Slice(entries, func(i, j int) bool { return entries[i].id < entries[j].id })
	minX, maxX := 0, 0
	for i, e := range entries {
		x := e.mon.Bounds.Min.X
		if e.mon.Bounds.Empty() {
			x = e.mon.Rect.Min.X
		}
		if i == 0 || x < minX {
			minX = x
		}
		if i == 0 || x > maxX {
			maxX = x
		}
	}
	hasHorizontalSpread := len(entries) >= 2 && minX < maxX

	ctx.Displays = make([]askchilli.DisplayDescriptor, len(entries))
	for i, e := range entries {
		w := e.mon.Rect.Dx()
		h := e.mon.Rect.Dy()
		x := e.mon.Bounds.Min.X
		if e.mon.Bounds.Empty() {
			x = e.mon.Rect.Min.X
		}
		ctx.Displays[i] = askchilli.DisplayDescriptor{
			DisplayNumber:  e.id + 1,
			MonitorID:      e.id,
			Name:           e.mon.DisplayLabel(),
			Width:          w,
			Height:         h,
			Primary:        e.mon.Primary,
			Portrait:       h > w && w > 0,
			Landscape:      w >= h && w > 0,
			Ultrawide:      h > 0 && w*10 >= h*21,
			Leftmost:       hasHorizontalSpread && x == minX,
			Rightmost:      hasHorizontalSpread && x == maxX,
			Paused:         e.status.Paused,
			Favorited:      e.status.Favorited,
			VirtualFramed:  e.status.VirtualFramed,
			WallpaperID:    e.status.WallpaperID,
			WallpaperTitle: e.status.Title,
			Artist:         e.status.Artist,
			Year:           e.status.Year,
			ProviderID:     e.providerID,
			ProviderTitle:  e.status.Provider,
			ViewURL:        e.status.ViewURL,
		}
	}

	searchProviders := wp.registeredCatalogSearchProviders()
	ctx.Providers = make([]askchilli.ProviderDescriptor, 0, len(searchProviders))
	styles := []provider.QueryStyle{
		provider.QueryStylePhoto,
		provider.QueryStyleDigitalArt,
		provider.QueryStyleAnime,
		provider.QueryStyleClassicArt,
	}
	for _, sp := range searchProviders {
		ready, reason := sp.IsSearchReady()
		_, supportsExcl := sp.(provider.ExclusionQueryProvider)
		scores := make(map[provider.QueryStyle]int, len(styles))
		for _, st := range styles {
			if sc := sp.SupportsQueryStyle(st); sc > 0 {
				scores[st] = sc
			}
		}
		ctx.Providers = append(ctx.Providers, askchilli.ProviderDescriptor{
			ID:                 sp.ID(),
			Title:              sp.Title(),
			Aliases:            append([]string(nil), sp.QueryAliases()...),
			Ready:              ready,
			UnreadyReason:      reason,
			SupportsExclusions: supportsExcl,
			StyleScores:        scores,
		})
	}

	return ctx
}

// ExecuteAskChilliPlan executes all parsed clauses against *Plugin's internal domain methods.
func (wp *Plugin) ExecuteAskChilliPlan(ctx context.Context, plan askchilli.CommandPlan) (string, error) {
	if wp == nil || !wp.IsAskChilliAllowed() {
		return "", ErrEditionLimit
	}
	if !plan.Executable() {
		if plan.Error != "" {
			return "", errors.New(plan.Error)
		}
		return "", errors.New("nothing to execute")
	}
	if ctx == nil {
		ctx = context.Background()
	}

	summaries := make([]string, 0, len(plan.Clauses))
	for _, clause := range plan.Clauses {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		utilLog.Debugf("[AskChilli] Executing action=%s query=%q provider=%q style=%s displays=%v exclude=%v",
			clause.Action, clause.Query, clause.Provider, clause.Style, clause.Displays, clause.Exclude)
		summary, err := wp.executeAskChilliClause(ctx, clause)
		if err != nil {
			utilLog.Debugf("[AskChilli] Action %s failed: %v", clause.Action, err)
			return "", err
		}
		if summary != "" {
			summaries = append(summaries, summary)
		}
	}
	return strings.Join(summaries, " · "), nil
}

func (wp *Plugin) executeAskChilliClause(ctx context.Context, c askchilli.ParsedClause) (string, error) {
	switch c.Action {
	case askchilli.ActionShowNow:
		res, err := wp.ShowWallpaperNow(ctx, api.MCPShowWallpaperRequest{
			Provider: c.Provider,
			Query:    c.Query,
			Exclude:  c.Exclude,
			Style:    string(c.Style),
			Displays: c.Displays,
		})
		if err != nil {
			return "", err
		}
		return i18n.Tf("Showing \"{{.Query}}\" ({{.Provider}})", map[string]any{
			"Query":    c.Query,
			"Provider": res.ProviderTitle,
		}), nil

	case askchilli.ActionAddQuery:
		info, err := wp.AddWallpaperQuery(api.MCPAddQueryRequest{
			Provider:      c.Provider,
			Query:         c.Query,
			Exclude:       c.Exclude,
			Style:         string(c.Style),
			Displays:      c.Displays,
			ShowWhenReady: true,
		})
		if err != nil {
			return "", err
		}
		return i18n.Tf("Added \"{{.Description}}\" ({{.Provider}})", map[string]any{
			"Description": info.Description,
			"Provider":    info.ProviderTitle,
		}), nil

	case askchilli.ActionNext:
		if err := wp.forEachClauseMonitor(c.Displays, true, wp.NextWallpaper); err != nil {
			return "", err
		}
		return i18n.T("Next Wallpaper"), nil

	case askchilli.ActionPrev:
		if err := wp.forEachClauseMonitor(c.Displays, true, wp.PreviousWallpaper); err != nil {
			return "", err
		}
		return i18n.T("Prev Wallpaper"), nil

	case askchilli.ActionShuffle:
		if err := wp.forEachClauseMonitor(c.Displays, true, wp.ShuffleWallpapers); err != nil {
			return "", err
		}
		return i18n.T("Shuffle"), nil

	case askchilli.ActionPause:
		if err := wp.forEachClauseMonitor(c.Displays, true, func(mid int) error {
			return wp.SetRotationPaused(mid, true)
		}); err != nil {
			return "", err
		}
		return i18n.T("Wallpaper Rotation Paused"), nil

	case askchilli.ActionResume:
		if err := wp.forEachClauseMonitor(c.Displays, true, func(mid int) error {
			return wp.SetRotationPaused(mid, false)
		}); err != nil {
			return "", err
		}
		return i18n.T("Wallpaper Rotation Resumed"), nil

	case askchilli.ActionFocusOn:
		if err := wp.SetFocusMode(true); err != nil {
			return "", err
		}
		return i18n.T("Enter Focus Mode"), nil

	case askchilli.ActionFocusOff:
		if err := wp.SetFocusMode(false); err != nil {
			return "", err
		}
		return i18n.T("Exit Focus Mode"), nil

	case askchilli.ActionFavoriteAdd:
		fav := true
		if err := wp.forEachClauseMonitor(c.Displays, false, func(mid int) error {
			_, _, err := wp.SetFavoriteWallpaper(mid, &fav)
			return err
		}); err != nil {
			return "", err
		}
		return i18n.T("Added to favorites."), nil

	case askchilli.ActionFavoriteRemove:
		fav := false
		if err := wp.forEachClauseMonitor(c.Displays, false, func(mid int) error {
			_, _, err := wp.SetFavoriteWallpaper(mid, &fav)
			return err
		}); err != nil {
			return "", err
		}
		return i18n.T("Removed from favorites."), nil

	case askchilli.ActionBlock:
		if err := wp.forEachClauseMonitor(c.Displays, false, func(mid int) error {
			_, err := wp.BlockCurrentWallpaper(mid)
			return err
		}); err != nil {
			return "", err
		}
		return i18n.T("Blocked wallpaper"), nil

	case askchilli.ActionFrameOn:
		on := true
		if err := wp.forEachClauseMonitor(c.Displays, false, func(mid int) error {
			_, err := wp.TuneCurrentWallpaper(mid, &on, "")
			return err
		}); err != nil {
			return "", err
		}
		return i18n.T("Virtual frame enabled"), nil

	case askchilli.ActionFrameOff:
		off := false
		if err := wp.forEachClauseMonitor(c.Displays, false, func(mid int) error {
			_, err := wp.TuneCurrentWallpaper(mid, &off, "")
			return err
		}); err != nil {
			return "", err
		}
		return i18n.T("Virtual frame disabled"), nil

	case askchilli.ActionCropAnchor:
		if err := wp.forEachClauseMonitor(c.Displays, false, func(mid int) error {
			_, err := wp.TuneCurrentWallpaper(mid, nil, c.Anchor)
			return err
		}); err != nil {
			return "", err
		}
		return i18n.Tf("Crop anchor set to {{.Anchor}}", map[string]any{"Anchor": c.Anchor}), nil

	case askchilli.ActionOpenPrefs:
		wp.TriggerOpenSettings()
		return i18n.T("Preferences"), nil

	case askchilli.ActionOpenSource, askchilli.ActionInspect:
		if err := wp.forEachClauseMonitor(c.Displays, false, func(mid int) error {
			if _, err := wp.validateMCPMonitorTarget(mid, false); err != nil {
				return err
			}
			wp.ViewCurrentImageOnWeb(mid)
			return nil
		}); err != nil {
			return "", err
		}
		return i18n.T("Opened wallpaper source"), nil

	default:
		return "", fmt.Errorf("unsupported Ask Chilli action %q", c.Action)
	}
}

// NewAskChilliPopupSpec builds an NLU-agnostic ui.AskChilliPopupSpec bridging pkg/askchilli
// across the Hexagonal UI port so pkg/ui and ui/ never import pkg/askchilli.
func (wp *Plugin) NewAskChilliPopupSpec(
	eng *askchilli.Engine,
	parseCtx askchilli.ParseContext,
	defaultMonitorID int,
	spawnBounds image.Rectangle,
) ui.AskChilliPopupSpec {
	targets := make([]ui.AskChilliDisplayTarget, len(parseCtx.Displays))
	for i, d := range parseCtx.Displays {
		targets[i] = ui.AskChilliDisplayTarget{
			MonitorID:     d.MonitorID,
			DisplayNumber: d.DisplayNumber,
		}
	}

	return ui.AskChilliPopupSpec{
		DefaultMonitorID: defaultMonitorID,
		SpawnBounds:      spawnBounds,
		Displays:         targets,
		IdleWhisper:      askchilli.IdleWhisper(),
		EvaluateFast: func(input string, forcePersist bool, targetID int) ui.AskChilliEval {
			ctxCopy := parseCtx
			ctxCopy.DefaultMonitorID = targetID
			return toUIAskChilliEval(eng.ParseFast(input, forcePersist, ctxCopy))
		},
		RefineSemantic: func(ctx context.Context, eval ui.AskChilliEval, targetID int) ui.AskChilliEval {
			plan, ok := eval.Plan.(askchilli.CommandPlan)
			if !ok {
				return eval
			}
			ctxCopy := parseCtx
			ctxCopy.DefaultMonitorID = targetID
			refined := eng.RefineSemantic(ctx, plan, ctxCopy)
			if len(refined.Clauses) > 0 {
				c0 := refined.Clauses[0]
				utilLog.Debugf("[AskChilli] Parsed input=%q -> mood=%s action=%s query=%q style=%s displays=%v err=%q",
					refined.RawInput, refined.Mood, c0.Action, c0.Query, c0.Style, c0.Displays, refined.Error)
			}
			return toUIAskChilliEval(refined)
		},
		Execute: func(ctx context.Context, eval ui.AskChilliEval) (string, error) {
			plan, ok := eval.Plan.(askchilli.CommandPlan)
			if !ok {
				return "", errors.New("nothing to execute")
			}
			return wp.ExecuteAskChilliPlan(ctx, plan)
		},
		OpenDisplayURL: func(ctx context.Context, displayNumber int) (string, error) {
			openPlan := askchilli.CommandPlan{
				Mood: askchilli.MoodAha,
				Clauses: []askchilli.ParsedClause{
					{
						Action:   askchilli.ActionOpenSource,
						Displays: []int{displayNumber},
					},
				},
			}
			return wp.ExecuteAskChilliPlan(ctx, openPlan)
		},
	}
}

func toUIAskChilliEval(plan askchilli.CommandPlan) ui.AskChilliEval {
	return ui.AskChilliEval{
		Mood:            toUIAskChilliMood(plan.Mood),
		Whisper:         plan.Whisper,
		Error:           plan.Error,
		Executable:      plan.Executable(),
		NeedsRefinement: plan.NeedsSemanticRefinement(),
		Answer:          toUIAskChilliAnswer(plan.Answer),
		Plan:            plan,
	}
}

func toUIAskChilliMood(m askchilli.ChilliMood) ui.AskChilliMood {
	switch m {
	case askchilli.MoodThinking:
		return ui.AskChilliMoodThinking
	case askchilli.MoodAha:
		return ui.AskChilliMoodAha
	case askchilli.MoodConfused:
		return ui.AskChilliMoodConfused
	default:
		return ui.AskChilliMoodIdle
	}
}

func toUIAskChilliAnswer(ans *askchilli.AnswerCard) *ui.AskChilliAnswerCard {
	if ans == nil {
		return nil
	}
	rows := make([]ui.AskChilliAnswerRow, len(ans.Rows))
	for i, r := range ans.Rows {
		rows[i] = ui.AskChilliAnswerRow{
			Badge:       r.Badge,
			Title:       r.Title,
			Subtitle:    r.Subtitle,
			FillPrompt:  r.FillPrompt,
			OpenDisplay: r.OpenDisplay,
			PrimaryCTA:  r.PrimaryCTA,
			ActionHint:  r.ActionHint,
		}
	}
	return &ui.AskChilliAnswerCard{
		Heading:     ans.Heading,
		Rows:        rows,
		ActionLabel: ans.ActionLabel,
	}
}

// TriggerAskChilli snapshots live displays and search providers lock-free, kicks off
// background semantic model warmup, and delegates popup presentation across PluginManager.
func (wp *Plugin) TriggerAskChilli(defaultMonitorID int, spawnBounds image.Rectangle) {
	if wp == nil || !wp.IsAskChilliAllowed() || wp.manager == nil {
		return
	}
	eng, err := wp.AskChilliEngine()
	if err != nil {
		return
	}

	if spawnBounds.Empty() && defaultMonitorID >= 0 {
		wp.monMu.RLock()
		if mc, ok := wp.Monitors[defaultMonitorID]; ok && mc != nil {
			mc.mu.RLock()
			spawnBounds = mc.Monitor.Bounds
			mc.mu.RUnlock()
		}
		wp.monMu.RUnlock()
	}

	parseCtx := wp.BuildAskChilliContext(defaultMonitorID)
	utilLog.Debugf("[AskChilli] Opened overlay (defaultMonitor=%d, displays=%d, focusMode=%v, lang=%s)",
		defaultMonitorID, len(parseCtx.Displays), parseCtx.FocusModeActive, parseCtx.Language)
	go wp.WarmAskChilliSemantic()

	wp.manager.ShowAskChilliPopup(wp.NewAskChilliPopupSpec(eng, parseCtx, defaultMonitorID, spawnBounds))
}

func (wp *Plugin) forEachClauseMonitor(displays []int, allowAll bool, fn func(monitorID int) error) error {
	if len(displays) == 0 {
		if allowAll {
			return fn(-1)
		}
		wp.monMu.RLock()
		ids := make([]int, 0, len(wp.Monitors))
		for id, mc := range wp.Monitors {
			if mc != nil {
				ids = append(ids, id)
			}
		}
		wp.monMu.RUnlock()
		if len(ids) == 0 {
			return fn(0)
		}
		sort.Ints(ids)
		for _, id := range ids {
			if err := fn(id); err != nil {
				return err
			}
		}
		return nil
	}
	for _, dispNum := range displays {
		if err := fn(dispNum - 1); err != nil {
			return err
		}
	}
	return nil
}

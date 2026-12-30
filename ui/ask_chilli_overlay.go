package ui

import (
	"image"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dixieflatline76/Spice/v3/asset"
	"github.com/dixieflatline76/Spice/v3/pkg/i18n"
	pkgui "github.com/dixieflatline76/Spice/v3/pkg/ui"
	"github.com/dixieflatline76/Spice/v3/ui/chillihost"
	"github.com/dixieflatline76/Spice/v3/ui/chillirender"
	utilLog "github.com/dixieflatline76/Spice/v3/util/log"
)

type chilliSprite struct {
	frames []image.Image
	delays []time.Duration
}

func loadChilliSprites(am *asset.Manager) map[pkgui.AskChilliMood]*chilliSprite {
	if am == nil {
		return map[pkgui.AskChilliMood]*chilliSprite{}
	}
	return loadChilliSpritesWith(am.GetRawImage)
}

func loadChilliSpritesWith(readRaw func(string) ([]byte, error)) map[pkgui.AskChilliMood]*chilliSprite {
	out := make(map[pkgui.AskChilliMood]*chilliSprite, 4)
	files := map[pkgui.AskChilliMood]string{
		pkgui.AskChilliMoodIdle:     "chilli_idle.gif",
		pkgui.AskChilliMoodThinking: "chilli_thinking.gif",
		pkgui.AskChilliMoodAha:      "chilli_aha.gif",
		pkgui.AskChilliMoodConfused: "chilli_confused.gif",
	}
	for mood, name := range files {
		raw, err := readRaw(name)
		if err != nil {
			continue
		}
		frames, delays, err := decodeGifToFrames(raw)
		if err != nil || len(frames) == 0 {
			continue
		}
		out[mood] = &chilliSprite{frames: frames, delays: delays}
	}
	return out
}

// askChilliOverlayController coordinates the pure-Go Concept A renderer, the native
// per-pixel-alpha layered OS window host, the mascot/caret/shimmer animators, and askChilliVM.
type askChilliOverlayController struct {
	isDark             func() bool
	host               chillihost.OverlayHost
	vm                 *askChilliVM
	sprites            map[pkgui.AskChilliMood]*chilliSprite
	animTickInterval   time.Duration
	caretBlinkInterval time.Duration

	mu           sync.Mutex
	snap         askChilliViewSnapshot
	spawnBounds  image.Rectangle
	frameIdx     int
	caretVisible bool
	shimmerPhase float64
	targetHover  bool
	hoverRow     int
	loopStop     chan struct{}
	visible      atomic.Bool
}

var askChilliHostFactory = chillihost.NewNativeHost

func newAskChilliOverlayController(am *asset.Manager, isDark func() bool, host chillihost.OverlayHost) (*askChilliOverlayController, error) {
	if isDark == nil {
		isDark = func() bool { return true }
	}
	if host == nil {
		host = askChilliHostFactory()
	}
	c := &askChilliOverlayController{
		isDark:             isDark,
		host:               host,
		sprites:            loadChilliSprites(am),
		animTickInterval:   45 * time.Millisecond,
		caretBlinkInterval: 530 * time.Millisecond,
		caretVisible:       true,
		hoverRow:           -1,
	}

	c.vm = newAskChilliVM(
		defaultAskChilliDebounce,
		func(snap askChilliViewSnapshot) {
			c.onVMUpdate(snap)
		},
		func() {
			c.hide()
		},
	)

	err := host.Start(chillihost.EventCallbacks{
		OnText: func(s string) {
			c.resetCaretBlink()
			c.vm.InsertText(s)
		},
		OnBackspace: func(word bool) {
			c.resetCaretBlink()
			c.vm.Backspace(word)
		},
		OnDeleteForward: func() {
			c.resetCaretBlink()
			c.vm.DeleteForward()
		},
		OnMoveCursor: func(delta int, toBoundary bool) {
			c.resetCaretBlink()
			c.vm.MoveCursor(delta, toBoundary)
		},
		OnSelectAll: func() {
			c.vm.SelectAll()
		},
		OnCopy: func() {
			txt := c.vm.Snapshot().Input
			if txt != "" {
				c.host.WriteClipboard(txt)
			}
		},
		OnCut: func() {
			if txt := c.vm.CutAll(); txt != "" {
				c.host.WriteClipboard(txt)
			}
		},
		OnPaste: func() {
			if clip := c.host.ReadClipboard(); clip != "" {
				c.resetCaretBlink()
				c.vm.InsertText(clip)
			}
		},
		OnTab: func(reverse bool) {
			c.vm.CycleTarget(reverse)
		},
		OnVerticalArrow: func(delta int) {
			c.vm.MoveDrawerSelection(delta)
		},
		OnSubmit: func(shift bool) {
			if shift {
				c.vm.TogglePersist()
				return
			}
			c.vm.Submit()
		},
		OnEscape: func() {
			c.vm.HandleEscape()
		},
		OnPointerMove: func(lx, ly float64) chillihost.CursorKind {
			return c.handlePointerMove(lx, ly)
		},
		OnPointerDown: func(lx, ly float64) {
			c.handlePointerDown(lx, ly)
		},
		OnFocusLost: func() {
			c.vm.HandleOutsideClick()
		},
	})
	if err != nil {
		c.vm.Close()
		return nil, err
	}
	return c, nil
}

func (c *askChilliOverlayController) show(spec pkgui.AskChilliPopupSpec) {
	bounds := spec.SpawnBounds
	if bounds.Empty() {
		bounds = activeMonitorBounds()
	}

	c.mu.Lock()
	c.spawnBounds = bounds
	c.frameIdx = 0
	c.caretVisible = true
	c.shimmerPhase = 0
	c.targetHover = false
	c.hoverRow = -1
	c.mu.Unlock()

	c.visible.Store(true)
	c.vm.Reset(spec)
	c.mu.Lock()
	c.snap = c.vm.Snapshot()
	c.mu.Unlock()

	_ = c.host.Show(bounds, c.renderForScale)
	c.startAnimLoop()
}

func (c *askChilliOverlayController) hide() {
	c.stopAnimLoop()
	c.visible.Store(false)
	_ = c.host.Hide()
}

func (c *askChilliOverlayController) close() {
	c.stopAnimLoop()
	c.visible.Store(false)
	c.vm.Close()
	_ = c.host.Close()
}

func (c *askChilliOverlayController) onVMUpdate(snap askChilliViewSnapshot) {
	c.mu.Lock()
	moodChanged := c.snap.Mood != snap.Mood
	c.snap = snap
	if moodChanged {
		c.frameIdx = 0
	}
	bounds := c.spawnBounds
	c.mu.Unlock()

	if c.visible.Load() {
		_ = c.host.Update(bounds, c.renderForScale)
	}
}

func (c *askChilliOverlayController) resetCaretBlink() {
	c.mu.Lock()
	c.caretVisible = true
	c.mu.Unlock()
}

func (c *askChilliOverlayController) buildRenderVM(scale float64) chillirender.ViewModel {
	c.mu.Lock()
	snap := c.snap
	fIdx := c.frameIdx
	caret := c.caretVisible
	shimmer := c.shimmerPhase
	tHover := c.targetHover
	hRow := c.hoverRow
	c.mu.Unlock()

	var mascot image.Image
	if sp, ok := c.sprites[snap.Mood]; ok && len(sp.frames) > 0 {
		mascot = sp.frames[fIdx%len(sp.frames)]
	}

	return chillirender.ViewModel{
		DarkTheme:    c.isDark(),
		Scale:        scale,
		Input:        snap.Input,
		Placeholder:  i18n.T("Ask Chilli for art, moods, or screen controls…"),
		CursorRunes:  snap.CursorRunes,
		SelectedAll:  snap.SelectedAll,
		CaretVisible: caret,
		TargetChip:   snap.TargetChip,
		TargetAll:    snap.TargetID == -1 && snap.TargetChip != "",
		TargetHover:  tHover,
		Whisper:      snap.Whisper,
		IsError:      snap.IsError,
		Executing:    snap.Executing,
		ShimmerPhase: shimmer,
		MascotFrame:  mascot,
		Answer:       snap.Eval.Answer,
		SelectedRow:  snap.SelectedRow,
		HoverRow:     hRow,
	}
}

func (c *askChilliOverlayController) renderForScale(scale float64) ([]byte, int, int, int, int) {
	rvm := c.buildRenderVM(scale)
	logW, logH := chillirender.LogicalSize(rvm)
	_, premul, pixW, pixH := chillirender.RenderCard(rvm)
	return premul, pixW, pixH, logW, logH
}

func (c *askChilliOverlayController) handlePointerMove(lx, ly float64) chillihost.CursorKind {
	rvm := c.buildRenderVM(1.0)
	hit := chillirender.HitTest(rvm, lx, ly)

	wantTargetHover := hit.Zone == chillirender.HitTargetBadge
	wantHoverRow := -1
	if hit.Zone == chillirender.HitDrawerRow {
		wantHoverRow = hit.RowIndex
	}

	c.mu.Lock()
	changed := c.targetHover != wantTargetHover || c.hoverRow != wantHoverRow
	c.targetHover = wantTargetHover
	c.hoverRow = wantHoverRow
	bounds := c.spawnBounds
	c.mu.Unlock()

	if changed && c.visible.Load() {
		_ = c.host.Update(bounds, c.renderForScale)
	}

	switch hit.Zone {
	case chillirender.HitInput:
		return chillihost.CursorIBeam
	case chillirender.HitTargetBadge, chillirender.HitDrawerRow:
		return chillihost.CursorHand
	default:
		return chillihost.CursorArrow
	}
}

func (c *askChilliOverlayController) handlePointerDown(lx, ly float64) {
	rvm := c.buildRenderVM(1.0)
	hit := chillirender.HitTest(rvm, lx, ly)
	switch hit.Zone {
	case chillirender.HitOutside:
		c.vm.HandleOutsideClick()
	case chillirender.HitTargetBadge:
		c.vm.CycleTarget(false)
	case chillirender.HitDrawerRow:
		c.vm.ActivateDrawerRow(hit.RowIndex)
	case chillirender.HitInput:
		c.resetCaretBlink()
		if c.visible.Load() {
			c.mu.Lock()
			bounds := c.spawnBounds
			c.mu.Unlock()
			_ = c.host.Update(bounds, c.renderForScale)
		}
	}
}

func (c *askChilliOverlayController) startAnimLoop() {
	c.stopAnimLoop()
	c.mu.Lock()
	stopCh := make(chan struct{})
	c.loopStop = stopCh
	tickDur := c.animTickInterval
	if tickDur <= 0 {
		tickDur = 45 * time.Millisecond
	}
	blinkDur := c.caretBlinkInterval
	if blinkDur <= 0 {
		blinkDur = 530 * time.Millisecond
	}
	c.mu.Unlock()

	go func() {
		ticker := time.NewTicker(tickDur)
		defer ticker.Stop()

		var spriteElapsed time.Duration
		var caretElapsed time.Duration
		for {
			select {
			case <-stopCh:
				return
			case <-ticker.C:
				if !c.visible.Load() {
					return
				}
				c.mu.Lock()
				mood := c.snap.Mood
				executing := c.snap.Executing
				sp := c.sprites[mood]
				bounds := c.spawnBounds

				dirty := false
				spriteElapsed += tickDur
				frameDelay := 100 * time.Millisecond
				if sp != nil && len(sp.frames) > 0 {
					idx := c.frameIdx % len(sp.frames)
					if idx < len(sp.delays) && sp.delays[idx] > 0 {
						frameDelay = sp.delays[idx]
					}
					if spriteElapsed >= frameDelay {
						spriteElapsed = 0
						c.frameIdx = (c.frameIdx + 1) % len(sp.frames)
						dirty = true
					}
				}

				caretElapsed += tickDur
				if caretElapsed >= blinkDur {
					caretElapsed = 0
					c.caretVisible = !c.caretVisible
					dirty = true
				}

				if executing {
					c.shimmerPhase += 0.045
					if c.shimmerPhase >= 1.0 {
						c.shimmerPhase -= 1.0
					}
					dirty = true
				}
				c.mu.Unlock()

				if dirty && c.visible.Load() {
					_ = c.host.Update(bounds, c.renderForScale)
				}
			}
		}
	}()
}

func (c *askChilliOverlayController) stopAnimLoop() {
	c.mu.Lock()
	ch := c.loopStop
	c.loopStop = nil
	c.mu.Unlock()
	if ch != nil {
		close(ch)
	}
}

// ShowAskChilliPopup displays (or reuses) the native borderless Concept A Spotlight overlay.
func (sa *SpiceApp) ShowAskChilliPopup(spec pkgui.AskChilliPopupSpec) {
	if sa == nil {
		return
	}
	sa.askChilliMu.Lock()
	ctrl := sa.askChilliOverlay
	if ctrl == nil {
		var err error
		ctrl, err = newAskChilliOverlayController(sa.assetMgr, sa.IsDarkTheme, nil)
		if err != nil {
			sa.askChilliMu.Unlock()
			utilLog.Printf("Failed to start Ask Chilli overlay host: %v", err)
			return
		}
		sa.askChilliOverlay = ctrl
	}
	sa.askChilliMu.Unlock()

	ctrl.show(spec)
}

func (sa *SpiceApp) closeAskChilliOverlay() {
	if sa == nil {
		return
	}
	sa.askChilliMu.Lock()
	ctrl := sa.askChilliOverlay
	sa.askChilliOverlay = nil
	sa.askChilliMu.Unlock()
	if ctrl != nil {
		ctrl.close()
	}
}

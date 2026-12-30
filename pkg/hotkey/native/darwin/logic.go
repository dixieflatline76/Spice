package darwin

import (
	"image"
	"sync"
	"sync/atomic"

	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/core/keymap"
	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/native"
)

const (
	carbonCmdKey     = 0x0100
	carbonOptionKey  = 0x0800
	carbonControlKey = 0x1000

	carbonStage2TriggerID = 1
)

// carbonBridge abstracts the main-thread Carbon CGo calls so the lock-free callback router
// can be deterministically race- and deadlock-tested on any OS without CGo.
type carbonBridge interface {
	Init()
	Shutdown()
	Register(id, keyCode, mods uint32) bool
	Unregister(id uint32)
	HideHUD()
}

type fifoEventQueue struct {
	ch     chan func()
	stop   chan struct{}
	exited chan struct{}
}

func newFIFOEventQueue() *fifoEventQueue {
	q := &fifoEventQueue{
		ch:     make(chan func(), 64),
		stop:   make(chan struct{}),
		exited: make(chan struct{}),
	}
	go func() {
		defer close(q.exited)
		for {
			select {
			case <-q.stop:
				return
			case fn := <-q.ch:
				if fn != nil {
					fn()
				}
			}
		}
	}()
	return q
}

func (q *fifoEventQueue) Enqueue(fn func()) {
	if q == nil || fn == nil {
		return
	}
	select {
	case q.ch <- fn:
	case <-q.stop:
	default:
	}
}

func (q *fifoEventQueue) Stop() {
	if q == nil {
		return
	}
	close(q.stop)
	<-q.exited
}

// hotkeyRouter decouples background op serialization (opMu) from Cocoa main-thread callbacks.
// Main-thread callbacks (Dispatch*) read strictly from atomic pointers and NEVER acquire opMu,
// making lock-inversion deadlocks with dispatch_sync(main_queue) impossible.
type hotkeyRouter struct {
	opMu          sync.Mutex
	started       bool
	triggerOn     bool
	triggerPreset keymap.Stage2TriggerID

	sinkPtr  atomic.Pointer[native.EventSink]
	queuePtr atomic.Pointer[fifoEventQueue]
}

func newHotkeyRouter() *hotkeyRouter {
	return &hotkeyRouter{}
}

func (r *hotkeyRouter) Start(sink native.EventSink, bridge carbonBridge) {
	r.opMu.Lock()
	defer r.opMu.Unlock()

	if sink != nil {
		s := sink
		r.sinkPtr.Store(&s)
	} else {
		r.sinkPtr.Store(nil)
	}
	if !r.started {
		r.started = true
		r.queuePtr.Store(newFIFOEventQueue())
		bridge.Init()
	}
}

func (r *hotkeyRouter) Stop(bridge carbonBridge) {
	r.opMu.Lock()
	defer r.opMu.Unlock()

	if !r.started {
		return
	}
	r.started = false
	r.sinkPtr.Store(nil)
	q := r.queuePtr.Swap(nil)

	bridge.HideHUD()
	bridge.Shutdown()
	if q != nil {
		q.Stop()
	}
}

func (r *hotkeyRouter) SetStage2Trigger(enabled bool, preset keymap.Stage2TriggerID, bridge carbonBridge) {
	r.opMu.Lock()
	defer r.opMu.Unlock()

	r.triggerOn = enabled
	r.triggerPreset = keymap.NormalizeStage2Trigger("darwin", preset)
	bridge.Unregister(carbonStage2TriggerID)
	if enabled {
		kc, mods := Stage2TriggerKeyAndMods(r.triggerPreset)
		_ = bridge.Register(carbonStage2TriggerID, kc, mods)
	}
}

func (r *hotkeyRouter) dispatch(fn func()) {
	if q := r.queuePtr.Load(); q != nil {
		q.Enqueue(fn)
	}
}

// DispatchHotKey runs on the Cocoa main thread and MUST remain 100% lock-free.
func (r *hotkeyRouter) DispatchHotKey(id uint32) {
	sinkBox := r.sinkPtr.Load()
	if sinkBox == nil || *sinkBox == nil {
		return
	}
	sink := *sinkBox
	if id == carbonStage2TriggerID {
		r.dispatch(sink.OnStage2Trigger)
	}
}

// DispatchStage2Key runs on the Cocoa main thread and MUST remain 100% lock-free.
func (r *hotkeyRouter) DispatchStage2Key(keyCode uint16, shiftDown bool) {
	sinkBox := r.sinkPtr.Load()
	if sinkBox == nil || *sinkBox == nil {
		return
	}
	if k := MapDarwinKeyCode(keyCode, shiftDown); k != keymap.KeyNone {
		sink := *sinkBox
		key := k
		r.dispatch(func() { sink.OnStage2Key(key) })
	}
}

// DispatchOutsideClick runs on the Cocoa main thread and MUST remain 100% lock-free.
func (r *hotkeyRouter) DispatchOutsideClick() {
	if sinkBox := r.sinkPtr.Load(); sinkBox != nil && *sinkBox != nil {
		sink := *sinkBox
		r.dispatch(sink.OnOutsideClick)
	}
}

// DispatchAppFocusChanged runs on the Cocoa main thread and MUST remain 100% lock-free.
func (r *hotkeyRouter) DispatchAppFocusChanged() {
	if sinkBox := r.sinkPtr.Load(); sinkBox != nil && *sinkBox != nil {
		sink := *sinkBox
		r.dispatch(sink.OnAppFocusChanged)
	}
}

// Stage2TriggerKeyAndMods returns the Carbon (keyCode, modifiers) pair for a macOS Quick Bar preset.
// Zero background polling — pure Carbon RegisterEventHotKey with 0.0% idle Energy Impact.
func Stage2TriggerKeyAndMods(preset keymap.Stage2TriggerID) (keyCode, mods uint32) {
	switch preset {
	case keymap.TriggerCtrlOptSpace:
		return 49, carbonControlKey | carbonOptionKey // Control + Option + Space
	case keymap.TriggerCtrlCmdBackslash:
		return 42, carbonControlKey | carbonCmdKey // Control + Command + \
	default:
		return 48, carbonOptionKey // Option + Tab (default)
	}
}

// MapDarwinKeyCode maps a physical macOS NSEvent.keyCode inside SpiceHUDPanel to PhysicalKey.
func MapDarwinKeyCode(kc uint16, shift bool) keymap.PhysicalKey {
	switch kc {
	case 12:
		return keymap.KeyGridTL
	case 13:
		return keymap.KeyGridTC
	case 14:
		return keymap.KeyGridTR
	case 0:
		return keymap.KeyGridML
	case 1:
		return keymap.KeyGridMC
	case 2:
		return keymap.KeyGridMR
	case 6:
		return keymap.KeyGridBL
	case 7:
		return keymap.KeyGridBC
	case 8:
		return keymap.KeyGridBR
	case 5:
		return keymap.KeyAutoCrop
	case 3, 46: // F or M
		return keymap.KeyFrame
	case 35:
		return keymap.KeyPause
	case 15:
		return keymap.KeyShuffle
	case 16:
		return keymap.KeySync
	case 34:
		return keymap.KeyInfo
	case 31:
		return keymap.KeyPreferences
	case 4:
		return keymap.KeyBossMode
	case 9, 123: // V or Left
		return keymap.KeyPrev
	case 11, 124: // B or Right
		return keymap.KeyNext
	case 126:
		return keymap.KeyFav
	case 125:
		return keymap.KeyBlock
	case 48:
		if shift {
			return keymap.KeyShiftTab
		}
		return keymap.KeyTab
	case 49: // Space
		return keymap.KeyAskChilli
	case 36, 53: // Return, Escape
		return keymap.KeyCommitClose
	case 29, 82:
		return keymap.KeyDigit0
	case 18, 83:
		return keymap.KeyDigit1
	case 19, 84:
		return keymap.KeyDigit2
	case 20, 85:
		return keymap.KeyDigit3
	case 21, 86:
		return keymap.KeyDigit4
	case 23, 87:
		return keymap.KeyDigit5
	case 22, 88:
		return keymap.KeyDigit6
	case 26, 89:
		return keymap.KeyDigit7
	case 28, 91:
		return keymap.KeyDigit8
	case 25, 92:
		return keymap.KeyDigit9
	default:
		return keymap.KeyNone
	}
}

// CocoaPillOrigin converts CoreGraphics Monitor.Bounds (top-left origin on primary display)
// into AppKit/Cocoa bottom-left origin coordinates for NSPanel placement.
func CocoaPillOrigin(monBounds image.Rectangle, primaryBoundsH, pillW, pillH int) (x, y float64) {
	cgX := float64(monBounds.Min.X) + float64(monBounds.Dx()-pillW)*0.5
	cgY := float64(monBounds.Max.Y - 48 - pillH)
	cocoaY := float64(primaryBoundsH) - cgY - float64(pillH)
	return cgX, cocoaY
}

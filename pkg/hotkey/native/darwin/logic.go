package darwin

import (
	"image"
	"strings"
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
	carbonStage1BaseID    = 100
)

// carbonBridge abstracts the main-thread Carbon CGo calls so the lock-free callback router
// can be deterministically race- and deadlock-tested on any OS without CGo.
type carbonBridge interface {
	Init()
	Shutdown()
	Register(id, keyCode, mods uint32) bool
	Unregister(id uint32)
	LookupASCII(lower byte) (uint16, bool)
	HideHUD()
}

// hotkeyRouter decouples background op serialization (opMu) from Cocoa main-thread callbacks.
// Main-thread callbacks (Dispatch*) read strictly from atomic pointers and NEVER acquire opMu,
// making lock-inversion deadlocks with dispatch_sync(main_queue) impossible.
type hotkeyRouter struct {
	opMu          sync.Mutex
	started       bool
	stage1Specs   []native.Stage1Binding
	registeredIDs []uint32
	triggerOn     bool
	triggerPreset keymap.Stage2TriggerID

	sinkPtr   atomic.Pointer[native.EventSink]
	stage1Ptr atomic.Pointer[map[uint32]keymap.ActionID]
}

func newHotkeyRouter() *hotkeyRouter {
	empty := make(map[uint32]keymap.ActionID)
	r := &hotkeyRouter{}
	r.stage1Ptr.Store(&empty)
	return r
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
	r.registeredIDs = nil
	empty := make(map[uint32]keymap.ActionID)
	r.stage1Ptr.Store(&empty)
	r.sinkPtr.Store(nil)

	bridge.HideHUD()
	bridge.Shutdown()
}

func (r *hotkeyRouter) SetStage1Bindings(bindings []native.Stage1Binding, bridge carbonBridge) []native.BindingFailure {
	r.opMu.Lock()
	defer r.opMu.Unlock()

	r.stage1Specs = append([]native.Stage1Binding(nil), bindings...)
	return r.rebindStage1Locked(bridge)
}

func (r *hotkeyRouter) OnLayoutChanged(bridge carbonBridge) {
	r.opMu.Lock()
	defer r.opMu.Unlock()

	if r.started && len(r.stage1Specs) > 0 {
		_ = r.rebindStage1Locked(bridge)
	}
}

func (r *hotkeyRouter) rebindStage1Locked(bridge carbonBridge) []native.BindingFailure {
	// Atomically publish empty map before unregistering old slots so concurrent main-thread
	// callbacks never observe stale IDs while Carbon slots are mid-update.
	empty := make(map[uint32]keymap.ActionID)
	r.stage1Ptr.Store(&empty)

	for _, id := range r.registeredIDs {
		bridge.Unregister(id)
	}
	r.registeredIDs = r.registeredIDs[:0]

	nextMap := make(map[uint32]keymap.ActionID, len(r.stage1Specs))
	var failures []native.BindingFailure
	for i, b := range r.stage1Specs {
		id := uint32(carbonStage1BaseID + i) //nolint:gosec // G115: bounded Stage 1 index
		kc := ResolveStage1KeyCode(b.Letter, b.DarwinFallbackKVK, bridge.LookupASCII)
		if bridge.Register(id, uint32(kc), carbonControlKey|carbonCmdKey) {
			nextMap[id] = b.Action
			r.registeredIDs = append(r.registeredIDs, id)
		} else {
			failures = append(failures, native.BindingFailure{
				Action: b.Action,
				Reason: "Carbon RegisterEventHotKey failed",
			})
		}
	}
	r.stage1Ptr.Store(&nextMap)
	return failures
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

// DispatchHotKey runs on the Cocoa main thread and MUST remain 100% lock-free.
func (r *hotkeyRouter) DispatchHotKey(id uint32) {
	sinkBox := r.sinkPtr.Load()
	if sinkBox == nil || *sinkBox == nil {
		return
	}
	sink := *sinkBox
	if id == carbonStage2TriggerID {
		go sink.OnStage2Trigger()
		return
	}
	if m := r.stage1Ptr.Load(); m != nil {
		if act, ok := (*m)[id]; ok {
			go sink.OnStage1Action(act)
		}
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
		go sink.OnStage2Key(k)
	}
}

// DispatchOutsideClick runs on the Cocoa main thread and MUST remain 100% lock-free.
func (r *hotkeyRouter) DispatchOutsideClick() {
	if sinkBox := r.sinkPtr.Load(); sinkBox != nil && *sinkBox != nil {
		sink := *sinkBox
		go sink.OnOutsideClick()
	}
}

// DispatchAppFocusChanged runs on the Cocoa main thread and MUST remain 100% lock-free.
func (r *hotkeyRouter) DispatchAppFocusChanged() {
	if sinkBox := r.sinkPtr.Load(); sinkBox != nil && *sinkBox != nil {
		sink := *sinkBox
		go sink.OnAppFocusChanged()
	}
}

// ResolveStage1KeyCode resolves a printed ASCII letter (e.g. 'Z' on German QWERTZ -> kVK 16)
// via the active layout lookup, falling back cleanly to fallbackKVK on arrows or CJK layouts.
func ResolveStage1KeyCode(letter byte, fallbackKVK uint16, lookup func(lowerASCII byte) (uint16, bool)) uint16 {
	if letter == 0 || lookup == nil {
		return fallbackKVK
	}
	lower := strings.ToLower(string([]byte{letter}))[0]
	if kc, ok := lookup(lower); ok {
		return kc
	}
	return fallbackKVK
}

// Stage2TriggerKeyAndMods returns the Carbon (keyCode, modifiers) pair for a macOS Stage 2 preset.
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
	case 49, 36, 53: // Space, Return, Escape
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

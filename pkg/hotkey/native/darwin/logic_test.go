package darwin

import (
	"image"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/core/keymap"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStage2TriggerKeyAndMods(t *testing.T) {
	// Default: Option + Tab (zero polling, zero battery impact)
	kc, mods := Stage2TriggerKeyAndMods(keymap.TriggerOptionTab)
	assert.Equal(t, uint32(48), kc)
	assert.Equal(t, uint32(carbonOptionKey), mods)

	kc2, mods2 := Stage2TriggerKeyAndMods(keymap.TriggerCtrlOptSpace)
	assert.Equal(t, uint32(49), kc2)
	assert.Equal(t, uint32(carbonControlKey|carbonOptionKey), mods2)

	kc3, mods3 := Stage2TriggerKeyAndMods(keymap.TriggerCtrlCmdBackslash)
	assert.Equal(t, uint32(42), kc3)
	assert.Equal(t, uint32(carbonControlKey|carbonCmdKey), mods3)
}

func TestMapDarwinKeyCode(t *testing.T) {
	cases := []struct {
		kc    uint16
		shift bool
		want  keymap.PhysicalKey
	}{
		{12, false, keymap.KeyGridTL},
		{13, false, keymap.KeyGridTC},
		{14, false, keymap.KeyGridTR},
		{0, false, keymap.KeyGridML},
		{1, false, keymap.KeyGridMC},
		{2, false, keymap.KeyGridMR},
		{6, false, keymap.KeyGridBL},
		{7, false, keymap.KeyGridBC},
		{8, false, keymap.KeyGridBR},
		{5, false, keymap.KeyAutoCrop},
		{3, false, keymap.KeyFrame},
		{46, false, keymap.KeyFrame}, // M also toggles frame inside Stage 2
		{35, false, keymap.KeyPause},
		{15, false, keymap.KeyShuffle},
		{16, false, keymap.KeySync},
		{34, false, keymap.KeyInfo},
		{31, false, keymap.KeyPreferences},
		{4, false, keymap.KeyBossMode},
		{9, false, keymap.KeyPrev},
		{11, false, keymap.KeyNext},
		{123, false, keymap.KeyPrev},
		{124, false, keymap.KeyNext},
		{126, false, keymap.KeyFav},
		{125, false, keymap.KeyBlock},
		{48, false, keymap.KeyTab},
		{48, true, keymap.KeyShiftTab},
		{49, false, keymap.KeyCommitClose},
		{36, false, keymap.KeyCommitClose},
		{53, false, keymap.KeyCommitClose},
		{29, false, keymap.KeyDigit0},
		{82, false, keymap.KeyDigit0},
		{18, false, keymap.KeyDigit1},
		{19, false, keymap.KeyDigit2},
		{20, false, keymap.KeyDigit3},
		{21, false, keymap.KeyDigit4},
		{23, false, keymap.KeyDigit5},
		{22, false, keymap.KeyDigit6},
		{26, false, keymap.KeyDigit7},
		{28, false, keymap.KeyDigit8},
		{25, false, keymap.KeyDigit9},
		{83, false, keymap.KeyDigit1},
		{84, false, keymap.KeyDigit2},
		{85, false, keymap.KeyDigit3},
		{86, false, keymap.KeyDigit4},
		{87, false, keymap.KeyDigit5},
		{88, false, keymap.KeyDigit6},
		{89, false, keymap.KeyDigit7},
		{91, false, keymap.KeyDigit8},
		{92, false, keymap.KeyDigit9},
		{255, false, keymap.KeyNone},
	}
	for _, tc := range cases {
		assert.Equal(t, tc.want, MapDarwinKeyCode(tc.kc, tc.shift), "kc=%d shift=%v", tc.kc, tc.shift)
	}
}

func TestCocoaPillOrigin(t *testing.T) {
	// Primary display 1728x1117 at (0,0): bottom-center pill 48pt above bottom
	x, y := CocoaPillOrigin(image.Rect(0, 0, 1728, 1117), 1117, 348, 60)
	assert.InDelta(t, 690.0, x, 0.01)
	assert.InDelta(t, 48.0, y, 0.01)

	// External ultrawide above primary: CG y in [-1440..0] -> Cocoa y = 1117 - (-48 - 60) - 60 = 1165
	x2, y2 := CocoaPillOrigin(image.Rect(-856, -1440, 2584, 0), 1117, 348, 60)
	assert.InDelta(t, 690.0, x2, 0.01)
	assert.InDelta(t, 1165.0, y2, 0.01)
}

type simMainThreadBridge struct {
	mu         sync.Mutex
	inits      int
	shutdowns  int
	hides      int
	registered map[uint32]uint32
	onRegBlock func(id uint32)
}

func (b *simMainThreadBridge) Init()     { b.mu.Lock(); b.inits++; b.mu.Unlock() }
func (b *simMainThreadBridge) Shutdown() { b.mu.Lock(); b.shutdowns++; b.mu.Unlock() }
func (b *simMainThreadBridge) HideHUD()  { b.mu.Lock(); b.hides++; b.mu.Unlock() }
func (b *simMainThreadBridge) Register(id, keyCode, _ uint32) bool {
	if b.onRegBlock != nil {
		b.onRegBlock(id)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.registered == nil {
		b.registered = make(map[uint32]uint32)
	}
	b.registered[id] = keyCode
	return true
}
func (b *simMainThreadBridge) Unregister(id uint32) {
	b.mu.Lock()
	delete(b.registered, id)
	b.mu.Unlock()
}

type spyDarwinSink struct {
	triggerCount atomic.Int32
	stage2Count  atomic.Int32
	outsideCount atomic.Int32
	focusCount   atomic.Int32
}

func (s *spyDarwinSink) OnStage2Trigger()               { s.triggerCount.Add(1) }
func (s *spyDarwinSink) OnStage2Key(keymap.PhysicalKey) { s.stage2Count.Add(1) }
func (s *spyDarwinSink) OnOutsideClick()                { s.outsideCount.Add(1) }
func (s *spyDarwinSink) OnAppFocusChanged()             { s.focusCount.Add(1) }

func TestHotkeyRouter_NoDeadlockWhenMainThreadFiresDuringBlockingTriggerRebind(t *testing.T) {
	router := newHotkeyRouter()
	sink := &spyDarwinSink{}

	// No-op when sink is nil before Start & nil queue helpers
	var nilQueue *fifoEventQueue
	nilQueue.Enqueue(func() {})
	nilQueue.Stop()
	router.DispatchHotKey(carbonStage2TriggerID)
	router.DispatchStage2Key(12, false)
	router.DispatchOutsideClick()
	router.DispatchAppFocusChanged()

	enteredSync := make(chan struct{})
	releaseMain := make(chan struct{})
	var blockOnce sync.Once

	bridge := &simMainThreadBridge{
		onRegBlock: func(id uint32) {
			if id == carbonStage2TriggerID {
				blockOnce.Do(func() {
					close(enteredSync)
					<-releaseMain
				})
			}
		},
	}

	router.Start(sink, bridge)

	rebindDone := make(chan struct{})
	go func() {
		defer close(rebindDone)
		router.SetStage2Trigger(true, keymap.TriggerOptionTab, bridge)
	}()

	// Wait until background goroutine holds opMu and is blocked inside simulated dispatch_sync(main_queue)
	<-enteredSync

	// Now simulate the Cocoa main thread firing EVERY callback BEFORE fulfilling dispatch_sync!
	// If any Dispatch* method acquired opMu, this would deadlock immediately.
	mainThreadCallbacksDone := make(chan struct{})
	go func() {
		router.DispatchHotKey(carbonStage2TriggerID)
		router.DispatchHotKey(999) // unknown ID ignored
		router.DispatchStage2Key(12, false)
		router.DispatchStage2Key(255, false) // KeyNone ignored cleanly
		router.DispatchOutsideClick()
		router.DispatchAppFocusChanged()
		close(mainThreadCallbacksDone)
	}()

	select {
	case <-mainThreadCallbacksDone:
	case <-time.After(time.Second):
		t.Fatal("DEADLOCK: main-thread hotkey callbacks blocked while background SetStage2Trigger held opMu")
	}

	close(releaseMain)
	<-rebindDone

	require.Eventually(t, func() bool {
		return sink.triggerCount.Load() >= 1 &&
			sink.stage2Count.Load() >= 1 &&
			sink.outsideCount.Load() >= 1 &&
			sink.focusCount.Load() >= 1
	}, time.Second, 5*time.Millisecond)

	// Nil sink & Stop idempotency
	router.Start(nil, bridge)
	router.Stop(bridge)
	router.Stop(bridge) // second Stop is a clean no-op
	assert.Equal(t, 1, bridge.inits)
	assert.Equal(t, 1, bridge.shutdowns)
	assert.Equal(t, 1, bridge.hides)
}

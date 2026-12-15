//go:build windows || (darwin && cgo)

package hotkey

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
)

type spyTargetedNavigator struct {
	nextCalls []int
	prevCalls []int
}

func (s *spyTargetedNavigator) SetNextWallpaper(mid int, _ bool) {
	s.nextCalls = append(s.nextCalls, mid)
}

func (s *spyTargetedNavigator) SetPreviousWallpaper(mid int, _ bool) {
	s.prevCalls = append(s.prevCalls, mid)
}

func TestTargetedNextAndPrevHotkeys_AreSilent(t *testing.T) {
	spy := &spyTargetedNavigator{}

	nextMsg := runTargetedNext(spy, 0)
	assert.Equal(t, []int{0}, spy.nextCalls)
	assert.Empty(t, nextMsg, "Targeted Next hotkey must be silent (no OS toast notification)")

	prevMsg := runTargetedPrev(spy, 1)
	assert.Equal(t, []int{1}, spy.prevCalls)
	assert.Empty(t, prevMsg, "Targeted Previous hotkey must be silent (no OS toast notification)")

	assert.Empty(t, runTargetedNext(nil, 0))
	assert.Empty(t, runTargetedPrev(nil, 0))
}

type spyEditionHotkeyController struct {
	allowFrame       bool
	allowFocus       bool
	focusActive      bool
	frameToggleMids  []int
	frameToggleMsg   string
	focusToggleCalls int
	focusErr         error
}

func (s *spyEditionHotkeyController) IsFrameToggleShortcutAllowed() bool { return s.allowFrame }
func (s *spyEditionHotkeyController) ToggleVirtualFrame(mid int) string {
	s.frameToggleMids = append(s.frameToggleMids, mid)
	return s.frameToggleMsg
}
func (s *spyEditionHotkeyController) IsFocusModeAllowed() bool { return s.allowFocus }
func (s *spyEditionHotkeyController) IsFocusModeActive() bool  { return s.focusActive }
func (s *spyEditionHotkeyController) ToggleFocusMode() error {
	s.focusToggleCalls++
	return s.focusErr
}

func TestFullOnlyHotkeys_FrameToggleFocusModeAndFocusSilence(t *testing.T) {
	// 1. Nil safety
	assert.Empty(t, runTargetedFrameToggle(nil, 0))
	runGlobalFocusModeToggle(nil)
	assert.False(t, isFocusModeSuppressed(nil))

	// 2. Spice Lite blocks both actions even if invoked directly
	liteSpy := &spyEditionHotkeyController{
		allowFrame:     false,
		allowFocus:     false,
		frameToggleMsg: "should not appear",
	}
	assert.Empty(t, runTargetedFrameToggle(liteSpy, 0))
	assert.Empty(t, liteSpy.frameToggleMids)

	runGlobalFocusModeToggle(liteSpy)
	assert.Zero(t, liteSpy.focusToggleCalls)

	// 3. Spice Full dispatches both actions cleanly when Focus Mode is inactive
	fullSpy := &spyEditionHotkeyController{
		allowFrame:     true,
		allowFocus:     true,
		focusActive:    false,
		frameToggleMsg: "Display 2: Virtual Frame On",
	}
	assert.False(t, isFocusModeSuppressed(fullSpy))
	msg := runTargetedFrameToggle(fullSpy, 1)
	assert.Equal(t, "Display 2: Virtual Frame On", msg)
	assert.Equal(t, []int{1}, fullSpy.frameToggleMids)

	runGlobalFocusModeToggle(fullSpy)
	assert.Equal(t, 1, fullSpy.focusToggleCalls)

	// 4. While Focus Mode is active, wallpaper hotkeys are suppressed silently (zero notification text),
	// while ToggleFocusMode itself remains operational to exit Focus Mode
	fullSpy.focusActive = true
	assert.True(t, isFocusModeSuppressed(fullSpy))
	assert.Empty(t, runTargetedFrameToggle(fullSpy, 1), "Frame shortcut must be completely silent during Focus Mode")
	assert.Equal(t, []int{1}, fullSpy.frameToggleMids, "ToggleVirtualFrame must not be dispatched when suppressed")

	fullSpy.focusErr = errors.New("simulated failure")
	runGlobalFocusModeToggle(fullSpy)
	assert.Equal(t, 2, fullSpy.focusToggleCalls)
}

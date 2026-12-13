//go:build windows || (darwin && cgo)

package hotkey

import (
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

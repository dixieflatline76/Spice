//go:build windows

package chillihost

import (
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWinOverlayHost_ConcurrentRunOnThreadAndClose_NeverHangs(t *testing.T) {
	// Under go test, NewNativeHost returns FakeHost automatically.
	_, isFake := NewNativeHost().(*FakeHost)
	assert.True(t, isFake)

	// Exercise the real locked Win32 window thread start, task marshaling, and concurrent Close()
	// (without calling ShowWindow so zero visible window appears on the developer's desktop).
	h := newWinOverlayHostRaw()
	require.NoError(t, h.Start(EventCallbacks{}))
	require.NoError(t, h.Start(EventCallbacks{})) // idempotent Start

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				_ = h.runOnThread(func() {})
				_ = h.Hide()
			}
		}()
	}

	require.NoError(t, h.Close())
	wg.Wait()
	require.NoError(t, h.Close()) // idempotent Close
}

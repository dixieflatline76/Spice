//go:build windows

package ui

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWinRTStoreReview_RejectsInvalidWindowHandlesSafely(t *testing.T) {
	shown, err := winrtRequestStoreRateAndReview(0)
	assert.False(t, shown)
	require.Error(t, err)

	shown, err = winrtRequestStoreRateAndReview(0xDEADBEEF)
	assert.False(t, shown)
	require.Error(t, err)
}

func TestWinRTHString_CreateAndDeleteRoundTrip(t *testing.T) {
	hs, err := createWinRTHString("Windows.Services.Store.StoreContext")
	require.NoError(t, err)
	require.NotZero(t, hs)
	deleteWinRTHString(hs)
}

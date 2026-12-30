package controller

import (
	"image"
	"testing"
	"time"

	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/core/keymap"
	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/native"
	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/native/fakehost"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestController_SpaceKeyAskChilliHandoff_FullAndLite(t *testing.T) {
	clk := fakehost.NewFakeClock(time.Unix(1_700_000_000, 0))
	host := fakehost.NewFakeHost()
	wp := fakehost.NewSpyWallpaperPort(
		native.MonitorSnapshot{ID: 0, Name: "Primary", Primary: true, Bounds: image.Rect(0, 0, 1920, 1080)},
		native.MonitorSnapshot{ID: 1, Name: "Secondary", Bounds: image.Rect(1920, 0, 3840, 1080)},
	)
	ctrl := New(host, wp, clk)

	// Full Edition: select display 2 via Digit2, press Space -> closes HUD and triggers Ask Chilli on monitor 1.
	ctrl.OnStage2Trigger()
	require.True(t, host.Stage2Armed)
	ctrl.OnStage2Key(keymap.KeyDigit2)
	ctrl.OnStage2Key(keymap.KeyAskChilli)
	assert.False(t, host.Stage2Armed)

	askChilliCalls := func() []fakehost.RecordedCall {
		var out []fakehost.RecordedCall
		for _, c := range wp.GetCalls() {
			if c.Method == "AskChilli" {
				out = append(out, c)
			}
		}
		return out
	}

	calls := askChilliCalls()
	require.Len(t, calls, 1)
	assert.Equal(t, 1, calls[0].MonitorID)

	// Lite Edition: AskChilliAllowed == false -> Space closes HUD cleanly without calling TriggerAskChilli.
	wp.AskChilliAllowed = false
	ctrl.OnStage2Trigger()
	require.True(t, host.Stage2Armed)
	ctrl.OnStage2Key(keymap.KeyAskChilli)
	assert.False(t, host.Stage2Armed)
	assert.Len(t, askChilliCalls(), 1)

	// Progressive Quick Bar onboarding: ShowZoneLabels propagates to HUDViewModel, and feature actions increment QuickBarActions
	// whereas Escape (KeyCommitClose) does not count as a feature action.
	wp.ShowZoneLabels = true
	wp.QuickBarActions = 0
	ctrl.OnStage2Trigger()
	assert.True(t, host.LastVM.ShowZoneLabels)
	assert.Equal(t, "SCREENS", host.LastVM.ZoneHeaders[0])
	ctrl.OnStage2Key(keymap.KeyNext)
	assert.Equal(t, 1, wp.QuickBarActions)
	ctrl.OnStage2Key(keymap.KeyCommitClose)
	assert.Equal(t, 1, wp.QuickBarActions)
}

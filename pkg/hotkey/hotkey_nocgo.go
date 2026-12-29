//go:build darwin && !cgo

package hotkey

import (
	"image"

	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/core/keymap"
	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/native"
)

// nocgoDarwinHost is a build-safe stub used when cross-analyzing darwin from non-cgo hosts (e.g. gopls on Windows/Linux).
type nocgoDarwinHost struct{}

func newPlatformHost() native.HostAdapter {
	return &nocgoDarwinHost{}
}

func (*nocgoDarwinHost) Capabilities() native.Capabilities                   { return 0 }
func (*nocgoDarwinHost) Start(native.EventSink) error                        { return nil }
func (*nocgoDarwinHost) Stop() error                                         { return nil }
func (*nocgoDarwinHost) SetStage2Trigger(bool, keymap.Stage2TriggerID) error { return nil }
func (*nocgoDarwinHost) ArmStage2AndShowHUD(native.HUDViewModel) error       { return nil }
func (*nocgoDarwinHost) UpdateHUD(native.HUDViewModel) error                 { return nil }
func (*nocgoDarwinHost) DisarmStage2AndHideHUD() error                       { return nil }
func (*nocgoDarwinHost) CursorAndGridLabels() (image.Point, bool, [9]string) {
	return image.Point{}, false, keymap.DefaultGridLabels()
}

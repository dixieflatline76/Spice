//go:build linux

package linux

import (
	"image"

	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/core/keymap"
	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/native"
)

// Host is a build-safe stub for Linux (v3.2 X11 XInput2 / Wayland GlobalShortcuts seam).
type Host struct{}

func NewHost() *Host { return &Host{} }

func (*Host) Capabilities() native.Capabilities { return 0 }
func (*Host) Start(native.EventSink) error      { return nil }
func (*Host) Stop() error                       { return nil }
func (*Host) SetStage1Bindings([]native.Stage1Binding) ([]native.BindingFailure, error) {
	return nil, nil
}
func (*Host) SetStage2Trigger(bool, keymap.Stage2TriggerID) error { return nil }
func (*Host) ArmStage2AndShowHUD(native.HUDViewModel) error       { return nil }
func (*Host) UpdateHUD(native.HUDViewModel) error                 { return nil }
func (*Host) DisarmStage2AndHideHUD() error                       { return nil }
func (*Host) CursorAndGridLabels() (image.Point, bool, [9]string) {
	return image.Point{}, false, keymap.DefaultGridLabels()
}

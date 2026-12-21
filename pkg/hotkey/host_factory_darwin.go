//go:build darwin && cgo

package hotkey

import (
	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/native"
	darwinhost "github.com/dixieflatline76/Spice/v3/pkg/hotkey/native/darwin"
)

func newPlatformHost() native.HostAdapter {
	return darwinhost.NewHost()
}

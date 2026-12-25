//go:build windows

package hotkey

import (
	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/native"
	winhost "github.com/dixieflatline76/Spice/v3/pkg/hotkey/native/windows"
)

func newPlatformHost() native.HostAdapter {
	return winhost.NewHost()
}

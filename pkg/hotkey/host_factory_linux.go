//go:build linux

package hotkey

import (
	"github.com/dixieflatline76/Spice/v3/pkg/hotkey/native"
	linuxhost "github.com/dixieflatline76/Spice/v3/pkg/hotkey/native/linux"
)

func newPlatformHost() native.HostAdapter {
	return linuxhost.NewHost()
}

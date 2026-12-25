package keymap

import (
	"fmt"
	"math/bits"
)

// ValidatePersistentChord enforces R1/R3: permanent OS hotkeys must never use 0 or 1 modifier
// (preventing Cmd+Q/Cmd+F/Alt+Arrow theft) and must avoid known OS-reserved chords.
func ValidatePersistentChord(osName string, mods Mods, key PhysicalKey) error {
	if key == KeyNone {
		return fmt.Errorf("persistent chord requires a non-empty key")
	}
	if bits.OnesCount8(uint8(mods)) < 2 {
		return fmt.Errorf("persistent chord must combine at least 2 modifiers (got %d)", mods)
	}

	switch osName {
	case "darwin":
		if mods == (ModCtrl | ModSuper) {
			switch key {
			case KeyCommitClose:
				return fmt.Errorf("Ctrl+Cmd+Space is reserved by macOS Emoji Picker")
			case KeyGridTL:
				return fmt.Errorf("Ctrl+Cmd+Q is reserved by macOS Lock Screen")
			case KeyGridMR:
				return fmt.Errorf("Ctrl+Cmd+D is reserved by macOS Dictionary Look Up")
			case KeyFrameLegacyF:
				return fmt.Errorf("Ctrl+Cmd+F is reserved by macOS Enter Full Screen")
			}
		}
	case "windows":
		if mods == (ModCtrl|ModAlt) && key == KeyDeleteOS {
			return fmt.Errorf("Ctrl+Alt+Del is reserved by Windows Secure Attention Sequence")
		}
	}
	return nil
}

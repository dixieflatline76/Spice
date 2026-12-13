//go:build !lite

package config

// IsLite returns true when the binary is built as Spice Lite (-tags lite).
// Full edition is the default for source, Mac App Store, and Microsoft Store builds.
func IsLite() bool { return false }

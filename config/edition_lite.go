//go:build lite

package config

// IsLite returns true when the binary is built as Spice Lite (-tags lite).
func IsLite() bool { return true }

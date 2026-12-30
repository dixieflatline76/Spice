//go:build !windows && !(darwin && cgo)

package chillihost

// NewNativeHost returns an in-memory stub host on unsupported platforms.
func NewNativeHost() OverlayHost {
	return NewFakeHost()
}

//go:build lite && (appstore || msstore)

package config

// Spice Lite must never be combined with Mac App Store (appstore) or
// Microsoft Store (msstore) build tags. Store builds are always Full edition.
var _ = spiceLiteCannotCombineWithStoreDistributionBuildTag

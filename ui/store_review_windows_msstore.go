//go:build windows && msstore

package ui

const storeManualReviewURI = "ms-windows-store://review/?ProductId=9NPBQ3C91WPF"

func platformRequestInAppStoreReview(nativeWindowHandle uintptr) (bool, error) {
	return winrtRequestStoreRateAndReview(nativeWindowHandle)
}

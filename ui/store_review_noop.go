//go:build !(windows && msstore) && !(darwin && appstore)

package ui

const storeManualReviewURI = ""

func platformRequestInAppStoreReview(_ uintptr) (bool, error) {
	return false, nil
}

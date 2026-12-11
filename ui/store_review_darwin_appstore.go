//go:build darwin && appstore

package ui

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework Foundation -framework AppKit -framework StoreKit

#import <Foundation/Foundation.h>
#import <AppKit/AppKit.h>
#import <StoreKit/StoreKit.h>
#import <dispatch/dispatch.h>
#include <stdint.h>

static void spiceRequestMacAppStoreReview(uintptr_t nsWindowPtr) {
	dispatch_async(dispatch_get_main_queue(), ^{
		@autoreleasepool {
			NSWindow *win = nil;
			for (NSWindow *candidate in [NSApp windows]) {
				if ((uintptr_t)candidate == nsWindowPtr) {
					win = candidate;
					break;
				}
			}
			if (win == nil) {
				win = [NSApp keyWindow];
			}
			if (win == nil) {
				win = [NSApp mainWindow];
			}
			if (win == nil || ![win isVisible]) {
				return;
			}

			SEL selWithVC = NSSelectorFromString(@"requestReviewInViewController:");
			NSViewController *vc = [win contentViewController];
			if (vc != nil && [SKStoreReviewController respondsToSelector:selWithVC]) {
				NSMethodSignature *sig = [SKStoreReviewController methodSignatureForSelector:selWithVC];
				if (sig != nil) {
					NSInvocation *inv = [NSInvocation invocationWithMethodSignature:sig];
					[inv setTarget:[SKStoreReviewController class]];
					[inv setSelector:selWithVC];
					[inv setArgument:&vc atIndex:2];
					[inv invoke];
					return;
				}
			}

#pragma clang diagnostic push
#pragma clang diagnostic ignored "-Wdeprecated-declarations"
			[SKStoreReviewController requestReview];
#pragma clang diagnostic pop
		}
	});
}
*/
import "C"

import "errors"

const storeManualReviewURI = "macappstores://apps.apple.com/app/id6760980759?action=write-review"

func platformRequestInAppStoreReview(nativeWindowHandle uintptr) (bool, error) {
	if nativeWindowHandle == 0 {
		return false, errors.New("missing NSWindow handle for SKStoreReviewController")
	}
	C.spiceRequestMacAppStoreReview(C.uintptr_t(nativeWindowHandle))
	return true, nil
}

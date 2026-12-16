//go:build darwin
// +build darwin

package ui

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework Foundation -framework AppKit

#import <AppKit/AppKit.h>
#import <dispatch/dispatch.h>

// transformToForeground promotes the app to Regular policy (visible Dock icon)
// and brings it to the foreground on the Cocoa main thread.
void transformToForeground(void) {
    dispatch_block_t block = ^{
        @autoreleasepool {
            [NSApp setActivationPolicy:NSApplicationActivationPolicyRegular];
            [NSApp activateIgnoringOtherApps:YES];
        }
    };
    if ([NSThread isMainThread]) {
        block();
    } else {
        dispatch_async(dispatch_get_main_queue(), block);
    }
}

// transformToBackground demotes the app to Accessory policy (no Dock icon,
// menu-bar NSStatusItem stays visible and interactive) on the Cocoa main thread.
// Crucially, it never calls activateIgnoringOtherApps:YES and yields active
// status if still active so macOS cleanly removes the Dock tile.
void transformToBackground(void) {
    dispatch_block_t block = ^{
        @autoreleasepool {
            [NSApp setActivationPolicy:NSApplicationActivationPolicyAccessory];
            if ([NSApp isActive]) {
                [NSApp deactivate];
            }
        }
    };
    if ([NSThread isMainThread]) {
        block();
    } else {
        dispatch_async(dispatch_get_main_queue(), block);
    }
}
*/
import "C"

import "fyne.io/fyne/v2"

// darwinOS implements the OS interface for macOS.
type darwinOS struct{}

// TransformToForeground changes the application to be a regular app with a Dock icon.
func (d *darwinOS) TransformToForeground() {
	C.transformToForeground()
}

// TransformToBackground changes the application to be a background-only accessory app.
func (d *darwinOS) TransformToBackground() {
	C.transformToBackground()
}

// getOS returns a new instance of the darwinOS struct.
func getOS() OS {
	return &darwinOS{}
}

// SetupLifecycle sets up OS-specific lifecycle hooks.
func (d *darwinOS) SetupLifecycle(app fyne.App, sa *SpiceApp) {
	if app == nil || sa == nil {
		return
	}
	app.Lifecycle().SetOnStarted(func() {
		// GLFW 3.4 unconditionally sets NSApplicationActivationPolicyRegular during
		// glfwInit(), overriding LSUIElement=true in Info.plist. If no Spice window
		// is open at startup (e.g., App Store headless-first launch), restore
		// Accessory policy on the main thread once GLFW has finished initializing.
		sa.ensureBackgroundIfIdle()
	})
}

// SetTrayTooltip is a no-op on macOS.
func (d *darwinOS) SetTrayTooltip(_ string) {
}

//go:build darwin && cgo

#import <Cocoa/Cocoa.h>
#import <CoreGraphics/CoreGraphics.h>
#include "darwin_bridge.h"

@interface SpiceHUDPanel : NSPanel
@end

@implementation SpiceHUDPanel
- (BOOL)canBecomeKeyWindow  { return YES; }
- (BOOL)canBecomeMainWindow { return NO; }

- (void)keyDown:(NSEvent *)event {
    int shiftDown = (event.modifierFlags & NSEventModifierFlagShift) != 0 ? 1 : 0;
    spiceDarwinOnStage2Key((uint16_t)event.keyCode, shiftDown);
}

// AppKit NSPanel silently closes on Escape unless cancelOperation: is overridden.
- (void)cancelOperation:(id)sender {
    (void)sender;
    spiceDarwinOnStage2Key(53, 0);
}
@end

@interface SpiceHUDDelegate : NSObject <NSWindowDelegate>
@end

@implementation SpiceHUDDelegate
- (void)windowDidResignKey:(NSNotification *)notification {
    (void)notification;
    spiceDarwinOnOutsideClick();
}

- (void)onActiveAppChanged:(NSNotification *)notification {
    (void)notification;
    spiceDarwinOnAppFocusChanged();
}
@end

static SpiceHUDPanel *gPanel = nil;
static NSImageView *gImageView = nil;
static SpiceHUDDelegate *gHUDDelegate = nil;

static void ensureHUDPanelOnMain(int logicalW, int logicalH) {
    if (gPanel != nil) {
        return;
    }
    gHUDDelegate = [[SpiceHUDDelegate alloc] init];
    // MUST pass NSWindowStyleMaskNonactivatingPanel at init time (AppKit bug if mutated later).
    NSRect rect = NSMakeRect(0, 0, logicalW, logicalH);
    gPanel = [[SpiceHUDPanel alloc]
        initWithContentRect:rect
                  styleMask:(NSWindowStyleMaskBorderless | NSWindowStyleMaskNonactivatingPanel)
                    backing:NSBackingStoreBuffered
                      defer:NO];
    gPanel.level = NSStatusWindowLevel;
    gPanel.collectionBehavior =
        NSWindowCollectionBehaviorCanJoinAllSpaces |
        NSWindowCollectionBehaviorFullScreenAuxiliary |
        NSWindowCollectionBehaviorTransient |
        NSWindowCollectionBehaviorIgnoresCycle;
    gPanel.hidesOnDeactivate = NO;
    gPanel.opaque = NO;
    gPanel.backgroundColor = NSColor.clearColor;
    gPanel.hasShadow = NO;
    gPanel.delegate = gHUDDelegate;

    gImageView = [[NSImageView alloc] initWithFrame:NSMakeRect(0, 0, logicalW, logicalH)];
    gImageView.imageScaling = NSImageScaleAxesIndependently;
    gPanel.contentView = gImageView;

    [[[NSWorkspace sharedWorkspace] notificationCenter]
        addObserver:gHUDDelegate
           selector:@selector(onActiveAppChanged:)
               name:NSWorkspaceDidActivateApplicationNotification
             object:nil];
}

static NSImage *imageFromPremulRGBA(NSData *pixelData, int pixW, int pixH, int logicalW, int logicalH) {
    CGColorSpaceRef cs = CGColorSpaceCreateDeviceRGB();
    CGDataProviderRef provider = CGDataProviderCreateWithCFData((__bridge CFDataRef)pixelData);
    CGImageRef cgImg = CGImageCreate(
        (size_t)pixW, (size_t)pixH, 8, 32, (size_t)(pixW * 4), cs,
        kCGBitmapByteOrderDefault | kCGImageAlphaPremultipliedLast,
        provider, NULL, false, kCGRenderingIntentDefault
    );
    NSImage *nsImg = nil;
    if (cgImg) {
        nsImg = [[NSImage alloc] initWithCGImage:cgImg size:NSMakeSize(logicalW, logicalH)];
        CGImageRelease(cgImg);
    }
    CGDataProviderRelease(provider);
    CGColorSpaceRelease(cs);
    return nsImg;
}

void spice_hud_show(double cocoaX, double cocoaY, int logicalW, int logicalH, const uint8_t *rgba, int pixW, int pixH) {
    @autoreleasepool {
        if (rgba == NULL || pixW <= 0 || pixH <= 0) {
            return;
        }
        NSData *copyData = [NSData dataWithBytes:rgba length:(NSUInteger)(pixW * pixH * 4)];
        dispatch_async(dispatch_get_main_queue(), ^{
            @autoreleasepool {
                ensureHUDPanelOnMain(logicalW, logicalH);
                [gImageView setFrame:NSMakeRect(0, 0, logicalW, logicalH)];
                gImageView.image = imageFromPremulRGBA(copyData, pixW, pixH, logicalW, logicalH);
                [gPanel setFrame:NSMakeRect(cocoaX, cocoaY, logicalW, logicalH) display:YES];
                // NEVER call activateIgnoringOtherApps: or makeKeyAndOrderFront: (preserves Accessory / zero Dock icon).
                [gPanel orderFrontRegardless];
                [gPanel makeKeyWindow];
            }
        });
    }
}

void spice_hud_update(double cocoaX, double cocoaY, int logicalW, int logicalH, const uint8_t *rgba, int pixW, int pixH) {
    @autoreleasepool {
        if (rgba == NULL || pixW <= 0 || pixH <= 0) {
            return;
        }
        NSData *copyData = [NSData dataWithBytes:rgba length:(NSUInteger)(pixW * pixH * 4)];
        dispatch_async(dispatch_get_main_queue(), ^{
            @autoreleasepool {
                if (gPanel == nil || !gPanel.isVisible) {
                    return;
                }
                [gImageView setFrame:NSMakeRect(0, 0, logicalW, logicalH)];
                gImageView.image = imageFromPremulRGBA(copyData, pixW, pixH, logicalW, logicalH);
                [gPanel setFrame:NSMakeRect(cocoaX, cocoaY, logicalW, logicalH) display:YES];
            }
        });
    }
}

void spice_hud_hide(void) {
    @autoreleasepool {
        dispatch_async(dispatch_get_main_queue(), ^{
            @autoreleasepool {
                if (gPanel != nil && gPanel.isVisible) {
                    [gPanel orderOut:nil];
                }
            }
        });
    }
}

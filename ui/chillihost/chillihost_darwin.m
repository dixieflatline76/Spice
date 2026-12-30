//go:build darwin && cgo

#import <Cocoa/Cocoa.h>
#import <CoreGraphics/CoreGraphics.h>
#include <stdlib.h>
#include <string.h>
#include "chillihost_darwin.h"

@interface SpiceChilliPanel : NSPanel
@end

@implementation SpiceChilliPanel
- (BOOL)canBecomeKeyWindow  { return YES; }
- (BOOL)canBecomeMainWindow { return NO; }

- (void)keyDown:(NSEvent *)event {
    @autoreleasepool {
        NSEventModifierFlags flags = event.modifierFlags;
        int cmd   = (flags & NSEventModifierFlagCommand) != 0 ? 1 : 0;
        int opt   = (flags & NSEventModifierFlagOption)  != 0 ? 1 : 0;
        int ctrl  = (flags & NSEventModifierFlagControl) != 0 ? 1 : 0;
        int shift = (flags & NSEventModifierFlagShift)   != 0 ? 1 : 0;
        const char *cstr = event.characters ? [event.characters UTF8String] : "";
        spiceChilliDarwinOnKeyDown((uint16_t)event.keyCode, (char *)(cstr ? cstr : ""), cmd, opt, ctrl, shift);
    }
}

- (BOOL)performKeyEquivalent:(NSEvent *)event {
    @autoreleasepool {
        if (event.type == NSEventTypeKeyDown) {
            NSEventModifierFlags flags = event.modifierFlags;
            BOOL cmd  = (flags & NSEventModifierFlagCommand) != 0;
            BOOL ctrl = (flags & NSEventModifierFlagControl) != 0;
            if (cmd && !ctrl) {
                uint16_t kc = (uint16_t)event.keyCode;
                if (kc == 0 || kc == 7 || kc == 8 || kc == 9 || kc == 51 || kc == 123 || kc == 124) {
                    [self keyDown:event];
                    return YES;
                }
            }
        }
        return [super performKeyEquivalent:event];
    }
}

- (void)cancelOperation:(id)sender {
    (void)sender;
    spiceChilliDarwinOnKeyDown(53, (char *)"", 0, 0, 0, 0);
}

- (void)mouseMoved:(NSEvent *)event {
    @autoreleasepool {
        NSPoint loc = event.locationInWindow;
        double topY = self.frame.size.height - loc.y;
        spiceChilliDarwinOnMouseMove((double)loc.x, topY);
    }
}

- (void)mouseDown:(NSEvent *)event {
    @autoreleasepool {
        NSPoint loc = event.locationInWindow;
        double topY = self.frame.size.height - loc.y;
        spiceChilliDarwinOnMouseDown((double)loc.x, topY);
    }
}
@end

@interface SpiceChilliDelegate : NSObject <NSWindowDelegate>
@end

@implementation SpiceChilliDelegate
- (void)windowDidResignKey:(NSNotification *)notification {
    (void)notification;
    spiceChilliDarwinOnFocusLost();
}

- (void)onActiveAppChanged:(NSNotification *)notification {
    (void)notification;
    spiceChilliDarwinOnFocusLost();
}
@end

static SpiceChilliPanel *gChilliPanel = nil;
static NSImageView *gChilliImageView = nil;
static SpiceChilliDelegate *gChilliDelegate = nil;

static NSScreen *screenForCGPoint(int cgX, int cgY) {
    NSArray<NSScreen *> *screens = [NSScreen screens];
    if (screens.count == 0) {
        return [NSScreen mainScreen];
    }
    CGFloat primaryH = screens[0].frame.size.height;
    NSPoint cocoaPt = NSMakePoint((CGFloat)cgX, primaryH - (CGFloat)cgY);
    for (NSScreen *sc in screens) {
        if (NSPointInRect(cocoaPt, sc.frame)) {
            return sc;
        }
    }
    return [NSScreen mainScreen] ?: screens[0];
}

static void ensureChilliPanelOnMain(int logicalW, int logicalH) {
    if (gChilliPanel != nil) {
        return;
    }
    gChilliDelegate = [[SpiceChilliDelegate alloc] init];
    NSRect rect = NSMakeRect(0, 0, logicalW, logicalH);
    gChilliPanel = [[SpiceChilliPanel alloc]
        initWithContentRect:rect
                  styleMask:(NSWindowStyleMaskBorderless | NSWindowStyleMaskNonactivatingPanel)
                    backing:NSBackingStoreBuffered
                      defer:NO];
    gChilliPanel.level = NSStatusWindowLevel;
    gChilliPanel.collectionBehavior =
        NSWindowCollectionBehaviorCanJoinAllSpaces |
        NSWindowCollectionBehaviorFullScreenAuxiliary |
        NSWindowCollectionBehaviorTransient |
        NSWindowCollectionBehaviorIgnoresCycle;
    gChilliPanel.hidesOnDeactivate = NO;
    gChilliPanel.opaque = NO;
    gChilliPanel.backgroundColor = NSColor.clearColor;
    gChilliPanel.hasShadow = NO;
    gChilliPanel.delegate = gChilliDelegate;

    gChilliImageView = [[NSImageView alloc] initWithFrame:NSMakeRect(0, 0, logicalW, logicalH)];
    gChilliImageView.imageScaling = NSImageScaleAxesIndependently;
    NSTrackingArea *trackingArea = [[NSTrackingArea alloc]
        initWithRect:NSZeroRect
             options:(NSTrackingMouseMoved | NSTrackingActiveAlways | NSTrackingInVisibleRect)
               owner:gChilliPanel
            userInfo:nil];
    [gChilliImageView addTrackingArea:trackingArea];
    gChilliPanel.contentView = gChilliImageView;

    [[[NSWorkspace sharedWorkspace] notificationCenter]
        addObserver:gChilliDelegate
           selector:@selector(onActiveAppChanged:)
               name:NSWorkspaceDidActivateApplicationNotification
             object:nil];
}

static NSImage *chilliImageFromPremulRGBA(NSData *pixelData, int pixW, int pixH, int logicalW, int logicalH) {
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

static NSRect computeCocoaChilliFrame(NSScreen *sc, int logicalW, int logicalH) {
    NSRect vis = sc ? sc.visibleFrame : NSMakeRect(0, 0, 1440, 900);
    CGFloat x = vis.origin.x + (vis.size.width - (CGFloat)logicalW) * 0.5;
    CGFloat topAnchorY = vis.origin.y + vis.size.height * 0.76 - (CGFloat)logicalH;
    if (topAnchorY < vis.origin.y + 12.0) {
        topAnchorY = vis.origin.y + 12.0;
    }
    return NSMakeRect(x, topAnchorY, (CGFloat)logicalW, (CGFloat)logicalH);
}

void spice_chilli_show(int cgCenterX, int cgCenterY, int logicalW, int logicalH, const uint8_t *rgba, int pixW, int pixH) {
    @autoreleasepool {
        if (rgba == NULL || pixW <= 0 || pixH <= 0) {
            return;
        }
        NSData *copyData = [NSData dataWithBytes:rgba length:(NSUInteger)(pixW * pixH * 4)];
        dispatch_async(dispatch_get_main_queue(), ^{
            @autoreleasepool {
                ensureChilliPanelOnMain(logicalW, logicalH);
                NSScreen *sc = screenForCGPoint(cgCenterX, cgCenterY);
                NSRect frame = computeCocoaChilliFrame(sc, logicalW, logicalH);
                [gChilliImageView setFrame:NSMakeRect(0, 0, logicalW, logicalH)];
                gChilliImageView.image = chilliImageFromPremulRGBA(copyData, pixW, pixH, logicalW, logicalH);
                [gChilliPanel setFrame:frame display:YES];
                [gChilliPanel orderFrontRegardless];
                [gChilliPanel makeKeyWindow];
            }
        });
    }
}

void spice_chilli_update(int cgCenterX, int cgCenterY, int logicalW, int logicalH, const uint8_t *rgba, int pixW, int pixH) {
    @autoreleasepool {
        if (rgba == NULL || pixW <= 0 || pixH <= 0) {
            return;
        }
        NSData *copyData = [NSData dataWithBytes:rgba length:(NSUInteger)(pixW * pixH * 4)];
        dispatch_async(dispatch_get_main_queue(), ^{
            @autoreleasepool {
                if (gChilliPanel == nil || !gChilliPanel.isVisible) {
                    return;
                }
                NSScreen *sc = screenForCGPoint(cgCenterX, cgCenterY);
                NSRect frame = computeCocoaChilliFrame(sc, logicalW, logicalH);
                [gChilliImageView setFrame:NSMakeRect(0, 0, logicalW, logicalH)];
                gChilliImageView.image = chilliImageFromPremulRGBA(copyData, pixW, pixH, logicalW, logicalH);
                [gChilliPanel setFrame:frame display:YES];
            }
        });
    }
}

void spice_chilli_hide(void) {
    @autoreleasepool {
        dispatch_async(dispatch_get_main_queue(), ^{
            @autoreleasepool {
                if (gChilliPanel != nil && gChilliPanel.isVisible) {
                    [gChilliPanel orderOut:nil];
                }
            }
        });
    }
}

double spice_chilli_backing_scale(int cgCenterX, int cgCenterY) {
    @autoreleasepool {
        __block double scale = 2.0;
        if ([NSThread isMainThread]) {
            NSScreen *sc = screenForCGPoint(cgCenterX, cgCenterY);
            if (sc != nil && sc.backingScaleFactor >= 1.0) {
                scale = (double)sc.backingScaleFactor;
            }
            return scale;
        }
        dispatch_sync(dispatch_get_main_queue(), ^{
            @autoreleasepool {
                NSScreen *sc = screenForCGPoint(cgCenterX, cgCenterY);
                if (sc != nil && sc.backingScaleFactor >= 1.0) {
                    scale = (double)sc.backingScaleFactor;
                }
            }
        });
        return scale;
    }
}

void spice_chilli_set_cursor(int kind) {
    @autoreleasepool {
        dispatch_async(dispatch_get_main_queue(), ^{
            @autoreleasepool {
                switch (kind) {
                case 1:
                    [[NSCursor IBeamCursor] set];
                    break;
                case 2:
                    [[NSCursor pointingHandCursor] set];
                    break;
                default:
                    [[NSCursor arrowCursor] set];
                    break;
                }
            }
        });
    }
}

char *spice_chilli_read_clipboard(void) {
    @autoreleasepool {
        if ([NSThread isMainThread]) {
            NSString *s = [[NSPasteboard generalPasteboard] stringForType:NSPasteboardTypeString];
            if (s == nil) {
                return NULL;
            }
            const char *utf8 = [s UTF8String];
            return utf8 ? strdup(utf8) : NULL;
        }
        __block char *out = NULL;
        dispatch_sync(dispatch_get_main_queue(), ^{
            @autoreleasepool {
                NSString *s = [[NSPasteboard generalPasteboard] stringForType:NSPasteboardTypeString];
                if (s != nil) {
                    const char *utf8 = [s UTF8String];
                    if (utf8 != NULL) {
                        out = strdup(utf8);
                    }
                }
            }
        });
        return out;
    }
}

void spice_chilli_write_clipboard(const char *utf8Text) {
    @autoreleasepool {
        if (utf8Text == NULL) {
            return;
        }
        NSString *s = [NSString stringWithUTF8String:utf8Text];
        if (s == nil) {
            return;
        }
        dispatch_async(dispatch_get_main_queue(), ^{
            @autoreleasepool {
                NSPasteboard *pb = [NSPasteboard generalPasteboard];
                [pb clearContents];
                [pb setString:s forType:NSPasteboardTypeString];
            }
        });
    }
}

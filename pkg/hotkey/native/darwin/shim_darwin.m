//go:build darwin && cgo

#import <Cocoa/Cocoa.h>
#import <Carbon/Carbon.h>
#import <CoreGraphics/CoreGraphics.h>
#include <string.h>
#include "darwin_bridge.h"

#define SPICE_MAX_HOTKEYS 64

typedef struct {
    uint32_t hkID;
    EventHotKeyRef ref;
} SpiceHotKeySlot;

static SpiceHotKeySlot gSlots[SPICE_MAX_HOTKEYS];
static EventHandlerRef gHandlerRef = NULL;
static BOOL gLayoutObserverInstalled = NO;

static void runOnMainSync(void (^block)(void)) {
    if ([NSThread isMainThread]) {
        @autoreleasepool {
            block();
        }
    } else {
        dispatch_sync(dispatch_get_main_queue(), ^{
            @autoreleasepool {
                block();
            }
        });
    }
}

static void runOnMainAsync(void (^block)(void)) {
    if ([NSThread isMainThread]) {
        @autoreleasepool {
            block();
        }
    } else {
        dispatch_async(dispatch_get_main_queue(), ^{
            @autoreleasepool {
                block();
            }
        });
    }
}

static OSStatus spiceCarbonHandler(EventHandlerCallRef nextHandler, EventRef theEvent, void *userData) {
    (void)nextHandler;
    (void)userData;
    EventHotKeyID hkID;
    if (GetEventParameter(theEvent, kEventParamDirectObject, typeEventHotKeyID, NULL, sizeof(hkID), NULL, &hkID) == noErr) {
        spiceDarwinOnHotKey((uint32_t)hkID.id);
    }
    return noErr;
}

static void spiceLayoutChangedCB(CFNotificationCenterRef center, void *observer, CFStringRef name, const void *object, CFDictionaryRef userInfo) {
    (void)center; (void)observer; (void)name; (void)object; (void)userInfo;
    spiceDarwinOnLayoutChanged();
}

void spice_hk_init(void) {
    runOnMainSync(^{
        if (gHandlerRef == NULL) {
            EventTypeSpec spec = {kEventClassKeyboard, kEventHotKeyPressed};
            InstallApplicationEventHandler(&spiceCarbonHandler, 1, &spec, NULL, &gHandlerRef);
        }
        if (!gLayoutObserverInstalled) {
            CFNotificationCenterAddObserver(
                CFNotificationCenterGetDistributedCenter(),
                NULL,
                spiceLayoutChangedCB,
                kTISNotifySelectedKeyboardInputSourceChanged,
                NULL,
                CFNotificationSuspensionBehaviorDeliverImmediately
            );
            gLayoutObserverInstalled = YES;
        }
    });
}

void spice_hk_unregister_all(void) {
    runOnMainAsync(^{
        for (int i = 0; i < SPICE_MAX_HOTKEYS; i++) {
            if (gSlots[i].ref != NULL) {
                UnregisterEventHotKey(gSlots[i].ref);
                gSlots[i].ref = NULL;
                gSlots[i].hkID = 0;
            }
        }
    });
}

void spice_hk_shutdown(void) {
    spice_hk_unregister_all();
}

int spice_hk_register(uint32_t hkID, uint32_t keyCode, uint32_t modifiers) {
    __block int result = -1;
    runOnMainSync(^{
        // Unregister existing slot if reusing hkID
        for (int i = 0; i < SPICE_MAX_HOTKEYS; i++) {
            if (gSlots[i].ref != NULL && gSlots[i].hkID == hkID) {
                UnregisterEventHotKey(gSlots[i].ref);
                gSlots[i].ref = NULL;
                gSlots[i].hkID = 0;
            }
        }
        int freeIdx = -1;
        for (int i = 0; i < SPICE_MAX_HOTKEYS; i++) {
            if (gSlots[i].ref == NULL) {
                freeIdx = i;
                break;
            }
        }
        if (freeIdx < 0) {
            return;
        }
        EventHotKeyID cid;
        cid.signature = 'SPCE';
        cid.id = hkID;
        EventHotKeyRef ref = NULL;
        OSStatus st = RegisterEventHotKey(keyCode, modifiers, cid, GetApplicationEventTarget(), 0, &ref);
        if (st == noErr && ref != NULL) {
            gSlots[freeIdx].hkID = hkID;
            gSlots[freeIdx].ref = ref;
            result = 0;
        }
    });
    return result;
}

void spice_hk_unregister(uint32_t hkID) {
    runOnMainSync(^{
        for (int i = 0; i < SPICE_MAX_HOTKEYS; i++) {
            if (gSlots[i].ref != NULL && gSlots[i].hkID == hkID) {
                UnregisterEventHotKey(gSlots[i].ref);
                gSlots[i].ref = NULL;
                gSlots[i].hkID = 0;
            }
        }
    });
}

int spice_hk_lookup_ascii_keycode(uint8_t lowerASCII) {
    __block int found = -1;
    runOnMainSync(^{
        TISInputSourceRef src = TISCopyCurrentKeyboardLayoutInputSource();
        if (!src) return;
        CFDataRef data = (CFDataRef)TISGetInputSourceProperty(src, kTISPropertyUnicodeKeyLayoutData);
        if (data) {
            const UCKeyboardLayout *layout = (const UCKeyboardLayout *)CFDataGetBytePtr(data);
            for (UInt16 kc = 0; kc < 128; kc++) {
                UInt32 deadState = 0;
                UniChar chars[4];
                UniCharCount len = 0;
                OSStatus st = UCKeyTranslate(layout, kc, kUCKeyActionDisplay, 0, LMGetKbdType(),
                                             kUCKeyTranslateNoDeadKeysBit, &deadState, 4, &len, chars);
                if (st == noErr && len == 1) {
                    NSString *s = [[NSString stringWithCharacters:chars length:1] lowercaseString];
                    const char *utf8 = s.UTF8String;
                    if (utf8 && utf8[0] == (char)lowerASCII && utf8[1] == '\0') {
                        found = (int)kc;
                        break;
                    }
                }
            }
        }
        CFRelease(src);
    });
    return found;
}

void spice_hk_grid_labels(char outBuf[9][8]) {
    memset(outBuf, 0, 9 * 8);
    runOnMainSync(^{
        const UInt16 gridCodes[9] = {12, 13, 14, 0, 1, 2, 6, 7, 8};
        TISInputSourceRef src = TISCopyCurrentKeyboardLayoutInputSource();
        if (!src) return;
        CFDataRef data = (CFDataRef)TISGetInputSourceProperty(src, kTISPropertyUnicodeKeyLayoutData);
        if (data) {
            const UCKeyboardLayout *layout = (const UCKeyboardLayout *)CFDataGetBytePtr(data);
            for (int i = 0; i < 9; i++) {
                UInt32 deadState = 0;
                UniChar chars[4];
                UniCharCount len = 0;
                OSStatus st = UCKeyTranslate(layout, gridCodes[i], kUCKeyActionDisplay, 0, LMGetKbdType(),
                                             kUCKeyTranslateNoDeadKeysBit, &deadState, 4, &len, chars);
                if (st == noErr && len > 0) {
                    NSString *s = [[NSString stringWithCharacters:chars length:1] uppercaseString];
                    const char *utf8 = s.UTF8String;
                    if (utf8) {
                        strncpy(outBuf[i], utf8, 7);
                        outBuf[i][7] = '\0';
                    }
                }
            }
        }
        CFRelease(src);
    });
}

int spice_hk_cursor_pos(int *outX, int *outY) {
    CGEventRef ev = CGEventCreate(NULL);
    if (!ev) return -1;
    CGPoint pt = CGEventGetLocation(ev);
    CFRelease(ev);
    if (outX) *outX = (int)pt.x;
    if (outY) *outY = (int)pt.y;
    return 0;
}

int spice_hk_primary_height(void) {
    CGRect b = CGDisplayBounds(CGMainDisplayID());
    return (int)b.size.height;
}

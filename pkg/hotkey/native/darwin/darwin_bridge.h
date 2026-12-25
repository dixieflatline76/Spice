#ifndef SPICE_DARWIN_HOTKEY_BRIDGE_H
#define SPICE_DARWIN_HOTKEY_BRIDGE_H

#include <stdint.h>

void spice_hk_init(void);
void spice_hk_shutdown(void);
int  spice_hk_register(uint32_t hkID, uint32_t keyCode, uint32_t modifiers);
void spice_hk_unregister(uint32_t hkID);
void spice_hk_unregister_all(void);

int  spice_hk_lookup_ascii_keycode(uint8_t lowerASCII);
void spice_hk_grid_labels(char outBuf[9][8]);
int  spice_hk_cursor_pos(int *outX, int *outY);
int  spice_hk_primary_height(void);

void spice_hud_show(double cocoaX, double cocoaY, int logicalW, int logicalH, const uint8_t *rgba, int pixW, int pixH);
void spice_hud_update(double cocoaX, double cocoaY, int logicalW, int logicalH, const uint8_t *rgba, int pixW, int pixH);
void spice_hud_hide(void);

// Go-exported callbacks invoked from shim_darwin.m / hud_darwin.m
extern void spiceDarwinOnHotKey(uint32_t hkID);
extern void spiceDarwinOnStage2Key(uint16_t keyCode, int shiftDown);
extern void spiceDarwinOnOutsideClick(void);
extern void spiceDarwinOnAppFocusChanged(void);
extern void spiceDarwinOnLayoutChanged(void);

#endif

#ifndef SPICE_CHILLIHOST_DARWIN_H
#define SPICE_CHILLIHOST_DARWIN_H

#include <stdint.h>

void spice_chilli_show(int cgCenterX, int cgCenterY, int logicalW, int logicalH, const uint8_t *rgba, int pixW, int pixH);
void spice_chilli_update(int cgCenterX, int cgCenterY, int logicalW, int logicalH, const uint8_t *rgba, int pixW, int pixH);
void spice_chilli_hide(void);
double spice_chilli_backing_scale(int cgCenterX, int cgCenterY);
void spice_chilli_set_cursor(int kind);
char *spice_chilli_read_clipboard(void);
void spice_chilli_write_clipboard(const char *utf8Text);

// Go callbacks exported by host_darwin.go (lock-free atomic router):
extern void spiceChilliDarwinOnKeyDown(uint16_t keyCode, char *utf8Chars, int cmd, int opt, int ctrl, int shift);
extern void spiceChilliDarwinOnMouseMove(double lx, double ly);
extern void spiceChilliDarwinOnMouseDown(double lx, double ly);
extern void spiceChilliDarwinOnFocusLost(void);

#endif

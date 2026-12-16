#ifndef WALLPAPER_NATIVE_H
#define WALLPAPER_NATIVE_H

// NativeMonitorInfo carries screen metadata from Objective-C to Go.
typedef struct {
    int index;
    int boundsX; // Quartz global origin X in points (top-left origin; matches GLFW GetPos & CGEventGetLocation)
    int boundsY; // Quartz global origin Y in points
    int boundsW; // Width in points
    int boundsH; // Height in points
    int width;        // Backing pixels (frame.width * backingScaleFactor)
    int height;       // Backing pixels (frame.height * backingScaleFactor)
    int nativeWidth;  // Physical panel native mode width (0 if unavailable)
    int nativeHeight; // Physical panel native mode height (0 if unavailable)
    double scale;     // NSScreen backingScaleFactor (1.0 for standard, 2.0 for Retina/HiDPI)
    char name[256];
    char deviceID[128]; // Persistent hardware display key (vendor-model-serial/unit)
} NativeMonitorInfo;

// nativeGetScreenCount returns the number of connected screens via [NSScreen screens].
int nativeGetScreenCount(void);

// nativeGetScreenInfo fills info for the screen at the given index.
// Returns 0 on success, -1 if index is out of bounds.
int nativeGetScreenInfo(int index, NativeMonitorInfo *info);

// nativeSetWallpaper sets the desktop wallpaper for the screen at the given index.
// Returns 0 on success, -1 if index is out of bounds, -2 if NSWorkspace fails.
int nativeSetWallpaper(const char *imagePath, int screenIndex);

int nativeGetCursorPos(int *x, int *y);
int nativeScreensHaveSeparateSpaces(void);

#endif

package wallpaper

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestResolveMacOSMonitorPixels(t *testing.T) {
	tests := []struct {
		name               string
		backingW, backingH int
		nativeW, nativeH   int
		scale              float64
		wantW, wantH       int
	}{
		{
			name:     "MacBook Pro 14 default Retina matches physical panel",
			backingW: 3024, backingH: 1964,
			nativeW: 3024, nativeH: 1964,
			scale: 2.0,
			wantW: 3024, wantH: 1964,
		},
		{
			name:     "MacBook Pro 14 More Space scaled HiDPI clamps to physical panel",
			backingW: 3600, backingH: 2338,
			nativeW: 3024, nativeH: 1964,
			scale: 2.0,
			wantW: 3024, wantH: 1964,
		},
		{
			name:     "MacBook Pro 14 Larger Text scaled HiDPI resolves to physical panel",
			backingW: 2294, backingH: 1490,
			nativeW: 3024, nativeH: 1964,
			scale: 2.0,
			wantW: 3024, wantH: 1964,
		},
		{
			name:     "External 4K at Looks Like 1440p resolves to 4K physical instead of 5K",
			backingW: 5120, backingH: 2880,
			nativeW: 3840, nativeH: 2160,
			scale: 2.0,
			wantW: 3840, wantH: 2160,
		},
		{
			name:     "External 5K at Looks Like 1440p stays 5K",
			backingW: 5120, backingH: 2880,
			nativeW: 5120, nativeH: 2880,
			scale: 2.0,
			wantW: 5120, wantH: 2880,
		},
		{
			name:     "Rotated portrait 4K at Looks Like 1440x2560 aligns native orientation",
			backingW: 2880, backingH: 5120,
			nativeW: 3840, nativeH: 2160,
			scale: 2.0,
			wantW: 2160, wantH: 3840,
		},
		{
			name:     "Non-HiDPI 1x ultrawide keeps exact backing resolution",
			backingW: 3440, backingH: 1440,
			nativeW: 3440, nativeH: 1440,
			scale: 1.0,
			wantW: 3440, wantH: 1440,
		},
		{
			name:     "Non-HiDPI 1x lower active mode is not inflated to panel native",
			backingW: 1920, backingH: 1080,
			nativeW: 3840, nativeH: 2160,
			scale: 1.0,
			wantW: 1920, wantH: 1080,
		},
		{
			name:     "Notchless 16:10 native-width HiDPI preserves active aspect",
			backingW: 3024, backingH: 1890,
			nativeW: 3024, nativeH: 1964,
			scale: 2.0,
			wantW: 3024, wantH: 1890,
		},
		{
			name:     "Oversampled notchless 16:10 scaled HiDPI fits inside panel preserving aspect",
			backingW: 3600, backingH: 2250,
			nativeW: 3024, nativeH: 1964,
			scale: 2.0,
			wantW: 3024, wantH: 1890,
		},
		{
			name:     "Oversampled tall letterboxed HiDPI fits inside panel preserving aspect",
			backingW: 2400, backingH: 2400,
			nativeW: 3024, nativeH: 1964,
			scale: 2.0,
			wantW: 1964, wantH: 1964,
		},
		{
			name:     "Missing native dimensions falls back to backing pixels",
			backingW: 2732, backingH: 2048,
			nativeW: 0, nativeH: 0,
			scale: 2.0,
			wantW: 2732, wantH: 2048,
		},
		{
			name:     "Zero backing dimensions returns zero",
			backingW: 0, backingH: 0,
			nativeW: 3024, nativeH: 1964,
			scale: 2.0,
			wantW: 0, wantH: 0,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotW, gotH := resolveMacOSMonitorPixels(tc.backingW, tc.backingH, tc.nativeW, tc.nativeH, tc.scale)
			assert.Equal(t, tc.wantW, gotW)
			assert.Equal(t, tc.wantH, gotH)
		})
	}
}

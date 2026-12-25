package minimap

import (
	"image"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNormalize_EmptyAndDegenerate(t *testing.T) {
	assert.Nil(t, Normalize(nil, 88, 38, 2))
	assert.Nil(t, Normalize([]DisplayBounds{}, 88, 38, 2))
	assert.Nil(t, Normalize([]DisplayBounds{{ID: 0, Rect: image.Rect(0, 0, 1920, 1080)}}, 0, 38, 2))

	// Zero-size rect falls back safely without NaN/Inf/panic
	res := Normalize([]DisplayBounds{{ID: 0, Rect: image.Rectangle{}}}, 88, 38, 2)
	require.Len(t, res, 1)
	assert.GreaterOrEqual(t, res[0].W, 14.0)
	assert.GreaterOrEqual(t, res[0].H, 10.0)
}

func TestNormalize_SingleAndMultiMonitorNegativeOffsets(t *testing.T) {
	// Single monitor centered inside box
	single := Normalize([]DisplayBounds{
		{ID: 0, Rect: image.Rect(0, 0, 2560, 1440)},
	}, 88, 38, 2)
	require.Len(t, single, 1)
	assert.Equal(t, 0, single[0].ID)
	assert.GreaterOrEqual(t, single[0].X, 0.0)
	assert.GreaterOrEqual(t, single[0].Y, 0.0)
	assert.LessOrEqual(t, single[0].X+single[0].W, 88.01)
	assert.LessOrEqual(t, single[0].Y+single[0].H, 38.01)

	// Mixed desk: negative-offset top ultrawide + bottom laptop + right vertical portrait
	desk := []DisplayBounds{
		{ID: 0, Rect: image.Rect(0, 0, 1728, 1117)},        // Laptop (bottom)
		{ID: 1, Rect: image.Rect(-856, -1440, 2584, 0)},    // Ultrawide (top-left/center)
		{ID: 2, Rect: image.Rect(2584, -1440, 4024, 1120)}, // Vertical portrait (right)
	}
	out := Normalize(desk, 88, 38, 2)
	require.Len(t, out, 3)

	// Ultrawide (ID 1) is above Laptop (ID 0) and left of Vertical Portrait (ID 2)
	assert.Less(t, out[1].Y, out[0].Y)
	assert.Less(t, out[1].X, out[2].X)
	assert.Less(t, out[0].X, out[2].X)

	// Vertical portrait should be taller than ultrawide
	assert.Greater(t, out[2].H, out[1].H)

	// All boxes fit within [0..boxW] x [0..boxH] and respect minimum legibility
	for _, r := range out {
		assert.GreaterOrEqual(t, r.W, 10.0)
		assert.GreaterOrEqual(t, r.H, 10.0)
		assert.GreaterOrEqual(t, r.X, 0.0)
		assert.GreaterOrEqual(t, r.Y, 0.0)
		assert.LessOrEqual(t, r.X+r.W, 88.5)
		assert.LessOrEqual(t, r.Y+r.H, 38.5)
	}

	// Extreme wide-chain clamping inside tiny bounding box exercises boxW/boxH clamp guards
	many := []DisplayBounds{
		{ID: 0, Rect: image.Rect(0, 0, 1920, 1080)},
		{ID: 1, Rect: image.Rect(1920, 0, 3840, 1080)},
		{ID: 2, Rect: image.Rect(3840, 0, 5760, 1080)},
		{ID: 3, Rect: image.Rect(5760, 0, 7680, 1080)},
		{ID: 4, Rect: image.Rect(7680, 0, 9600, 1080)},
		{ID: 5, Rect: image.Rect(9600, 0, 11520, 1080)},
	}
	clamped := Normalize(many, 40, 14, 2)
	require.Len(t, clamped, 6)
	for _, r := range clamped {
		assert.LessOrEqual(t, r.X+r.W, 40.01)
		assert.LessOrEqual(t, r.Y+r.H, 14.01)
	}
}

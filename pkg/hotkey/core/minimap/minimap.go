package minimap

import (
	"image"
	"math"
)

// DisplayBounds pairs Spice's Monitor.ID with its desktop coordinate Bounds.
type DisplayBounds struct {
	ID   int
	Rect image.Rectangle
}

// NormRect is a proportional display rectangle fitted inside the HUD's mini-map box.
type NormRect struct {
	ID         int
	X, Y, W, H float64
}

const (
	minBoxW = 14.0
	minBoxH = 10.0
)

// Normalize projects arbitrary multi-monitor desktop rectangles (including negative offsets
// and mixed portrait/ultrawide monitors) into [0..boxW] x [0..boxH] preserving aspect ratio
// and spatial arrangement with a small visual gap between touching monitors.
func Normalize(displays []DisplayBounds, boxW, boxH, gap float64) []NormRect {
	if len(displays) == 0 || boxW <= 0 || boxH <= 0 {
		return nil
	}

	sanitized := make([]image.Rectangle, len(displays))
	minX, minY := math.MaxFloat64, math.MaxFloat64
	maxX, maxY := -math.MaxFloat64, -math.MaxFloat64

	for i, d := range displays {
		r := d.Rect
		if r.Dx() <= 0 || r.Dy() <= 0 {
			r = image.Rect(i*1920, 0, (i+1)*1920, 1080)
		}
		sanitized[i] = r
		if float64(r.Min.X) < minX {
			minX = float64(r.Min.X)
		}
		if float64(r.Min.Y) < minY {
			minY = float64(r.Min.Y)
		}
		if float64(r.Max.X) > maxX {
			maxX = float64(r.Max.X)
		}
		if float64(r.Max.Y) > maxY {
			maxY = float64(r.Max.Y)
		}
	}

	spanW := maxX - minX
	spanH := maxY - minY
	if spanW <= 0 {
		spanW = 1
	}
	if spanH <= 0 {
		spanH = 1
	}

	scale := math.Min(boxW/spanW, boxH/spanH)
	usedW := spanW * scale
	usedH := spanH * scale
	offsetX := (boxW - usedW) * 0.5
	offsetY := (boxH - usedH) * 0.5

	halfGap := math.Max(0, gap*0.5)
	out := make([]NormRect, len(displays))
	for i, d := range displays {
		r := sanitized[i]
		x := offsetX + (float64(r.Min.X)-minX)*scale
		y := offsetY + (float64(r.Min.Y)-minY)*scale
		w := float64(r.Dx()) * scale
		h := float64(r.Dy()) * scale

		if len(displays) > 1 {
			x += halfGap
			y += halfGap
			w = math.Max(minBoxW*0.75, w-gap)
			h = math.Max(minBoxH, h-gap)
		} else {
			w = math.Max(minBoxW, w)
			h = math.Max(minBoxH, h)
		}

		if x < 0 {
			x = 0
		}
		if y < 0 {
			y = 0
		}
		if x+w > boxW {
			w = math.Max(1, boxW-x)
		}
		if y+h > boxH {
			h = math.Max(1, boxH-y)
		}

		out[i] = NormRect{
			ID: d.ID,
			X:  x,
			Y:  y,
			W:  w,
			H:  h,
		}
	}
	return out
}

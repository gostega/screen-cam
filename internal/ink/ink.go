// Package ink draws smooth-edged shapes onto a picture: what the annotation
// marks and the toolbar's icons are made of. Everything stays inside
// dst.Bounds(), so drawing on a SubImage repaints just that part.
package ink

import (
	"image"
	"image/color"
	"image/draw"
	"math"

	"golang.org/x/image/vector"
)

// P is a point in the picture, in pixels.
type P struct{ X, Y float64 }

// Shape is the area covered by any of its polygons, less its holes.
type Shape struct{ polys [][]P }

// Add covers poly, whichever way round its points go.
func (s *Shape) Add(poly []P) { s.polys = append(s.polys, turned(poly, true)) }

// Hole uncovers poly, which must lie inside exactly one added polygon.
func (s *Shape) Hole(poly []P) { s.polys = append(s.polys, turned(poly, false)) }

// turned is poly with its points going clockwise or not. The rasterizer sums
// signed areas, so direction is what makes a polygon add or take away.
func turned(poly []P, clockwise bool) []P {
	area := 0.0
	for i, p := range poly {
		q := poly[(i+1)%len(poly)]
		area += p.X*q.Y - q.X*p.Y
	}
	if (area > 0) == clockwise {
		return poly
	}
	out := make([]P, len(poly))
	for i, p := range poly {
		out[len(poly)-1-i] = p
	}
	return out
}

// Bounds is the whole pixels the shape touches.
func (s *Shape) Bounds() image.Rectangle {
	if len(s.polys) == 0 {
		return image.Rectangle{}
	}
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, poly := range s.polys {
		for _, p := range poly {
			x0, y0, x1, y1 = min(x0, p.X), min(y0, p.Y), max(x1, p.X), max(y1, p.Y)
		}
	}
	return image.Rect(int(math.Floor(x0)), int(math.Floor(y0)), int(math.Ceil(x1)), int(math.Ceil(y1)))
}

// Fill paints the shape in one colour.
func (s *Shape) Fill(dst *image.RGBA, c color.Color) {
	b := s.Bounds()
	if !b.Overlaps(dst.Bounds()) {
		return
	}
	z := vector.NewRasterizer(b.Dx(), b.Dy())
	at := func(p P) (float32, float32) { return float32(p.X - float64(b.Min.X)), float32(p.Y - float64(b.Min.Y)) }
	for _, poly := range s.polys {
		z.MoveTo(at(poly[0]))
		for _, p := range poly[1:] {
			z.LineTo(at(p))
		}
		z.ClosePath()
	}
	// The rasterizer writes to all of the rectangle it is given, so it gets a
	// mask of its own, and the clipped drawing is left to image/draw.
	mask := image.NewAlpha(image.Rect(0, 0, b.Dx(), b.Dy()))
	z.Draw(mask, mask.Bounds(), image.Opaque, image.Point{})
	draw.DrawMask(dst, b, image.NewUniform(c), image.Point{}, mask, image.Point{}, draw.Over)
}

// Ellipse is the polygon round (cx, cy).
func Ellipse(cx, cy, rx, ry float64) []P {
	n := max(16, min(256, int(max(rx, ry)*2)))
	out := make([]P, n)
	for i := range out {
		s, c := math.Sincos(2 * math.Pi * float64(i) / float64(n))
		out[i] = P{cx + rx*c, cy + ry*s}
	}
	return out
}

// Line is a line w thick from a to b with round ends.
func Line(a, b P, w float64) []P {
	const n = 12 // points round each end
	t := math.Atan2(b.Y-a.Y, b.X-a.X)
	out := make([]P, 0, 2*n+2)
	for i := 0; i <= n; i++ {
		s, c := math.Sincos(t - math.Pi/2 + math.Pi*float64(i)/n)
		out = append(out, P{b.X + c*w/2, b.Y + s*w/2})
	}
	for i := 0; i <= n; i++ {
		s, c := math.Sincos(t + math.Pi/2 + math.Pi*float64(i)/n)
		out = append(out, P{a.X + c*w/2, a.Y + s*w/2})
	}
	return out
}

// Ring is an ellipse outline w thick, centred on the ellipse.
func Ring(cx, cy, rx, ry, w float64) Shape {
	var s Shape
	s.Add(Ellipse(cx, cy, rx+w/2, ry+w/2))
	if rx > w/2 && ry > w/2 {
		s.Hole(Ellipse(cx, cy, rx-w/2, ry-w/2))
	}
	return s
}

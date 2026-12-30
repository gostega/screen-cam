package edit

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"
)

const (
	margin  = 16   // round the picture, so its edges and corners can be reached
	thumbW  = 8    // a scrollbar's
	minZoom = 0.05 // by hand; fitting a very long picture can need less
	maxZoom = 8.0
)

// zooms are the sizes Ctrl+= and Ctrl+- step through. Those above actual size
// are whole numbers, which keep pixels square.
var zooms = []float64{0.05, 0.1, 0.17, 0.25, 0.33, 0.5, 0.67, 0.75, 1, 2, 3, 4, 6, 8}

var canvasBG = color.RGBA{0x12, 0x17, 0x1a, 0xff}

// view is which part of a picture shows in area, and how large.
type view struct {
	pic  image.Point     // the picture's size
	area image.Rectangle // of the window
	zoom float64
	fit  bool        // keep the picture inside the area as that changes
	off  image.Point // how far it is scrolled, in window pixels
}

// size is the picture's size on screen.
func (v *view) size() image.Point {
	return image.Pt(max(1, int(math.Round(float64(v.pic.X)*v.zoom))), max(1, int(math.Round(float64(v.pic.Y)*v.zoom))))
}

// settle brings zoom and off within bounds after anything has changed.
func (v *view) settle() {
	if v.fit {
		v.zoom = max(1e-6, min(1, float64(v.area.Dx()-2*margin)/float64(v.pic.X), float64(v.area.Dy()-2*margin)/float64(v.pic.Y)))
	}
	s := v.size()
	clamp := func(off, size, room int) int { return max(0, min(off, size+2*margin-room)) }
	v.off = image.Pt(clamp(v.off.X, s.X, v.area.Dx()), clamp(v.off.Y, s.Y, v.area.Dy()))
}

// origin is where the picture's top left corner is in the window. A picture
// with room to spare is in the middle.
func (v *view) origin() image.Point {
	s := v.size()
	at := func(off, size, room int) int {
		if size+2*margin <= room {
			return (room - size) / 2
		}
		return margin - off
	}
	return v.area.Min.Add(image.Pt(at(v.off.X, s.X, v.area.Dx()), at(v.off.Y, s.Y, v.area.Dy())))
}

// toPicture is the picture's pixel at p in the window. It can be outside it.
func (v *view) toPicture(p image.Point) image.Point {
	p = p.Sub(v.origin())
	return image.Pt(int(math.Floor(float64(p.X)/v.zoom)), int(math.Floor(float64(p.Y)/v.zoom)))
}

// toWindow is the part of the window that r of the picture touches.
func (v *view) toWindow(r image.Rectangle) image.Rectangle {
	z := v.zoom
	return image.Rect(int(math.Floor(float64(r.Min.X)*z))-1, int(math.Floor(float64(r.Min.Y)*z))-1,
		int(math.Ceil(float64(r.Max.X)*z))+1, int(math.Ceil(float64(r.Max.Y)*z))+1).Add(v.origin()).Intersect(v.area)
}

// setZoom changes the size, keeping what is at p in the window where it is.
func (v *view) setZoom(z float64, p image.Point) {
	v.fit = false
	z = max(min(minZoom, v.zoom), min(maxZoom, z))
	if z == v.zoom {
		return
	}
	o := v.origin()
	x, y := (float64(p.X-o.X)+0.5)/v.zoom, (float64(p.Y-o.Y)+0.5)/v.zoom
	v.zoom = z
	v.off = image.Pt(int(math.Round(x*z))+margin-(p.X-v.area.Min.X), int(math.Round(y*z))+margin-(p.Y-v.area.Min.Y))
	v.settle()
}

// step is the next size up or down.
func (v *view) step(up bool) float64 {
	const near = 0.001
	if up {
		for _, z := range zooms {
			if z > v.zoom+near {
				return z
			}
		}
		return maxZoom
	}
	for i := len(zooms) - 1; i >= 0; i-- {
		if zooms[i] < v.zoom-near {
			return zooms[i]
		}
	}
	return min(minZoom, v.zoom)
}

// thumbs are the scrollbars, empty where everything fits.
func (v *view) thumbs() (across, down image.Rectangle) {
	s := v.size()
	span := func(off, size, room int) (from, to int) {
		all := size + 2*margin
		if all <= room {
			return 0, 0
		}
		n := max(30, room*room/all)
		from = off * (room - n) / (all - room)
		return from, from + n
	}
	a := v.area
	if from, to := span(v.off.X, s.X, a.Dx()); to > 0 {
		across = image.Rect(a.Min.X+from, a.Max.Y-thumbW, a.Min.X+to, a.Max.Y)
	}
	if from, to := span(v.off.Y, s.Y, a.Dy()); to > 0 {
		down = image.Rect(a.Max.X-thumbW, a.Min.Y+from, a.Max.X, a.Min.Y+to)
	}
	return across, down
}

// dragThumb scrolls so that a scrollbar follows the pointer, which has moved
// by d since the picture was at from.
func (v *view) dragThumb(down bool, from, d image.Point) {
	across, along := v.thumbs()
	s := v.size()
	if down && along.Dy() < v.area.Dy() {
		v.off.Y = from.Y + d.Y*(s.Y+2*margin-v.area.Dy())/max(1, v.area.Dy()-along.Dy())
	} else if !down && across.Dx() < v.area.Dx() {
		v.off.X = from.X + d.X*(s.X+2*margin-v.area.Dx())/max(1, v.area.Dx()-across.Dx())
	}
	v.settle()
}

// draw paints the part of the window in clip.
func (v *view) draw(dst, pic *image.RGBA, clip image.Rectangle) {
	clip = clip.Intersect(v.area)
	o := v.origin()
	at := image.Rectangle{Max: v.size()}.Add(o)
	in := clip.Intersect(at)
	if in != clip {
		fill(dst, clip, canvasBG)
	}
	switch {
	case in.Empty():
	case v.zoom == 1:
		draw.Draw(dst, in, pic, in.Min.Sub(o), draw.Src)
	default:
		v.scale(dst, pic, in, o)
	}
	across, down := v.thumbs()
	for _, t := range []image.Rectangle{across, down} {
		if t = t.Intersect(clip); !t.Empty() {
			fill(dst, t, iconDim)
		}
	}
}

// scale draws the picture in in, each pixel the average of what it covers.
func (v *view) scale(dst, pic *image.RGBA, in image.Rectangle, o image.Point) {
	// The columns a window pixel covers are the same for every row.
	span := func(p, o, n int) [2]int {
		from := min(n-1, int(float64(p-o)/v.zoom))
		return [2]int{from, max(from+1, min(n, int(float64(p-o+1)/v.zoom)))}
	}
	cols := make([][2]int, in.Dx())
	for i := range cols {
		cols[i] = span(in.Min.X+i, o.X, v.pic.X)
	}
	var last [2]int
	for y := in.Min.Y; y < in.Max.Y; y++ {
		rows := span(y, o.Y, v.pic.Y)
		out := dst.Pix[dst.PixOffset(in.Min.X, y):][:in.Dx()*4]
		if rows == last { // enlarged: the same as the row above
			copy(out, dst.Pix[dst.PixOffset(in.Min.X, y-1):][:len(out)])
			continue
		}
		last = rows
		for i, c := range cols {
			var r, g, b int
			for sy := rows[0]; sy < rows[1]; sy++ {
				row := pic.Pix[sy*pic.Stride+c[0]*4 : sy*pic.Stride+c[1]*4]
				for x := 0; x < len(row); x += 4 {
					r, g, b = r+int(row[x]), g+int(row[x+1]), b+int(row[x+2])
				}
			}
			n := (rows[1] - rows[0]) * (c[1] - c[0])
			out[i*4], out[i*4+1], out[i*4+2], out[i*4+3] = uint8(r/n), uint8(g/n), uint8(b/n), 0xff
		}
	}
}

// percent is a zoom for the user to read. A very long picture that fits can be
// well under 1%.
func percent(zoom float64) string {
	if zoom < 0.01 {
		return fmt.Sprintf("%.2g%%", zoom*100)
	}
	return fmt.Sprintf("%.0f%%", zoom*100)
}

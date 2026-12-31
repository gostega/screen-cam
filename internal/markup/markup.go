// Package markup is a picture with marks on it: arrows, lines, boxes, circles,
// text, numbers, pixelated and blacked out areas, and highlights
// (docs/design.md §Annotating a screenshot). It keeps the original picture untouched, so any mark can be
// moved, deleted or undone, and knows nothing about windows or input.
package markup

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"slices"
)

// Kind is what a mark is.
type Kind int

const (
	Arrow Kind = iota
	Box
	Circle
	Text
	Number
	Pixelate
	Highlight
	Line     // level, so To.Y is From.Y
	Blackout // a solid black box
)

// Colours are the ones an arrow, line, box, circle or text can have (A2).
var Colours = [4]color.RGBA{
	{0xff, 0x4a, 0x3a, 0xff}, // red, as the frame
	{0x1f, 0x6f, 0xd6, 0xff},
	{0x1c, 0x8a, 0x3c, 0xff},
	{0x1b, 0x1f, 0x1d, 0xff},
}

// Mark is one mark. From and To are the arrow's tail and point, or two
// opposite corners; a number has only From, its centre, and so does text: the
// left end of its baseline.
type Mark struct {
	Kind     Kind
	From, To image.Point
	Colour   int    // index into Colours
	Text     string // of a Text mark
}

// Rect is the rectangle between From and To.
func (m Mark) Rect() image.Rectangle { return image.Rectangle{Min: m.From, Max: m.To}.Canon() }

// Moved is m shifted by d.
func (m Mark) Moved(d image.Point) Mark {
	m.From, m.To = m.From.Add(d), m.To.Add(d)
	return m
}

// Doc is the picture and its marks, with undo.
type Doc struct {
	base  *image.RGBA
	marks []Mark // never changed in place: undo and Marks share the slices
	undo  [][]Mark
	redo  [][]Mark
}

// New starts on a picture, which must not change afterwards. Its top left
// corner must be (0, 0).
func New(base *image.RGBA) *Doc { return &Doc{base: base} }

// Bounds is the picture's size.
func (d *Doc) Bounds() image.Rectangle { return d.base.Bounds() }

// Marks is the marks, oldest first. The caller must not change them.
func (d *Doc) Marks() []Mark { return d.marks }

// set replaces the marks as one step that can be undone.
func (d *Doc) set(ms []Mark) {
	d.undo = append(d.undo, d.marks)
	d.redo = nil
	d.marks = ms
}

// Add puts a mark on top and returns its index.
func (d *Doc) Add(m Mark) int {
	d.set(append(slices.Clone(d.marks), m))
	return len(d.marks) - 1
}

// Delete removes mark i. Later numbers count down to close the gap.
func (d *Doc) Delete(i int) { d.set(slices.Delete(slices.Clone(d.marks), i, i+1)) }

// Replace changes mark i to m.
func (d *Doc) Replace(i int, m Mark) {
	ms := slices.Clone(d.marks)
	ms[i] = m
	d.set(ms)
}

// Undo takes back the last step, and Redo does it again. Each reports whether
// there was one.
func (d *Doc) Undo() bool { return step(&d.undo, &d.redo, &d.marks) }
func (d *Doc) Redo() bool { return step(&d.redo, &d.undo, &d.marks) }

func (d *Doc) CanUndo() bool { return len(d.undo) > 0 }
func (d *Doc) CanRedo() bool { return len(d.redo) > 0 }

func step(from, to *[][]Mark, marks *[]Mark) bool {
	n := len(*from)
	if n == 0 {
		return false
	}
	*to = append(*to, *marks)
	*marks = (*from)[n-1]
	*from = (*from)[:n-1]
	return true
}

// At is the topmost mark at p, or -1. A box or circle is only its line, so
// what it surrounds can still be picked.
func (d *Doc) At(p image.Point) int {
	// Top to bottom, as Items draws them.
	best, bestLayer := -1, -1
	for i, m := range d.marks {
		if m.hit(p) && layer(m.Kind) >= bestLayer {
			best, bestLayer = i, layer(m.Kind)
		}
	}
	return best
}

const reach = 8 // how near a line counts as on it

func (m Mark) hit(p image.Point) bool {
	r := m.Rect()
	x, y := float64(p.X), float64(p.Y)
	switch m.Kind {
	case Arrow, Line:
		return fromLine(p, m.From, m.To) <= reach+2
	case Box:
		return p.In(r.Inset(-reach)) && !(r.Dx() > 2*reach && r.Dy() > 2*reach && p.In(r.Inset(reach)))
	case Circle:
		rx, ry := float64(r.Dx())/2, float64(r.Dy())/2
		cx, cy := float64(r.Min.X)+rx, float64(r.Min.Y)+ry
		in := func(rx, ry float64) bool {
			return rx > 0 && ry > 0 && (x-cx)*(x-cx)/(rx*rx)+(y-cy)*(y-cy)/(ry*ry) <= 1
		}
		return in(rx+reach, ry+reach) && !in(rx-reach, ry-reach)
	}
	return p.In(m.Extent().Inset(-2))
}

// fromLine is p's distance from the line between a and b.
func fromLine(p, a, b image.Point) float64 {
	d, q := b.Sub(a), p.Sub(a)
	t := 0.0
	if n := d.X*d.X + d.Y*d.Y; n > 0 {
		t = max(0, min(1, float64(q.X*d.X+q.Y*d.Y)/float64(n)))
	}
	return math.Hypot(float64(q.X)-t*float64(d.X), float64(q.Y)-t*float64(d.Y))
}

// State is a document's marks and steps, for handing it to another process.
type State struct {
	Marks      []Mark
	Undo, Redo [][]Mark
}

// State is where d stands, without its picture.
func (d *Doc) State() State { return State{d.marks, d.undo, d.redo} }

// Restore puts d where State was. Marks that no version of Doc could have
// made are an error, because drawing them could crash.
func (d *Doc) Restore(s State) error {
	for _, ms := range append(append([][]Mark{s.Marks}, s.Undo...), s.Redo...) {
		for _, m := range ms {
			if m.Kind < Arrow || m.Kind > Blackout || m.Colour < 0 || m.Colour >= len(Colours) {
				return fmt.Errorf("unknown mark %+v", m)
			}
		}
	}
	d.marks, d.undo, d.redo = s.Marks, s.Undo, s.Redo
	return nil
}

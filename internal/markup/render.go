package markup

import (
	"image"
	"image/color"
	"image/draw"
	"math"
	"slices"
	"strconv"
	"sync"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"

	"github.com/gostega/screen-cam/internal/ink"
)

const (
	thick   = 4.0 // an arrow, box or circle's line
	edge    = 1.5 // the white edge each side of it
	headLen = 18.0
	headTan = 0.48 // half the arrowhead's width over its length

	// How far an arrow, or anything else, can draw outside its own points.
	arrowReach = 14
	lineReach  = 6

	numberR  = 13 // a number's circle, inside its white ring
	textSize = 18
	halo     = 2 // the white edge round text
)

var (
	white  = color.RGBA{0xff, 0xff, 0xff, 0xff}
	dark   = color.RGBA{0x1b, 0x1f, 0x1d, 0xff} // a number's circle
	marker = color.RGBA{0xff, 0xe9, 0x4a, 0xff} // highlight
)

// face returns Go Bold at a size. A face isn't safe for two goroutines at
// once, so callers hold faceMu while they use it.
var (
	faceMu sync.Mutex
	faces  = map[float64]font.Face{}
	bold   = sync.OnceValue(func() *opentype.Font {
		f, err := opentype.Parse(gobold.TTF)
		if err != nil {
			panic(err) // the font is compiled in
		}
		return f
	})
)

func face(size float64) font.Face {
	if faces[size] == nil {
		f, err := opentype.NewFace(bold(), &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingFull})
		if err != nil {
			panic(err)
		}
		faces[size] = f
	}
	return faces[size]
}

// TextWidth is how wide s is as a Text mark.
func TextWidth(s string) int {
	faceMu.Lock()
	defer faceMu.Unlock()
	return font.MeasureString(face(textSize), s).Ceil()
}

// TextAscent and TextDescent are a Text mark's height above and below its
// baseline.
const TextAscent, TextDescent = 17, 5

// Item is a mark as drawn: Number marks carry the number they show.
type Item struct {
	Mark
	N int
}

// Items is marks in the order they are drawn, numbers counted. Pixelated
// areas and black boxes come first, so they hide only the picture and never
// another mark, and a highlight tints the picture under the lines and text. A
// black box is over every pixelated area, which would show through as colours.
func Items(marks []Mark) []Item {
	out := make([]Item, 0, len(marks))
	for l := 0; l <= 3; l++ {
		n := 0
		for _, m := range marks {
			it := Item{Mark: m}
			if m.Kind == Number {
				n++
				it.N = n
			}
			if layer(m.Kind) == l {
				out = append(out, it)
			}
		}
	}
	return out
}

func layer(k Kind) int {
	switch k {
	case Pixelate:
		return 0
	case Blackout:
		return 1
	case Highlight:
		return 2
	}
	return 3
}

// Extent is the mark's own area, which a selection goes round.
func (m Mark) Extent() image.Rectangle {
	switch m.Kind {
	case Number:
		return image.Rectangle{Min: m.From, Max: m.From}.Inset(-numberR)
	case Line:
		r := m.Rect()
		return image.Rect(r.Min.X, r.Min.Y-2, r.Max.X, r.Min.Y+2)
	case Text:
		return image.Rect(m.From.X, m.From.Y-TextAscent, m.From.X+TextWidth(m.Text), m.From.Y+TextDescent)
	}
	return m.Rect()
}

// Paints is every pixel drawing the mark can change.
func (m Mark) Paints() image.Rectangle {
	switch m.Kind {
	case Pixelate, Highlight, Blackout:
		return m.Rect()
	case Arrow:
		return m.Rect().Inset(-arrowReach)
	}
	return m.Extent().Inset(-lineReach)
}

// Render draws the picture with items on it over the part of dst inside its
// bounds.
func (d *Doc) Render(dst *image.RGBA, items []Item) {
	draw.Draw(dst, dst.Bounds(), d.base, dst.Bounds().Min, draw.Src)
	var black []image.Rectangle
	for _, it := range items {
		if it.Kind == Blackout {
			black = append(black, it.Rect())
		}
	}
	for _, it := range items {
		if it.Paints().Overlaps(dst.Bounds()) {
			d.paint(dst, it, black)
		}
	}
}

// Affects is every pixel that changes when it is added to items or taken away:
// what it paints, and for a black box the pixelated areas it lies over, which
// leave out what is under it.
func (it Item) Affects(items []Item) image.Rectangle {
	r := it.Paints()
	if it.Kind == Blackout {
		for _, o := range items {
			if o.Kind == Pixelate && o.Rect().Overlaps(it.Rect()) {
				r = r.Union(o.Rect())
			}
		}
	}
	return r
}

// Picture is the finished picture: the marks and nothing else.
func (d *Doc) Picture() *image.RGBA {
	out := image.NewRGBA(d.Bounds())
	d.Render(out, Items(d.marks))
	return out
}

func (d *Doc) paint(dst *image.RGBA, it Item, black []image.Rectangle) {
	c := Colours[it.Colour]
	r := it.Rect()
	switch it.Kind {
	case Pixelate:
		d.pixelate(dst, r, black)
	case Highlight:
		tint(dst, r)
	case Blackout:
		draw.Draw(dst, r, image.Black, image.Point{}, draw.Src)
	case Line: // as thick as a box's lines, and as crisp
		draw.Draw(dst, image.Rect(r.Min.X-1, r.Min.Y-3, r.Max.X+1, r.Min.Y+3), image.NewUniform(white), image.Point{}, draw.Src)
		draw.Draw(dst, image.Rect(r.Min.X, r.Min.Y-2, r.Max.X, r.Min.Y+2), image.NewUniform(c), image.Point{}, draw.Src)
	case Box:
		// Whole pixels, so straight lines stay crisp.
		frame(dst, r, 3, 3, white)
		frame(dst, r, 2, 2, c)
	case Circle:
		rx, ry := float64(r.Dx())/2, float64(r.Dy())/2
		cx, cy := float64(r.Min.X)+rx, float64(r.Min.Y)+ry
		s := ink.Ring(cx, cy, rx, ry, thick+2*edge)
		s.Fill(dst, white)
		s = ink.Ring(cx, cy, rx, ry, thick)
		s.Fill(dst, c)
	case Arrow:
		s := arrow(it.From, it.To, edge)
		s.Fill(dst, white)
		s = arrow(it.From, it.To, 0)
		s.Fill(dst, c)
	case Text:
		text(dst, it.Text, it.From, textSize, c, true)
	case Number:
		cx, cy := float64(it.From.X), float64(it.From.Y)
		var s ink.Shape
		s.Add(ink.Ellipse(cx, cy, numberR+1, numberR+1))
		s.Fill(dst, white)
		s = ink.Shape{}
		s.Add(ink.Ellipse(cx, cy, numberR-1, numberR-1))
		s.Fill(dst, dark)
		n, size := strconv.Itoa(it.N), 14.0
		if len(n) > 2 {
			size = 10
		} else if len(n) > 1 {
			size = 13
		}
		faceMu.Lock()
		w := font.MeasureString(face(size), n)
		faceMu.Unlock()
		text(dst, n, image.Pt(it.From.X-w.Round()/2, it.From.Y+int(math.Round(size*0.36))), size, white, false)
	}
}

// frame draws a rectangle's outline, reaching out past r and in from it.
func frame(dst *image.RGBA, r image.Rectangle, out, in int, c color.Color) {
	o, i := r.Inset(-out), image.Rect(r.Min.X+in, r.Min.Y+in, r.Max.X-in, r.Max.Y-in)
	u := image.NewUniform(c)
	if r.Dx() <= 2*in || r.Dy() <= 2*in {
		draw.Draw(dst, o, u, image.Point{}, draw.Src)
		return
	}
	for _, s := range []image.Rectangle{
		{Min: o.Min, Max: image.Pt(o.Max.X, i.Min.Y)}, {Min: image.Pt(o.Min.X, i.Max.Y), Max: o.Max},
		{Min: image.Pt(o.Min.X, i.Min.Y), Max: image.Pt(i.Min.X, i.Max.Y)}, {Min: image.Pt(i.Max.X, i.Min.Y), Max: image.Pt(o.Max.X, i.Max.Y)},
	} {
		draw.Draw(dst, s, u, image.Point{}, draw.Src)
	}
}

// arrow is the arrow from a to b, grown by g on every side.
func arrow(a, b image.Point, g float64) ink.Shape {
	from, to := ink.P{X: float64(a.X), Y: float64(a.Y)}, ink.P{X: float64(b.X), Y: float64(b.Y)}
	n := math.Hypot(to.X-from.X, to.Y-from.Y)
	if n == 0 {
		n = 1
	}
	ux, uy := (to.X-from.X)/n, (to.Y-from.Y)/n
	l := min(headLen, n)
	at := func(back, side float64) ink.P {
		return ink.P{X: to.X - back*ux - side*uy, Y: to.Y - back*uy + side*ux}
	}
	var s ink.Shape
	s.Add(ink.Line(from, at(l*0.7, 0), thick+2*g))
	// Growing a triangle by g moves its tip by g over the sine of half its
	// angle, and widens its base to match.
	sin := headTan / math.Hypot(1, headTan)
	tip, base := -g/sin, l+g
	half := (base - tip) * headTan
	s.Add([]ink.P{at(tip, 0), at(base, half), at(base, -half)})
	return s
}

// text draws s with its baseline starting at p.
func text(dst *image.RGBA, s string, p image.Point, size float64, c color.Color, edged bool) {
	faceMu.Lock()
	defer faceMu.Unlock()
	d := font.Drawer{Dst: dst, Face: face(size)}
	put := func(c color.Color, dx, dy int) {
		d.Src, d.Dot = image.NewUniform(c), fixed.P(p.X+dx, p.Y+dy)
		d.DrawString(s)
	}
	if edged {
		for dy := -halo; dy <= halo; dy++ {
			for dx := -halo; dx <= halo; dx++ {
				if dx*dx+dy*dy <= halo*halo+1 && (dx != 0 || dy != 0) {
					put(white, dx, dy)
				}
			}
		}
	}
	put(c, 0, 0)
}

// tint multiplies by the marker's colour, as ink on paper: black text stays
// black.
func tint(dst *image.RGBA, r image.Rectangle) {
	r = r.Intersect(dst.Bounds())
	for y := r.Min.Y; y < r.Max.Y; y++ {
		row := dst.Pix[dst.PixOffset(r.Min.X, y):]
		for x := 0; x < r.Dx()*4; x += 4 {
			row[x] = uint8(int(row[x]) * int(marker.R) / 255)
			row[x+1] = uint8(int(row[x+1]) * int(marker.G) / 255)
			row[x+2] = uint8(int(row[x+2]) * int(marker.B) / 255)
		}
	}
}

// blockSize is how coarse pixelating a w×h area is. Blocks grow with the area
// up to a limit, because a tall area usually means large text, which small
// blocks would leave readable.
func blockSize(w, h int) int { return max(14, min(32, min(w, h)/3)) }

// pixelate fills r with blocks of the picture's average colour. The blocks
// divide r evenly, so none is ever finer than blockSize, not even at an edge.
// What is in black is left out of the averages, or a block reaching out from
// under a black box would show its colour.
func (d *Doc) pixelate(dst *image.RGBA, r image.Rectangle, black []image.Rectangle) {
	r = r.Intersect(d.Bounds())
	if r.Empty() {
		return
	}
	size := blockSize(r.Dx(), r.Dy())
	nx, ny := max(1, r.Dx()/size), max(1, r.Dy()/size)
	for j := range ny {
		for i := range nx {
			b := image.Rect(r.Min.X+r.Dx()*i/nx, r.Min.Y+r.Dy()*j/ny, r.Min.X+r.Dx()*(i+1)/nx, r.Min.Y+r.Dy()*(j+1)/ny)
			if b.Overlaps(dst.Bounds()) {
				draw.Draw(dst, b, image.NewUniform(d.average(b, black)), image.Point{}, draw.Src)
			}
		}
	}
}

func (d *Doc) average(b image.Rectangle, black []image.Rectangle) color.RGBA {
	black = slices.DeleteFunc(slices.Clone(black), func(k image.Rectangle) bool { return !k.Overlaps(b) })
	var r, g, bl, n int
	for y := b.Min.Y; y < b.Max.Y; y++ {
		row := d.base.Pix[d.base.PixOffset(b.Min.X, y):]
	pixels:
		for x := 0; x < b.Dx()*4; x += 4 {
			for _, k := range black {
				if image.Pt(b.Min.X+x/4, y).In(k) {
					continue pixels
				}
			}
			r, g, bl, n = r+int(row[x]), g+int(row[x+1]), bl+int(row[x+2]), n+1
		}
	}
	if n == 0 { // all of it is under a black box
		return color.RGBA{A: 0xff}
	}
	return color.RGBA{uint8(r / n), uint8(g / n), uint8(bl / n), 0xff}
}

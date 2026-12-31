package edit

import (
	"image"
	"image/color"
	"image/draw"
	"math"
	"slices"

	"github.com/gostega/screen-cam/internal/ink"
	"github.com/gostega/screen-cam/internal/markup"

	appdraw "github.com/gostega/screen-cam/internal/draw"
)

const (
	btnW, btnH = 32, 32
	swatchW    = 26
	gapW       = 9 // a gap between groups, with a line down it
	barPad     = 4
	gripW      = 14 // dots to drag the bar by, when it lies over the picture
)

// groups is the bar, left to right.
var groups = [][]Command{
	{ToolSelect, ToolArrow, ToolLine, ToolBox, ToolCircle, ToolText, ToolNumber, ToolPixelate, ToolBlackout, ToolHighlight},
	{Colour0, Colour1, Colour2, Colour3},
	{Undo, Redo},
	{ToggleFeed, ToggleMarkup},
	{ToWindow, Copy, Save, Close},
}

// button is a command and where it is on the bar.
type button struct {
	cmd Command
	at  image.Rectangle
}

// barKind is what a bar has beyond the usual buttons: dots to drag it by, and
// the buttons for the camera feed and for moving the picture to a window.
type barKind struct{ grip, feed, window bool }

// has is whether c is on this kind of bar.
func (k barKind) has(c Command) bool {
	switch c {
	case ToggleFeed, ToggleMarkup:
		return k.feed
	case ToWindow:
		return k.window
	}
	return true
}

// barState is what the bar's look depends on.
type barState struct {
	tool, hover Command
	colour      int
	undo, redo  bool
	kind        barKind
	live        bool
	markup      bool
}

func (e *Editor) barState() barState {
	return barState{e.Tool, e.hover, e.Colour, e.Doc.CanUndo(), e.Doc.CanRedo(), e.bar, e.live, e.markup}
}

// layout places the buttons, and returns the lines between groups and the
// bar's size.
func layout(k barKind) (bs []button, lines []int, size image.Point) {
	x := barPad
	if k.grip {
		x += gripW
	}
	for _, g := range groups {
		g = slices.DeleteFunc(slices.Clone(g), func(c Command) bool { return !k.has(c) })
		if len(g) == 0 {
			continue
		}
		if len(bs) > 0 {
			lines = append(lines, x+gapW/2)
			x += gapW
		}
		for _, c := range g {
			w := btnW
			if c >= Colour0 && c <= Colour3 {
				w = swatchW
			}
			bs = append(bs, button{c, image.Rect(x, barPad, x+w, barPad+btnH)})
			x += w + 2
		}
		x -= 2
	}
	return bs, lines, image.Pt(x+barPad, btnH+2*barPad)
}

// barSize is the toolbar's size.
func barSize(k barKind) image.Point { _, _, s := layout(k); return s }

// ButtonAt is the command of the button at p on the bar, or None.
func (e *Editor) ButtonAt(p image.Point) Command {
	bs, _, _ := layout(e.bar)
	for _, b := range bs {
		if p.In(b.at) {
			return b.cmd
		}
	}
	return None
}

// Button is one on the bar, for something that draws the bar in pieces.
type Button struct {
	Cmd   Command
	At    image.Rectangle // on the picture Bar returns
	Name  string
	Group int
	On    bool // the tool or colour chosen, or what the call is getting
}

// Buttons is what is on the bar, left to right.
func (e *Editor) Buttons() (all []Button) {
	bs, lines, _ := layout(e.bar)
	for _, b := range bs {
		g := 0
		for _, x := range lines {
			if x < b.at.Min.X {
				g++
			}
		}
		on := b.cmd == e.Tool || b.cmd == Colour0+Command(e.Colour) || b.cmd == ToggleFeed && e.live || b.cmd == ToggleMarkup && e.markup
		all = append(all, Button{b.cmd, b.at, e.label(b.cmd), g, on})
	}
	return all
}

func (e *Editor) label(c Command) string {
	switch c {
	case ToggleFeed:
		s := "Start the feed"
		if e.live {
			s = "Stop the feed"
		}
		if e.feed.Key != "" {
			s += " (" + e.feed.Key + ")"
		}
		return s
	case ToggleMarkup:
		if e.live && e.markup {
			return "Hide the markup from the feed"
		}
		return "Show the markup on the feed"
	}
	return map[Command]string{
		ToolSelect: "Select (V)", ToolArrow: "Arrow (A)", ToolBox: "Box (B)", ToolCircle: "Circle (C)",
		ToolText: "Text (T)", ToolNumber: "Number (N)", ToolPixelate: "Pixelate (P)", ToolHighlight: "Highlight (H)",
		ToolLine: "Line (L)", ToolBlackout: "Black box (X)",
		Colour0: "Red", Colour1: "Blue", Colour2: "Green", Colour3: "Black",
		Undo: "Undo (Ctrl+Z)", Redo: "Redo (Ctrl+Shift+Z)",
		ToWindow: "Open in the editor window",
		Copy:     "Copy (Ctrl+C)", Save: "Save (Ctrl+S)", Close: "Close (Esc)",
	}[c]
}

var (
	barBG   = appdraw.HintBG
	barOn   = color.RGBA{0x3a, 0x4a, 0x52, 0xff}
	barLine = color.RGBA{0x4a, 0x56, 0x5c, 0xff}
	iconFG  = color.RGBA{0xc8, 0xcf, 0xcc, 0xff}
	iconDim = color.RGBA{0x5f, 0x6b, 0x70, 0xff}
	white   = color.RGBA{0xff, 0xff, 0xff, 0xff}
)

// Bar draws the toolbar as it stands.
func (e *Editor) Bar() *image.RGBA {
	bs, lines, size := layout(e.bar)
	img := image.NewRGBA(image.Rectangle{Max: size})
	fill(img, img.Bounds(), barBG)
	for _, x := range lines {
		fill(img, image.Rect(x, barPad+5, x+1, barPad+btnH-5), barLine)
	}
	if e.bar.grip {
		for y := barPad + 7; y < barPad+btnH-6; y += 5 {
			fill(img, image.Rect(barPad+3, y, barPad+5, y+2), iconFG)
			fill(img, image.Rect(barPad+8, y, barPad+10, y+2), iconFG)
		}
	}
	for _, b := range bs {
		c := iconFG
		if b.cmd == e.hover {
			fill(img, b.at, barOn)
		}
		switch {
		case b.cmd >= Colour0 && b.cmd <= Colour3:
			e.swatch(img, b)
			continue
		case b.cmd == ToggleFeed && e.live:
			c = appdraw.Red
		case b.cmd == ToggleMarkup && !e.live:
			c = iconDim
		case b.cmd == e.Tool, b.cmd == ToggleMarkup && e.markup:
			fill(img, b.at, barOn)
			fill(img, image.Rect(b.at.Min.X, b.at.Max.Y-2, b.at.Max.X, b.at.Max.Y), appdraw.Red)
			c = white
		case b.cmd == Undo && !e.Doc.CanUndo(), b.cmd == Redo && !e.Doc.CanRedo():
			c = iconDim
		}
		at := b.at.Min.Add(image.Pt(7, 7))
		if b.cmd == ToggleFeed && !e.live {
			crossedOut(img, at, c)
			continue
		}
		icon(img, b.cmd, at, c)
	}
	return img
}

func (e *Editor) swatch(img *image.RGBA, b button) {
	cx, cy := float64(b.at.Min.X+b.at.Max.X)/2, float64(b.at.Min.Y+b.at.Max.Y)/2
	disc := func(r float64, c color.Color) {
		var s ink.Shape
		s.Add(ink.Ellipse(cx, cy, r, r))
		s.Fill(img, c)
	}
	if int(b.cmd-Colour0) == e.Colour {
		disc(12, white)
		disc(10, barBG)
	} else {
		disc(9, iconDim)
	}
	disc(8, markup.Colours[b.cmd-Colour0])
}

func fill(img *image.RGBA, r image.Rectangle, c color.Color) {
	draw.Draw(img, r, image.NewUniform(c), image.Point{}, draw.Src)
}

// icon draws a button's picture, 18 pixels square. Its points are on a grid
// of 20.
func icon(img *image.RGBA, cmd Command, at image.Point, c color.Color) {
	pt := func(x, y float64) ink.P { return ink.P{X: float64(at.X) + x*0.9, Y: float64(at.Y) + y*0.9} }
	const w = 1.7
	var s ink.Shape
	line := func(xy ...float64) { // joined points
		for i := 0; i+3 < len(xy); i += 2 {
			s.Add(ink.Line(pt(xy[i], xy[i+1]), pt(xy[i+2], xy[i+3]), w))
		}
	}
	arc := func(cx, cy, r, from, to float64) { // degrees, clockwise from the right
		const n = 10
		var xy []float64
		for i := range n + 1 {
			sn, cs := math.Sincos((from + (to-from)*float64(i)/n) * math.Pi / 180)
			xy = append(xy, cx+r*cs, cy+r*sn)
		}
		line(xy...)
	}
	block := func(x0, y0, x1, y1 float64) {
		s.Add([]ink.P{pt(x0, y0), pt(x1, y0), pt(x1, y1), pt(x0, y1)})
	}
	switch cmd {
	case ToolSelect:
		line(5, 3, 17, 11, 11, 12, 8, 18, 5, 3)
	case ToolArrow:
		line(4, 16, 16, 4)
		line(9, 4, 16, 4, 16, 11)
	case ToolLine:
		line(2, 10, 18, 10)
	case ToolBlackout:
		block(3, 4, 17, 16)
	case ToolBox:
		line(3, 4, 17, 4, 17, 16, 3, 16, 3, 4)
	case ToolCircle:
		p := pt(10, 10)
		s = ink.Ring(p.X, p.Y, 7.2, 5.6, w)
	case ToolText:
		line(4, 6, 4, 4, 16, 4, 16, 6)
		line(10, 4, 10, 16)
		line(8, 16, 12, 16)
	case ToolNumber:
		p := pt(10, 10)
		s = ink.Ring(p.X, p.Y, 7.2, 7.2, w)
		line(8.5, 8, 10.5, 6.5, 10.5, 13.5)
	case ToolPixelate:
		for _, b := range [][2]float64{{2.5, 2.5}, {12.5, 2.5}, {7.5, 7.5}, {2.5, 12.5}, {12.5, 12.5}} {
			block(b[0], b[1], b[0]+5, b[1]+5)
		}
	case ToolHighlight:
		line(3, 17, 17, 17)
		line(6, 12, 13, 4, 16, 7, 9, 14, 6, 14, 6, 12)
	case Undo:
		line(7, 4, 3, 8, 7, 12)
		line(3, 8, 12, 8)
		arc(12, 12, 4, -90, 90)
		line(12, 16, 9, 16)
	case Redo:
		line(13, 4, 17, 8, 13, 12)
		line(17, 8, 8, 8)
		arc(8, 12, 4, 270, 90)
		line(8, 16, 11, 16)
	case ToggleFeed:
		line(2, 5, 13, 5, 13, 15, 2, 15, 2, 5)
		line(13, 9, 18, 6, 18, 14, 13, 11)
	case ToggleMarkup: // a pencil on a screen
		line(9, 14, 2, 14, 2, 3, 18, 3, 18, 6)
		line(5, 17.5, 9, 17.5)
		line(11.5, 17.5, 12.3, 14.3, 16.3, 10.3, 18.7, 12.7, 14.7, 16.7, 11.5, 17.5)
	case ToWindow:
		line(9, 5, 3, 5, 3, 17, 15, 17, 15, 11)
		line(9, 11, 17, 3)
		line(12, 3, 17, 3, 17, 8)
	case Copy:
		line(7, 7, 17, 7, 17, 17, 7, 17, 7, 7)
		line(13, 7, 13, 3, 3, 3, 3, 13, 7, 13)
	case Save:
		line(3, 3, 14, 3, 17, 6, 17, 17, 3, 17, 3, 3)
		line(6, 3, 6, 8, 13, 8, 13, 3)
		line(6, 17, 6, 12, 14, 12, 14, 17)
	case Close:
		line(5, 5, 15, 15)
		line(15, 5, 5, 15)
	}
	s.Fill(img, c)
}

// crossedOut is the camera with a line through it, kept clear of the camera's
// own lines.
func crossedOut(img *image.RGBA, at image.Point, c color.Color) {
	icon(img, ToggleFeed, at, c)
	stroke := func(w float64, c color.Color) {
		var s ink.Shape
		x, y := float64(at.X), float64(at.Y)
		s.Add(ink.Line(ink.P{X: x + 2.2, Y: y + 16.2}, ink.P{X: x + 15.8, Y: y + 1.8}, w))
		s.Fill(img, c)
	}
	stroke(5, img.At(at.X-4, at.Y-4)) // the button's own background
	stroke(1.7, c)
}

// copyTo draws img on dst with its top left corner at at.
func copyTo(dst, img *image.RGBA, at image.Point) {
	draw.Draw(dst, img.Bounds().Add(at), img, img.Bounds().Min, draw.Src)
}

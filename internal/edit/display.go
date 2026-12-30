package edit

import (
	"fmt"
	"image"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
)

const stripB = 250 // KiB sent in one request; X's own limit is 256

// display is an editor's own connection to X, and what both kinds of editor
// need from it.
type display struct {
	c       *xgb.Conn
	root    xproto.Window
	visual  xproto.Visualid
	depth   byte
	screen  image.Rectangle
	gc      xproto.Gcontext
	cursors map[Command]xproto.Cursor // by tool; None is the rest
	kb      keyboard
}

func newDisplay() (*display, error) {
	c, err := xgb.NewConn()
	if err != nil {
		return nil, fmt.Errorf("connect to X: %w", err)
	}
	s := xproto.Setup(c).DefaultScreen(c)
	d := &display{c: c, root: s.Root, visual: s.RootVisual, depth: s.RootDepth,
		screen: image.Rect(0, 0, int(s.WidthInPixels), int(s.HeightInPixels))}
	d.gc, _ = xproto.NewGcontextId(c)
	xproto.CreateGC(c, d.gc, xproto.Drawable(d.root), 0, nil)
	d.newCursors()
	if err := d.readKeyboard(); err != nil {
		c.Close()
		return nil, err
	}
	return d, nil
}

func (d *display) newCursors() {
	f, _ := xproto.NewFontId(d.c)
	xproto.OpenFont(d.c, f, uint16(len("cursor")), "cursor")
	d.cursors = map[Command]xproto.Cursor{}
	for tool, glyph := range map[Command]uint16{None: 34, ToolSelect: 68, ToolText: 152} { // crosshair, arrow, I-beam
		id, _ := xproto.NewCursorId(d.c)
		xproto.CreateGlyphCursor(d.c, id, f, f, glyph, glyph+1, 0, 0, 0, 0xffff, 0xffff, 0xffff)
		d.cursors[tool] = id
	}
}

// cursor is the pointer to show over the picture with a tool chosen.
func (d *display) cursor(tool Command) xproto.Cursor {
	if c, ok := d.cursors[tool]; ok {
		return c
	}
	return d.cursors[None]
}

func (d *display) readKeyboard() error {
	s := xproto.Setup(d.c)
	m, err := xproto.GetKeyboardMapping(d.c, s.MinKeycode, byte(s.MaxKeycode-s.MinKeycode+1)).Reply()
	if err != nil {
		return err
	}
	d.kb = keyboard{min: byte(s.MinKeycode), per: int(m.KeysymsPerKeycode), syms: make([]uint32, len(m.Keysyms))}
	for i, k := range m.Keysyms {
		d.kb.syms[i] = uint32(k)
	}
	return nil
}

func (d *display) atom(name string) xproto.Atom {
	if r, err := xproto.InternAtom(d.c, false, uint16(len(name)), name).Reply(); err == nil {
		return r.Atom
	}
	return 0
}

// put copies r of img to the same place in to, in pieces small enough for X.
func (d *display) put(to xproto.Drawable, img *image.RGBA, r image.Rectangle) {
	if r = r.Intersect(img.Bounds()); r.Empty() {
		return
	}
	rows := max(1, stripB<<10/(r.Dx()*4))
	for y := r.Min.Y; y < r.Max.Y; y += rows {
		n := min(rows, r.Max.Y-y)
		buf := make([]byte, 0, r.Dx()*n*4)
		for j := y; j < y+n; j++ {
			o := img.PixOffset(r.Min.X, j)
			row := img.Pix[o : o+r.Dx()*4]
			for i := 0; i < len(row); i += 4 {
				buf = append(buf, row[i+2], row[i+1], row[i], 0xff)
			}
		}
		xproto.PutImage(d.c, xproto.ImageFormatZPixmap, to, d.gc, uint16(r.Dx()), uint16(n), int16(r.Min.X), int16(y), 0, d.depth, buf)
	}
}

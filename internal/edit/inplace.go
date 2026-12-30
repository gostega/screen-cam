package edit

import (
	"fmt"
	"image"
	"image/draw"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"

	appdraw "github.com/gostega/screen-cam/internal/draw"
)

const (
	outline = 3   // the frame's outline, which xui draws round the picture
	statusH = 21  // the status line's height
	between = 2   // between the status line and the bar
	overlap = 12  // from the picture's edge to a bar lying over it
	stripB  = 250 // KiB sent in one request; X's own limit is 256
)

// holdFocus is how long after opening the editor takes the keyboard back if
// something else gets it. A menu that has just closed returns it to the window
// that had it before.
const holdFocus = 700 * time.Millisecond

// goneLimit is the longest to wait, after closing, for the editor to leave the
// screen. Something that looks the same may have been there all along.
const goneLimit = 2 * time.Second

// InPlace shows an editor on the screen exactly where its picture came from,
// with the toolbar beside it. It has its own X connection and event loop.
//
// It takes the keyboard by asking for the focus, not by grabbing it: a grab
// this long would keep the screen from locking.
type InPlace struct {
	ed                  *Editor
	c                   *xgb.Conn
	root                xproto.Window
	depth               byte
	screen, frame       image.Rectangle
	canvas, bar, status xproto.Window
	pixmap              xproto.Pixmap // what the canvas shows, for repainting it
	gc                  xproto.Gcontext
	cursors             map[Command]xproto.Cursor // by tool; None is the rest
	kb                  keyboard
	lastFocus           xproto.Window
	opened              time.Time

	barAt      image.Rectangle
	statusAt   image.Rectangle
	barDrag    *image.Point // where on the bar it is held
	statusText string
	drawnBar   barState
}

// barState is what the bar's look depends on.
type barState struct {
	tool, hover Command
	colour      int
	undo, redo  bool
}

// OpenInPlace puts ed's picture and the toolbar on screen, with the picture's
// top left corner at at.
func OpenInPlace(ed *Editor, at image.Point) (*InPlace, error) {
	c, err := xgb.NewConn()
	if err != nil {
		return nil, fmt.Errorf("connect to X: %w", err)
	}
	s := xproto.Setup(c).DefaultScreen(c)
	p := &InPlace{ed: ed, c: c, root: s.Root, depth: s.RootDepth,
		screen: image.Rect(0, 0, int(s.WidthInPixels), int(s.HeightInPixels)),
		frame:  ed.Doc.Bounds().Add(at)}
	if err := p.open(); err != nil {
		c.Close()
		return nil, err
	}
	return p, nil
}

func (p *InPlace) open() error {
	c := p.c
	b := p.ed.Doc.Bounds()
	p.pixmap, _ = xproto.NewPixmapId(c)
	if err := xproto.CreatePixmapChecked(c, p.depth, p.pixmap, xproto.Drawable(p.root), uint16(b.Dx()), uint16(b.Dy())).Check(); err != nil {
		return err
	}
	p.gc, _ = xproto.NewGcontextId(c)
	xproto.CreateGC(c, p.gc, xproto.Drawable(p.pixmap), 0, nil)
	p.newCursors()
	if err := p.readKeyboard(); err != nil {
		return err
	}
	p.barAt, p.ed.Grip = placeBar(p.frame, p.screen)
	p.placeStatus()

	const buttons = xproto.EventMaskButtonPress | xproto.EventMaskButtonRelease
	p.canvas = p.window(p.frame, xproto.CwBackPixmap, xproto.BackPixmapNone,
		buttons|xproto.EventMaskButtonMotion|xproto.EventMaskExposure|xproto.EventMaskKeyPress|xproto.EventMaskFocusChange)
	p.bar = p.window(p.barAt, xproto.CwBackPixel, 0x222a2e,
		buttons|xproto.EventMaskPointerMotion|xproto.EventMaskLeaveWindow|xproto.EventMaskExposure)
	p.status = p.window(p.statusAt, xproto.CwBackPixel, 0xff4a3a, xproto.EventMaskExposure)
	p.setType(p.canvas, p.bar, p.status)

	p.redraw() // the picture is ready before the window shows
	for _, w := range []xproto.Window{p.canvas, p.bar, p.status} {
		if err := xproto.MapWindowChecked(c, w).Check(); err != nil {
			return err
		}
	}
	p.show(b)
	if f, err := xproto.GetInputFocus(c).Reply(); err == nil {
		p.lastFocus = f.Focus
	}
	p.opened = time.Now()
	p.focus()
	return nil
}

// window makes one the window manager leaves alone, on top of the rest.
func (p *InPlace) window(at image.Rectangle, bg, val uint32, events uint32) xproto.Window {
	w, _ := xproto.NewWindowId(p.c)
	xproto.CreateWindow(p.c, xproto.WindowClassCopyFromParent, w, p.root, int16(at.Min.X), int16(at.Min.Y), uint16(at.Dx()), uint16(at.Dy()), 0,
		xproto.WindowClassInputOutput, xproto.Setup(p.c).DefaultScreen(p.c).RootVisual,
		bg|xproto.CwOverrideRedirect|xproto.CwEventMask, []uint32{val, 1, events})
	return w
}

// setType keeps compositors from adding a shadow or an animation, as
// xui.setType does.
func (p *InPlace) setType(ws ...xproto.Window) {
	atom := func(name string) xproto.Atom {
		if r, err := xproto.InternAtom(p.c, false, uint16(len(name)), name).Reply(); err == nil {
			return r.Atom
		}
		return 0
	}
	b := make([]byte, 4)
	xgb.Put32(b, uint32(atom("_NET_WM_WINDOW_TYPE_DND")))
	for _, w := range ws {
		xproto.ChangeProperty(p.c, xproto.PropModeReplace, w, atom("_NET_WM_WINDOW_TYPE"), xproto.AtomAtom, 32, 1, b)
	}
}

func (p *InPlace) newCursors() {
	f, _ := xproto.NewFontId(p.c)
	xproto.OpenFont(p.c, f, uint16(len("cursor")), "cursor")
	p.cursors = map[Command]xproto.Cursor{}
	for tool, glyph := range map[Command]uint16{None: 34, ToolSelect: 68, ToolText: 152} { // crosshair, arrow, I-beam
		id, _ := xproto.NewCursorId(p.c)
		xproto.CreateGlyphCursor(p.c, id, f, f, glyph, glyph+1, 0, 0, 0, 0xffff, 0xffff, 0xffff)
		p.cursors[tool] = id
	}
}

func (p *InPlace) readKeyboard() error {
	s := xproto.Setup(p.c)
	m, err := xproto.GetKeyboardMapping(p.c, s.MinKeycode, byte(s.MaxKeycode-s.MinKeycode+1)).Reply()
	if err != nil {
		return err
	}
	p.kb = keyboard{min: byte(s.MinKeycode), per: int(m.KeysymsPerKeycode), syms: make([]uint32, len(m.Keysyms))}
	for i, k := range m.Keysyms {
		p.kb.syms[i] = uint32(k)
	}
	return nil
}

func (p *InPlace) focus() {
	xproto.SetInputFocus(p.c, xproto.InputFocusPointerRoot, p.canvas, xproto.TimeCurrentTime)
}

// placeBar is where the toolbar goes for a frame: below it, above it (over the
// status line), or with no room for either, over the bottom of the picture.
// over is true for the last.
func placeBar(frame, screen image.Rectangle) (at image.Rectangle, over bool) {
	size := barSize(false)
	x := max(screen.Min.X, min(frame.Min.X-outline, screen.Max.X-size.X))
	if y := frame.Max.Y + 2*outline; y+size.Y <= screen.Max.Y {
		return image.Rectangle{Min: image.Pt(x, y), Max: image.Pt(x, y).Add(size)}, false
	}
	if y := frame.Min.Y - outline - statusH - between - size.Y; y >= screen.Min.Y {
		return image.Rectangle{Min: image.Pt(x, y), Max: image.Pt(x, y).Add(size)}, false
	}
	size = barSize(true)
	at = image.Rectangle{Max: size}.Add(image.Pt((frame.Min.X+frame.Max.X-size.X)/2, frame.Max.Y-overlap-size.Y))
	return keepIn(at, screen), true
}

// placeStatus puts the status line above the picture, or by the bar if there
// is no room there.
func (p *InPlace) placeStatus() {
	w, _ := appdraw.TextSize(p.ed.Status(), 1)
	size := image.Pt(w+8, statusH)
	at := image.Pt(p.frame.Min.X-outline, p.frame.Min.Y-outline-statusH)
	if p.ed.Grip || at.Y < p.screen.Min.Y { // a bar with a grip can be anywhere
		below, above := p.barAt.Max.Y+between, p.barAt.Min.Y-between-statusH
		at = image.Pt(p.barAt.Min.X, below)
		if p.ed.Grip && above >= p.screen.Min.Y || below+statusH > p.screen.Max.Y {
			at.Y = above
		}
	}
	p.statusAt = keepIn(image.Rectangle{Min: at, Max: at.Add(size)}, p.screen)
}

func keepIn(r, screen image.Rectangle) image.Rectangle {
	x := max(screen.Min.X, min(r.Min.X, screen.Max.X-r.Dx()))
	y := max(screen.Min.Y, min(r.Min.Y, screen.Max.Y-r.Dy()))
	return image.Rectangle{Max: r.Size()}.Add(image.Pt(x, y))
}

// Run handles input until the editor closes, then takes everything off the
// screen. It returns true if the user closed it by copying.
func (p *InPlace) Run() (copied bool) {
	defer p.c.Close()
	for {
		ev, err := p.c.WaitForEvent()
		if ev == nil && err == nil {
			return false // connection closed
		}
		// Everything that has arrived, then one redraw, so a fast mouse
		// can't get ahead of the drawing.
		for ev != nil || err != nil {
			p.handle(ev)
			ev, err = p.c.PollForEvent()
		}
		if p.ed.Closed {
			p.leave()
			return p.ed.Copied
		}
		p.redraw()
		p.c.Sync()
	}
}

// leave gives the focus back, unless the user has already moved on.
func (p *InPlace) leave() {
	if f, err := xproto.GetInputFocus(p.c).Reply(); err == nil && f.Focus == p.canvas {
		xproto.SetInputFocus(p.c, xproto.InputFocusPointerRoot, p.lastFocus, xproto.TimeCurrentTime)
	}
	for _, w := range []xproto.Window{p.status, p.bar, p.canvas} {
		xproto.DestroyWindow(p.c, w)
	}
	p.c.Sync()
	p.waitGone()
}

// waitGone returns once the editor is no longer on the screen inside the frame.
// Destroying its windows isn't enough: a compositor goes on showing them until
// it next draws, which can take a third of a second, and the camera would see
// them.
func (p *InPlace) waitGone() {
	l := p.leftovers()
	if l.n == 0 {
		return
	}
	at := l.in.Add(p.frame.Min)
	for end := time.Now().Add(goneLimit); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		img, err := xproto.GetImage(p.c, xproto.ImageFormatZPixmap, xproto.Drawable(p.root),
			int16(at.Min.X), int16(at.Min.Y), uint16(at.Dx()), uint16(at.Dy()), 0xffffffff).Reply()
		if err != nil || !l.shownIn(img.Data) {
			return
		}
	}
}

// leftovers is what the editor drew inside the frame that wasn't there before:
// the marks, the dashes, and the bar and status line where they lie over it.
type leftovers struct {
	in   image.Rectangle // the part of the picture they are all in
	view *image.RGBA
	is   []bool // for each pixel of in, whether it is one
	n    int
}

func (p *InPlace) leftovers() leftovers {
	b := p.ed.Doc.Bounds()
	before, view := image.NewRGBA(b), image.NewRGBA(b)
	p.ed.Doc.Render(before, nil)
	draw.Draw(view, b, p.ed.View(), b.Min, draw.Src)
	put := func(img image.Image, at image.Rectangle) {
		draw.Draw(view, at.Sub(p.frame.Min), img, img.Bounds().Min, draw.Src)
	}
	if p.barAt.Overlaps(p.frame) {
		put(p.ed.Bar(), p.barAt)
	}
	if p.statusAt.Overlaps(p.frame) {
		put(appdraw.Tag(p.statusText), p.statusAt)
	}
	differs := func(x, y int) bool { return view.RGBAAt(x, y) != before.RGBAAt(x, y) }
	l := leftovers{view: view}
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if differs(x, y) {
				l.in = l.in.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	l.is = make([]bool, l.in.Dx()*l.in.Dy())
	for i := range l.is {
		if differs(l.in.Min.X+i%l.in.Dx(), l.in.Min.Y+i/l.in.Dx()) {
			l.is[i] = true
			l.n++
		}
	}
	return l
}

// shownIn is whether they are still there in bgra, a picture of l.in taken from
// the screen. A few pixels can match by chance once something else is there.
func (l leftovers) shownIn(bgra []byte) bool {
	same := 0
	for i, is := range l.is {
		if !is || len(bgra) < i*4+4 {
			continue
		}
		c := l.view.RGBAAt(l.in.Min.X+i%l.in.Dx(), l.in.Min.Y+i/l.in.Dx())
		if bgra[i*4] == c.B && bgra[i*4+1] == c.G && bgra[i*4+2] == c.R {
			same++
		}
	}
	return same*10 > l.n
}

func (p *InPlace) handle(ev xgb.Event) {
	switch e := ev.(type) {
	case xproto.KeyPressEvent:
		p.ed.Key(p.kb.key(byte(e.Detail), e.State))
	case xproto.MappingNotifyEvent:
		p.readKeyboard()
	case xproto.FocusOutEvent:
		if e.Mode != xproto.NotifyModeGrab && time.Since(p.opened) < holdFocus {
			p.focus()
		}
	case xproto.ButtonPressEvent:
		p.focus()
		if e.Detail != 1 {
			return
		}
		at := image.Pt(int(e.EventX), int(e.EventY))
		switch {
		case e.Event == p.canvas:
			p.ed.Press(at)
		case e.Event == p.bar && p.ed.ButtonAt(at) != None:
			p.ed.Do(p.ed.ButtonAt(at))
		case e.Event == p.bar:
			p.barDrag = &at
		}
	case xproto.MotionNotifyEvent:
		at := image.Pt(int(e.EventX), int(e.EventY))
		switch {
		case e.Event == p.canvas:
			p.ed.Move(at, e.State&xproto.ModMaskShift != 0)
		case p.barDrag != nil:
			p.barAt = keepIn(image.Rectangle{Max: p.barAt.Size()}.Add(image.Pt(int(e.RootX), int(e.RootY)).Sub(*p.barDrag)), p.screen)
			p.placeStatus()
			p.move(p.bar, p.barAt)
			p.move(p.status, p.statusAt)
		default:
			p.ed.Hover(p.ed.ButtonAt(at))
		}
	case xproto.LeaveNotifyEvent:
		p.ed.Hover(None)
	case xproto.ButtonReleaseEvent:
		if e.Detail != 1 {
			return
		}
		if e.Event == p.canvas {
			p.ed.Release(image.Pt(int(e.EventX), int(e.EventY)), e.State&xproto.ModMaskShift != 0)
		}
		p.barDrag = nil
	case xproto.ExposeEvent:
		switch e.Window {
		case p.canvas:
			p.show(image.Rect(int(e.X), int(e.Y), int(e.X+e.Width), int(e.Y+e.Height)))
		case p.bar:
			p.drawnBar = barState{} // no such state: the bar always has a tool
		case p.status:
			p.statusText = ""
		}
	}
}

func (p *InPlace) move(w xproto.Window, at image.Rectangle) {
	xproto.ConfigureWindow(p.c, w, xproto.ConfigWindowX|xproto.ConfigWindowY|xproto.ConfigWindowWidth|xproto.ConfigWindowHeight,
		[]uint32{uint32(at.Min.X), uint32(at.Min.Y), uint32(at.Dx()), uint32(at.Dy())})
}

// show copies r of the picture to the window.
func (p *InPlace) show(r image.Rectangle) {
	xproto.CopyArea(p.c, xproto.Drawable(p.pixmap), xproto.Drawable(p.canvas), p.gc,
		int16(r.Min.X), int16(r.Min.Y), int16(r.Min.X), int16(r.Min.Y), uint16(r.Dx()), uint16(r.Dy()))
}

// redraw brings the windows up to date with the editor.
func (p *InPlace) redraw() {
	if r := p.ed.Refresh(); !r.Empty() {
		p.put(xproto.Drawable(p.pixmap), p.ed.View(), r)
		p.show(r)
	}
	now := barState{p.ed.Tool, p.ed.hover, p.ed.Colour, p.ed.Doc.CanUndo(), p.ed.Doc.CanRedo()}
	if now != p.drawnBar {
		if now.tool != p.drawnBar.tool {
			cur, ok := p.cursors[now.tool]
			if !ok {
				cur = p.cursors[None]
			}
			xproto.ChangeWindowAttributes(p.c, p.canvas, xproto.CwCursor, []uint32{uint32(cur)})
		}
		p.drawnBar = now
		img := p.ed.Bar()
		p.put(xproto.Drawable(p.bar), img, img.Bounds())
	}
	if s := p.ed.Status(); s != p.statusText {
		p.statusText = s
		p.placeStatus()
		p.move(p.status, p.statusAt)
		img := appdraw.Tag(s)
		p.put(xproto.Drawable(p.status), img, img.Bounds())
	}
}

// put copies r of img to the same place in d, in pieces small enough for X.
func (p *InPlace) put(d xproto.Drawable, img *image.RGBA, r image.Rectangle) {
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
		xproto.PutImage(p.c, xproto.ImageFormatZPixmap, d, p.gc, uint16(r.Dx()), uint16(n), int16(r.Min.X), int16(y), 0, p.depth, buf)
	}
}

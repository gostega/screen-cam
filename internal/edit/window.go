package edit

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"slices"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"

	"github.com/gostega/screen-cam/internal/config"
	appdraw "github.com/gostega/screen-cam/internal/draw"
	"github.com/gostega/screen-cam/internal/markup"
)

const (
	barH    = btnH + 2*barPad
	noteH   = 24  // the line at the bottom
	windowW = 656 // the toolbar just fits
	windowH = 420 // the smallest it can be, with room for the File menu

	// The largest a window opens. A bigger picture is scaled to fit.
	openW, openH = 1500, 950
)

// Result is how a job went.
type Result struct {
	Msg  string // for the user, or ""
	Kept bool   // the marks are now copied or saved
	Name string // the file the picture is now in, if that has changed
}

// Window shows an editor in an ordinary window, with a menu, zoom and
// scrolling. The desktop draws the frame round it.
type Window struct {
	// Do does what the editor can't: Copy, Save, SaveAs, SaveOver, Open and
	// OpenClipboard. pic is the finished picture. It runs apart from the
	// window, so it may show a dialog; the window takes no input meanwhile.
	Do func(c Command, pic *image.RGBA) Result
	// CanSaveOver is whether there is an original that can be written.
	CanSaveOver bool

	*display
	ed      *Editor
	name    string        // the file in the title
	inFile  bool          // the picture is in that file, apart from new marks
	kept    []markup.Mark // the marks in it
	win     xproto.Window
	buf     *image.RGBA // what the window shows
	v       view
	menu    int // the open one, or -1
	on      int // the item in it under the pointer, or -1
	titled  string
	at      image.Point // the pointer
	cur     xproto.Cursor
	drawn   shown
	busy    bool
	results chan Result
	then    Command // what is being done
	pan     *pan
	wmDel   xproto.Atom
}

// shown is what the last repaint depended on, apart from the picture.
type shown struct {
	size            image.Point
	zoom            float64
	off             image.Point
	menu, on        int
	bar             barState
	note, zoomLabel string
}

// pan is a drag that scrolls: the middle button, or a scrollbar.
type pan struct {
	from, off image.Point
	thumb     bool
	down      bool // of a scrollbar: the upright one
}

// OpenWindow makes a window for ed. name is the picture's file name; inFile
// is true if that file exists. Call Run to show it.
func OpenWindow(ed *Editor, name string, inFile bool) (*Window, error) {
	d, err := newDisplay()
	if err != nil {
		return nil, err
	}
	b := ed.Doc.Bounds()
	w := &Window{display: d, ed: ed, name: name, inFile: inFile, menu: -1, on: -1,
		results: make(chan Result, 1), v: view{pic: b.Size(), fit: true, zoom: 1}}
	size := openSize(b.Size(), d.screen.Size())
	w.resize(size)
	ed.Extra = w.command
	w.win, _ = xproto.NewWindowId(d.c)
	xproto.CreateWindow(d.c, xproto.WindowClassCopyFromParent, w.win, d.root, 0, 0, uint16(size.X), uint16(size.Y), 0,
		xproto.WindowClassInputOutput, d.visual, xproto.CwBackPixel|xproto.CwEventMask, []uint32{0x222a2e,
			xproto.EventMaskButtonPress | xproto.EventMaskButtonRelease | xproto.EventMaskPointerMotion | xproto.EventMaskLeaveWindow |
				xproto.EventMaskKeyPress | xproto.EventMaskExposure | xproto.EventMaskStructureNotify})
	w.describe()
	w.redraw()
	if err := xproto.MapWindowChecked(d.c, w.win).Check(); err != nil {
		d.c.Close()
		return nil, err
	}
	return w, nil
}

// openSize is the window's size for a picture.
func openSize(pic, screen image.Point) image.Point {
	fit := func(pic, chrome, least, most, screen int) int {
		return max(least, min(pic+chrome+2*margin, most, screen*85/100))
	}
	return image.Pt(fit(pic.X, 0, windowW, openW, screen.X), fit(pic.Y, menuH+barH+noteH, windowH, openH, screen.Y))
}

// describe tells the window manager what the window is.
func (w *Window) describe() {
	c := w.c
	bytes32 := func(vs ...uint32) []byte {
		b := make([]byte, 4*len(vs))
		for i, v := range vs {
			xgb.Put32(b[4*i:], v)
		}
		return b
	}
	set := func(prop, kind xproto.Atom, format byte, data []byte) {
		xproto.ChangeProperty(c, xproto.PropModeReplace, w.win, prop, kind, format, uint32(len(data)*8/int(format)), data)
	}
	w.wmDel = w.atom("WM_DELETE_WINDOW")
	set(w.atom("WM_PROTOCOLS"), xproto.AtomAtom, 32, bytes32(uint32(w.wmDel)))
	set(xproto.AtomWmClass, xproto.AtomString, 8, []byte("screen-cam\x00Screen Cam\x00"))
	set(w.atom("_NET_WM_WINDOW_TYPE"), xproto.AtomAtom, 32, bytes32(uint32(w.atom("_NET_WM_WINDOW_TYPE_NORMAL"))))
	const inputHint, minSize = 1, 1 << 4
	set(xproto.AtomWmHints, xproto.AtomWmHints, 32, bytes32(inputHint, 1, 1, 0, 0, 0, 0, 0, 0))
	hints := make([]uint32, 18)
	hints[0], hints[5], hints[6] = minSize, windowW, windowH
	set(xproto.AtomWmNormalHints, xproto.AtomWmSizeHints, 32, bytes32(hints...))
	if img, err := png.Decode(bytes.NewReader(appdraw.TrayIcon(false))); err == nil {
		b := img.Bounds()
		icon := []uint32{uint32(b.Dx()), uint32(b.Dy())}
		for y := range b.Dy() {
			for x := range b.Dx() {
				r, g, bl, a := img.At(x, y).RGBA()
				icon = append(icon, a>>8<<24|r>>8<<16|g>>8<<8|bl>>8)
			}
		}
		set(w.atom("_NET_WM_ICON"), xproto.AtomCardinal, 32, bytes32(icon...))
	}
}

// Say shows msg at the bottom of the window. Only before Run.
func (w *Window) Say(msg string) { w.ed.Say(msg); w.redraw() }

// Run handles input until the window closes.
func (w *Window) Run() {
	events := make(chan xgb.Event, 64)
	done := make(chan struct{})
	defer close(done)
	defer w.c.Close()
	go func() {
		defer close(events)
		for {
			ev, err := w.c.WaitForEvent()
			if ev == nil && err == nil {
				return // connection closed
			}
			if ev != nil {
				select {
				case events <- ev:
				case <-done:
					return
				}
			}
		}
	}()
	for {
		select {
		case ev, ok := <-events:
			if !ok {
				return
			}
			w.handle(ev)
			// Everything that has arrived, then one redraw, so a fast mouse
			// can't get ahead of the drawing.
			for more := true; more; {
				select {
				case ev, ok := <-events:
					if !ok {
						return
					}
					w.handle(ev)
				default:
					more = false
				}
			}
		case r := <-w.results:
			w.finish(r)
		}
		if w.ed.Closed {
			return
		}
		w.redraw()
		w.c.Sync()
	}
}

// command does what is different in a window. The rest is the editor's.
func (w *Window) command(c Command) bool {
	middle := w.v.area.Min.Add(w.v.area.Size().Div(2))
	switch c {
	case SaveOver:
		if !w.CanSaveOver {
			return true
		}
		w.start(c)
	case Copy, CopyClose, Save, SaveAs, Open, OpenClipboard:
		w.start(c)
	case ZoomIn, ZoomOut:
		w.v.setZoom(w.v.step(c == ZoomIn), middle)
	case ZoomActual:
		w.v.setZoom(1, middle)
	case ZoomFit:
		w.v.fit = true
		w.v.settle()
	default:
		return false
	}
	return true
}

// start hands c to Do. finish gets the result.
func (w *Window) start(c Command) {
	if w.busy || w.Do == nil {
		return
	}
	w.busy, w.then = true, c
	job := c
	if c == CopyClose {
		job = Copy
	}
	pic := w.ed.Picture()
	go func() { w.results <- w.Do(job, pic) }()
}

func (w *Window) finish(r Result) {
	w.busy = false
	w.ed.msg = r.Msg
	if r.Kept {
		w.ed.safe = w.ed.Doc.Marks()
	}
	if r.Name != "" {
		w.name, w.inFile, w.kept = r.Name, true, w.ed.Doc.Marks()
	}
	if w.then == CopyClose && r.Kept {
		w.ed.Closed, w.ed.Copied = true, true
	}
}

// title is the file, and whether what is on screen is in it.
func (w *Window) title() string {
	s := w.name
	if !w.inFile || !slices.Equal(w.ed.Doc.Marks(), w.kept) {
		s += " (not saved)"
	}
	return s + " - Screen Cam"
}

func (w *Window) resize(size image.Point) {
	w.buf = image.NewRGBA(image.Rectangle{Max: size})
	w.v.area = image.Rect(0, menuH+barH, size.X, max(menuH+barH+1, size.Y-noteH))
	w.v.settle()
}

func (w *Window) handle(ev xgb.Event) {
	switch e := ev.(type) {
	case xproto.ConfigureNotifyEvent:
		if s := image.Pt(int(e.Width), int(e.Height)); s != w.buf.Bounds().Size() {
			w.resize(s)
		}
	case xproto.ExposeEvent:
		w.put(xproto.Drawable(w.win), w.buf, image.Rect(int(e.X), int(e.Y), int(e.X+e.Width), int(e.Y+e.Height)))
	case xproto.MappingNotifyEvent:
		w.readKeyboard()
	case xproto.ClientMessageEvent:
		if e.Format == 32 && xproto.Atom(e.Data.Data32[0]) == w.wmDel && !w.stillBusy() {
			w.menu = -1
			w.ed.Do(Close)
		}
	case xproto.KeyPressEvent:
		if !w.stillBusy() {
			w.key(w.kb.key(byte(e.Detail), e.State))
		}
	case xproto.ButtonPressEvent:
		if e.Detail >= 4 && e.Detail <= 7 {
			w.wheel(e)
		} else if !w.stillBusy() {
			w.press(e)
		}
	case xproto.MotionNotifyEvent:
		w.motion(image.Pt(int(e.EventX), int(e.EventY)), e.State)
	case xproto.ButtonReleaseEvent:
		w.release(e)
	case xproto.LeaveNotifyEvent:
		w.ed.Hover(None)
	}
}

// stillBusy reports whether a job is running, and says so: its dialog may be
// behind something.
func (w *Window) stillBusy() bool {
	if w.busy && w.then != Copy && w.then != CopyClose {
		w.ed.msg = "Finish in the dialog first"
	}
	return w.busy
}

func (w *Window) wheel(e xproto.ButtonPressEvent) {
	if w.menu >= 0 {
		return
	}
	up := e.Detail == 4 || e.Detail == 6
	d := 60
	if up {
		d = -60
	}
	switch {
	case e.State&config.Ctrl != 0 && e.Detail <= 5:
		w.v.setZoom(w.v.step(up), image.Pt(int(e.EventX), int(e.EventY)))
	case e.State&config.Shift != 0 || e.Detail >= 6:
		w.v.off.X += d
	default:
		w.v.off.Y += d
	}
	w.v.settle()
}

// onBar is p on the toolbar.
func (w *Window) onBar(p image.Point) image.Point { return p.Sub(image.Pt(0, menuH)) }

func (w *Window) press(e xproto.ButtonPressEvent) {
	p := image.Pt(int(e.EventX), int(e.EventY))
	if w.menu >= 0 && e.Detail == 1 {
		if box, _ := menuBox(w.menu); !p.In(box) {
			t := titleAt(p)
			if t == w.menu {
				t = -1
			}
			w.menu, w.on = t, -1
		}
		return
	}
	across, down := w.v.thumbs()
	switch {
	case e.Detail == 2 && p.In(w.v.area):
		w.pan = &pan{from: p, off: w.v.off}
	case e.Detail != 1:
	case p.Y < menuH:
		w.menu, w.on = titleAt(p), -1
		w.ed.Hover(None)
	case p.Y < menuH+barH:
		w.ed.Do(w.ed.ButtonAt(w.onBar(p)))
	case p.In(across) || p.In(down):
		w.pan = &pan{from: p, off: w.v.off, thumb: true, down: p.In(down)}
	case p.In(w.v.area):
		w.ed.Press(w.v.toPicture(p))
	}
}

func titleAt(p image.Point) int {
	for i := range menus {
		if p.In(menuTitle(i)) {
			return i
		}
	}
	return -1
}

func (w *Window) motion(p image.Point, state uint16) {
	w.at = p
	if w.menu >= 0 {
		if t := titleAt(p); t >= 0 && t != w.menu {
			w.menu, w.on = t, -1
		} else {
			w.on = w.itemAt(p)
		}
		return
	}
	switch {
	case w.pan != nil && w.pan.thumb:
		w.v.dragThumb(w.pan.down, w.pan.off, p.Sub(w.pan.from))
	case w.pan != nil:
		w.v.off = w.pan.off.Sub(p.Sub(w.pan.from))
		w.v.settle()
	case w.ed.drag != nil:
		w.ed.Move(w.v.toPicture(p), state&config.Shift != 0)
	default:
		w.ed.Hover(w.ed.ButtonAt(w.onBar(p)))
	}
}

// setCursor shows the tool's pointer over the picture, and an arrow elsewhere.
func (w *Window) setCursor() {
	c := w.cursors[ToolSelect]
	if w.at.In(w.v.area) && w.menu < 0 {
		c = w.cursor(w.ed.Tool)
	}
	if c != w.cur {
		w.cur = c
		xproto.ChangeWindowAttributes(w.c, w.win, xproto.CwCursor, []uint32{uint32(c)})
	}
}

// itemAt is the item at p in the open menu that can be chosen, or -1.
func (w *Window) itemAt(p image.Point) int {
	_, items := menuBox(w.menu)
	for i, r := range items {
		if c := menus[w.menu].items[i].cmd; p.In(r) && c != None && w.enabled(c) {
			return i
		}
	}
	return -1
}

func (w *Window) enabled(c Command) bool {
	switch c {
	case SaveOver:
		return w.CanSaveOver
	case Undo:
		return w.ed.Doc.CanUndo()
	case Redo:
		return w.ed.Doc.CanRedo()
	case Delete:
		return w.ed.selected >= 0
	}
	return true
}

func (w *Window) release(e xproto.ButtonReleaseEvent) {
	p := image.Pt(int(e.EventX), int(e.EventY))
	switch {
	case e.Detail == 2:
		w.pan = nil
	case e.Detail != 1:
	case w.menu >= 0:
		if i := w.itemAt(p); i >= 0 {
			w.choose(i)
		}
	case w.pan != nil:
		w.pan = nil
	case w.ed.drag != nil:
		w.ed.Release(w.v.toPicture(p), e.State&config.Shift != 0)
	}
}

func (w *Window) choose(i int) {
	c := menus[w.menu].items[i].cmd
	w.menu, w.on = -1, -1
	w.ed.Do(c)
}

const (
	symLeft  = 0xff51
	symUp    = 0xff52
	symRight = 0xff53
	symDown  = 0xff54
	symF10   = 0xffc7
)

func (w *Window) key(k Key) {
	if w.menu >= 0 && k.Sym == symF10 {
		w.menu = -1
		return
	}
	if k.Mods == config.Alt || k.Mods == 0 && k.Sym == symF10 {
		for i, m := range menus {
			if k.Sym == symF10 && i == 0 || k.Sym|0x20 == uint32(m.name[0]|0x20) {
				w.ed.endTyping(true)
				w.menu, w.on = i, w.nextItem(i, -1, 1)
			}
		}
		return
	}
	if w.menu < 0 {
		w.ed.Key(k)
		return
	}
	n := len(menus)
	switch k.Sym {
	case symEscape:
		w.menu = -1
	case symLeft, symRight:
		w.menu = (w.menu + 1) % n
		if k.Sym == symLeft {
			w.menu = (w.menu + n - 2) % n
		}
		w.on = w.nextItem(w.menu, -1, 1)
	case symDown:
		w.on = w.nextItem(w.menu, w.on, 1)
	case symUp:
		w.on = w.nextItem(w.menu, w.on, -1)
	case symReturn, symKPEnter:
		if w.on >= 0 {
			w.choose(w.on)
		}
	default:
		if k.Mods&config.Ctrl != 0 { // a menu's shortcuts work while it is open
			w.menu = -1
			w.ed.Key(k)
		}
	}
}

// nextItem is the next item that can be chosen in menu m, going round.
func (w *Window) nextItem(m, from, by int) int {
	items := menus[m].items
	if from < 0 && by < 0 {
		from = len(items)
	}
	for range items {
		from = (from + by + len(items)) % len(items)
		if c := items[from].cmd; c != None && w.enabled(c) {
			return from
		}
	}
	return -1
}

// redraw brings the window up to date.
func (w *Window) redraw() {
	w.setCursor()
	size := w.buf.Bounds().Size()
	now := shown{size: size, zoom: w.v.zoom, off: w.v.off, menu: w.menu, on: w.on, bar: w.ed.barState(), note: w.ed.note(),
		zoomLabel: fmt.Sprintf("%d×%d  |  %s", w.v.pic.X, w.v.pic.Y, percent(w.v.zoom))}
	pic := w.ed.Refresh()
	was := w.drawn
	w.drawn = now
	if t := w.title(); t != w.titled {
		w.titled = t
		xproto.ChangeProperty(w.c, xproto.PropModeReplace, w.win, w.atom("_NET_WM_NAME"), w.atom("UTF8_STRING"), 8, uint32(len(t)), []byte(t))
		xproto.ChangeProperty(w.c, xproto.PropModeReplace, w.win, xproto.AtomWmName, w.atom("UTF8_STRING"), 8, uint32(len(t)), []byte(t))
	}
	if now.size != was.size || now.menu != was.menu || now.menu >= 0 && !pic.Empty() {
		w.paintBar()
		w.paintNote(now)
		w.v.draw(w.buf, w.ed.View(), w.v.area)
		w.paintMenu()
		w.put(xproto.Drawable(w.win), w.buf, w.buf.Bounds())
		return
	}
	if now.bar != was.bar && w.menu < 0 {
		w.paintBar()
		w.put(xproto.Drawable(w.win), w.buf, image.Rect(0, menuH, size.X, menuH+barH))
	}
	if now.note != was.note || now.zoomLabel != was.zoomLabel {
		w.put(xproto.Drawable(w.win), w.buf, w.paintNote(now))
	}
	dirty := w.v.toWindow(pic)
	if now.zoom != was.zoom || now.off != was.off {
		dirty = w.v.area
	}
	if !dirty.Empty() && (!pic.Empty() || dirty == w.v.area) {
		w.v.draw(w.buf, w.ed.View(), dirty)
		w.put(xproto.Drawable(w.win), w.buf, dirty)
	}
	if now.on != was.on && w.menu >= 0 {
		w.paintMenu()
		box, _ := menuBox(w.menu)
		w.put(xproto.Drawable(w.win), w.buf, box)
	}
}

func (w *Window) paintBar() {
	fill(w.buf, image.Rect(0, menuH, w.buf.Bounds().Dx(), menuH+barH), barBG)
	b := w.ed.Bar()
	copyTo(w.buf, b, image.Pt(0, menuH))
}

func (w *Window) paintMenu() {
	drawMenuLine(w.buf, w.menu)
	if w.menu >= 0 {
		drawMenu(w.buf, w.menu, w.on, w.enabled)
	}
}

// paintNote draws the bottom line and returns where it is. A long message is
// cut short, not drawn over the size.
func (w *Window) paintNote(s shown) image.Rectangle {
	b := w.buf.Bounds()
	at := image.Rect(0, max(0, b.Max.Y-noteH), b.Max.X, b.Max.Y)
	fill(w.buf, at, barBG)
	x := b.Max.X - 12 - textWidth(s.zoomLabel)
	note := []rune(s.note)
	for len(note) > 1 && textWidth(string(note)) > x-24 {
		note = append(note[:len(note)-2], '…')
	}
	write(w.buf, string(note), 12, at.Min.Y, noteH, white)
	write(w.buf, s.zoomLabel, x, at.Min.Y, noteH, iconFG)
	return at
}

// Package feedwin is the window that shows what the camera shows, for sharing
// in a call. It only displays: the app decides what is in it.
package feedwin

import (
	"fmt"
	"sync"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"

	"github.com/gostega/screen-cam/internal/wm"
)

// Title is what a call lists it as.
const Title = "Screen Cam feed"

// The smallest the window gets. A smaller picture is in the middle of it.
const minW, minH = 320, 180

const stripB = 250 << 10 // bytes sent in one request; X's own limit is 256 KiB

// Window is the feed's window. It is always the size of the picture, so that a
// call gets every pixel.
type Window struct {
	// Hidden is called when the desktop has minimised it. A call then goes on
	// getting its last picture, whatever Show is given.
	Hidden func()

	c     *xgb.Conn
	win   xproto.Window
	root  xproto.Window
	gc    xproto.Gcontext
	depth byte
	del   xproto.Atom

	mu     sync.Mutex
	pix    xproto.Pixmap // what the window shows
	w, h   int           // its size
	closed bool
}

// Open shows a w×h window. Call Run to keep it up.
func Open(w, h int) (*Window, error) {
	c, err := xgb.NewConn()
	if err != nil {
		return nil, fmt.Errorf("connect to X: %w", err)
	}
	s := xproto.Setup(c).DefaultScreen(c)
	f := &Window{c: c, root: s.Root, depth: s.RootDepth, w: max(w, minW), h: max(h, minH)}
	f.win, _ = xproto.NewWindowId(c)
	// The picture keeps its place while the window changes size, so a call
	// never gets a blank one.
	xproto.CreateWindow(c, xproto.WindowClassCopyFromParent, f.win, s.Root, 0, 0, uint16(f.w), uint16(f.h), 0,
		xproto.WindowClassInputOutput, s.RootVisual, xproto.CwBackPixel|xproto.CwBitGravity|xproto.CwEventMask, []uint32{0,
			xproto.GravityNorthWest, xproto.EventMaskExposure | xproto.EventMaskStructureNotify | xproto.EventMaskPropertyChange})
	f.gc, _ = xproto.NewGcontextId(c)
	xproto.CreateGC(c, f.gc, xproto.Drawable(f.win), xproto.GcForeground|xproto.GcGraphicsExposures, []uint32{0, 0})
	f.newPixmap()
	f.del = wm.Describe(c, f.win)
	wm.Title(c, f.win, Title)
	wm.Fixed(c, f.win, f.w, f.h)
	wm.OnlyMoveAndClose(c, f.win)
	if err := xproto.MapWindowChecked(c, f.win).Check(); err != nil {
		c.Close()
		return nil, err
	}
	return f, nil
}

func (f *Window) newPixmap() {
	if f.pix != 0 {
		xproto.FreePixmap(f.c, f.pix)
	}
	f.pix, _ = xproto.NewPixmapId(f.c)
	xproto.CreatePixmap(f.c, f.depth, f.pix, xproto.Drawable(f.win), uint16(f.w), uint16(f.h))
	xproto.PolyFillRectangle(f.c, xproto.Drawable(f.pix), f.gc, []xproto.Rectangle{{Width: uint16(f.w), Height: uint16(f.h)}})
}

// Size is how big the window is.
func (f *Window) Size() (w, h int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.w, f.h
}

// Show puts a w×h BGRA picture in the window, and the window at its size. It
// is on the screen when Show returns.
func (f *Window) Show(bgra []byte, w, h int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return
	}
	ww, wh := max(w, minW), max(h, minH)
	if ww != f.w || wh != f.h {
		f.w, f.h = ww, wh
		f.newPixmap()
		wm.Fixed(f.c, f.win, ww, wh)
		xproto.ConfigureWindow(f.c, f.win, xproto.ConfigWindowWidth|xproto.ConfigWindowHeight, []uint32{uint32(ww), uint32(wh)})
	} else if w < ww || h < wh { // the last one may have been bigger
		xproto.PolyFillRectangle(f.c, xproto.Drawable(f.pix), f.gc, []xproto.Rectangle{{Width: uint16(ww), Height: uint16(wh)}})
	}
	// Into the pixmap first, so that the window never shows half a picture.
	rows := max(1, stripB/(w*4))
	for y := 0; y < h; y += rows {
		n := min(rows, h-y)
		xproto.PutImage(f.c, xproto.ImageFormatZPixmap, xproto.Drawable(f.pix), f.gc, uint16(w), uint16(n),
			int16((ww-w)/2), int16((wh-h)/2+y), 0, f.depth, bgra[y*w*4:(y+n)*w*4])
	}
	f.paint()
	f.c.Sync()
}

func (f *Window) paint() {
	xproto.CopyArea(f.c, xproto.Drawable(f.pix), xproto.Drawable(f.win), f.gc, 0, 0, 0, 0, uint16(f.w), uint16(f.h))
}

// Raise brings the window to the front.
func (f *Window) Raise() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return
	}
	const pager = 2 // or some desktops only flash it in the taskbar
	ev := xproto.ClientMessageEvent{Format: 32, Window: f.win, Type: wm.Atom(f.c, "_NET_ACTIVE_WINDOW"),
		Data: xproto.ClientMessageDataUnionData32New([]uint32{pager, 0, 0, 0, 0})}
	xproto.SendEvent(f.c, false, f.root, xproto.EventMaskSubstructureNotify|xproto.EventMaskSubstructureRedirect, string(ev.Bytes()))
	f.c.Sync()
}

// Close takes the window down, and Run returns.
func (f *Window) Close() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.closed {
		f.closed = true
		f.c.Close()
	}
}

// Run looks after the window until it is closed.
func (f *Window) Run() {
	defer f.Close()
	state, hidden := wm.Atom(f.c, "_NET_WM_STATE"), wm.Atom(f.c, "_NET_WM_STATE_HIDDEN")
	was := false
	for {
		ev, err := f.c.WaitForEvent()
		if ev == nil && err == nil {
			return // connection closed
		}
		switch e := ev.(type) {
		case xproto.ExposeEvent:
			f.mu.Lock()
			if !f.closed && e.Count == 0 {
				f.paint()
			}
			f.mu.Unlock()
		case xproto.ClientMessageEvent:
			if e.Format == 32 && xproto.Atom(e.Data.Data32[0]) == f.del {
				return
			}
		case xproto.PropertyNotifyEvent:
			if e.Atom != state {
				continue
			}
			now := false
			if p, err := xproto.GetProperty(f.c, false, f.win, state, xproto.AtomAtom, 0, 32).Reply(); err == nil {
				for i := 0; i+4 <= len(p.Value); i += 4 {
					now = now || xproto.Atom(xgb.Get32(p.Value[i:])) == hidden
				}
			}
			if now && !was && f.Hidden != nil {
				f.Hidden()
			}
			was = now
		}
	}
}

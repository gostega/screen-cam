package app

import (
	"bytes"
	"errors"
	"image"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"

	"github.com/gostega/screen-cam/internal/capture"
	"github.com/gostega/screen-cam/internal/feedwin"
	"github.com/gostega/screen-cam/internal/viewport"
)

// lastPicture is a camera that keeps its last picture.
type lastPicture struct {
	mu  sync.Mutex
	pic []byte
	n   int
}

func (l *lastPicture) Write(b []byte) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.pic, l.n = append(l.pic[:0], b...), l.n+1
	return nil
}

// feedWindow is the window to share, as the desktop has it.
func (d *desk) feedWindow() (win xproto.Window, size image.Point) {
	name, _ := xproto.InternAtom(d.c, false, 12, "_NET_WM_NAME").Reply()
	var look func(w xproto.Window)
	look = func(w xproto.Window) {
		if p, err := xproto.GetProperty(d.c, false, w, name.Atom, 0, 0, 64).Reply(); err == nil && string(p.Value) == feedwin.Title && win == 0 {
			if a, err := xproto.GetWindowAttributes(d.c, w).Reply(); err == nil && a.MapState == xproto.MapStateViewable {
				if g, err := xproto.GetGeometry(d.c, xproto.Drawable(w)).Reply(); err == nil {
					win, size = w, image.Pt(int(g.Width), int(g.Height))
				}
			}
		}
		if t, err := xproto.QueryTree(d.c, w).Reply(); err == nil {
			for _, k := range t.Children {
				look(k)
			}
		}
	}
	look(d.root)
	return win, size
}

// TestFeedWindow has the window to share open through everything that changes
// what a call sees. It must show what the camera does, at the frame's own size.
func TestFeedWindow(t *testing.T) {
	d := newDesk(t)
	a, back := d.app()
	defer a.ui.Close()
	x, err := capture.Connect()
	if err != nil {
		t.Fatal(err)
	}
	cam, stop := &lastPicture{}, make(chan struct{})
	go a.runCamera(cam, x, stop)
	defer func() { close(stop); time.Sleep(50 * time.Millisecond) }()

	// Something to see in the frame: single red pixels, which only a picture
	// at full size can show.
	patch, _ := xproto.NewWindowId(d.c)
	pix, _ := xproto.NewPixmapId(d.c)
	gc, _ := xproto.NewGcontextId(d.c)
	s := xproto.Setup(d.c).DefaultScreen(d.c)
	xproto.CreatePixmap(d.c, s.RootDepth, pix, xproto.Drawable(d.root), 200, 100)
	xproto.CreateGC(d.c, gc, xproto.Drawable(pix), xproto.GcForeground, []uint32{0x20c020})
	xproto.PolyFillRectangle(d.c, xproto.Drawable(pix), gc, []xproto.Rectangle{{Width: 200, Height: 100}})
	xproto.ChangeGC(d.c, gc, xproto.GcForeground, []uint32{0xff0000})
	xproto.PolyPoint(d.c, xproto.CoordModeOrigin, xproto.Drawable(pix), gc, []xproto.Point{{X: 11, Y: 11}, {X: 13, Y: 11}})
	xproto.CreateWindow(d.c, s.RootDepth, patch, back, 900, 500, 200, 100, 0, xproto.WindowClassInputOutput, s.RootVisual, xproto.CwBackPixmap, []uint32{uint32(pix)})
	xproto.MapWindow(d.c, patch)

	open := func() {
		t.Helper()
		a.openFeedWindow()
		d.wait("the window", func() bool { w, _ := d.feedWindow(); return w != 0 })
		w, _ := d.feedWindow()
		xproto.ConfigureWindow(d.c, w, xproto.ConfigWindowX|xproto.ConfigWindowY, []uint32{20, 40}) // clear of the frame
		d.c.Sync()
		time.Sleep(200 * time.Millisecond)
	}
	grab := func() ([]byte, image.Point) {
		t.Helper()
		w, size := d.feedWindow()
		b, err := d.x.Grab(xproto.Drawable(w), 0, 0, size.X, size.Y)
		if err != nil {
			t.Fatal("grab the window:", err)
		}
		return b, size
	}
	at := func(px, py int) uint32 {
		b, size := grab()
		i := (py*size.X + px) * 4
		return uint32(b[i+2])<<16 | uint32(b[i+1])<<8 | uint32(b[i])
	}
	// same is whether the window shows what the camera last did.
	same := func() bool {
		b, size := grab()
		got := newToCamera("").render(&feedPic{b, size.X, size.Y})
		cam.mu.Lock()
		defer cam.mu.Unlock()
		return bytes.Equal(got, cam.pic)
	}
	both := func(what string, w, h int) {
		t.Helper()
		d.wait(what+" in the window, as on the camera", func() bool {
			_, size := d.feedWindow()
			return size == image.Pt(w, h) && same()
		})
		d.look("feed-" + what)
	}
	toggle := func() { t.Helper(); time.Sleep(50 * time.Millisecond); a.toggle() }

	open()
	if w, size := d.feedWindow(); w == 0 || size != image.Pt(640, 480) {
		t.Errorf("the window opens at %v, not the frame's size", size)
	}
	if c := at(5, 5); c != 0x222a2e {
		t.Errorf("with the feed off the window has %#x, not the off card", c)
	}
	toggle()
	both("live", 640, 480)
	for px, want := range map[int]uint32{210: 0x20c020, 211: 0xff0000, 212: 0x20c020, 213: 0xff0000} {
		if c := at(px, 111); c != want {
			t.Errorf("pixel %d is %#x in the window, and %#x on the screen", px, c, want)
		}
	}

	// ---- the frame changes size, and the window with it ----
	resize := func(w, h int) {
		a.mu.Lock()
		a.applyRectLocked(viewport.Rect{X: 1000, Y: 700, W: w, H: h})
		a.mu.Unlock()
	}
	resize(900, 600)
	both("bigger", 900, 600)
	resize(100, 60) // too small for a window, so it is in the middle of one
	d.wait("the small frame", func() bool {
		_, s := d.feedWindow()
		return s == image.Pt(320, 180) && at(160, 90) == 0xe0e0e0 && at(5, 5) == 0
	})
	a.mu.Lock()
	a.applyRectLocked(viewport.Rect{X: 700, Y: 400, W: 640, H: 480})
	a.mu.Unlock()
	both("back again", 640, 480)

	// ---- annotated: paused, then with the marks, then off ----
	d.key(kCtrl, kAlt, 'e')
	d.wait("the editor", a.busy)
	time.Sleep(700 * time.Millisecond)
	d.key('p')
	d.drag(image.Pt(880, 480), image.Pt(1120, 620))
	time.Sleep(200 * time.Millisecond)
	if c := at(211, 111); c != 0xff0000 {
		t.Errorf("paused, the window shows %#x, not the picture from before", c)
	}
	both("paused", 640, 480)
	d.click(markupButton, 1)
	d.wait("the marks", func() bool { return at(211, 111) != 0xff0000 })
	both("marks", 640, 480)
	d.key(0xff1b)
	time.Sleep(100 * time.Millisecond)
	d.key(0xff1b)
	d.wait("Esc to close", func() bool { return !a.busy() })
	d.wait("the off card", func() bool { return at(5, 5) == 0x222a2e })
	if a.live {
		t.Error("the feed is still on after hiding something")
	}
	time.Sleep(tooSoon)

	// ---- closed, the camera goes on ----
	toggle()
	both("live again", 640, 480)
	shut := func() {
		t.Helper()
		w, _ := d.feedWindow()
		proto, _ := xproto.InternAtom(d.c, false, 12, "WM_PROTOCOLS").Reply()
		del, _ := xproto.InternAtom(d.c, false, 16, "WM_DELETE_WINDOW").Reply()
		ev := xproto.ClientMessageEvent{Format: 32, Window: w, Type: proto.Atom, Data: xproto.ClientMessageDataUnionData32New([]uint32{uint32(del.Atom), 0, 0, 0, 0})}
		xproto.SendEvent(d.c, false, w, 0, string(ev.Bytes()))
		d.wait("the window to close", func() bool { a.mu.Lock(); defer a.mu.Unlock(); return a.feedWin == nil })
	}
	shut()
	cam.mu.Lock()
	n := cam.n
	cam.mu.Unlock()
	time.Sleep(300 * time.Millisecond)
	cam.mu.Lock()
	n = cam.n - n
	cam.mu.Unlock()
	if !a.live || n < 3 {
		t.Errorf("with the window closed the feed is live: %v, and the camera got %d pictures", a.live, n)
	}
	toggle()
}

// TestFeedWindowWithoutCamera is someone who has no camera device, or whose
// whole screen is the frame.
func TestFeedWindowWithoutCamera(t *testing.T) {
	d := newDesk(t)
	a, _ := d.app()
	defer a.ui.Close()
	x, err := capture.Connect()
	if err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	a.camErr = errors.New("no such device")
	go a.runCamera(nil, x, stop)
	defer func() { close(stop); time.Sleep(50 * time.Millisecond) }()
	live := func() bool { a.mu.Lock(); defer a.mu.Unlock(); return a.live }

	if a.toggle(); live() {
		t.Error("the feed went on with nowhere to go")
	}
	a.openFeedWindow()
	d.wait("the window", func() bool { w, _ := d.feedWindow(); return w != 0 })
	a.mu.Lock()
	a.applyRectLocked(viewport.Rect{W: a.screenW, H: a.screenH})
	a.mu.Unlock()
	if a.toggle(); !live() {
		t.Fatal("the feed can't be turned on with the window open")
	}
	full := image.Pt(a.screenW, a.screenH)
	d.wait("a window as big as the screen", func() bool { _, s := d.feedWindow(); return s == full })
	n := 0
	for start := time.Now(); time.Since(start) < 2*time.Second; time.Sleep(time.Millisecond) {
		a.mu.Lock()
		if a.sent.W > 0 {
			n++
			a.sent = viewport.Rect{}
		}
		a.mu.Unlock()
	}
	t.Logf("%.0f pictures a second at %v", float64(n)/2, full)

	a.mu.Lock()
	w := a.feedWin
	a.mu.Unlock()
	w.Close()
	d.wait("the feed to go off with the window", func() bool { return !live() })
}

// TestFeedWindowMinimised asks the desktop to minimise it, which freezes what a
// call sees. The desktop shouldn't offer to, and the app must hear of it.
func TestFeedWindowMinimised(t *testing.T) {
	if os.Getenv("PANEL_TEST_COMPOSITOR") == "" {
		t.Skip("needs a desktop")
	}
	d := newDesk(t)
	w, err := feedwin.Open(400, 300)
	if err != nil {
		t.Fatal(err)
	}
	hidden := make(chan bool, 4)
	w.Hidden = func() { hidden <- true }
	go w.Run()
	defer w.Close()
	d.wait("the window", func() bool { w, _ := d.feedWindow(); return w != 0 })
	time.Sleep(500 * time.Millisecond)
	win, _ := d.feedWindow()
	atom := func(s string) xproto.Atom {
		r, _ := xproto.InternAtom(d.c, false, uint16(len(s)), s).Reply()
		return r.Atom
	}
	p, err := xproto.GetProperty(d.c, false, win, atom("_NET_WM_ALLOWED_ACTIONS"), xproto.AtomAtom, 0, 32).Reply()
	if err != nil || len(p.Value) == 0 {
		t.Skip("there is no window manager here")
	}
	for i := 0; i+4 <= len(p.Value); i += 4 {
		if xproto.Atom(xgb.Get32(p.Value[i:])) == atom("_NET_WM_ACTION_MINIMIZE") {
			t.Error("the desktop offers to minimise it")
		}
	}
	ev := xproto.ClientMessageEvent{Format: 32, Window: win, Type: atom("WM_CHANGE_STATE"), Data: xproto.ClientMessageDataUnionData32New([]uint32{3, 0, 0, 0, 0})}
	xproto.SendEvent(d.c, false, d.root, xproto.EventMaskSubstructureNotify|xproto.EventMaskSubstructureRedirect, string(ev.Bytes()))
	d.c.Sync()
	select {
	case <-hidden:
		t.Log("minimised anyway, and the app heard")
	case <-time.After(1500 * time.Millisecond):
		t.Log("it stays up when asked to minimise")
	}
}

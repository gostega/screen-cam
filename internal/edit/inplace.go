package edit

import (
	"image"
	"image/draw"
	"slices"
	"sync"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/shape"
	"github.com/jezek/xgb/xproto"

	appdraw "github.com/gostega/screen-cam/internal/draw"
)

const (
	outline = 3  // the frame's outline, which xui draws round the picture
	statusH = 21 // the height of the status line, and of the lamp
	between = 2  // between the status line and the bar
	overlap = 12 // from the picture's edge to a bar lying over it
)

// holdFocus is how long after opening the editor takes the keyboard back if
// something else gets it. A menu that has just closed returns it to the window
// that had it before.
const holdFocus = 700 * time.Millisecond

// goneLimit is the longest to wait, after closing, for the editor to leave the
// screen. Something that looks the same may have been there all along.
const goneLimit = 2 * time.Second

// InPlace shows an editor on the screen exactly where its picture came from,
// with the toolbar beside it and a lamp that says what a call sees. It has its own X connection and event loop.
//
// It takes the keyboard by asking for the focus, not by grabbing it: a grab
// this long would keep the screen from locking.
type InPlace struct {
	*display
	ed                  *Editor
	frame               image.Rectangle
	canvas, bar, status xproto.Window
	lamp                xproto.Window
	pixmap              xproto.Pixmap // what the canvas shows, for repainting it
	lastFocus           xproto.Window
	opened              time.Time

	barAt      image.Rectangle
	statusAt   image.Rectangle
	lampAt     image.Rectangle
	barDrag    *image.Point // where on the bar it is held
	barMoved   bool         // the user has put it somewhere
	statusText string
	drawnBar   barState
	drawnLamp  lampState

	mu           sync.Mutex // for what other goroutines tell it
	live, markup bool
	steady       bool // the lamp mustn't blink
	dark         bool // the dark half of the lamp's blink
	disconnected bool
}

type lampState struct {
	feed appdraw.Feed
	lit  bool
}

// lampBlink is how long the lamp is lit, and then dark, as xui's is.
const lampBlink = 500 * time.Millisecond

// OpenInPlace puts ed's picture and the toolbar on screen, with the picture's
// top left corner at at.
func OpenInPlace(ed *Editor, at image.Point) (*InPlace, error) {
	d, err := newDisplay()
	if err != nil {
		return nil, err
	}
	p := &InPlace{display: d, ed: ed, frame: ed.Doc.Bounds().Add(at), live: ed.live, markup: ed.markup, steady: ed.feed.Steady}
	if err := p.open(); err != nil {
		d.c.Close()
		return nil, err
	}
	return p, nil
}

func (p *InPlace) open() error {
	c := p.c
	if err := shape.Init(c); err != nil {
		return err
	}
	b := p.ed.Doc.Bounds()
	p.pixmap, _ = xproto.NewPixmapId(c)
	if err := xproto.CreatePixmapChecked(c, p.depth, p.pixmap, xproto.Drawable(p.root), uint16(b.Dx()), uint16(b.Dy())).Check(); err != nil {
		return err
	}
	p.barAt, p.ed.bar.grip = placeBar(p.frame, p.screen, p.ed.bar)
	p.placeLamp()
	p.placeStatus()

	const buttons = xproto.EventMaskButtonPress | xproto.EventMaskButtonRelease
	p.canvas = p.window(p.frame, xproto.CwBackPixmap, xproto.BackPixmapNone,
		buttons|xproto.EventMaskButtonMotion|xproto.EventMaskExposure|xproto.EventMaskKeyPress|xproto.EventMaskFocusChange)
	p.bar = p.window(p.barAt, xproto.CwBackPixel, 0x222a2e,
		buttons|xproto.EventMaskPointerMotion|xproto.EventMaskLeaveWindow|xproto.EventMaskExposure)
	p.status = p.window(p.statusAt, xproto.CwBackPixel, 0xff4a3a, xproto.EventMaskExposure)
	p.lamp = p.window(p.lampAt, xproto.CwBackPixel, 0x222a2e, xproto.EventMaskExposure)
	// It can lie over the picture, so clicks go through it.
	shape.Rectangles(c, shape.SoSet, shape.SkInput, xproto.ClipOrderingUnsorted, p.lamp, 0, 0, nil)
	p.setType(p.windows()...)

	p.redraw() // the picture is ready before the window shows
	for _, w := range p.windows() {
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

// windows is all of them, the lowest first.
func (p *InPlace) windows() []xproto.Window {
	return []xproto.Window{p.canvas, p.bar, p.status, p.lamp}
}

// window makes one the window manager leaves alone, on top of the rest.
func (p *InPlace) window(at image.Rectangle, bg, val uint32, events uint32) xproto.Window {
	w, _ := xproto.NewWindowId(p.c)
	xproto.CreateWindow(p.c, xproto.WindowClassCopyFromParent, w, p.root, int16(at.Min.X), int16(at.Min.Y), uint16(at.Dx()), uint16(at.Dy()), 0,
		xproto.WindowClassInputOutput, p.visual,
		bg|xproto.CwOverrideRedirect|xproto.CwEventMask, []uint32{val, 1, events})
	return w
}

// setType keeps compositors from adding a shadow or an animation, as
// xui.setType does.
func (p *InPlace) setType(ws ...xproto.Window) {
	b := make([]byte, 4)
	xgb.Put32(b, uint32(p.atom("_NET_WM_WINDOW_TYPE_DND")))
	for _, w := range ws {
		xproto.ChangeProperty(p.c, xproto.PropModeReplace, w, p.atom("_NET_WM_WINDOW_TYPE"), xproto.AtomAtom, 32, 1, b)
	}
}

func (p *InPlace) focus() {
	xproto.SetInputFocus(p.c, xproto.InputFocusPointerRoot, p.canvas, xproto.TimeCurrentTime)
}

// placeBar is where the toolbar goes for a frame: below it, above it (over the
// status line), or with no room for either, over the bottom of the picture.
// over is true for the last. k is the buttons the bar has.
func placeBar(frame, screen image.Rectangle, k barKind) (at image.Rectangle, over bool) {
	k.grip = false
	size := barSize(k)
	x := max(screen.Min.X, min(frame.Min.X-outline, screen.Max.X-size.X))
	if y := frame.Max.Y + 2*outline; y+size.Y <= screen.Max.Y {
		return image.Rectangle{Min: image.Pt(x, y), Max: image.Pt(x, y).Add(size)}, false
	}
	if y := frame.Min.Y - outline - statusH - between - size.Y; y >= screen.Min.Y {
		return image.Rectangle{Min: image.Pt(x, y), Max: image.Pt(x, y).Add(size)}, false
	}
	k.grip = true
	size = barSize(k)
	at = image.Rectangle{Max: size}.Add(image.Pt((frame.Min.X+frame.Max.X-size.X)/2, frame.Max.Y-overlap-size.Y))
	return keepIn(at, screen), true
}

// feed is what the lamp says.
func (p *InPlace) feed() appdraw.Feed { return appdraw.FeedNow(p.ed.live, p.ed.markup) }

// placeLamp puts the lamp above the picture at its right edge, or below it. With
// no room for either it lies over the picture, which a call gets separately.
func (p *InPlace) placeLamp() {
	w, h := appdraw.LampSize(p.feed().String())
	free := func(x, y int) bool {
		p.lampAt = keepIn(image.Rect(x, y, x+w, y+h), p.screen)
		return p.lampAt.Min.Y == y && !p.lampAt.Overlaps(p.barAt)
	}
	f, right := p.frame, p.frame.Max.X+outline-w
	if free(right, f.Min.Y-outline-h) || !p.ed.bar.grip && (free(right, f.Max.Y+2*outline) || free(right, p.barAt.Max.Y+between)) {
		return
	}
	// A bar that lies over the picture too can be dragged to any one of these.
	_ = free(f.Max.X-overlap-w, f.Min.Y+overlap) || free(f.Min.X+overlap, f.Min.Y+overlap) || free(f.Max.X-overlap-w, f.Max.Y-overlap-h)
}

// placeStatus puts the status line above the picture, or by the bar if there
// is no room there. It makes way for the lamp.
func (p *InPlace) placeStatus() {
	w, _ := appdraw.TextSize(p.ed.Status(), 1)
	bar, grip := p.barAt, p.ed.bar.grip
	left, right := bar.Min.X, bar.Max.X-w-8
	below, above := bar.Max.Y+between, bar.Min.Y-between-statusH
	under := []image.Point{{X: left, Y: below}, {X: left, Y: below + statusH}, {X: right, Y: below}}
	over := []image.Point{{X: left, Y: above}, {X: left, Y: above - statusH}, {X: right, Y: above}}
	spots := append(over, under...) // with a grip the bar can be anywhere
	if !grip {
		x, y := p.frame.Min.X-outline, p.frame.Min.Y-outline-statusH
		spots = slices.Concat([]image.Point{{X: x, Y: y}, {X: x, Y: y - statusH}}, under, over)
	}
	for _, onPicture := range []bool{grip, true} { // only if there is nowhere else
		for _, s := range spots {
			at := keepIn(image.Rect(s.X, s.Y, s.X+w+8, s.Y+statusH), p.screen)
			if at.Min.Y == s.Y && !at.Overlaps(bar) && !at.Overlaps(p.lampAt) && (onPicture || !at.Overlaps(p.frame)) {
				p.statusAt = at
				return
			}
		}
	}
	p.statusAt = keepIn(image.Rect(left, below, left+w+8, below+statusH), p.screen)
}

// SetCamera says whether the camera is on, whether it shows the marks, and
// whether the lamp must stay lit. It can be called from anywhere, at any time.
func (p *InPlace) SetCamera(live, markup, steady bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.live == live && p.markup == markup && p.steady == steady {
		return
	}
	p.live, p.markup, p.steady = live, markup, steady
	p.wake()
}

// wake has Run look at what it has been told. Called with p.mu held.
func (p *InPlace) wake() {
	if p.disconnected {
		return
	}
	ev := xproto.ClientMessageEvent{Format: 32, Window: p.canvas, Type: xproto.AtomNotice, Data: xproto.ClientMessageDataUnionData32New(make([]uint32, 5))}
	xproto.SendEvent(p.c, false, p.canvas, 0, string(ev.Bytes()))
}

// blink turns the lamp on and off until stop closes.
func (p *InPlace) blink(stop <-chan struct{}) {
	t := time.NewTicker(lampBlink)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
		}
		p.mu.Lock()
		if !p.steady && appdraw.FeedNow(p.live, p.markup).Blinks() {
			p.dark = !p.dark
			p.wake()
		}
		p.mu.Unlock()
	}
}

// follow does what SetCamera was told.
func (p *InPlace) follow() {
	p.mu.Lock()
	live, markup := p.live, p.markup
	p.mu.Unlock()
	p.ed.SetCamera(live, markup)
}

func keepIn(r, screen image.Rectangle) image.Rectangle {
	x := max(screen.Min.X, min(r.Min.X, screen.Max.X-r.Dx()))
	y := max(screen.Min.Y, min(r.Min.Y, screen.Max.Y-r.Dy()))
	return image.Rectangle{Max: r.Size()}.Add(image.Pt(x, y))
}

// Run handles input until the editor closes, then takes everything off the
// screen. It returns true if the user closed it by copying.
func (p *InPlace) Run() (copied bool) {
	stop := make(chan struct{})
	go p.blink(stop)
	defer func() {
		close(stop)
		p.mu.Lock()
		p.disconnected = true
		p.mu.Unlock()
		p.c.Close()
	}()
	for {
		ev, err := p.c.WaitForEvent()
		if ev == nil && err == nil {
			return false // connection closed
		}
		// Everything that has arrived, then one redraw, so a fast mouse
		// can't get ahead of the drawing.
		for ev != nil || err != nil {
			p.handle(ev)
			p.follow() // so the next press of a button knows what this one did
			ev, err = p.c.PollForEvent()
		}
		if p.ed.Closed {
			p.leave()
			return p.ed.Copied
		}
		p.follow()
		p.redraw()
		p.c.Sync()
	}
}

// leave gives the focus back, unless the user has already moved on.
func (p *InPlace) leave() {
	if f, err := xproto.GetInputFocus(p.c).Reply(); err == nil && f.Focus == p.canvas {
		xproto.SetInputFocus(p.c, xproto.InputFocusPointerRoot, p.lastFocus, xproto.TimeCurrentTime)
	}
	for _, w := range p.windows() {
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
// the marks, the dashes, and the bar, status line and lamp where they lie over it.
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
	if f := p.drawnLamp.feed; p.lampAt.Overlaps(p.frame) {
		put(appdraw.Lamp(f, f.String(), p.drawnLamp.lit), p.lampAt)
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

// Aside takes the editor off the screen while f shows a dialog, which would
// otherwise be behind it, then brings it back with the keyboard. Only from
// something Run has called.
func (p *InPlace) Aside(f func()) {
	for _, w := range p.windows() {
		xproto.UnmapWindow(p.c, w)
	}
	p.c.Sync()
	f()
	for _, w := range p.windows() {
		xproto.MapWindow(p.c, w)
	}
	p.opened = time.Now() // the closing dialog gives the keyboard to another window
	p.focus()
	p.c.Sync()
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
			p.barMoved = true
			p.barAt = keepIn(image.Rectangle{Max: p.barAt.Size()}.Add(image.Pt(int(e.RootX), int(e.RootY)).Sub(*p.barDrag)), p.screen)
			p.placeLamp()
			p.placeStatus()
			p.move(p.bar, p.barAt)
			p.move(p.lamp, p.lampAt)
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
		case p.lamp:
			p.drawnLamp = lampState{}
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
	now := p.ed.barState()
	if now != p.drawnBar {
		if now.tool != p.drawnBar.tool {
			xproto.ChangeWindowAttributes(p.c, p.canvas, xproto.CwCursor, []uint32{uint32(p.cursor(now.tool))})
		}
		p.drawnBar = now
		img := p.ed.Bar()
		p.put(xproto.Drawable(p.bar), img, img.Bounds())
	}
	p.mu.Lock()
	dark := p.dark && !p.steady
	p.mu.Unlock()
	lamp := lampState{p.feed(), !dark || !p.feed().Blinks()}
	moved := lamp.feed != p.drawnLamp.feed
	if lamp != p.drawnLamp {
		p.drawnLamp = lamp
		if moved {
			p.placeLamp()
			p.move(p.lamp, p.lampAt)
		}
		img := appdraw.Lamp(lamp.feed, lamp.feed.String(), lamp.lit)
		p.put(xproto.Drawable(p.lamp), img, img.Bounds())
	}
	if s := p.ed.Status(); s != p.statusText || moved {
		p.statusText = s
		p.placeStatus()
		p.move(p.status, p.statusAt)
		img := appdraw.Tag(s)
		p.put(xproto.Drawable(p.status), img, img.Bounds())
	}
}

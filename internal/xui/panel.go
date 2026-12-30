package xui

import (
	"slices"
	"time"

	"github.com/jezek/xgb/xproto"

	"github.com/gostega/screen-cam/internal/draw"
	"github.com/gostega/screen-cam/internal/viewport"
)

const (
	// panelRest is how long the frame must be still before the panel shows.
	panelRest = 300 * time.Millisecond
	// panelSettle is how long after the panel goes a compositor may still
	// have it on screen: a frame or two at 60 Hz.
	panelSettle = 50 * time.Millisecond
	// panelStrip is how many lines of the panel go in one request. The
	// server takes 256 KB at most, and a full list can be larger.
	panelStrip = 64
)

// panel is the list of every shortcut, beside the frame when asked for.
//
// It is off screen while the frame moves. A compositor shows an overlay in
// its old place for a moment after it moves, and a frame moving towards the
// panel would by then cover that place, so the camera would see it.
type panel struct {
	win        xproto.Window
	list       []draw.Row // wanted; nil means off
	shown      bool
	left       bool // which side it was last on
	drawn      []draw.Row
	pix        []byte // drawn, as BGRA
	w, h       int
	rect       viewport.Rect // the frame when last laid out
	movedAt    time.Time     // when that last changed
	goneAt     time.Time     // when the panel last went off screen
	comingBack *time.Timer
}

func (u *UI) newPanel() {
	p := &u.panel
	p.win = u.window(0x222a2e, 0, 0)
	u.clickThrough(p.win)
	xproto.ChangeWindowAttributes(u.c, p.win, xproto.CwEventMask, []uint32{xproto.EventMaskExposure})
	p.comingBack = time.AfterFunc(time.Hour, func() {
		u.mu.Lock()
		defer u.mu.Unlock()
		u.layout()
	})
	p.comingBack.Stop()
}

// SetPanel sets the list beside the frame, or takes it away with nil. It
// shows whether or not the outline does.
func (u *UI) SetPanel(list []draw.Row) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.panel.list = list
	u.layout()
}

// PanelSettling reports whether the panel went so recently that it may still
// be on screen, so nothing should be captured yet.
func (u *UI) PanelSettling() bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return time.Since(u.panel.goneAt) < panelSettle
}

// Shown is the frame on screen, or an empty Rect.
func (u *UI) Shown() viewport.Rect {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.rect
}

// Pointer is where the mouse is.
func (u *UI) Pointer() (x, y int, err error) {
	p, err := xproto.QueryPointer(u.c, u.root).Reply()
	if err != nil {
		return 0, 0, err
	}
	return int(p.RootX), int(p.RootY), nil
}

// layoutPanel places the panel beside r, or takes it off screen while r is
// moving or there is no room. Called with u.mu held, after the bars
// above and below are placed: it goes round them.
func (u *UI) layoutPanel(r viewport.Rect, on, raise bool) {
	p := &u.panel
	if !on {
		r = viewport.Rect{}
	}
	if r != p.rect {
		p.rect, p.movedAt = r, time.Now()
	}
	rows := p.list
	visible := on && len(rows) > 0
	if wait := panelRest - time.Since(p.movedAt); visible && wait > 0 {
		p.comingBack.Reset(wait)
		visible = false
	}
	var x, y, w, h int
	if visible {
		w, h = draw.PanelSize(rows)
		gap := border
		if u.pinned {
			gap = handleS
		}
		var others [][4]int
		if u.tagShown {
			others = append(others, u.tagBox)
		}
		if u.hintShown {
			others = append(others, u.hintBox)
		}
		if u.presets.shown {
			others = append(others, u.presets.box)
		}
		if u.lamp.shown {
			others = append(others, u.lamp.box)
		}
		x, y, p.left, visible = panelSpot(r, gap, w, h, others, p.left, u.screenW, u.screenH)
	}
	if !visible {
		if p.shown {
			p.shown, p.goneAt = false, time.Now()
			u.place(p.win, 0, 0, 0, 0, false, false)
		}
		return
	}
	p.shown = true
	u.place(p.win, x, y, w, h, true, raise)
	if !slices.Equal(rows, p.drawn) {
		p.drawn = slices.Clone(rows)
		img := draw.Panel(rows)
		p.pix, p.w, p.h = draw.BGRA(img), w, h
		u.paintPanel()
	}
}

// panelSpot is where a w×h panel goes: beside r, gap away, level with its top
// and kept on screen. It stays on the side it was on (left) while that has
// room. It moves further out rather than cover others (x, y, w, h each). ok
// is false when neither side has room.
func panelSpot(r viewport.Rect, gap, w, h int, others [][4]int, left bool, screenW, screenH int) (x, y int, onLeft, ok bool) {
	if h > screenH {
		return 0, 0, left, false
	}
	y = max(min(r.Y-border, screenH-h), 0)
	for _, l := range []bool{left, !left} {
		x = r.X + r.W + gap
		if l {
			x = r.X - gap - w
		}
		for _, o := range others {
			if o[1] >= y+h || o[1]+o[3] <= y {
				continue
			}
			if l {
				x = min(x, o[0]-w)
			} else {
				x = max(x, o[0]+o[2])
			}
		}
		if x >= 0 && x+w <= screenW {
			return x, y, l, true
		}
	}
	return 0, 0, left, false
}

func (u *UI) paintPanel() {
	p := &u.panel
	if !p.shown {
		return
	}
	depth := xproto.Setup(u.c).DefaultScreen(u.c).RootDepth
	for y := 0; y < p.h; y += panelStrip {
		n := min(panelStrip, p.h-y)
		xproto.PutImage(u.c, xproto.ImageFormatZPixmap, xproto.Drawable(p.win), u.tagGC,
			uint16(p.w), uint16(n), 0, int16(y), 0, depth, p.pix[y*p.w*4:(y+n)*p.w*4])
	}
}

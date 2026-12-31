package xui

import (
	"time"

	"github.com/jezek/xgb/xproto"

	"github.com/gostega/screen-cam/internal/draw"
	"github.com/gostega/screen-cam/internal/viewport"
)

// LampBlink is how long a blinking lamp is lit, and then dark.
const LampBlink = 500 * time.Millisecond

// lampGap is between the lamp and the bar on its left.
const lampGap = 8

// lamp says what a call can see, above the frame at its right edge. It shows
// whether or not the outline does: with that off it is the only sign on the
// screen that the camera is live. While the frame is annotated the editor
// shows its own.
type lamp struct {
	win    xproto.Window
	feed   draw.Feed // NoFeed for no lamp
	text   string
	steady bool // lit all the time: the desktop asks for no animations
	shown  bool
	box    [4]int // x, y, w, h while shown
	lit    bool
	drawn  lampLook
	blink  *time.Timer
}

type lampLook struct {
	feed draw.Feed
	text string
	lit  bool
}

func (u *UI) newLamp() {
	u.lamp.win = u.window(0x222a2e, 0, 0)
	u.clickThrough(u.lamp.win)
	xproto.ChangeWindowAttributes(u.c, u.lamp.win, xproto.CwEventMask, []uint32{xproto.EventMaskExposure})
}

// SetLamp sets what the lamp shows, and says beside it. steady keeps it from
// blinking.
func (u *UI) SetLamp(f draw.Feed, text string, steady bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	l := &u.lamp
	if l.feed == f && l.text == text && l.steady == steady {
		return
	}
	l.feed, l.text, l.steady = f, text, steady
	u.layout()
}

// layoutLamp places the lamp. Called with u.mu held, before everything else
// round the frame, which keeps clear of it.
func (u *UI) layoutLamp(r viewport.Rect, on, raise bool) {
	l := &u.lamp
	visible := on && l.feed != draw.NoFeed
	var x, y, w, h int
	if visible {
		w, h = draw.LampSize(l.text)
		gap := border
		if u.pinned {
			gap = handleS
		}
		x, y, visible = presetSpot(r, gap, 0, w, h, nil, u.screenW, u.screenH)
	}
	if visible && !l.shown {
		l.lit = true
	}
	l.shown, l.box = visible, [4]int{x, y, w, h}
	if !visible {
		u.place(l.win, 0, 0, 0, 0, false, false)
		return
	}
	u.place(l.win, x, y, w, h, true, raise)
	if l.feed.Blinks() && !l.steady {
		if l.blink == nil {
			l.blink = time.AfterFunc(LampBlink, u.blinkLamp)
		}
	} else {
		l.lit = true
	}
	if now := (lampLook{l.feed, l.text, l.lit}); now != l.drawn {
		l.drawn = now
		u.paintLamp()
	}
}

// LampFits reports whether there is room for the lamp above or below r.
func (u *UI) LampFits(r viewport.Rect) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	gap := border
	if u.pinned {
		gap = handleS
	}
	w, h := draw.LampSize("")
	_, _, ok := presetSpot(r, gap, 0, w, h, nil, u.screenW, u.screenH)
	return ok
}

// blinkLamp is the timer: it runs for as long as there is a lamp to blink.
func (u *UI) blinkLamp() {
	u.mu.Lock()
	defer u.mu.Unlock()
	l := &u.lamp
	l.blink = nil
	if u.closed || !l.shown || !l.feed.Blinks() || l.steady {
		return
	}
	l.lit = !l.lit
	l.drawn.lit = l.lit
	u.paintLamp()
	l.blink = time.AfterFunc(LampBlink, u.blinkLamp)
}

func (u *UI) paintLamp() {
	l := &u.lamp
	if !l.shown {
		return
	}
	img := draw.Lamp(l.drawn.feed, l.drawn.text, l.drawn.lit)
	xproto.PutImage(u.c, xproto.ImageFormatZPixmap, xproto.Drawable(l.win), u.tagGC,
		uint16(img.Bounds().Dx()), uint16(img.Bounds().Dy()), 0, 0, 0, xproto.Setup(u.c).DefaultScreen(u.c).RootDepth, draw.BGRA(img))
}

// overLamp is whether a w×h window at x, y would cover the lamp.
func (u *UI) overLamp(x, y, w, h int) bool {
	b := u.lamp.box
	return u.lamp.shown && x < b[0]+b[2] && b[0] < x+w && y < b[1]+b[3] && b[1] < y+h
}

// lampRoom is the width the lamp takes at the right-hand end of a bar above
// the frame, or below it.
func (u *UI) lampRoom(r viewport.Rect, above bool) int {
	if !u.lamp.shown || (u.lamp.box[1] < r.Y) != above {
		return 0
	}
	return u.lamp.box[2] + lampGap
}

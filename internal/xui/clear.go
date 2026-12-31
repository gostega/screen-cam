package xui

import (
	"image"
	"slices"
	"time"

	"github.com/jezek/xgb/xproto"

	"github.com/gostega/screen-cam/internal/draw"
	"github.com/gostega/screen-cam/internal/viewport"
)

const (
	// clearLimit is the longest to wait for a compositor to redraw. Muffin
	// drawing in software has been seen to need 460 ms.
	clearLimit = 1500 * time.Millisecond
	// blindLimit is when to look at the old places instead, once looking at
	// the new ones has proved useless because something lies over every
	// overlay: a few frames at 60 Hz.
	blindLimit = 50 * time.Millisecond
	// partLimit is how long to wait for all of them to show. After that half
	// will do: a menu may be lying over the others. One isn't enough, because
	// one pixel can match by chance.
	partLimit = 200 * time.Millisecond
)

// clearing is what has to leave the screen before the frame can be captured.
//
// A compositor goes on showing an overlay where it was until it next draws,
// and a frame that has moved can cover that place by then. How long that takes
// is anyone's guess, so this looks at the screen: once an overlay shows in its
// new place, every place left before that has gone too.
type clearing struct {
	left  []leftPlace // places a compositor may still show an overlay in
	looks []look      // pixels that show the latest places are on screen
	moves int         // counts changes, to tell whether one came in between
	at    time.Time   // of the last
	seen  time.Time   // when the screen first showed it, or zero
	blind bool        // the last wait ran out without seeing anything
	part  bool        // some of them were covered last time
}

// leftPlace is where an overlay was.
type leftPlace struct {
	placement
	dark    bool // which of the two kinds it is: a dark bar, or red
	outline bool // which may have been white, from a flash
}

// look is a pixel that an overlay covers now and none did before.
type look struct {
	x, y    int
	outline bool // which is another colour while it flashes
}

func (p placement) overlaps(r viewport.Rect) bool {
	return p.on && p.x < r.X+r.W && r.X < p.x+p.w && p.y < r.Y+r.H && r.Y < p.y+p.h
}

func (p placement) has(x, y int) bool {
	return p.on && x >= p.x && x < p.x+p.w && y >= p.y && y < p.y+p.h
}

// isDark is whether w is one of the dark bars, not something red.
func (u *UI) isDark(w xproto.Window) bool {
	return w == u.hint || w == u.panel.win || w == u.lamp.win
}

// wentFrom notes that w is no longer at old. Called with u.mu held.
func (u *UI) wentFrom(w xproto.Window, old placement) {
	u.clearing.left = append(u.clearing.left, leftPlace{old, u.isDark(w), slices.Contains(u.edges[:], w)})
}

// forget drops what must have gone by now, before the next move adds to it.
// Called with u.mu held.
func (u *UI) forget() {
	if time.Since(u.clearing.at) >= clearLimit {
		u.clearing.left = nil
	}
}

// lookFor chooses the pixels to watch after the windows in moved were placed.
// Called with u.mu held.
func (u *UI) lookFor(moved []xproto.Window) {
	c := &u.clearing
	if len(moved) == 0 {
		return
	}
	c.moves++
	c.at, c.seen = time.Now(), time.Time{}
	c.looks = c.looks[:0]
	free := func(w xproto.Window, x, y int) bool {
		if x < 0 || y < 0 || x >= u.screenW || y >= u.screenH {
			return false
		}
		for _, l := range c.left {
			if l.has(x, y) {
				return false
			}
		}
		for other, p := range u.placed { // it may lie on top
			if other != w && p.has(x, y) {
				return false
			}
		}
		return true
	}
	for _, w := range moved {
		p := u.placed[w]
		if !p.on {
			continue
		}
		if u.isDark(w) {
			// One of its corners. Wherever it went, one is on new ground.
			for _, at := range [][2]int{{p.x, p.y}, {p.x + p.w - 1, p.y}, {p.x, p.y + p.h - 1}, {p.x + p.w - 1, p.y + p.h - 1}} {
				if free(w, at[0], at[1]) {
					c.looks = append(c.looks, look{x: at[0], y: at[1]})
					break
				}
			}
			continue
		}
		// Along the sides, clear of any lettering, and of the picture in the
		// middle of a handle. Moved a little, only the far edge is new.
		for _, f := range []int{1, 7, 3, 5} {
			xs, ys := []int{p.x + p.w*f/8}, []int{p.y, p.y + p.h - 1}
			if p.h > p.w {
				xs, ys = []int{p.x, p.x + p.w - 1}, []int{p.y + p.h*f/8}
			} else if p.w < 4*p.h { // about as wide as tall: any side
				xs = append(xs, p.x, p.x+p.w-1)
			}
			found := false
			for _, x := range xs {
				for _, y := range ys {
					if !found && free(w, x, y) {
						c.looks = append(c.looks, look{x: x, y: y, outline: slices.Contains(u.edges[:], w)})
						found = true
					}
				}
			}
			if found {
				break
			}
		}
	}
}

// Moves counts the times an overlay has moved. A picture taken after Clear is
// good if none did meanwhile.
func (u *UI) Moves() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.clearing.moves
}

// Clear reports whether none of the overlays can be in a picture of r taken
// now. It doesn't wait: ask again until it is true, which is within clearLimit
// of the last move.
func (u *UI) Clear(r viewport.Rect) bool {
	u.mu.Lock()
	c := &u.clearing
	looks, left, moves := slices.Clone(c.looks), slices.Clone(c.left), c.moves
	part := c.part || time.Since(c.at) > partLimit
	blind := c.blind && time.Since(c.at) >= blindLimit
	flashed := u.flashing || time.Since(u.flashedAt) < clearLimit
	if u.flashing {
		looks = slices.DeleteFunc(looks, func(l look) bool { return l.outline })
	}
	var in []leftPlace
	for _, l := range c.left {
		if l.overlaps(r) {
			in = append(in, l)
		}
	}
	ranOut := len(in) > 0 && time.Since(c.at) >= clearLimit
	if ranOut {
		c.left, c.blind = nil, len(looks) > 0
	}
	u.mu.Unlock()
	if len(in) == 0 || ranOut {
		return true
	}

	n := u.showing(looks)
	all := n == len(looks)
	came := n > 0 && (all || part && 2*n >= len(looks))
	if !came && len(looks) > 0 && !blind {
		return false
	}
	var rest []leftPlace // still to be looked at
	if !came {
		// Nothing has come on screen, or it can't be seen, so look for what has
		// gone instead. If the page has the same colour there, this waits for
		// the limit.
		for _, l := range in {
			if u.lingers(l, r, l.outline && flashed) {
				return false
			}
		}
		// That says nothing of the places r doesn't cover yet.
		rest = slices.DeleteFunc(slices.Clone(left), func(l leftPlace) bool { return l.overlaps(r) })
	}

	u.mu.Lock()
	defer u.mu.Unlock()
	if c.moves != moves {
		return false
	}
	// A compositor can copy its picture to the screen in pieces, and this may
	// have seen the first. The slower it is, the longer that takes.
	if c.seen.IsZero() {
		c.seen = time.Now()
	}
	if time.Since(c.seen) < max(5*time.Millisecond, c.seen.Sub(c.at)/4) {
		return false
	}
	c.left, c.blind, c.part = rest, !came && len(looks) > 0, came && !all
	return true
}

// barPixels is the picture of a dark bar as the server wants it, with a red
// pixel in each corner to look for. The bar's own colour won't do: a dark page
// has it already, before the bar is there.
func barPixels(img *image.RGBA) []byte {
	pix := draw.BGRA(img)
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	for _, at := range []int{0, w - 1, (h - 1) * w, h*w - 1} {
		pix[4*at], pix[4*at+1], pix[4*at+2] = 0x3a, 0x4a, 0xff
	}
	return pix
}

// showing is how many of looks are red on the screen.
func (u *UI) showing(looks []look) int {
	asked := make([]xproto.GetImageCookie, len(looks))
	for i, l := range looks {
		asked[i] = xproto.GetImage(u.c, xproto.ImageFormatZPixmap, xproto.Drawable(u.root), int16(l.x), int16(l.y), 1, 1, 0xffffffff)
	}
	n := 0
	for i := range looks {
		img, err := asked[i].Reply()
		if err != nil || len(img.Data) < 3 {
			continue
		}
		if ours(img.Data, false, false) {
			n++
		}
	}
	return n
}

// ours is whether a pixel, blue first, has an overlay's colour: red, as the
// corners of a dark bar are too, or that bar's own, or the white that the
// outline flashes.
func ours(px []byte, dark, flash bool) bool {
	b, g, r := int(px[0]), int(px[1]), int(px[2])
	// Roughly, because a compositor can tint them.
	return r > 0x90 && max(g, b) < r/2 || dark && max(r, g, b) < 0x40 || flash && r > 0xd0
}

// lingers is whether any of an overlay still shows where it was, inside r. It
// looks at every pixel, because a menu can cover all but a little of it, for a
// few in a row along its length: the page's own lettering is thinner than that.
func (u *UI) lingers(l leftPlace, r viewport.Rect, flash bool) bool {
	x, y := max(l.x, r.X, 0), max(l.y, r.Y, 0)
	w, h := min(l.x+l.w, r.X+r.W, u.screenW)-x, min(l.y+l.h, r.Y+r.H, u.screenH)-y
	if w <= 0 || h <= 0 {
		return false
	}
	img, err := xproto.GetImage(u.c, xproto.ImageFormatZPixmap, xproto.Drawable(u.root), int16(x), int16(y), uint16(w), uint16(h), 0xffffffff).Reply()
	if err != nil || len(img.Data) < 4*w*h {
		return false
	}
	long, across, step, line := w, h, 4, 4*w
	if h > w {
		long, across, step, line = h, w, 4*w, 4
	}
	need := min(8, long)
	for i := range across {
		run := 0
		for j := range long {
			if at := i*line + j*step; !ours(img.Data[at:at+3], l.dark, flash) {
				run = 0
			} else if run++; run == need {
				return true
			}
		}
	}
	return false
}

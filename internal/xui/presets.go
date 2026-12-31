package xui

import (
	"slices"
	"strings"

	"github.com/jezek/xgb/xproto"

	"github.com/gostega/screen-cam/internal/draw"
	"github.com/gostega/screen-cam/internal/viewport"
)

// presetBar is the presets and their numbers above the frame, in the size
// tag's red and level with the frame's right edge, or beside the lamp there. Like the hint bar it shows
// whenever the outline does, also while the frame moves.
type presetBar struct {
	win   xproto.Window
	held  string   // what to hold, "Ctrl+Alt+"
	items []string // "1: Phone screen"
	on    bool     // "Show presets above the frame"
	shown bool
	box   [4]int // x, y, w, h while shown
	drawn string
}

func (u *UI) newPresetBar() {
	u.presets.win = u.window(0xff4a3a, 0, 0)
	u.clickThrough(u.presets.win)
	xproto.ChangeWindowAttributes(u.c, u.presets.win, xproto.CwEventMask, []uint32{xproto.EventMaskExposure})
}

// SetPresets sets the presets above the frame: held is what to hold for them
// all, and each item is a number and a name.
func (u *UI) SetPresets(held string, items []string, on bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.presets.held, u.presets.items, u.presets.on = held, slices.Clone(items), on
	u.layout()
}

// presetText is as many items as fit in width, at least one.
func presetText(held string, items []string, width int) string {
	text := ""
	for n := len(items); n > 0; n-- {
		text = held + " " + strings.Join(items[:n], draw.HintSep)
		if w, _ := draw.TextSize(text, 1); w+8 <= width {
			break
		}
	}
	return text
}

// layoutPresets places the bar. Called with u.mu held, after the tag and the
// hint bar are placed: it stacks clear of them.
func (u *UI) layoutPresets(r viewport.Rect, on, raise bool) {
	p := &u.presets
	visible := on && u.shown && p.on && len(p.items) > 0
	var x, y, w, h int
	text := ""
	if visible {
		inset := u.lampRoom(r, true)
		text = presetText(p.held, p.items, r.W+2*border-inset)
		w, h = draw.TextSize(text, 1)
		w, h = w+8, h+8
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
		if u.lamp.shown {
			others = append(others, u.lamp.box)
		}
		x, y, visible = presetSpot(r, gap, inset, w, h, others, u.screenW, u.screenH)
	}
	p.shown, p.box = visible, [4]int{x, y, w, h}
	if !visible {
		u.place(p.win, 0, 0, 0, 0, false, false)
		return
	}
	u.place(p.win, x, y, w, h, true, raise)
	if text != p.drawn {
		p.drawn = text
		u.paintPresets()
	}
}

// presetSpot is where a w×h bar goes: above r with their right edges level, or
// the bar's inset to the left, moved up over any of others (x, y, w, h each) in the way. With no room
// above it goes below, moved down likewise. ok is false if neither fits.
func presetSpot(r viewport.Rect, gap, inset, w, h int, others [][4]int, screenW, screenH int) (x, y int, ok bool) {
	x = max(min(r.X+r.W+border, screenW)-inset-w, 0)
	for _, up := range []bool{true, false} {
		y = r.Y + r.H + gap
		if up {
			y = r.Y - gap - h
		}
		// Going round one can run into the next, so look at each again.
		for range others {
			for _, o := range others {
				if o[0] >= x+w || o[0]+o[2] <= x || o[1] >= y+h || o[1]+o[3] <= y {
					continue
				}
				y = o[1] + o[3]
				if up {
					y = o[1] - h
				}
			}
		}
		if y >= 0 && y+h <= screenH {
			return x, y, true
		}
	}
	return 0, 0, false
}

func (u *UI) paintPresets() {
	if !u.presets.shown {
		return
	}
	img := draw.Tag(u.presets.drawn)
	xproto.PutImage(u.c, xproto.ImageFormatZPixmap, xproto.Drawable(u.presets.win), u.tagGC,
		uint16(img.Bounds().Dx()), uint16(img.Bounds().Dy()), 0, 0, 0, xproto.Setup(u.c).DefaultScreen(u.c).RootDepth, draw.BGRA(img))
}

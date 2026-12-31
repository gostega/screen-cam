// Package wm tells the desktop's window manager about an ordinary window.
package wm

import (
	"bytes"
	"image/png"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"

	"github.com/gostega/screen-cam/internal/draw"
)

// Atom is X's number for name.
func Atom(c *xgb.Conn, name string) xproto.Atom {
	if r, err := xproto.InternAtom(c, false, uint16(len(name)), name).Reply(); err == nil {
		return r.Atom
	}
	return 0
}

func set(c *xgb.Conn, win xproto.Window, prop, kind xproto.Atom, format byte, data []byte) {
	xproto.ChangeProperty(c, xproto.PropModeReplace, win, prop, kind, format, uint32(len(data)*8/int(format)), data)
}

func bytes32(vs ...uint32) []byte {
	b := make([]byte, 4*len(vs))
	for i, v := range vs {
		xgb.Put32(b[4*i:], v)
	}
	return b
}

// Describe gives win the app's name and icon, and has its close button send a
// message with the atom it returns.
func Describe(c *xgb.Conn, win xproto.Window) (del xproto.Atom) {
	del = Atom(c, "WM_DELETE_WINDOW")
	set(c, win, Atom(c, "WM_PROTOCOLS"), xproto.AtomAtom, 32, bytes32(uint32(del)))
	set(c, win, xproto.AtomWmClass, xproto.AtomString, 8, []byte("screen-cam\x00Screen Cam\x00"))
	set(c, win, Atom(c, "_NET_WM_WINDOW_TYPE"), xproto.AtomAtom, 32, bytes32(uint32(Atom(c, "_NET_WM_WINDOW_TYPE_NORMAL"))))
	const inputHint = 1
	set(c, win, xproto.AtomWmHints, xproto.AtomWmHints, 32, bytes32(inputHint, 1, 1, 0, 0, 0, 0, 0, 0))
	if img, err := png.Decode(bytes.NewReader(draw.TrayIcon(false))); err == nil {
		b := img.Bounds()
		icon := []uint32{uint32(b.Dx()), uint32(b.Dy())}
		for y := range b.Dy() {
			for x := range b.Dx() {
				r, g, bl, a := img.At(x, y).RGBA()
				icon = append(icon, a>>8<<24|r>>8<<16|g>>8<<8|bl>>8)
			}
		}
		set(c, win, Atom(c, "_NET_WM_ICON"), xproto.AtomCardinal, 32, bytes32(icon...))
	}
	return del
}

// Title names win.
func Title(c *xgb.Conn, win xproto.Window, s string) {
	utf8 := Atom(c, "UTF8_STRING")
	set(c, win, Atom(c, "_NET_WM_NAME"), utf8, 8, []byte(s))
	set(c, win, xproto.AtomWmName, utf8, 8, []byte(s))
}

// Smallest keeps win at least w×h.
func Smallest(c *xgb.Conn, win xproto.Window, w, h int) { sizes(c, win, w, h, 0, 0) }

// Fixed has the user leave win at w×h.
func Fixed(c *xgb.Conn, win xproto.Window, w, h int) { sizes(c, win, w, h, w, h) }

func sizes(c *xgb.Conn, win xproto.Window, w, h, maxW, maxH int) {
	hints := make([]uint32, 18)
	hints[0], hints[5], hints[6] = 1<<4, uint32(w), uint32(h)
	if maxW > 0 {
		hints[0], hints[7], hints[8] = hints[0]|1<<5, uint32(maxW), uint32(maxH)
	}
	set(c, win, xproto.AtomWmNormalHints, xproto.AtomWmSizeHints, 32, bytes32(hints...))
}

// OnlyMoveAndClose takes away win's other buttons, and the menu items for them.
func OnlyMoveAndClose(c *xgb.Conn, win xproto.Window) {
	const functions, move, closing = 1, 4, 32
	a := Atom(c, "_MOTIF_WM_HINTS")
	set(c, win, a, a, 32, bytes32(functions, move|closing, 0, 0, 0))
}

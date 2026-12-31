// Package draw makes the small pictures screen-cam needs: the tray icons,
// the size tag's text, and the card the camera shows while it is off.
package draw

import (
	"bytes"
	"image"
	"image/color"
	xdraw "image/draw"
	"image/png"
	"strings"

	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

var (
	Red   = color.RGBA{0xff, 0x4a, 0x3a, 0xff}
	white = color.RGBA{0xff, 0xff, 0xff, 0xff}
	grey  = color.RGBA{0xc8, 0xcf, 0xcc, 0xff}
)

// TrayIcon is a 32×32 PNG camera glyph, light grey for a dark panel, with a
// red dot when live.
func TrayIcon(live bool) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 32, 32))
	// Body: a rounded-ish rectangle outline.
	strokeRect(img, 3, 9, 21, 23, 2, grey)
	// Lens housing: a trapezoid to the right.
	for x := 21; x <= 29; x++ {
		half := 2 + (x-21)*5/8 // widens towards the front
		for y := 16 - half; y <= 16+half; y++ {
			if x >= 27 || y <= 16-half+1 || y >= 16+half-1 {
				img.Set(x, y, grey)
			}
		}
	}
	if live {
		disc(img, 25, 6, 5, Red)
	}
	var b bytes.Buffer
	png.Encode(&b, img)
	return b.Bytes()
}

func strokeRect(img *image.RGBA, x0, y0, x1, y1, t int, c color.Color) {
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			if x < x0+t || x > x1-t || y < y0+t || y > y1-t {
				img.Set(x, y, c)
			}
		}
	}
}

func disc(img *image.RGBA, cx, cy, r int, c color.Color) {
	for y := cy - r; y <= cy+r; y++ {
		for x := cx - r; x <= cx+r; x++ {
			if (x-cx)*(x-cx)+(y-cy)*(y-cy) <= r*r {
				img.Set(x, y, c)
			}
		}
	}
}

// The 7×13 font is ASCII only; these stand in for the menu's typography.
var ascii = strings.NewReplacer("×", "x", "·", "|", "…", "...", "—", "-")

// TextSize is the pixel size of s in the 7×13 font at the given scale.
func TextSize(s string, scale int) (w, h int) {
	return font.MeasureString(basicfont.Face7x13, ascii.Replace(s)).Ceil() * scale, 13 * scale
}

// Text draws s onto an RGBA picture of colour bg with padding pad (already
// scaled), each font pixel scale×scale.
func Text(s string, scale, pad int, fg, bg color.Color) *image.RGBA {
	s = ascii.Replace(s)
	tw, th := TextSize(s, 1)
	small := image.NewRGBA(image.Rect(0, 0, tw, th))
	fill(small, bg)
	d := font.Drawer{Dst: small, Src: image.NewUniform(fg), Face: basicfont.Face7x13, Dot: fixed.P(0, 11)}
	d.DrawString(s)
	out := image.NewRGBA(image.Rect(0, 0, tw*scale+2*pad, th*scale+2*pad))
	fill(out, bg)
	for y := 0; y < th*scale; y++ {
		for x := 0; x < tw*scale; x++ {
			out.Set(pad+x, pad+y, small.At(x/scale, y/scale))
		}
	}
	return out
}

// Tag is the size tag: white text on the outline's red.
func Tag(s string) *image.RGBA { return Text(s, 1, 4, white, Red) }

// OffCard is the picture the camera carries while stopped (D5): it says the
// camera is off and how to start it, so a browser never shows a stale frame
// and never sees the screen. Returned as a w×h RGBA picture.
func OffCard(w, h int, startKey string) *image.RGBA {
	bg := color.RGBA{0x22, 0x2a, 0x2e, 0xff}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	fill(img, bg)
	place := func(s string, scale, y int, c color.Color) {
		t := Text(s, scale, 0, c, bg)
		x := (w - t.Bounds().Dx()) / 2
		for yy := 0; yy < t.Bounds().Dy(); yy++ {
			for xx := 0; xx < t.Bounds().Dx(); xx++ {
				img.Set(x+xx, y+yy, t.At(xx, yy))
			}
		}
	}
	// Smaller in a small window, with the same shape.
	fit := func(s string, most int) int { return max(1, min(most, w*9/10/(7*len(s)))) }
	title := "Screen Cam is off"
	big := fit(title, 5)
	place(title, big, h/2-16*big, white)
	if startKey != "" {
		s := "Press " + startKey + " to start"
		place(s, min(fit(s, 3), big), h/2+4*big, grey)
	}
	return img
}

func fill(img *image.RGBA, c color.Color) {
	r, g, b, a := c.RGBA()
	px := []byte{byte(r >> 8), byte(g >> 8), byte(b >> 8), byte(a >> 8)}
	for i := 0; i < len(img.Pix); i += 4 {
		copy(img.Pix[i:i+4], px)
	}
}

// BGRA converts an RGBA picture to the byte order the X server and the
// frame scaler use.
func BGRA(img *image.RGBA) []byte {
	out := make([]byte, len(img.Pix))
	for i := 0; i < len(img.Pix); i += 4 {
		out[i], out[i+1], out[i+2], out[i+3] = img.Pix[i+2], img.Pix[i+1], img.Pix[i], img.Pix[i+3]
	}
	return out
}

// HintBG is the hint bar's dark background (figure screen-hints 1).
var HintBG = color.RGBA{0x22, 0x2a, 0x2e, 0xff}

// HintSep goes between hints on the bar.
const HintSep = " | "

// Hint is one reminder on the hint bar: the key in white, then what it does.
type Hint struct{ Key, Label string }

// String is the hint as plain text, which is also how wide it draws.
func (h Hint) String() string { return h.Key + " " + h.Label }

// HintBar draws hints, separated by HintSep, on the dark bar: keys white,
// labels and separators grey. Same font and padding as the size tag.
func HintBar(hints []Hint) *image.RGBA {
	text := ""
	for i, h := range hints {
		if i > 0 {
			text += HintSep
		}
		text += h.String()
	}
	img := Text(text, 1, 4, grey, HintBG)
	// Overdraw each key in white, at the offset its prefix measures to.
	x := 4
	for i, h := range hints {
		if i > 0 {
			w, _ := TextSize(HintSep, 1)
			x += w
		}
		k := Text(h.Key, 1, 0, white, HintBG)
		for yy := 0; yy < k.Bounds().Dy(); yy++ {
			for xx := 0; xx < k.Bounds().Dx(); xx++ {
				img.Set(x+xx, 4+yy, k.At(xx, yy))
			}
		}
		w, _ := TextSize(h.String(), 1)
		x += w
	}
	return img
}

// HintBarWidth is HintBar(hints)'s width without drawing it.
func HintBarWidth(hints []Hint) int {
	text := ""
	for i, h := range hints {
		if i > 0 {
			text += HintSep
		}
		text += h.String()
	}
	w, _ := TextSize(text, 1)
	return w + 8
}

// Row is one line of the panel beside the frame: a key and what it does, or
// a heading over the rows below it. The zero Row is a gap between groups.
type Row struct {
	Key, Label string
	Head       bool // Key is a heading
	Active     bool // the preset in use, highlighted
}

const (
	rowH   = 16 // one line
	rowGap = 7  // a gap between groups
	rowPad = 6  // left and right of the text
	// rowMax is the most characters a line shows, so that one long preset
	// name can't make the panel too wide for the screen.
	rowMax = 40
)

var (
	headGrey = color.RGBA{0x9a, 0xa5, 0xa0, 0xff}
	activeBG = color.RGBA{0x3a, 0x4a, 0x52, 0xff}
)

// text is the row as drawn, and how much of it is the key.
func (r Row) text() (s string, key int) {
	k := []rune(ascii.Replace(r.Key))
	t := k
	if r.Label != "" {
		t = append(append(k[:len(k):len(k)], ' '), []rune(ascii.Replace(r.Label))...)
	}
	if len(t) > rowMax {
		t = append(t[:rowMax-3:rowMax-3], []rune("...")...)
	}
	return string(t), min(len(k), len(t))
}

// PanelSize is Panel(rows)'s size without drawing it.
func PanelSize(rows []Row) (w, h int) {
	h = 8
	for _, r := range rows {
		if r == (Row{}) {
			h += rowGap
			continue
		}
		s, _ := r.text()
		tw, _ := TextSize(s, 1)
		w, h = max(w, tw+2*rowPad), h+rowH
	}
	return w, h
}

// Panel draws rows on the hint bar's background: keys white, what they do
// grey, headings dimmer, and the preset in use on a lighter line.
func Panel(rows []Row) *image.RGBA {
	w, h := PanelSize(rows)
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	fill(img, HintBG)
	y := 4
	for _, r := range rows {
		if r == (Row{}) {
			y += rowGap
			continue
		}
		keyC, labelC := white, grey
		if r.Head {
			keyC = headGrey
		}
		if r.Active {
			labelC = white
			xdraw.Draw(img, image.Rect(0, y, w, y+rowH), image.NewUniform(activeBG), image.Point{}, xdraw.Src)
		}
		s, key := r.text()
		t := []rune(s)
		d := font.Drawer{Dst: img, Src: image.NewUniform(keyC), Face: basicfont.Face7x13, Dot: fixed.P(rowPad, y+12)}
		d.DrawString(string(t[:key]))
		d.Src = image.NewUniform(labelC)
		d.DrawString(string(t[key:]))
		y += rowH
	}
	return img
}

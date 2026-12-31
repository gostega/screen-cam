package demo

import (
	"image"
	"image/color"
	"image/draw"
	"sync"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

// The pretend screen's size.
const W, H = 640, 400

// Screen draws the page being annotated: a parcel with things on it worth
// pointing at, and things worth hiding. Everything on it is made up; the phone
// number is one kept for fiction.
func Screen() *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, W, H))
	ink, soft, rule := color.RGBA{0x1f, 0x29, 0x33, 0xff}, color.RGBA{0x66, 0x70, 0x7a, 0xff}, color.RGBA{0xd5, 0xda, 0xdf, 0xff}
	box := func(x0, y0, x1, y1 int, c color.Color) {
		draw.Draw(img, image.Rect(x0, y0, x1, y1), image.NewUniform(c), image.Point{}, draw.Src)
	}
	text := func(x, y int, size float64, bold bool, c color.Color, s string) {
		d := font.Drawer{Dst: img, Src: image.NewUniform(c), Face: face(size, bold), Dot: fixed.P(x, y)}
		d.DrawString(s)
	}
	white := color.White
	box(0, 0, W, H, color.RGBA{0xf4, 0xf6, 0xf8, 0xff})
	box(0, 0, W, 44, color.RGBA{0x17, 0x4a, 0x5b, 0xff})
	text(20, 28, 16, true, white, "Harbour Parcels")
	text(500, 28, 13, false, color.RGBA{0xc9, 0xdd, 0xe3, 0xff}, "Signed in as Sam")

	text(20, 78, 20, true, ink, "Parcel HP-40817")
	card := func(x0, y0, x1, y1 int, title string) {
		box(x0, y0, x1, y1, rule)
		box(x0+1, y0+1, x1-1, y1-1, white)
		text(x0+16, y0+25, 13, true, soft, title)
	}
	card(20, 94, 368, 216, "Deliver to")
	for i, r := range [][2]string{{"Name", "Robin Example"}, {"Phone", "020 7946 0123"}, {"Door code", "4482"}} {
		y := 141 + i*28
		text(36, y, 14, false, soft, r[0])
		text(156, y, 14, false, ink, r[1])
	}
	card(388, 94, 620, 216, "Status")
	box(404, 130, 512, 156, color.RGBA{0xfd, 0xe9, 0xc8, 0xff})
	text(414, 148, 14, true, color.RGBA{0x8a, 0x52, 0x00, 0xff}, "Held at depot")
	text(404, 182, 13, false, ink, "The label could not be read.")
	text(404, 200, 13, false, soft, "Since Tuesday 14:20")

	card(20, 234, 620, 380, "What happened")
	for i, r := range [][2]string{{"Tue 14:20", "Label damaged, sent to be relabelled"}, {"Tue 09:05", "Arrived at the depot"}, {"Mon 17:48", "Collected from the sender"}} {
		y := 285 + i*27
		text(36, y, 14, false, soft, r[0])
		text(130, y, 14, false, ink, r[1])
		box(36, y+9, 470, y+10, rule)
	}
	box(496, 330, 604, 364, color.RGBA{0x17, 0x4a, 0x5b, 0xff})
	text(515, 352, 14, true, white, "Print label")
	return img
}

var fonts = sync.OnceValue(func() (f [2]*opentype.Font) {
	for i, ttf := range [][]byte{goregular.TTF, gobold.TTF} {
		var err error
		if f[i], err = opentype.Parse(ttf); err != nil {
			panic(err) // they are compiled in
		}
	}
	return f
})

func face(size float64, bold bool) font.Face {
	i := 0
	if bold {
		i = 1
	}
	f, err := opentype.NewFace(fonts()[i], &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingFull})
	if err != nil {
		panic(err)
	}
	return f
}

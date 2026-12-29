package edit

import (
	"image"
	"image/color"
	"sync"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

const (
	menuH    = 26 // the menu line's height
	itemH    = 27
	lineH    = 9 // a line between items
	menuPad  = 14
	menuEdge = 4 // above the first item and below the last
	keyGap   = 34
)

// item is a line in a menu; None is a line between groups.
type item struct {
	cmd         Command
	label, keys string
}

type menu struct {
	name  string
	items []item
}

// menus is the menu line (docs/design.md §Annotating a screenshot, A7).
// Saving over the original has no key on purpose.
var menus = []menu{
	{"File", []item{
		{Open, "Open…", "Ctrl+O"}, {OpenClipboard, "Open from clipboard", "Ctrl+V"}, {},
		{Copy, "Copy", "Ctrl+C"}, {Save, "Save", "Ctrl+S"}, {SaveAs, "Save as…", "Ctrl+Shift+S"},
		{SaveOver, "Save over original…", ""}, {}, {Close, "Close", "Esc"},
	}},
	{"Edit", []item{{Undo, "Undo", "Ctrl+Z"}, {Redo, "Redo", "Ctrl+Shift+Z"}, {}, {Delete, "Delete mark", "Del"}}},
	{"View", []item{{ZoomIn, "Zoom in", "Ctrl+="}, {ZoomOut, "Zoom out", "Ctrl+-"}, {ZoomActual, "Actual size", "Ctrl+0"}, {ZoomFit, "Fit to window", "Ctrl+9"}}},
}

var (
	menuBG  = color.RGBA{0x2a, 0x32, 0x36, 0xff}
	menuRim = color.RGBA{0x4a, 0x56, 0x5c, 0xff}
	textDim = color.RGBA{0x93, 0x9d, 0xa0, 0xff}
)

// The window's lettering is Go Regular. A face isn't safe for two goroutines
// at once, and each window has its own.
var (
	uiMu   sync.Mutex
	uiFace = sync.OnceValue(func() font.Face {
		f, err := opentype.Parse(goregular.TTF)
		if err == nil {
			var face font.Face
			if face, err = opentype.NewFace(f, &opentype.FaceOptions{Size: 13, DPI: 72, Hinting: font.HintingFull}); err == nil {
				return face
			}
		}
		panic(err) // the font is compiled in
	})
)

func textWidth(s string) int {
	uiMu.Lock()
	defer uiMu.Unlock()
	return font.MeasureString(uiFace(), s).Ceil()
}

// write puts s at x, centred between y and y+h.
func write(dst *image.RGBA, s string, x, y, h int, c color.Color) {
	uiMu.Lock()
	defer uiMu.Unlock()
	d := font.Drawer{Dst: dst, Src: image.NewUniform(c), Face: uiFace(), Dot: fixed.P(x, y+h/2+5)}
	d.DrawString(s)
}

// menuTitle is where menu i's name is on the menu line.
func menuTitle(i int) image.Rectangle {
	x := 0
	for _, m := range menus[:i] {
		x += textWidth(m.name) + 2*10
	}
	return image.Rect(x, 0, x+textWidth(menus[i].name)+2*10, menuH)
}

// menuBox is where menu i opens, and each of its items in it.
func menuBox(i int) (box image.Rectangle, items []image.Rectangle) {
	w, h := 0, menuEdge
	for _, it := range menus[i].items {
		w = max(w, textWidth(it.label)+keyGap+textWidth(it.keys))
		if it.cmd == None {
			h += lineH
		} else {
			h += itemH
		}
	}
	at := image.Pt(menuTitle(i).Min.X, menuH)
	box = image.Rectangle{Min: at, Max: at.Add(image.Pt(w+2*menuPad, h+menuEdge))}
	y := at.Y + menuEdge
	for _, it := range menus[i].items {
		n := itemH
		if it.cmd == None {
			n = lineH
		}
		items = append(items, image.Rect(box.Min.X+1, y, box.Max.X-1, y+n))
		y += n
	}
	return box, items
}

// drawMenuLine draws the menu names, with menu open marked, or none if -1.
func drawMenuLine(dst *image.RGBA, open int) {
	fill(dst, image.Rect(0, 0, dst.Bounds().Dx(), menuH), barBG)
	for i, m := range menus {
		at := menuTitle(i)
		if i == open {
			fill(dst, at, barOn)
		}
		write(dst, m.name, at.Min.X+10, 0, menuH, white)
	}
}

// drawMenu draws menu i open, with item on marked if it isn't -1.
func drawMenu(dst *image.RGBA, i, on int, enabled func(Command) bool) {
	box, items := menuBox(i)
	fill(dst, box, menuRim)
	fill(dst, box.Inset(1), menuBG)
	for j, it := range menus[i].items {
		at := items[j]
		if it.cmd == None {
			y := at.Min.Y + lineH/2
			fill(dst, image.Rect(at.Min.X, y, at.Max.X, y+1), menuRim)
			continue
		}
		c, k := color.Color(white), color.Color(textDim)
		if !enabled(it.cmd) {
			c, k = iconDim, iconDim
		} else if j == on {
			fill(dst, at, barOn)
		}
		write(dst, it.label, at.Min.X+menuPad-1, at.Min.Y, itemH, c)
		write(dst, it.keys, at.Max.X-menuPad+1-textWidth(it.keys), at.Min.Y, itemH, k)
	}
}

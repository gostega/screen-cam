package edit

import (
	"bytes"
	"image"
	"image/color"
	"math/rand/v2"
	"testing"

	"github.com/gostega/screen-cam/internal/config"
)

func newView(pic, area image.Point) *view {
	v := &view{pic: pic, area: image.Rectangle{Max: area}.Add(image.Pt(0, 66)), fit: true, zoom: 1}
	v.settle()
	return v
}

func TestViewFits(t *testing.T) {
	v := newView(image.Pt(640, 400), image.Pt(800, 600))
	if v.zoom != 1 || v.origin() != image.Pt(80, 166) {
		t.Errorf("a small picture is at %v, %v", v.zoom, v.origin())
	}
	v = newView(image.Pt(4000, 1000), image.Pt(1032, 600))
	if v.zoom != 0.25 {
		t.Errorf("a wide picture is at %v", v.zoom)
	}
	if a, d := v.thumbs(); !a.Empty() || !d.Empty() {
		t.Error("a picture that fits has scrollbars")
	}
}

func TestViewFitsAVeryLongPicture(t *testing.T) {
	v := newView(image.Pt(20000, 100), image.Pt(640, 400))
	if v.size().X > 640-2*margin {
		t.Errorf("it is %v on screen", v.size())
	}
	if long := newView(image.Pt(1000000, 1), image.Pt(640, 400)); long.size().X > 640-2*margin {
		t.Errorf("a longer one is %v on screen", long.size())
	}
	for z, want := range map[float64]string{0.00304: "0.3%", 0.0317: "3%", 1: "100%", 8: "800%"} {
		if got := percent(z); got != want {
			t.Errorf("%v shows as %s, want %s", z, got, want)
		}
	}
	was := v.zoom
	v.setZoom(v.step(false), image.Pt(320, 200))
	if v.zoom != was {
		t.Errorf("zooming out went from %v to %v", was, v.zoom)
	}
	v.setZoom(v.step(true), image.Pt(320, 200))
	if v.zoom != minZoom {
		t.Errorf("zooming in went to %v", v.zoom)
	}
}

// What is under the pointer stays there, at any size and place.
func TestZoomKeepsThePlace(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	for range 3000 {
		v := newView(image.Pt(1600, 1200), image.Pt(800, 600))
		v.setZoom(zooms[4+rng.IntN(len(zooms)-4)], image.Pt(rng.IntN(800), 66+rng.IntN(600)))
		p := image.Pt(rng.IntN(800), 66+rng.IntN(600))
		before := v.toPicture(p)
		v.setZoom(v.step(rng.IntN(2) == 0), p)
		after := v.toPicture(p)
		s := v.size()
		if s.X+2*margin <= 800 || s.Y+2*margin <= 600 || v.off.X == 0 || v.off.Y == 0 || v.off.X == s.X+2*margin-800 || v.off.Y == s.Y+2*margin-600 {
			continue // held at an edge, or centred
		}
		slack := int(2/v.zoom) + 2
		if d := after.Sub(before); max(d.X, -d.X, d.Y, -d.Y) > slack {
			t.Fatalf("at %v: %v became %v at %v", p, before, after, v.zoom)
		}
	}
}

func TestEveryCornerCanBeReached(t *testing.T) {
	for _, z := range zooms {
		v := newView(image.Pt(1600, 1200), image.Pt(800, 600))
		v.setZoom(z, image.Pt(400, 300))
		for _, off := range []image.Point{{-9999, -9999}, {99999, 99999}} {
			v.off = off
			v.settle()
			o := v.origin()
			at := image.Rectangle{Max: v.size()}.Add(o)
			corner := at.Min
			if off.X > 0 {
				corner = at.Max.Sub(image.Pt(1, 1))
			}
			across, down := v.thumbs()
			if !corner.In(v.area) || corner.In(across) || corner.In(down) {
				t.Errorf("at %v the corner %v isn't in %v", z, corner, v.area)
			}
			p := v.toPicture(corner)
			if !p.In(image.Rectangle{Max: v.pic}) {
				t.Errorf("at %v the corner is pixel %v", z, p)
			}
		}
	}
}

func TestStepsAreTheListedSizes(t *testing.T) {
	v := newView(image.Pt(1600, 1200), image.Pt(800, 600)) // 0.47, which isn't one
	seen := []float64{}
	for range 20 {
		v.setZoom(v.step(true), image.Pt(400, 300))
		seen = append(seen, v.zoom)
	}
	if seen[0] != 0.5 || seen[19] != maxZoom {
		t.Errorf("up: %v", seen)
	}
	for range 20 {
		v.setZoom(v.step(false), image.Pt(400, 300))
	}
	if v.zoom != minZoom {
		t.Errorf("down ends at %v", v.zoom)
	}
}

// Repainting a part must give what repainting everything does.
func TestDrawInParts(t *testing.T) {
	pic := image.NewRGBA(image.Rect(0, 0, 500, 400))
	rng := rand.New(rand.NewPCG(3, 4))
	for i := range pic.Pix {
		pic.Pix[i] = uint8(rng.IntN(256)) | uint8(0xff*(i%4/3))
	}
	for _, z := range append([]float64{0.4567}, zooms...) {
		v := newView(pic.Bounds().Size(), image.Pt(300, 200))
		v.setZoom(z, image.Pt(100, 150))
		whole := image.NewRGBA(image.Rect(0, 0, 300, 266))
		v.draw(whole, pic, v.area)
		parts := image.NewRGBA(whole.Bounds())
		copy(parts.Pix, whole.Pix)
		for range 40 {
			x, y := rng.IntN(480), rng.IntN(380)
			r := image.Rect(x, y, x+1+rng.IntN(40), y+1+rng.IntN(40))
			at := v.toWindow(r)
			fill(parts, at, color.RGBA{0xff, 0, 0xff, 0xff})
			v.draw(parts, pic, at)
		}
		if !bytes.Equal(whole.Pix, parts.Pix) {
			t.Errorf("at %v, drawing in parts differs", z)
		}
	}
}

func TestMenusFitTheSmallestWindow(t *testing.T) {
	for i, m := range menus {
		box, items := menuBox(i)
		if !box.In(image.Rect(0, 0, windowW, windowH)) {
			t.Errorf("%s is %v", m.name, box)
		}
		for j, it := range m.items {
			if !items[j].In(box) {
				t.Errorf("%s: %s is outside the menu", m.name, it.label)
			}
			if it.cmd != None && textWidth(it.label)+textWidth(it.keys)+2*menuPad > items[j].Dx() {
				t.Errorf("%s: %s runs into its keys", m.name, it.label)
			}
		}
	}
	if w := barSize(barKind{}).X; w > windowW {
		t.Errorf("the toolbar is %d wide", w)
	}
}

func TestSaveOverHasNoKey(t *testing.T) {
	e := newTest()
	e.Extra = func(c Command) bool {
		if c == SaveOver {
			t.Error("a key saves over the original")
		}
		return true
	}
	for sym := rune(' '); sym <= '~'; sym++ {
		for mods := range uint16(1 << 7) {
			e.Key(Key{Sym: uint32(sym), Rune: sym, Mods: mods})
		}
	}
	for _, it := range menus[0].items {
		if it.cmd == SaveOver && it.keys != "" {
			t.Error("the menu shows a key for saving over the original")
		}
	}
}

func TestF10ClosesAnOpenMenu(t *testing.T) {
	w := &Window{ed: newTest(), menu: -1, on: -1}
	w.key(Key{Sym: symF10})
	if w.menu != 0 {
		t.Fatalf("F10 opened menu %d", w.menu)
	}
	w.key(Key{Sym: symRight})
	w.key(Key{Sym: symF10})
	if w.menu != -1 {
		t.Errorf("F10 left menu %d open", w.menu)
	}
}

// Ctrl+V and the like do nothing in place, so they mustn't end the typing.
func TestWindowKeysLeaveTypingAlone(t *testing.T) {
	e := newTest()
	e.Do(ToolText)
	e.Press(image.Pt(50, 50))
	e.Release(image.Pt(50, 50), false)
	e.Key(Key{Sym: 'a', Rune: 'a'})
	e.Key(Key{Sym: 'v', Mods: config.Ctrl})
	e.Key(Key{Sym: 'b', Rune: 'b'})
	if e.typing == nil || string(e.typing.text) != "ab" {
		t.Errorf("typing is %+v, with the tool %v", e.typing, e.Tool)
	}
}

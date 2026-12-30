package edit

import (
	"image"
	"image/draw"
	"testing"

	"github.com/gostega/screen-cam/internal/config"
)

func TestPlaceBar(t *testing.T) {
	screen := image.Rect(0, 0, 1920, 1080)
	for _, tt := range []struct {
		name  string
		frame image.Rectangle
		over  bool
		below bool
	}{
		{"room below", image.Rect(400, 300, 1040, 700), false, true},
		{"tiny, at the right edge", image.Rect(1900, 300, 1910, 310), false, true},
		{"at the bottom", image.Rect(400, 600, 1040, 1077), false, false},
		{"whole screen", screen, true, false},
		{"tall and narrow", image.Rect(5, 0, 60, 1080), true, false},
		{"at the top", image.Rect(400, 5, 1040, 700), false, true},
		{"narrow, at the top", image.Rect(400, 5, 460, 700), false, true},
		{"narrow", image.Rect(400, 100, 460, 700), false, true},
		{"nearly the whole screen", image.Rect(0, 0, 1920, 1030), false, true},
		{"narrow, at the bottom", image.Rect(1000, 600, 1060, 1077), false, false},
	} {
		at, over := placeBar(tt.frame, screen, barKind{feed: true, window: true})
		if over != tt.over || !at.In(screen) {
			t.Errorf("%s: the bar is at %v, over the picture: %v", tt.name, at, over)
		}
		if !over && at.Overlaps(tt.frame) {
			t.Errorf("%s: the bar at %v covers the picture", tt.name, at)
		}
		if !over && (at.Min.Y >= tt.frame.Max.Y) != tt.below {
			t.Errorf("%s: the bar is at %v", tt.name, at)
		}
		p := &InPlace{display: &display{screen: screen}, ed: newTest(), frame: tt.frame, barAt: at}
		p.ed.bar.grip = over
		tight := tt.name == "nearly the whole screen" // room for the bar and no more
		for _, s := range []struct{ live, markup bool }{{false, false}, {true, false}, {true, true}} {
			p.ed.live, p.ed.markup = s.live, s.markup
			for _, msg := range []string{"", "Stop the feed (Ctrl+Alt+C)", "Marks not copied. Esc again discards them, Ctrl+C copies"} {
				p.ed.Say(msg)
				p.placeLamp()
				p.placeStatus()
				if !p.statusAt.In(screen) || p.statusAt.Overlaps(at) || !over && !tight && p.statusAt.Overlaps(tt.frame) {
					t.Errorf("%s, %q: the status line is at %v, the bar at %v", tt.name, msg, p.statusAt, at)
				}
				if !p.lampAt.In(screen) || p.lampAt.Overlaps(at) || p.lampAt.Overlaps(p.statusAt) || !over && !tight && p.lampAt.Overlaps(tt.frame) {
					t.Errorf("%s, %q: the lamp %v is at %v, the status line at %v, the bar at %v", tt.name, msg, p.feed(), p.lampAt, p.statusAt, at)
				}
			}
		}
	}
}

// A bar with a grip can be dragged anywhere, and the status line and the lamp
// must not cover it there.
func TestLampAndStatusKeepOffADraggedBar(t *testing.T) {
	screen := image.Rect(0, 0, 1920, 1080)
	p := &InPlace{display: &display{screen: screen}, ed: newTest(), frame: image.Rect(0, 30, 1920, 1080)}
	p.ed.bar.grip = true
	p.ed.live, p.ed.markup = true, true // the longest lamp
	size := barSize(barKind{grip: true, feed: true, window: true})
	for y := 0; y <= 1080-size.Y; y += 5 {
		for _, x := range []int{0, 700, 1920 - size.X} {
			p.barAt = image.Rectangle{Max: size}.Add(image.Pt(x, y))
			p.placeLamp()
			p.placeStatus()
			if p.statusAt.Overlaps(p.barAt) || !p.statusAt.In(screen) {
				t.Fatalf("the bar is at %v and the status line at %v", p.barAt, p.statusAt)
			}
			if p.lampAt.Overlaps(p.barAt) || p.lampAt.Overlaps(p.statusAt) || !p.lampAt.In(screen) {
				t.Fatalf("the bar is at %v, the status line at %v and the lamp at %v", p.barAt, p.statusAt, p.lampAt)
			}
		}
	}
}

func TestOldKeysyms(t *testing.T) {
	for sym, want := range map[uint32]rune{
		0x1b1: 'ą', 0x1a1: 'Ą', 0x1ea: 'ę', 0x1f0: 'đ', 0x1b9: 'š', // Polish, Croatian, Czech
		0x6c1: 'а', 0x6e1: 'А', 0x6da: 'з', 0x6df: 'ъ', 0x6a3: 'ё', 0x6b3: 'Ё', 0x6a6: 'і', 0x6bd: 'Ґ',
		0x7e1: 'α', 0x7c1: 'Α', 0x7f2: 'σ', 0x7f3: 'ς', 0x7f9: 'ω', 0x7b1: 'ά',
		0x13bd: 'œ', 0x2a1: 'Ħ', 0x3b3: 'ŗ',
		0x1a0: 0, 0x5c7: 0, 0xff0d: 0, 0xffe1: 0, 0x7a6: 0,
	} {
		if r := keysymRune(sym); r != want {
			t.Errorf("keysym %#x is %q, want %q", sym, r, want)
		}
	}
}

func TestKeyboard(t *testing.T) {
	// Codes 8-13: a, 1, German ß (AltGr \), keypad 5, a Cyrillic key as the
	// second layout, and as the first.
	kb := keyboard{min: 8, per: 6, syms: []uint32{
		'a', 'A', 'a', 'A', 0xe6, 0xc6,
		'1', '!', '1', '!', 0, 0,
		0xdf, '?', 0xdf, '?', '\\', 0,
		0xff9d, 0xffb5, 0xff9d, 0xffb5, 0, 0,
		'c', 'C', 0x1000441, 0x1000421, 0, 0, // с
		0x6d3, 0x6f3, 'c', 'C', 0, 0,
	}}
	for _, tt := range []struct {
		code  byte
		state uint16
		r     rune
		sym   uint32
	}{
		{8, 0, 'a', 'a'}, {8, config.Shift, 'A', 'A'}, {8, stateCaps, 'A', 'a'}, {8, stateAlt3, 'æ', 'a'},
		{8, config.Ctrl, 'a', 'a'}, {9, config.Shift, '!', '!'}, {9, stateCaps, '1', '1'}, {9, stateAlt3, '1', '1'},
		{10, 0, 'ß', 0xdf}, {10, stateAlt3, '\\', '\\'},
		{11, stateNum, '5', 0xffb5}, {11, 0, 0, 0xff9d},
		{12, 1 << 13, 'с', 'c'}, // typed as с, and still the circle tool
		{8, config.Shift | stateCaps, 'a', 'A'}, {9, config.Shift | stateCaps, '!', '!'}, {12, 1<<13 | stateCaps, 'С', 'c'},
		{13, 0, 'с', 'c'}, {13, config.Ctrl, 'с', 'c'}, {13, 1 << 13, 'c', 'c'},
		{200, 0, 0, 0},
	} {
		if k := kb.key(tt.code, tt.state); k.Rune != tt.r || k.Sym != tt.sym {
			t.Errorf("code %d with state %#x is %q %#x, want %q %#x", tt.code, tt.state, k.Rune, k.Sym, tt.r, tt.sym)
		}
	}
	e := newTest()
	e.Key(kb.key(12, 1<<13))
	if e.Tool != ToolCircle {
		t.Error("the C key on a Cyrillic layout didn't choose the circle")
	}
	// Two Cyrillic layouts, then a Latin one, which comes after AltGr's columns.
	kb = keyboard{min: 8, per: 8, syms: []uint32{0x6d3, 0x6f3, 0x6d3, 0x6f3, 0, 0, 'c', 'C'}}
	if k := kb.key(8, 2<<13); k.Sym != 'c' {
		t.Errorf("a Latin letter in the third layout wasn't found: %#x", k.Sym)
	}
}

// After closing, the editor is on the screen until a compositor draws again.
func TestLeftovers(t *testing.T) {
	e := newTest()
	b := e.Doc.Bounds()
	at := image.Pt(300, 200)
	p := &InPlace{display: &display{screen: image.Rect(0, 0, 1920, 1080)}, ed: e, frame: b.Add(at), barAt: image.Rect(0, 900, 500, 940), statusAt: image.Rect(0, 0, 50, 21)}
	grab := func(img *image.RGBA, r image.Rectangle) []byte {
		var out []byte
		for y := r.Min.Y; y < r.Max.Y; y++ {
			for x := r.Min.X; x < r.Max.X; x++ {
				c := img.RGBAAt(x, y)
				out = append(out, c.B, c.G, c.R, 0)
			}
		}
		return out
	}
	e.Refresh()
	if l := p.leftovers(); l.n != 0 || !l.in.Empty() {
		t.Errorf("with nothing drawn there are %d leftovers in %v", l.n, l.in)
	}

	before := image.NewRGBA(b)
	e.Doc.Render(before, nil)
	e.Do(ToolBox)
	e.Press(image.Pt(20, 20))
	e.Move(image.Pt(60, 50), false)
	e.Release(image.Pt(60, 50), false)
	e.Refresh()
	l := p.leftovers()
	if l.n == 0 || !image.Rect(20, 20, 60, 50).In(l.in) || l.in == b {
		t.Fatalf("a box left %d pixels in %v", l.n, l.in)
	}
	if !l.shownIn(grab(e.View(), l.in)) {
		t.Error("the box is on the screen and wasn't noticed")
	}
	if l.shownIn(grab(before, l.in)) {
		t.Error("the box has gone and is still waited for")
	}

	// A bar lying over the picture counts too, with nothing drawn.
	e.Do(Undo)
	e.Refresh()
	p.barAt = image.Rectangle{Max: e.Bar().Bounds().Size()}.Add(at.Add(image.Pt(5, 5)))
	l = p.leftovers()
	if l.n == 0 || l.shownIn(grab(before, l.in)) {
		t.Errorf("the bar over the picture left %d pixels", l.n)
	}
	screen := image.NewRGBA(b)
	draw.Draw(screen, b, before, image.Point{}, draw.Src)
	draw.Draw(screen, e.Bar().Bounds().Add(image.Pt(5, 5)), e.Bar(), image.Point{}, draw.Src)
	if !l.shownIn(grab(screen, l.in)) {
		t.Error("the bar is on the screen and wasn't noticed")
	}
}

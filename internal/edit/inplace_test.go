package edit

import (
	"image"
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
	} {
		at, over := placeBar(tt.frame, screen, true)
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
		p.placeStatus()
		if !p.statusAt.In(screen) || p.statusAt.Overlaps(at) || !over && p.statusAt.Overlaps(tt.frame) {
			t.Errorf("%s: the status line is at %v, the bar at %v", tt.name, p.statusAt, at)
		}
	}
}

func TestKeyboard(t *testing.T) {
	// Codes 8-12: a, 1, German ß (AltGr \), keypad 5, a Cyrillic key.
	kb := keyboard{min: 8, per: 6, syms: []uint32{
		'a', 'A', 'a', 'A', 0xe6, 0xc6,
		'1', '!', '1', '!', 0, 0,
		0xdf, '?', 0xdf, '?', '\\', 0,
		0xff9d, 0xffb5, 0xff9d, 0xffb5, 0, 0,
		'c', 'C', 0x1000441, 0x1000421, 0, 0, // с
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
}

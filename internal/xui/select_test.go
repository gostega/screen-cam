package xui

import (
	"os"
	"testing"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
	"github.com/jezek/xgb/xtest"

	"github.com/gostega/screen-cam/internal/viewport"
)

// TestSelect draws areas with a fake mouse and keyboard. Like the drag test
// it needs a display set aside for tests.
func TestSelect(t *testing.T) {
	d := os.Getenv("SCREEN_CAM_TEST_DISPLAY")
	if d == "" || d != os.Getenv("DISPLAY") {
		t.Skip("needs SCREEN_CAM_TEST_DISPLAY=$DISPLAY on a throwaway display")
	}
	type result struct {
		r  viewport.Rect
		ok bool
	}
	results := make(chan result, 10)
	u, err := New(Events{Selected: func(r viewport.Rect, ok bool) { results <- result{r, ok} }})
	if err != nil {
		t.Fatal(err)
	}
	defer u.Close()
	go u.Run()

	c, err := xgb.NewConn()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := xtest.Init(c); err != nil {
		t.Fatal(err)
	}
	codes := u.keycodes()
	shift, esc := byte(codes[0xffe1]), byte(codes[keyEscape])
	fake := func(ev, detail byte, x, y int) {
		xtest.FakeInput(c, ev, detail, 0, u.root, int16(x), int16(y), 0)
		c.Sync()
		time.Sleep(25 * time.Millisecond)
	}
	move := func(x, y int) { fake(xproto.MotionNotify, 0, x, y) }
	down := func(b byte) { fake(xproto.ButtonPress, b, 0, 0) }
	up := func(b byte) { fake(xproto.ButtonRelease, b, 0, 0) }
	key := func(k byte) { fake(xproto.KeyPress, k, 0, 0); fake(xproto.KeyRelease, k, 0, 0) }

	frame := viewport.Rect{X: 900, Y: 500, W: 640, H: 480}
	cases := []struct {
		name string
		do   func()
		want result
	}{
		{"drag", func() { move(100, 100); down(1); move(300, 200); move(399, 299); up(1) },
			result{viewport.Rect{X: 100, Y: 100, W: 300, H: 200}, true}},
		{"Shift keeps the shape", func() {
			move(100, 100)
			down(1)
			fake(xproto.KeyPress, shift, 0, 0)
			move(499, 120)
			up(1)
			fake(xproto.KeyRelease, shift, 0, 0)
		}, result{viewport.Rect{X: 100, Y: 100, W: 400, H: 300}, true}},
		{"the smallest area", func() { move(100, 100); down(1); move(103, 103); up(1) },
			result{viewport.Rect{X: 100, Y: 100, W: 4, H: 4}, true}},
		{"too small", func() { move(100, 100); down(1); move(102, 102); up(1) }, result{}},
		{"too thin", func() { move(100, 100); down(1); move(300, 102); up(1) }, result{}},
		{"drawn, then back to nothing", func() { move(100, 100); down(1); move(300, 300); move(101, 101); up(1) }, result{}},
		{"Esc before drawing", func() { key(esc) }, result{}},
		{"Esc while drawing", func() {
			move(100, 100)
			down(1)
			move(300, 300)
			key(esc)
			move(400, 400)
			up(1)
		}, result{}},
		{"right-click before drawing", func() { down(3); up(3) }, result{}},
		{"right-click while drawing", func() {
			move(100, 100)
			down(1)
			move(300, 300)
			down(3)
			up(3)
			up(1)
		}, result{}},
		{"a click without a drag", func() { move(100, 100); down(1); up(1) }, result{}},
	}
	u.SetOutline(true) // the presets go with it
	for _, tc := range cases {
		u.SetPinned(false)
		u.SetPresets("Ctrl+Alt+", []string{"1: Phone screen"}, true)
		u.Move(frame)
		move(50, 50)
		if err := u.Select(frame); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if err := u.Select(frame); err == nil {
			t.Fatalf("%s: a second selection started on top of the first", tc.name)
		}
		tc.do()
		select {
		case got := <-results:
			if got != tc.want {
				t.Errorf("%s: got %+v, want %+v", tc.name, got, tc.want)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("%s: never finished", tc.name)
		}
		u.mu.Lock()
		rect, pinned, presets := u.rect, u.pinned, u.presets.shown
		u.mu.Unlock()
		if presets == tc.want.ok {
			t.Errorf("%s: presets shown=%v once the selection ended", tc.name, presets)
		}
		if want := tc.want.ok; pinned != want || (rect == frame) == want {
			t.Errorf("%s: frame left at %+v pinned=%v", tc.name, rect, pinned)
		}
		// Both grabs are gone: another program can take them.
		p, err := xproto.GrabPointer(c, false, u.root, 0, xproto.GrabModeAsync, xproto.GrabModeAsync, 0, 0, 0).Reply()
		if err != nil || p.Status != xproto.GrabStatusSuccess {
			t.Errorf("%s: the mouse is still held", tc.name)
		}
		k, err := xproto.GrabKeyboard(c, false, u.root, 0, xproto.GrabModeAsync, xproto.GrabModeAsync).Reply()
		if err != nil || k.Status != xproto.GrabStatusSuccess {
			t.Errorf("%s: the keyboard is still held", tc.name)
		}
		xproto.UngrabPointer(c, 0)
		xproto.UngrabKeyboard(c, 0)
		c.Sync()
	}

	// Drawn over the whole screen, the outline and size are still on screen,
	// even with "Show outline" off.
	u.SetOutline(false)
	if err := u.Select(frame); err != nil {
		t.Fatal(err)
	}
	move(0, 0)
	down(1)
	move(u.screenW-1, u.screenH-1)
	u.mu.Lock()
	for _, w := range append(u.edges[:], u.tag) {
		p := u.placed[w]
		if !p.on || p.x < 0 || p.y < 0 || p.x+p.w > u.screenW || p.y+p.h > u.screenH {
			t.Errorf("whole screen: part of the outline or tag is off screen: %+v", p)
		}
	}
	u.mu.Unlock()
	up(1)
	whole := viewport.Rect{W: u.screenW, H: u.screenH}
	if got, want := <-results, (result{whole, true}); got != want {
		t.Errorf("whole screen: got %+v, want %+v", got, want)
	}
	if u.TagFits(whole) || !u.TagFits(frame) {
		t.Error("TagFits: want false for the whole screen and true for a small frame")
	}

	// Shift still down from Ctrl+Shift+Space doesn't count as "keep the shape".
	fake(xproto.KeyPress, shift, 0, 0)
	if err := u.Select(frame); err != nil {
		t.Fatal(err)
	}
	move(100, 100)
	down(1)
	move(499, 199)
	up(1)
	fake(xproto.KeyRelease, shift, 0, 0)
	if got, want := <-results, (result{viewport.Rect{X: 100, Y: 100, W: 400, H: 100}, true}); got != want {
		t.Errorf("Shift left over from the shortcut: got %+v, want %+v", got, want)
	}

	// A mouse held by another program is reported, not waited for forever.
	xproto.GrabPointer(c, false, u.root, 0, xproto.GrabModeAsync, xproto.GrabModeAsync, 0, 0, 0).Reply()
	if err := u.Select(frame); err == nil {
		t.Error("selection started while another program held the mouse")
	}
	// And a menu that closes in time is waited for.
	time.AfterFunc(300*time.Millisecond, func() { xproto.UngrabPointer(c, 0); c.Sync() })
	if err := u.Select(frame); err != nil {
		t.Errorf("did not wait for the mouse: %v", err)
	}
}

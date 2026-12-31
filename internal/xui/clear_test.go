package xui

import (
	"os"
	"testing"
	"time"

	"github.com/jezek/xgb/xproto"

	"github.com/gostega/screen-cam/internal/draw"
	"github.com/gostega/screen-cam/internal/viewport"
)

// TestClear moves the frame about on a plain page and asks when a picture can
// be taken, with the overlays in view and with something lying over them. The
// times are for a display with no compositor, which shows everything at once.
func TestClear(t *testing.T) {
	if d := os.Getenv("SCREEN_CAM_TEST_DISPLAY"); d == "" || d != os.Getenv("DISPLAY") {
		t.Skip("needs SCREEN_CAM_TEST_DISPLAY=$DISPLAY on a throwaway display")
	}
	u, err := New(Events{})
	if err != nil {
		t.Fatal(err)
	}
	defer u.Close()
	go u.Run() // which paints the bars again once they are uncovered
	colour := uint32(0xe0e0e0)
	window := func(x, y, w, h int) xproto.Window {
		id := u.window(colour, 0, 0)
		xproto.ConfigureWindow(u.c, id, xproto.ConfigWindowX|xproto.ConfigWindowY|xproto.ConfigWindowWidth|xproto.ConfigWindowHeight,
			[]uint32{uint32(x), uint32(y), uint32(w), uint32(h)})
		return id
	}
	page := window(0, 0, u.screenW, u.screenH)
	xproto.MapWindow(u.c, page)
	u.SetOutline(true)
	u.SetLamp(draw.FeedLive, "Live", true)
	u.SetHints([]draw.Hint{{Key: "Ctrl+Alt+F", Label: "pin"}}, true)
	r := viewport.Rect{X: 600, Y: 400, W: 640, H: 480}
	cover := xproto.Window(0)
	// move shifts the frame and says how long until a picture can be taken.
	move := func(dx int) time.Duration {
		r.X += dx
		u.Move(r)
		if cover != 0 {
			xproto.ConfigureWindow(u.c, cover, xproto.ConfigWindowStackMode, []uint32{xproto.StackModeAbove})
			xproto.MapWindow(u.c, cover)
			u.c.Sync()
		}
		start := time.Now()
		for !u.Clear(r) {
			if time.Since(start) > 3*time.Second {
				t.Fatal("it is never clear")
			}
			time.Sleep(time.Millisecond)
		}
		return time.Since(start)
	}
	u.Move(r)
	time.Sleep(200 * time.Millisecond)
	for _, dx := range []int{1, 2, 3, 40, -1, -30, 700, -700} {
		if d := move(dx); d > 100*time.Millisecond {
			t.Errorf("moved %d, it took %v", dx, d)
		}
	}

	// A menu over the lower half of the frame, with the hint bar and more.
	cover = window(0, 700, u.screenW, u.screenH-700)
	first, next := move(20), move(20)
	if first > partLimit+100*time.Millisecond || next > 50*time.Millisecond {
		t.Errorf("with a menu over some of it, it took %v and then %v", first, next)
	}
	xproto.UnmapWindow(u.c, cover)

	// Something over all of it: a wait once, and short ones after that.
	cover = window(0, 0, u.screenW, u.screenH)
	first, next = move(20), move(20)
	if first < clearLimit-100*time.Millisecond || next > blindLimit+50*time.Millisecond {
		t.Errorf("with everything covered, it took %v and then %v", first, next)
	}

	// A picture mustn't be taken while the outline still shows where it was,
	// as with a slow compositor. stale puts one there, and says whether Clear
	// waits for it to go.
	stale := func(col uint32, from, to int) bool { // from and to in pixels down it
		t.Helper()
		old := r
		r.X += 20
		u.Move(r)
		colour = col
		w := window(old.X+old.W, old.Y+from, 3, to-from)
		xproto.ConfigureWindow(u.c, cover, xproto.ConfigWindowStackMode, []uint32{xproto.StackModeAbove})
		xproto.ConfigureWindow(u.c, w, xproto.ConfigWindowStackMode, []uint32{xproto.StackModeAbove})
		xproto.MapWindow(u.c, w)
		u.c.Sync()
		waited := true
		for start := time.Now(); time.Since(start) < 300*time.Millisecond; time.Sleep(5 * time.Millisecond) {
			waited = waited && !u.Clear(r)
		}
		xproto.DestroyWindow(u.c, w)
		u.c.Sync()
		time.Sleep(20 * time.Millisecond)
		if u.Clear(r); waited { // the first look, and then the settling
			time.Sleep(100 * time.Millisecond)
			if !u.Clear(r) {
				t.Error("it isn't clear once the old outline has gone")
			}
		}
		return waited
	}
	if !stale(0xff4a3a, 0, r.H) {
		t.Error("with everything covered, it doesn't wait for an outline that still shows")
	}
	if !stale(0xff4a3a, 190, 200) {
		t.Error("with everything covered, it doesn't wait for a part of an outline that still shows")
	}
	xproto.UnmapWindow(u.c, cover)

	// The same with only the outline up, while it flashes white.
	u.SetLamp(draw.NoFeed, "", true)
	u.SetHints(nil, false)
	colour = 0x808080
	cover = window(0, 0, u.screenW, u.screenH)
	flashing := func(on bool) { u.mu.Lock(); u.flashing, u.flashedAt = on, time.Now(); u.mu.Unlock() }
	flashing(true)
	if d := move(20); d > 100*time.Millisecond {
		t.Errorf("flashing, it took %v", d)
	}
	if !stale(0xffffff, 0, r.H) {
		t.Error("it doesn't wait for an outline that still shows white")
	}
	flashing(false)
	xproto.UnmapWindow(u.c, cover)
	u.SetLamp(draw.FeedLive, "Live", true)
	cover = 0
	time.Sleep(100 * time.Millisecond)
	if d := move(20); d > 100*time.Millisecond {
		t.Errorf("uncovered again, it took %v", d)
	}
	if u.clearing.blind || u.clearing.part {
		t.Error("it still thinks something is in the way")
	}

	// On a dark page with only the lamp up, the page's own colour mustn't pass
	// for the lamp in its new place. Something dark lies over it all, as if a
	// slow compositor hadn't drawn the lamp yet.
	u.SetOutline(false)
	time.Sleep(clearLimit)
	colour = 0x202020
	cover = window(0, 0, u.screenW, u.screenH)
	r.Y -= 40 // over the lamp's old place
	if d := move(0); d < clearLimit-100*time.Millisecond {
		t.Errorf("on a dark page, it took the page for the lamp after %v", d)
	}
	xproto.UnmapWindow(u.c, cover)
	cover = 0
	time.Sleep(100 * time.Millisecond)
	page = window(0, 0, u.screenW, u.screenH)
	xproto.ConfigureWindow(u.c, page, xproto.ConfigWindowStackMode, []uint32{xproto.StackModeBelow})
	xproto.MapWindow(u.c, page)
	for range 3 { // the first may still be looking at the old places
		r.Y -= 40
		first = move(0)
	}
	if first > 100*time.Millisecond {
		t.Errorf("on a dark page, with the lamp in view, it took %v", first)
	}
	// Just the corner of the lamp's old place in the frame, still there.
	b := u.lamp.box
	u.SetLamp(draw.NoFeed, "", true)
	r.X, r.Y = b[0]+b[2]-1, b[1]+b[3]-1
	u.Move(r)
	colour = 0xff4a3a
	corner := window(r.X, r.Y, 1, 1)
	xproto.MapWindow(u.c, corner)
	u.c.Sync()
	for start := time.Now(); time.Since(start) < 300*time.Millisecond; time.Sleep(5 * time.Millisecond) {
		if u.Clear(r) {
			t.Error("it doesn't wait for the corner of the lamp to go")
			break
		}
	}
	xproto.DestroyWindow(u.c, corner)
	u.SetOutline(true)
	r.X, r.Y = 600, 400
	move(0)

	// Switched off, the outline has nothing to show for it, and the places
	// outside the frame must still count once the frame covers them.
	u.SetLamp(draw.NoFeed, "", true)
	u.SetOutline(false)
	if len(u.clearing.left) == 0 || !u.Clear(r) || len(u.clearing.left) == 0 {
		t.Errorf("the outline's places are forgotten: %+v", u.clearing.left)
	}
}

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
// be taken, with the overlays in view and with something lying over them.
func TestClear(t *testing.T) {
	if d := os.Getenv("SCREEN_CAM_TEST_DISPLAY"); d == "" || d != os.Getenv("DISPLAY") {
		t.Skip("needs SCREEN_CAM_TEST_DISPLAY=$DISPLAY on a throwaway display")
	}
	u, err := New(Events{})
	if err != nil {
		t.Fatal(err)
	}
	defer u.Close()
	window := func(x, y, w, h int) xproto.Window {
		id := u.window(0xe0e0e0, 0, 0)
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
	xproto.UnmapWindow(u.c, cover)
	cover = 0
	time.Sleep(100 * time.Millisecond)
	if d := move(20); d > 100*time.Millisecond {
		t.Errorf("uncovered again, it took %v", d)
	}
	if u.clearing.blind || u.clearing.part {
		t.Error("it still thinks something is in the way")
	}

	// Switched off, the outline has nothing to show for it, and the places
	// outside the frame must still count once the frame covers them.
	u.SetLamp(draw.NoFeed, "", true)
	u.SetOutline(false)
	if len(u.clearing.left) == 0 || !u.Clear(r) || len(u.clearing.left) == 0 {
		t.Errorf("the outline's places are forgotten: %+v", u.clearing.left)
	}
}

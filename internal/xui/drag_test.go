package xui

import (
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
	"github.com/jezek/xgb/xtest"

	"github.com/gostega/screen-cam/internal/viewport"
)

// TestDragDoesNotFloodTheScreen drags a pinned frame's corner with a fast
// (1000 Hz) mouse and counts what a compositor would be sent for it. Every
// message is work for the desktop, and too many of them is what made
// resizing lag. It moves the pointer, so it only runs on a display set aside
// for tests (scripts/e2e.sh gives it an Xvfb).
func TestDragDoesNotFloodTheScreen(t *testing.T) {
	d := os.Getenv("SCREEN_CAM_TEST_DISPLAY")
	if d == "" || d != os.Getenv("DISPLAY") {
		t.Skip("needs SCREEN_CAM_TEST_DISPLAY=$DISPLAY on a throwaway display")
	}

	var u *UI
	done := make(chan viewport.Rect, 1)
	steps := 0
	u, err := New(Events{Drag: func(r viewport.Rect, end bool) {
		steps++
		u.Move(r)
		if end {
			done <- r
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer u.Close()
	u.SetOutline(true)
	u.SetPinned(true)
	start := viewport.Rect{X: 400, Y: 300, W: 640, H: 480}
	u.Move(start)
	go u.Run()

	c, err := xgb.NewConn()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := xtest.Init(c); err != nil {
		t.Fatal(err)
	}
	fake := func(ev, detail byte, x, y int) {
		xtest.FakeInput(c, ev, detail, 0, u.root, int16(x), int16(y), 0)
		c.Sync()
	}
	time.Sleep(200 * time.Millisecond)
	// Count what a compositor listens to, as it arrives.
	xproto.ChangeWindowAttributes(c, u.root, xproto.CwEventMask, []uint32{xproto.EventMaskSubstructureNotify})
	var msgs atomic.Int64
	go func() {
		for {
			e, err := c.WaitForEvent()
			if e == nil && err == nil {
				return
			}
			if _, ok := e.(xproto.ConfigureNotifyEvent); ok {
				msgs.Add(1)
			}
		}
	}()
	x0, y0 := start.X+start.W+5, start.Y+start.H+5
	fake(xproto.MotionNotify, 0, x0, y0)
	fake(xproto.ButtonPress, 1, 0, 0)
	const moves = 500
	t0 := time.Now()
	for i := 1; i <= moves; i++ {
		fake(xproto.MotionNotify, 0, x0+i, y0+i/2)
		time.Sleep(time.Until(t0.Add(time.Duration(i) * time.Millisecond)))
	}
	took := time.Since(t0)
	released := time.Now()
	fake(xproto.ButtonRelease, 1, 0, 0)

	var got viewport.Rect
	select {
	case got = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the drag never finished")
	}
	behind := time.Since(released)
	time.Sleep(100 * time.Millisecond)
	t.Logf("%d mouse moves in %v: %d frame updates, %d window messages, finished %v after release", moves, took.Round(time.Millisecond), steps, msgs.Load(), behind.Round(time.Millisecond))

	if want := (viewport.Rect{X: 400, Y: 300, W: 640 + moves, H: 480 + moves/2}); got != want {
		t.Errorf("ended at %+v, want %+v", got, want)
	}
	if limit := int(took/dragInterval) + 3; steps > limit {
		t.Errorf("%d frame updates for a %v drag, want at most %d", steps, took, limit)
	}
	if behind > 50*time.Millisecond {
		t.Errorf("the frame was still catching up %v after the release", behind)
	}
}

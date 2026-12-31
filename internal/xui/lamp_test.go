package xui

import (
	"image"
	"os"
	"testing"
	"time"

	"github.com/gostega/screen-cam/internal/draw"
	"github.com/gostega/screen-cam/internal/viewport"
)

// Whatever the frame's size and place, nothing round it is inside it, where the
// camera would see it, or over anything else, and the lamp only goes when there
// is no room above or below.
func TestAroundTheFrame(t *testing.T) {
	d := os.Getenv("SCREEN_CAM_TEST_DISPLAY")
	if d == "" || d != os.Getenv("DISPLAY") {
		t.Skip("needs SCREEN_CAM_TEST_DISPLAY=$DISPLAY on a throwaway display")
	}
	u, err := New(Events{})
	if err != nil {
		t.Fatal(err)
	}
	defer u.Close()
	sw, sh := u.ScreenSize()
	u.SetOutline(true)
	u.SetHints([]draw.Hint{{Key: "Ctrl+Alt+F", Label: "pin & resize"}, {Key: "Ctrl+Alt+X", Label: "screenshot"}, {Key: "Ctrl+Alt+H", Label: "shortcuts list"}}, true)
	u.SetPresets("Ctrl+Alt+", []string{"1: Phone screen", "2: Single label", "3: Label sheet row"}, true)

	box := func(b [4]int) image.Rectangle { return image.Rect(b[0], b[1], b[0]+b[2], b[1]+b[3]) }
	seen := 0
	for _, text := range []string{"Live", "Feed off | Ctrl+Alt+C to go live"} {
		f := draw.FeedLive
		if text != "Live" {
			f = draw.FeedOff
		}
		u.SetLamp(f, text, false)
		for _, pinned := range []bool{false, true} {
			u.SetPinned(pinned)
			for _, tag := range []string{"", "360x640", "Screenshot copied to clipboard"} {
				u.SetTag(tag)
				for _, size := range []image.Point{{40, 40}, {130, 90}, {200, 580}, {360, 640}, {640, 480}, {1200, 400}, {640, sh - 30}, {sw, sh}} {
					for _, x := range []int{0, 300, sw - size.X} {
						for _, y := range []int{0, 12, 30, 50, 400, sh - size.Y - 30, sh - size.Y} {
							if x < 0 || y < 0 || x+size.X > sw || y+size.Y > sh {
								continue
							}
							r := viewport.Rect{X: x, Y: y, W: size.X, H: size.Y}
							u.Move(r)
							u.mu.Lock()
							at := map[string]image.Rectangle{"the frame": image.Rect(r.X, r.Y, r.X+r.W, r.Y+r.H)}
							if u.lamp.shown {
								at["the lamp"] = box(u.lamp.box)
							}
							if u.tagShown {
								at["the tag"] = box(u.tagBox)
							}
							if u.hintShown {
								at["the hints"] = box(u.hintBox)
							}
							if u.presets.shown {
								at["the presets"] = box(u.presets.box)
							}
							u.mu.Unlock()
							seen++
							if h, ok := at["the hints"]; ok && h.Max.Y <= r.Y && h.Min.X < 0 {
								t.Errorf("%q, pinned %v, tag %q, frame %v: the hints %v start off the screen", text, pinned, tag, r, h)
							}
							if _, ok := at["the lamp"]; ok != u.LampFits(r) {
								t.Errorf("%q, pinned %v, frame %v: the lamp shows: %v, LampFits says otherwise", text, pinned, r, ok)
							}
							for a, ra := range at {
								for b, rb := range at {
									if a < b && ra.Overlaps(rb) {
										t.Errorf("%q, pinned %v, tag %q, frame %v: %s %v is over %s %v", text, pinned, tag, r, a, ra, b, rb)
									}
								}
							}
							if _, ok := at["the lamp"]; !ok && (y >= 40 || y+size.Y <= sh-40) {
								t.Errorf("frame %v has no lamp, and has room for one", r)
							}
						}
					}
				}
			}
		}
	}
	if seen < 500 {
		t.Errorf("only %d frames tried", seen)
	}
}

// The lamp blinks by itself, stays lit when asked to, and stops with its frame.
func TestLampBlinks(t *testing.T) {
	d := os.Getenv("SCREEN_CAM_TEST_DISPLAY")
	if d == "" || d != os.Getenv("DISPLAY") {
		t.Skip("needs SCREEN_CAM_TEST_DISPLAY=$DISPLAY on a throwaway display")
	}
	u, err := New(Events{})
	if err != nil {
		t.Fatal(err)
	}
	defer u.Close()
	u.Move(viewport.Rect{X: 300, Y: 300, W: 640, H: 480})
	changes := func(d time.Duration) (n int) {
		lit := func() bool { u.mu.Lock(); defer u.mu.Unlock(); return u.lamp.lit }
		was := lit()
		for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			if now := lit(); now != was {
				was, n = now, n+1
			}
		}
		return n
	}
	u.SetLamp(draw.FeedLive, "Live", false)
	if n := changes(1700 * time.Millisecond); n < 2 || n > 4 {
		t.Errorf("live, it changed %d times in 1.7 s", n)
	}
	u.SetLamp(draw.FeedLive, "Live", true)
	if n := changes(1200 * time.Millisecond); n > 0 || !u.lamp.lit {
		t.Errorf("asked to stay lit, it changed %d times", n)
	}
	u.SetLamp(draw.FeedLive, "Live", false)
	u.Hide()
	time.Sleep(LampBlink + 100*time.Millisecond)
	u.mu.Lock()
	if u.lamp.shown || u.lamp.blink != nil {
		t.Error("with no frame it is still there")
	}
	u.mu.Unlock()
}

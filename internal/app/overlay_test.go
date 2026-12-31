package app

import (
	"fmt"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"

	"github.com/gostega/screen-cam/internal/capture"
	"github.com/gostega/screen-cam/internal/config"
	"github.com/gostega/screen-cam/internal/viewport"
	"github.com/gostega/screen-cam/internal/xui"
)

// overlayWatcher counts the camera pictures with anything of the app's own in
// them, on a screen that is plain grey but for a dot that never stops moving.
// The dot is how it knows a picture is new.
type overlayWatcher struct {
	frames, dirty, fresh atomic.Int64
	last                 int
	longest, held        int          // most pictures in a row that were not new
	night                atomic.Bool  // the page is dark, so light is what's odd
	resting              atomic.Bool  // between rounds: the page may be changing
	inset                atomic.Int64 // how much of the picture's edge can be dark
}

func (w *overlayWatcher) Write(b []byte) error {
	if w.resting.Load() {
		return nil
	}
	in, night := int(w.inset.Load()), w.night.Load()
	x0, x1 := 160, 1120 // a 4:3 frame in a 16:9 picture has bars outside this
	odd, sum := 0, 0
	for y := 0; y < OutH; y += 2 {
		for x := x0; x < x1; x += 2 {
			luma := b[y*OutW+x]
			blue := b[OutW*OutH+(y/2)*(OutW/2)+x/2]
			if blue > 160 { // the dot
				sum += y*OutW + x
				continue
			}
			// At the very edge the picture's own black bars can show, but
			// they aren't red, as the outline is.
			edge := x < x0+in || x >= x1-in || y < in || y >= OutH-in
			strange := luma < 140 && !edge
			if night {
				strange = luma > 120
			}
			if strange || b[OutW*OutH*5/4+(y/2)*(OutW/2)+x/2] > 150 {
				odd++
			}
		}
	}
	w.frames.Add(1)
	if odd > 3 {
		// Kept to look at, if there is somewhere to put it.
		if dir := os.Getenv("ANNOTATE_SHOTS"); dir != "" && w.dirty.Load() < 20 {
			img := &image.YCbCr{Y: b[:OutW*OutH], Cb: b[OutW*OutH : OutW*OutH*5/4], Cr: b[OutW*OutH*5/4:], YStride: OutW, CStride: OutW / 2,
				SubsampleRatio: image.YCbCrSubsampleRatio420, Rect: image.Rect(0, 0, OutW, OutH)}
			if f, err := os.Create(filepath.Join(dir, fmt.Sprintf("dirty-%d.jpg", w.dirty.Load()))); err == nil {
				jpeg.Encode(f, img, nil)
				f.Close()
			}
		}
		w.dirty.Add(1)
	}
	if sum != w.last {
		w.fresh.Add(1)
		w.held = 0
	}
	w.held++
	w.longest = max(w.longest, w.held)
	w.last = sum
	return nil
}

// TestOverlaysStayOutOfTheCamera moves the frame every way it can go, with
// every bar up, and looks at each picture the camera is given (issue #17). Like
// TestPanelNeverReachesTheCamera, it needs a compositor to mean anything.
func TestOverlaysStayOutOfTheCamera(t *testing.T) {
	d := os.Getenv("SCREEN_CAM_TEST_DISPLAY")
	if d == "" || d != os.Getenv("DISPLAY") || os.Getenv("PANEL_TEST_COMPOSITOR") == "" {
		t.Skip("needs a throwaway display with a compositor")
	}
	c, err := xgb.NewConn()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	s := xproto.Setup(c).DefaultScreen(c)
	window := func(parent xproto.Window, x, y, w, h int, col uint32) xproto.Window {
		id, _ := xproto.NewWindowId(c)
		xproto.CreateWindow(c, s.RootDepth, id, parent, int16(x), int16(y), uint16(w), uint16(h), 0,
			xproto.WindowClassInputOutput, s.RootVisual, xproto.CwBackPixel|xproto.CwOverrideRedirect, []uint32{col, 1})
		xproto.MapWindow(c, id)
		return id
	}
	page := window(s.Root, 0, 0, int(s.WidthInPixels), int(s.HeightInPixels), 0xe0e0e0)
	// Dots everywhere the frame goes, all sliding, so there is always one in it.
	var dots []xproto.Window
	for i := range 40 {
		dots = append(dots, window(page, 100+i%8*320, 60+i/8*280, 24, 24, 0x2020ff))
	}
	stopDots := make(chan struct{})
	defer close(stopDots)
	go func() {
		for n := 0; ; n++ {
			select {
			case <-stopDots:
				return
			case <-time.After(10 * time.Millisecond):
			}
			for i, w := range dots {
				xproto.ConfigureWindow(c, w, xproto.ConfigWindowX, []uint32{uint32(100 + i%8*320 + n%200)})
			}
		}
	}()
	x, err := capture.Connect()
	if err != nil {
		t.Fatal(err)
	}
	a := &App{conf: config.Default(), presets: config.DefaultPresets(), active: 1, w: 640, h: 480, live: true}
	a.conf.ShowList = true
	if a.ui, err = xui.New(xui.Events{}); err != nil {
		t.Fatal(err)
	}
	defer a.ui.Close()
	a.screenW, a.screenH = a.ui.ScreenSize()
	a.ui.SetOutline(true)
	go a.ui.Run()
	a.updateHints()
	a.updatePanel()
	px, py := 900, 600
	step := func(dx, dy int) { // one move of a brisk hand
		px, py = px+dx, py+dy
		xproto.WarpPointer(c, 0, s.Root, 0, 0, 0, 0, int16(px), int16(py))
		c.Sync()
		time.Sleep(16 * time.Millisecond)
	}
	step(0, 0)
	time.Sleep(time.Second)

	w, stop := &overlayWatcher{}, make(chan struct{})
	go a.runCamera(w, x, stop)
	still := 0.0 // the part of the pictures that are new when nothing moves
	ways := [][2]int{{25, 0}, {0, 25}, {-25, 0}, {0, -25}, {18, 18}, {-18, -18}, {18, -18}, {-18, 18}, {2, 1}, {-2, -1}}
	round := func(name string, move func(dx, dy int)) {
		t.Helper()
		f, dirty, fresh := w.frames.Load(), w.dirty.Load(), w.fresh.Load()
		for _, v := range ways {
			for range 14 {
				move(v[0], v[1])
			}
			time.Sleep(120 * time.Millisecond)
		}
		f, dirty, fresh = w.frames.Load()-f, w.dirty.Load()-dirty, w.fresh.Load()-fresh
		t.Logf("%s: %d pictures, %d new, %d with something of ours in them", name, f, fresh, dirty)
		if dirty > 0 {
			t.Errorf("%s: something of ours is in %d camera pictures", name, dirty)
		}
		if f == 0 {
			t.Errorf("%s: the camera got no pictures", name)
			return
		}
		// A slow desktop makes few new pictures however still the frame is.
		if still == 0 {
			if fresh == 0 {
				t.Fatal("no picture was new, so this can't tell whether the camera keeps up")
			}
			still = float64(fresh) / float64(f)
		} else if part := float64(fresh) / float64(f); part < still/10 {
			t.Errorf("%s: only %d of %d pictures were new", name, fresh, f)
		}
	}
	round("standing still", func(int, int) { time.Sleep(16 * time.Millisecond) })
	round("following", step)
	a.setOutline(false)
	round("following, no outline", step)
	// A dark page is the colour of the bars already.
	paint := func(col uint32, night bool) {
		w.resting.Store(true)
		xproto.ChangeWindowAttributes(c, page, xproto.CwBackPixel, []uint32{col})
		xproto.ClearArea(c, false, page, 0, 0, 0, 0)
		c.Sync()
		time.Sleep(time.Second)
		w.night.Store(night)
		w.resting.Store(false)
	}
	paint(0x202020, true)
	round("following, no outline, dark page", step)
	paint(0xe0e0e0, false)
	a.setOutline(true)

	a.mu.Lock()
	a.pinned = true
	r := a.rect
	a.mu.Unlock()
	a.ui.SetPinned(true)
	a.updateHints()
	a.updatePanel()
	round("dragged", func(dx, dy int) {
		r.X, r.Y = r.X+dx, r.Y+dy
		a.onDrag(r, false)
		time.Sleep(16 * time.Millisecond)
	})
	a.onDrag(r, true)
	n := 0
	w.inset.Store(4) // rounded to whole pixels, it isn't quite 4:3
	round("resized", func(dx, dy int) {
		n++
		f := 0.94
		if n/7%2 == 1 {
			f = 1 / f
		}
		a.scale(f)
		time.Sleep(16 * time.Millisecond)
	})
	close(stop)
	time.Sleep(50 * time.Millisecond)
	t.Logf("held for %d pictures in a row at most", w.longest)
	if now := a.ui.Shown(); now == (viewport.Rect{}) {
		t.Error("the outline has gone")
	}
}

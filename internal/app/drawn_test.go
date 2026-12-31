package app

import (
	"image/color"
	"testing"
	"time"

	"github.com/jezek/xgb/xproto"

	"github.com/gostega/screen-cam/internal/draw"
)

// TestNothingShadesTheFrame looks at every pixel of a plain screen inside the
// frame. A window manager can put a shadow round the outline and the bars, and
// half of it falls inside (issue #25).
func TestNothingShadesTheFrame(t *testing.T) {
	d := newDesk(t)
	a, _ := d.app()
	defer a.ui.Close()
	for _, pinned := range []bool{true, false} {
		a.ui.SetPinned(pinned)
		a.ui.SetLamp(draw.FeedLive, "Live", true)
		time.Sleep(700 * time.Millisecond)
		r := a.ui.Shown()
		b, err := d.x.Grab(d.x.Root(), r.X, r.Y, r.W, r.H)
		if err != nil {
			t.Fatal(err)
		}
		shaded, darkest := 0, byte(0xe0)
		for i := 0; i < len(b); i += 4 {
			if b[i] != 0xe0 || b[i+1] != 0xe0 || b[i+2] != 0xe0 {
				shaded++
				darkest = min(darkest, b[i+1])
			}
		}
		t.Logf("pinned %v: %d pixels shaded, the darkest %#x", pinned, shaded, darkest)
		if shaded > 0 {
			t.Errorf("pinned %v: %d pixels inside the frame are shaded", pinned, shaded)
		}
	}
}

// TestDrawnAreaHasNoOutline draws areas quickly and looks at the picture each
// one makes. A compositor can still be showing the outline as it was a moment
// before the button came up, inside the final area (issue #34). Run it with
// docker run --cpus 1.5 to make that likely.
func TestDrawnAreaHasNoOutline(t *testing.T) {
	d := newDesk(t)
	a, _ := d.app()
	defer a.ui.Close()
	a.mu.Lock()
	a.waiting = false
	a.mu.Unlock()
	a.ui.Hide()
	dirty := 0
	for n := range 8 {
		want := 700 + n*8
		a.selectArea()
		d.wait("the drawing to start", func() bool { a.mu.Lock(); defer a.mu.Unlock(); return a.selecting })
		time.Sleep(300 * time.Millisecond)
		d.fake(xproto.MotionNotify, 0, 600, 300)
		d.fake(xproto.ButtonPress, 1, 0, 0)
		for i := 1; i <= 25; i++ {
			d.fake(xproto.MotionNotify, 0, 600+want*i/25, 300+500*i/25)
			time.Sleep(8 * time.Millisecond)
		}
		d.fake(xproto.ButtonRelease, 1, 0, 0)
		d.wait("the picture", func() bool { p := d.pasted(); return p != nil && max(p.Bounds().Dx()-want, want-p.Bounds().Dx()) < 4 })
		p, odd := d.pasted(), 0
		for y := range p.Bounds().Dy() {
			for x := range p.Bounds().Dx() {
				if c := color.RGBAModel.Convert(p.At(x, y)).(color.RGBA); c.R > 0x90 && c.G < c.R/2 || c.R < 0x60 {
					odd++
				}
			}
		}
		if odd > 0 {
			dirty++
			t.Errorf("picture %d has %d pixels of the outline in it", n, odd)
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Logf("%d of 8 pictures had the outline in them", dirty)
}

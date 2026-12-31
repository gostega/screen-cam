package demo

import (
	"image"
	"image/color"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/gostega/screen-cam/internal/draw"
	"github.com/gostega/screen-cam/internal/edit"
)

// The demo mustn't come to say something the app doesn't.
func TestSaysWhatTheAppSays(t *testing.T) {
	app, err := os.ReadFile("../app/air.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{sayOn, sayOff, sayMarks, sayBefore, sayCard} {
		if !strings.Contains(string(app), strconv.Quote(s)) {
			t.Errorf("the app no longer says %q", s)
		}
	}
}

// step is what a browser does after everything the user does.
func (d *Demo) step(f func()) { f(); d.Settle(); d.View() }

func (d *Demo) drag(tool edit.Command, from, to image.Point) {
	d.step(func() { d.Ed.Do(tool) })
	d.step(func() { d.Ed.Press(from) })
	d.step(func() { d.Ed.Release(to, false) })
}

// TestCall holds the pretend call to the rules of the live feed: once something
// has been hidden, a call never sees it, unless it was looking at it before.
func TestCall(t *testing.T) {
	d := New()
	code := image.Pt(160, 190) // on the door code
	digits := func() bool {    // whether the call can read it
		c := d.Call()
		if c.Bounds().Dx() != W {
			return false
		}
		for y := 180; y < 204; y++ {
			for x := 150; x < 200; x++ {
				if c.RGBAAt(x, y) != (color.RGBA{0, 0, 0, 0xff}) {
					return true
				}
			}
		}
		return false
	}
	check := func(when string, feed draw.Feed, card, readable bool) {
		t.Helper()
		if d.Feed() != feed || (d.Call() == d.off) != card || digits() != readable {
			t.Errorf("%s: the lamp says %q, the off card shows: %v, the code can be read: %v", when, d.Feed(), d.Call() == d.off, digits())
		}
	}
	esc := func() { d.step(func() { d.Ed.Do(edit.Close) }) }

	check("at first", draw.FeedOff, true, false)
	d.drag(edit.ToolBlackout, image.Pt(140, 176), image.Pt(220, 208))
	if got := d.View().RGBAAt(code.X, code.Y); got != (color.RGBA{0, 0, 0, 0xff}) {
		t.Fatalf("the code isn't covered on the screen: %v", got)
	}
	check("hidden with the feed off", draw.FeedOff, true, false)
	d.step(func() { d.Ed.Do(edit.ToggleFeed) })
	check("the feed started", draw.FeedMarkup, false, false)
	d.step(func() { d.Ed.Do(edit.ToggleMarkup) })
	check("the markup hidden", draw.FeedPaused, true, false)
	d.step(func() { d.Ed.Do(edit.ToggleMarkup) })
	esc()
	esc()
	if d.Ed != nil {
		t.Fatal("Esc twice doesn't close it")
	}
	check("closed", draw.FeedOff, true, false)

	// Live before annotating: paused on the picture the call already has.
	d.step(d.ToggleFeed)
	check("live", draw.FeedLive, false, true)
	d.step(d.Annotate)
	d.drag(edit.ToolBlackout, image.Pt(140, 176), image.Pt(220, 208))
	check("annotating while live", draw.FeedPaused, false, true)
	esc()
	esc()
	check("closed again, with no marks shown", draw.FeedLive, false, true)
	d.step(d.Annotate)
	d.drag(edit.ToolBlackout, image.Pt(140, 176), image.Pt(220, 208))
	d.step(func() { d.Ed.Do(edit.ToggleMarkup) })
	check("the marks shown", draw.FeedMarkup, false, false)
	d.step(func() { d.Ed.Do(edit.CopyClose) })
	check("closed by copying", draw.FeedOff, true, false)
	if !strings.Contains(d.Status(), "turned the feed off") {
		t.Errorf("it says %q", d.Status())
	}
}

func TestTools(t *testing.T) {
	got := ""
	for _, tl := range Tools() {
		got += tl.Letter
		if tl.Name == "" {
			t.Errorf("%s has no name", tl.Letter)
		}
	}
	if got != "VALBCTNPXH" {
		t.Errorf("the tools are %s", got)
	}
}

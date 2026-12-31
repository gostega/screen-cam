package edit

import (
	"bytes"
	"image"
	"image/png"
	"math/rand/v2"
	"os"
	"testing"

	"github.com/gostega/screen-cam/internal/config"
	"github.com/gostega/screen-cam/internal/markup"
)

func newTest() *Editor {
	img := image.NewRGBA(image.Rect(0, 0, 400, 300))
	for i := range img.Pix {
		img.Pix[i] = uint8(i*31) | 0x0f
		if i%4 == 3 {
			img.Pix[i] = 0xff
		}
	}
	return NewEditor(img)
}

func pt(x, y int) image.Point { return image.Pt(x, y) }

func stroke(e *Editor, a, b image.Point) {
	e.Press(a)
	e.Move(b, false)
	e.Release(b, false)
}

func typeIn(e *Editor, s string) {
	for _, r := range s {
		e.Key(Key{Sym: uint32(r), Rune: r})
	}
}

func ctrl(r rune) Key { return Key{Sym: uint32(r), Rune: r, Mods: config.Ctrl} }

func TestEachToolDraws(t *testing.T) {
	e := newTest()
	for i, k := range []struct {
		key  string
		kind markup.Kind
	}{{"a", markup.Arrow}, {"B", markup.Box}, {"c", markup.Circle}, {"p", markup.Pixelate}, {"h", markup.Highlight}, {"x", markup.Blackout}} {
		typeIn(e, k.key)
		stroke(e, pt(50, 50), pt(150, 120))
		ms := e.Doc.Marks()
		if len(ms) != i+1 || ms[i].Kind != k.kind || ms[i].To != pt(150, 120) {
			t.Fatalf("after %q the marks are %+v", k.key, ms)
		}
	}
	typeIn(e, "n")
	e.Press(pt(10, 10))
	e.Release(pt(10, 10), false)
	typeIn(e, "t")
	e.Press(pt(100, 200))
	e.Release(pt(100, 200), false)
	typeIn(e, "abc nv")
	e.Key(Key{Sym: symBackspace})
	e.Key(Key{Sym: symReturn})
	ms := e.Doc.Marks()
	if len(ms) != 8 || ms[6].Kind != markup.Number || ms[7].Text != "abc n" {
		t.Errorf("the number and text are %+v", ms[6:])
	}
	if e.Closed {
		t.Error("Enter closed the editor while finishing text")
	}
}

// However it is dragged, a line stays level, and moving it keeps it so.
func TestLineIsLevel(t *testing.T) {
	e := newTest()
	typeIn(e, "l")
	for _, shift := range []bool{false, true} {
		e.Press(pt(200, 100))
		e.Move(pt(320, 260), shift)
		e.Release(pt(90, 30), shift)
	}
	stroke(e, pt(200, 100), pt(201, 190)) // no longer than a click
	ms := e.Doc.Marks()
	if len(ms) != 2 {
		t.Fatalf("the marks are %+v", ms)
	}
	for _, m := range ms {
		if m.Kind != markup.Line || m.From != pt(200, 100) || m.To != pt(90, 100) {
			t.Errorf("the line is %+v", m)
		}
	}
	typeIn(e, "v")
	stroke(e, pt(150, 104), pt(170, 144)) // picked up a little below it
	if m := e.Doc.Marks()[1]; m.From != pt(220, 140) || m.To != pt(110, 140) {
		t.Errorf("moved, the line is %+v", m)
	}
}

func TestAClickWithADragToolDrawsNothing(t *testing.T) {
	e := newTest()
	stroke(e, pt(50, 50), pt(52, 51))
	if len(e.Doc.Marks()) != 0 {
		t.Errorf("a click drew %+v", e.Doc.Marks())
	}
}

func TestMoveDeleteUndo(t *testing.T) {
	e := newTest()
	stroke(e, pt(50, 50), pt(150, 50))
	typeIn(e, "v")
	stroke(e, pt(100, 52), pt(120, 82))
	if m := e.Doc.Marks()[0]; m.From != pt(70, 80) || m.To != pt(170, 80) {
		t.Errorf("moved to %v-%v", m.From, m.To)
	}
	e.Press(pt(120, 80)) // a click alone is not a step to undo
	e.Release(pt(120, 80), false)
	e.Key(ctrl('z'))
	if m := e.Doc.Marks()[0]; m.From != pt(50, 50) {
		t.Errorf("undo left it at %v", m.From)
	}
	e.Press(pt(100, 50))
	e.Release(pt(100, 50), false)
	e.Key(Key{Sym: symDelete})
	if len(e.Doc.Marks()) != 0 {
		t.Error("Delete left the mark")
	}
	e.Key(ctrl('z'))
	e.Key(Key{Sym: 'Z', Rune: 'Z', Mods: config.Ctrl | config.Shift})
	if len(e.Doc.Marks()) != 0 {
		t.Error("Ctrl+Shift+Z didn't delete it again")
	}
	e.Key(Key{Sym: symDelete}) // nothing selected
}

// TestUndoWhileDragging must not leave a drag pointing at a mark that is gone.
func TestUndoWhileDragging(t *testing.T) {
	e := newTest()
	stroke(e, pt(50, 50), pt(150, 50))
	typeIn(e, "v")
	e.Press(pt(100, 50))
	e.Key(ctrl('z'))
	e.Refresh()
	e.Move(pt(200, 200), false)
	e.Release(pt(200, 200), false)
	e.Refresh()
}

func TestMarksStayInThePicture(t *testing.T) {
	e := newTest()
	typeIn(e, "b")
	stroke(e, pt(300, 200), pt(900, -50))
	if r := e.Doc.Marks()[0].Rect(); !r.In(e.Doc.Bounds()) {
		t.Errorf("the box is %v", r)
	}
	typeIn(e, "v")
	stroke(e, pt(300, 100), pt(3000, 100)) // out of reach
	if r := e.Doc.Marks()[0].Rect(); !r.Overlaps(e.Doc.Bounds()) {
		t.Errorf("a mark was moved right off the picture, to %v", r)
	}
	typeIn(e, "t")
	e.Press(pt(390, 100))
	typeIn(e, "long enough to run off")
	e.Key(Key{Sym: symReturn})
	if r := e.Doc.Marks()[1].Extent(); !r.In(e.Doc.Bounds()) {
		t.Errorf("the text is at %v", r)
	}
}

func TestShift(t *testing.T) {
	b := image.Rect(0, 0, 400, 300)
	for _, tt := range []struct {
		kind    markup.Kind
		to, end image.Point
	}{
		{markup.Box, pt(160, 120), pt(160, 160)}, {markup.Circle, pt(90, 40), pt(40, 40)},
		{markup.Box, pt(390, 110), pt(300, 300)}, // no room for more
		{markup.Arrow, pt(200, 110), pt(200, 100)}, {markup.Arrow, pt(95, 20), pt(100, 20)}, {markup.Arrow, pt(150, 160), pt(160, 160)},
	} {
		if got := constrain(markup.Mark{Kind: tt.kind, From: pt(100, 100)}, tt.to, b); got != tt.end {
			t.Errorf("kind %d to %v with Shift ends at %v, want %v", tt.kind, tt.to, got, tt.end)
		}
	}
}

func TestCopySaveClose(t *testing.T) {
	e := newTest()
	var copied, saved *image.RGBA
	works := true
	e.Copy = func(p *image.RGBA) (string, bool) { copied = p; return "Copied", works }
	e.Save = func(p *image.RGBA) (string, bool) { saved = p; return "Saved", true }
	esc, enter := Key{Sym: symEscape}, Key{Sym: symReturn}

	stroke(e, pt(50, 50), pt(150, 50))
	e.Key(esc)
	if e.Closed || !e.warned {
		t.Fatal("Esc closed the editor with marks that weren't copied")
	}
	stroke(e, pt(50, 90), pt(150, 90)) // carrying on takes the warning back
	e.Key(esc)
	if e.Closed {
		t.Fatal("the second warning was skipped")
	}
	e.Key(ctrl('s'))
	if saved == nil || !bytes.Equal(saved.Pix, e.Picture().Pix) {
		t.Fatal("Ctrl+S didn't save the marked picture")
	}
	e.Key(esc)
	if !e.Closed || e.Copied {
		t.Fatal("Esc after saving should close without a warning")
	}

	e.Closed = false
	stroke(e, pt(50, 130), pt(150, 130))
	works = false
	e.Key(enter)
	if e.Closed {
		t.Fatal("Enter closed the editor though copying failed")
	}
	works = true
	e.Key(enter)
	if !e.Closed || !e.Copied || !bytes.Equal(copied.Pix, e.Picture().Pix) {
		t.Fatal("Enter should copy the marked picture and close")
	}
}

// TestCopyFinishesTheText: text still being typed is on screen, so it must be
// in the picture that is copied.
func TestCopyFinishesTheText(t *testing.T) {
	e := newTest()
	e.Copy = func(*image.RGBA) (string, bool) { return "", true }
	typeIn(e, "t")
	e.Press(pt(50, 50))
	typeIn(e, "hello")
	e.Key(ctrl('c'))
	if ms := e.Doc.Marks(); len(ms) != 1 || ms[0].Text != "hello" {
		t.Errorf("the marks are %+v", ms)
	}
}

// TestRefreshShowsEverything does things at random and checks that redrawing
// only what changed gives the same screen as drawing it all.
func TestRefreshShowsEverything(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 4))
	at := func() image.Point { return pt(rng.IntN(440)-20, rng.IntN(340)-20) }
	for range 25 {
		e := newTest()
		e.Refresh()
		for step := range 60 {
			switch rng.IntN(8) {
			case 0, 1:
				e.Press(at())
			case 2, 3:
				e.Move(at(), rng.IntN(3) == 0)
			case 4:
				e.Release(at(), false)
			case 5:
				typeIn(e, string("vabctnphlx"[rng.IntN(10)]))
			case 6:
				e.Do(Command(rng.IntN(int(Delete)-int(Undo)+1)) + Undo)
			case 7:
				e.Do(Command(rng.IntN(4)) + Colour0)
			}
			e.Refresh()
			got := bytes.Clone(e.view.Pix)
			e.fresh = true
			e.Refresh()
			if !bytes.Equal(got, e.view.Pix) {
				t.Fatalf("step %d: what is on screen differs from a full redraw", step)
			}
		}
	}
}

func TestEveryButtonHasALabelAndAPlace(t *testing.T) {
	for _, k := range []barKind{{}, {grip: true}, {window: true}, {grip: true, window: true}, {feed: true, window: true}, {grip: true, feed: true, window: true}} {
		checkBar(t, k)
	}
}

func checkBar(t *testing.T, k barKind) {
	e := newTest()
	e.bar = k
	bs, _, size := layout(e.bar)
	for i, b := range bs {
		if e.label(b.cmd) == "" {
			t.Errorf("button %d has no label", i)
		}
		if !b.at.In(image.Rectangle{Max: size}) || i > 0 && b.at.Overlaps(bs[i-1].at) {
			t.Errorf("button %d is at %v", i, b.at)
		}
		if c := e.ButtonAt(b.at.Min.Add(pt(5, 5))); c != b.cmd {
			t.Errorf("ButtonAt finds %v on button %v", c, b.cmd)
		}
	}
}

// TestBarSample writes the bar to $BAR_SAMPLE to look at.
func TestBarSample(t *testing.T) {
	path := os.Getenv("BAR_SAMPLE")
	if path == "" {
		t.Skip("set BAR_SAMPLE to a file name")
	}
	e := newTest()
	e.bar = barKind{feed: true, window: true}
	e.live = os.Getenv("BAR_FEED") != ""
	e.markup = os.Getenv("BAR_FEED") == "markup"
	stroke(e, pt(50, 50), pt(150, 50))
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	b := e.Bar()
	big := image.NewRGBA(image.Rect(0, 0, b.Bounds().Dx()*2, b.Bounds().Dy()*2))
	for y := range big.Bounds().Dy() {
		for x := range big.Bounds().Dx() {
			big.SetRGBA(x, y, b.RGBAAt(x/2, y/2))
		}
	}
	png.Encode(f, big)
}

// However far it is dragged, a mark can be picked up again: a diagonal arrow
// whose box is still over the picture may have none of itself there.
func TestMovedMarksCanBePickedUp(t *testing.T) {
	rng := rand.New(rand.NewPCG(5, 6))
	for _, tool := range "abctnph" {
		for range 200 {
			e := newTest()
			typeIn(e, string(tool))
			from, to := pt(50, 250), pt(350, 50)
			if tool == 't' {
				e.Press(from)
				typeIn(e, "Words")
				e.Key(Key{Sym: symReturn})
			} else {
				stroke(e, from, to)
			}
			typeIn(e, "v")
			grab := from
			if tool == 'c' {
				grab = pt(200, 50)
			}
			e.Press(grab)
			if e.selected < 0 {
				t.Fatalf("%c: nothing at %v", tool, grab)
			}
			p := pt(rng.IntN(1600)-600, rng.IntN(1200)-450)
			e.Move(p, false)
			e.Release(p, false)
			if held := pt(max(0, min(p.X, 399)), max(0, min(p.Y, 299))); e.Doc.At(held) != 0 {
				t.Fatalf("%c dragged to %v can't be picked up again: %+v", tool, p, e.Doc.Marks()[0])
			}
		}
	}
}

// What a call sees has the marks, but no dashes or cursor, and it is forgotten
// when it is switched off.
func TestCameraPicture(t *testing.T) {
	e := newTest()
	var air *image.RGBA
	sent := 0
	e.OfferFeed(Feed{Show: func(p *image.RGBA, r image.Rectangle) {
		sent++
		if p == nil {
			air = nil
			return
		}
		if air == nil {
			air = image.NewRGBA(p.Bounds())
			if r != p.Bounds() {
				t.Errorf("the first time only %v was sent", r)
			}
		}
		for y := r.Min.Y; y < r.Max.Y; y++ {
			for x := r.Min.X; x < r.Max.X; x++ {
				air.SetRGBA(x, y, p.RGBAAt(x, y))
			}
		}
	}}, true, true)
	check := func(what string) {
		t.Helper()
		e.Refresh()
		if air == nil || !bytes.Equal(air.Pix, e.Picture().Pix) {
			t.Errorf("%s: the call sees something other than the picture and its marks", what)
		}
	}
	check("at first")
	e.Do(ToolBox)
	e.Press(image.Pt(20, 20))
	e.Move(image.Pt(60, 50), false)
	e.Release(image.Pt(60, 50), false)
	check("a selected box")
	if bytes.Equal(e.View().Pix, e.Picture().Pix) {
		t.Error("the test has no dashes to look for")
	}
	n := sent
	e.Do(ToolSelect)
	e.Refresh()
	if sent != n {
		t.Error("choosing a tool sent a picture")
	}
	e.SetCamera(true, false)
	if air != nil {
		t.Error("switched off, it is still there")
	}
	e.Do(Undo)
	e.Refresh()
	if air != nil {
		t.Error("a picture was sent while it was off")
	}
	e.SetCamera(true, true)
	check("after an undo while it was off")
}

// The feed's buttons do what they say, and markup needs the feed.
func TestFeedButtons(t *testing.T) {
	e := newTest()
	live, markup := false, false
	e.OfferFeed(Feed{
		Key:    "Ctrl+Alt+C",
		Show:   func(*image.RGBA, image.Rectangle) {},
		Toggle: func() string { live, markup = !live, !live; return "toggled" },
		Markup: func(on bool) string { markup = on; return "marked" },
	}, false, false)
	do := func(c Command) string {
		e.Do(c)
		e.SetCamera(live, markup)
		return e.Status()
	}
	at := e.Bar()
	if s := do(ToggleMarkup); live || markup || s == "marked" {
		t.Errorf("with the feed off, the markup button did something: %q", s)
	}
	for _, tt := range []struct {
		c                Command
		live, markup     bool
		status, onButton string
	}{
		{ToggleFeed, true, true, "toggled", "Stop the feed (Ctrl+Alt+C)"},
		{ToggleMarkup, true, false, "marked", "Show the markup on the feed"},
		{ToggleMarkup, true, true, "marked", "Hide the markup from the feed"},
		{ToggleFeed, false, false, "toggled", "Start the feed (Ctrl+Alt+C)"},
	} {
		if s := do(tt.c); live != tt.live || markup != tt.markup || s != tt.status {
			t.Errorf("pressing %v: live %v, markup %v, %q", tt.c, live, markup, s)
		}
		if s := e.label(tt.c); s != tt.onButton {
			t.Errorf("then its label is %q, want %q", s, tt.onButton)
		}
	}
	e.msg = ""
	if !bytes.Equal(at.Pix, e.Bar().Pix) {
		t.Error("off again, the bar looks different")
	}
}

package markup

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math/rand/v2"
	"os"
	"testing"
)

// picture is a w×h picture with no two neighbouring pixels alike.
func picture(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, color.RGBA{uint8(x * 7), uint8(y * 11), uint8((x ^ y) * 5), 0xff})
		}
	}
	return img
}

func pt(x, y int) image.Point { return image.Pt(x, y) }

func numbers(d *Doc) (ns []int) {
	for _, it := range Items(d.Marks()) {
		if it.Kind == Number {
			ns = append(ns, it.N)
		}
	}
	return ns
}

func TestNumbersCountUpAndCloseGaps(t *testing.T) {
	d := New(picture(200, 200))
	for i := range 3 {
		d.Add(Mark{Kind: Number, From: pt(20+50*i, 50)})
		d.Add(Mark{Kind: Box, From: pt(5, 5), To: pt(50, 50)})
	}
	d.Delete(2) // number 2
	items := Items(d.Marks())
	last := items[len(items)-2]
	if last.Kind != Number || last.N != 2 || last.From.X != 120 {
		t.Errorf("after deleting 2, the old 3 is %+v, want number 2", last)
	}
	d.Undo()
	if n := numbers(d); len(n) != 3 || n[2] != 3 {
		t.Errorf("after undo the numbers are %v", n)
	}
}

func TestUndoRedo(t *testing.T) {
	d := New(picture(100, 100))
	if d.Undo() || d.Redo() {
		t.Error("undo or redo with nothing done")
	}
	before := d.Picture()
	d.Add(Mark{Kind: Box, From: pt(10, 10), To: pt(60, 60)})
	d.Replace(0, d.Marks()[0].Moved(pt(5, 5)))
	moved := d.Picture()
	d.Undo()
	if m := d.Marks()[0]; m.From != pt(10, 10) {
		t.Errorf("undoing a move left it at %v", m.From)
	}
	d.Undo()
	if !bytes.Equal(d.Picture().Pix, before.Pix) {
		t.Error("undoing everything doesn't give the original picture back")
	}
	d.Redo()
	d.Redo()
	if !bytes.Equal(d.Picture().Pix, moved.Pix) {
		t.Error("redo doesn't give the marked picture back")
	}
	d.Undo()
	d.Add(Mark{Kind: Number, From: pt(20, 20)})
	if d.CanRedo() {
		t.Error("redo is still possible after a new mark")
	}
}

// TestPixelateLosesTheDetail checks what pixelating is for: inside the area
// every block is one colour, no block is finer than 14 px, and a mark drawn
// earlier isn't smeared into it.
func TestPixelateLosesTheDetail(t *testing.T) {
	for _, r := range []image.Rectangle{
		image.Rect(20, 20, 175, 48), image.Rect(3, 3, 20, 9), image.Rect(50, 50, 290, 190), image.Rect(280, 180, 320, 220),
	} {
		d := New(picture(300, 200))
		d.Add(Mark{Kind: Arrow, From: pt(0, 0), To: pt(290, 190)})
		plain := New(picture(300, 200))
		for _, x := range []*Doc{d, plain} {
			x.Add(Mark{Kind: Pixelate, From: r.Max, To: r.Min}) // dragged backwards
		}
		img := plain.Picture()
		in := r.Intersect(img.Bounds())
		run := 1
		for x := in.Min.X + 1; x < in.Max.X; x++ {
			if img.RGBAAt(x, in.Min.Y) == img.RGBAAt(x-1, in.Min.Y) {
				run++
				continue
			}
			if run < 14 {
				t.Errorf("%v: a block only %d px wide", r, run)
			}
			run = 1
		}
		if in.Dx() >= 14 && run < 14 {
			t.Errorf("%v: the last block is only %d px wide", r, run)
		}
		if out := img.RGBAAt(in.Min.X-1, in.Min.Y); out != picture(300, 200).RGBAAt(in.Min.X-1, in.Min.Y) {
			t.Errorf("%v: changed a pixel outside", r)
		}
		// The arrow is drawn over the blocks, not averaged into them.
		same := 0
		marked := d.Picture()
		for y := in.Min.Y; y < in.Max.Y; y++ {
			for x := in.Min.X; x < in.Max.X; x++ {
				if marked.RGBAAt(x, y) == img.RGBAAt(x, y) {
					same++
				}
			}
		}
		if in.Dx() > 100 && same < in.Dx()*in.Dy()/2 {
			t.Errorf("%v: an arrow across the area changed most of its blocks", r)
		}
	}
}

// Inside a black box nothing of the picture is left, whatever else is put on
// it and in whichever order. A pixelated area would show its colours.
func TestBlackoutHidesEverything(t *testing.T) {
	box := Mark{Kind: Blackout, From: pt(150, 120), To: pt(40, 30)}
	pix, high := Mark{Kind: Pixelate, From: pt(20, 20), To: pt(200, 150)}, Mark{Kind: Highlight, From: pt(20, 20), To: pt(200, 150)}
	for _, ms := range [][]Mark{{box}, {box, pix}, {pix, box}, {box, high}, {high, box}, {box, pix, high}} {
		d := New(picture(300, 200))
		for _, m := range ms {
			d.Add(m)
		}
		img := d.Picture()
		r := box.Rect()
		for y := r.Min.Y; y < r.Max.Y; y++ {
			for x := r.Min.X; x < r.Max.X; x++ {
				if c := img.RGBAAt(x, y); c != (color.RGBA{0, 0, 0, 0xff}) {
					t.Fatalf("%+v: %v is left at %d,%d", ms, c, x, y)
				}
			}
		}
		if img.RGBAAt(r.Max.X, r.Min.Y) == (color.RGBA{0, 0, 0, 0xff}) {
			t.Error("it is drawn past its edge")
		}
	}
	// The other marks go over it.
	d := New(picture(300, 200))
	d.Add(Mark{Kind: Arrow, From: pt(0, 75), To: pt(140, 75)})
	d.Add(box)
	if d.Picture().RGBAAt(60, 75) != Colours[0] {
		t.Error("an older arrow is hidden by it")
	}
}

// TestBlackoutUnderPixelate changes what is under a black box that lies over
// part of a pixelated area. Nothing else in the picture may change with it.
func TestBlackoutUnderPixelate(t *testing.T) {
	r := image.Rect(60, 50, 140, 90)
	marked := func(under color.RGBA) *image.RGBA {
		p := picture(300, 200)
		draw.Draw(p, r, image.NewUniform(under), image.Point{}, draw.Src)
		d := New(p)
		d.Add(Mark{Kind: Pixelate, From: pt(20, 20), To: pt(220, 160)})
		d.Add(Mark{Kind: Blackout, From: r.Min, To: r.Max})
		return d.Picture()
	}
	a, b := marked(color.RGBA{0xff, 0, 0, 0xff}), marked(color.RGBA{0, 0xff, 0xff, 0xff})
	if !bytes.Equal(a.Pix, b.Pix) {
		t.Error("what is under the black box shows in the blocks round it")
	}
	plain := New(picture(300, 200))
	plain.Add(Mark{Kind: Pixelate, From: pt(20, 20), To: pt(220, 160)})
	before, items := plain.Picture(), Items([]Mark{{Kind: Pixelate, From: pt(20, 20), To: pt(220, 160)}, {Kind: Blackout, From: r.Min, To: r.Max}})
	for y := range 200 {
		for x := range 300 {
			if a.RGBAAt(x, y) != before.RGBAAt(x, y) && !pt(x, y).In(items[1].Affects(items)) {
				t.Fatalf("the black box changes %d,%d, outside what it affects", x, y)
			}
		}
	}
}

func TestHighlightKeepsTextReadable(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 40, 40))
	for i := range img.Pix {
		img.Pix[i] = 0xff
	}
	img.SetRGBA(10, 10, color.RGBA{0, 0, 0, 0xff})
	d := New(img)
	d.Add(Mark{Kind: Highlight, From: pt(5, 5), To: pt(30, 30)})
	out := d.Picture()
	if c := out.RGBAAt(10, 10); c != (color.RGBA{0, 0, 0, 0xff}) {
		t.Errorf("black text became %v", c)
	}
	if c := out.RGBAAt(12, 12); c != marker {
		t.Errorf("white paper became %v, want the marker's %v", c, marker)
	}
}

func TestAt(t *testing.T) {
	d := New(picture(400, 300))
	box := d.Add(Mark{Kind: Box, From: pt(20, 20), To: pt(220, 220)})
	num := d.Add(Mark{Kind: Number, From: pt(100, 100)})
	arr := d.Add(Mark{Kind: Arrow, From: pt(300, 20), To: pt(380, 100)})
	cir := d.Add(Mark{Kind: Circle, From: pt(240, 150), To: pt(380, 280)})
	txt := d.Add(Mark{Kind: Text, From: pt(40, 200), Text: "hello"})
	pix := d.Add(Mark{Kind: Pixelate, From: pt(90, 90), To: pt(150, 150)})
	for _, tt := range []struct {
		p    image.Point
		want int
	}{
		{pt(20, 120), box}, {pt(60, 60), -1}, {pt(100, 100), num}, {pt(340, 60), arr}, {pt(300, 100), -1},
		{pt(310, 150), cir}, {pt(310, 215), -1}, {pt(50, 195), txt},
		{pt(140, 140), pix}, // and the number above it wins, though it is older
	} {
		if got := d.At(tt.p); got != tt.want {
			t.Errorf("At(%v) = %d, want %d", tt.p, got, tt.want)
		}
	}
}

// TestRenderInParts is what the editor relies on to repaint only what changed:
// a part rendered alone is that part of the whole, and no mark draws outside
// Paints.
func TestRenderInParts(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	at := func() image.Point { return pt(rng.IntN(340)-20, rng.IntN(240)-20) }
	for range 300 {
		d := New(picture(300, 200))
		for range 1 + rng.IntN(6) {
			d.Add(Mark{Kind: Kind(rng.IntN(int(Blackout) + 1)), From: at(), To: at(), Colour: rng.IntN(4), Text: "Wjgé 1"})
		}
		whole := d.Picture()
		a, b := at(), at()
		part := image.Rectangle{Min: a, Max: b}.Canon().Intersect(d.Bounds())
		got := image.NewRGBA(d.Bounds())
		d.Render(got.SubImage(part).(*image.RGBA), Items(d.Marks()))
		for y := part.Min.Y; y < part.Max.Y; y++ {
			for x := part.Min.X; x < part.Max.X; x++ {
				if got.RGBAAt(x, y) != whole.RGBAAt(x, y) {
					t.Fatalf("part %v differs from the whole at %d,%d with %+v", part, x, y, d.Marks())
				}
			}
		}
		one := New(picture(300, 200))
		m := d.Marks()[0]
		one.Add(m)
		img, base := one.Picture(), picture(300, 200)
		for y := range 200 {
			for x := range 300 {
				if !pt(x, y).In(m.Paints()) && img.RGBAAt(x, y) != base.RGBAAt(x, y) {
					t.Fatalf("%+v draws at %d,%d, outside %v", m, x, y, m.Paints())
				}
			}
		}
	}
}

// TestSample writes every kind of mark to $MARKUP_SAMPLE to look at.
func TestSample(t *testing.T) {
	path := os.Getenv("MARKUP_SAMPLE")
	if path == "" {
		t.Skip("set MARKUP_SAMPLE to a file name")
	}
	img := image.NewRGBA(image.Rect(0, 0, 640, 300))
	for i := range img.Pix {
		img.Pix[i] = 0xff
		if i/4%640 > 420 && i%4 < 3 {
			img.Pix[i] = 0x33
		}
	}
	text(img, "pat@example.com", pt(30, 60), 15, dark, false)
	text(img, "Count twice, box was open", pt(30, 110), 15, dark, false)
	d := New(img)
	for _, m := range []Mark{
		{Kind: Pixelate, From: pt(24, 42), To: pt(170, 68)}, {Kind: Highlight, From: pt(24, 92), To: pt(240, 118)},
		{Kind: Box, From: pt(270, 30), To: pt(390, 110)}, {Kind: Circle, From: pt(440, 30), To: pt(600, 110), Colour: 1},
		{Kind: Arrow, From: pt(60, 250), To: pt(200, 160)}, {Kind: Arrow, From: pt(600, 250), To: pt(450, 150), Colour: 2},
		{Kind: Arrow, From: pt(250, 160), To: pt(262, 160)}, {Kind: Box, From: pt(300, 140), To: pt(410, 200), Colour: 3},
		{Kind: Text, From: pt(220, 250), Text: "then press this (é, ß, €)"}, {Kind: Text, From: pt(450, 280), Text: "on dark", Colour: 3},
		{Kind: Number, From: pt(270, 30)}, {Kind: Number, From: pt(440, 70)},
		{Kind: Line, From: pt(20, 134), To: pt(240, 134)}, {Kind: Line, From: pt(440, 130), To: pt(610, 130), Colour: 2}, {Kind: Blackout, From: pt(30, 190), To: pt(130, 215)},
	} {
		d.Add(m)
	}
	for range 9 {
		d.Add(Mark{Kind: Number, From: pt(530, 200)})
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, d.Picture()); err != nil {
		t.Fatal(err)
	}
}

func BenchmarkFullScreen(b *testing.B) {
	d := New(picture(2560, 1440))
	d.Add(Mark{Kind: Circle, From: pt(10, 10), To: pt(2500, 1400)})
	d.Add(Mark{Kind: Arrow, From: pt(10, 10), To: pt(2500, 1400)})
	dst := image.NewRGBA(d.Bounds())
	for b.Loop() {
		d.Render(dst, Items(d.Marks()))
	}
}

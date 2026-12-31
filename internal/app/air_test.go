package app

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"testing"
)

// aired is what the camera shows of an onAir.
type aired struct {
	*toCamera
	copy airedCopy
}

func (o *onAir) draw(a *aired) bool {
	p := o.latest(&a.copy)
	if p != nil {
		a.render(p)
	}
	return p != nil
}

func TestOnAir(t *testing.T) {
	const w, h = 320, 180 // four camera pixels to each
	pic := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(pic, pic.Bounds(), image.NewUniform(color.RGBA{0xe0, 0xe0, 0xe0, 0xff}), image.Point{}, draw.Src)
	secret := image.Rect(100, 60, 140, 90)
	draw.Draw(pic, secret, image.NewUniform(color.Black), image.Point{}, draw.Src)
	luma := func(a *aired, x, y int) byte { return a.out.Buf[y*4*OutW+x*4] }

	var o onAir
	a := &aired{toCamera: newToCamera("")}
	if o.draw(a) {
		t.Fatal("drew a picture before there was one")
	}
	o.set(pic, pic.Bounds())
	if !o.draw(a) || luma(a, 120, 75) > 30 || luma(a, 10, 10) < 180 {
		t.Fatalf("the picture isn't there: %d and %d", luma(a, 120, 75), luma(a, 10, 10))
	}

	// Off the air it is gone at once, so nothing can show what has been hidden
	// since, however soon the camera asks.
	o.set(nil, image.Rectangle{})
	if o.draw(a) {
		t.Error("it is still there after being taken off")
	}
	draw.Draw(pic, secret, image.NewUniform(color.RGBA{0xe0, 0xe0, 0xe0, 0xff}), image.Point{}, draw.Src)
	o.set(pic, image.Rect(0, 0, 5, 5)) // the first is taken whole, whatever has changed
	if !o.draw(a) || luma(a, 120, 75) < 180 {
		t.Errorf("back on, it shows what was hidden: %d", luma(a, 120, 75))
	}

	// Only what has changed is taken in, and colours keep their order.
	draw.Draw(pic, secret, image.NewUniform(color.RGBA{0xff, 0, 0, 0xff}), image.Point{}, draw.Src)
	o.set(pic, secret)
	o.draw(a)
	part := bytes.Clone(a.out.Buf)
	b := &aired{toCamera: newToCamera("")}
	var whole onAir
	whole.set(pic, pic.Bounds())
	whole.draw(b)
	if !bytes.Equal(part, b.out.Buf) {
		t.Error("a change taken in by itself differs from the whole picture")
	}
	if v := a.out.Buf[OutW*OutH*5/4+(75*4/2)*(OutW/2)+120*4/2]; v < 200 {
		t.Errorf("red has V %d", v)
	}
}

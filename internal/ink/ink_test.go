package ink

import (
	"bytes"
	"image"
	"image/color"
	"testing"
)

// A kept mask must draw what a new one would, and the store must not grow
// without end.
func TestKeptMasks(t *testing.T) {
	red := color.RGBA{0xff, 0, 0, 0xff}
	draw := func(i int) []byte {
		img := image.NewRGBA(image.Rect(0, 0, 900, 700))
		s := Ring(450.25, 350, 400-float64(i)/3, 300, 4)
		s.Fill(img, red)
		return img.Pix
	}
	first := draw(0)
	if len(kept.masks) == 0 {
		t.Fatal("a large shape's mask wasn't kept")
	}
	if !bytes.Equal(first, draw(0)) {
		t.Error("the second drawing differs")
	}
	if bytes.Equal(first, draw(1)) {
		t.Error("a different shape used the same mask")
	}
	for i := range 300 {
		draw(i)
	}
	size := 0
	for _, k := range kept.masks {
		size += len(k.mask.Pix)
	}
	if size != kept.size || size > keepMost {
		t.Errorf("%d bytes are kept, counted as %d", size, kept.size)
	}
	if !bytes.Equal(first, draw(0)) {
		t.Error("drawing it again after it was dropped differs")
	}
}

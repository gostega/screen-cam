package draw

import (
	"image"
	"image/color"

	"github.com/gostega/screen-cam/internal/ink"
)

// Feed is what a call can see, as the lamp outside the frame says it (live feed
// review F1, F2).
type Feed int

const (
	NoFeed     Feed = iota // no lamp
	FeedOff                // the off card
	FeedLive               // whatever is in the frame
	FeedPaused             // the last picture, while the frame is annotated
	FeedMarkup             // the picture being annotated, with its marks
)

func (f Feed) String() string {
	return [...]string{"", "Feed off", "Live", "Paused", "Live. Markup showing."}[f]
}

// Blinks is whether the lamp blinks: the call sees the screen or the marks.
func (f Feed) Blinks() bool { return f == FeedLive || f == FeedMarkup }

// FeedNow is what a call sees while the frame is annotated.
func FeedNow(live, markup bool) Feed {
	switch {
	case !live:
		return FeedOff
	case markup:
		return FeedMarkup
	}
	return FeedPaused
}

const lampText = 25 // where the words start, after the lamp itself

// LampSize is the size of a lamp that says text.
func LampSize(text string) (w, h int) {
	w, h = TextSize(text, 1)
	return lampText + w + 8, h + 8
}

// Lamp is the lamp beside text, on the hint bar's dark background. lit is
// false for the dark half of a blink.
func Lamp(f Feed, text string, lit bool) *image.RGBA {
	w, h := LampSize(text)
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	fill(img, HintBG)
	words := Text(text, 1, 0, white, HintBG)
	for y := range words.Bounds().Dy() {
		copy(img.Pix[img.PixOffset(lampText, 4+y):], words.Pix[words.PixOffset(0, y):words.PixOffset(0, y)+words.Stride])
	}
	const cx, cy = 12.5, 10.5
	disc := func(r float64, c color.Color) {
		var s ink.Shape
		s.Add(ink.Ellipse(cx, cy, r, r))
		s.Fill(img, c)
	}
	switch {
	case f == FeedOff:
		s := ink.Ring(cx, cy, 4.5, 4.5, 2)
		s.Fill(img, grey)
	case f == FeedPaused:
		disc(5.5, color.RGBA{0xff, 0xb0, 0x20, 0xff})
	case lit:
		disc(5.5, color.RGBA{0xff, 0x3b, 0x2b, 0xff})
	default:
		disc(5.5, color.RGBA{0x5d, 0x2a, 0x26, 0xff})
	}
	return img
}

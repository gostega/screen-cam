package draw

import (
	"image/color"
	"testing"
)

func TestLamp(t *testing.T) {
	seen := map[color.RGBA]string{}
	for _, tt := range []struct {
		name string
		f    Feed
		lit  bool
	}{{"off", FeedOff, true}, {"live", FeedLive, true}, {"live, dark", FeedLive, false}, {"paused", FeedPaused, true}} {
		img := Lamp(tt.f, tt.f.String(), tt.lit)
		if w, h := LampSize(tt.f.String()); img.Bounds().Dx() != w || img.Bounds().Dy() != h {
			t.Errorf("%s: %v, LampSize says %dx%d", tt.name, img.Bounds(), w, h)
		}
		c := img.RGBAAt(12, 10)
		if other, ok := seen[c]; ok {
			t.Errorf("%s looks the same as %s", tt.name, other)
		}
		seen[c] = tt.name
	}
	if Lamp(FeedOff, "x", true).RGBAAt(12, 10) != HintBG || Lamp(FeedOff, "x", true).RGBAAt(12, 6) == HintBG {
		t.Error("off isn't an empty ring")
	}
	for _, tt := range []struct {
		live, markup bool
		want         string
	}{{false, false, "Feed off"}, {false, true, "Feed off"}, {true, false, "Paused"}, {true, true, "Live. Markup showing."}} {
		if got := FeedNow(tt.live, tt.markup).String(); got != tt.want {
			t.Errorf("live %v, markup %v: %q", tt.live, tt.markup, got)
		}
	}
}

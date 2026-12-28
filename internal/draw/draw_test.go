package draw

import (
	"bytes"
	"image/color"
	"image/png"
	"strings"
	"testing"
)

func TestTrayIconsDiffer(t *testing.T) {
	off, live := TrayIcon(false), TrayIcon(true)
	for _, b := range [][]byte{off, live} {
		img, err := png.Decode(bytes.NewReader(b))
		if err != nil || img.Bounds().Dx() != 32 {
			t.Fatalf("icon: %v %v", err, img)
		}
	}
	if bytes.Equal(off, live) {
		t.Error("live icon looks the same as the idle one")
	}
	img, _ := png.Decode(bytes.NewReader(live))
	if r, g, _, _ := img.At(25, 6).RGBA(); r>>8 != 0xff || g>>8 != 0x4a {
		t.Errorf("live dot not red at its centre")
	}
}

func TestOffCardHasTextOnBackground(t *testing.T) {
	img := OffCard(1280, 720, "Ctrl+Alt+C")
	if img.Bounds().Dx() != 1280 || img.Bounds().Dy() != 720 {
		t.Fatal("wrong size")
	}
	bg := img.At(5, 5)
	other := 0
	for x := 300; x < 980; x++ {
		if img.At(x, 720/2-55) != bg {
			other++
		}
	}
	if other == 0 {
		t.Error("no text drawn across the middle of the card")
	}
}

func TestTagSize(t *testing.T) {
	tag := Tag("640×480 · Single label")
	w, h := TextSize("640×480 · Single label", 1)
	if tag.Bounds().Dx() != w+8 || tag.Bounds().Dy() != h+8 {
		t.Errorf("tag %v for text %dx%d", tag.Bounds(), w, h)
	}
}

func TestHintBarKeysWhiteLabelsGrey(t *testing.T) {
	hs := []Hint{{"Ctrl+Alt+F", "pin & resize"}, {"Ctrl+Alt+X", "screenshot"}}
	img := HintBar(hs)
	if img.Bounds().Dx() != HintBarWidth(hs) {
		t.Fatalf("width %d, HintBarWidth %d", img.Bounds().Dx(), HintBarWidth(hs))
	}
	count := func(x0, x1 int, c color.RGBA) int {
		n := 0
		for y := 0; y < img.Bounds().Dy(); y++ {
			for x := x0; x < x1; x++ {
				if img.RGBAAt(x, y) == c {
					n++
				}
			}
		}
		return n
	}
	kw, _ := TextSize("Ctrl+Alt+F", 1)
	if count(4, 4+kw, white) == 0 || count(4, 4+kw, grey) != 0 {
		t.Fatal("first key not drawn in white")
	}
	lw, _ := TextSize("Ctrl+Alt+F pin & resize", 1)
	if count(4+kw+7, 4+lw, grey) == 0 || count(4+kw+7, 4+lw, white) != 0 {
		t.Fatal("first label not drawn in grey")
	}
	sw, _ := TextSize("Ctrl+Alt+F pin & resize | ", 1)
	if count(4+sw, 4+sw+kw, white) == 0 {
		t.Fatal("second key not drawn in white")
	}
}

func TestPanel(t *testing.T) {
	rows := []Row{{Key: "Ctrl+Alt+<number> presets:", Head: true}, {Key: "1:", Label: "Phone"}, {Key: "2:", Label: "Label", Active: true}, {}, {Key: "H:", Label: "help"}}
	img := Panel(rows)
	w, h := PanelSize(rows)
	if img.Bounds().Dx() != w || img.Bounds().Dy() != h || w != 26*7+2*rowPad || h != 8+4*rowH+rowGap {
		t.Fatalf("drawn %v, size %dx%d", img.Bounds(), w, h)
	}
	has := func(row int, c color.RGBA) bool {
		for y := 4 + row*rowH; y < 4+(row+1)*rowH; y++ {
			for x := 0; x < w; x++ {
				if img.RGBAAt(x, y) == c {
					return true
				}
			}
		}
		return false
	}
	if !has(0, headGrey) || has(0, white) {
		t.Error("the heading isn't dim")
	}
	if !has(1, white) || !has(1, grey) || has(1, activeBG) {
		t.Error("a line needs a white key and a grey label")
	}
	if !has(2, activeBG) || has(2, grey) {
		t.Error("the preset in use isn't highlighted")
	}
	// One long name must not make the panel wider than a side can hold.
	long := []Row{{Key: "1:", Label: strings.Repeat("é", 300)}}
	if w, _ := PanelSize(long); w != rowMax*7+2*rowPad || Panel(long).Bounds().Dx() != w {
		t.Errorf("a 300-character name makes the panel %d wide", w)
	}
}

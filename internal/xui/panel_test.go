package xui

import (
	"testing"

	"github.com/gostega/screen-cam/internal/viewport"
)

func TestPanelSpot(t *testing.T) {
	const w, h, sw, sh = 215, 278, 2560, 1440
	tests := []struct {
		name   string
		r      viewport.Rect
		others [][4]int
		left   bool
		x, y   int
		onLeft bool
		ok     bool
	}{
		{name: "right of the frame, level with it", r: viewport.Rect{X: 500, Y: 400, W: 640, H: 480}, x: 1143, y: 397, ok: true},
		{name: "no room on the right", r: viewport.Rect{X: 1900, Y: 400, W: 640, H: 480}, x: 1682, y: 397, onLeft: true, ok: true},
		{name: "stays on the left while it fits", r: viewport.Rect{X: 500, Y: 400, W: 640, H: 480}, left: true, x: 282, y: 397, onLeft: true, ok: true},
		{name: "back to the right when the left is full", r: viewport.Rect{X: 100, Y: 400, W: 640, H: 480}, left: true, x: 743, y: 397, ok: true},
		{name: "slides up at the bottom", r: viewport.Rect{X: 500, Y: 1300, W: 160, H: 120}, x: 663, y: 1162, ok: true},
		{name: "top of the screen", r: viewport.Rect{X: 500, Y: 0, W: 640, H: 480}, x: 1143, y: 0, ok: true},
		{name: "no room on either side", r: viewport.Rect{X: 200, Y: 400, W: 2200, H: 480}},
		// A hint bar wider than a small frame, and a tag above one that the
		// panel has slid up beside.
		{name: "clear of a wide hint bar", r: viewport.Rect{X: 500, Y: 400, W: 40, H: 40}, others: [][4]int{{497, 443, 169, 21}}, x: 666, y: 397, ok: true},
		{name: "clear of the tag when it slides up", r: viewport.Rect{X: 500, Y: 1380, W: 40, H: 40}, others: [][4]int{{497, 1356, 141, 21}}, x: 638, y: 1162, ok: true},
		{name: "a tag above it is not in the way", r: viewport.Rect{X: 500, Y: 400, W: 40, H: 40}, others: [][4]int{{497, 376, 141, 21}}, x: 543, y: 397, ok: true},
	}
	for _, tt := range tests {
		x, y, l, ok := panelSpot(tt.r, border, w, h, tt.others, tt.left, sw, sh)
		if ok != tt.ok || ok && (x != tt.x || y != tt.y || l != tt.onLeft) {
			t.Errorf("%s: %d,%d left=%v ok=%v, want %d,%d %v %v", tt.name, x, y, l, ok, tt.x, tt.y, tt.onLeft, tt.ok)
		}
		if ok && x < tt.r.X+tt.r.W && x+w > tt.r.X {
			t.Errorf("%s: overlaps the frame", tt.name)
		}
	}
	if _, _, _, ok := panelSpot(viewport.Rect{X: 5, Y: 5, W: 50, H: 50}, border, w, 800, nil, false, 1280, 720); ok {
		t.Error("a panel taller than the screen was placed")
	}
}

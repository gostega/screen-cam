package xui

import (
	"testing"

	"github.com/gostega/screen-cam/internal/viewport"
)

func TestPresetSpot(t *testing.T) {
	const w, h, sw, sh = 456, 21, 2560, 1440
	tests := []struct {
		name   string
		r      viewport.Rect
		gap    int
		others [][4]int
		x, y   int
		ok     bool
	}{
		{name: "above, right edges level", r: viewport.Rect{X: 500, Y: 400, W: 640, H: 480}, gap: border, x: 687, y: 376, ok: true},
		{name: "above the handles when pinned", r: viewport.Rect{X: 500, Y: 400, W: 640, H: 480}, gap: handleS, x: 687, y: 364, ok: true},
		{name: "beside a short tag", r: viewport.Rect{X: 500, Y: 400, W: 640, H: 480}, gap: border, others: [][4]int{{497, 376, 141, 21}}, x: 687, y: 376, ok: true},
		{name: "over a long tag", r: viewport.Rect{X: 500, Y: 400, W: 640, H: 480}, gap: border, others: [][4]int{{497, 376, 200, 21}}, x: 687, y: 355, ok: true},
		{name: "over the hint bar at the bottom of the screen", r: viewport.Rect{X: 500, Y: 950, W: 640, H: 480}, gap: border, others: [][4]int{{645, 926, 498, 21}}, x: 687, y: 905, ok: true},
		{name: "over both, stacked", r: viewport.Rect{X: 500, Y: 950, W: 640, H: 480}, gap: border, others: [][4]int{{645, 905, 498, 21}, {497, 926, 200, 21}}, x: 687, y: 884, ok: true},
		{name: "below at the top, under the hint bar", r: viewport.Rect{X: 500, Y: 0, W: 640, H: 480}, gap: border, others: [][4]int{{497, 483, 498, 21}}, x: 687, y: 504, ok: true},
		{name: "wider than a frame by the left edge", r: viewport.Rect{X: 10, Y: 400, W: 160, H: 153}, gap: border, x: 0, y: 376, ok: true},
		{name: "a frame as tall as the screen", r: viewport.Rect{X: 500, Y: 0, W: 640, H: 1440}, gap: border},
	}
	for _, tt := range tests {
		x, y, ok := presetSpot(tt.r, tt.gap, 0, w, h, tt.others, sw, sh)
		if ok != tt.ok || ok && (x != tt.x || y != tt.y) {
			t.Errorf("%s: %d,%d %v, want %d,%d %v", tt.name, x, y, ok, tt.x, tt.y, tt.ok)
		}
		if ok && y < tt.r.Y+tt.r.H && y+h > tt.r.Y {
			t.Errorf("%s: level with the frame, so it could be inside", tt.name)
		}
	}
}

func TestPresetText(t *testing.T) {
	items := []string{"1: Phone screen", "2: Single label", "3: Label sheet row"}
	for width, want := range map[int]string{
		646: "Ctrl+Alt+ 1: Phone screen | 2: Single label | 3: Label sheet row",
		456: "Ctrl+Alt+ 1: Phone screen | 2: Single label | 3: Label sheet row",
		455: "Ctrl+Alt+ 1: Phone screen | 2: Single label",
		10:  "Ctrl+Alt+ 1: Phone screen",
	} {
		if got := presetText("Ctrl+Alt+", items, width); got != want {
			t.Errorf("width %d: %q", width, got)
		}
	}
}

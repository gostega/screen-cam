package app

import (
	"fmt"
	"os"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"

	"github.com/gostega/screen-cam/internal/capture"
	"github.com/gostega/screen-cam/internal/config"
	"github.com/gostega/screen-cam/internal/draw"
	"github.com/gostega/screen-cam/internal/xui"
)

// lines is rows as text: headings in brackets, the active preset starred.
func lines(rows []draw.Row) string {
	var b strings.Builder
	for _, r := range rows {
		switch {
		case r == (draw.Row{}):
		case r.Head:
			fmt.Fprintf(&b, "[%s]", r.Key)
		case r.Active:
			fmt.Fprintf(&b, "*%s %s", r.Key, r.Label)
		default:
			fmt.Fprintf(&b, "%s %s", r.Key, r.Label)
		}
		b.WriteString("\n")
	}
	return b.String()
}

func TestPresetItems(t *testing.T) {
	c, ps := config.Default(), config.DefaultPresets()
	held, items := presetItems(c, ps)
	if held != "Ctrl+Alt+" || !reflect.DeepEqual(items, []string{"1: Phone screen", "2: Single label", "3: Label sheet row"}) {
		t.Errorf("defaults: %q %q", held, items)
	}
	// Only nine have a key, and a long name is cut.
	ps = make([]config.Preset, 12)
	ps[0].Name = strings.Repeat("é", 100)
	_, items = presetItems(c, ps)
	if len(items) != 9 || len([]rune(items[0])) != 43 {
		t.Errorf("12 presets make %d items, the first %d characters", len(items), len([]rune(items[0])))
	}
	if rows := presetRows(c, ps, -1); len(rows) != 10 {
		t.Errorf("12 presets make %d rows", len(rows))
	}
}

func TestListRows(t *testing.T) {
	c, ps := config.Default(), config.DefaultPresets()[:1]
	want := "[Ctrl+Alt+<number> presets:]\n1: Phone screen\n\n" +
		"[Ctrl+Alt+<key>:]\nC: stop camera\nF: pin & resize\nX: screenshot\nE: annotate\nS: save preset\nA: aspect\n=: bigger\n-: smaller\nscroll: bigger / smaller\nH: hide this list\n\n" +
		"Ctrl+Shift+Space: select area\n"
	if got := lines(listRows(c, ps, -1, true, false)); got != want {
		t.Errorf("defaults:\n%s", got)
	}
	// Edited keys move between groups, whatever case they are typed in, and a
	// shortcut switched off goes.
	c.Shortcuts.Toggle = "ctrl+shift+c"
	c.Shortcuts.Save = ""
	c.Shortcuts.Pin = "Super+F5"
	want = "[ctrl+shift+<key>:]\nc: start camera\nSpace: select area\n\n" +
		"[Ctrl+Alt+<key>:]\nX: screenshot\nE: annotate\nA: aspect\n=: bigger\n-: smaller\nscroll: bigger / smaller\nH: hide this list\n\n" +
		"Super+F5: follow mouse\n"
	if got := lines(listRows(c, nil, -1, false, true)); got != want {
		t.Errorf("edited:\n%s", got)
	}
}

// Every shortcut in the config must be in the list, or adding one leaves the
// list incomplete without anything failing.
func TestListHasEveryShortcut(t *testing.T) {
	in := map[string]bool{}
	for _, n := range listOrder {
		in[n] = true
	}
	for n := range config.Default().Shortcuts.ByName() {
		if !in[n] {
			t.Errorf("%q is not in listOrder", n)
		}
	}
	if want := len(config.Default().Shortcuts.ByName()) + 1; len(listOrder) != want { // and scroll
		t.Errorf("listOrder has %d names, want %d", len(listOrder), want)
	}
	if !reflect.DeepEqual(config.Default().Hints, []string{"pin", "screenshot", "list"}) {
		t.Error("default hints changed")
	}
}

// watcher stands in for the camera device and looks for overlays in what it
// is given. The test screen is light, so the panel is the only dark thing in
// the middle of the picture; the outline is the only red one.
type watcher struct{ frames, panel, outline atomic.Int64 }

func (w *watcher) Write(b []byte) error {
	const x0, x1 = 170, 1110 // a 4:3 frame in a 16:9 picture has bars outside this
	dark, red := 0, 0
	for y := 4; y < OutH-4; y += 2 {
		for x := x0; x < x1; x += 2 {
			if b[y*OutW+x] < 80 {
				dark++
			}
			if b[OutW*OutH*5/4+(y/2)*(OutW/2)+x/2] > 180 {
				red++
			}
		}
	}
	w.frames.Add(1)
	if dark > 100 {
		w.panel.Add(1)
	}
	if red > 100 {
		w.outline.Add(1)
	}
	return nil
}

// TestPanelNeverReachesTheCamera runs the real camera loop while the frame
// starts, moves and stops, towards the panel. It only means something with a
// compositor running, because without one the screen is never out of date:
// scripts/e2e.sh runs it under two of them. PANEL_TEST_COMPOSITOR says one is.
func TestPanelNeverReachesTheCamera(t *testing.T) {
	d := os.Getenv("SCREEN_CAM_TEST_DISPLAY")
	if d == "" || d != os.Getenv("DISPLAY") || os.Getenv("PANEL_TEST_COMPOSITOR") == "" {
		t.Skip("needs a throwaway display with a compositor")
	}
	c, err := xgb.NewConn()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	s := xproto.Setup(c).DefaultScreen(c)
	win, _ := xproto.NewWindowId(c)
	xproto.CreateWindow(c, s.RootDepth, win, s.Root, 0, 0, s.WidthInPixels, s.HeightInPixels, 0,
		xproto.WindowClassInputOutput, s.RootVisual, xproto.CwBackPixel|xproto.CwOverrideRedirect, []uint32{0xe0e0e0, 1})
	xproto.MapWindow(c, win)
	warp := func(x, y int) {
		xproto.WarpPointer(c, 0, s.Root, 0, 0, 0, 0, int16(x), int16(y))
		c.Sync()
	}
	x, err := capture.Connect()
	if err != nil {
		t.Fatal(err)
	}
	a := &App{conf: config.Default(), presets: config.DefaultPresets(), active: 1, w: 640, h: 480, live: true}
	a.conf.ShowList = true
	if a.ui, err = xui.New(xui.Events{}); err != nil {
		t.Fatal(err)
	}
	a.screenW, a.screenH = a.ui.ScreenSize()
	a.ui.SetOutline(true)
	go a.ui.Run()
	a.updatePanel()
	warp(500, 600)
	time.Sleep(time.Second)

	w, stop := &watcher{}, make(chan struct{})
	go a.runCamera(w, x, stop)
	seen := 0
	for start := range 24 {
		px := 500 + start*20
		warp(px, 600)
		time.Sleep(450 * time.Millisecond) // the panel is back
		if g, err := x.Grab(x.Root(), px+320+20, 600-240+8, 1, 1); err == nil && g[0] < 0x80 {
			seen++
		}
		for range 8 { // 25 px every 16 ms, a brisk hand
			px += 25
			warp(px, 600)
			time.Sleep(16 * time.Millisecond)
		}
	}
	close(stop)
	time.Sleep(50 * time.Millisecond)
	a.ui.Close()
	t.Logf("%d frames, panel in %d, outline in %d; panel on screen at rest %d of 24",
		w.frames.Load(), w.panel.Load(), w.outline.Load(), seen)
	if n := w.panel.Load(); n > 0 {
		t.Errorf("the panel is in %d camera pictures", n)
	}
	if seen < 20 {
		t.Errorf("the panel was only on screen for %d of 24 stops, so this proves little", seen)
	}
}

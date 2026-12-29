package app

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/gostega/screen-cam/internal/capture"
	"github.com/gostega/screen-cam/internal/config"
	"github.com/gostega/screen-cam/internal/viewport"
	"github.com/gostega/screen-cam/internal/xui"
)

// TestFrameGoesAfterSelecting draws an area with the camera off, with the
// list of shortcuts in each state it can be in. The frame must go by itself
// after the automatic screenshot. It needs a display of its own but no camera.
func TestFrameGoesAfterSelecting(t *testing.T) {
	d := os.Getenv("SCREEN_CAM_TEST_DISPLAY")
	if d == "" || d != os.Getenv("DISPLAY") {
		t.Skip("needs SCREEN_CAM_TEST_DISPLAY=$DISPLAY on a throwaway display")
	}
	area := viewport.Rect{X: 300, Y: 200, W: 600, H: 400}
	for _, tt := range []struct {
		name          string
		before, after func(a *App)
		wantList      bool
	}{
		{name: "list never used"},
		{name: "list setting left on", before: func(a *App) { a.conf.ShowList = true }, wantList: true},
		{name: "list on screen when drawing starts", before: (*App).toggleList, wantList: true},
		{name: "list key pressed to hide it before the frame goes",
			before: func(a *App) { a.conf.ShowList = true }, after: (*App).toggleList},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			a := &App{conf: config.Default(), presets: config.DefaultPresets(), active: 1, w: 640, h: 480,
				configPath: filepath.Join(t.TempDir(), "config.json")}
			var err error
			if a.ui, err = xui.New(xui.Events{}); err != nil {
				t.Fatal(err)
			}
			defer a.ui.Close()
			a.screenW, a.screenH = a.ui.ScreenSize()
			a.ui.SetOutline(true)
			go a.ui.Run()
			if tt.before != nil {
				tt.before(a)
			}
			a.ui.Move(area)
			a.onSelected(area, true)
			time.Sleep(time.Second)
			if a.ui.Shown() != area {
				t.Fatalf("a second later the frame is at %v, want %v", a.ui.Shown(), area)
			}
			if tt.after != nil {
				tt.after(a)
			}
			time.Sleep(2500 * time.Millisecond)
			if r := a.ui.Shown(); r.W > 0 {
				t.Errorf("the frame is still up at %v", r)
			}
			if a.cfg().ShowList != tt.wantList {
				t.Errorf("the list setting is %v, want %v", !tt.wantList, tt.wantList)
			}
		})
	}
}

// TestNoPresetsOnADrawnFrame looks at the display itself for the presets above
// the frame, before and after an area is drawn, and for what brings them back.
func TestNoPresetsOnADrawnFrame(t *testing.T) {
	d := os.Getenv("SCREEN_CAM_TEST_DISPLAY")
	if d == "" || d != os.Getenv("DISPLAY") {
		t.Skip("needs SCREEN_CAM_TEST_DISPLAY=$DISPLAY on a throwaway display")
	}
	a := &App{conf: config.Default(), presets: config.DefaultPresets(), active: 1, w: 640, h: 480,
		live: true, pinned: true, rect: viewport.Rect{X: 900, Y: 600, W: 640, H: 480},
		configPath: filepath.Join(t.TempDir(), "config.json")}
	var err error
	if a.ui, err = xui.New(xui.Events{}); err != nil {
		t.Fatal(err)
	}
	defer a.ui.Close()
	x, err := capture.Connect()
	if err != nil {
		t.Fatal(err)
	}
	defer x.Close()
	a.screenW, a.screenH = a.ui.ScreenSize()
	a.conf.ScreenshotOnSelect = false // its tag would be up there too
	a.ui.SetOutline(true)
	a.ui.SetPinned(true)
	go a.ui.Run()
	a.ui.Move(a.rect)
	a.refresh()

	// The bar ends level with the frame's right edge, above the handles. The
	// tag starts at the left and is shorter than any frame here.
	onScreen := func() bool {
		t.Helper()
		// A round trip on the overlay's own connection: x could otherwise
		// look before the server has got to what the overlay asked for.
		if _, _, err := a.ui.Pointer(); err != nil {
			t.Fatal(err)
		}
		r := a.ui.Shown()
		img, err := x.Grab(x.Root(), r.X+r.W-2, r.Y-60, 1, 40)
		if err != nil {
			t.Fatal(err)
		}
		got := false
		for i := 0; i < len(img); i += 4 {
			got = got || img[i+2] == 0xff && img[i+1] == 0x4a && img[i] == 0x3a
		}
		return got
	}
	check := func(when string, want bool) {
		t.Helper()
		time.Sleep(150 * time.Millisecond)
		if got := onScreen(); got != want {
			t.Errorf("%s: presets on screen %v, want %v", when, got, want)
		}
	}
	draw := func() { a.onSelected(viewport.Rect{X: 300, Y: 200, W: 600, H: 400}, true); a.ui.Move(a.rect) }

	check("pinned with the shortcut", true)
	draw()
	check("an area drawn", false)
	a.scale(1.1)
	check("the drawn frame resized", false)
	a.selectPreset(1)
	check("a preset chosen", true)
	draw()
	a.onSelected(viewport.Rect{}, false)
	check("the next selection cancelled", false)
	a.togglePin()
	a.ui.Move(a.rect)
	check("following the mouse", true)
	draw()
	a.setPresetsShown(true)
	check("the preference turned on", true)

	// The same by editing config.json, but not by editing something else in it.
	draw()
	c := a.cfg()
	c.FPS = 15
	a.setConfig(c)
	a.refresh()
	check("another setting edited", false)
	for _, on := range []bool{false, true} {
		c.ShowPresets = on
		a.setConfig(c)
		a.refresh()
	}
	check("show_presets edited to false, then true", true)

	// Refreshes come from several goroutines at once. One that read the state
	// before a preset was chosen must not have the last word.
	stale := 0
	for i := range 300 {
		a.mu.Lock()
		a.drawn = true
		a.mu.Unlock()
		var wg sync.WaitGroup
		for range 16 {
			wg.Add(1)
			go func() { defer wg.Done(); a.updatePanel() }()
		}
		time.Sleep(time.Duration(i%30) * 10 * time.Microsecond)
		a.mu.Lock()
		a.drawn = false
		a.mu.Unlock()
		a.updatePanel()
		wg.Wait()
		if !onScreen() {
			stale++
		}
	}
	if stale > 0 {
		t.Errorf("an old refresh won %d times out of 300", stale)
	}
}

// Asking for another selection while an area is being drawn for the editor
// must not turn it into a screenshot.
func TestASecondSelectionKeepsTheFirstsPurpose(t *testing.T) {
	a := &App{selecting: true, annotateNext: true}
	a.selectArea()
	time.Sleep(50 * time.Millisecond)
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.annotateNext {
		t.Error("the area being drawn is no longer for the editor")
	}
}

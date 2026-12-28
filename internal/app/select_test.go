package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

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

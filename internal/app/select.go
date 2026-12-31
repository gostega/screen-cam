package app

import (
	"time"

	"github.com/gostega/screen-cam/internal/config"
	"github.com/gostega/screen-cam/internal/viewport"
)

// selectSettle is how long after an area is drawn before the screen is
// captured again. The outline has just moved out of the way, and a
// compositor shows that a frame or two later.
const selectSettle = 100 * time.Millisecond

// selectArea lets the user draw the frame on the screen. It works off the
// caller's goroutine: xui.Select may have to wait for a menu to close.
func (a *App) selectArea() {
	go a.startSelecting()
}

func (a *App) startSelecting() {
	a.mu.Lock()
	if a.selecting || a.dragging || a.annotating {
		if !a.selecting {
			a.annotateNext = false // else it is for the area being drawn
		}
		a.mu.Unlock()
		return
	}
	a.selecting = true
	shape := a.currentRectLocked()
	a.mu.Unlock()
	debugf("select start")
	if err := a.ui.Select(shape); err != nil {
		a.mu.Lock()
		a.selecting, a.annotateNext = false, false
		a.mu.Unlock()
		notify("Could not select an area", err.Error())
	}
}

// onSelected pins the frame to the area drawn, then takes the screenshot,
// opens the editor if that is what the area was for or every screenshot is
// annotated, or leaves the frame up for the screenshot shortcut. It doesn't
// start the camera: drawing an area to copy must not put it on a call.
// Cancelled, everything stays as it was.
func (a *App) onSelected(r viewport.Rect, ok bool) {
	a.mu.Lock()
	// The editor copies the area too.
	annotate := ok && (a.annotateNext || a.conf.ScreenshotOnSelect && a.conf.AnnotateShots)
	shoot := ok && a.conf.ScreenshotOnSelect && !annotate
	a.annotateNext = false
	if ok {
		a.rect, a.w, a.h, a.pinned, a.drawn = r, r.W, r.H, true, true
		a.active = a.matchPreset()
		a.waiting = !a.live && !shoot && !annotate
		a.annotating = annotate
		a.wentOff = false
		a.helping = false // a new frame, which goes by itself again
	}
	hide := !ok && !a.live && !a.waiting && !a.helping
	a.mu.Unlock()
	debugf("select done=%v", ok)
	if hide {
		a.ui.Hide() // a frame shown briefly when the selection began
	}
	a.refresh()
	go func() {
		time.Sleep(selectSettle)
		a.mu.Lock()
		a.selecting = false
		a.mu.Unlock()
		if shoot {
			a.shotMu.Lock()
			defer a.shotMu.Unlock()
			a.takeScreenshot(copyOnly)
		}
		if annotate {
			a.edit(r, nil)
		}
	}()
}

func (a *App) setShotOnSelect(on bool) {
	a.mu.Lock()
	a.conf.ScreenshotOnSelect = on
	c := a.conf
	a.mu.Unlock()
	if err := config.SaveConfig(a.configPath, c); err != nil {
		notify("Could not save the selection setting", err.Error())
	}
	a.refresh()
}

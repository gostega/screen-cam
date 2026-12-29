package app

import (
	"image"
	"time"

	"github.com/gostega/screen-cam/internal/edit"
	"github.com/gostega/screen-cam/internal/shot"
	"github.com/gostega/screen-cam/internal/viewport"
)

// annotate marks up the frame that is up, or an area the user draws first if
// there is none (docs/design.md §Annotating a screenshot). It never starts the
// camera.
func (a *App) annotate() {
	shown := a.ui.Shown()
	a.mu.Lock()
	if a.selecting || a.dragging || a.annotating {
		a.mu.Unlock()
		return
	}
	r := shown
	if a.live && a.rect.W > 0 {
		r = a.rect // where the camera last drew it
	}
	if r.W == 0 {
		a.annotateNext = true
		a.mu.Unlock()
		a.selectArea()
		return
	}
	a.annotating = true
	a.mu.Unlock()
	go a.editInPlace(r)
}

// editInPlace opens the editor over r and returns once it has closed. The
// caller has set a.annotating, which stops the frame moving and has the camera
// hold its last picture.
func (a *App) editInPlace(r viewport.Rect) {
	debugf("annotate start rect=%d,%d,%dx%d", r.X, r.Y, r.W, r.H)
	copied, err := a.runEditor(r)
	if err != nil {
		notify("Could not annotate", err.Error())
	}
	debugf("annotate done copied=%v", copied)
	a.ui.SetAnnotating(false)
	if copied {
		a.showTag("Copied to clipboard")
	}
	// A compositor shows the editor for a moment after it has gone.
	time.Sleep(selectSettle)
	a.mu.Lock()
	a.annotating = false
	live := a.live
	if copied {
		a.waiting = false // what the frame was left up for is done
	}
	stay := a.waiting || a.helping
	if !live && copied {
		a.hideSoonLocked()
	}
	if !live && !copied && !stay {
		a.ui.Hide() // before a.mu is let go, or it could hide the next one's frame
	}
	a.mu.Unlock()
	a.refresh()
}

func (a *App) runEditor(r viewport.Rect) (copied bool, err error) {
	img, err := a.grabForEditor(r)
	if err != nil {
		return false, err
	}
	ed := edit.NewEditor(img)
	ed.Copy = func(p *image.RGBA) (string, bool) {
		a.shotMu.Lock()
		defer a.shotMu.Unlock()
		if err := a.copyPicture(p); err != nil {
			debugf("annotate copy failed: %v", err)
			return "Not copied: " + err.Error(), false
		}
		debugf("annotate copied")
		return "Copied to clipboard", true
	}
	ed.Save = func(p *image.RGBA) (string, bool) {
		dir := shot.Dir(a.cfg().ScreenshotDir)
		png, err := shot.Encode(p)
		path := ""
		if err == nil {
			path, err = shot.Save(png, dir, time.Now())
		}
		if err != nil {
			debugf("annotate save failed: %v", err)
			return "Not saved: " + err.Error(), false
		}
		debugf("annotate saved path=%s", path)
		return "Saved to " + tildePath(path), true
	}

	// The camera may have decided on a picture just before a.annotating was
	// set. Let it finish, so the editor can't be in it.
	a.grabMu.Lock()
	a.grabMu.Unlock()
	a.ui.SetAnnotating(true)
	a.ui.Move(r)
	win, err := edit.OpenInPlace(ed, image.Pt(r.X, r.Y))
	if err != nil {
		return false, err
	}
	// The original is copied straight away (A6). It takes shotMu before the
	// editor handles any input, so it can't land on top of a later Ctrl+C.
	a.shotMu.Lock()
	go func() {
		defer a.shotMu.Unlock()
		if err := a.copyPicture(img); err != nil {
			notify("Screenshot not copied", err.Error())
		}
	}()
	return win.Run(), nil
}

// grabForEditor captures r without anything the app draws.
func (a *App) grabForEditor(r viewport.Rect) (*image.RGBA, error) {
	a.shotMu.Lock()
	defer a.shotMu.Unlock()
	x, err := a.shotConn()
	if err != nil {
		return nil, err
	}
	if s := a.ui.Shown(); s.W > 0 && s != r {
		a.ui.Move(r) // its panel may be where r is
	}
	for a.ui.PanelSettling() {
		time.Sleep(5 * time.Millisecond)
	}
	bgra, err := x.Grab(x.Root(), r.X, r.Y, r.W, r.H)
	if err != nil {
		return nil, err
	}
	return shot.Image(bgra, r.W, r.H)
}

// copyPicture puts img on the clipboard. Called with a.shotMu held.
func (a *App) copyPicture(img *image.RGBA) error {
	png, err := shot.Encode(img)
	if err != nil {
		return err
	}
	return a.toClipboard(png)
}

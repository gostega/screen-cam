package app

import (
	"image"
	"time"

	"github.com/gostega/screen-cam/internal/config"
	"github.com/gostega/screen-cam/internal/edit"
	"github.com/gostega/screen-cam/internal/shot"
	"github.com/gostega/screen-cam/internal/viewport"
)

// annotate marks up the frame that is up, or an area the user draws first if
// there is none (docs/design.md §Annotating a screenshot). It never starts the
// camera.
func (a *App) annotate() {
	shown := a.ui.Shown()
	a.grabMu.Lock() // the camera has made up its mind about a picture
	defer a.grabMu.Unlock()
	a.mu.Lock()
	if a.selecting || a.dragging || a.annotating {
		a.mu.Unlock()
		return
	}
	r := shown
	if a.live && a.rect.W > 0 {
		r = a.rect
		if !a.pinned { // following, it has moved on since, to where no call has seen
			if a.sending.W > 0 {
				r = a.sending
			} else if a.sent.W > 0 {
				r = a.sent
			}
			a.rect = r
		}
	}
	if r.W == 0 {
		a.annotateNext = true
		a.mu.Unlock()
		a.selectArea()
		return
	}
	a.annotating = true
	a.mu.Unlock()
	go a.edit(r, nil)
}

// taken is a screenshot on its way to the editor.
type taken struct {
	img  *image.RGBA
	note string // what has been done with it
}

// edit opens the editor on r, or on the screenshot s just taken there. In
// place, it returns once the editor has closed. The caller has set
// a.annotating, which stops the frame moving and has the camera hold its last
// picture.
func (a *App) edit(r viewport.Rect, s *taken) {
	debugf("annotate start rect=%d,%d,%dx%d", r.X, r.Y, r.W, r.H)
	if a.cfg().AnnotateInWindow {
		err := a.editInWindow(r, s)
		if err != nil {
			notify("Could not annotate", err.Error())
		}
		a.endAnnotating(false, err == nil)
		return
	}
	a.mu.Lock()
	a.wentOff = false
	a.mu.Unlock()
	copied, moved, err := a.runEditor(r, s)
	if err != nil {
		notify("Could not annotate", err.Error())
	}
	debugf("annotate done copied=%v", copied)
	a.stopFeedIfUnsafe(r)
	a.refresh() // so the lamp is right as soon as it shows
	a.ui.SetAnnotating(false)
	if copied {
		a.showTag("Copied to clipboard")
	}
	a.endAnnotating(copied, moved)
}

// stopFeedIfUnsafe turns the camera off as the editor on r closes, unless a call
// was already looking at r as it is (live feed review F6). If it has seen the
// marks, or never had an earlier picture of r, going live could show it
// something that was pixelated.
func (a *App) stopFeedIfUnsafe(r viewport.Rect) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.live || !a.markup && a.sent == r {
		return
	}
	a.live, a.markup, a.sending, a.sent = false, false, viewport.Rect{}, viewport.Rect{}
	a.wentOff, a.wentOffAt = true, time.Now()
	if a.hideTimer != nil { // from before the editor; it would take the lamp's sentence away
		a.hideTimer.Stop()
		a.hideTimer = nil
	}
	debugf("feed off after annotating")
	if !a.ui.LampFits(r) { // so it can't say so
		go notify("Feed off", "Closing the editor turned the feed off, so that nothing you hid is uncovered.")
	}
}

// endAnnotating lets the frame and the camera go on. copied leaves the frame
// up for a moment to say so; moved is true if the picture is now in a window.
func (a *App) endAnnotating(copied, moved bool) {
	// A compositor shows the editor for a moment after it has gone.
	time.Sleep(100 * time.Millisecond)
	a.mu.Lock()
	a.annotating, a.markup = false, false
	a.air.set(nil, image.Rectangle{}) // after that, so the camera goes straight on to the live picture
	live := a.live
	if copied || moved {
		a.waiting = false // what the frame was left up for is done
	}
	stay := a.waiting || a.helping
	if !live && (copied || a.wentOff) {
		a.hideSoonLocked()
	}
	if !live && !copied && !a.wentOff && !stay {
		a.ui.Hide() // before a.mu is let go, or it could hide the next one's frame
	}
	a.mu.Unlock()
	a.refresh()
}

func (a *App) runEditor(r viewport.Rect, s *taken) (copied, moved bool, err error) {
	var img *image.RGBA
	if s != nil {
		img = s.img
	} else if img, err = a.grabForEditor(r); err != nil {
		return false, false, err
	}
	var win *edit.InPlace
	ed := edit.NewEditor(img)
	if s != nil {
		ed.Say(s.note)
	}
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
		c := a.cfg()
		var path string
		var err error
		save := func() { path, err = savePicture(c, p) }
		if c.AsksWhere() {
			win.Aside(save)
		} else {
			save()
		}
		if err != nil {
			debugf("annotate save failed: %v", err)
			return "Not saved: " + err.Error(), false
		}
		if path == "" {
			return "Not saved", false
		}
		debugf("annotate saved path=%s", path)
		return "Saved to " + tildePath(path), true
	}

	ed.OfferWindow(func() (string, bool) {
		if err := a.openEditor(&handoff{Name: shot.Name(time.Now()), State: ed.Doc.State(), image: img}); err != nil {
			return "No window: " + err.Error(), false
		}
		moved = true
		return "", true
	})

	a.mu.Lock()
	live, markup, key := a.live, a.markup, a.conf.Shortcuts.Toggle
	a.mu.Unlock()
	ed.OfferFeed(edit.Feed{Show: a.air.set, Toggle: a.toggleFeed, Markup: a.setMarkup, Key: key, Steady: a.steady.Load()}, live, markup)

	// The camera may have decided on a picture just before a.annotating was
	// set. Let it finish, so the editor can't be in it.
	a.grabMu.Lock()
	a.grabMu.Unlock()
	a.ui.SetAnnotating(true)
	a.ui.Move(r)
	win, err = edit.OpenInPlace(ed, image.Pt(r.X, r.Y))
	if err != nil {
		return false, false, err
	}
	if s == nil {
		// The original is copied straight away (A6). It takes shotMu before the
		// editor handles any input, so it can't land on top of a later Ctrl+C.
		a.shotMu.Lock()
		go func() {
			defer a.shotMu.Unlock()
			if err := a.copyPicture(img); err != nil {
				notify("Screenshot not copied", err.Error())
			}
		}()
	}
	a.mu.Lock()
	a.inPlace = win
	a.mu.Unlock()
	a.updateEditor() // the camera may have gone on or off meanwhile
	copied = win.Run()
	a.mu.Lock()
	a.inPlace = nil
	a.mu.Unlock()
	return copied, moved, nil
}

// editInWindow opens s in an editor window, or copies r as it is and opens that.
func (a *App) editInWindow(r viewport.Rect, s *taken) error {
	if s != nil {
		return a.openEditor(&handoff{Name: shot.Name(time.Now()), Note: s.note, image: s.img})
	}
	img, err := a.grabForEditor(r)
	if err != nil {
		return err
	}
	a.shotMu.Lock()
	defer a.shotMu.Unlock()
	h := &handoff{Name: shot.Name(time.Now()), Note: "Original copied to clipboard", image: img}
	if err := a.copyPicture(img); err != nil {
		h.Note = "Original not copied: " + err.Error()
	}
	return a.openEditor(h)
}

func (a *App) setAnnotateInWindow(on bool) {
	a.setAnnotation(func(c *config.Config) { c.AnnotateInWindow = on })
}

func (a *App) setAnnotateShots(on bool) {
	a.setAnnotation(func(c *config.Config) { c.AnnotateShots = on })
}

func (a *App) setAnnotation(set func(*config.Config)) {
	a.mu.Lock()
	set(&a.conf)
	c := a.conf
	a.mu.Unlock()
	if err := config.SaveConfig(a.configPath, c); err != nil {
		notify("Could not save the annotation setting", err.Error())
	}
	a.refresh()
}

// grabForEditor captures r without anything the app draws.
func (a *App) grabForEditor(r viewport.Rect) (*image.RGBA, error) {
	a.shotMu.Lock()
	defer a.shotMu.Unlock()
	x, err := a.shotConn()
	if err != nil {
		return nil, err
	}
	bgra, err := a.grabFor(x, r)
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

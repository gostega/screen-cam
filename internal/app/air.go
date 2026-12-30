package app

import (
	"image"
	"sync"

	"github.com/gostega/screen-cam/internal/frame"
)

// onAir is what the camera shows of a picture being annotated: the picture and
// the marks, and nothing else. The editor draws it and the camera loop reads it.
type onAir struct {
	mu      sync.Mutex
	bgra    []byte // nil if there is nothing to show
	w, h    int
	version int
}

// set takes in the part of pic that has changed. A nil pic takes it off the air.
func (o *onAir) set(pic *image.RGBA, changed image.Rectangle) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if pic == nil {
		o.bgra = nil
		return
	}
	if s := pic.Bounds().Size(); o.bgra == nil || s != image.Pt(o.w, o.h) {
		o.w, o.h, changed = s.X, s.Y, pic.Bounds()
		o.bgra = make([]byte, o.w*o.h*4)
	}
	for y := changed.Min.Y; y < changed.Max.Y; y++ {
		from, to := pic.Pix[pic.PixOffset(changed.Min.X, y):], o.bgra[(y*o.w+changed.Min.X)*4:]
		for i := 0; i < changed.Dx()*4; i += 4 {
			to[i], to[i+1], to[i+2], to[i+3] = from[i+2], from[i+1], from[i], 0xff
		}
	}
	o.version++
}

// aired is a camera picture made from an onAir.
type aired struct {
	out     *frame.I420
	scaler  *frame.Scaler
	version int
}

// draw brings a up to date, and returns false if there is nothing to show.
func (o *onAir) draw(a *aired) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.bgra == nil {
		return false
	}
	if a.scaler == nil || !a.scaler.Matches(o.w, o.h) {
		a.scaler, a.version = frame.NewScaler(o.w, o.h, a.out), 0
	}
	if a.version != o.version {
		a.scaler.Render(o.bgra, o.w*4)
		a.version = o.version
	}
	return true
}

// annotated is whether the frame is being annotated, whether the camera shows
// the marks, and whether a call has had a picture from before that.
func (a *App) annotated() (annotating, markup, earlier bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.annotating, a.markup, a.sent.W > 0
}

// toggleFeed is the editor's button for the camera. What it returns is for the
// user.
func (a *App) toggleFeed() string {
	a.toggle()
	a.mu.Lock()
	defer a.mu.Unlock()
	switch {
	case a.camErr != nil:
		return "Camera device unavailable"
	case a.live:
		return "The feed is on. The call sees this picture with your marks"
	}
	return "The feed is off"
}

// setMarkup has the camera show the marks, or not. It isn't remembered: it is
// on when the camera is started while annotating, and off when annotating
// starts with the camera on (live feed review F4).
func (a *App) setMarkup(on bool) string {
	a.mu.Lock()
	a.markup = on && a.live && a.annotating
	on, earlier := a.markup, a.sent.W > 0
	a.mu.Unlock()
	a.refresh()
	switch {
	case on:
		return "The call sees your marks"
	case earlier:
		return "Paused. The call sees the picture from before you started"
	}
	return "Paused. The call sees the off card"
}

// updateEditor tells an editor that is open in place about the camera. Like
// updatePanel, one that read the state first must not tell it last.
func (a *App) updateEditor() {
	a.editorMu.Lock()
	defer a.editorMu.Unlock()
	a.mu.Lock()
	ed, live, on := a.inPlace, a.live, a.markup
	a.mu.Unlock()
	if ed != nil {
		ed.SetCamera(live, on, a.steady.Load())
	}
}

package app

import (
	"time"

	"github.com/gostega/screen-cam/internal/capture"
	"github.com/gostega/screen-cam/internal/draw"
	"github.com/gostega/screen-cam/internal/frame"
	"github.com/gostega/screen-cam/internal/viewport"
)

// OutW, OutH is the camera picture size, fixed for the device's lifetime (ADR-0001).
const OutW, OutH = 1280, 720

// camera takes the pictures runCamera makes.
type camera interface{ Write(i420 []byte) error }

// runCamera writes a frame to the device every tick until stop closes:
// the viewport while live, the off card while stopped (D5). It keeps the
// device open the whole time so readers never see the stream end.
func (a *App) runCamera(cam camera, x *capture.X, stop <-chan struct{}) {
	out := frame.NewI420(OutW, OutH)
	off := frame.NewI420(OutW, OutH)
	frame.NewScaler(OutW, OutH, off).Render(draw.BGRA(draw.OffCard(OutW, OutH, a.cfg().Shortcuts.Toggle)), OutW*4)
	var sc *frame.Scaler
	was := false   // live, at the last tick
	drawn := false // out holds a picture from this run of the camera
	marked := aired{out: frame.NewI420(OutW, OutH)}
	var last *frame.I420 // what to go on sending while the picture is held

	tick := time.NewTicker(time.Second / time.Duration(a.cfg().FPS))
	defer tick.Stop()
	fps := a.cfg().FPS
	for {
		select {
		case <-stop:
			return
		case <-tick.C:
		}
		if f := a.cfg().FPS; f != fps { // config.json edited
			fps = f
			tick.Reset(time.Second / time.Duration(fps))
		}
		free := a.grabMu.TryLock() // else a screenshot is waiting for the screen: hold the picture
		if free && !was {
			a.aim(x) // the frame can be up already, anywhere
		}
		r, live, hold := a.frameRect(free)
		was = live && free
		var img []byte
		var err error
		if live && !hold {
			img, err = a.grabClear(x, r, time.Second/time.Duration(fps)*2/3)
			hold = img == nil && err == nil // a slow desktop: hold the picture, and the frame with it
			if !hold {
				a.aim(x)
			}
			if img == nil {
				a.mu.Lock()
				a.sending = viewport.Rect{}
				a.mu.Unlock()
			}
		}
		if free {
			a.grabMu.Unlock()
		}
		if !live {
			drawn, last = false, nil
		} else if hold {
			switch annotating, markup, earlier := a.annotated(); {
			case !annotating: // as it was, until the hold is over
			case markup:
				if a.air.draw(&marked) {
					last = marked.out
				}
			case earlier && drawn:
				last = out
			default: // never the unmarked picture: it may be what is being hidden
				last = nil
			}
		}
		if !live || hold {
			pic := off
			if last != nil {
				pic = last
			}
			if err := cam.Write(pic.Buf); err != nil {
				a.cameraFailed(err)
				return
			}
			continue
		}
		if err != nil {
			continue // a transient X error; try again next frame
		}
		if sc == nil || !sc.Matches(r.W, r.H) {
			sc = frame.NewScaler(r.W, r.H, out)
		}
		sc.Render(img, r.W*4)
		drawn, last = true, out
		if err := cam.Write(out.Buf); err != nil {
			a.cameraFailed(err)
			return
		}
		a.mu.Lock()
		if a.sending == r { // else the camera has been off since
			a.sent = r
		}
		a.mu.Unlock()
	}
}

// grabClear captures r once the screen shows none of the outline and the bars
// in it: a compositor goes on showing them where they were for a moment. It
// returns nil if that takes longer than limit. Called with a.grabMu held, so
// that the camera doesn't move them meanwhile.
func (a *App) grabClear(x *capture.X, r viewport.Rect, limit time.Duration) ([]byte, error) {
	for start := time.Now(); ; time.Sleep(3 * time.Millisecond) {
		moves := a.ui.Moves()
		if a.ui.Clear(r) {
			img, err := x.Grab(x.Root(), r.X, r.Y, r.W, r.H)
			if err != nil || a.ui.Moves() == moves {
				return img, err
			}
		}
		if time.Since(start) > limit {
			return nil, nil
		}
	}
}

// grabFor is grabClear for a picture that has to be taken, now or in a moment.
func (a *App) grabFor(x *capture.X, r viewport.Rect) ([]byte, error) {
	a.grabMu.Lock()
	defer a.grabMu.Unlock()
	if s := a.ui.Shown(); s.W > 0 && s != r {
		a.ui.Move(r) // its bars may be where r is
	}
	img, err := a.grabClear(x, r, 1200*time.Millisecond)
	if img == nil && err == nil { // they never stop moving
		img, err = x.Grab(x.Root(), r.X, r.Y, r.W, r.H)
	}
	return img, err
}

// frameRect is where the outline is, and so what the next picture is of, if the
// camera is free to take one. hold means don't take one: an area is being drawn, and its outline could cross the
// frame, or the frame is being annotated. The camera must never see either.
func (a *App) frameRect(free bool) (r viewport.Rect, live, hold bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.live {
		return viewport.Rect{}, false, false
	}
	if a.selecting || a.annotating || !free {
		return a.rect, true, true
	}
	if r = a.ui.Shown(); r.W == 0 {
		r = a.rect
	}
	a.sending = r
	return r, true, false
}

// aim moves the frame to where the next picture is to be: centred on the
// pointer when following, or where it has been dragged to. The camera does this
// straight after a picture, which gives a compositor until the next one to show
// it. Nothing else moves the frame while live, so a picture is always of the
// place the outline is round.
func (a *App) aim(x *capture.X) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.live || a.selecting || a.annotating {
		return
	}
	if !a.pinned && !a.dragging {
		if px, py, err := x.Pointer(); err == nil {
			a.rect = viewport.CenteredOn(px, py, a.w, a.h, a.screenW, a.screenH)
		}
	}
	a.ui.Move(a.rect)
}

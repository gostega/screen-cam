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
		a.grabMu.Lock()
		r, live, hold := a.frameRect(x)
		var img []byte
		var err error
		if live && !hold {
			img, err = x.Grab(x.Root(), r.X, r.Y, r.W, r.H)
		}
		a.grabMu.Unlock()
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

// frameRect is this frame's viewport: centred on the pointer when following,
// where it was left when pinned. It also moves the outline to match. hold
// means don't take a picture: an area is being drawn, and its outline could
// cross the frame, or the frame is being annotated, or the panel beside the
// frame has only just gone, and a compositor may still show it. The camera must
// never see any of those.
func (a *App) frameRect(x *capture.X) (r viewport.Rect, live, hold bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.live {
		return viewport.Rect{}, false, false
	}
	if a.selecting || a.annotating {
		return a.rect, true, true
	}
	if !a.pinned && !a.dragging {
		if px, py, err := x.Pointer(); err == nil {
			a.rect = viewport.CenteredOn(px, py, a.w, a.h, a.screenW, a.screenH)
		}
	}
	a.ui.Move(a.rect)
	hold = a.ui.PanelSettling()
	if !hold {
		a.sending = a.rect
	}
	return a.rect, true, hold
}

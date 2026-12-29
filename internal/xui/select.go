package xui

import (
	"errors"
	"time"

	"github.com/jezek/xgb/xproto"

	"github.com/gostega/screen-cam/internal/viewport"
)

const (
	keyEscape = 0xff1b
	// grabWait is how long Select waits for the mouse and keyboard. A menu
	// holds both until it has closed, and "Select area" is in one.
	grabWait = time.Second
)

// Select lets the user draw an area: it takes the mouse and keyboard, shows a
// crosshair, and draws the outline and size as they drag. Shift keeps shape's
// proportions; Esc, a right-click or an area under viewport.Min cancels. The
// result goes to Events.Selected. The frame itself is off screen meanwhile.
//
// It can wait up to grabWait, so it must not be called on the event loop. An
// error means nothing was started and Selected won't be called.
func (u *UI) Select(shape viewport.Rect) error {
	for deadline := time.Now().Add(grabWait); ; time.Sleep(20 * time.Millisecond) {
		done, err := u.trySelect(shape)
		if done || err != nil {
			return err
		}
		if time.Now().After(deadline) {
			return errors.New("another program is using the mouse or keyboard")
		}
	}
}

// trySelect takes both grabs and starts the selection, or takes neither.
func (u *UI) trySelect(shape viewport.Rect) (bool, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.sel != nil || u.drag != nil {
		return false, errors.New("the frame is already being drawn or dragged")
	}
	p, err := xproto.GrabPointer(u.c, false, u.root,
		xproto.EventMaskButtonPress|xproto.EventMaskButtonRelease|xproto.EventMaskPointerMotion,
		xproto.GrabModeAsync, xproto.GrabModeAsync, xproto.WindowNone, u.crosshair, xproto.TimeCurrentTime).Reply()
	if err != nil {
		return false, err
	}
	if p.Status != xproto.GrabStatusSuccess {
		return false, nil
	}
	k, err := xproto.GrabKeyboard(u.c, false, u.root, xproto.TimeCurrentTime,
		xproto.GrabModeAsync, xproto.GrabModeAsync).Reply()
	if err != nil || k.Status != xproto.GrabStatusSuccess {
		xproto.UngrabPointer(u.c, xproto.TimeCurrentTime)
		return false, err
	}
	u.sel = &selection{shape: shape, esc: u.keycodes()[keyEscape], shiftHeld: true}
	u.raisedAt = time.Time{}
	u.layout()
	return true, nil
}

// The handlers below run on the event loop. Each reports whether an area is
// being drawn, in which case the event was for that and nothing else.

func (u *UI) selectKey(code xproto.Keycode) bool {
	u.mu.Lock()
	s := u.sel
	if s == nil {
		u.mu.Unlock()
		return false
	}
	if code == s.esc {
		s.cancel()
	}
	u.selectStep() // unlocks
	return true
}

func (u *UI) selectPress(e xproto.ButtonPressEvent) bool {
	u.mu.Lock()
	s := u.sel
	if s == nil {
		u.mu.Unlock()
		return false
	}
	if e.Detail <= 3 { // not the wheel
		s.buttons++
	}
	switch {
	case e.Detail == 3:
		s.cancel()
	case e.Detail == 1 && !s.cancelled:
		s.drawing, s.x0, s.y0 = true, int(e.RootX), int(e.RootY)
		s.keepAspect(e.State)
	}
	u.selectStep()
	return true
}

func (u *UI) selectMove(x, y int16, state uint16) bool {
	u.mu.Lock()
	s := u.sel
	if s == nil {
		u.mu.Unlock()
		return false
	}
	keep := s.keepAspect(state)
	if s.drawing {
		s.moveTo(int(x), int(y), keep, u.screenW, u.screenH)
	}
	u.selectStep()
	return true
}

func (u *UI) selectRelease(e xproto.ButtonReleaseEvent) bool {
	u.mu.Lock()
	s := u.sel
	if s == nil {
		u.mu.Unlock()
		return false
	}
	if e.Detail <= 3 && s.buttons > 0 {
		s.buttons--
	}
	if e.Detail == 1 && s.drawing {
		s.moveTo(int(e.RootX), int(e.RootY), s.keepAspect(e.State), u.screenW, u.screenH)
		if s.rect.W > 0 {
			u.endSelect(true) // unlocks
			return true
		}
		s.cancel()
	}
	u.selectStep()
	return true
}

// selectStep redraws, or ends a cancelled selection once no button is down:
// letting go of the mouse earlier would send the release to whatever is
// underneath. Called with u.mu held; it unlocks.
func (u *UI) selectStep() {
	if s := u.sel; s.cancelled && s.buttons == 0 {
		u.endSelect(false)
		return
	}
	u.layout()
	u.mu.Unlock()
}

// endSelect gives the mouse and keyboard back and puts the frame on screen:
// around the area drawn, pinned, or as it was. Called with u.mu held; it
// unlocks before reporting.
func (u *UI) endSelect(ok bool) {
	r := u.sel.rect
	u.sel = nil
	xproto.UngrabPointer(u.c, xproto.TimeCurrentTime)
	xproto.UngrabKeyboard(u.c, xproto.TimeCurrentTime)
	if ok {
		u.rect, u.pinned = r, true
		// The app keeps the presets off a drawn frame. Doing it here as well
		// stops them flashing up before it hears about this one.
		u.presets.on = false
	}
	u.raisedAt = time.Time{}
	u.layout()
	u.c.Sync()
	u.mu.Unlock()
	if u.ev.Selected != nil {
		u.ev.Selected(r, ok)
	}
}

func (s *selection) cancel() {
	s.cancelled, s.drawing, s.rect = true, false, viewport.Rect{}
}

// keepAspect reports whether Shift is held on purpose: pressed since the
// shortcut that started the selection was let go.
func (s *selection) keepAspect(state uint16) bool {
	shift := state&xproto.ModMaskShift != 0
	if !shift {
		s.shiftHeld = false
	}
	return shift && !s.shiftHeld
}

func (s *selection) moveTo(x, y int, keep bool, screenW, screenH int) {
	s.rect = viewport.Drawn(s.x0, s.y0, x, y, keep, s.shape, screenW, screenH)
	if s.rect.W < viewport.Min || s.rect.H < viewport.Min {
		s.rect = viewport.Rect{} // a click or a slip: show nothing, and cancel on release
	}
}

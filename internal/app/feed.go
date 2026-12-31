package app

import (
	"github.com/gostega/screen-cam/internal/draw"
	"github.com/gostega/screen-cam/internal/feedwin"
	"github.com/gostega/screen-cam/internal/viewport"
)

// openFeedWindow opens the window to share in a call, or brings it forward.
func (a *App) openFeedWindow() {
	a.mu.Lock()
	w, wide, tall := a.feedWin, a.w, a.h
	a.mu.Unlock()
	if w != nil {
		w.Raise()
		return
	}
	w, err := feedwin.Open(wide, tall)
	if err != nil {
		notify("Could not open the window", err.Error())
		return
	}
	w.Hidden = func() {
		notify("The shared window is minimised", "A call goes on seeing its last picture. Put it behind your other windows instead.")
	}
	a.mu.Lock()
	a.feedWin = w
	a.mu.Unlock()
	debugf("feed window opened")
	a.refresh()
	go func() {
		w.Run()
		a.feedWindowClosed()
	}()
}

// feedWindowClosed turns the feed off if nothing else shows it.
func (a *App) feedWindowClosed() {
	a.mu.Lock()
	a.feedWin = nil
	if a.live && a.camErr != nil {
		a.live, a.markup, a.sending, a.sent = false, false, viewport.Rect{}, viewport.Rect{}
		if !a.annotating {
			a.ui.Hide()
		}
	}
	a.mu.Unlock()
	debugf("feed window closed")
	a.refresh()
}

// noFeedLocked is why the feed can't be turned on, or nil. Called with a.mu
// held.
func (a *App) noFeedLocked() error {
	if a.feedWin != nil {
		return nil
	}
	return a.camErr
}

// showInWindow puts what the camera shows in the window too, if it is open. No
// picture is the off card.
func (a *App) showInWindow(p *feedPic) {
	a.mu.Lock()
	w, key := a.feedWin, a.conf.Shortcuts.Toggle
	a.mu.Unlock()
	if w == nil || w == a.shownIn && p == a.shown {
		return
	}
	a.shownIn, a.shown = w, p
	if p == nil {
		wide, tall := w.Size()
		p = &feedPic{draw.BGRA(draw.OffCard(wide, tall, key)), wide, tall}
	}
	w.Show(p.bgra, p.w, p.h)
}

// Package demo is the annotation editor with a pretend Screen Cam round it: a
// made-up picture on the screen, and a call that is watching. The docs site runs
// it in the browser. The editor is the app's own.
package demo

import (
	"image"

	"github.com/gostega/screen-cam/internal/draw"
	"github.com/gostega/screen-cam/internal/edit"
	"github.com/gostega/screen-cam/internal/markup"
)

// Key is the app's shortcut for the feed, as it is out of the box.
const Key = "Ctrl+Alt+C"

// What the app says about the feed. TestSaysWhatTheAppSays holds these to it.
const (
	sayOn     = "The feed is on. The call sees this picture with your marks"
	sayOff    = "The feed is off"
	sayMarks  = "The call sees your marks"
	sayBefore = "Paused. The call sees the picture from before you started"
	sayCard   = "Paused. The call sees the off card"
)

// Demo is the pretend app. It isn't safe for concurrent use.
type Demo struct {
	Ed *edit.Editor // nil while nothing is being annotated

	screen       *image.RGBA
	off          *image.RGBA
	live, markup bool
	seen         bool        // the call has had a picture of the screen since the feed went on
	air          *image.RGBA // the picture with its marks, while the call gets it
	said         string      // once the editor has closed
}

// New starts with the editor open and the feed off.
func New() *Demo {
	d := &Demo{screen: Screen(), off: draw.OffCard(1280, 720, Key)}
	d.Annotate()
	return d
}

// Annotate opens the editor, as Ctrl+Alt+E does.
func (d *Demo) Annotate() {
	if d.Ed != nil {
		return
	}
	d.markup, d.said = false, ""
	e := edit.NewEditor(d.screen)
	e.Copy = func(*image.RGBA) (string, bool) {
		return "Copied, in the app. Here your clipboard is left alone", true
	}
	e.Save = func(*image.RGBA) (string, bool) {
		return "Saved to a folder, in the app. Here nothing is saved", true
	}
	e.OfferWindow(func() (string, bool) {
		return "In the app, this carries on in a window with a menu and zoom", false
	})
	e.OfferFeed(edit.Feed{Key: Key, Toggle: d.toggle, Markup: d.setMarkup,
		Show: func(pic *image.RGBA, _ image.Rectangle) { d.air = pic }}, d.live, false)
	d.Ed = e
}

// ToggleFeed turns the feed on or off with the editor closed.
func (d *Demo) ToggleFeed() {
	if d.Ed == nil {
		d.toggle()
		d.said = ""
	}
}

func (d *Demo) toggle() string {
	d.live = !d.live
	d.markup = d.live && d.Ed != nil // never the picture without its marks
	d.seen = d.live && d.Ed == nil
	if d.live {
		return sayOn
	}
	return sayOff
}

func (d *Demo) setMarkup(on bool) string {
	d.markup = on
	switch {
	case on:
		return sayMarks
	case d.seen:
		return sayBefore
	}
	return sayCard
}

// Settle follows up what the editor has just been given: call it after each
// press, move or key.
func (d *Demo) Settle() {
	e := d.Ed
	if e == nil {
		return
	}
	if !e.Closed {
		e.SetCamera(d.live, d.markup)
		return
	}
	d.Ed, d.air, d.said = nil, nil, "The editor is closed"
	if e.Copied {
		d.said = "Copied to clipboard, in the app"
	}
	// Going back to the live screen would uncover what was hidden, unless the
	// call was looking at it before.
	if d.live && (d.markup || !d.seen) {
		d.live, d.seen = false, false
		d.said = "Closing turned the feed off, so nothing you hid is uncovered"
	}
	d.markup = false
}

// Status is the line of text by the picture.
func (d *Demo) Status() string {
	if d.Ed != nil {
		return d.Ed.Status()
	}
	return d.said
}

// Feed is what the lamp says.
func (d *Demo) Feed() draw.Feed {
	if d.Ed == nil && d.live {
		return draw.FeedLive
	}
	return draw.FeedNow(d.live, d.markup)
}

// View is what is on the pretend screen. Call it after Settle: it brings what
// the call gets up to date as well.
func (d *Demo) View() *image.RGBA {
	if d.Ed == nil {
		return d.screen
	}
	d.Ed.Refresh()
	return d.Ed.View()
}

// Call is what the call gets.
func (d *Demo) Call() *image.RGBA {
	switch {
	case !d.live:
	case d.Ed != nil && d.markup:
		if d.air != nil {
			return d.air
		}
	case d.Ed == nil || d.seen:
		return d.screen
	}
	return d.off
}

// Tool is one of the editor's, for a page to list.
type Tool struct{ Letter, Name string }

// Tools is every tool with a key.
func Tools() (ts []Tool) {
	e := edit.NewEditor(image.NewRGBA(image.Rect(0, 0, 1, 1)))
	for _, b := range e.Buttons() {
		if n := len(b.Name); b.Group == 0 && n > 4 && b.Name[n-3] == '(' {
			ts = append(ts, Tool{b.Name[n-2 : n-1], b.Name[:n-4]})
		}
	}
	return ts
}

// Marked is the pretend screen with some marks on it, for a page to show before
// the editor has loaded.
func Marked() *image.RGBA {
	doc := markup.New(Screen())
	for _, m := range []markup.Mark{
		{Kind: markup.Pixelate, From: image.Pt(150, 122), To: image.Pt(330, 172)},
		{Kind: markup.Blackout, From: image.Pt(150, 182), To: image.Pt(206, 204)},
		{Kind: markup.Box, From: image.Pt(396, 122), To: image.Pt(612, 208)},
		{Kind: markup.Arrow, From: image.Pt(420, 322), To: image.Pt(490, 344)},
		{Kind: markup.Number, From: image.Pt(396, 122), To: image.Pt(396, 122)},
		{Kind: markup.Number, From: image.Pt(410, 319), To: image.Pt(410, 319)},
	} {
		doc.Add(m)
	}
	return doc.Picture()
}

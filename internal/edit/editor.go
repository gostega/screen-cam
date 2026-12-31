// Package edit is the annotation editor: tools, keys and toolbar (editor.go,
// bar.go, keys.go), and the windows that show it in place on the screen
// (inplace.go). Design: docs/design.md §Annotating a screenshot.
package edit

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"slices"
	"strings"

	"github.com/gostega/screen-cam/internal/markup"
)

// Command is what a key or a button does.
type Command int

const (
	None Command = iota
	ToolSelect
	ToolArrow
	ToolBox
	ToolCircle
	ToolText
	ToolNumber
	ToolPixelate
	ToolHighlight
	ToolLine
	ToolBlackout
	Colour0
	Colour1
	Colour2
	Colour3
	Undo
	Redo
	Delete
	Copy
	Save
	CopyClose
	Close
	ToggleFeed
	ToggleMarkup
	ToWindow

	// The rest are only for a window, which handles them itself.
	Open
	OpenClipboard
	SaveAs
	SaveOver
	ZoomIn
	ZoomOut
	ZoomActual
	ZoomFit
)

// kinds is what each drawing tool draws.
var kinds = map[Command]markup.Kind{
	ToolArrow: markup.Arrow, ToolBox: markup.Box, ToolCircle: markup.Circle, ToolText: markup.Text,
	ToolNumber: markup.Number, ToolPixelate: markup.Pixelate, ToolHighlight: markup.Highlight,
	ToolLine: markup.Line, ToolBlackout: markup.Blackout,
}

// slip is how far the mouse must go to draw something, so that a click with a
// drag tool leaves nothing behind.
const slip = 5

// Editor is one picture being marked up. It isn't safe for concurrent use.
type Editor struct {
	Doc    *markup.Doc
	Tool   Command
	Colour int

	// Copy and Save take the finished picture and return what to tell the
	// user, and whether it worked.
	Copy, Save func(*image.RGBA) (msg string, ok bool)
	// Closed is true once the editor should go; Copied is true if that was
	// after copying the picture.
	Closed, Copied bool
	// Extra, if set, gets each command before the editor does, and returns
	// true if it has dealt with it.
	Extra func(Command) bool

	bar      barKind
	toWindow func() (msg string, ok bool)

	// What a call sees. air is nil unless it is seeing the marks.
	feed         Feed
	live, markup bool
	air          *image.RGBA
	airFresh     bool // nothing has been drawn into air yet

	selected int // index of a mark, or -1
	drag     *drag
	typing   *typing
	safe     []markup.Mark // the marks when last copied or saved
	warned   bool          // Esc was pressed with marks to lose
	msg      string
	hover    Command

	view     *image.RGBA // what is on screen
	shown    []markup.Item
	shownSel image.Rectangle
	shownCur image.Rectangle
	fresh    bool // nothing has been drawn into view yet
}

type drag struct {
	mark  markup.Mark // as it is now
	index int         // the mark being moved, or -1 for a new one
	from  image.Point // where the pointer was last
	moved bool
}

type typing struct {
	at   image.Point // where the user clicked
	text []rune
}

// NewEditor starts with the arrow, in red.
func NewEditor(picture *image.RGBA) *Editor {
	return &Editor{Doc: markup.New(picture), Tool: ToolArrow, selected: -1,
		view: image.NewRGBA(picture.Bounds()), fresh: true}
}

// OfferWindow puts a button on the bar that moves the picture and its marks to
// a window. to does that, and returns why it couldn't if ok is false.
func (e *Editor) OfferWindow(to func() (msg string, ok bool)) {
	e.toWindow, e.bar.window = to, to != nil
}

// Feed is how the editor works what a call sees.
type Feed struct {
	// Show gets the picture with its marks, without the dashes and the cursor,
	// each time a part of it has changed, and nil when it must no longer be
	// shown.
	Show func(pic *image.RGBA, changed image.Rectangle)
	// Toggle turns the camera on or off, and Markup has it show the marks or
	// not. Both return what to tell the user.
	Toggle func() (msg string)
	Markup func(on bool) (msg string)
	Key    string // the shortcut for Toggle, or ""
	Steady bool   // the lamp mustn't blink; SetCamera can change it
}

// OfferFeed puts the feed's two buttons on the bar. live is whether the camera
// is on, and markup whether it shows the marks.
func (e *Editor) OfferFeed(f Feed, live, markup bool) {
	e.feed, e.bar.feed = f, true
	e.SetCamera(live, markup)
}

// SetCamera follows the camera going on and off, and whether it shows the marks.
func (e *Editor) SetCamera(live, markup bool) {
	if e.feed.Show == nil {
		return
	}
	e.live, e.markup = live, markup
	switch show := live && markup; {
	case show && e.air == nil:
		e.air, e.airFresh = image.NewRGBA(e.Doc.Bounds()), true
	case !show && e.air != nil:
		// Forgotten, not kept for next time: by then it can be missing a
		// pixelation.
		e.air = nil
		e.feed.Show(nil, image.Rectangle{})
	}
}

// note is what the user should be told now, or "".
func (e *Editor) note() string {
	if e.msg == "" && e.hover != None {
		return e.label(e.hover)
	}
	return e.msg
}

// Say puts msg in Status until the next thing the user does. Only before the
// editor runs.
func (e *Editor) Say(msg string) { e.msg = msg }

// Status is the line of text by the picture.
func (e *Editor) Status() string {
	if s := e.note(); s != "" {
		return s
	}
	b := e.Doc.Bounds()
	return fmt.Sprintf("%dx%d | annotating", b.Dx(), b.Dy())
}

// Unsaved reports whether closing now would lose marks.
func (e *Editor) Unsaved() bool {
	return len(e.Doc.Marks()) > 0 && !slices.Equal(e.Doc.Marks(), e.safe)
}

// Do runs a command from a button or a key.
func (e *Editor) Do(c Command) {
	if c == None || c >= Open && e.Extra == nil { // the rest are for a window
		return
	}
	warned := e.warned
	e.warned, e.msg = false, ""
	e.endDrag()
	e.endTyping(true)
	if e.Extra != nil && e.Extra(c) {
		return
	}
	switch c {
	case ToWindow:
		if e.toWindow != nil {
			e.msg, e.Closed = e.toWindow()
		}
	case ToggleFeed:
		if e.feed.Toggle != nil {
			e.msg = e.feed.Toggle()
		}
	case ToggleMarkup:
		switch {
		case e.feed.Markup == nil:
		case !e.live:
			e.msg = "Start the feed first. It starts with your marks showing"
		default:
			e.msg = e.feed.Markup(!e.markup)
		}
	case Colour0, Colour1, Colour2, Colour3:
		e.Colour = int(c - Colour0)
	case Undo:
		if e.Doc.Undo() {
			e.selected = -1
		}
	case Redo:
		if e.Doc.Redo() {
			e.selected = -1
		}
	case Delete:
		if e.selected >= 0 {
			e.Doc.Delete(e.selected)
			e.selected = -1
		}
	case Copy, CopyClose:
		if e.hand(e.Copy) && c == CopyClose {
			e.Closed, e.Copied = true, true
		}
	case Save:
		e.hand(e.Save)
	case Close:
		if e.Unsaved() && !warned {
			e.warned, e.msg = true, "Marks not copied. Esc again discards them, Ctrl+C copies"
			return
		}
		e.Closed = true
	default:
		e.Tool = c
		if c != ToolSelect {
			e.selected = -1
		}
	}
}

func (e *Editor) hand(to func(*image.RGBA) (string, bool)) bool {
	if to == nil {
		return false
	}
	msg, ok := to(e.Doc.Picture())
	e.msg = msg
	if ok {
		e.safe = e.Doc.Marks()
	}
	return ok
}

// Hover is the button under the pointer, or None. Its name shows in Status.
func (e *Editor) Hover(c Command) {
	if c != e.hover {
		e.hover = c
		if c != None && !e.warned {
			e.msg = ""
		}
	}
}

// Press, Move and Release are the left mouse button on the picture. p can be
// outside it while the button is down.
func (e *Editor) Press(p image.Point) {
	e.warned, e.msg = false, ""
	e.endDrag()
	if e.typing != nil {
		e.endTyping(true) // a click elsewhere finishes the text, and does no more
		return
	}
	p = e.inside(p)
	switch e.Tool {
	case ToolSelect:
		e.selected = e.Doc.At(p)
		if e.selected >= 0 {
			e.drag = &drag{mark: e.Doc.Marks()[e.selected], index: e.selected, from: p}
		}
	case ToolNumber:
		e.selected = e.Doc.Add(markup.Mark{Kind: markup.Number, From: p, To: p})
	case ToolText:
		e.selected = -1
		e.typing = &typing{at: p}
	default:
		e.selected = -1
		e.drag = &drag{mark: markup.Mark{Kind: kinds[e.Tool], From: p, To: p, Colour: e.Colour}, index: -1, from: p}
	}
}

func (e *Editor) Move(p image.Point, shift bool) {
	d := e.drag
	if d == nil {
		return
	}
	if d.index >= 0 {
		// Held inside the picture, the place it was picked up by stays there,
		// so it can always be picked up again.
		b := e.Doc.Bounds()
		p = image.Pt(max(0, min(p.X, b.Max.X-1)), max(0, min(p.Y, b.Max.Y-1)))
		if p != d.from {
			d.mark, d.from, d.moved = d.mark.Moved(p.Sub(d.from)), p, true
		}
		return
	}
	p = e.inside(p)
	if shift {
		p = constrain(d.mark, p, e.Doc.Bounds())
	}
	if d.mark.Kind == markup.Line {
		p.Y = d.mark.From.Y
	}
	d.mark.To = p
	d.moved = math.Hypot(float64(p.X-d.mark.From.X), float64(p.Y-d.mark.From.Y)) > slip
}

func (e *Editor) Release(p image.Point, shift bool) {
	e.Move(p, shift)
	e.endDrag()
}

// endDrag makes what is being dragged a step in the document.
func (e *Editor) endDrag() {
	d := e.drag
	e.drag = nil
	switch {
	case d == nil || !d.moved:
	case d.index >= 0:
		e.Doc.Replace(d.index, d.mark)
	default:
		e.selected = e.Doc.Add(d.mark)
	}
}

func (e *Editor) inside(p image.Point) image.Point {
	b := e.Doc.Bounds()
	return image.Pt(max(0, min(p.X, b.Max.X)), max(0, min(p.Y, b.Max.Y)))
}

// constrain is where p goes with Shift held: a square, a true circle, or an
// arrow at a multiple of 45°, still inside b.
func constrain(m markup.Mark, p image.Point, b image.Rectangle) image.Point {
	d := p.Sub(m.From)
	sign := func(v int) int {
		if v < 0 {
			return -1
		}
		return 1
	}
	abs := func(v int) int { return v * sign(v) }
	sx, sy := sign(d.X), sign(d.Y)
	if m.Kind == markup.Line { // level already
		return p
	}
	if m.Kind == markup.Arrow {
		if abs(d.X) > 2*abs(d.Y) {
			return image.Pt(p.X, m.From.Y)
		}
		if abs(d.Y) > 2*abs(d.X) {
			return image.Pt(m.From.X, p.Y)
		}
	}
	room := func(at, dir, max int) int {
		if dir < 0 {
			return at
		}
		return max - at
	}
	n := min(max(abs(d.X), abs(d.Y)), room(m.From.X, sx, b.Max.X), room(m.From.Y, sy, b.Max.Y))
	return m.From.Add(image.Pt(n*sx, n*sy))
}

// textMark is the text being typed. It starts where the user clicked, or
// further left when it would run off the picture.
func (e *Editor) textMark() markup.Mark {
	t := e.typing
	s := string(t.text)
	x := max(0, min(t.at.X, e.Doc.Bounds().Max.X-markup.TextWidth(s)-4))
	at := image.Pt(x, t.at.Y+(markup.TextAscent-markup.TextDescent)/2)
	return markup.Mark{Kind: markup.Text, From: at, To: at, Colour: e.Colour, Text: s}
}

func (e *Editor) endTyping(keep bool) {
	if e.typing == nil {
		return
	}
	if keep && strings.TrimSpace(string(e.typing.text)) != "" {
		e.selected = e.Doc.Add(e.textMark())
	}
	e.typing = nil
}

// Typing is whether text is being added.
func (e *Editor) Typing() bool { return e.typing != nil }

// Picture is the finished picture so far, without anything half drawn.
func (e *Editor) Picture() *image.RGBA { return e.Doc.Picture() }

// View is what to show: the picture, the marks, what is being drawn, and the
// dashes round a selected mark. Refresh brings it up to date.
func (e *Editor) View() *image.RGBA { return e.view }

// Refresh redraws what changed in View and returns where that was.
func (e *Editor) Refresh() image.Rectangle {
	marks := e.Doc.Marks()
	var sel, cur image.Rectangle
	if d := e.drag; d != nil && d.moved {
		marks = slices.Clone(marks)
		if d.index >= 0 {
			marks[d.index] = d.mark
		} else {
			marks = append(marks, d.mark)
		}
	}
	if e.typing != nil {
		m := e.textMark()
		marks = append(slices.Clone(marks), m)
		sel = m.Extent().Inset(-4)
		x := m.Extent().Max.X
		cur = image.Rect(x+1, sel.Min.Y+3, x+3, sel.Max.Y-3)
		sel.Max.X += 4
	} else if e.selected >= 0 && e.selected < len(marks) {
		sel = marks[e.selected].Extent().Inset(-7)
	}

	items := markup.Items(marks)
	var dirty image.Rectangle
	if e.fresh {
		dirty, e.fresh = e.view.Bounds(), false
		e.updateAir(items, dirty)
	} else {
		for i := range max(len(items), len(e.shown)) {
			if i < len(items) && i < len(e.shown) && items[i] == e.shown[i] {
				continue
			}
			if i < len(items) {
				dirty = dirty.Union(items[i].Affects(items))
			}
			if i < len(e.shown) {
				dirty = dirty.Union(e.shown[i].Affects(e.shown))
			}
		}
		e.updateAir(items, dirty)
		if sel != e.shownSel || cur != e.shownCur {
			dirty = dirty.Union(sel).Union(e.shownSel).Union(cur).Union(e.shownCur)
		}
	}
	e.shown, e.shownSel, e.shownCur = items, sel, cur
	dirty = dirty.Intersect(e.view.Bounds())
	if dirty.Empty() {
		return image.Rectangle{}
	}
	dst := e.view.SubImage(dirty).(*image.RGBA)
	e.Doc.Render(dst, items)
	dashes(dst, sel)
	fill(dst, cur, color.RGBA{0x1b, 0x1f, 0x1d, 0xff})
	return dirty
}

// updateAir redraws what changed of what the call sees.
func (e *Editor) updateAir(items []markup.Item, changed image.Rectangle) {
	if e.air == nil {
		return
	}
	if e.airFresh {
		changed, e.airFresh = e.air.Bounds(), false
	}
	if changed = changed.Intersect(e.air.Bounds()); changed.Empty() {
		return
	}
	e.Doc.Render(e.air.SubImage(changed).(*image.RGBA), items)
	e.feed.Show(e.air, changed)
}

// dashes draws a dashed line just inside r, black and white so that it shows
// on anything.
func dashes(dst *image.RGBA, r image.Rectangle) {
	if r.Empty() {
		return
	}
	put := func(x, y, along int) {
		c := color.RGBA{0x1b, 0x1f, 0x1d, 0xff}
		if along/4%2 == 1 {
			c = color.RGBA{0xff, 0xff, 0xff, 0xff}
		}
		if image.Pt(x, y).In(dst.Bounds()) {
			dst.SetRGBA(x, y, c)
		}
	}
	for x := r.Min.X; x < r.Max.X; x++ {
		put(x, r.Min.Y, x-r.Min.X)
		put(x, r.Max.Y-1, x-r.Min.X)
	}
	for y := r.Min.Y; y < r.Max.Y; y++ {
		put(r.Min.X, y, y-r.Min.Y)
		put(r.Max.X-1, y, y-r.Min.Y)
	}
}

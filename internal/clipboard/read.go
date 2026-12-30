package clipboard

import (
	"errors"
	"fmt"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
)

// ErrNoImage means the clipboard holds no picture, or nothing at all.
var ErrNoImage = errors.New("there is no image on the clipboard")

// types are the pictures ReadImage takes, best first.
var types = []string{"image/png", "image/bmp", "image/webp", "image/jpeg", "image/gif"}

// readTimeout is how long the program that copied may go quiet. Many only
// make the PNG when asked, which takes a while for a big picture.
const readTimeout = 5 * time.Second

// maxRead keeps a program that never stops sending from filling the memory.
const maxRead = 512 << 20

// ReadImage returns the picture on the clipboard as a file's worth of data.
func ReadImage() ([]byte, error) {
	c, err := xgb.NewConn()
	if err != nil {
		return nil, fmt.Errorf("clipboard: connect to X: %w", err)
	}
	defer c.Close()
	r := &reader{c: c, events: make(chan xgb.Event)}
	done := make(chan struct{})
	defer close(done)
	atom := func(name string) xproto.Atom {
		a, e := xproto.InternAtom(c, false, uint16(len(name)), name).Reply()
		if e != nil {
			err = e
			return 0
		}
		return a.Atom
	}
	r.clipboard, r.prop, r.incr = atom("CLIPBOARD"), atom("SCREEN_CAM_PASTE"), atom("INCR")
	targets := atom("TARGETS")
	want := make([]xproto.Atom, len(types))
	for i, t := range types {
		want[i] = atom(t)
	}
	if err != nil {
		return nil, err
	}
	s := xproto.Setup(c).DefaultScreen(c)
	r.win, _ = xproto.NewWindowId(c)
	xproto.CreateWindow(c, 0, r.win, s.Root, -1, -1, 1, 1, 0, xproto.WindowClassInputOnly, s.RootVisual,
		xproto.CwEventMask, []uint32{xproto.EventMaskPropertyChange})
	go func() {
		for {
			ev, err := c.WaitForEvent()
			if ev == nil && err == nil {
				return
			}
			if ev != nil {
				select {
				case r.events <- ev:
				case <-done:
					return
				}
			}
		}
	}()

	list, err := r.get(targets)
	if err != nil {
		return nil, err
	}
	for _, w := range want {
		for i := 0; i+4 <= len(list); i += 4 {
			if xproto.Atom(xgb.Get32(list[i:])) != w {
				continue
			}
			data, err := r.get(w)
			if err == nil && len(data) == 0 {
				err = ErrNoImage
			}
			return data, err
		}
	}
	return nil, ErrNoImage
}

type reader struct {
	c                     *xgb.Conn
	win                   xproto.Window
	clipboard, prop, incr xproto.Atom
	events                chan xgb.Event
}

// next waits for an event that ok accepts.
func (r *reader) next(ok func(xgb.Event) bool) error {
	late := time.After(readTimeout)
	for {
		select {
		case ev := <-r.events:
			if ok(ev) {
				return nil
			}
		case <-late:
			return errors.New("the program that copied it didn't answer")
		}
	}
}

// get asks the clipboard's owner for its contents as target.
func (r *reader) get(target xproto.Atom) ([]byte, error) {
	xproto.ConvertSelection(r.c, r.win, r.clipboard, target, r.prop, xproto.TimeCurrentTime)
	refused := false
	err := r.next(func(ev xgb.Event) bool {
		n, ok := ev.(xproto.SelectionNotifyEvent)
		if !ok || n.Target != target {
			return false
		}
		refused = n.Property == xproto.AtomNone
		return true
	})
	if err != nil {
		return nil, err
	}
	if refused { // or nobody owns the clipboard
		return nil, ErrNoImage
	}
	kind, data, err := r.take()
	if err != nil || kind != r.incr {
		return data, err
	}
	// INCR: taking the property asked for the first piece, and so on until an
	// empty one.
	data = nil
	for {
		if err := r.next(func(ev xgb.Event) bool {
			p, ok := ev.(xproto.PropertyNotifyEvent)
			return ok && p.Atom == r.prop && p.State == xproto.PropertyNewValue
		}); err != nil {
			return nil, err
		}
		_, piece, err := r.take()
		if err != nil {
			return nil, err
		}
		if len(piece) == 0 {
			return data, nil
		}
		if data = append(data, piece...); len(data) > maxRead {
			return nil, errors.New("the image on the clipboard is too large")
		}
	}
}

// take reads the property and deletes it.
func (r *reader) take() (kind xproto.Atom, data []byte, err error) {
	const words = 1 << 18 // 1 MiB at a time
	for {
		p, err := xproto.GetProperty(r.c, false, r.win, r.prop, xproto.GetPropertyTypeAny, uint32(len(data)/4), words).Reply()
		if err != nil {
			return 0, nil, err
		}
		kind = p.Type
		data = append(data, p.Value...)
		if p.BytesAfter == 0 {
			break
		}
		if len(data) > maxRead {
			return 0, nil, errors.New("the image on the clipboard is too large")
		}
	}
	return kind, data, xproto.DeletePropertyChecked(r.c, r.win, r.prop).Check()
}

//go:build js && wasm

// Command webdemo is the annotation editor for the docs site, in a browser.
// site.js there draws what it returns and tells it about the mouse and keys.
package main

import (
	"image"
	"syscall/js"

	"github.com/gostega/screen-cam/internal/config"
	"github.com/gostega/screen-cam/internal/demo"
	"github.com/gostega/screen-cam/internal/edit"
)

func main() {
	d := demo.New()
	var sentCall *image.RGBA // the picture the page has of what the call gets
	at := func(a []js.Value) image.Point { return image.Pt(a[0].Int(), a[1].Int()) }
	do := func(f func(a []js.Value)) js.Func {
		return js.FuncOf(func(_ js.Value, a []js.Value) any { f(a); d.Settle(); return nil })
	}
	open := func(f func(e *edit.Editor, a []js.Value)) js.Func { // only while the editor is
		return do(func(a []js.Value) {
			if d.Ed != nil {
				f(d.Ed, a)
			}
		})
	}
	js.Global().Set("screenCamDemo", map[string]any{
		"press":      open(func(e *edit.Editor, a []js.Value) { e.Press(at(a)) }),
		"move":       open(func(e *edit.Editor, a []js.Value) { e.Move(at(a), a[2].Bool()) }),
		"release":    open(func(e *edit.Editor, a []js.Value) { e.Release(at(a), a[2].Bool()) }),
		"button":     open(func(e *edit.Editor, a []js.Value) { e.Do(edit.Command(a[0].Int())) }),
		"hover":      open(func(e *edit.Editor, a []js.Value) { e.Hover(edit.Command(a[0].Int())) }),
		"key":        open(func(e *edit.Editor, a []js.Value) { e.Key(key(a[0].String(), a[1].Bool(), a[2].Bool())) }),
		"annotate":   do(func([]js.Value) { d.Annotate() }),
		"toggleFeed": do(func([]js.Value) { d.ToggleFeed() }),
		"restart":    do(func([]js.Value) { d, sentCall = demo.New(), nil }),
		// state is everything to draw. A picture is there only if it can have
		// changed.
		"state": js.FuncOf(func(js.Value, []js.Value) any {
			view := d.View()
			s := map[string]any{"status": d.Status(), "feed": d.Feed().String(), "blinks": d.Feed().Blinks(),
				"open": d.Ed != nil, "live": d.Feed().Blinks(), "typing": d.Ed != nil && d.Ed.Typing(), "view": picture(view)}
			if c := d.Call(); c != sentCall || d.Feed().Blinks() {
				s["call"], sentCall = picture(c), c
			}
			if d.Ed != nil {
				s["tool"] = int(d.Ed.Tool)
				s["bar"] = picture(d.Ed.Bar())
				var bs []any
				for _, b := range d.Ed.Buttons() {
					bs = append(bs, map[string]any{"cmd": int(b.Cmd), "name": b.Name, "group": b.Group, "on": b.On,
						"x": b.At.Min.X, "y": b.At.Min.Y, "w": b.At.Dx(), "h": b.At.Dy()})
				}
				s["buttons"] = bs
			}
			return s
		}),
	})
	select {}
}

func picture(img *image.RGBA) map[string]any {
	px := js.Global().Get("Uint8ClampedArray").New(len(img.Pix))
	js.CopyBytesToJS(px, img.Pix)
	return map[string]any{"w": img.Bounds().Dx(), "h": img.Bounds().Dy(), "px": px}
}

// key is a browser's key as the editor knows it.
func key(name string, ctrl, shift bool) edit.Key {
	k := edit.Key{Sym: map[string]uint32{"Enter": 0xff0d, "Escape": 0xff1b, "Backspace": 0xff08, "Delete": 0xffff}[name]}
	if r := []rune(name); len(r) == 1 {
		k.Rune = r[0]
	}
	if ctrl {
		k.Mods |= config.Ctrl
	}
	if shift {
		k.Mods |= config.Shift
	}
	return k
}

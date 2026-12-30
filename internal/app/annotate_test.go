package app

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
	"github.com/jezek/xgb/xtest"

	"github.com/gostega/screen-cam/internal/capture"
	"github.com/gostega/screen-cam/internal/config"
	"github.com/gostega/screen-cam/internal/shot"
	"github.com/gostega/screen-cam/internal/viewport"
	"github.com/gostega/screen-cam/internal/xui"
)

// marksWatcher stands in for the camera and counts pictures with any colour in
// them. The test screen is grey, so colour is a mark or part of the editor.
type marksWatcher struct{ frames, coloured, dark atomic.Int64 }

func (w *marksWatcher) Write(b []byte) error {
	const x0, x1 = 170, 1110
	n, dark := 0, 0
	for y := 4; y < OutH-4; y += 2 {
		for x := x0; x < x1; x += 2 {
			if v := b[OutW*OutH*5/4+(y/2)*(OutW/2)+x/2]; v > 160 {
				n++
			}
			if b[y*OutW+x] < 60 {
				dark++
			}
		}
	}
	w.frames.Add(1)
	if n > 20 {
		w.coloured.Add(1)
	}
	if dark > 20 {
		w.dark.Add(1)
	}
	return nil
}

// TestAnnotate marks up a frame with a fake mouse and keyboard, as a user
// would, with the camera loop running. scripts/e2e.sh also runs it under two
// compositors, where the camera could see the editor late and where a window
// manager has its own ideas about the keyboard focus.
func TestAnnotate(t *testing.T) {
	d := os.Getenv("SCREEN_CAM_TEST_DISPLAY")
	if d == "" || d != os.Getenv("DISPLAY") {
		t.Skip("needs SCREEN_CAM_TEST_DISPLAY=$DISPLAY on a throwaway display")
	}
	c, err := xgb.NewConn()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := xtest.Init(c); err != nil {
		t.Fatal(err)
	}
	s := xproto.Setup(c).DefaultScreen(c)
	window := func(x, y, w, h int, bg uint32, unmanaged uint32) xproto.Window {
		id, _ := xproto.NewWindowId(c)
		xproto.CreateWindow(c, s.RootDepth, id, s.Root, int16(x), int16(y), uint16(w), uint16(h), 0,
			xproto.WindowClassInputOutput, s.RootVisual, xproto.CwBackPixel|xproto.CwOverrideRedirect, []uint32{bg, unmanaged})
		xproto.MapWindow(c, id)
		c.Sync()
		return id
	}
	const grey = 0xe0e0e0
	// The window that has the keyboard first, then the grey test screen.
	other := window(50, 50, 200, 100, grey, 0)
	time.Sleep(500 * time.Millisecond)
	xproto.SetInputFocus(c, xproto.InputFocusPointerRoot, other, xproto.TimeCurrentTime)
	window(0, 0, int(s.WidthInPixels), int(s.HeightInPixels), grey, 1)

	dir := t.TempDir()
	a := &App{conf: config.Default(), presets: config.DefaultPresets(), active: 1, w: 640, h: 480,
		live: true, pinned: true, rect: viewport.Rect{X: 700, Y: 400, W: 640, H: 480},
		configPath: filepath.Join(dir, "config.json")}
	a.conf.ScreenshotDir = filepath.Join(dir, "shots")
	if a.ui, err = xui.New(xui.Events{Shortcut: a.onShortcut, Selected: a.onSelected}); err != nil {
		t.Fatal(err)
	}
	defer a.ui.Close()
	a.screenW, a.screenH = a.ui.ScreenSize()
	a.ui.SetOutline(true)
	a.ui.SetPinned(true)
	a.bindKeys()
	go a.ui.Run()
	a.ui.Move(a.rect)
	a.refresh()
	x, err := capture.Connect()
	if err != nil {
		t.Fatal(err)
	}
	camX, err := capture.Connect()
	if err != nil {
		t.Fatal(err)
	}
	w, stop := &marksWatcher{}, make(chan struct{})
	go a.runCamera(w, camX, stop)
	defer func() { close(stop); time.Sleep(50 * time.Millisecond) }()
	// Until it has a picture to hold, the camera sends its off card.
	for w.frames.Load() < 5 {
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(300 * time.Millisecond)

	setup := xproto.Setup(c)
	m, err := xproto.GetKeyboardMapping(c, setup.MinKeycode, byte(setup.MaxKeycode-setup.MinKeycode+1)).Reply()
	if err != nil {
		t.Fatal(err)
	}
	code := func(sym xproto.Keysym) byte {
		for i := 0; i < len(m.Keysyms); i += int(m.KeysymsPerKeycode) {
			if m.Keysyms[i] == sym {
				return byte(int(setup.MinKeycode) + i/int(m.KeysymsPerKeycode))
			}
		}
		t.Fatalf("no key for %#x", sym)
		return 0
	}
	fake := func(ev, detail byte, x, y int) {
		xtest.FakeInput(c, ev, detail, 0, s.Root, int16(x), int16(y), 0)
		c.Sync()
		time.Sleep(20 * time.Millisecond)
	}
	const ctrl, alt, shift = 0xffe3, 0xffe9, 0xffe1
	key := func(syms ...xproto.Keysym) { // the last with the others held
		for _, k := range syms {
			fake(xproto.KeyPress, code(k), 0, 0)
		}
		for i := range syms {
			fake(xproto.KeyRelease, code(syms[len(syms)-1-i]), 0, 0)
		}
	}
	drag := func(x0, y0, x1, y1 int) {
		fake(xproto.MotionNotify, 0, x0, y0)
		fake(xproto.ButtonPress, 1, 0, 0)
		fake(xproto.MotionNotify, 0, (x0+x1)/2, (y0+y1)/2)
		fake(xproto.MotionNotify, 0, x1, y1)
		fake(xproto.ButtonRelease, 1, 0, 0)
	}
	pixel := func(px, py int) color.RGBA {
		time.Sleep(60 * time.Millisecond) // a compositor's next picture
		b, err := x.Grab(x.Root(), px, py, 1, 1)
		if err != nil {
			t.Fatal(err)
		}
		return color.RGBA{b[2], b[1], b[0], 0xff}
	}
	// look writes the screen to $ANNOTATE_SHOTS, to look at.
	look := func(name string) {
		dir := os.Getenv("ANNOTATE_SHOTS")
		if dir == "" {
			return
		}
		b, err := x.Grab(x.Root(), 250, 250, 1200, 750)
		if err != nil {
			t.Fatal(err)
		}
		data, err := shot.PNG(b, 1200, 750)
		if err != nil {
			t.Fatal(err)
		}
		os.WriteFile(filepath.Join(dir, name+".png"), data, 0o644)
	}
	wait := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(3 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("timed out waiting for %s", what)
			}
		}
	}
	focus := func() xproto.Window {
		f, err := xproto.GetInputFocus(c).Reply()
		if err != nil {
			t.Fatal(err)
		}
		return f.Focus
	}
	pasted := func() image.Image {
		t.Helper()
		out, err := exec.Command("xclip", "-o", "-selection", "clipboard", "-t", "image/png").Output()
		if err != nil {
			t.Fatalf("nothing to paste: %v", err)
		}
		img, err := png.Decode(bytes.NewReader(out))
		if err != nil {
			t.Fatal(err)
		}
		return img
	}
	red, plain := color.RGBA{0xff, 0x4a, 0x3a, 0xff}, color.RGBA{0xe0, 0xe0, 0xe0, 0xff}
	rgb := func(img image.Image, x, y int) color.RGBA { return color.RGBAModel.Convert(img.At(x, y)).(color.RGBA) }

	// ---- the frame that is up, camera on ----
	before := focus()
	key(ctrl, alt, 'e')
	wait("the editor to take the keyboard", func() bool { return a.busy() && focus() != before })
	time.Sleep(900 * time.Millisecond) // the original is copied
	if img := pasted(); img.Bounds().Dx() != 640 || rgb(img, 100, 50) != plain {
		t.Errorf("the original isn't on the clipboard: %v, %v", img.Bounds(), rgb(img, 100, 50))
	}
	if p := pixel(705, 400+480+6+10); p != (color.RGBA{0x22, 0x2a, 0x2e, 0xff}) {
		t.Errorf("no toolbar under the frame: %v", p)
	}
	key('b')
	drag(800, 450, 1000, 600)
	wait("the box on screen", func() bool { return pixel(900, 450) == red })
	key('n')
	fake(xproto.MotionNotify, 0, 1200, 500)
	fake(xproto.ButtonPress, 1, 0, 0)
	fake(xproto.ButtonRelease, 1, 0, 0)
	time.Sleep(100 * time.Millisecond)
	look("marked")
	key(ctrl, alt, '=') // must not resize the frame under the editor
	if w := a.ui.Shown().W; w != 640 {
		t.Errorf("Ctrl+Alt+= made the frame %d wide while annotating", w)
	}
	key(0xff1b)
	time.Sleep(200 * time.Millisecond)
	if !a.busy() {
		t.Error("one Esc threw the marks away")
	}
	key(0xff0d)
	wait("Enter to close the editor", func() bool { return !a.busy() })
	img := pasted()
	if p := rgb(img, 200, 50); p != red {
		t.Errorf("the box isn't in the copied picture: %v", p)
	}
	if p := rgb(img, 500, 90); p.R > 0x40 && p != (color.RGBA{0xff, 0xff, 0xff, 0xff}) {
		t.Errorf("the number isn't in the copied picture: %v", p)
	}
	wait("the box to go from the screen", func() bool { return pixel(900, 450) == plain })
	if f := focus(); f != before {
		t.Errorf("the keyboard went to window %#x, not back to %#x", f, before)
	}
	time.Sleep(300 * time.Millisecond)

	// ---- the camera can be stopped meanwhile ----
	key(ctrl, alt, 'e')
	wait("the editor again", a.busy)
	time.Sleep(200 * time.Millisecond)
	seen, n, dark := w.coloured.Load(), w.frames.Load(), w.dark.Load()
	if seen > 0 || dark > 0 || n < 60 {
		t.Errorf("of %d camera pictures, %d have a mark in them and %d the toolbar", n, seen, dark)
	}
	key(0xff1b)
	wait("Esc to close", func() bool { return !a.busy() })

	// ---- closing: a slow compositor may still show the editor ----
	for range 6 {
		key(ctrl, alt, 'e')
		wait("the editor", func() bool { return a.busy() && pixel(705, 400+480+6+10) == color.RGBA{0x22, 0x2a, 0x2e, 0xff} })
		key('b')
		drag(800, 450, 1000, 600)
		wait("the box on screen", func() bool { return pixel(900, 450) == red })
		key(0xff1b)
		time.Sleep(50 * time.Millisecond)
		key(0xff1b)
		wait("Esc to close", func() bool { return !a.busy() })
		time.Sleep(150 * time.Millisecond)
	}
	if n := w.coloured.Load(); n > 0 {
		t.Errorf("closing the editor, %d camera pictures still had it", n)
	}
	key(ctrl, alt, 'e')
	wait("the editor again", a.busy)
	time.Sleep(200 * time.Millisecond)
	key(ctrl, alt, 'c')
	wait("the camera to stop", func() bool { a.mu.Lock(); defer a.mu.Unlock(); return !a.live })
	// Not compared exactly: a desktop may shade it.
	if p := pixel(700+320, 400-2); p.R < 0xa0 || p.G > 0x60 {
		t.Errorf("stopping the camera took the outline away from the editor: %v", p)
	}
	key(0xff1b)
	wait("Esc to close", func() bool { return !a.busy() })
	time.Sleep(200 * time.Millisecond)
	if r := a.ui.Shown(); r.W > 0 {
		t.Errorf("the frame is still up at %v", r)
	}

	// ---- nothing up: draw an area, then mark it, save, close ----
	key(ctrl, alt, 'e')
	wait("the crosshair", func() bool { a.mu.Lock(); defer a.mu.Unlock(); return a.selecting })
	time.Sleep(200 * time.Millisecond)
	drag(300, 300, 599, 499)
	wait("the editor on the area", a.busy)
	time.Sleep(500 * time.Millisecond)
	key('t')
	fake(xproto.MotionNotify, 0, 350, 400)
	fake(xproto.ButtonPress, 1, 0, 0)
	fake(xproto.ButtonRelease, 1, 0, 0)
	key('h')
	key(shift, 'i')
	key(0xff0d)
	key(ctrl, 's')
	var files []string
	wait("the file", func() bool {
		files, _ = filepath.Glob(filepath.Join(dir, "shots", "*.png"))
		return len(files) == 1
	})
	time.Sleep(200 * time.Millisecond)
	b, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	saved, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	reds := 0
	for y := range 200 {
		for x := range 300 {
			if rgb(saved, x, y) == red {
				reds++
			}
		}
	}
	if saved.Bounds().Dx() != 300 || saved.Bounds().Dy() != 200 || reds < 40 {
		t.Errorf("the saved picture is %v with %d red pixels of text", saved.Bounds(), reds)
	}
	key(0xff1b) // saved, so there is nothing to warn about
	wait("Esc after saving to close", func() bool { return !a.busy() })
	time.Sleep(200 * time.Millisecond)
	if a.ui.Shown().W > 0 {
		t.Error("the frame is still up after closing")
	}

	// ---- cancelling the selection cancels the lot ----
	key(ctrl, alt, 'e')
	wait("the crosshair", func() bool { a.mu.Lock(); defer a.mu.Unlock(); return a.selecting })
	time.Sleep(100 * time.Millisecond)
	key(0xff1b)
	time.Sleep(400 * time.Millisecond)
	if a.busy() || a.annotateNext {
		t.Error("cancelling the area left annotating on")
	}
}

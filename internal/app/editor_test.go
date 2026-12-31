package app

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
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

// The app starts itself to open an editor window. Under test, itself is this.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "edit" {
		if err := Edit(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	os.Exit(m.Run())
}

// desk is a throwaway display with a fake mouse and keyboard, a fake zenity,
// and settings of its own.
type desk struct {
	t       *testing.T
	c       *xgb.Conn
	x       *capture.X
	root    xproto.Window
	dir     string
	min     xproto.Keycode
	per     int
	keysyms []xproto.Keysym
}

func newDesk(t *testing.T) *desk {
	t.Helper()
	if d := os.Getenv("SCREEN_CAM_TEST_DISPLAY"); d == "" || d != os.Getenv("DISPLAY") {
		t.Skip("needs SCREEN_CAM_TEST_DISPLAY=$DISPLAY on a throwaway display")
	}
	c, err := xgb.NewConn()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	if err := xtest.Init(c); err != nil {
		t.Fatal(err)
	}
	x, err := capture.Connect()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(x.Close)
	s := xproto.Setup(c)
	m, err := xproto.GetKeyboardMapping(c, s.MinKeycode, byte(s.MaxKeycode-s.MinKeycode+1)).Reply()
	if err != nil {
		t.Fatal(err)
	}
	d := &desk{t: t, c: c, x: x, root: s.DefaultScreen(c).Root, dir: t.TempDir(), min: s.MinKeycode, per: int(m.KeysymsPerKeycode), keysyms: m.Keysyms}
	// zenity writes what it was asked to a file, and answers from another.
	bin := filepath.Join(d.dir, "bin")
	os.MkdirAll(bin, 0o755)
	os.WriteFile(filepath.Join(bin, "zenity"), []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" > '"+d.dir+"/asked'\nsleep 0.3\nwhile [ -f '"+d.dir+"/hold' ]; do sleep 0.05; done\n[ -f '"+d.dir+"/answer' ] || exit 1\ncat '"+d.dir+"/answer'\n"), 0o755)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(d.dir, "config"))
	os.MkdirAll(filepath.Join(d.dir, "config", "screen-cam"), 0o755)
	os.WriteFile(filepath.Join(d.dir, "config", "screen-cam", "config.json"), []byte(`{"screenshot_dir":"`+d.dir+`/shots"}`), 0o644)
	return d
}

// answer is what the next dialogs say; "" cancels them.
func (d *desk) answer(s string) {
	os.Remove(filepath.Join(d.dir, "asked"))
	if s == "" {
		os.Remove(filepath.Join(d.dir, "answer"))
		return
	}
	os.WriteFile(filepath.Join(d.dir, "answer"), []byte(s+"\n"), 0o644)
}

func (d *desk) asked() string {
	b, _ := os.ReadFile(filepath.Join(d.dir, "asked"))
	return string(b)
}

func (d *desk) wait(what string, ok func() bool) {
	d.t.Helper()
	for end := time.Now().Add(4 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			d.look("timeout")
			d.t.Fatalf("timed out waiting for %s; the windows are %q", what, d.titles())
		}
	}
}

func (d *desk) fake(ev, detail byte, x, y int) {
	xtest.FakeInput(d.c, ev, detail, 0, d.root, int16(x), int16(y), 0)
	d.c.Sync()
	time.Sleep(15 * time.Millisecond)
}

const kCtrl, kAlt, kShift = 0xffe3, 0xffe9, 0xffe1

func (d *desk) key(syms ...xproto.Keysym) { // the last with the others held
	d.t.Helper()
	code := func(sym xproto.Keysym) byte {
		for i, s := range d.keysyms {
			if s == sym {
				return byte(int(d.min) + i/d.per)
			}
		}
		d.t.Fatalf("no key for %#x", sym)
		return 0
	}
	for _, k := range syms {
		d.fake(xproto.KeyPress, code(k), 0, 0)
	}
	for i := range syms {
		d.fake(xproto.KeyRelease, code(syms[len(syms)-1-i]), 0, 0)
	}
}

func (d *desk) click(p image.Point, button byte) {
	d.fake(xproto.MotionNotify, 0, p.X, p.Y)
	d.fake(xproto.ButtonPress, button, 0, 0)
	d.fake(xproto.ButtonRelease, button, 0, 0)
}

func (d *desk) drag(a, b image.Point) {
	d.fake(xproto.MotionNotify, 0, a.X, a.Y)
	d.fake(xproto.ButtonPress, 1, 0, 0)
	d.fake(xproto.MotionNotify, 0, (a.X+b.X)/2, (a.Y+b.Y)/2)
	d.fake(xproto.MotionNotify, 0, b.X, b.Y)
	d.fake(xproto.ButtonRelease, 1, 0, 0)
}

// editors is each editor window's place on the screen, by title.
func (d *desk) editors() map[string]image.Rectangle {
	out := map[string]image.Rectangle{}
	atom := func(n string) xproto.Atom {
		r, err := xproto.InternAtom(d.c, false, uint16(len(n)), n).Reply()
		if err != nil {
			d.t.Fatal(err)
		}
		return r.Atom
	}
	name, utf8 := atom("_NET_WM_NAME"), atom("UTF8_STRING")
	var walk func(w xproto.Window)
	walk = func(w xproto.Window) {
		if r, err := xproto.GetProperty(d.c, false, w, name, utf8, 0, 256).Reply(); err == nil && strings.HasSuffix(string(r.Value), " - Screen Cam") {
			a, e1 := xproto.GetWindowAttributes(d.c, w).Reply()
			g, e2 := xproto.GetGeometry(d.c, xproto.Drawable(w)).Reply()
			o, e3 := xproto.TranslateCoordinates(d.c, w, d.root, 0, 0).Reply()
			if e1 == nil && e2 == nil && e3 == nil && a.MapState == xproto.MapStateViewable {
				out[string(r.Value)] = image.Rect(0, 0, int(g.Width), int(g.Height)).Add(image.Pt(int(o.DstX), int(o.DstY)))
			}
			return
		}
		if t, err := xproto.QueryTree(d.c, w).Reply(); err == nil {
			for _, k := range t.Children {
				walk(k)
			}
		}
	}
	walk(d.root)
	return out
}

func (d *desk) titles() (ts []string) {
	for t := range d.editors() {
		ts = append(ts, t)
	}
	return ts
}

// window waits for the editor window with a title, and for it to stop moving.
func (d *desk) window(title string) image.Rectangle {
	d.t.Helper()
	var at image.Rectangle
	d.wait("the window "+title, func() bool {
		was := at
		at = d.editors()[title]
		time.Sleep(60 * time.Millisecond)
		return !at.Empty() && at == was
	})
	return at
}

func (d *desk) pixel(p image.Point) color.RGBA {
	time.Sleep(80 * time.Millisecond) // a compositor's next picture
	b, err := d.x.Grab(d.x.Root(), p.X, p.Y, 1, 1)
	if err != nil {
		d.t.Fatal(err)
	}
	return color.RGBA{b[2], b[1], b[0], 0xff}
}

// look writes the screen to $ANNOTATE_SHOTS, to look at.
func (d *desk) look(name string) {
	dir := os.Getenv("ANNOTATE_SHOTS")
	if dir == "" {
		return
	}
	time.Sleep(150 * time.Millisecond)
	if b, err := d.x.Grab(d.x.Root(), 0, 0, 2560, 1440); err == nil {
		if data, err := shot.PNG(b, 2560, 1440); err == nil {
			os.WriteFile(filepath.Join(dir, name+".png"), data, 0o644)
		}
	}
}

func (d *desk) pasted() image.Image {
	out, err := exec.Command("xclip", "-o", "-selection", "clipboard", "-t", "image/png").Output()
	if err != nil {
		return nil
	}
	img, err := png.Decode(bytes.NewReader(out))
	if err != nil {
		d.t.Fatal(err)
	}
	return img
}

func at(img image.Image, x, y int) color.RGBA {
	return color.RGBAModel.Convert(img.At(x, y)).(color.RGBA)
}

func reddish(c color.RGBA) bool { return c.R > 0xd0 && c.G < 0x80 && c.B < 0x80 }

// page is a light picture with a dark band across the top.
func page(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			c := color.RGBA{0xe8, 0xe8, 0xe8, 0xff}
			if y < 40 {
				c = color.RGBA{0x24, 0x40, 0x4c, 0xff}
			}
			img.SetRGBA(x, y, c)
		}
	}
	return img
}

func (d *desk) file(name string) image.Image {
	d.t.Helper()
	b, err := os.ReadFile(filepath.Join(d.dir, name))
	if err != nil {
		d.t.Fatal(err)
	}
	img, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		d.t.Fatal(err)
	}
	return img
}

// TestEditorWindow opens a photo as the file manager would, with no tray app
// running, and uses the window as a person would.
func TestEditorWindow(t *testing.T) {
	d := newDesk(t)
	plan := filepath.Join(d.dir, "plan.jpg")
	f, _ := os.Create(plan)
	jpeg.Encode(f, page(600, 400), &jpeg.Options{Quality: 95})
	f.Close()
	original, _ := os.ReadFile(plan)

	cmd := exec.Command(self, "edit", plan)
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	go func() { cmd.Wait(); close(exited) }()
	t.Cleanup(func() { cmd.Process.Kill() })

	w := d.window("plan.jpg - Screen Cam")
	if w.Dx() != 656 || w.Dy() != 522 {
		t.Errorf("the window is %v", w.Size())
	}
	if comm, _ := os.ReadFile(fmt.Sprintf("/proc/%d/comm", cmd.Process.Pid)); string(comm) != editorComm+"\n" {
		t.Errorf("the process is called %q", comm)
	}
	d.fake(xproto.MotionNotify, 0, w.Min.X+300, w.Min.Y+300) // no window manager: the keyboard follows the mouse
	d.wait("the original on the clipboard", func() bool { p := d.pasted(); return p != nil && p.Bounds().Dx() == 600 })
	pic := w.Min.Add(image.Pt((656-600)/2, 66+(522-66-24-400)/2)) // the picture's corner, centred
	on := func(x, y int) image.Point { return pic.Add(image.Pt(x, y)) }

	// ---- draw, and Ctrl+S twice ----
	d.key('b')
	d.drag(on(100, 100), on(300, 250))
	d.wait("the box on screen", func() bool { return reddish(d.pixel(on(200, 100))) })
	d.window("plan.jpg (not saved) - Screen Cam")
	d.key(kCtrl, 's')
	d.window("plan_marked.png - Screen Cam")
	if c := at(d.file("shots/plan_marked.png"), 200, 100); !reddish(c) {
		t.Errorf("the box isn't in the saved copy: %v", c)
	}
	d.key('n')
	d.click(on(400, 300), 1)
	d.window("plan_marked.png (not saved) - Screen Cam")
	d.look("window")
	d.key(kCtrl, 's')
	d.window("plan_marked.png - Screen Cam")
	if c := at(d.file("shots/plan_marked.png"), 392, 300); c.R > 0x40 {
		t.Errorf("the number isn't in the saved copy: %v", c)
	}
	if made, _ := filepath.Glob(filepath.Join(d.dir, "shots", "*")); len(made) != 1 {
		t.Errorf("saving twice made %v", made)
	}
	if now, _ := os.ReadFile(plan); !bytes.Equal(now, original) {
		t.Fatal("Ctrl+S changed the original")
	}

	// ---- File > Save over original…, by mouse, cancelled and then not ----
	saveOver := func() {
		d.click(w.Min.Add(image.Pt(15, 12)), 1)
		d.look("menu")
		d.click(w.Min.Add(image.Pt(60, 26+4+27*5+9+13)), 1)
		d.wait("the question", func() bool { return strings.Contains(d.asked(), "plan.jpg") })
		time.Sleep(500 * time.Millisecond)
	}
	d.answer("")
	saveOver()
	if now, _ := os.ReadFile(plan); !bytes.Equal(now, original) {
		t.Fatal("a cancelled Save over original changed it")
	}
	d.answer("yes")
	saveOver()
	d.window("plan.jpg - Screen Cam")
	b, _ := os.ReadFile(plan)
	if _, kind, err := image.Decode(bytes.NewReader(b)); err != nil || kind != "jpeg" || !reddish(at(d.file("plan.jpg"), 200, 100)) {
		t.Errorf("the original is now a %s, %v, without the box?", kind, err)
	}

	// ---- zoomed in, marks go where they are drawn ----
	d.fake(xproto.KeyPress, 37, 0, 0) // left Ctrl
	d.click(on(300, 200), 4)
	d.fake(xproto.KeyRelease, 37, 0, 0)
	d.key('h')
	d.drag(on(300, 200), on(400, 260)) // 50 by 30 at twice the size
	d.look("zoomed")
	d.key(kCtrl, '0')
	d.answer(filepath.Join(d.dir, "as.bmp"))
	d.key(kCtrl, kShift, 's')
	d.window("as.bmp - Screen Cam")
	img := d.file("as.bmp")
	if in, out := at(img, 340, 225), at(img, 355, 235); in.B > 0x60 || out.B < 0xd0 {
		t.Errorf("drawn at twice the size, inside is %v and outside %v", in, out)
	}
	if q := d.asked(); !strings.Contains(q, "--save") || !strings.Contains(q, "plan_marked.png") {
		t.Errorf("Save as asked %q", q)
	}

	// ---- another image, from the clipboard, in its own window ----
	d.key(kCtrl, 'c')
	d.wait("the marked picture on the clipboard", func() bool { p := d.pasted(); return p != nil && reddish(at(p, 200, 100)) })
	d.key(kCtrl, 'v')
	d.wait("a second window", func() bool { return len(d.editors()) == 2 })
	d.look("two")
	var second image.Rectangle
	for title, r := range d.editors() {
		if strings.HasPrefix(title, "screen-cam_") {
			second = r
		}
	}
	if second.Empty() {
		t.Fatalf("the windows are %q", d.titles())
	}
	d.fake(xproto.MotionNotify, 0, second.Max.X-30, second.Max.Y-60)
	time.Sleep(200 * time.Millisecond)
	d.key(0xff1b) // no marks, so once is enough
	d.wait("the second window to close", func() bool { return len(d.editors()) == 1 })

	// ---- closing with a mark to lose takes two ----
	d.fake(xproto.MotionNotify, 0, w.Min.X+300, w.Min.Y+300)
	time.Sleep(200 * time.Millisecond)
	d.key('a')
	d.drag(on(50, 350), on(150, 300))
	d.key(0xff1b)
	time.Sleep(200 * time.Millisecond)
	if len(d.editors()) != 1 {
		t.Fatal("one Esc threw a mark away")
	}
	d.look("warned")
	d.key(0xff1b)
	d.wait("the window to close", func() bool { return len(d.editors()) == 0 })

	// ---- what was copied can still be pasted, until something else is ----
	time.Sleep(300 * time.Millisecond)
	if p := d.pasted(); p == nil || !reddish(at(p, 200, 100)) {
		t.Error("closing the window took the picture off the clipboard")
	}
	x := exec.Command("xclip", "-selection", "clipboard", "-i")
	x.Stdin = strings.NewReader("text")
	x.Run()
	select {
	case <-exited:
	case <-time.After(3 * time.Second):
		t.Error("the editor is still running with nothing to do")
	}
}

// TestEditorCommand is the ways to start one that don't end in a window, and
// a picture too large for the screen.
func TestEditorCommand(t *testing.T) {
	d := newDesk(t)
	run := func(args ...string) (string, *exec.Cmd) {
		var out strings.Builder
		cmd := exec.Command(self, append([]string{"edit"}, args...)...)
		cmd.Stderr = &out
		done := make(chan error, 1)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		go func() { done <- cmd.Wait() }()
		select {
		case <-done:
			return out.String(), nil
		case <-time.After(1500 * time.Millisecond):
			t.Cleanup(func() { cmd.Process.Signal(syscall.SIGKILL) })
			return "", cmd
		}
	}
	x := exec.Command("xclip", "-selection", "clipboard", "-i")
	x.Stdin = strings.NewReader("text")
	x.Run()
	if out, _ := run("--clipboard"); !strings.Contains(out, "no image on the clipboard") {
		t.Errorf("with text on the clipboard: %q", out)
	}
	if out, _ := run(filepath.Join(d.dir, "gone.png")); !strings.Contains(out, "no such file") {
		t.Errorf("with no file: %q", out)
	}
	d.answer("")
	if out, cmd := run(); out != "" || cmd != nil || !strings.Contains(d.asked(), "--file-selection") {
		t.Errorf("cancelling the file dialog: %q, asked %q", out, d.asked())
	}
	big := filepath.Join(d.dir, "big.png")
	data, _ := shot.Encode(page(4000, 3000))
	os.WriteFile(big, data, 0o644)
	d.answer(big)
	if out, cmd := run(); cmd == nil {
		t.Fatalf("choosing a file: %q", out)
	}
	if w := d.window("big.png - Screen Cam"); w.Dx() != 1500 || w.Dy() != 950 {
		t.Errorf("a 4000x3000 picture opens in %v", w.Size())
	}
	d.look("big")
}

// app is the tray app without its tray, showing a pinned 640x480 frame at
// 700,400 on a grey backdrop.
func (d *desk) app() (*App, xproto.Window) {
	d.t.Helper()
	s := xproto.Setup(d.c).DefaultScreen(d.c)
	back, _ := xproto.NewWindowId(d.c)
	xproto.CreateWindow(d.c, s.RootDepth, back, s.Root, 0, 0, s.WidthInPixels, s.HeightInPixels, 0,
		xproto.WindowClassInputOutput, s.RootVisual, xproto.CwBackPixel|xproto.CwOverrideRedirect, []uint32{0xe0e0e0, 1})
	xproto.MapWindow(d.c, back)
	d.c.Sync()

	a := &App{conf: config.Default(), presets: config.DefaultPresets(), active: 1, w: 640, h: 480, pinned: true, waiting: true,
		rect: viewport.Rect{X: 700, Y: 400, W: 640, H: 480}, configPath: filepath.Join(d.dir, "config", "screen-cam", "config.json")}
	var err error
	if a.ui, err = xui.New(xui.Events{Shortcut: a.onShortcut, Selected: a.onSelected}); err != nil {
		d.t.Fatal(err)
	}
	a.screenW, a.screenH = a.ui.ScreenSize()
	a.ui.SetOutline(true)
	a.ui.SetPinned(true)
	a.bindKeys()
	go a.ui.Run()
	a.ui.Move(a.rect)
	a.refresh()
	return a, back
}

// The buttons on the bar under app's frame, 6 below it.
var (
	feedButton   = image.Pt(697+561, 886+20)
	markupButton = image.Pt(697+595, 886+20)
	toWindow     = image.Pt(697+636, 886+20)
)

// TestAnnotateMovesToAWindow goes from the frame to a window, by the button
// on the bar with marks and their undo kept, and then by the preference.
func TestAnnotateMovesToAWindow(t *testing.T) {
	d := newDesk(t)
	a, back := d.app()
	defer a.ui.Close()
	time.Sleep(300 * time.Millisecond)

	d.key(kCtrl, kAlt, 'e')
	d.wait("the editor", a.busy)
	time.Sleep(700 * time.Millisecond)
	d.key('b')
	d.drag(image.Pt(800, 450), image.Pt(1000, 600))
	d.key('n')
	d.click(image.Pt(1200, 500), 1)
	d.look("inplace")
	d.click(toWindow, 1)
	d.wait("a window", func() bool { return len(d.editors()) == 1 })
	d.wait("the editor on the frame to go", func() bool { return !a.busy() })
	xproto.UnmapWindow(d.c, back) // it is over everything
	d.c.Sync()
	time.Sleep(300 * time.Millisecond)
	if r := a.ui.Shown(); r.W > 0 {
		t.Errorf("the frame is still up at %v", r)
	}
	title := d.titles()[0]
	if !strings.HasPrefix(title, "screen-cam_") || !strings.HasSuffix(title, ".png (not saved) - Screen Cam") {
		t.Errorf("the title is %q", title)
	}
	w := d.window(title)
	d.fake(xproto.MotionNotify, 0, w.Min.X+w.Dx()/2, w.Max.Y-60)
	d.look("moved")
	d.key(kCtrl, 'z') // undo reaches back to before the move
	d.key(kCtrl, 's')
	var made []string
	d.wait("the file", func() bool { made, _ = filepath.Glob(filepath.Join(d.dir, "shots", "*.png")); return len(made) == 1 })
	time.Sleep(200 * time.Millisecond)
	img := d.file(filepath.Join("shots", filepath.Base(made[0])))
	if img.Bounds().Dx() != 640 || !reddish(at(img, 200, 50)) || at(img, 492, 100).R < 0x80 {
		t.Errorf("saved %v, with the box %v and where the undone number was %v", img.Bounds(), at(img, 200, 50), at(img, 492, 100))
	}
	d.key(0xff1b)
	d.wait("the window to close", func() bool { return len(d.editors()) == 0 })

	// ---- the preference ----
	xproto.MapWindow(d.c, back)
	d.c.Sync()
	a.setAnnotateInWindow(true)
	if c, err := config.LoadConfig(a.configPath); err != nil || !c.AnnotateInWindow {
		t.Errorf("the preference wasn't kept: %v", err)
	}
	a.mu.Lock()
	a.waiting = true
	a.mu.Unlock()
	a.ui.Move(a.rect)
	time.Sleep(200 * time.Millisecond)
	d.key(kCtrl, kAlt, 'e')
	d.wait("a window", func() bool { return len(d.editors()) == 1 })
	d.wait("the frame to be let go", func() bool { return !a.busy() })
	if p := d.pasted(); p == nil || p.Bounds().Dx() != 640 {
		t.Error("the original isn't on the clipboard")
	}
	if p := d.pasted(); p != nil {
		for _, q := range []image.Point{{0, 0}, {639, 479}, {320, 240}} {
			if c := at(p, q.X, q.Y); c.R < 0xb0 || c.R != c.G {
				t.Errorf("the original has %v at %v: something of ours?", c, q)
			}
		}
	}
	xproto.UnmapWindow(d.c, back)
	d.c.Sync()
	w = d.window(d.titles()[0])
	d.fake(xproto.MotionNotify, 0, w.Min.X+w.Dx()/2, w.Max.Y-60)
	time.Sleep(200 * time.Millisecond)
	d.key(0xff1b)
	d.wait("the window to close", func() bool { return len(d.editors()) == 0 })
}

// TestDialogs shows each dialog with the real zenity, which must accept what
// it is asked. A rejected option exits at once, with an error.
func TestDialogs(t *testing.T) {
	d := newDesk(t)
	path := os.Getenv("PATH")
	bin := path[:strings.Index(path, ":")]
	os.Setenv("PATH", path[len(bin)+1:])
	zenity, err := exec.LookPath("zenity")
	if err != nil {
		t.Skip("needs zenity")
	}
	os.Setenv("PATH", path)
	// The real one, but saying which process it is, so only that is stopped.
	pid := filepath.Join(d.dir, "pid")
	os.WriteFile(filepath.Join(bin, "zenity"), []byte("#!/bin/sh\necho $$ > '"+pid+"'\nexec '"+zenity+"' \"$@\"\n"), 0o755)
	pic := filepath.Join(d.dir, "a <b> & 日本.png")
	os.WriteFile(pic, nil, 0o644)
	for name, ask := range map[string]func() (string, bool, error){
		"open":    func() (string, bool, error) { return askImage(d.dir) },
		"save":    func() (string, bool, error) { return askSave(pic) },
		"replace": func() (string, bool, error) { return askReplace(pic, "Save over it") },
		"folder":  func() (string, bool, error) { return askFolder(d.dir) },
	} {
		done := make(chan error, 1)
		go func() { _, _, err := ask(); done <- err }()
		select {
		case err := <-done:
			t.Errorf("%s: closed by itself, %v", name, err)
		case <-time.After(2 * time.Second):
			d.look("dialog-" + name)
			b, _ := os.ReadFile(pid)
			n, err := strconv.Atoi(strings.TrimSpace(string(b)))
			if err != nil {
				t.Fatal(err)
			}
			syscall.Kill(n, syscall.SIGTERM)
			<-done
		}
	}
}

// TestSavingPreferences is "Ask where to save each time" and "Annotate every
// screenshot", alone and together.
func TestSavingPreferences(t *testing.T) {
	d := newDesk(t)
	a, _ := d.app()
	defer a.ui.Close()
	a.conf.ScreenshotDir = filepath.Join(d.dir, "shots")
	time.Sleep(300 * time.Millisecond)
	shots := func() int { m, _ := filepath.Glob(filepath.Join(d.dir, "shots", "*")); return len(m) }
	set := func(f func(c *config.Config)) {
		a.mu.Lock()
		f(&a.conf)
		a.mu.Unlock()
	}
	hold := filepath.Join(d.dir, "hold")
	idle := func() { // as if the frame had just been drawn and were waiting
		a.mu.Lock()
		a.waiting = true
		a.mu.Unlock()
		a.ui.Move(a.rect)
		time.Sleep(200 * time.Millisecond)
	}

	// ---- annotate every screenshot, in place: the unmarked file comes first ----
	a.setAnnotateShots(true)
	if c, err := config.LoadConfig(a.configPath); err != nil || !c.AnnotateShots {
		t.Errorf("the preference wasn't kept: %v", err)
	}
	d.key(kCtrl, kAlt, 'x')
	d.wait("the editor", func() bool { return a.busy() && shots() == 1 })
	time.Sleep(700 * time.Millisecond)
	d.look("after-shot")
	first, _ := filepath.Glob(filepath.Join(d.dir, "shots", "*.png"))
	d.key('b')
	d.drag(image.Pt(800, 450), image.Pt(1000, 600))
	drawn := time.Now()
	d.wait("the box on screen", func() bool { return reddish(d.pixel(image.Pt(900, 450))) })
	t.Logf("the box took %v to show", time.Since(drawn).Round(time.Millisecond))
	if p := d.pasted(); p == nil || reddish(at(p, 200, 50)) {
		t.Error("the unmarked picture isn't on the clipboard")
	}
	if c := at(d.file("shots/"+filepath.Base(first[0])), 200, 50); c.R != 0xe0 || c.G != 0xe0 {
		t.Errorf("the first file isn't the plain picture: %v", c)
	}

	// ---- ask where to save, in place: the picture makes way for the dialog ----
	set(func(c *config.Config) { c.AskWhere = true })
	os.WriteFile(hold, nil, 0o644)
	d.answer(filepath.Join(d.dir, "chosen.jpg"))
	d.key(kCtrl, 's')
	d.wait("the dialog", func() bool { return strings.Contains(d.asked(), "--save") })
	if !strings.Contains(d.asked(), "--filename="+filepath.Join(d.dir, "shots", "screen-cam_")) {
		t.Errorf("it asked %q", d.asked())
	}
	d.wait("the picture to make way", func() bool { return !reddish(d.pixel(image.Pt(900, 450))) })
	d.look("asking")
	os.Remove(hold)
	d.wait("the chosen file", func() bool { _, err := os.Stat(filepath.Join(d.dir, "chosen.jpg")); return err == nil })
	time.Sleep(300 * time.Millisecond)
	if c := at(d.file("chosen.jpg"), 200, 50); !reddish(c) {
		t.Errorf("the box isn't in the chosen file: %v", c)
	}
	d.wait("the picture to come back", func() bool { return reddish(d.pixel(image.Pt(900, 450))) })
	d.look("saved")
	d.key(0xff1b) // saved, so one is enough; and the keyboard came back
	d.wait("Esc to close", func() bool { return !a.busy() })
	if n := shots(); n != 1 {
		t.Errorf("%d files in the screenshot folder", n)
	}

	// ---- cancelled: nothing is saved, and the marks still count as unsaved ----
	idle()
	d.key(kCtrl, kAlt, 'e')
	d.wait("the editor", a.busy)
	time.Sleep(700 * time.Millisecond)
	d.key('b')
	d.drag(image.Pt(800, 450), image.Pt(1000, 600))
	d.answer("")
	d.key(kCtrl, 's')
	d.wait("the dialog", func() bool { return d.asked() != "" })
	time.Sleep(600 * time.Millisecond)
	d.key(0xff1b)
	time.Sleep(200 * time.Millisecond)
	if !a.busy() {
		t.Error("cancelling the dialog counted as saving")
	}
	d.key(0xff1b)
	d.wait("Esc to close", func() bool { return !a.busy() })

	// ---- both: Ctrl+Alt+X asks about the plain picture, then opens the editor ----
	idle()
	d.answer(filepath.Join(d.dir, "plain.png"))
	d.key(kCtrl, kAlt, 'x')
	d.wait("the plain file", func() bool { _, err := os.Stat(filepath.Join(d.dir, "plain.png")); return err == nil })
	d.wait("the editor", a.busy)
	time.Sleep(900 * time.Millisecond)
	d.key(0xff1b)
	d.wait("Esc to close", func() bool { return !a.busy() })

	// ---- only asking: no editor; cancelling keeps the copy; no folder also asks ----
	set(func(c *config.Config) { c.AnnotateShots, c.AskWhere, c.ScreenshotDir = false, false, "" })
	idle()
	d.answer("")
	os.WriteFile(hold, nil, 0o644)
	d.key(kCtrl, kAlt, 'x')
	d.wait("the dialog", func() bool { return strings.Contains(d.asked(), "--save") })
	os.Remove(filepath.Join(d.dir, "asked"))
	d.key(kCtrl, kAlt, 'x') // as holding the key down does
	time.Sleep(300 * time.Millisecond)
	os.Remove(hold)
	time.Sleep(700 * time.Millisecond)
	if d.asked() != "" {
		t.Error("a second dialog opened")
	}
	if a.busy() {
		t.Error("the editor opened")
	}
	if p := d.pasted(); p == nil || p.Bounds().Dx() != 640 {
		t.Error("the screenshot wasn't copied")
	}

	// ---- an area drawn with Ctrl+Shift+Space opens the editor, and saves nothing ----
	set(func(c *config.Config) { c.AnnotateShots, c.ScreenshotDir = true, filepath.Join(d.dir, "shots") })
	time.Sleep(2500 * time.Millisecond) // the frame goes by itself
	d.key(kCtrl, kShift, ' ')
	d.wait("the crosshair", func() bool { a.mu.Lock(); defer a.mu.Unlock(); return a.selecting })
	time.Sleep(200 * time.Millisecond)
	d.drag(image.Pt(300, 300), image.Pt(599, 499))
	d.wait("the editor", a.busy)
	d.wait("the area on the clipboard", func() bool { p := d.pasted(); return p != nil && p.Bounds().Dx() == 300 })
	time.Sleep(500 * time.Millisecond)
	d.key(0xff1b)
	d.wait("Esc to close", func() bool { return !a.busy() })
	if n := shots(); n != 1 {
		t.Errorf("%d files in the screenshot folder", n)
	}

	// ---- and in a window ----
	set(func(c *config.Config) { c.AnnotateInWindow = true })
	idle()
	d.key(kCtrl, kAlt, 'x')
	d.wait("a window", func() bool { return len(d.editors()) == 1 && !a.busy() })
	if n := shots(); n != 2 {
		t.Errorf("%d files in the screenshot folder", n)
	}
}

// TestWindowAsksWhere is Ctrl+S in a window with "Ask where to save each time".
func TestWindowAsksWhere(t *testing.T) {
	d := newDesk(t)
	os.WriteFile(filepath.Join(d.dir, "config", "screen-cam", "config.json"), []byte(`{"screenshot_dir":"`+d.dir+`/shots","ask_where_to_save":true}`), 0o644)
	data, _ := shot.Encode(page(600, 400))
	os.WriteFile(filepath.Join(d.dir, "plan.png"), data, 0o644)
	cmd := exec.Command(self, "edit", filepath.Join(d.dir, "plan.png"))
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	w := d.window("plan.png - Screen Cam")
	d.fake(xproto.MotionNotify, 0, w.Min.X+300, w.Min.Y+300)
	time.Sleep(300 * time.Millisecond)
	for _, name := range []string{"one.png", "two.png"} { // each time
		d.answer(filepath.Join(d.dir, name))
		d.key(kCtrl, 's')
		d.window(name + " - Screen Cam")
	}
	if q := d.asked(); !strings.Contains(q, "one.png") {
		t.Errorf("the second time it suggested %q", q)
	}
	if _, err := os.Stat(filepath.Join(d.dir, "shots")); err == nil {
		t.Error("asking made the screenshot folder")
	}
}

// callWatcher stands in for the camera. It keeps the last picture a call would
// see, and counts those with a mark in them, those with something dark, and
// those of the bare screen: nothing hidden, and not the off card.
type callWatcher struct {
	mu                 sync.Mutex
	last               []byte
	marked, dark, bare int
}

// plain is whether the last picture was the grey test screen and nothing else.
// It leaves out the edges, where Muffin puts the outline's shadow.
func (w *callWatcher) plain() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.last == nil {
		return false
	}
	for y := 40; y < OutH-40; y += 8 {
		for x := 200; x < 1080; x += 8 {
			if l := w.last[y*OutW+x]; l < 190 || l > 225 {
				return false
			}
		}
	}
	return true
}

func (w *callWatcher) Write(b []byte) error {
	marked, dark := 0, 0
	for y := 4; y < OutH-4; y += 2 {
		for x := 170; x < 1110; x += 2 {
			if b[OutW*OutH*5/4+(y/2)*(OutW/2)+x/2] > 160 {
				marked++
			}
			if b[y*OutW+x] < 60 {
				dark++
			}
		}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.last = append(w.last[:0], b...)
	if marked > 20 {
		w.marked++
	}
	if dark > 20 {
		w.dark++
	}
	if marked <= 20 && dark <= 20 {
		w.bare++
	}
	return nil
}

func (w *callWatcher) bares() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.bare
}

// off is whether a call sees the off card.
func (w *callWatcher) off() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.last != nil && w.last[20*OutW+20] < 60 && w.last[(OutH-20)*OutW+OutW/2] < 60
}

func (w *callWatcher) counts() (marked, dark int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.marked, w.dark
}

// red is whether a call sees red at x, y of a 640x480 frame.
func (w *callWatcher) red(x, y int) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.last == nil {
		return false
	}
	x, y = 160+x*3/2, y*3/2
	return w.last[OutW*OutH*5/4+(y/2)*(OutW/2)+x/2] > 160
}

// luma is how light x, y of the frame is on a call.
func (w *callWatcher) luma(x, y int) byte {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.last[y*3/2*OutW+160+x*3/2]
}

// TestMarkupOnFeed is what a call sees while the frame is annotated, and as the
// editor closes. The rule it holds the app to: once something has been hidden, a
// call never sees that place without it, unless it was looking at it before.
func TestMarkupOnFeed(t *testing.T) {
	d := newDesk(t)
	a, _ := d.app()
	defer a.ui.Close()
	a.mu.Lock()
	a.waiting, a.live = false, true
	a.mu.Unlock()
	camX, err := capture.Connect()
	if err != nil {
		t.Fatal(err)
	}
	w, stop := &callWatcher{}, make(chan struct{})
	go a.runCamera(w, camX, stop)
	defer func() { close(stop); time.Sleep(50 * time.Millisecond) }()
	// Windows from an earlier test may be there until a compositor draws ours.
	d.wait("the camera to see the grey screen", w.plain)
	const ticks = 200 * time.Millisecond // several camera pictures
	live := func() bool { a.mu.Lock(); defer a.mu.Unlock(); return a.live }
	open := func() {
		t.Helper()
		d.key(kCtrl, kAlt, 'e')
		d.wait("the editor", a.busy)
		d.wait("the bar", func() bool { return d.pixel(image.Pt(1380, 890)) == color.RGBA{0x22, 0x2a, 0x2e, 0xff} })
		time.Sleep(700 * time.Millisecond)
	}
	box := func() {
		d.key('b')
		d.drag(image.Pt(800, 450), image.Pt(1000, 600))
	}
	boxOnCall := func() bool { return w.red(200, 50) }
	esc := func() {
		t.Helper()
		d.key(0xff1b)
		time.Sleep(100 * time.Millisecond)
		d.key(0xff1b)
		d.wait("Esc to close", func() bool { return !a.busy() })
	}

	// ---- annotating starts while live: the call sees none of it ----
	m0, dark0 := w.counts()
	open()
	d.look("paused")
	box()
	time.Sleep(ticks)
	if m, dark := w.counts(); m > m0 || dark > dark0 {
		t.Errorf("before the button was pressed, a call saw the marks %d times and the toolbar %d", m-m0, dark-dark0)
	}

	// ---- markup on: the marks as they are drawn, and nothing else ----
	d.click(markupButton, 1)
	d.wait("the box on the call", boxOnCall)
	d.look("markup")
	d.fake(xproto.MotionNotify, 0, 1050, 700) // half way through drawing one
	d.fake(xproto.ButtonPress, 1, 0, 0)
	d.fake(xproto.MotionNotify, 0, 1150, 750)
	d.fake(xproto.MotionNotify, 0, 1200, 800)
	d.wait("the half-drawn box on the call", func() bool { return w.red(420, 300) })
	d.fake(xproto.ButtonRelease, 1, 0, 0)
	time.Sleep(ticks)
	if _, dark := w.counts(); dark > dark0 { // the dashes round it are partly black
		t.Errorf("a call saw something that isn't a mark %d times", dark-dark0)
	}

	// ---- two quick presses are two presses ----
	d.fake(xproto.MotionNotify, 0, markupButton.X, markupButton.Y)
	for range 4 {
		xtest.FakeInput(d.c, xproto.ButtonPress, 1, 0, d.root, 0, 0, 0)
		xtest.FakeInput(d.c, xproto.ButtonRelease, 1, 0, d.root, 0, 0, 0)
	}
	d.c.Sync()
	time.Sleep(2 * ticks)
	if !boxOnCall() {
		t.Error("four quick presses of the markup button left the markup off")
	}

	// ---- off, change something, on: never the picture from before ----
	d.click(markupButton, 1)
	d.wait("the marks to leave the call", w.plain) // it had seen this before
	d.key(kCtrl, 'z')
	d.key(kCtrl, 'z')
	time.Sleep(ticks)
	before, _ := w.counts()
	d.click(markupButton, 1)
	time.Sleep(2 * ticks)
	if after, _ := w.counts(); after != before {
		t.Errorf("switching it on showed %d pictures with marks that had been taken away", after-before)
	}

	// ---- the feed off and on: marks at once, and never without them ----
	box()
	d.wait("the box on the call", boxOnCall)
	d.key(kCtrl, kAlt, 'c')
	d.wait("the off card", w.off)
	d.look("feed-off")
	bare := w.bares()
	d.click(feedButton, 1)
	d.wait("the box on the call", boxOnCall)
	d.click(markupButton, 1)
	d.wait("the off card, as there is no earlier picture", w.off)
	d.look("paused-with-nothing-earlier")

	// ---- closing from there: a call has never seen it bare, so not now ----
	esc()
	time.Sleep(3 * ticks)
	if live() || !w.off() {
		t.Error("closing went live on something a call had only seen marked")
	}
	d.look("closed")
	if n := w.bares() - bare; n > 0 {
		t.Errorf("a call saw it without its marks %d times", n)
	}

	// ---- someone making sure it is off must not turn it on ----
	a.mu.Lock()
	a.wentOffAt = time.Now()
	a.mu.Unlock()
	d.key(kCtrl, kAlt, 'c')
	time.Sleep(ticks)
	if live() {
		t.Error("the shortcut straight after closing went live")
	}
	time.Sleep(tooSoon)
	d.key(kCtrl, kAlt, 'c')
	d.wait("the live picture", w.plain)
	d.look("live")

	// ---- prepared first, with the feed off ----
	d.key(kCtrl, kAlt, 'c')
	d.wait("the off card", w.off)
	a.mu.Lock()
	a.waiting = true // so there is a frame to annotate
	a.mu.Unlock()
	a.ui.Move(a.rect)
	open()
	box()
	bare = w.bares()
	d.click(feedButton, 1)
	d.wait("the box on the call", boxOnCall)
	d.key(0xff0d) // copies and closes
	d.wait("Enter to close", func() bool { return !a.busy() })
	d.wait("the off card", w.off)
	time.Sleep(3 * ticks)
	if n := w.bares() - bare; n > 0 || live() {
		t.Errorf("prepared, shown and closed: a call saw it without its marks %d times; still live: %v", n, live())
	}
	d.wait("the frame to go by itself", func() bool { return a.ui.Shown().W == 0 })

	// ---- moved to a window with the marks on the call: off as well ----
	d.key(kCtrl, kAlt, 'c')
	d.wait("the live picture", w.plain)
	open()
	box()
	d.click(markupButton, 1)
	d.wait("the box on the call", boxOnCall)
	bare = w.bares()
	d.click(toWindow, 1)
	d.wait("the editor on the frame to go", func() bool { return !a.busy() })
	d.wait("the off card", w.off)
	if n := w.bares() - bare; n > 0 || live() {
		t.Errorf("moved to a window: a call saw it without its marks %d times; still live: %v", n, live())
	}

	// ---- only paused: closing goes back to live, and never shows the marks ----
	time.Sleep(tooSoon)
	d.key(kCtrl, kAlt, 'c')
	d.wait("a plain picture", w.plain)
	m, _ := w.counts()
	for range 4 {
		open()
		box()
		d.wait("the box on screen", func() bool { return reddish(d.pixel(image.Pt(900, 450))) })
		esc()
		time.Sleep(ticks)
		if !live() {
			t.Fatal("closing while paused turned the feed off")
		}
	}
	if now, _ := w.counts(); now != m {
		t.Errorf("only paused, a call saw marks %d times as the editor closed", now-m)
	}
	if l := w.luma(320, 240); l < 180 {
		t.Errorf("the live picture is %d, not grey", l)
	}
}

// failing is a camera that doesn't take pictures. It calls itself with each.
type failing func()

func (f failing) Write([]byte) error { f(); return errors.New("no") }

// A picture the camera didn't take isn't one a call has seen.
func TestSentMeansDelivered(t *testing.T) {
	d := newDesk(t)
	a, _ := d.app()
	defer a.ui.Close()
	x, err := capture.Connect()
	if err != nil {
		t.Fatal(err)
	}
	a.mu.Lock()
	a.waiting, a.live = false, true
	a.mu.Unlock()
	w, stop := &callWatcher{}, make(chan struct{})
	go a.runCamera(w, x, stop)
	sent := func() viewport.Rect { a.mu.Lock(); defer a.mu.Unlock(); return a.sent }
	d.wait("a picture to be delivered", func() bool { return sent() == a.rect })
	close(stop)
	time.Sleep(100 * time.Millisecond)
	a.mu.Lock()
	a.sent = viewport.Rect{}
	a.mu.Unlock()
	asked, stop := 0, make(chan struct{})
	time.AfterFunc(500*time.Millisecond, func() { close(stop) })
	a.runCamera(failing(func() {
		asked++
		if s := sent(); s.W > 0 {
			t.Errorf("a picture counts as seen before the camera has it, at %v", s)
		}
	}), x, stop)
	if asked != 1 {
		t.Errorf("the camera was given %d pictures, not 1", asked)
	}
	if s := sent(); s.W > 0 {
		t.Errorf("a picture that failed counts as seen, at %v", s)
	}
}

// A timer from before the editor was opened must not cut short what the lamp
// says, or the second in which the shortcut does nothing.
func TestOldTimerAfterFeedOff(t *testing.T) {
	d := newDesk(t)
	a, _ := d.app()
	defer a.ui.Close()
	a.mu.Lock()
	a.waiting, a.helping, a.live = false, false, false
	a.hideSoonLocked() // two seconds
	r := a.rect
	a.mu.Unlock()
	time.Sleep(1700 * time.Millisecond)
	a.mu.Lock()
	a.live, a.markup, a.annotating = true, true, true
	a.mu.Unlock()
	a.stopFeedIfUnsafe(r)
	time.Sleep(500 * time.Millisecond) // the old timer's time has come
	a.mu.Lock()
	says := a.wentOff
	a.wentOff = false // as if something had cleared it all the same
	a.mu.Unlock()
	if !says {
		t.Error("the old timer took the lamp's sentence away")
	}
	a.toggle()
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.live {
		t.Error("the shortcut turned the feed back on within a second")
	}
}

// An area drawn for the editor while live isn't what a call was looking at, so
// closing the editor must not go live on it.
func TestStopFeedIfUnsafe(t *testing.T) {
	r, other := viewport.Rect{X: 10, Y: 100, W: 200, H: 100}, viewport.Rect{X: 500, Y: 100, W: 200, H: 100}
	if d := os.Getenv("SCREEN_CAM_TEST_DISPLAY"); d == "" || d != os.Getenv("DISPLAY") {
		t.Skip("needs SCREEN_CAM_TEST_DISPLAY=$DISPLAY on a throwaway display")
	}
	ui, err := xui.New(xui.Events{})
	if err != nil {
		t.Fatal(err)
	}
	defer ui.Close()
	for _, tt := range []struct {
		name                string
		live, markup, stays bool
		sent                viewport.Rect
	}{
		{"paused", true, false, true, r},
		{"the call sees the marks", true, true, false, r},
		{"started while annotating, then paused", true, false, false, viewport.Rect{}},
		{"the call was looking somewhere else", true, false, false, other},
		{"off all along", false, false, false, viewport.Rect{}},
	} {
		a := &App{ui: ui, annotating: true, live: tt.live, markup: tt.markup, sent: tt.sent}
		before := time.Now()
		a.stopFeedIfUnsafe(r)
		if a.wentOff && (a.wentOffAt.Before(before) || a.wentOffAt.After(time.Now())) {
			t.Errorf("%s: it says it went off at %v", tt.name, a.wentOffAt)
		}
		if a.live != tt.stays || a.wentOff != (tt.live && !tt.stays) {
			t.Errorf("%s: live %v, says so %v", tt.name, a.live, a.wentOff)
		}
	}
}

// gate is a camera that takes a while over each picture.
type gate struct{ given, take chan struct{} }

func (g gate) Write([]byte) error {
	select {
	case g.given <- struct{}{}:
		<-g.take
	default: // nobody is watching
	}
	return nil
}

// Annotating while the camera is being handed a picture freezes that one, not
// the one before, so closing with no marks leaves the feed on.
func TestAnnotateWhilePictureOnItsWay(t *testing.T) {
	d := newDesk(t)
	a, _ := d.app()
	defer a.ui.Close()
	x, err := capture.Connect()
	if err != nil {
		t.Fatal(err)
	}
	a.mu.Lock()
	a.waiting, a.live, a.pinned = false, true, false
	a.mu.Unlock()
	g, stop := gate{make(chan struct{}), make(chan struct{})}, make(chan struct{})
	defer close(stop)
	go a.runCamera(g, x, stop)
	at := func() (sending, sent viewport.Rect) {
		a.mu.Lock()
		defer a.mu.Unlock()
		return a.sending, a.sent
	}
	for i := 0; ; i++ {
		if i == 40 {
			t.Fatal("no picture was of a new place")
		}
		xproto.WarpPointer(d.c, 0, d.root, 0, 0, 0, 0, int16(900+i%2*60), 600)
		d.c.Sync()
		<-g.given
		if sending, sent := at(); sending.W > 0 && sent.W > 0 && sending != sent { // not one it is holding
			break
		}
		g.take <- struct{}{}
	}
	want, _ := at()
	a.annotate()
	a.mu.Lock()
	got := a.rect
	a.mu.Unlock()
	if got != want {
		t.Errorf("it annotates %v, and the picture on its way is of %v", got, want)
	}
	g.take <- struct{}{}
	d.wait("the picture to be delivered", func() bool { _, sent := at(); return sent == want })
	a.stopFeedIfUnsafe(got)
	a.mu.Lock()
	live := a.live
	a.mu.Unlock()
	if !live {
		t.Error("closing with no marks turned the feed off")
	}
	// The editor is up, or about to be. Close it, or it covers the next test.
	d.wait("the editor to close", func() bool { d.key(0xff1b); time.Sleep(50 * time.Millisecond); return !a.busy() })
}

// counting is a camera that only says it was given a picture.
type counting func()

func (f counting) Write([]byte) error { f(); return nil }

// The camera goes on being fed while a screenshot waits for the screen.
func TestScreenshotDoesNotStopTheCamera(t *testing.T) {
	d := newDesk(t)
	a, _ := d.app()
	defer a.ui.Close()
	x, err := capture.Connect()
	if err != nil {
		t.Fatal(err)
	}
	a.mu.Lock()
	a.waiting, a.live = false, true
	a.mu.Unlock()
	var n atomic.Int64
	stop := make(chan struct{})
	defer close(stop)
	go a.runCamera(counting(func() { n.Add(1) }), x, stop)
	d.wait("a live picture", func() bool { a.mu.Lock(); defer a.mu.Unlock(); return a.sent.W > 0 })
	a.grabMu.Lock()
	time.Sleep(50 * time.Millisecond)
	before := n.Load()
	time.Sleep(500 * time.Millisecond)
	got := n.Load() - before
	a.grabMu.Unlock()
	if got < 5 {
		t.Errorf("it was given %d pictures in half a second", got)
	}
}

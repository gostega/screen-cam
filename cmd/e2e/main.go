//go:build e2e

// e2e drives a real screen-cam on a virtual X display (Xvfb) and checks what
// reaches the camera device. It never touches a real desktop: the "screen"
// is a grid of coloured tiles this program draws, so every captured pixel
// says which tile — which screen position — the camera was looking at.
//
// Run by scripts/e2e.sh inside a throwaway container; see that file.
package main

import (
	"bufio"
	"bytes"
	"cmp"
	"fmt"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
	"github.com/jezek/xgb/xtest"
)

const (
	border, handleS = 3, 15 // xui's outline and handle sizes

	W, H = 1280, 720 // camera picture
	tile = 160
)

// device is the loopback camera to test on (scripts/e2e.sh sets DEVICE).
var device = cmp.Or(os.Getenv("DEVICE"), "/dev/video10")

var (
	c      *xgb.Conn
	root   xproto.Window
	failed int
	states = make(chan string, 100)
	logs   []string
)

func check(name string, ok bool, detail string) {
	mark := "PASS"
	if !ok {
		mark, failed = "FAIL", failed+1
	}
	fmt.Printf("%s  %-46s %s\n", mark, name, detail)
}

// tileColour is the RGB of the tile under screen point (x, y). Red stays low
// so no tile can be mistaken for the red outline.
func tileColour(x, y int) (r, g, b int) { return 0x30, (x / tile) * 15, (y / tile) * 25 }

func yuv(r, g, b int) (int, int, int) {
	return (66*r+129*g+25*b+128)>>8 + 16, (-38*r-74*g+112*b+128)>>8 + 128, (112*r-94*g-18*b+128)>>8 + 128
}

func drawTiles(sw, sh int) {
	// The tiles are the window's background pixmap, not a drawing on it: X
	// then repaints them wherever an overlay unmaps, so a check that the
	// hint bar or outline went away reads tiles, not their stale pixels.
	s := xproto.Setup(c).DefaultScreen(c)
	pm, _ := xproto.NewPixmapId(c)
	xproto.CreatePixmap(c, s.RootDepth, pm, xproto.Drawable(root), uint16(sw), uint16(sh))
	gc, _ := xproto.NewGcontextId(c)
	xproto.CreateGC(c, gc, xproto.Drawable(pm), 0, nil)
	for ty := 0; ty < sh; ty += tile {
		for tx := 0; tx < sw; tx += tile {
			r, g, b := tileColour(tx, ty)
			xproto.ChangeGC(c, gc, xproto.GcForeground, []uint32{uint32(r<<16 | g<<8 | b)})
			xproto.PolyFillRectangle(c, xproto.Drawable(pm), gc, []xproto.Rectangle{{X: int16(tx), Y: int16(ty), Width: tile, Height: tile}})
		}
	}
	win, _ := xproto.NewWindowId(c)
	xproto.CreateWindow(c, s.RootDepth, win, root, 0, 0, uint16(sw), uint16(sh), 0,
		xproto.WindowClassInputOutput, s.RootVisual, xproto.CwBackPixmap|xproto.CwOverrideRedirect, []uint32{uint32(pm), 1})
	xproto.MapWindow(c, win)
	xproto.GetInputFocus(c).Reply() // flush
}

// readFrame returns one I420 picture from the device, skipping a few so the
// result reflects the latest state.
func readFrame(f *os.File, skip int) []byte {
	buf := make([]byte, W*H*3/2)
	for i := 0; i <= skip; i++ {
		n := 0
		for n < len(buf) {
			m, err := f.Read(buf[n:])
			if err != nil {
				fmt.Println("read:", err)
				os.Exit(2)
			}
			n += m
		}
	}
	return buf
}

func pix(fr []byte, x, y int) (int, int, int) {
	return int(fr[y*W+x]), int(fr[W*H+(y/2)*(W/2)+x/2]), int(fr[W*H*5/4+(y/2)*(W/2)+x/2])
}

func near(a, b [3]int, tol int) bool {
	for i := range a {
		if d := a[i] - b[i]; d > tol || d < -tol {
			return false
		}
	}
	return true
}

// redPixels counts outline-red pixels in a camera picture (high V, mid Y).
func redPixels(fr []byte) int {
	n := 0
	for y := 0; y < H; y += 2 {
		for x := 0; x < W; x += 2 {
			Y, _, V := pix(fr, x, y)
			if V > 200 && Y > 60 && Y < 140 {
				n++
			}
		}
	}
	return n
}

func motion(x, y int) {
	xtest.FakeInput(c, xproto.MotionNotify, 0, 0, root, int16(x), int16(y), 0)
	xproto.GetInputFocus(c).Reply()
}

func keycode(sym uint32) byte {
	setup := xproto.Setup(c)
	n := byte(setup.MaxKeycode - setup.MinKeycode + 1)
	m, _ := xproto.GetKeyboardMapping(c, setup.MinKeycode, n).Reply()
	per := int(m.KeysymsPerKeycode)
	for i := 0; i < int(n); i++ {
		if uint32(m.Keysyms[i*per]) == sym {
			return byte(setup.MinKeycode) + byte(i)
		}
	}
	panic(fmt.Sprintf("no keycode for keysym %#x", sym))
}

func press(ev byte, detail byte) { xtest.FakeInput(c, ev, detail, 0, root, 0, 0, 0) }

// chord presses Ctrl+Alt+key.
func chord(sym uint32) {
	ctrl, alt, k := keycode(0xffe3), keycode(0xffe9), keycode(sym)
	press(xproto.KeyPress, ctrl)
	press(xproto.KeyPress, alt)
	press(xproto.KeyPress, k)
	press(xproto.KeyRelease, k)
	press(xproto.KeyRelease, alt)
	press(xproto.KeyRelease, ctrl)
	xproto.GetInputFocus(c).Reply()
}

func scrollWithChord(up bool) {
	ctrl, alt := keycode(0xffe3), keycode(0xffe9)
	btn := byte(5)
	if up {
		btn = 4
	}
	press(xproto.KeyPress, ctrl)
	press(xproto.KeyPress, alt)
	press(xproto.ButtonPress, btn)
	press(xproto.ButtonRelease, btn)
	press(xproto.KeyRelease, alt)
	press(xproto.KeyRelease, ctrl)
	xproto.GetInputFocus(c).Reply()
}

func drag(fromX, fromY, dx, dy int) {
	motion(fromX, fromY)
	press(xproto.ButtonPress, 1)
	xproto.GetInputFocus(c).Reply()
	for i := 1; i <= 5; i++ {
		motion(fromX+dx*i/5, fromY+dy*i/5)
		time.Sleep(30 * time.Millisecond)
	}
	press(xproto.ButtonRelease, 1)
	xproto.GetInputFocus(c).Reply()
}

// findWindow returns the first viewable window under w titled name.
func findWindow(w xproto.Window, name string) xproto.Window {
	tree, err := xproto.QueryTree(c, w).Reply()
	if err != nil {
		return 0
	}
	for _, ch := range tree.Children {
		for _, prop := range []string{"_NET_WM_NAME", "WM_NAME"} {
			atom, _ := xproto.InternAtom(c, true, uint16(len(prop)), prop).Reply()
			if atom == nil || atom.Atom == 0 {
				continue
			}
			p, err := xproto.GetProperty(c, false, ch, atom.Atom, xproto.GetPropertyTypeAny, 0, 256).Reply()
			if err == nil && string(p.Value) == name {
				if a, _ := xproto.GetWindowAttributes(c, ch).Reply(); a != nil && a.MapState == xproto.MapStateViewable {
					return ch
				}
			}
		}
		if found := findWindow(ch, name); found != 0 {
			return found
		}
	}
	return 0
}

type state struct {
	live, pinned       bool
	w, h, x, y, rw, rh int
	preset             int
	raw                string
}

var stateRE = regexp.MustCompile(`live=(\w+) pinned=(\w+) size=(\d+)x(\d+) rect=(-?\d+),(-?\d+),(\d+)x(\d+) preset=(-?\d+)`)

func parse(line string) state {
	m := stateRE.FindStringSubmatch(line)
	if m == nil {
		return state{raw: line}
	}
	n := func(i int) int { v, _ := strconv.Atoi(m[i]); return v }
	return state{m[1] == "true", m[2] == "true", n(3), n(4), n(5), n(6), n(7), n(8), n(9), line}
}

// waitState returns the first state line, after the action, that satisfies ok.
func waitState(ok func(state) bool) (state, bool) {
	deadline := time.After(3 * time.Second)
	var last state
	for {
		select {
		case l := <-states:
			last = parse(l)
			if ok(last) {
				return last, true
			}
		case <-deadline:
			return last, false
		}
	}
}

// screenPix is the screen's colour at x,y, read from the Xvfb root.
func screenPix(x, y int) [3]int {
	img, err := xproto.GetImage(c, xproto.ImageFormatZPixmap, xproto.Drawable(root), int16(x), int16(y), 1, 1, 0xffffffff).Reply()
	if err != nil || len(img.Data) < 3 {
		return [3]int{-1, -1, -1}
	}
	return [3]int{int(img.Data[2]), int(img.Data[1]), int(img.Data[0])}
}

// The live lamp's width, and where the bars beside it end.
const lampW, besideLamp = 61, 61 + 8

var hintBG = [3]int{0x22, 0x2a, 0x2e}

// waitLog waits for a log line, after the first `from` lines, containing s.
func waitLog(from int, s string, d time.Duration) (string, bool) {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		for _, l := range logs[min(from, len(logs)):] {
			if strings.Contains(l, s) {
				return l, true
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	return "", false
}

var shotRE = regexp.MustCompile(`screenshot rect=(-?\d+),(-?\d+),(\d+)x(\d+) path=(\S+) clipboard=(\S+) save=(\S+)`)

// checkShot takes a screenshot with Ctrl+Alt+X and checks the file, its
// pixels against the tiles at rect, the clipboard copy and the outline flash.
func checkShot(label string, wantX, wantY, wantW, wantH int) {
	from := len(logs)
	chord('x')
	white := false
	for t0 := time.Now(); time.Since(t0) < 600*time.Millisecond && !white; time.Sleep(20 * time.Millisecond) {
		// The top edge, clear of the middle handle a pinned frame has there.
		white = screenPix(wantX+wantW/2+30, wantY-2) == [3]int{0xff, 0xff, 0xff}
	}
	line, ok := waitLog(from, "screenshot rect=", 3*time.Second)
	m := shotRE.FindStringSubmatch(line)
	if !ok || m == nil {
		check(label+": screenshot taken", false, line)
		return
	}
	n := func(i int) int { v, _ := strconv.Atoi(m[i]); return v }
	check(label+": frame area captured", n(1) == wantX && n(2) == wantY && n(3) == wantW && n(4) == wantH,
		fmt.Sprintf("rect %d,%d %dx%d, want %d,%d %dx%d", n(1), n(2), n(3), n(4), wantX, wantY, wantW, wantH))
	data, err := os.ReadFile(m[5])
	img, derr := png.Decode(bytes.NewReader(data))
	if err != nil || derr != nil {
		check(label+": PNG saved", false, fmt.Sprint(err, derr))
		return
	}
	b := img.Bounds()
	match := b.Dx() == wantW && b.Dy() == wantH
	for _, p := range [][2]int{{0, 0}, {wantW / 2, wantH / 2}, {wantW - 1, wantH - 1}} {
		r, g, bl, _ := img.At(p[0], p[1]).RGBA()
		tr, tg, tb := tileColour(wantX+p[0], wantY+p[1])
		if int(r>>8) != tr || int(g>>8) != tg || int(bl>>8) != tb {
			match = false
		}
	}
	check(label+": PNG is the screen inside the frame, nothing drawn on it", match, fmt.Sprintf("%s %dx%d", filepath.Base(m[5]), b.Dx(), b.Dy()))
	out, err := exec.Command("xclip", "-o", "-selection", "clipboard", "-t", "image/png").Output()
	check(label+": same PNG on the clipboard", err == nil && bytes.Equal(out, data), fmt.Sprintf("%d bytes pasted, %d saved, %v", len(out), len(data), err))
	check(label+": outline flashes white", white, "")
	_, ok = waitLog(from, "tag Screenshot copied to clipboard", time.Second)
	check(label+": tag says it was copied", ok, "")
}

// startSelect presses Ctrl+Shift+Space and waits for the crosshair.
func startSelect() bool {
	from := len(logs)
	ctrl, shift, k := keycode(0xffe3), keycode(0xffe1), keycode(' ')
	press(xproto.KeyPress, ctrl)
	press(xproto.KeyPress, shift)
	press(xproto.KeyPress, k)
	press(xproto.KeyRelease, k)
	press(xproto.KeyRelease, shift)
	press(xproto.KeyRelease, ctrl)
	xproto.GetInputFocus(c).Reply()
	_, ok := waitLog(from, "select start", time.Second)
	time.Sleep(100 * time.Millisecond)
	return ok
}

func tap(sym uint32) {
	press(xproto.KeyPress, keycode(sym))
	press(xproto.KeyRelease, keycode(sym))
	xproto.GetInputFocus(c).Reply()
}

// isTiles reports whether a PNG is exactly the tiles in the rect at x,y.
func isTiles(data []byte, x, y, w, h int) bool {
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil || img.Bounds().Dx() != w || img.Bounds().Dy() != h {
		return false
	}
	for py := 0; py < h; py++ {
		for px := 0; px < w; px++ {
			r, g, b, _ := img.At(px, py).RGBA()
			tr, tg, tb := tileColour(x+px, y+py)
			if int(r>>8) != tr || int(g>>8) != tg || int(b>>8) != tb {
				return false
			}
		}
	}
	return true
}

func drain() {
	for {
		select {
		case <-states:
		default:
			return
		}
	}
}

func main() {
	var err error
	if c, err = xgb.NewConn(); err != nil {
		fmt.Println("no X display:", err)
		os.Exit(2)
	}
	if err := xtest.Init(c); err != nil {
		fmt.Println("XTEST:", err)
		os.Exit(2)
	}
	s := xproto.Setup(c).DefaultScreen(c)
	root = s.Root
	sw, sh := int(s.WidthInPixels), int(s.HeightInPixels)
	drawTiles(sw, sh)

	// Another program holds Ctrl+Alt+S before screen-cam starts, so the app
	// must report it and carry on (TASK-5 acceptance).
	if err := xproto.GrabKeyChecked(c, true, root, 0x4|0x8, xproto.Keycode(keycode('s')),
		xproto.GrabModeAsync, xproto.GrabModeAsync).Check(); err != nil {
		fmt.Println("could not pre-grab Ctrl+Alt+S:", err)
	}

	cfgDir, _ := os.MkdirTemp("", "sc-cfg")
	os.MkdirAll(filepath.Join(cfgDir, "screen-cam"), 0o755)
	os.WriteFile(filepath.Join(cfgDir, "screen-cam", "config.json"), []byte(`{"device": "`+device+`"}`), 0o644)
	// command runs screen-cam a second time, as a desktop shortcut would.
	command := func(args ...string) (string, error) {
		cmd := exec.Command(os.Args[1], args...)
		cmd.Env = append(os.Environ(), "XDG_CONFIG_HOME="+cfgDir, "XDG_RUNTIME_DIR="+cfgDir)
		out, err := cmd.CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
	out, err := command("select")
	check("a command with no app running says so", err != nil && strings.Contains(out, "isn't running"), out)

	app := exec.Command(os.Args[1], "--no-tray")
	app.Env = append(os.Environ(), "SCREEN_CAM_DEBUG=1", "XDG_CONFIG_HOME="+cfgDir, "XDG_RUNTIME_DIR="+cfgDir)
	stderr, _ := app.StderrPipe()
	if err := app.Start(); err != nil {
		fmt.Println("start:", err)
		os.Exit(2)
	}
	go func() {
		sc := bufio.NewScanner(stderr)
		for sc.Scan() {
			logs = append(logs, sc.Text())
			if strings.HasPrefix(sc.Text(), "state ") {
				states <- sc.Text()
			}
		}
	}()
	defer app.Process.Kill()

	st, ok := waitState(func(s state) bool { return true })
	check("app starts with the camera off", ok && !st.live, st.raw)
	time.Sleep(300 * time.Millisecond)
	joined := strings.Join(logs, "\n")
	check("held shortcut reported, not fatal", strings.Contains(joined, "Ctrl+Alt+S is taken by another program"), "")

	cam, err := os.Open(device)
	if err != nil {
		fmt.Println("open device:", err)
		os.Exit(2)
	}
	fr := readFrame(cam, 2)
	y, _, _ := pix(fr, 5, 5)
	wy, _, _ := yuv(0x22, 0x2a, 0x2e)
	check("off card on the device, not the screen", y >= wy-3 && y <= wy+3, fmt.Sprintf("corner Y=%d want≈%d", y, wy))

	sample := func(name string, px, py int) {
		fr := readFrame(cam, 4)
		ry, ru, rv := pix(fr, W/2, H/2)
		ty, tu, tv := yuv(tileColour(px, py))
		check(name, near([3]int{ry, ru, rv}, [3]int{ty, tu, tv}, 4),
			fmt.Sprintf("centre YUV %d,%d,%d; tile at %d,%d is %d,%d,%d", ry, ru, rv, px, py, ty, tu, tv))
	}

	// Start, following the pointer.
	motion(1000, 600)
	drain()
	chord('c')
	st, ok = waitState(func(s state) bool { return s.live })
	check("Ctrl+Alt+C starts the camera", ok, st.raw)
	sample("frame shows the tile under the pointer", 1000, 600)
	fr = readFrame(cam, 2)
	check("outline never in the camera picture", redPixels(fr) == 0, fmt.Sprintf("%d red pixels", redPixels(fr)))

	// The outline is on screen, just outside the viewport (640x480 around 1000,600).
	img, _ := xproto.GetImage(c, xproto.ImageFormatZPixmap, xproto.Drawable(root), 1000-320-2, 600, 1, 1, 0xffffffff).Reply()
	inside, _ := xproto.GetImage(c, xproto.ImageFormatZPixmap, xproto.Drawable(root), 1000-320+2, 600, 1, 1, 0xffffffff).Reply()
	isRed := func(d []byte) bool { return len(d) >= 3 && d[2] == 0xff && d[1] == 0x4a && d[0] == 0x3a }
	check("outline drawn on screen outside the viewport", isRed(img.Data) && !isRed(inside.Data),
		fmt.Sprintf("2px outside=%x 2px inside=%x", img.Data[:3], inside.Data[:3]))

	motion(1800, 900)
	sample("viewport follows the pointer", 1800, 900)

	// Hint bar (figure screen-hints): 640x480 around 1800,900 is the rect
	// 1480,660; the bar hangs under the bottom outline, dark, outside the frame.
	check("hint bar under the frame", screenPix(1479, 1144) == hintBG && screenPix(1482, 1137) != hintBG,
		fmt.Sprintf("below=%v inside=%v", screenPix(1479, 1144), screenPix(1482, 1137)))
	// Near the bottom of the screen it goes above, right-aligned.
	motion(1000, 1400) // rect clamps to 680,960 640x480
	time.Sleep(300 * time.Millisecond)
	check("hint bar flips above the frame at the screen edge, beside the lamp", screenPix(1323-besideLamp-2, 938) == hintBG && screenPix(1323-lampW-4, 938) != hintBG && screenPix(1323-2, 938) == hintBG,
		fmt.Sprintf("beside=%v gap=%v lamp=%v", screenPix(1323-besideLamp-2, 938), screenPix(1323-lampW-4, 938), screenPix(1323-2, 938)))
	motion(1800, 900)
	time.Sleep(300 * time.Millisecond)

	// Screenshot while live (figure screenshot-flash).
	cfgPath0 := filepath.Join(cfgDir, "screen-cam", "config.json")
	b0, _ := os.ReadFile(cfgPath0)
	shotsDir := filepath.Join(cfgDir, "shots")
	os.WriteFile(cfgPath0, []byte(strings.Replace(string(b0), `"screenshot_dir": "~/Pictures/ScreenCam"`, `"screenshot_dir": "`+shotsDir+`"`, 1)), 0o644)
	time.Sleep(1500 * time.Millisecond)
	checkShot("live", 1480, 660, 640, 480)
	files, _ := filepath.Glob(filepath.Join(shotsDir, "screen-cam_*.png"))
	check("screenshot saved in screenshot_dir", len(files) == 1, fmt.Sprint(files))

	// show_hints off in the file hides the bar without a restart.
	b0, _ = os.ReadFile(cfgPath0)
	os.WriteFile(cfgPath0, []byte(strings.Replace(string(b0), `"show_hints": true`, `"show_hints": false`, 1)), 0o644)
	time.Sleep(1500 * time.Millisecond)
	check("show_hints false hides the bar", screenPix(1479, 1144) != hintBG, fmt.Sprint(screenPix(1479, 1144)))
	b0, _ = os.ReadFile(cfgPath0)
	os.WriteFile(cfgPath0, []byte(strings.Replace(string(b0), `"show_hints": false`, `"show_hints": true`, 1)), 0o644)
	time.Sleep(1500 * time.Millisecond)
	check("show_hints true brings it back", screenPix(1479, 1144) == hintBG, fmt.Sprint(screenPix(1479, 1144)))

	// The presets above the frame, in the tag's red, beside the lamp at its right
	// edge. The frame is 1480,660 640x480; three presets make 456 pixels.
	red := [3]int{0xff, 0x4a, 0x3a}
	const right, barY = 1480 + 640 + border, 660 - border - 21
	barAt := func(right, y int) bool {
		right -= besideLamp
		return screenPix(right-2, y+2) == red && screenPix(right-456+1, y+2) == red
	}
	time.Sleep(2 * time.Second) // the tag goes
	check("presets above the frame, beside the lamp", barAt(right, barY) && screenPix(right-besideLamp-456-2, barY+2) != red && screenPix(right-besideLamp+1, barY+2) != red, "")
	lampAt := func() bool { return screenPix(right-2, barY+2) == hintBG && screenPix(right-lampW+1, barY+2) == hintBG }
	var lit, unlit bool
	for range 16 {
		p := screenPix(right-lampW+12, barY+10)
		lit, unlit = lit || p == [3]int{0xff, 0x3b, 0x2b}, unlit || p == [3]int{0x5d, 0x2a, 0x26}
		time.Sleep(80 * time.Millisecond)
	}
	check("the live lamp is outside the frame and blinks", lampAt() && lit && unlit, fmt.Sprint(lampAt(), lit, unlit))
	motion(1700, 900)
	time.Sleep(100 * time.Millisecond)
	check("they stay up while the frame moves", barAt(right-100, barY), "")
	motion(1000, 1400) // the hint bar is above the frame here: 680,960
	time.Sleep(300 * time.Millisecond)
	check("they go over the hint bar when it is above", barAt(680+640+border, 960-border-2*21), "")
	motion(1800, 900)
	time.Sleep(600 * time.Millisecond)

	// The full list, beside the frame and level with it.
	const panelX, panelY = right, 660 - border
	inPanel := func(dy int) bool { return screenPix(panelX+1, panelY+dy) == hintBG }
	listH := 8 + 4*16 + 7 + 11*16 + 7 + 16
	check("nothing beside the frame until asked", !inPanel(2), "")
	chord('h')
	time.Sleep(300 * time.Millisecond)
	check("Ctrl+Alt+H shows the full list", inPanel(2) && inPanel(listH-2) && !inPanel(listH+2), fmt.Sprint(screenPix(panelX+1, panelY+listH-2)))
	check("the preset in use is highlighted", screenPix(panelX+1, panelY+4+2*16+8) == [3]int{0x3a, 0x4a, 0x52}, "")
	check("the hint bar and the presets stay with the list up", screenPix(1479, 1144) == hintBG && barAt(right, barY), "")
	b0, _ = os.ReadFile(cfgPath0)
	check("the list setting is saved", strings.Contains(string(b0), `"show_list": true`), "")
	motion(1700, 900)
	time.Sleep(100 * time.Millisecond)
	check("the list goes while the frame moves", screenPix(panelX-100+1, panelY+2) != hintBG, "")
	motion(1800, 900)
	time.Sleep(600 * time.Millisecond)
	check("and comes back when it stops", inPanel(2), "")
	motion(2300, 900) // the frame is at the right edge: 1920,660
	time.Sleep(600 * time.Millisecond)
	check("no room on the right: it goes to the left", screenPix(1920-border-1, panelY+2) == hintBG, fmt.Sprint(screenPix(1920-border-1, panelY+2)))
	motion(300, 900) // no room on the left either, so it goes back
	time.Sleep(600 * time.Millisecond)
	motion(1800, 900)
	time.Sleep(600 * time.Millisecond)
	chord('h')
	time.Sleep(300 * time.Millisecond)
	check("Ctrl+Alt+H again takes it away", !inPanel(2) && barAt(right, barY), "")
	os.WriteFile(cfgPath0, []byte(strings.Replace(strings.Replace(string(b0), `"show_list": true`, `"show_list": false`, 1), `"show_presets": true`, `"show_presets": false`, 1)), 0o644)
	time.Sleep(1500 * time.Millisecond)
	check("show_presets false hides the presets", !barAt(right, barY), "")
	os.WriteFile(cfgPath0, []byte(strings.Replace(string(b0), `"show_list": true`, `"show_list": false`, 1)), 0o644)
	time.Sleep(1500 * time.Millisecond)
	check("show_presets true brings them back", barAt(right, barY), "")

	drain()
	chord('=')
	st, ok = waitState(func(s state) bool { return s.w == 704 && s.h == 528 })
	check("Ctrl+Alt+= grows 10%", ok, st.raw)
	drain()
	chord('-')
	st, ok = waitState(func(s state) bool { return s.w == 640 && s.h == 480 })
	check("Ctrl+Alt+- shrinks back", ok, st.raw)
	drain()
	scrollWithChord(true)
	st, ok = waitState(func(s state) bool { return s.w == 704 })
	check("Ctrl+Alt+scroll resizes", ok, st.raw)
	drain()
	chord('1')
	st, ok = waitState(func(s state) bool { return s.preset == 0 && s.w == 360 && s.h == 640 })
	check("Ctrl+Alt+1 selects Phone screen 360x640", ok, st.raw)
	drain()
	chord('2')
	st, ok = waitState(func(s state) bool { return s.preset == 1 && s.w == 640 && s.h == 480 })
	check("Ctrl+Alt+2 selects Single label 640x480", ok, st.raw)
	drain()
	chord('a')
	st, ok = waitState(func(s state) bool { return s.w == 640 && s.h == 360 })
	check("Ctrl+Alt+A cycles 4:3 -> 16:9", ok, st.raw)

	// Frames keep arriving through every resize: count them over a second.
	start, n := time.Now(), 0
	for time.Since(start) < time.Second {
		readFrame(cam, 0)
		n++
	}
	check("frames keep flowing after resizes", n >= 20, fmt.Sprintf("%d fps", n))

	// Pin, then move the pointer away: the camera stays where it was.
	motion(1200, 700)
	time.Sleep(200 * time.Millisecond)
	drain()
	chord('f')
	st, ok = waitState(func(s state) bool { return s.pinned })
	check("Ctrl+Alt+F pins", ok, st.raw)
	// Pinned, the hint bar sits below the handles (figure screen-hints-pinned).
	time.Sleep(200 * time.Millisecond)
	check("pinned: hint bar below the handles", screenPix(st.x-2, st.y+st.rh+handleS+2) == hintBG && screenPix(st.x-2, st.y+st.rh+border+2) != hintBG,
		fmt.Sprintf("below handles=%v at handle row=%v", screenPix(st.x-2, st.y+st.rh+handleS+2), screenPix(st.x-2, st.y+st.rh+border+2)))
	motion(200, 200)
	sample("pinned frame ignores the pointer", 1200, 700)

	// Drag the bottom-right handle by +100,+60.
	r := st
	drain()
	drag(r.x+r.rw+5, r.y+r.rh+5, 100, 60)
	st, ok = waitState(func(s state) bool { return s.rw == r.rw+100 && s.rh == r.rh+60 })
	check("bottom-right handle resizes", ok, fmt.Sprintf("from %dx%d: %s", r.rw, r.rh, st.raw))

	// Drag the tag (the move grip, above the frame's left side) by -200,-100.
	r = st
	drain()
	drag(r.x+11+12, r.y-12, -200, -100)
	st, ok = waitState(func(s state) bool { return s.x == r.x-200 && s.y == r.y-100 && s.rw == r.rw })
	check("dragging the tag moves the frame", ok, fmt.Sprintf("from %d,%d: %s", r.x, r.y, st.raw))
	sample("camera follows the moved frame", st.x+st.rw/2, st.y+st.rh/2)

	// Edit the shortcuts file: toggle moves to Ctrl+Alt+T, reloaded live.
	cfgPath := filepath.Join(cfgDir, "screen-cam", "config.json")
	b, _ := os.ReadFile(cfgPath)
	os.WriteFile(cfgPath, []byte(strings.Replace(string(b), `"toggle": "Ctrl+Alt+C"`, `"toggle": "Ctrl+Alt+T"`, 1)), 0o644)
	time.Sleep(1500 * time.Millisecond)
	drain()
	chord('t')
	st, ok = waitState(func(s state) bool { return !s.live })
	check("edited shortcut works without a restart", ok, st.raw)
	fr = readFrame(cam, 3)
	y, _, _ = pix(fr, 5, 5)
	check("stopping shows the off card again", y >= wy-3 && y <= wy+3, fmt.Sprintf("corner Y=%d", y))

	// Screenshot with the camera off (S5): it takes the frame where it would
	// be — still pinned from the drags above — shows it briefly, and goes.
	stPinned := st
	checkShot("camera off", stPinned.x, stPinned.y, stPinned.rw, stPinned.rh)
	time.Sleep(2500 * time.Millisecond)
	edge := screenPix(stPinned.x+stPinned.rw/2+30, stPinned.y-2)
	check("camera off: outline goes again after the screenshot", edge != [3]int{0xff, 0x4a, 0x3a} && edge != [3]int{0xff, 0xff, 0xff}, fmt.Sprint(edge))

	// Select an area with the camera off: drawn, pinned, copied to the
	// clipboard only, and the camera stays off.
	outlineAt := func(s state) bool {
		return screenPix(s.x+s.rw/2+30, s.y-2) == [3]int{0xff, 0x4a, 0x3a}
	}
	before, _ := filepath.Glob(filepath.Join(shotsDir, "*.png"))
	check("Ctrl+Shift+Space starts selecting", startSelect(), "")
	drain()
	from := len(logs)
	// Overshoot and come back, so a stale outline would be inside the area.
	motion(300, 200)
	press(xproto.ButtonPress, 1)
	motion(1000, 700)
	time.Sleep(100 * time.Millisecond)
	check("the outline follows the drag", screenPix(650, 198) == [3]int{0xff, 0x4a, 0x3a}, fmt.Sprint(screenPix(650, 198)))
	motion(899, 599)
	press(xproto.ButtonRelease, 1)
	xproto.GetInputFocus(c).Reply()
	st, ok = waitState(func(s state) bool { return s.x == 300 && s.y == 200 && s.rw == 600 && s.rh == 400 })
	check("the frame is pinned to the area drawn, camera still off", ok && st.pinned && !st.live, st.raw)
	line, ok := waitLog(from, "screenshot rect=300,200,600x400 path=- clipboard=<nil>", 2*time.Second)
	check("the area is copied without the screenshot shortcut", ok, line)
	clip, _ := exec.Command("xclip", "-o", "-selection", "clipboard", "-t", "image/png").Output()
	check("the clipboard has exactly that area", isTiles(clip, 300, 200, 600, 400), fmt.Sprintf("%d bytes", len(clip)))
	after, _ := filepath.Glob(filepath.Join(shotsDir, "*.png"))
	check("no file is saved for it", len(after) == len(before), fmt.Sprintf("%d before, %d after", len(before), len(after)))
	time.Sleep(2500 * time.Millisecond)
	check("camera off: the frame goes again", !outlineAt(st), "")

	// The list with the camera off: the frame comes up with it, stays until
	// the key is pressed again, and the camera stays off.
	drain()
	chord('h')
	st, ok = waitState(func(s state) bool { return strings.Contains(s.raw, "list=true") })
	time.Sleep(3 * time.Second)
	listAt := func(s state) bool { return screenPix(s.x+s.rw+handleS+1, s.y-border+2) == hintBG }
	check("camera off: Ctrl+Alt+H shows the frame and the list", ok && !st.live && outlineAt(st) && listAt(st), st.raw)
	chord('h')
	time.Sleep(300 * time.Millisecond)
	check("camera off: Ctrl+Alt+H again takes both away", !outlineAt(st) && !listAt(st), "")

	// Commands from a second launch. The first comes from a key another
	// program owns, as a desktop's own shortcut does: that program still has
	// the keyboard when the command arrives, until the key is let go.
	f9 := keycode(0xffc6)
	xproto.GrabKey(c, true, root, xproto.ModMaskAny, xproto.Keycode(f9), xproto.GrabModeAsync, xproto.GrabModeAsync)
	press(xproto.KeyPress, f9)
	xproto.GetInputFocus(c).Reply()
	from = len(logs)
	out, err = command("select")
	check("screen-cam select is taken by the running app", err == nil && out == "", out)
	time.Sleep(400 * time.Millisecond)
	press(xproto.KeyRelease, f9)
	xproto.UngrabKey(c, xproto.Keycode(f9), root, xproto.ModMaskAny)
	xproto.GetInputFocus(c).Reply()
	time.Sleep(200 * time.Millisecond)
	drag(500, 300, 199, 99)
	line, ok = waitLog(from, "screenshot rect=500,300,200x100 path=- clipboard=<nil>", 2*time.Second)
	check("select works from a key another program holds", ok, line)
	time.Sleep(300 * time.Millisecond)
	from = len(logs)
	out, err = command("screenshot")
	line, ok = waitLog(from, "screenshot rect=500,300,200x100 path=/", 2*time.Second)
	check("screen-cam screenshot saves one", err == nil && ok, out+line)
	drain()
	out, err = command("toggle")
	st, ok = waitState(func(s state) bool { return s.live })
	check("screen-cam toggle starts the camera", err == nil && ok, out+st.raw)
	out, err = command("preset", "1")
	st, ok = waitState(func(s state) bool { return s.w == 360 && s.h == 640 })
	check("screen-cam preset 1 switches to it", err == nil && ok, out+st.raw)
	out, err = command("preset", "9")
	check("a preset that isn't there is an error", err != nil && strings.Contains(out, "there is no preset 9"), out)
	command("preset", "2")
	command("toggle")
	st, ok = waitState(func(s state) bool { return !s.live && s.w == 640 })
	check("screen-cam toggle stops it again", ok, st.raw)
	drain()

	// Cancelling changes nothing.
	startSelect()
	from = len(logs)
	motion(100, 100)
	press(xproto.ButtonPress, 1)
	motion(500, 500)
	tap(0xff1b)
	press(xproto.ButtonRelease, 1)
	xproto.GetInputFocus(c).Reply()
	_, ok = waitLog(from, "select done=false", time.Second)
	drain()
	time.Sleep(300 * time.Millisecond)
	_, shot := waitLog(from, "screenshot rect=", 300*time.Millisecond)
	check("Esc cancels, and nothing is copied", ok && !shot, "")

	// A slip of the mouse copies nothing; a small area is taken as drawn.
	startSelect()
	from = len(logs)
	drag(400, 400, 2, 2)
	_, ok = waitLog(from, "select done=false", time.Second)
	_, shot = waitLog(from, "screenshot rect=", 400*time.Millisecond)
	check("an area under 4x4 cancels, and nothing is copied", ok && !shot, "")
	startSelect()
	from = len(logs)
	drag(400, 400, 9, 7)
	_, ok = waitLog(from, "screenshot rect=400,400,10x8 path=- clipboard=<nil>", 2*time.Second)
	clip, _ = exec.Command("xclip", "-o", "-selection", "clipboard", "-t", "image/png").Output()
	check("a 10x8 area is copied as drawn", ok && isTiles(clip, 400, 400, 10, 8), fmt.Sprintf("%d bytes", len(clip)))
	drain()
	chord('=')
	st, ok = waitState(func(s state) bool { return s.w == 11 && s.h == 9 })
	check("a small frame resizes from its own size", ok, st.raw)

	// With screenshot_on_select off, the frame waits for Ctrl+Alt+X.
	b, _ = os.ReadFile(cfgPath)
	os.WriteFile(cfgPath, []byte(strings.Replace(string(b), `"screenshot_on_select": true`, `"screenshot_on_select": false`, 1)), 0o644)
	time.Sleep(1500 * time.Millisecond)
	startSelect()
	drain()
	from = len(logs)
	drag(1300, 900, -399, -299)
	st, ok = waitState(func(s state) bool { return s.x == 901 && s.y == 601 && s.rw == 400 && s.rh == 300 })
	check("drawing up and left works too", ok, st.raw)
	time.Sleep(3 * time.Second)
	_, shot = waitLog(from, "screenshot rect=", 0)
	check("screenshot_on_select false: the frame stays up and waits", !shot && outlineAt(st), "")
	checkShot("after selecting", st.x, st.y, st.rw, st.rh)
	time.Sleep(2500 * time.Millisecond)
	check("then the frame goes", !outlineAt(st), "")

	// A broken presets file is reported and the app keeps running.
	os.WriteFile(filepath.Join(cfgDir, "screen-cam", "presets.json"), []byte(`[{"name": "x", `), 0o644)
	time.Sleep(1500 * time.Millisecond)
	check("broken presets.json reported, app alive", strings.Contains(strings.Join(logs, "\n"), "presets.json not loaded") && app.ProcessState == nil, "")
	drain()
	chord('2')
	st, ok = waitState(func(s state) bool { return s.live && s.w == 640 && s.h == 480 })
	check("old presets still work after the bad edit", ok, st.raw)

	// Select while live: the camera holds its picture while the area is
	// drawn right across the frame, then shows the new area.
	r = st
	held := readFrame(cam, 4)
	startSelect()
	drain()
	motion(r.x+100, r.y+100)
	press(xproto.ButtonPress, 1)
	motion(r.x+r.rw-101, r.y+r.rh-101)
	time.Sleep(200 * time.Millisecond)
	during := readFrame(cam, 4)
	check("camera holds its picture while an area is drawn", bytes.Equal(held, during) && redPixels(during) == 0,
		fmt.Sprintf("%d red pixels", redPixels(during)))
	motion(r.x+99+320, r.y+99+240)
	press(xproto.ButtonRelease, 1)
	xproto.GetInputFocus(c).Reply()
	st, ok = waitState(func(s state) bool { return s.rw == 320 && s.rh == 240 })
	check("live: the frame moves to the area drawn", ok && st.live && st.pinned, st.raw)
	time.Sleep(200 * time.Millisecond)
	sample("live: the camera shows the area drawn", r.x+100+160, r.y+100+120)
	fr = readFrame(cam, 2)
	check("live: no outline in the picture", redPixels(fr) == 0, fmt.Sprintf("%d red pixels", redPixels(fr)))
	drain()
	chord('2') // back to 640x480 for the checks below
	waitState(func(s state) bool { return s.w == 640 && s.h == 480 })

	// Save a preset through the zenity prompt (figure save-preset). Release
	// the Ctrl+Alt+S grab taken at the start and make the app re-bind by
	// touching its config, then accept the pre-filled name with Return.
	xproto.UngrabKey(c, xproto.Keycode(keycode('s')), root, 0x4|0x8)
	now := time.Now()
	os.Chtimes(cfgPath, now, now)
	time.Sleep(1500 * time.Millisecond)
	drain()
	chord('s')
	time.Sleep(2500 * time.Millisecond) // zenity (GTK) is slow to start
	// No window manager on Xvfb, so nothing gives the dialog focus: find it
	// by title and focus it, as a window manager would.
	dlg := findWindow(root, "Save Screen Cam preset")
	check("name prompt appears", dlg != 0, "")
	if dlg != 0 {
		xproto.SetInputFocus(c, xproto.InputFocusPointerRoot, dlg, xproto.TimeCurrentTime)
		xproto.GetInputFocus(c).Reply()
		time.Sleep(300 * time.Millisecond)
	}
	ret := keycode(0xff0d)
	press(xproto.KeyPress, ret)
	press(xproto.KeyRelease, ret)
	xproto.GetInputFocus(c).Reply()
	time.Sleep(1500 * time.Millisecond)
	saved, _ := os.ReadFile(filepath.Join(cfgDir, "screen-cam", "presets.json"))
	check("Ctrl+Alt+S saves the size via the name prompt", strings.Contains(string(saved), `"name": "640×480"`),
		fmt.Sprintf("presets.json has %d bytes", len(saved)))
	check("saved preset is confirmed with its shortcut", strings.Contains(strings.Join(logs, "\n"), "640×480 · Ctrl+Alt+4"), "")

	// Throughput at a large viewport (informational for TASK-2).
	chord('=')
	chord('=')
	chord('=')
	time.Sleep(300 * time.Millisecond)
	start, n = time.Now(), 0
	for time.Since(start) < 2*time.Second {
		readFrame(cam, 0)
		n++
	}
	fmt.Printf("INFO  fps at about 850x640 viewport: %.1f\n", float64(n)/2)

	if failed > 0 {
		fmt.Println("\napp log (state lines omitted):")
		for _, l := range logs {
			if !strings.HasPrefix(l, "state ") {
				fmt.Println("  ", l)
			}
		}
		fmt.Printf("\n%d check(s) failed\n", failed)
		os.Exit(1)
	}
	fmt.Println("\nall checks passed")
}

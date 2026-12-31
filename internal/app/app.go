// Package app is the screen-cam tray app: it ties the camera loop, the
// on-screen outline and shortcuts (xui) and the tray menu together, and owns
// the state they share. Behaviour follows design review v2
// (docs/design.md §Design review).
package app

import (
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/gostega/screen-cam/internal/capture"
	"github.com/gostega/screen-cam/internal/clipboard"
	"github.com/gostega/screen-cam/internal/config"
	"github.com/gostega/screen-cam/internal/edit"
	"github.com/gostega/screen-cam/internal/feedwin"
	"github.com/gostega/screen-cam/internal/v4l2"
	"github.com/gostega/screen-cam/internal/viewport"
	"github.com/gostega/screen-cam/internal/xui"
)

// App is the running tray app.
type App struct {
	Version string

	mu       sync.Mutex
	conf     config.Config
	presets  []config.Preset
	active   int // index into presets, or -1 for a size no preset has
	live     bool
	pinned   bool
	dragging bool
	w, h     int // viewport size
	rect     viewport.Rect
	screenW  int
	screenH  int
	camErr   error           // why there is no camera
	feedWin  *feedwin.Window // the feed as a window to share, if it is open
	tagTimer *time.Timer
	badHints string // unknown names in "hints", last reported

	selecting    bool          // an area is being drawn; the camera holds its picture
	annotating   bool          // the frame is being marked up; the camera holds its picture
	markup       bool          // the camera shows that with its marks, from air
	air          onAir         // the picture being marked up, for the camera
	sending      viewport.Rect // where the live picture was taken that the camera has or is about to have; settled while grabMu is free
	sent         viewport.Rect // where the camera's last live picture was, or empty since it was last started
	wentOff      bool          // closing the editor turned the camera off; the lamp says so for a moment
	wentOffAt    time.Time
	steady       atomic.Bool   // the lamp mustn't blink
	inPlace      *edit.InPlace // the editor doing it, if it is in place
	grabMu       sync.Mutex    // held while the camera decides on a picture and takes it
	annotateNext bool          // what is being selected is to be annotated
	drawn        bool          // the frame is an area the user drew: no presets above it
	waiting      bool          // camera off, frame left up until the screenshot key
	helping      bool          // camera off, frame left up to show the shortcut list
	hideTimer    *time.Timer   // takes a frame shown with the camera off away again

	panelMu  sync.Mutex // one updatePanel at a time; taken before mu
	editorMu sync.Mutex // the same for updateEditor

	shotMu sync.Mutex // one screenshot at a time
	askMu  sync.Mutex // held from taking a screenshot until a dialog has asked where to save it
	shotX  *capture.X // the screenshot's own X connection, made on first use
	clip   *clipboard.Owner

	configPath, presetsPath string
	ui                      *xui.UI
	tray                    *tray
	trayDirty               chan struct{} // refresh -> trayUpdates
	stopCam                 chan struct{}

	// What the window last showed. Only the camera loop uses these.
	shownIn *feedwin.Window
	shown   *feedPic
}

// New loads the config and presets (writing defaults on first run).
func New(version string) (*App, error) {
	dir, err := config.Dir()
	if err != nil {
		return nil, err
	}
	a := &App{Version: version, active: 1, trayDirty: make(chan struct{}, 1),
		configPath: filepath.Join(dir, "config.json"), presetsPath: filepath.Join(dir, "presets.json")}
	if a.conf, err = config.LoadConfig(a.configPath); err != nil {
		return nil, fmt.Errorf("%s: %w — fix or delete it", a.configPath, err)
	}
	if a.presets, err = config.LoadPresets(a.presetsPath); err != nil {
		return nil, fmt.Errorf("%s: %w — fix or delete it", a.presetsPath, err)
	}
	a.w, a.h = 640, 480
	a.active = a.matchPreset()
	return a, nil
}

// Run starts everything and blocks until Quit. It must be called from main.
// With tray false (screen-cam --no-tray) it runs without the tray icon until
// SIGINT/SIGTERM — for checks on a virtual display, where there is no tray.
func (a *App) Run(withTray bool) error {
	release, err := singleInstance()
	if err != nil {
		return err
	}
	defer release()

	a.ui, err = xui.New(xui.Events{Shortcut: a.onShortcut, Scroll: a.onScroll, Drag: a.onDrag, Selected: a.onSelected})
	if err != nil {
		return err
	}
	defer a.ui.Close()
	a.screenW, a.screenH = a.ui.ScreenSize()
	a.ui.SetOutline(a.conf.ShowOutline)
	a.bindKeys()
	go a.ui.Run()
	go a.watchFiles()

	go a.readMotion()
	a.startCamera()
	if l, err := listen(runtimePath("screen-cam.sock")); err != nil {
		fmt.Fprintln(os.Stderr, "screen-cam: commands from other launches are off:", err)
	} else {
		defer l.Close()
		go serve(l, a.do)
	}
	if withTray {
		runTray(a) // blocks on the main thread until Quit
	} else {
		a.refresh()
		sig := make(chan os.Signal, 1)
		signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
		<-sig
	}
	if a.stopCam != nil {
		close(a.stopCam)
	}
	return nil
}

func (a *App) cfg() config.Config {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.conf
}

// startCamera opens the device and starts the frame loop. The camera starts
// OFF (D5); the loop writes the off card until the user starts it.
func (a *App) startCamera() {
	x, err := capture.Connect()
	if err == nil {
		var cam camera
		if dev, e := v4l2.Open(a.cfg().Device, OutW, OutH); e == nil {
			cam = dev
		} else {
			err = e // the window can still show the feed
		}
		a.stopCam = make(chan struct{})
		go a.runCamera(cam, x, a.stopCam)
	}
	a.mu.Lock()
	a.camErr = err
	a.mu.Unlock()
	if err != nil {
		notify("Camera device unavailable", err.Error()+"\nSet up the v4l2loopback module (see the README), or close whatever else is writing to it, then restart Screen Cam. Until then you can choose Open window to share in the tray menu.")
	}
}

func (a *App) cameraFailed(err error) {
	a.mu.Lock()
	a.live, a.helping, a.markup, a.camErr = false, false, false, err
	a.sending, a.sent = viewport.Rect{}, viewport.Rect{}
	if !a.annotating {
		a.ui.Hide()
	}
	a.mu.Unlock()
	notify("Screen Cam stopped", err.Error())
	a.refresh()
}

// ---- actions (tray items and shortcuts share these) ----------------------

// tooSoon is how long after closing the editor has turned the camera off its
// shortcut does nothing. A press that soon is from someone who thinks it is
// still on, and wants it off.
const tooSoon = time.Second

func (a *App) toggle() {
	a.mu.Lock()
	if err := a.noFeedLocked(); err != nil {
		a.mu.Unlock()
		notify("Camera device unavailable", err.Error())
		return
	}
	if time.Since(a.wentOffAt) < tooSoon { // whatever has cleared wentOff since
		a.mu.Unlock()
		debugf("toggle ignored: the feed has just gone off")
		return
	}
	a.live, a.waiting, a.helping, a.wentOff = !a.live, false, false, false
	live := a.live
	// Started while annotating, a call sees the picture with its marks, and
	// must never get it without them.
	a.markup, a.sending, a.sent = live && a.annotating, viewport.Rect{}, viewport.Rect{}
	if live && a.pinned && a.rect.W == 0 {
		a.rect = viewport.CenteredOn(a.screenW/2, a.screenH/2, a.w, a.h, a.screenW, a.screenH)
	}
	if !live && !a.annotating {
		a.ui.Hide()
	}
	a.mu.Unlock()
	a.refresh()
	go a.readMotion()
}

// busy reports whether the frame is being annotated, when nothing may move or
// resize it. The camera can still be switched on and off.
func (a *App) busy() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.annotating
}

func (a *App) selectPreset(i int) {
	a.mu.Lock()
	if i < 0 || i >= len(a.presets) || a.annotating {
		a.mu.Unlock()
		return
	}
	p := a.presets[i]
	a.w, a.h, a.active, a.drawn = p.W, p.H, i, false
	a.resizePinnedLocked()
	startLive := !a.live && a.noFeedLocked() == nil // a preset key also starts the camera
	a.live = a.live || startLive
	a.wentOff = false
	a.waiting, a.helping = a.waiting && !a.live, a.helping && !a.live
	a.mu.Unlock()
	a.showTag(p.Label())
	a.refresh()
}

// resizePinnedLocked fits a frame that isn't following the mouse to the
// current size, keeping its centre.
func (a *App) resizePinnedLocked() {
	if (a.pinned || a.helping) && a.rect.W > 0 {
		a.rect = viewport.CenteredOn(a.rect.X+a.rect.W/2, a.rect.Y+a.rect.H/2, a.w, a.h, a.screenW, a.screenH)
		a.moveLocked()
	}
}

// moveLocked puts the outline round a.rect. While live the camera does it, in
// step with the pictures.
func (a *App) moveLocked() {
	if !a.live {
		a.ui.Move(a.rect)
	}
}

// currentRectLocked is the viewport resizes start from. Pinned, that is the
// frame itself. Following, the size is a.w×a.h and a.rect is only where the
// last frame was drawn — it can lag a resize by up to one frame, so two quick
// resizes must not compound from it.
func (a *App) currentRectLocked() viewport.Rect {
	if a.pinned && a.rect.W > 0 {
		return a.rect
	}
	cx, cy := a.screenW/2, a.screenH/2
	if a.rect.W > 0 {
		cx, cy = a.rect.X+a.rect.W/2, a.rect.Y+a.rect.H/2
	}
	return viewport.CenteredOn(cx, cy, a.w, a.h, a.screenW, a.screenH)
}

func (a *App) scale(f float64) {
	a.mu.Lock()
	if a.annotating {
		a.mu.Unlock()
		return
	}
	r := viewport.Scaled(a.currentRectLocked(), f, a.screenW, a.screenH)
	a.applyRectLocked(r)
	a.mu.Unlock()
	a.showSizeTag()
	a.refresh()
}

func (a *App) nextAspect() {
	a.mu.Lock()
	if a.annotating {
		a.mu.Unlock()
		return
	}
	r := viewport.NextAspect(a.currentRectLocked(), a.screenW, a.screenH)
	a.applyRectLocked(r)
	a.mu.Unlock()
	a.showSizeTag()
	a.refresh()
}

func (a *App) applyRectLocked(r viewport.Rect) {
	a.w, a.h = r.W, r.H
	if a.pinned || a.helping {
		a.rect = r
		a.moveLocked()
		a.hideSoonLocked()
	}
	a.active = a.matchPreset()
}

// hideSoonLocked takes the frame off screen in two seconds if the camera is
// off, unless it is waiting for the screenshot shortcut or showing the list. It
// takes four if there is a sentence on the lamp to read.
func (a *App) hideSoonLocked() {
	if a.live || a.waiting || a.helping {
		return
	}
	if a.hideTimer != nil {
		a.hideTimer.Stop()
	}
	d := 2 * time.Second
	if a.wentOff {
		d = 4 * time.Second
	}
	var t *time.Timer
	t = time.AfterFunc(d, func() {
		defer a.updatePanel()
		a.mu.Lock()
		if a.hideTimer != t { // it fired as something replaced it
			a.mu.Unlock()
			return
		}
		a.wentOff = false
		// A drag or a new selection hides it when it ends instead.
		if !a.live && !a.waiting && !a.helping && !a.dragging && !a.selecting && !a.annotating {
			a.ui.Hide()
		}
		a.mu.Unlock()
	})
	a.hideTimer = t
}

func (a *App) togglePin() {
	a.mu.Lock()
	if a.annotating {
		a.mu.Unlock()
		return
	}
	a.pinned = !a.pinned
	a.drawn = a.drawn && a.pinned
	if a.pinned && a.rect.W == 0 {
		a.rect = a.currentRectLocked()
	}
	pinned := a.pinned
	dismiss := a.waiting && !pinned // the way out without a screenshot
	if dismiss {
		a.waiting = false
	}
	if dismiss && !a.helping {
		a.ui.Hide() // still locked, so not once an editor has opened
	}
	a.mu.Unlock()
	a.ui.SetPinned(pinned)
	a.refresh()
}

func (a *App) setOutline(on bool) {
	a.mu.Lock()
	a.conf.ShowOutline = on
	c := a.conf
	a.mu.Unlock()
	a.ui.SetOutline(on)
	if err := config.SaveConfig(a.configPath, c); err != nil {
		notify("Could not save the outline setting", err.Error())
	}
	a.refresh()
}

func (a *App) setLampShown(on bool) {
	a.mu.Lock()
	a.conf.ShowLamp = on
	c := a.conf
	a.mu.Unlock()
	a.saveConfig(c, "Could not save the lamp setting")
	a.refresh()
}

func (a *App) setAutostart(on bool) {
	if err := setAutostart(on); err != nil {
		notify("Could not change Start at login", err.Error())
	}
	a.refresh()
}

// savePreset asks for a name and appends the current size (figure save-preset).
func (a *App) savePreset() {
	a.mu.Lock()
	w, h := a.w, a.h
	a.mu.Unlock()
	size := fmt.Sprintf("%d×%d", w, h)
	go func() {
		name, ok, err := askName(size, size)
		if err != nil {
			notify("Could not ask for a name", err.Error())
			return
		}
		if !ok {
			return
		}
		a.mu.Lock()
		ps := append(append([]config.Preset{}, a.presets...), config.Preset{Name: name, W: w, H: h})
		a.mu.Unlock()
		if err := config.SavePresets(a.presetsPath, ps); err != nil {
			notify("Could not save the preset", err.Error())
			return
		}
		a.mu.Lock()
		a.presets, a.active = ps, len(ps)-1
		n, mods := len(ps), a.conf.Shortcuts.PresetMods
		a.mu.Unlock()
		key := "no shortcut (only the first nine get one)"
		if n <= 9 {
			key = fmt.Sprintf("%s+%d", mods, n)
		}
		notify("Preset saved", fmt.Sprintf("\"%s\" · %s · %s", name, size, key))
		a.refresh()
	}()
}

func (a *App) editFile(path string) {
	if err := openFile(path); err != nil {
		notify("Could not open "+filepath.Base(path), err.Error())
	}
}

// ---- events from xui -----------------------------------------------------

func (a *App) onShortcut(action string) {
	switch action {
	case "toggle":
		a.toggle()
	case "bigger":
		a.scale(1.1)
	case "smaller":
		a.scale(1 / 1.1)
	case "aspect":
		a.nextAspect()
	case "pin":
		a.togglePin()
	case "save":
		a.savePreset()
	case "screenshot":
		a.screenshot()
	case "select":
		a.selectArea()
	case "list":
		a.toggleList()
	case "annotate":
		a.annotate()
	default:
		var n int
		if _, err := fmt.Sscanf(action, "preset%d", &n); err == nil {
			a.selectPreset(n - 1)
		}
	}
}

func (a *App) onScroll(up bool) {
	if up {
		a.scale(1.1)
	} else {
		a.scale(1 / 1.1)
	}
}

func (a *App) onDrag(r viewport.Rect, done bool) {
	a.mu.Lock()
	a.dragging = !done
	a.rect, a.w, a.h = r, r.W, r.H
	a.active = a.matchPreset()
	if done {
		a.hideSoonLocked()
	}
	a.moveLocked()
	a.mu.Unlock()
	if done {
		a.refresh()
	}
}

// ---- helpers -------------------------------------------------------------

// matchPreset is the preset with the current size, or -1. Called with a.mu held.
func (a *App) matchPreset() int {
	for i, p := range a.presets {
		if p.W == a.w && p.H == a.h {
			return i
		}
	}
	return -1
}

func (a *App) showSizeTag() {
	a.mu.Lock()
	text := fmt.Sprintf("%d×%d", a.w, a.h)
	if a.active >= 0 {
		text = a.presets[a.active].Label()
	}
	a.mu.Unlock()
	a.showTag(text)
}

// showTag shows text on the frame for 2 seconds (figure screen-live 2).
func (a *App) showTag(text string) {
	debugf("tag %s", text)
	a.ui.SetTag(text)
	a.mu.Lock()
	if a.tagTimer != nil {
		a.tagTimer.Stop()
	}
	a.tagTimer = time.AfterFunc(2*time.Second, func() { a.ui.SetTag("") })
	a.mu.Unlock()
}

// bindKeys (re)grabs every shortcut from the config and reports any that
// another program holds (TASK-5).
func (a *App) bindKeys() {
	c := a.cfg()
	keys := map[string]config.Key{}
	add := func(action, s string) {
		if s == "" {
			return
		}
		if k, err := config.ParseKey(s); err == nil {
			keys[action] = k
		}
	}
	add("toggle", c.Shortcuts.Toggle)
	add("bigger", c.Shortcuts.Bigger)
	add("smaller", c.Shortcuts.Smaller)
	add("aspect", c.Shortcuts.Aspect)
	add("pin", c.Shortcuts.Pin)
	add("save", c.Shortcuts.Save)
	add("screenshot", c.Shortcuts.Screenshot)
	add("select", c.Shortcuts.Select)
	add("list", c.Shortcuts.List)
	add("annotate", c.Shortcuts.Annotate)
	for n := 1; n <= 9; n++ {
		if k, err := config.PresetKey(c.Shortcuts.PresetMods, n); err == nil {
			keys[fmt.Sprintf("preset%d", n)] = k
		}
	}
	scroll, _ := config.ParseMods(c.Shortcuts.ScrollMods)
	if problems := a.ui.Bind(keys, scroll); len(problems) > 0 {
		body := ""
		for _, p := range problems {
			body += p + "\n"
		}
		notify("Some Screen Cam shortcuts are unavailable", body+"Change them with Edit shortcuts file… in the tray menu.")
	}
}

// setConfig takes over a config.json edited by hand.
func (a *App) setConfig(c config.Config) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if c.ShowPresets && !a.conf.ShowPresets {
		a.drawn = false // as turning it on in Preferences does
	}
	a.conf = c
}

// watchFiles reloads config.json and presets.json when they change. A bad
// edit is reported and the last good copy kept.
func (a *App) watchFiles() {
	mtime := func(p string) time.Time {
		if fi, err := os.Stat(p); err == nil {
			return fi.ModTime()
		}
		return time.Time{}
	}
	lastC, lastP := mtime(a.configPath), mtime(a.presetsPath)
	for range time.Tick(time.Second) {
		if m := mtime(a.configPath); !m.Equal(lastC) {
			lastC = m
			if c, err := config.LoadConfig(a.configPath); err != nil {
				notify("config.json not loaded", err.Error()+"\nKept the previous settings.")
			} else {
				a.setConfig(c)
				a.ui.SetOutline(c.ShowOutline)
				a.bindKeys()
				a.refresh()
			}
		}
		if m := mtime(a.presetsPath); !m.Equal(lastP) {
			lastP = m
			if ps, err := config.LoadPresets(a.presetsPath); err != nil {
				notify("presets.json not loaded", err.Error()+"\nKept the previous presets.")
			} else {
				a.mu.Lock()
				a.presets = ps
				a.active = a.matchPreset()
				a.mu.Unlock()
				a.refresh()
			}
		}
	}
}

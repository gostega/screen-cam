package app

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	rtdebug "runtime/debug"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/gostega/screen-cam/internal/clipboard"
	"github.com/gostega/screen-cam/internal/config"
	"github.com/gostega/screen-cam/internal/edit"
	"github.com/gostega/screen-cam/internal/markup"
	"github.com/gostega/screen-cam/internal/shot"
)

// Editor windows run in a process of their own, `screen-cam edit`, even when
// the tray app opens them. Quitting or upgrading Screen Cam then can't take
// unsaved marks with it, and opening an image needs no tray app at all.

// editorComm is the process's name. It isn't "screen-cam", because installing
// an upgrade stops everything called that.
const editorComm = "screen-cam-edit"

// ready is what an editor process writes once its window has a handoff.
const ready = "ready\n"

// self is the running program, even if an upgrade has since replaced its file.
var self = "/proc/self/exe"

// handoff is a picture given to an editor process on its standard input: this
// as a line of JSON, then the picture as a PNG.
type handoff struct {
	Name  string // to save it as
	Note  string // to show at first
	State markup.State
	image *image.RGBA
}

// openEditor starts an editor process with args, or with h if that isn't nil.
func (a *App) openEditor(h *handoff, args ...string) error {
	cmd := exec.Command(self, append([]string{"edit"}, args...)...)
	cmd.Args[0] = "screen-cam"
	cmd.Stderr = os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // Ctrl+C on the tray app isn't for it
	err := func() error {
		if h == nil {
			return cmd.Start()
		}
		cmd.Args = append(cmd.Args, "--stdin")
		in, err := cmd.StdinPipe()
		if err != nil {
			return err
		}
		out, err := cmd.StdoutPipe()
		if err != nil {
			return err
		}
		if err := cmd.Start(); err != nil {
			return err
		}
		err = h.write(in)
		if e := in.Close(); err == nil {
			err = e
		}
		// The caller lets go of the picture and its marks after this, so wait
		// until the window has them.
		if s, _ := bufio.NewReader(out).ReadString('\n'); err == nil && s != ready {
			err = errors.New("the editor didn't start")
		}
		return err
	}()
	if err != nil {
		if cmd.Process != nil {
			go cmd.Wait()
		}
		if h == nil {
			notify("Could not open the editor", err.Error())
		}
		return err
	}
	go cmd.Wait()
	return nil
}

func (h *handoff) write(w io.Writer) error {
	png, err := shot.Encode(h.image)
	if err != nil {
		return err
	}
	if err := json.NewEncoder(w).Encode(h); err != nil {
		return err
	}
	_, err = w.Write(png)
	return err
}

func readHandoff(r io.Reader) (*handoff, error) {
	b := bufio.NewReader(r)
	line, err := b.ReadBytes('\n')
	if err != nil {
		return nil, err
	}
	h := &handoff{}
	if err := json.Unmarshal(line, h); err != nil {
		return nil, err
	}
	data, err := io.ReadAll(b)
	if err != nil {
		return nil, err
	}
	l, err := shot.Load(data)
	if err != nil {
		return nil, err
	}
	h.image = l.Image
	return h, nil
}

// Edit is `screen-cam edit`: it opens editor windows and returns when they
// have closed and nobody can want to paste from them any more.
func Edit(args []string) error {
	os.WriteFile("/proc/self/comm", []byte(editorComm), 0)
	err := runEditors(args)
	if err != nil {
		// Opened from the tray or the file manager, there is no terminal to
		// read it in.
		if tty, e := os.Open("/dev/tty"); e != nil {
			notify("Could not open the image", err.Error())
		} else {
			tty.Close()
		}
	}
	return err
}

func runEditors(args []string) error {
	es := &editors{}
	var err error
	switch {
	case len(args) == 0:
		var path string
		var ok bool
		if path, ok, err = askImage(es.startDir("")); ok {
			err = es.openFile(path)
		}
	case args[0] == "--clipboard" && len(args) == 1:
		err = es.openClipboard()
	case args[0] == "--stdin" && len(args) == 1:
		var h *handoff
		if h, err = readHandoff(os.Stdin); err == nil {
			if err = es.openHandoff(h); err == nil {
				fmt.Print(ready)
			}
		}
	case strings.HasPrefix(args[0], "-"):
		return fmt.Errorf("unknown option %q; screen-cam --help lists them", args[0])
	default:
		for _, p := range args {
			if e := es.openFile(p); e != nil {
				err = errors.Join(err, e)
			}
		}
	}
	es.windows.Wait()
	es.mu.Lock()
	clip := es.clip
	es.mu.Unlock()
	if clip != nil {
		rtdebug.FreeOSMemory() // only the copied PNG is needed now
		clip.Wait()
	}
	return err
}

// editors is the windows of one process, and the clipboard they share.
type editors struct {
	windows sync.WaitGroup
	mu      sync.Mutex // held while copying, so copies land in order
	clip    *clipboard.Owner
}

// picture is one window's file.
type picture struct {
	es     *editors
	source string // the image opened, or ""
	format string // its type, if it can be written over
	stem   string // the name for a new file, without .png
	saved  string // the file Ctrl+S made here, which it may write again
}

// settings are read each time they are needed, because a window can be open
// while they change.
func (es *editors) settings() config.Config {
	if dir, err := config.Dir(); err == nil {
		if c, err := config.LoadConfig(filepath.Join(dir, "config.json")); err == nil {
			return c
		}
	}
	return config.Default()
}

// startDir is where to look for an image: beside source, or else in the
// screenshot folder if there is one yet.
func (es *editors) startDir(source string) string {
	if source != "" {
		return filepath.Dir(source)
	}
	dir := shot.Dir(es.settings().ScreenshotDir)
	if s, err := os.Stat(dir); err != nil || !s.IsDir() {
		dir, _ = os.UserHomeDir()
	}
	return dir
}

func (es *editors) openFile(path string) error {
	path, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	if s, err := os.Stat(path); err != nil {
		return err
	} else if !s.Mode().IsRegular() {
		return fmt.Errorf("%s is not a file", tildePath(path))
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	l, err := shot.Load(data)
	if err != nil {
		return fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	name := filepath.Base(path)
	p := &picture{es: es, source: path, stem: strings.TrimSuffix(name, filepath.Ext(name)) + "_marked"}
	if !l.Clear && (l.Format == "png" || l.Format == "jpeg" || l.Format == "bmp") {
		p.format = l.Format // the rest would lose their transparency, or can't be written
	}
	note := "Original copied to clipboard"
	if l.Clear {
		note = "Transparent parts are shown white. " + note
	}
	return es.show(p, l.Image, markup.State{}, name, note, true)
}

func (es *editors) openClipboard() error {
	data, err := clipboard.ReadImage()
	if err != nil {
		return err
	}
	l, err := shot.Load(data)
	if err != nil {
		return fmt.Errorf("the clipboard: %w", err)
	}
	name := shot.Name(time.Now())
	return es.show(&picture{es: es, stem: strings.TrimSuffix(name, ".png")}, l.Image, markup.State{}, name, "From the clipboard", false)
}

func (es *editors) openHandoff(h *handoff) error {
	name := filepath.Base(h.Name)
	return es.show(&picture{es: es, stem: strings.TrimSuffix(name, ".png")}, h.image, h.State, name, h.Note, false)
}

// show opens a window and returns once it is up. copyIt puts the picture on
// the clipboard first, as opening the editor does (A6).
func (es *editors) show(p *picture, img *image.RGBA, st markup.State, name, note string, copyIt bool) error {
	ed := edit.NewEditor(img)
	if err := ed.Doc.Restore(st); err != nil {
		return err
	}
	w, err := edit.OpenWindow(ed, name, p.source != "")
	if err != nil {
		return err
	}
	w.Do, w.CanSaveOver = p.do, p.format != ""
	w.Say(note)
	debugf("edit open name=%s size=%dx%d marks=%d", name, img.Bounds().Dx(), img.Bounds().Dy(), len(st.Marks))
	if copyIt {
		// It takes the lock before the window handles any input, so it can't
		// land on top of a later Ctrl+C.
		es.mu.Lock()
		es.windows.Go(func() {
			defer es.mu.Unlock()
			if err := es.copyLocked(img); err != nil {
				notify("Original not copied", err.Error())
			}
		})
	}
	es.windows.Go(func() {
		w.Run()
		debugf("edit closed name=%s", name)
	})
	return nil
}

func (es *editors) copyLocked(img image.Image) error {
	png, err := shot.Encode(img)
	if err != nil {
		return err
	}
	if es.clip == nil {
		if es.clip, err = clipboard.New(); err != nil {
			return err
		}
	}
	return es.clip.SetPNG(png)
}

// do is a window's Do.
func (p *picture) do(c edit.Command, pic *image.RGBA) edit.Result {
	switch c {
	case edit.Copy:
		p.es.mu.Lock()
		defer p.es.mu.Unlock()
		if err := p.es.copyLocked(pic); err != nil {
			return edit.Result{Msg: "Not copied: " + err.Error()}
		}
		debugf("edit copied")
		return edit.Result{Msg: "Copied to clipboard", Kept: true}
	case edit.Save:
		path, err := p.save(pic)
		return savedAs(path, err)
	case edit.SaveAs:
		return savedAs(p.saveWhere(p.es.settings(), pic))
	case edit.SaveOver:
		_, ok, err := askReplace(p.source, "Save over it")
		if err != nil || !ok {
			return savedAs("", err)
		}
		data, err := shot.EncodeAs(p.format, pic)
		if err == nil {
			err = shot.Write(p.source, data)
		}
		return savedAs(p.source, err)
	case edit.Open:
		path, ok, err := askImage(p.es.startDir(p.source))
		if err == nil && ok {
			err = p.es.openFile(path)
		}
		return opened(err)
	case edit.OpenClipboard:
		return opened(p.es.openClipboard())
	}
	return edit.Result{}
}

// save is Ctrl+S: a new file in the screenshot folder the first time, and the
// same one after that. If the preferences ask where to save, it is Save as….
func (p *picture) save(pic *image.RGBA) (string, error) {
	c := p.es.settings()
	if c.AskWhere || c.AsksWhere() && p.saved == "" {
		return p.saveWhere(c, pic)
	}
	if p.saved != "" {
		return p.saved, writePicture(p.saved, pic)
	}
	png, err := shot.Encode(pic)
	if err != nil {
		return "", err
	}
	path, err := shot.SaveNew(png, shot.Dir(c.ScreenshotDir), p.stem)
	if err == nil {
		p.saved = path
	}
	return path, err
}

func (p *picture) saveWhere(c config.Config, pic *image.RGBA) (string, error) {
	start := filepath.Join(shot.Dir(c.ScreenshotDir), p.stem+".png")
	if p.saved != "" {
		start = p.saved
	}
	path, err := saveWhere(start, pic)
	if err == nil && path != "" && !sameFile(path, p.source) {
		p.saved = path // Ctrl+S goes on with this file, but never the original
	}
	return path, err
}

// savedAs is what to say after saving. No path and no error is a cancelled
// dialog.
func savedAs(path string, err error) edit.Result {
	switch {
	case err != nil:
		debugf("edit save failed: %v", err)
		return edit.Result{Msg: "Not saved: " + err.Error()}
	case path == "":
		return edit.Result{Msg: "Not saved"}
	}
	debugf("edit saved path=%s", path)
	return edit.Result{Msg: "Saved to " + tildePath(path), Kept: true, Name: filepath.Base(path)}
}

func opened(err error) edit.Result {
	if err != nil {
		return edit.Result{Msg: "Not opened: " + err.Error()}
	}
	return edit.Result{}
}

func sameFile(a, b string) bool {
	x, err := os.Stat(a)
	if err != nil {
		return false
	}
	y, err := os.Stat(b)
	return err == nil && os.SameFile(x, y)
}

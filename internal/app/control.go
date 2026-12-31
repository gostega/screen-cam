package app

import (
	"bufio"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// Actions are what `screen-cam <name>` does in the running app: everything
// that has a shortcut, under its name in config.json. "preset" also takes a
// number.
var Actions = []struct{ Name, Does string }{
	{"select", "draw the frame on the screen"},
	{"screenshot", "take a screenshot of the frame"},
	{"annotate", "mark up the frame, or an area you draw if there is none"},
	{"toggle", "start or stop the camera"},
	{"preset", "switch to a size preset: preset 1, preset 2, …"},
	{"bigger", "make the frame bigger"},
	{"smaller", "make the frame smaller"},
	{"aspect", "cycle the aspect ratio"},
	{"pin", "switch between following the mouse and pinned"},
	{"save", "save the current size as a preset"},
	{"list", "show or hide the list of shortcuts"},
}

// controlTimeout bounds each side of the exchange, so neither can hang on the
// other.
const controlTimeout = 3 * time.Second

// IsAction reports whether name is one of Actions.
func IsAction(name string) bool {
	for _, a := range Actions {
		if a.Name == name {
			return true
		}
	}
	return false
}

// parseAction checks a command's words. n is the preset number, from 1.
func parseAction(words []string) (name string, n int, err error) {
	if len(words) == 0 || !IsAction(words[0]) {
		return "", 0, fmt.Errorf("unknown action %q", strings.Join(words, " "))
	}
	name = words[0]
	if name != "preset" {
		if len(words) > 1 {
			return "", 0, fmt.Errorf("%s takes no arguments", name)
		}
		return name, 0, nil
	}
	if len(words) == 2 {
		if n, err = strconv.Atoi(words[1]); err == nil && n > 0 {
			return name, n, nil
		}
	}
	return "", 0, errors.New("preset needs its number, for example: screen-cam preset 1")
}

// Send asks the running app to do an action and waits until it has taken it.
// From a desktop shortcut there is no terminal to show an error, and a key
// that silently does nothing is a puzzle, so it is a notification there.
func Send(words []string) error {
	if _, _, err := parseAction(words); err != nil {
		return err
	}
	err := send(runtimePath("screen-cam.sock"), words)
	if err != nil {
		if _, e := unix.IoctlGetTermios(int(os.Stderr.Fd()), unix.TCGETS); e != nil {
			notify("Screen Cam: "+strings.Join(words, " ")+" didn't work", err.Error())
		}
	}
	return err
}

func send(path string, words []string) error {
	c, err := net.DialTimeout("unix", path, controlTimeout)
	if err != nil {
		release, held := singleInstance()
		if held != nil {
			return errors.New("the running Screen Cam doesn't take commands; quit it and start it again")
		}
		release()
		return errors.New("Screen Cam isn't running; start it first")
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(controlTimeout))
	if _, err := fmt.Fprintln(c, strings.Join(words, " ")); err != nil {
		return err
	}
	reply, err := bufio.NewReader(c).ReadString('\n')
	if err != nil {
		return fmt.Errorf("no answer from the running Screen Cam: %w", err)
	}
	if reply = strings.TrimSpace(reply); reply != "ok" {
		return errors.New(reply)
	}
	return nil
}

// listen opens the socket other launches send actions to. The caller holds
// the single-instance lock, so a socket already there is a dead one.
func listen(path string) (net.Listener, error) {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return net.Listen("unix", path)
}

// serve answers each connection with "ok", or the error from do, until l is
// closed.
func serve(l net.Listener, do func(words []string) error) {
	for {
		c, err := l.Accept()
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil {
			time.Sleep(100 * time.Millisecond) // out of files, say
			continue
		}
		go func() {
			defer c.Close()
			c.SetDeadline(time.Now().Add(controlTimeout))
			if !sameUser(c) {
				return
			}
			b := make([]byte, 256) // longer than any command
			n := 0
			for n < len(b) && !strings.Contains(string(b[:n]), "\n") {
				m, err := c.Read(b[n:])
				if n += m; err != nil {
					return
				}
			}
			line, _, _ := strings.Cut(string(b[:n]), "\n")
			if err := do(strings.Fields(line)); err != nil {
				fmt.Fprintln(c, strings.ReplaceAll(err.Error(), "\n", " "))
				return
			}
			fmt.Fprintln(c, "ok")
		}()
	}
}

// sameUser keeps other accounts out: without XDG_RUNTIME_DIR the socket is in
// the shared temporary folder.
func sameUser(c net.Conn) bool {
	raw, err := c.(*net.UnixConn).SyscallConn()
	if err != nil {
		return false
	}
	ok := false
	raw.Control(func(fd uintptr) {
		cred, err := unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
		ok = err == nil && int(cred.Uid) == os.Getuid()
	})
	return ok
}

// do runs an action sent by another launch, as its shortcut would.
func (a *App) do(words []string) error {
	name, n, err := parseAction(words)
	if err != nil {
		return err
	}
	debugf("command %s", strings.Join(words, " "))
	a.mu.Lock()
	presets, camErr, annotating := len(a.presets), a.noFeedLocked(), a.annotating
	a.mu.Unlock()
	switch {
	case annotating && name != "toggle":
		return errors.New("finish annotating first")
	case name == "preset" && n > presets:
		return fmt.Errorf("there is no preset %d; the last one is %d", n, presets)
	case name == "preset":
		a.selectPreset(n - 1)
	case name == "toggle" && camErr != nil:
		return fmt.Errorf("camera device unavailable: %w", camErr)
	default:
		a.onShortcut(name)
	}
	return nil
}

// runtimePath is where the lock and the socket go.
func runtimePath(name string) string {
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if dir == "" {
		dir = os.TempDir()
	}
	return filepath.Join(dir, name)
}

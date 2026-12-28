package app

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/gostega/screen-cam/internal/config"
)

// Every shortcut must have a command, or a desktop that can't give the app
// its keys leaves that action out of reach.
func TestActionsCoverTheShortcuts(t *testing.T) {
	for name := range config.Default().Shortcuts.ByName() {
		if !IsAction(name) {
			t.Errorf("no command for the shortcut %q", name)
		}
	}
	if !IsAction("preset") || IsAction("follow") || IsAction("") {
		t.Error("IsAction is wrong about preset, follow or the empty name")
	}
}

func TestParseAction(t *testing.T) {
	for _, tt := range []struct {
		in   string
		name string
		n    int
	}{
		{"select", "select", 0}, {"preset 1", "preset", 1}, {"preset 12", "preset", 12},
		{"", "", 0}, {"nope", "", 0}, {"select now", "", 0},
		{"preset", "", 0}, {"preset 0", "", 0}, {"preset -1", "", 0}, {"preset x", "", 0}, {"preset 1 2", "", 0},
		{"preset1", "", 0},
	} {
		name, n, err := parseAction(strings.Fields(tt.in))
		if name != tt.name || n != tt.n || (err == nil) != (tt.name != "") {
			t.Errorf("parseAction(%q) = %q, %d, %v", tt.in, name, n, err)
		}
	}
}

func TestSend(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	path := runtimePath("screen-cam.sock")
	if err := send(path, []string{"select"}); err == nil || !strings.Contains(err.Error(), "isn't running") {
		t.Errorf("with nothing running: %v", err)
	}

	release, err := singleInstance()
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if err := send(path, []string{"select"}); err == nil || !strings.Contains(err.Error(), "start it again") {
		t.Errorf("with a copy running that has no socket: %v", err)
	}

	// A crash leaves the socket file behind.
	dead, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	dead.(*net.UnixListener).SetUnlinkOnClose(false)
	dead.Close()

	l, err := listen(path)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var got []string
	go serve(l, func(words []string) error {
		mu.Lock()
		defer mu.Unlock()
		got = append(got, strings.Join(words, " "))
		if words[0] == "toggle" {
			return errors.New("no\ncamera")
		}
		return nil
	})

	// A client that hangs up without asking must not stop the next one.
	c, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
	if err := send(path, []string{"preset", "2"}); err != nil {
		t.Error(err)
	}
	if err := send(path, []string{"toggle"}); err == nil || err.Error() != "no camera" {
		t.Errorf("the app's error came back as %v", err)
	}
	mu.Lock()
	if !slices.Equal(got, []string{"preset 2", "toggle"}) {
		t.Errorf("the app was asked for %q", got)
	}
	mu.Unlock()

	l.Close()
	if _, err := os.Stat(filepath.Clean(path)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the socket is still there after closing: %v", err)
	}
}

func TestDoRefusesWhatItCannotDo(t *testing.T) {
	a := &App{presets: config.DefaultPresets(), camErr: errors.New("no such device")}
	for in, want := range map[string]string{
		"preset 4": "there is no preset 4; the last one is 3",
		"toggle":   "camera device unavailable: no such device",
		"dance":    `unknown action "dance"`,
	} {
		if err := a.do(strings.Fields(in)); err == nil || err.Error() != want {
			t.Errorf("%s: %v, want %s", in, err, want)
		}
	}
}

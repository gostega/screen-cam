package clipboard

import (
	"bytes"
	"errors"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
)

// owned waits for the clipboard to have an owner, or to have none. Neither
// starting xclip nor closing a connection has taken effect when it returns.
func owned(t *testing.T, want bool) {
	t.Helper()
	o, err := New()
	if err != nil {
		t.Fatal(err)
	}
	defer o.Close()
	for range 200 {
		if r, err := xproto.GetSelectionOwner(o.c, o.clipboard).Reply(); err == nil && (r.Owner != 0) == want {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for the clipboard's owner to be there: %v", want)
}

// What another program copied is read whole, whatever its size: xclip sends
// anything large in pieces.
func TestReadImage(t *testing.T) {
	display(t)
	if o, err := New(); err == nil { // take it from whatever ran before, and let go
		o.SetPNG([]byte("x"))
		o.Close()
	}
	owned(t, false)
	for _, n := range []int{100, 300 << 10, 6 << 20} {
		data := make([]byte, n)
		rand.New(rand.NewSource(int64(n))).Read(data)
		p := filepath.Join(t.TempDir(), "x")
		os.WriteFile(p, data, 0o644)
		if err := exec.Command("xclip", "-selection", "clipboard", "-t", "image/png", "-i", p).Run(); err != nil {
			t.Fatal(err)
		}
		owned(t, true)
		if got, err := ReadImage(); err != nil || !bytes.Equal(got, data) {
			t.Errorf("%d bytes from xclip: read %d, %v", n, len(got), err)
		}
		o, err := New()
		if err != nil {
			t.Fatal(err)
		}
		o.SetPNG(data)
		if got, err := ReadImage(); err != nil || !bytes.Equal(got, data) {
			t.Errorf("%d bytes from ourselves: read %d, %v", n, len(got), err)
		}
		o.Close()
		owned(t, false)
	}
	if _, err := ReadImage(); !errors.Is(err, ErrNoImage) {
		t.Errorf("an empty clipboard: %v", err)
	}
	c := exec.Command("xclip", "-selection", "clipboard", "-i")
	c.Stdin = strings.NewReader("text")
	c.Run()
	if _, err := ReadImage(); !errors.Is(err, ErrNoImage) {
		t.Errorf("text: %v", err)
	}
}

func TestWait(t *testing.T) {
	display(t)
	o, err := New()
	if err != nil {
		t.Fatal(err)
	}
	defer o.Close()
	o.Wait() // nothing copied, so nothing to wait for
	o.SetPNG([]byte("x"))
	done := make(chan struct{})
	go func() { o.Wait(); close(done) }()
	select {
	case <-done:
		t.Fatal("didn't wait while there was something to paste")
	case <-time.After(200 * time.Millisecond):
	}
	c := exec.Command("xclip", "-selection", "clipboard", "-i")
	c.Stdin = strings.NewReader("text")
	c.Run()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Error("still waiting after another program copied")
	}
}

// A paste that is under way when another program copies is finished before
// Wait returns, and one that has been given up isn't waited for long.
func TestWaitFinishesAPaste(t *testing.T) {
	display(t)
	defer func(d time.Duration) { stall = d }(stall)
	stall = 600 * time.Millisecond
	o, err := New()
	if err != nil {
		t.Fatal(err)
	}
	defer o.Close()
	o.SetPNG(make([]byte, 3*Chunk))
	c, err := xgb.NewConn()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	w, _ := xproto.NewWindowId(c)
	s := xproto.Setup(c).DefaultScreen(c)
	xproto.CreateWindow(c, 0, w, s.Root, -1, -1, 1, 1, 0, xproto.WindowClassInputOnly, s.RootVisual, 0, nil)
	xproto.ConvertSelection(c, w, o.clipboard, o.png, o.png, xproto.TimeCurrentTime)
	c.Sync()
	time.Sleep(100 * time.Millisecond) // it is answered, and waiting to be asked for more

	x := exec.Command("xclip", "-selection", "clipboard", "-i")
	x.Stdin = strings.NewReader("text")
	x.Run()
	start, done := time.Now(), make(chan struct{})
	go func() { o.Wait(); close(done) }()
	got := 0
	for more := true; more; {
		time.Sleep(50 * time.Millisecond)
		r, err := xproto.GetProperty(c, true, w, o.png, xproto.AtomAny, 0, uint32(Chunk)).Reply()
		if err != nil {
			t.Fatal(err)
		}
		if r.Type == o.png {
			got += len(r.Value)
			more = len(r.Value) > 0
		}
		select {
		case <-done:
			if got < 3*Chunk { // the end mark is left on w for it to read
				t.Fatalf("Wait returned with %d bytes sent", got)
			}
		default:
		}
	}
	if got != 3*Chunk {
		t.Errorf("%d bytes arrived", got)
	}
	select {
	case <-done:
	case <-time.After(300 * time.Millisecond):
		t.Errorf("still waiting %v after the paste began", time.Since(start))
	}

	o.SetPNG(make([]byte, 3*Chunk))
	xproto.ConvertSelection(c, w, o.clipboard, o.png, o.png, xproto.TimeCurrentTime)
	c.Sync()
	time.Sleep(100 * time.Millisecond)
	x = exec.Command("xclip", "-selection", "clipboard", "-i")
	x.Stdin = strings.NewReader("text")
	x.Run()
	done = make(chan struct{})
	go func() { o.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Error("still waiting for a paste that was given up")
	}
}

// Two pastes into one window at once both finish.
func TestTwoPastesIntoOneWindow(t *testing.T) {
	display(t)
	o, err := New()
	if err != nil {
		t.Fatal(err)
	}
	defer o.Close()
	o.SetPNG(make([]byte, 3*Chunk))
	c, err := xgb.NewConn()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	w, _ := xproto.NewWindowId(c)
	xproto.CreateWindow(c, 0, w, xproto.Setup(c).DefaultScreen(c).Root, -1, -1, 1, 1, 0, xproto.WindowClassInputOnly, 0, 0, nil)
	props := []xproto.Atom{o.png, o.targets}
	for _, p := range props {
		xproto.ConvertSelection(c, w, o.clipboard, o.png, p, xproto.TimeCurrentTime)
	}
	c.Sync()
	time.Sleep(100 * time.Millisecond)
	for _, p := range props { // the first to its end, then the second
		got := 0
		for range 40 {
			r, err := xproto.GetProperty(c, true, w, p, xproto.AtomAny, 0, uint32(Chunk)).Reply()
			if err != nil {
				t.Fatal(err)
			}
			if r.Type == o.png {
				got += len(r.Value)
				if len(r.Value) == 0 {
					break
				}
			}
			time.Sleep(20 * time.Millisecond)
		}
		if got != 3*Chunk {
			t.Errorf("%d bytes arrived", got)
		}
	}
}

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
)

// What another program copied is read whole, whatever its size: xclip sends
// anything large in pieces.
func TestReadImage(t *testing.T) {
	display(t)
	for _, n := range []int{100, 300 << 10, 6 << 20} {
		data := make([]byte, n)
		rand.New(rand.NewSource(int64(n))).Read(data)
		p := filepath.Join(t.TempDir(), "x")
		os.WriteFile(p, data, 0o644)
		if err := exec.Command("xclip", "-selection", "clipboard", "-t", "image/png", "-i", p).Run(); err != nil {
			t.Fatal(err)
		}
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

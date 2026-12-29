package shot

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
)

// corners is a picture with a different colour in each quarter.
func corners(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			c := color.RGBA{0xff, 0, 0, 0xff} // top left: red
			switch {
			case x >= w/2 && y < h/2:
				c = color.RGBA{0, 0xff, 0, 0xff}
			case x < w/2 && y >= h/2:
				c = color.RGBA{0, 0, 0xff, 0xff}
			case y >= h/2:
				c = color.RGBA{0, 0, 0, 0xff}
			}
			img.SetRGBA(x, y, c)
		}
	}
	return img
}

func near(a, b color.RGBA) bool {
	d := func(x, y uint8) bool { return max(x, y)-min(x, y) < 12 }
	return d(a.R, b.R) && d(a.G, b.G) && d(a.B, b.B) && a.A == b.A
}

// withOrientation puts an Exif orientation into a JPEG.
func withOrientation(jpg []byte, o uint16, order binary.AppendByteOrder, mark string) []byte {
	t := []byte(mark)
	t = order.AppendUint16(t, 42)
	t = order.AppendUint32(t, 8)
	t = order.AppendUint16(t, 2) // two entries: something else first
	for _, e := range [][2]uint16{{0x0100, 1}, {0x0112, o}} {
		t = order.AppendUint16(t, e[0])
		t = order.AppendUint16(t, 3)
		t = order.AppendUint32(t, 1)
		t = order.AppendUint16(t, e[1])
		t = append(t, 0, 0)
	}
	seg := append([]byte("Exif\x00\x00"), t...)
	out := append([]byte{}, jpg[:2]...)
	out = append(out, 0xff, 0xe1)
	out = binary.BigEndian.AppendUint16(out, uint16(len(seg)+2))
	return append(append(out, seg...), jpg[2:]...)
}

func TestLoadTurnsPhotos(t *testing.T) {
	var b bytes.Buffer
	if err := jpeg.Encode(&b, corners(64, 32), &jpeg.Options{Quality: 100}); err != nil {
		t.Fatal(err)
	}
	r, g, bl, k := color.RGBA{0xff, 0, 0, 0xff}, color.RGBA{0, 0xff, 0, 0xff}, color.RGBA{0, 0, 0xff, 0xff}, color.RGBA{0, 0, 0, 0xff}
	// The corners as seen: top left, top right, bottom left, bottom right.
	want := map[int][4]color.RGBA{1: {r, g, bl, k}, 2: {g, r, k, bl}, 3: {k, bl, g, r}, 4: {bl, k, r, g},
		5: {r, bl, g, k}, 6: {bl, r, k, g}, 7: {k, g, bl, r}, 8: {g, k, r, bl}}
	for o, c := range want {
		for _, data := range [][]byte{withOrientation(b.Bytes(), uint16(o), binary.LittleEndian, "II"), withOrientation(b.Bytes(), uint16(o), binary.BigEndian, "MM")} {
			l, err := Load(data)
			if err != nil {
				t.Fatal(err)
			}
			w, h := l.Image.Bounds().Dx(), l.Image.Bounds().Dy()
			if (o >= 5) != (w == 32 && h == 64) {
				t.Errorf("orientation %d: %dx%d", o, w, h)
			}
			for i, p := range []image.Point{{4, 4}, {w - 5, 4}, {4, h - 5}, {w - 5, h - 5}} {
				if got := l.Image.RGBAAt(p.X, p.Y); !near(got, c[i]) {
					t.Errorf("orientation %d, corner %d: %v, want %v", o, i, got, c[i])
				}
			}
		}
	}
	// Nonsense Exif must not crash, or turn anything.
	whole := withOrientation(b.Bytes(), 6, binary.LittleEndian, "II")
	for n := range 80 {
		orientation(whole[:n])
	}
	if o := orientation(withOrientation(b.Bytes(), 99, binary.LittleEndian, "II")); o != 1 {
		t.Errorf("orientation 99 is %d", o)
	}
}

func TestLoadFormats(t *testing.T) {
	src := corners(40, 20)
	for _, f := range []string{"png", "jpeg", "bmp"} {
		data, err := EncodeAs(f, src)
		if err != nil {
			t.Fatal(err)
		}
		l, err := Load(data)
		if err != nil || l.Format != f || l.Clear || !near(l.Image.RGBAAt(3, 3), color.RGBA{0xff, 0, 0, 0xff}) {
			t.Errorf("%s: %+v, %v", f, l, err)
		}
	}
	var b bytes.Buffer
	gif.Encode(&b, src, nil)
	if l, err := Load(b.Bytes()); err != nil || l.Format != "gif" {
		t.Errorf("gif: %+v, %v", l, err)
	}
	if _, err := EncodeAs("gif", src); err == nil {
		t.Error("EncodeAs wrote a gif")
	}
	if _, err := Load([]byte("%PDF-1.4 not an image")); err == nil {
		t.Error("loaded a PDF")
	}
	if _, err := Load(nil); err == nil {
		t.Error("loaded nothing")
	}
	b.Reset()
	png.Encode(&b, image.NewPaletted(image.Rect(0, 0, 20000, 20000), color.Palette{color.Black, color.White}))
	if _, err := Load(b.Bytes()); err == nil {
		t.Error("loaded 400 megapixels")
	}
}

// A GIF's first frame can be a part of the picture.
func TestLoadGIFWithASmallFirstFrame(t *testing.T) {
	red := color.RGBA{0xff, 0, 0, 0xff}
	f := image.NewPaletted(image.Rect(20, 30, 40, 50), color.Palette{red})
	var b bytes.Buffer
	if err := gif.EncodeAll(&b, &gif.GIF{Image: []*image.Paletted{f}, Delay: []int{0}, Config: image.Config{Width: 100, Height: 80}}); err != nil {
		t.Fatal(err)
	}
	l, err := Load(b.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	white := color.RGBA{0xff, 0xff, 0xff, 0xff}
	if l.Image.Bounds() != image.Rect(0, 0, 100, 80) || l.Image.RGBAAt(25, 35) != red || l.Image.RGBAAt(5, 5) != white || !l.Clear {
		t.Errorf("%v, clear=%v, %v in the frame, %v outside", l.Image.Bounds(), l.Clear, l.Image.RGBAAt(25, 35), l.Image.RGBAAt(5, 5))
	}
}

func TestLoadTransparent(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 10, 10))
	img.Set(5, 5, color.NRGBA{0xff, 0, 0, 0xff})
	var b bytes.Buffer
	png.Encode(&b, img)
	l, err := Load(b.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if !l.Clear || l.Image.RGBAAt(0, 0) != (color.RGBA{0xff, 0xff, 0xff, 0xff}) || l.Image.RGBAAt(5, 5) != (color.RGBA{0xff, 0, 0, 0xff}) {
		t.Errorf("clear=%v, corner %v, dot %v", l.Clear, l.Image.RGBAAt(0, 0), l.Image.RGBAAt(5, 5))
	}
}

func TestWriteKeepsTheOldFileUntilDone(t *testing.T) {
	dir := t.TempDir()
	p, link := filepath.Join(dir, "a.png"), filepath.Join(dir, "link.png")
	if err := os.WriteFile(p, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	os.Symlink(p, link)
	if err := Write(link, []byte("new")); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != "new" {
		t.Errorf("the file is %q", b)
	}
	if s, _ := os.Lstat(link); s.Mode()&os.ModeSymlink == 0 {
		t.Error("the link was replaced")
	}
	if s, _ := os.Stat(p); s.Mode().Perm() != 0o600 {
		t.Errorf("the mode is now %v", s.Mode())
	}
	if err := Write(dir, []byte("x")); err == nil {
		t.Error("wrote over a folder")
	}
	if os.Getuid() != 0 {
		os.Chmod(p, 0o400)
		if err := Write(p, []byte("x")); err == nil {
			t.Error("replaced a read-only file")
		}
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".screen-cam-*")); len(left) > 0 {
		t.Errorf("left behind %v", left)
	}
}

func TestWriteRefusesALinkToNothing(t *testing.T) {
	link := filepath.Join(t.TempDir(), "link.png")
	os.Symlink("gone.png", link)
	if err := Write(link, []byte("x")); err == nil {
		t.Error("it said it had saved")
	}
	if s, err := os.Lstat(link); err != nil || s.Mode()&os.ModeSymlink == 0 {
		t.Error("the link was replaced")
	}
}

// A replaced file stays in its group, where the user belongs to more than one.
func TestWriteKeepsTheGroup(t *testing.T) {
	gs, _ := os.Getgroups()
	for _, g := range gs {
		if g == os.Getegid() {
			continue
		}
		p := filepath.Join(t.TempDir(), "a.png")
		os.WriteFile(p, []byte("old"), 0o640)
		if err := os.Chown(p, -1, g); err != nil {
			continue
		}
		if err := Write(p, []byte("new")); err != nil {
			t.Fatal(err)
		}
		s, _ := os.Stat(p)
		if got := int(s.Sys().(*syscall.Stat_t).Gid); got != g || s.Mode().Perm() != 0o640 {
			t.Errorf("group %d and mode %v, want %d", got, s.Mode(), g)
		}
		return
	}
	t.Skip("needs a second group")
}

// A new file is as private as the user's umask makes any other.
func TestWriteHonoursTheUmask(t *testing.T) {
	old := syscall.Umask(0o077)
	defer syscall.Umask(old)
	p := filepath.Join(t.TempDir(), "new.png")
	if err := Write(p, []byte("x")); err != nil {
		t.Fatal(err)
	}
	if s, _ := os.Stat(p); s.Mode().Perm() != 0o600 {
		t.Errorf("the mode is %v", s.Mode())
	}
}

func TestSaveNewNeverReplaces(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "new")
	for _, want := range []string{"plan_marked.png", "plan_marked-2.png", "plan_marked-3.png"} {
		p, err := SaveNew([]byte("x"), dir, "plan_marked")
		if err != nil || filepath.Base(p) != want {
			t.Errorf("saved %s, %v; want %s", p, err, want)
		}
	}
}

// A folder can give each new file an access list. The replacement must not let
// in anyone the old file didn't, and must keep whoever it did.
func TestWriteKeepsTheAccessList(t *testing.T) {
	if _, err := exec.LookPath("setfacl"); err != nil {
		t.Skip("needs setfacl")
	}
	dir := t.TempDir()
	acl := func(p string) string {
		out, err := exec.Command("getfacl", "-cpn", p).Output()
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
	set := func(args ...string) {
		if out, err := exec.Command("setfacl", args...).CombinedOutput(); err != nil {
			t.Skipf("no access lists here: %s", out)
		}
	}
	plain, shared := filepath.Join(dir, "plain.png"), filepath.Join(dir, "shared.png")
	for _, p := range []string{plain, shared} {
		os.WriteFile(p, []byte("old"), 0o640)
	}
	set("-m", "u:12345:r", shared)
	set("-d", "-m", "u:23456:rw", dir)
	gs, _ := os.Getgroups()
	for _, g := range gs {
		if g != os.Getegid() && os.Chown(shared, -1, g) == nil {
			break // a group the new file won't start with
		}
	}
	for _, p := range []string{plain, shared} {
		if has := hasACL(p); has != (p == shared) {
			t.Errorf("%s has an access list: %v", filepath.Base(p), has)
		}
		before := acl(p)
		if err := Write(p, []byte("new")); err != nil {
			t.Fatal(err)
		}
		if after := acl(p); after != before {
			t.Errorf("%s had\n%sand now has\n%s", filepath.Base(p), before, after)
		}
	}
}

func TestGroupLost(t *testing.T) {
	for mode, want := range map[os.FileMode]os.FileMode{0o664: 0o644, 0o640: 0o600, 0o604: 0o600, 0o644: 0o644, 0o600: 0o600, 0o666: 0o666} {
		if got := groupLost(mode); got != want {
			t.Errorf("%o became %o, want %o", mode, got, want)
		}
	}
}

// Runs as root, which can make a file someone else's and then stop being root:
//
//	docker run --rm -v $PWD:/work debian:13 /work/shot.test -test.run SomeoneElses -test.v
func TestWriteLeavesSomeoneElsesFile(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root, in a container")
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "a.png")
	os.WriteFile(p, []byte("old"), 0o666)
	for _, err := range []error{os.Chmod(p, 0o666), os.Chmod(dir, 0o777), os.Chmod(filepath.Dir(dir), 0o755), os.Chown(p, 1234, 1234)} {
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := Write(p, []byte("root")); err != nil {
		t.Errorf("root can keep the owner, but: %v", err)
	}
	if s, _ := os.Stat(p); s.Sys().(*syscall.Stat_t).Uid != 1234 {
		t.Error("root's save changed the owner")
	}
	if err := syscall.Setreuid(-1, 4321); err != nil {
		t.Fatal(err)
	}
	defer syscall.Setreuid(-1, 0)
	if err := Write(p, []byte("new")); err == nil {
		t.Error("it replaced someone else's file")
	}
	if b, _ := os.ReadFile(p); string(b) != "root" {
		t.Errorf("the file now has %q", b)
	}
	if left, _ := os.ReadDir(dir); len(left) != 1 {
		t.Errorf("%d files left in the folder", len(left))
	}
}

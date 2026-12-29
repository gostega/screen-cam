package shot

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/image/bmp"
	_ "golang.org/x/image/webp"
	"golang.org/x/sys/unix"
)

// Patterns are the image files Load can read, as a file dialog wants them.
var Patterns = []string{"*.png", "*.jpg", "*.jpeg", "*.gif", "*.webp", "*.bmp"}

// maxPixels keeps a huge or hostile file from taking all the memory. It is
// about 1 GB of pictures while editing.
const maxPixels = 120e6

// Loaded is an image ready for editing.
type Loaded struct {
	Image  *image.RGBA // opaque, with its top left corner at (0, 0)
	Format string      // "png", "jpeg", "gif", "webp" or "bmp"
	// Clear is true if the image had transparent parts. They are white in
	// Image, because marks need something to be drawn on.
	Clear bool
}

// Load decodes an image file. A photo is turned the way its camera says.
func Load(data []byte) (*Loaded, error) {
	c, format, err := image.DecodeConfig(bytes.NewReader(data))
	if errors.Is(err, image.ErrFormat) {
		return nil, errors.New("not a PNG, JPEG, GIF, WebP or BMP image")
	}
	if err != nil {
		return nil, err
	}
	if c.Width < 1 || c.Height < 1 || float64(c.Width)*float64(c.Height) > maxPixels {
		return nil, fmt.Errorf("%dx%d is too large to edit", c.Width, c.Height)
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	b := src.Bounds()
	at := image.Rect(0, 0, b.Dx(), b.Dy())
	img := image.NewRGBA(at)
	if format == "gif" { // its first frame can be a part of the picture
		at, img = b, image.NewRGBA(image.Rect(0, 0, c.Width, c.Height))
	}
	draw.Draw(img, img.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.Draw(img, at, src, b.Min, draw.Over)
	l := &Loaded{Image: img, Format: format}
	if o, ok := src.(interface{ Opaque() bool }); ok {
		l.Clear = !o.Opaque() || !img.Bounds().In(at)
	}
	if format == "jpeg" {
		l.Image = turn(img, orientation(data))
	}
	return l, nil
}

// orientation is the Exif orientation of a JPEG, 1 to 8. 1 is upright, and
// what a file without one is.
func orientation(jpg []byte) int {
	for i := 2; i+4 <= len(jpg) && jpg[i] == 0xff; {
		if jpg[i+1] == 0xff { // a marker can have any number of these before it
			i++
			continue
		}
		marker, n := jpg[i+1], int(binary.BigEndian.Uint16(jpg[i+2:]))
		if marker == 0xda || n < 2 || i+2+n > len(jpg) { // the picture itself
			break
		}
		seg := jpg[i+4 : i+2+n]
		i += 2 + n
		if marker != 0xe1 || !bytes.HasPrefix(seg, []byte("Exif\x00\x00")) {
			continue
		}
		t := seg[6:]
		if len(t) < 8 {
			break
		}
		var order binary.ByteOrder = binary.LittleEndian
		if t[0] == 'M' {
			order = binary.BigEndian
		}
		at := uint64(order.Uint32(t[4:]))
		if at+2 > uint64(len(t)) {
			break
		}
		for k := range uint64(order.Uint16(t[at:])) {
			e := at + 2 + k*12
			if e+12 > uint64(len(t)) {
				break
			}
			if order.Uint16(t[e:]) == 0x0112 {
				if o := int(order.Uint16(t[e+8:])); o >= 1 && o <= 8 {
					return o
				}
			}
		}
		break
	}
	return 1
}

// turn applies an Exif orientation.
func turn(src *image.RGBA, o int) *image.RGBA {
	if o <= 1 {
		return src
	}
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	size := image.Rect(0, 0, w, h)
	if o >= 5 {
		size = image.Rect(0, 0, h, w)
	}
	dst := image.NewRGBA(size)
	for y := range h {
		for x := range w {
			var dx, dy int
			switch o {
			case 2:
				dx, dy = w-1-x, y
			case 3:
				dx, dy = w-1-x, h-1-y
			case 4:
				dx, dy = x, h-1-y
			case 5:
				dx, dy = y, x
			case 6:
				dx, dy = h-1-y, x
			case 7:
				dx, dy = h-1-y, w-1-x
			case 8:
				dx, dy = y, w-1-x
			}
			s, d := src.PixOffset(x, y), dst.PixOffset(dx, dy)
			copy(dst.Pix[d:d+4], src.Pix[s:s+4])
		}
	}
	return dst
}

// CanWrite reports whether EncodeFor knows the type path's name says it is.
func CanWrite(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".png", ".jpg", ".jpeg", ".bmp":
		return true
	}
	return false
}

// EncodeFor is img in the type path's name says, or PNG.
func EncodeFor(path string, img image.Image) ([]byte, error) {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".jpg", ".jpeg":
		return EncodeAs("jpeg", img)
	case ".bmp":
		return EncodeAs("bmp", img)
	}
	return EncodeAs("png", img)
}

// EncodeAs is img in a format named as Loaded.Format is.
func EncodeAs(format string, img image.Image) ([]byte, error) {
	var b bytes.Buffer
	switch format {
	case "png":
		return Encode(img)
	case "jpeg":
		err := jpeg.Encode(&b, img, &jpeg.Options{Quality: 93})
		return b.Bytes(), err
	case "bmp":
		err := bmp.Encode(&b, img)
		return b.Bytes(), err
	}
	return nil, fmt.Errorf("can't write %s images", format)
}

// Write puts data in the file at path, replacing what is there. The old file
// stays whole until the new one is complete, so a full disk can't lose it.
func Write(path string, data []byte) error {
	if p, err := filepath.EvalSymlinks(path); err == nil {
		path = p // replace the file, not the link to it
	} else if _, e := os.Lstat(path); e == nil {
		return err // a link to something that has gone
	}
	var old os.FileInfo        // the file to be replaced, if there is one
	perm := os.FileMode(0o644) // less the umask, as for any new file
	if s, err := os.Stat(path); err == nil {
		if !s.Mode().IsRegular() {
			return fmt.Errorf("%s is not a file", path)
		}
		old, perm = s, 0o600
		// Renaming over a read-only file would work, and ignore what
		// read-only is for.
		f, err := os.OpenFile(path, os.O_WRONLY, 0)
		if err != nil {
			return err
		}
		f.Close()
	}
	tmp := filepath.Join(filepath.Dir(path), fmt.Sprintf(".screen-cam-%d-%d", os.Getpid(), time.Now().UnixNano()))
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	defer os.Remove(f.Name()) // does nothing once it is renamed
	_, err = f.Write(data)
	if old != nil {
		if e := likeOld(f, path, old); err == nil {
			err = e
		}
	}
	if e := f.Sync(); err == nil {
		err = e
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// likeOld gives f the owner, group and permissions of old, the file at path. It
// fails if the owner can't be kept: they might no longer get at it. If the
// group can't be kept, nobody gets more than they had.
func likeOld(f *os.File, path string, old os.FileInfo) error {
	mode := old.Mode().Perm()
	was, ok1 := old.Sys().(*syscall.Stat_t)
	now, err := f.Stat()
	if err != nil {
		return err
	}
	is, ok2 := now.Sys().(*syscall.Stat_t)
	if ok1 && ok2 && was.Uid != is.Uid && f.Chown(int(was.Uid), -1) != nil {
		return errors.New("the file belongs to someone else, who could lose access to it; save it as a new file")
	}
	if ok1 && ok2 && was.Gid != is.Gid && f.Chown(-1, int(was.Gid)) != nil {
		if hasACL(path) {
			return errors.New("can't keep the file's group, which its access list needs")
		}
		mode = groupLost(mode)
	}
	// After the group, or the new one could read it meanwhile.
	if err := copyACL(f, path); err != nil {
		return fmt.Errorf("can't keep who may read it: %w", err)
	}
	return f.Chmod(mode)
}

// groupLost is mode for a file that is now in another group. The old group's
// members count as everybody else and the new one's no longer do, so both get
// only what both had.
func groupLost(mode os.FileMode) os.FileMode {
	both := mode >> 3 & mode & 0o007
	return mode&^0o077 | both<<3 | both
}

const aclAttr = "system.posix_acl_access"

// hasACL is whether the file at path has an access list, or might.
func hasACL(path string) bool {
	_, err := unix.Getxattr(path, aclAttr, nil)
	return err != unix.ENODATA && err != unix.ENOTSUP
}

// copyACL gives f the access list of the file at path, or none if that has
// none. A new file can get one from its folder, naming people the old file
// didn't let in.
func copyACL(f *os.File, path string) error {
	acl := make([]byte, 64<<10) // the most Linux allows
	n, err := unix.Getxattr(path, aclAttr, acl)
	if err == nil {
		return unix.Fsetxattr(int(f.Fd()), aclAttr, acl[:n], 0)
	}
	if err == unix.ENODATA {
		err = unix.Fremovexattr(int(f.Fd()), aclAttr)
	}
	if err == unix.ENODATA || err == unix.ENOTSUP {
		return nil
	}
	return err
}

package app

import (
	"image"
	"os"
	"path/filepath"
	"time"

	"github.com/gostega/screen-cam/internal/config"
	"github.com/gostega/screen-cam/internal/shot"
)

// savePicture saves img as a new file in the screenshot folder, or where the
// user says if c asks. No path and no error is a cancelled dialog.
func savePicture(c config.Config, img *image.RGBA) (string, error) {
	now := time.Now()
	if c.AsksWhere() {
		return saveWhere(filepath.Join(shot.Dir(c.ScreenshotDir), shot.Name(now)), img)
	}
	png, err := shot.Encode(img)
	if err != nil {
		return "", err
	}
	return shot.Save(png, shot.Dir(c.ScreenshotDir), now)
}

// saveWhere asks where to save img, suggesting start.
func saveWhere(start string, img *image.RGBA) (string, error) {
	dir := filepath.Dir(start)
	for dir != filepath.Dir(dir) { // the dialog can only open in a folder that is there
		if s, err := os.Stat(dir); err == nil && s.IsDir() {
			break
		}
		dir = filepath.Dir(dir)
	}
	path, ok, err := askSave(filepath.Join(dir, filepath.Base(start)))
	if err != nil || !ok {
		return "", err
	}
	return path, writePicture(path, img)
}

// writePicture writes img to path, in the format of its name.
func writePicture(path string, img *image.RGBA) error {
	data, err := shot.EncodeFor(path, img)
	if err != nil {
		return err
	}
	return shot.Write(path, data)
}

# Changelog

All notable changes, newest first. One section per release, written from the
commits by `jat release`. Every release says what upgrading does to your data.

## v0.4.0 — 2027-01-01

### Added

- Annotate the frame with Ctrl+Alt+E: arrows, boxes, circles, text, numbers, pixelate and highlight, drawn in place on the screen.
- Right-click an image and choose Open With, Screen Cam to annotate it. Your usual image viewer stays the default.
- Annotate in an ordinary window with zoom: open an image from a file or the clipboard, or move there from the frame. File > Save over original replaces the image you opened, after asking.
- Two new preferences: ask where to save each picture, and open the editor after every screenshot. An empty screenshot_dir in config.json now asks too, instead of using the default folder.
- While you annotate, buttons turn the camera feed and your markup on it on and off, and a lamp outside the frame always says what a call can see.
- Two more tools for annotating: a line that stays level (L), and a solid black box that hides something completely (X).
- Share the feed in a call as a window, at the frame's full size, with Open window to share in the tray menu.

### Fixed

- The outline, the bars and their shadows no longer show up in the camera picture or a screenshot while the frame moves.
- Installing again no longer rewrites unchanged menu entries, which could make the desktop pause for a few seconds.

Upgrade: nothing to do

## v0.3.1 — 2026-12-30

### Changed

- The presets no longer show above a frame you have drawn with Ctrl+Shift+Space. They come back when you switch to a preset or go back to following the mouse.

Upgrade: nothing to do

## v0.3.0 — 2026-12-29

### Added

- Ctrl+Shift+Space (or Select area in the tray) sets the frame by dragging a rectangle on the screen, and copies the area to the clipboard. Turn the copy off with Preferences ▸ Copy selected area to clipboard to adjust the frame first and copy it with Ctrl+Alt+X.
- Your presets are shown above the frame, and Ctrl+Alt+H lists every shortcut beside it. Turn the presets off in Preferences.
- Screen Cam can be driven from your desktop's own keyboard shortcuts or a script: screen-cam select, screenshot, toggle, preset 2 and more. screen-cam --help lists them.

### Changed

- Ctrl+Alt+F (F for follow) now switches between following the mouse and pinned; it was Ctrl+Alt+P.
- The frame can now be as small as 4×4 pixels; the limit was 64×64.

### Fixed

- Resizing the frame no longer lags, whether by dragging, with the wheel or with the shortcuts.

Upgrade: config change - the first start adds `show_presets`, `show_list`, `screenshot_on_select`, `shortcuts.select` (Ctrl+Shift+Space) and `shortcuts.list` (Ctrl+Alt+H) to `~/.config/screen-cam/config.json`, and adds `"list"` to `hints` if they are still the defaults. Every other value is kept, so an existing file still pins with Ctrl+Alt+P; set `shortcuts.pin` to "Ctrl+Alt+F" to use the new key.

## v0.2.0 — 2026-11-25

- **Added:** a hint bar under the frame reminds you of two shortcuts
  (pin & resize, screenshot) and never fades. Choose which in config.json's
  `"hints"`; turn it off with Preferences ▸ Show shortcut hints in the tray
  menu.
- **Added:** Ctrl+Alt+X (or Take screenshot in the tray) captures the frame
  area at full resolution to the clipboard and to `~/Pictures/ScreenCam`. The
  outline flashes white to confirm, and it works with the camera off. The
  folder is set with Preferences ▸ Screenshot folder… in the menu.
- **Added:** one-line install:
  `curl -fsSL https://raw.githubusercontent.com/gostega/screen-cam/main/install.sh | sh`.
  It installs the latest release for amd64 or arm64, checksum-verified, into
  `~/.local/bin` with a menu entry and start at login, and offers to set up
  the v4l2loopback camera on apt systems. `--uninstall` removes it.
- **Added:** releases carry Linux amd64 and arm64 binaries and `SHA256SUMS`.
- **Added:** Screen Cam is MIT licensed.
- **Changed:** the tray menu's settings (Screenshot folder…, Show outline,
  Show shortcut hints, Start at login) sit in a Preferences submenu.

Upgrade: config change — on first start the app adds `show_hints`, `hints`,
`screenshot_dir` and `shortcuts.screenshot` (Ctrl+Alt+X) to
`~/.config/screen-cam/config.json`, keeping every existing value.

## v0.1.0 — 2026-11-17

- **Added:** Screen Cam runs in the tray. Start and stop with Ctrl+Alt+C or
  a left-click; the camera starts off and shows an "off" card until then.
- **Added:** named presets of viewport size: Ctrl+Alt+1–9, saved with
  Ctrl+Alt+S through a name prompt, and editable from "Edit presets file…".
- **Added:** live resizing (Ctrl+Alt+= / -, Ctrl+Alt+scroll, aspect cycle
  Ctrl+Alt+A) without the browser losing the camera; Ctrl+Alt+P pins the
  frame, which can then be moved by its tag and resized by eight handles.
- **Added:** shortcuts are configurable from "Edit shortcuts file…" and
  reload without a restart; a shortcut another program holds is reported.
- **Added:** `make install` adds a menu entry and starts Screen Cam at login.
- **Added:** capture engine — a viewport that follows the mouse is written to
  `/dev/video10` at a fixed 1280×720, so resizing never drops the browser's
  camera (`screen-cam follow`); `screen-cam pattern` writes colour bars for
  checks that don't touch the screen.

Upgrade: nothing to do

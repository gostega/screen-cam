# Screen Cam

Turn part of your screen into a webcam. A frame follows your mouse, or stays
where you pin it, and whatever is inside it goes out as a camera any app can
open. It's useful for testing QR and barcode scanners in a browser against
codes on screen, or for showing a slice of your screen in a video call.

Screen Cam lives in the system tray and is driven by global keyboard shortcuts.

## Install

```sh
curl -fsSL https://raw.githubusercontent.com/gostega/screen-cam/main/install.sh | sh
```

This installs the latest release for your architecture (amd64 or arm64) into
`~/.local/bin`, checks it against the release's `SHA256SUMS`, adds it to your
applications menu, and starts it at login.

Options go after `sh -s --`, for example:

```sh
curl -fsSL https://raw.githubusercontent.com/gostega/screen-cam/main/install.sh | sh -s -- --version v0.2.0
```

| Option | Does |
|---|---|
| `--version <tag>` | install that release instead of the latest |
| `--no-camera-module` | skip the virtual-camera setup |
| `--no-start` | don't start Screen Cam afterwards |
| `--yes` | set up the virtual camera without asking |
| `--uninstall` | remove Screen Cam (settings and screenshots are kept) |

### The virtual camera

The camera device comes from the
[v4l2loopback](https://github.com/v4l2loopback/v4l2loopback) kernel module.
If `/dev/video10` doesn't exist, the installer offers to set it up on
apt-based systems (Debian, Ubuntu, Mint). That step needs `sudo`. On other
distributions, install v4l2loopback from your package manager and load it with:

```sh
sudo modprobe v4l2loopback devices=1 video_nr=10 card_label="Screen Cam" exclusive_caps=1
```

`exclusive_caps=1` is what Chrome-based browsers need before they will list
the device as a camera.

### Requirements

- Linux with an X11 session. Wayland isn't supported.
- A system tray that speaks StatusNotifierItem. Cinnamon, KDE and XFCE all do;
  GNOME needs the AppIndicator extension.

## Use

Pick **Screen Cam** as the camera in the app that's scanning or calling, then
start Screen Cam from the tray icon or with `Ctrl+Alt+C`. The camera always
sends 1280×720, letterboxed, so resizing the frame never interrupts the app
reading it.

| Shortcut | Does |
|---|---|
| `Ctrl+Alt+C` | start or stop the camera |
| `Ctrl+Alt+1` … `9` | switch to a saved size preset |
| `Ctrl+Alt+=` / `Ctrl+Alt+-`, `Ctrl+Alt`+scroll | bigger / smaller |
| `Ctrl+Alt+A` | cycle the aspect ratio: 4:3, 16:9, 1:1, 9:16 |
| `Ctrl+Alt+F` | switch between following the mouse and pinned; when pinned, drag its tag to move it and its handles to resize |
| `Ctrl+Alt+S` | save the current size as a preset |
| `Ctrl+Shift+Space` | draw the frame: drag a rectangle on the screen |
| `Ctrl+Alt+X` | take a screenshot of the frame, to the clipboard and a file |
| `Ctrl+Alt+E` | annotate: mark up the frame, or an area you draw |
| `Ctrl+Alt+H` | show or hide the full list of shortcuts beside the frame |

Your presets and their numbers are shown above the frame, as many as fit its
width. They stay off a frame you have drawn yourself (see
[Select an area](#select-an-area)) until you switch to a preset or go back to
following the mouse. To turn them off altogether, use **Preferences ▸ Show
presets above the frame**.

`Ctrl+Alt+H` lists every shortcut beside the frame. With the camera off, it shows
the frame and the list without starting the camera. The list is on the right, or
on the left if there's no room, and it hides while the frame moves so that the
camera never sees it.

### Select an area

Press `Ctrl+Shift+Space`, or choose **Select area** in the tray menu, then drag
a rectangle. The frame is pinned there and the area is copied to the clipboard.
Hold `Shift` while dragging to keep the frame's current proportions. `Esc`, a
right-click or an area smaller than 4×4 cancels, and nothing is copied.

To adjust the frame before copying, turn off **Preferences ▸ Copy selected area
to clipboard**. The frame then stays up until you press `Ctrl+Alt+X`, or
`Ctrl+Alt+F` to dismiss it.

Selecting an area never starts the camera. If the camera is on, it holds its
last picture while you draw.

### Annotate

Press `Ctrl+Alt+E`, or choose **Annotate** in the tray menu, to draw on the
frame. If no frame is showing, you drag a rectangle first. The picture freezes
where it is with a toolbar beside it, and the unmarked picture is copied to the
clipboard straight away.

| Key | Tool |
|---|---|
| `V` | select a mark: drag to move it, `Delete` to remove it |
| `A` `B` `C` | arrow, box, circle; hold `Shift` for a straight arrow, a square or a true circle |
| `L` | line, always level |
| `T` | text: click, type, then `Enter` |
| `N` | number: each click puts down the next one |
| `P` | pixelate an area |
| `X` | black box: hide an area completely |
| `H` | highlight an area |

`Ctrl+Z` undoes and `Ctrl+Shift+Z` redoes. `Ctrl+C` copies the marked picture
and `Ctrl+S` saves it to the screenshot folder, both leaving it open. `Enter`
copies and closes. `Esc` closes, and asks for a second `Esc` if that would lose
marks.

Until you copy the marked picture, the clipboard still holds the original, with
nothing hidden, and that is what a paste gives. Use the black box for anything short, such as a PIN:
pixelation can sometimes be worked out, and a black box can't.

To mark up every screenshot, turn on **Preferences ▸ Annotate every screenshot**.
The editor then opens after `Ctrl+Alt+X`, which still saves the unmarked picture
first, and after you select an area.

### Know what a call can see

The lamp above the frame, at its right edge, says what a call is getting. It
sits outside the frame, because the camera shows everything inside it.

| Lamp | The call sees |
|---|---|
| empty ring, **Feed off** | a card saying Screen Cam is off |
| blinking red, **Live** | whatever is in the frame, as it happens |
| amber, **Paused** | the last picture from before you started annotating, or the card if there isn't one |
| blinking red, **Live. Markup showing.** | the still picture with your marks, as you draw them |

Annotating never starts the feed by itself. The toolbar has two buttons for it
while you annotate on the frame. The camera
turns the feed on and off, as `Ctrl+Alt+C` does. The pencil on a screen shows or
hides your marks on the feed. A call never sees the toolbar.

**To hide something before a call sees it,** annotate with the feed off, pixelate
it or put a black box over it, then press the camera button. The first picture the call gets has it hidden.

If you start annotating while live, the feed pauses, and your marks stay private
until you press the pencil button.

**Closing the editor turns the feed off if the call could see your marks,** so that
it doesn't uncover what you hid. Press `Ctrl+Alt+C` when you're ready to go live
again; for the first second it does nothing, in case you pressed it to make sure
the feed was off. If the feed was only paused, closing goes back to live, unless
the call has never seen that part of your screen.

When the frame fills the screen there is nowhere outside it for the lamp, so
only the tray icon shows that you're live. To hide the lamp when you aren't
annotating, turn off **Preferences ▸ Show live lamp**.

### Share it as a window in a call

Choose **Open window to share** in the tray menu, then pick **Screen Cam feed**
under "Share a window" in the call. It shows what the camera shows, by the same
rules, and it is usually sharper: it is always the frame's full size, where the
camera is fixed at 1280×720. It works without the camera device too.

- **Put it behind your other windows** if it is in the way. The call still gets
  it. Don't minimise it: the call would go on seeing its last picture.
- **Keep it out of the frame,** or the picture will have a picture of itself in it.
- **To share a whole screen,** draw the frame over all of it. The window then has
  to be on another screen, or completely behind other windows.

Closing the window ends the share. The camera carries on.

**Is your picture back to front?** Zoom and Teams mirror your own preview, not
what everyone else sees. Turn off **Mirror my video** in their video settings.

### Annotate in a window

The editor also comes as an ordinary window, with the same tools and keys, a
menu, and zoom (`Ctrl`+wheel, `Ctrl+0` for actual size). Use it for an image you
already have:

- In the file manager, right-click an image and choose **Open With ▸ Screen
  Cam**. This works when Screen Cam isn't running.
- In the tray menu, **Open image…** or **Open image from clipboard**.
- In an editor window, `Ctrl+O` or `Ctrl+V`. Each picture gets its own window.
- In a terminal, `screen-cam edit plan.jpg` or `screen-cam edit --clipboard`.

To move the frame you're annotating to a window, marks and all, press the window
button on the toolbar. To always start in one, turn on **Preferences ▸ Annotate
in a window**.

It opens PNG, JPEG, GIF, WebP and BMP. `Ctrl+S` saves a copy in the screenshot
folder (`plan.jpg` becomes `plan_marked.png`) and goes on saving to that copy.
**Save as…** (`Ctrl+Shift+S`) lets you choose. To replace the image you opened,
use **File ▸ Save over original…**, which has no key and asks first. It's off for
GIF, WebP and images with transparent parts, which it couldn't write back as they
were. A replaced photo loses its camera details, such as the date and place.

### Choose where pictures are saved

Screenshots and annotated pictures go to `~/Pictures/ScreenCam`. Change the
folder with **Preferences ▸ Screenshot folder…**, or turn on **Ask where to save
each time**. It then asks on `Ctrl+Alt+X` and on `Ctrl+S` in the editor. The name
you give decides the format: `.png`, `.jpg` or `.bmp`. If you cancel, nothing is
saved, but a screenshot is still on the clipboard.

### Use your desktop's own shortcuts, or a script

While Screen Cam is running, `screen-cam` with an action does what that action's
shortcut does:

```sh
screen-cam select        # draw the frame on the screen
screen-cam screenshot    # take a screenshot of the frame
screen-cam annotate      # mark up the frame
screen-cam edit FILE     # mark up an image in a window; needs no tray app
screen-cam toggle        # start or stop the camera
screen-cam preset 2      # switch to your second preset
```

The others are `bigger`, `smaller`, `aspect`, `pin`, `save` and `list`;
`screen-cam --help` describes them all.

To choose a key in your desktop's keyboard settings instead, add a custom
shortcut there that runs one of these, with the full path if the desktop doesn't
find it (`~/.local/bin/screen-cam`, written out). If it's the same key, first
switch Screen Cam's own shortcut off by setting it to `""` in `config.json`.

### Settings

Shortcuts and presets are plain JSON in `~/.config/screen-cam/`
(`config.json`, `presets.json`). Open them from the tray menu; changes apply
when you save.

## Build from source

Go 1.25 or later:

```sh
make build      # ./screen-cam
make test
make install    # ~/.local/bin, menu entry, start at login
```

## Licence

MIT; see [LICENSE](LICENSE).

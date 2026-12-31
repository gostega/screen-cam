# screen-cam — design decisions

## Design review

Proposal v2, 2026-11-17: https://claude.ai/artifact/HAUvCxn5zaX6zKdeJStgBo
(v1 was the same page; v2 applied the maintainer's two comments below.)

**Verdict: accepted, 2026-11-17.** The maintainer: *"all other proposals accepted"*,
after two comments that v2 applied (D2 menu item, D3 drag handles). Build to
proposal v2.

| ID | Proposal | Status |
|---|---|---|
| D1 | Pure Go, fixed 1280×720 output (ADR-0001) | **accepted** |
| D2 | Ctrl+Alt shortcut set | **accepted**, amended — **the maintainer 2026-11-17 on the config file: "This is fine, but also add a menu item to 'Edit shortcuts..' like you did for the presets."** Added as tray-menu 5. |
| D3 | Resize by steps, Ctrl+Alt+scroll, aspect cycle, **plus drag handles on a pinned frame** (figure `screen-pinned`) | **accepted as changed by the maintainer 2026-11-17:** "I would like drag handles, we can add a hotkey to lock the frame in position for dragging." Pin (Ctrl+Alt+P) is that lock. **2026-12-28:** the key is now Ctrl+Alt+F, "F for follow". |
| D4 | Preset = name + size, no position | **accepted** |
| D5 | Camera off at launch; red tray dot; "off" card while stopped | **accepted** |
| D6 | Autostart at login; `make install` to `~/.local/bin` | **accepted** |
| D7 | Own repo to suite conventions; no dev port | **accepted** |
| D8 | Retire the earlier ffmpeg script once the app works | **accepted** |

## No dev port, no dev-publish

A desktop tray tool has nothing to serve, so it is not in the dev-publish
registry (suite conventions §3) and has no `dev-publish` target. The version
stamp (§1) appears in the tray menu and on `--version`.

## Never capture the real screen in checks

The 2026-11-17 spike recorded whatever was on the screen. Verification
therefore uses `screen-cam pattern` read back from the device, and capture
tests grab an off-screen pixmap they paint themselves.

## Selecting an area (issue #9)

- **Ctrl+Shift+Space, and copied on release.** The maintainer, 2026-12-28, on
  the issue: that shortcut as the default, and *"Copy to clipboard on drag
  finish ought to be the default"*, with a preference to wait for Ctrl+Alt+X
  instead (`screenshot_on_select`). The copy goes to the clipboard only; saving
  it to a file is a later enhancement. Ctrl+Alt+X still does both.
- **The smallest frame is 4×4**, down from 64×64. The maintainer, 2026-12-28:
  64 *"is too large for a minimum"*, and below 4×4 *"do nothing and don't copy
  to clipboard, just disappear. since it's likely the user made an error."*
  Under 4 on either side cancels. The limit is the same for the handles, the
  resize shortcuts and presets, so a small frame can be adjusted and saved.
- **It doesn't start the camera**, unlike choosing a preset. An area drawn to
  be copied may hold anything, and must not end up on a call.
- **The camera holds its last picture while an area is drawn.** The outline
  being drawn can cross the live frame, and the camera must never see what the
  app draws.
- **After the release, the capture waits until the outline has left the area.**
  It was inside if the drag overshot. A fixed 100 ms was too short on a slowed
  desktop: 5 of 8 pictures had the outline in them (issue #34).
- **With the camera off, a frame waiting for Ctrl+Alt+X stays up** with its
  handles. Otherwise a frame shown while the camera is off goes after 2 s.

## Shortcuts beside the frame (issue #10)

Proposal v1, 2026-12-28: https://claude.ai/artifact/JDQeZN2ncW1pBMPdeFdoTP
(L1–L6). **Verdict: accepted with two changes, 2026-12-28.**

- **L1, the presets are always shown too.** The full list is built as proposed.
  The maintainer also wanted the presets *"always on unless turned off by a
  preference (no hotkey)"* (`show_presets`). They were first built beside the
  frame. After trying that, the same day: *"don't show the presets on the side
  anymore, they'll just be part of the help list. show them at the top"*, in
  the size tag's red and *"aligned to the right"*. So they are one line above
  the frame, as many as fit, stacked over the tag or hint bar when in the way.
- **The presets line stays up while the frame moves**, unlike the list. The
  maintainer: *"don't make them disappear while moving, it's distracting. leave
  it visible like the size tag and the bottom hint bar."*
- **No presets on a drawn frame** (2026-12-29). The maintainer: *"don't show
  the top preset hints when in free drag mode."* Read as a frame drawn with
  Ctrl+Shift+Space, whose size was chosen by hand. They come back on switching
  to a preset, following the mouse, or turning the preference on. A frame
  pinned with Ctrl+Alt+F keeps them. The full list still has them.
- **Ctrl+Alt+H is on the hint bar**, after the screenshot hint. A config file
  from before this feature gets it too, if its hints are the old defaults.
- **L3, the hint bar stays** while the list shows. The panel moves outwards
  where it would cover the hint bar or the tag.
- **L2, L4–L6 as proposed:** right side, then left, then hidden; off while the
  frame moves; Ctrl+Alt+H, off by default; with the camera off the key puts the
  frame up with the list and never starts the camera. Drawing a new area ends
  that, so the frame goes after its screenshot as usual.

**Why it goes while the frame moves.** It is large, and would keep jumping from
side to side. It goes on the first move and comes back after 300 ms at rest. It
was first hidden to keep it out of the camera, which the next section does now.

## Keeping the overlays out of the picture (issues #17, #25, #27, #34)

A compositor goes on showing an overlay in its old place until it next draws. A
frame that moves over that place then has the overlay in its picture, although
no overlay is ever placed inside the frame. With the outline following the
mouse, about half the camera pictures had some of it under picom, and most of
them under Muffin.

- **The app looks at the screen instead of waiting a fixed time** (`xui.Clear`).
  It reads single pixels that an overlay covers now and none did before. Once
  they show, the old places have gone too. A fixed wait is too long for a quick
  desktop and too short for a busy one: Muffin has needed 460 ms.
- **What it looks for is red**, because a page can be as dark as the bars before
  they get there. So each dark bar has one red pixel in every corner.
- **It has limits.** A menu can lie over the overlays, so after 200 ms half of
  the pixels will do, and after 1.5 s it goes ahead anyway.
- **A short wait follows the first sighting**, a quarter of the time it took.
  Without it, 1 run in 4 on a slowed Muffin still had pictures with an overlay
  in them, probably because the screen is updated in pieces.
- **The camera takes a picture, then moves the frame**, so that a compositor has
  until the next picture to catch up. The frame is one picture behind the mouse,
  and a picture is always of the place the outline is round.
- **If the screen isn't clear in time, the camera repeats its last picture.** A
  slow desktop gets fewer new pictures while the frame moves, never a wrong one.
- **The overlays have an alpha channel, and never use it.** Muffin puts a shadow
  round every other kind of window, whatever its type says, and half of that
  falls inside the frame.

`TestOverlaysStayOutOfTheCamera`, `TestDrawnAreaHasNoOutline` and
`TestNothingShadesTheFrame` run the real camera loop under picom and Muffin
(`scripts/e2e.sh`).

## Actions from the command line (issue #18)

`screen-cam <action>` does it in the app already running. The built-in
shortcuts stay the default: the desktop can't own the scroll wheel or nine
preset keys without a lot of setting up. This is for people who would rather
map a key themselves, for scripts, and because a Wayland desktop doesn't let an
app take keys (Wayland itself is still a non-goal).

- **Every shortcut has a command**, under its `config.json` name, so no action
  depends on the app holding a key. `TestActionsCoverTheShortcuts` keeps it so.
- **A Unix socket beside the lock** in `$XDG_RUNTIME_DIR`, one line each way.
  Not D-Bus: that needs a session bus, which a script or a console login may not
  have. Only the same user is answered.
- **App not running: an error, not a start.** Starting it takes the keys and
  the camera device, more than someone pressing a screenshot key asked for.
  With no terminal to print to, the error is a notification.
- **"ok" means taken, not finished.** Selecting waits for the user, and a
  screenshot reports its own result on the frame.
- **`select` waits up to a second for the keyboard**, as it does for a menu: the
  desktop holds it until the shortcut's key is let go.

## Annotating a screenshot (issue #13)

Proposal v1, 2026-12-30: https://claude.ai/artifact/AHS1NBAhHNNbm9qxve2Giz
(A1–A10). **Verdict: accepted with one change, 2026-12-30.** The maintainer
tried the in-place editor the same day: *"Drawing feels right. Typing goes to the
editor. everything looks and feels good and natural."*

- **A7, saving over the original is allowed, on purpose.** The proposal never
  overwrote an opened image. The maintainer: *""never" overwritten is a bit
  strong. I'd like to have the option to save over the original, but as a
  conscious choice like 'file > save (overwrite original)' with no shortcut
  key"*. So Ctrl+S still saves a copy, and the File menu gets a separate item.
- **Later:** crop ("lower priority"). A solid black box beside pixelate was put
  off too, and has since been added (issue #24).
- **A8 changes the spec:** its non-goal is now overlays other than the user's
  own markup on a frozen picture.

Built as four pull requests: the tools and the in-place editor; the window and
opening images; the saving preferences; what a call sees (§The live feed).

Choices made while building:

- **The in-place editor asks for the keyboard focus; it doesn't grab the
  keyboard**, as drawing an area does. An editor can stay open for minutes, and
  a grab that long would keep the screen from locking. So clicking another
  window takes the keyboard there, and clicking the picture brings it back. It
  gives the focus back when it closes.
- **While annotating, only the camera shortcut works.** Anything that moves or
  resizes the frame is ignored, and a command from another launch is refused.
- **The black box has no colours and no edge** (issue #24). It is there to hide,
  so nothing of the picture shows through it: it is drawn over every pixelated
  area, whichever came first. Other marks go on top of it.
- **What is under a black box is left out of the pixelation round it.** A block
  that reaches out from under the box would otherwise show its average colour.
- **The line is always level** (issue #36), with or without Shift. An arrow can
  go at any angle.
- **Pixelate blocks are at least 14 pixels**, and up to 32 for a tall area,
  because tall usually means large text. They average the original picture only.
- **A bar that has to lie over the picture has a grip** to drag it by. It was
  not in the mock.
- **`golang.org/x/text`** decodes the older keysyms that Polish, Czech, Russian
  and Greek layouts still send. The marks use Go Bold, the window Go Regular.
- **Each editor window belongs to a process of its own**, `screen-cam edit`, even
  when the tray app opens it. Quitting or upgrading Screen Cam then can't take
  unsaved marks along, and a crash in the editor can't stop the camera. It calls
  itself `screen-cam-edit`, because the installer stops everything named
  `screen-cam`. X has no clipboard store, so the process stays after its window
  closes for as long as what it copied can still be pasted.
- **A picture moves from the frame to a window** through that process's standard
  input, with its marks and undo steps. The editor on the frame closes only once
  the window says it is up.
- **Ctrl+S in a window makes one copy and goes on saving to it.** In place, each
  Ctrl+S makes a new file, as a screenshot does.
- **Save over original… asks first**, writes the file's own format, and replaces
  it in one step, so a full disk can't leave half a photo. Transparent parts of an
  opened image are white, because marks need something to be drawn on; saving that
  over the original would lose them, so it is off for those images.
- **"Annotate every screenshot" follows "Copy selected area".** With that off,
  drawing an area only places the frame, so the editor waits for the screenshot
  shortcut.
- **The unmarked file comes first**, even when asking where to save: Ctrl+Alt+X
  asks about the plain picture, then opens the editor. Cancelling that dialog
  skips the file, not the editor. The editor shows the same picture as the file;
  it isn't captured again.
- **The in-place editor leaves the screen while it asks where to save.** Its
  windows are above everything, a dialog included.
- **An empty `screenshot_dir` also asks.** Until now it meant the default folder.
- **One save dialog at a time.** Holding the shortcut down would open a pile of
  them, and the clipboard should keep the picture being saved.
- **The call sees the picture and the marks, and nothing else.** The editor draws
  that separately from what is on screen, which also has dashes round a selected
  mark and a text cursor.
- **Switching markup off forgets the camera's copy.** Otherwise switching it on
  again could show, for a moment, something pixelated in between.
- **The feed's buttons are for the in-place editor.** A window doesn't freeze the
  frame, so the camera goes on showing whatever is there.
- **Installing must not take over as the image viewer.** On a desktop that names
  no default, the newest entry can become it, so `install.sh` puts back what
  opened each type before.

Settled by the maintainer beforehand, 2026-12-30:

- **Built in**, with arrows, boxes, circles, text, numbers that count up,
  pixelate and highlight. Marks can be moved, deleted and undone, not resized.
- **Both editors**, in place on the screen and in a window: *"both, user can
  choose via preference"*.
- **Ctrl+Alt+E goes straight to editing** the frame that is up. Also: open the
  editor after a screenshot (a preference), open an image file from the menu or
  the file manager, and *"open from clipboard"*.
- **Copied automatically** on a screenshot or when the editor opens. Ctrl+C
  copies. Ctrl+S saves to the folder in the preferences, or asks if that is the
  preference or no folder is set.
- **Markup on a call** is wanted, *"but that should be a toggle"*. It moves
  the "overlays" non-goal in `spec.md`, which A8 asked about.
- **Later, issue #22:** other styles and colours for the number circles. The
  first version has the dark circle only.

## The live feed (issue #13)

Proposal v1, 2026-12-30: https://claude.ai/artifact/KfdAkYuABEJQMkQvDZiYuT
(F1–F8). **Verdict: all accepted, 2026-12-30.** It replaces a first version with
one camera button and a remembered preference. Trying that, the maintainer took
the button for the camera's own switch, and found that something prepared with
the feed on could not be hidden first: *"this is an area that can be very
embarrassing if someone shares on camera something they didn't expect to"*.

- **The rule behind the rest: once something may have been hidden, a call never
  sees that place without it, unless it was already looking at it.**
  `TestMarkupOnFeed` counts the pictures that break it.
- **F1, the lamp is outside the frame**, always. While live, the camera shows the
  screen itself, so a lamp inside would be on the call. It goes above, or below if
  there is no room. While annotating with no room for either, it lies over the
  picture, which a call gets separately. A live frame that fills the screen has
  no lamp, only the tray icon.
- **F2, "Live", not "Recording"**, *"which implies something being saved
  somewhere"*. And "Live. Markup showing.", because "Live: markup" reads as if the
  markup is what's live.
- **F3, two buttons**, one for the feed and one for the markup, always there.
- **F4, markup is not remembered.** It is on when the feed starts while
  annotating, and off when annotating starts while live.
- **F5, no earlier picture means the off card**, not the unmarked picture.
- **F6, closing by any route turns the feed off if the call could see the
  marks.** Only paused, it goes back to live. The review said so without
  exception. Building it showed two cases where a call has never seen the place:
  the feed was started while annotating and the markup then switched off, or the
  area was drawn while live. Those turn the feed off as well.
- **F7, the lamp has its own preference** (`show_lamp`), so hiding the outline
  doesn't also hide that the camera is live.
- **On a narrow frame the size label moves up a row** to make way for the lamp.
- **The shortcut does nothing for a second after closing has turned the feed
  off.** Someone who presses Esc and then Ctrl+Alt+C to be sure would otherwise
  go live.
- **The lamp stays lit if the desktop has animations switched off.**
- **F8, sharing as a window** (issue #35), is built. See the next section.
- **No mirror button.** Call apps mirror only your own preview, so flipping the
  picture here would show everyone else a mirror image.

## The window to share (issue #35)

- **One decision, two places to show it.** The camera loop chooses each picture
  and gives the same one to the camera and the window, so the live feed's rules
  can't differ between them. `TestFeedWindow` compares the two throughout.
- **The window is the frame's size, and the user can't change it.** A call then
  gets every pixel. It changes with the frame, and Chromium follows that during a
  share. Under 320×180 the picture sits in the middle of the window.
- **No minimise button, and a notification if it is minimised anyway.** Chromium
  freezes a minimised window on its last picture. Covered, it stays live. A
  desktop can still minimise it from the taskbar or with "show desktop".
- **It works without the camera device.** Closing it then turns the feed off,
  because nothing is left to show it.
- **Drawn whole, off the screen first**, so a call never gets half a picture.
- **Full screen is about 20 to 30 pictures a second** at 2560×1440 on a virtual
  display. Shared memory would be faster, if that turns out to be too few.
- **Not tried:** Firefox and Zoom's own app.

## Session reports

- 2026-11-17, M2 tray build (v0.1.0-rc1): https://claude.ai/artifact/D9cqzygop3HJEzCmLPNtBw

## M3 design review

Proposal v1, 2026-11-17: https://claude.ai/artifact/DKsU1ZM9ug9kVFo18DqBei
(hint bar H1–H3, screenshots S1–S5, release builds R1–R2, installer I1–I3).
**Verdict: accepted, 2026-11-17.** The maintainer: *"All proposals on this page
accepted, in synthesis with my comments."* The comments:

- **S2 folder, amended.** *"This is ok for a default but remove the space. I'd
  also want it configurable in Preferences please."* Default is
  `~/Pictures/ScreenCam` (the space removed, read literally). The app has no
  Preferences window, so the folder is set by **Screenshot folder…** in the
  tray menu (folder picker → `screenshot_dir`); whether to grow a Preferences
  submenu/window instead is proposal P1. **P1 accepted 2026-11-25: option B**
  — a **Preferences ▸** submenu holding Screenshot folder…, Show outline,
  Show shortcut hints and Start at login. Follow mouse stays top-level (a
  mode with its own shortcut, not a setting).
- **R1, question.** *"is it possible to build for mac and windows too"* —
  answered: building is trivial, running is a port (virtual camera, capture,
  overlay, shortcuts and clipboard are all Linux/X11). R1 stays Linux
  amd64 + arm64 for v0.2.0; a port would be its own milestone. **Answered
  2026-11-17:** *"Mac matters more than windows."* A macOS port is the next
  milestone candidate (starts with a kickoff); Windows is not planned.
  2026-11-25: *"keep it linux only for now"* — the port will be started
  from a macOS session.
- **I3, done 2026-11-17:** the repo is public. **R2, 2026-11-25:** tag
  v0.2.0 by hand; `jat release` gets a fix in its own repo (it read its own
  releases, not the repo it ran in).

Deviation, recorded: an unknown name in `"hints"` is reported by notification,
not the size tag the mock described — the tag is invisible while the camera is
off, which is exactly when someone edits the file.

- **Installer, not an apt repo (I1).** A signed apt repo needs key management
  and hosting for a one-binary app with no dependencies; a checksummed release
  download gets the same result. The installer stays user-level except the
  optional camera-module step, which uses sudo and asks first.

## The editor in the docs (issue #31)

The docs site runs the real editor, compiled to WebAssembly, rather than a copy
of it in JavaScript. A copy would fall behind at the first new tool. The editor
draws its own picture and toolbar and has no X11 in it, so the page only has to
show them.

- **The pretend app round it follows the app's rules for the feed**
  (`internal/demo`), because what a call sees is the part worth trying. Its test
  holds it to those rules, and its messages to the app's words.
- **The toolbar is cut into real buttons.** They wrap on a phone, and a screen
  reader can name them.
- **It takes few keys:** only while the demo has the focus, and only the
  editor's own, so scrolling, Tab and the browser's shortcuts still work.
- **On touch a button acts when the finger lifts.** Just after a drag, Chrome can
  take a tap as one to stop the page scrolling, and then sends no click.
- **It loads nothing from anywhere else,** and everything in its picture is made
  up.

The site has the docs of every release, with a menu to choose one.

- **Each is built from its own tag,** by the builder in it, so a change to the
  site can't break the docs of an old release.
- **A `docs-vX.Y.Z-N` tag puts a release's docs right** without a release. It
  isn't `vX.Y.Z-something`, because every `v*` tag is a version of the app. It is
  refused if the app's code differs from that release's.

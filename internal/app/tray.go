package app

import (
	"fmt"
	"time"

	"fyne.io/systray"

	"github.com/gostega/screen-cam/internal/draw"
	"github.com/gostega/screen-cam/internal/viewport"
)

// maxPresetSlots is how many preset items the menu can show. Menu items are
// created once and shown or hidden, because the tray protocol appends new
// items at the end of the menu rather than where the presets are.
const maxPresetSlots = 20

// tray is the menu in figure tray-menu (design review v2), with the M3
// additions of figure tray-menu-m3. Shortcut hints sit
// in the item titles: the tray protocol has no accelerator column.
type tray struct {
	status, toggle, selectArea, annotate  *systray.MenuItem
	share                                 *systray.MenuItem
	shot, openShots, shotsDir, hints      *systray.MenuItem
	shotOnSelect, presetsBar, list        *systray.MenuItem
	openImage, openClip, inWindow         *systray.MenuItem
	askWhere, annotateShots, lamp         *systray.MenuItem
	presets                               [maxPresetSlots]*systray.MenuItem
	save, editPresets, editShortcuts      *systray.MenuItem
	bigger, smaller, aspect               *systray.MenuItem
	follow, outline, login, version, quit *systray.MenuItem
	iconLive                              bool
	iconSet                               bool

	// What the menu last showed, so an update sends only what changed.
	titles      map[*systray.MenuItem]string
	presetShown [maxPresetSlots]bool
	shotsTip    string
}

// trayInterval is the least time between two menu updates. The desktop
// re-reads the whole menu for each changed item, which made it stutter when
// a resize shortcut or the wheel changed the size many times a second.
const trayInterval = 150 * time.Millisecond

// setTitle retitles it unless it already says s.
func (t *tray) setTitle(it *systray.MenuItem, s string) {
	if old, ok := t.titles[it]; ok && old == s {
		return
	}
	t.titles[it] = s
	it.SetTitle(s)
}

func runTray(a *App) {
	systray.Run(func() { a.buildTray() }, func() {})
}

func (a *App) buildTray() {
	t := &tray{titles: map[*systray.MenuItem]string{}}
	a.tray = t
	systray.SetIcon(draw.TrayIcon(false))
	systray.SetTitle("Screen Cam")
	systray.SetTooltip("Screen Cam")
	systray.SetOnTapped(a.toggle) // left-click toggles (tray-menu 1)

	t.status = systray.AddMenuItem("", "")
	t.status.Disable()
	t.toggle = systray.AddMenuItem("", "")
	t.share = systray.AddMenuItem("Open window to share", "")
	t.selectArea = systray.AddMenuItem("", "")
	t.shot = systray.AddMenuItem("", "")
	t.annotate = systray.AddMenuItem("", "")
	t.openImage = systray.AddMenuItem("Open image…", "")
	t.openClip = systray.AddMenuItem("Open image from clipboard", "")
	t.openShots = systray.AddMenuItem("Open screenshots folder", "")
	systray.AddSeparator()
	head := systray.AddMenuItem("Presets", "")
	head.Disable()
	for i := range t.presets {
		t.presets[i] = systray.AddMenuItemCheckbox("", "", false)
		t.presets[i].Hide()
	}
	t.save = systray.AddMenuItem("", "")
	t.editPresets = systray.AddMenuItem("Edit presets file…", a.presetsPath)
	t.editShortcuts = systray.AddMenuItem("Edit shortcuts file…", a.configPath)
	systray.AddSeparator()
	t.bigger = systray.AddMenuItem("", "")
	t.smaller = systray.AddMenuItem("", "")
	t.aspect = systray.AddMenuItem("", "")
	t.follow = systray.AddMenuItemCheckbox("", "", true)
	// Settings that persist sit in one submenu (M3 review P1, option B).
	prefs := systray.AddMenuItem("Preferences", "")
	t.shotsDir = prefs.AddSubMenuItem("Screenshot folder…", "")
	t.askWhere = prefs.AddSubMenuItemCheckbox("Ask where to save each time", "", false)
	t.shotOnSelect = prefs.AddSubMenuItemCheckbox("Copy selected area to clipboard", "", true)
	t.annotateShots = prefs.AddSubMenuItemCheckbox("Annotate every screenshot", "", false)
	t.inWindow = prefs.AddSubMenuItemCheckbox("Annotate in a window", "", false)
	t.outline = prefs.AddSubMenuItemCheckbox("Show outline", "", true)
	t.lamp = prefs.AddSubMenuItemCheckbox("Show live lamp", "", true)
	t.hints = prefs.AddSubMenuItemCheckbox("Show shortcut hints", "", true)
	t.presetsBar = prefs.AddSubMenuItemCheckbox("Show presets above the frame", "", true)
	t.list = prefs.AddSubMenuItemCheckbox("Show shortcut list", "", false)
	t.login = prefs.AddSubMenuItemCheckbox("Start at login", "", false)
	systray.AddSeparator()
	t.version = systray.AddMenuItem("", "")
	t.version.Disable()
	t.quit = systray.AddMenuItem("Quit", "")

	go a.trayClicks()
	go a.trayUpdates()
	a.refresh()
}

func (a *App) trayClicks() {
	t := a.tray
	presetClicks := make(chan int)
	for i, it := range t.presets {
		go func() {
			for range it.ClickedCh {
				presetClicks <- i
			}
		}()
	}
	for {
		select {
		case <-t.toggle.ClickedCh:
			a.toggle()
		case <-t.share.ClickedCh:
			a.openFeedWindow()
		case <-t.selectArea.ClickedCh:
			a.selectArea()
		case <-t.shot.ClickedCh:
			a.screenshot()
		case <-t.annotate.ClickedCh:
			a.annotate()
		case <-t.openImage.ClickedCh:
			a.openEditor(nil)
		case <-t.openClip.ClickedCh:
			a.openEditor(nil, "--clipboard")
		case <-t.askWhere.ClickedCh:
			a.setAskWhere(!t.askWhere.Checked())
		case <-t.annotateShots.ClickedCh:
			a.setAnnotateShots(!t.annotateShots.Checked())
		case <-t.inWindow.ClickedCh:
			a.setAnnotateInWindow(!t.inWindow.Checked())
		case <-t.openShots.ClickedCh:
			a.openShots()
		case <-t.shotsDir.ClickedCh:
			a.chooseShotsDir()
		case <-t.shotOnSelect.ClickedCh:
			a.setShotOnSelect(!t.shotOnSelect.Checked())
		case <-t.hints.ClickedCh:
			a.setHintsShown(!t.hints.Checked())
		case <-t.presetsBar.ClickedCh:
			a.setPresetsShown(!t.presetsBar.Checked())
		case <-t.list.ClickedCh:
			a.setListShown(!t.list.Checked())
		case i := <-presetClicks:
			a.selectPreset(i)
		case <-t.save.ClickedCh:
			a.savePreset()
		case <-t.editPresets.ClickedCh:
			a.editFile(a.presetsPath)
		case <-t.editShortcuts.ClickedCh:
			a.editFile(a.configPath)
		case <-t.bigger.ClickedCh:
			a.scale(1.1)
		case <-t.smaller.ClickedCh:
			a.scale(1 / 1.1)
		case <-t.aspect.ClickedCh:
			a.nextAspect()
		case <-t.follow.ClickedCh:
			a.togglePin()
		case <-t.outline.ClickedCh:
			a.setOutline(!t.outline.Checked())
		case <-t.lamp.ClickedCh:
			a.setLampShown(!t.lamp.Checked())
		case <-t.login.ClickedCh:
			a.setAutostart(!t.login.Checked())
		case <-t.quit.ClickedCh:
			systray.Quit()
			return
		}
	}
}

func hint(title, key string) string {
	if key == "" {
		return title
	}
	return title + "    " + key
}

// refresh brings everything around the frame, the menu and the icon in line with the state.
// The menu follows on its own goroutine, so a resize never waits for it.
func (a *App) refresh() {
	a.logState()
	a.updateHints()
	a.updatePanel()
	a.updateEditor()
	select {
	case a.trayDirty <- struct{}{}:
	default: // an update is already due, and will read the latest state
	}
}

// trayUpdates updates the menu when refresh asks: at once, then at most
// every trayInterval while changes keep coming.
func (a *App) trayUpdates() {
	for range a.trayDirty {
		a.updateTray()
		time.Sleep(trayInterval)
	}
}

func (a *App) updateTray() {
	t := a.tray
	a.mu.Lock()
	live, pinned, camErr := a.live, a.pinned, a.noFeedLocked()
	w, h, active := a.w, a.h, a.active
	presets := append(a.presets[:0:0], a.presets...)
	sc := a.conf.Shortcuts
	outlineOn, hintsOn := a.conf.ShowOutline, a.conf.ShowHints
	presetsOn, listOn := a.conf.ShowPresets, a.conf.ShowList
	shotsDir, shotOnSelect := a.conf.ScreenshotDir, a.conf.ScreenshotOnSelect
	inWindow, annotateShots, askWhere := a.conf.AnnotateInWindow, a.conf.AnnotateShots, a.conf.AskWhere
	lampOn := a.conf.ShowLamp
	aspect := viewport.Aspects[viewport.AspectIndex(viewport.Rect{W: w, H: h})]
	a.mu.Unlock()

	mode := "following mouse"
	if pinned {
		mode = "pinned"
	}
	switch {
	case camErr != nil:
		t.setTitle(t.status, "Camera unavailable: "+camErr.Error())
	case live:
		t.setTitle(t.status, fmt.Sprintf("Live · %d×%d · %s", w, h, mode))
	default:
		t.setTitle(t.status, fmt.Sprintf("Off · %d×%d · %s", w, h, mode))
	}
	if live {
		t.setTitle(t.toggle, hint("Stop camera", sc.Toggle))
	} else {
		t.setTitle(t.toggle, hint("Start camera", sc.Toggle))
	}
	for i, it := range t.presets {
		if i >= len(presets) {
			if t.presetShown[i] {
				it.Hide()
				t.presetShown[i] = false
			}
			continue
		}
		key := ""
		if i < 9 {
			key = fmt.Sprintf("%s+%d", sc.PresetMods, i+1)
		}
		t.setTitle(it, hint(presets[i].Label(), key))
		setChecked(it, i == active)
		if !t.presetShown[i] {
			it.Show()
			t.presetShown[i] = true
		}
	}
	t.setTitle(t.selectArea, hint("Select area", sc.Select))
	t.setTitle(t.shot, hint("Take screenshot", sc.Screenshot))
	t.setTitle(t.annotate, hint("Annotate", sc.Annotate))
	if t.shotsTip != shotsDir {
		t.shotsDir.SetTooltip(shotsDir)
		t.shotsTip = shotsDir
	}
	t.setTitle(t.save, hint("Save current size as preset…", sc.Save))
	t.setTitle(t.bigger, hint("Bigger", sc.Bigger))
	t.setTitle(t.smaller, hint("Smaller", sc.Smaller))
	next := viewport.Aspects[(viewport.AspectIndex(viewport.Rect{W: w, H: h})+1)%len(viewport.Aspects)]
	t.setTitle(t.aspect, hint(fmt.Sprintf("Aspect: %d:%d  ▸ %d:%d", aspect[0], aspect[1], next[0], next[1]), sc.Aspect))
	t.setTitle(t.follow, hint("Follow mouse", sc.Pin+" pins"))
	setChecked(t.follow, !pinned)
	setChecked(t.outline, outlineOn)
	setChecked(t.lamp, lampOn)
	setChecked(t.hints, hintsOn)
	setChecked(t.presetsBar, presetsOn)
	t.setTitle(t.list, hint("Show shortcut list", sc.List))
	setChecked(t.list, listOn)
	setChecked(t.shotOnSelect, shotOnSelect)
	setChecked(t.inWindow, inWindow)
	setChecked(t.annotateShots, annotateShots)
	setChecked(t.askWhere, askWhere)
	setChecked(t.login, autostartEnabled())
	t.setTitle(t.version, fmt.Sprintf("screen-cam %s · %s", a.Version, a.cfg().Device))

	if !t.iconSet || t.iconLive != live {
		systray.SetIcon(draw.TrayIcon(live))
		t.iconLive, t.iconSet = live, true
	}
}

func setChecked(it *systray.MenuItem, on bool) {
	if it.Checked() == on {
		return
	}
	if on {
		it.Check()
	} else {
		it.Uncheck()
	}
}

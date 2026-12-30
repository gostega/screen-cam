package app

import (
	"fmt"
	"strings"

	"github.com/gostega/screen-cam/internal/config"
	"github.com/gostega/screen-cam/internal/draw"
	"github.com/gostega/screen-cam/internal/viewport"
)

// listOrder is the shortcuts in the full list, in order. "scroll" is the
// mouse wheel with scroll_modifiers.
var listOrder = []string{"toggle", "pin", "screenshot", "annotate", "save", "aspect", "bigger", "smaller", "scroll", "list", "select"}

// splitKey is "Ctrl+Alt+C" as its modifiers, both parsed and as written, and
// the key alone.
func splitKey(s string) (mods uint16, written, key string) {
	i := strings.LastIndex(s, "+")
	if i <= 0 {
		return 0, "", s
	}
	mods, _ = config.ParseMods(s[:i])
	return mods, s[:i], s[i+1:]
}

// presetRows is the presets that have a shortcut, under a heading that says
// what to hold.
func presetRows(c config.Config, presets []config.Preset, active int) []draw.Row {
	if len(presets) == 0 {
		return nil
	}
	rows := []draw.Row{{Key: c.Shortcuts.PresetMods + "+<number> presets:", Head: true}}
	for i, p := range presets[:min(len(presets), 9)] {
		rows = append(rows, draw.Row{Key: fmt.Sprintf("%d:", i+1), Label: p.Name, Active: i == active})
	}
	return rows
}

// presetItems is the presets that have a shortcut, for the bar above the
// frame, and what to hold for them.
func presetItems(c config.Config, presets []config.Preset) (held string, items []string) {
	for i, p := range presets[:min(len(presets), 9)] {
		items = append(items, fmt.Sprintf("%d: %s", i+1, shorten(p.Name, 40)))
	}
	return c.Shortcuts.PresetMods + "+", items
}

// shorten cuts s to n characters, so that one long name can't fill the bar.
func shorten(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// listRows is every shortcut: the presets, then the others grouped by what to
// hold. One that shares its modifiers with no other is written out in full.
func listRows(c config.Config, presets []config.Preset, active int, live, pinned bool) []draw.Row {
	type group struct {
		written string
		names   []string
	}
	keys := c.Shortcuts.ByName()
	keys["scroll"] = c.Shortcuts.ScrollMods + "+scroll"
	groups := map[uint16]*group{}
	var order []uint16
	for _, n := range listOrder {
		if keys[n] == "" {
			continue // switched off
		}
		mods, written, _ := splitKey(keys[n])
		if groups[mods] == nil {
			groups[mods] = &group{written: written}
			order = append(order, mods)
		}
		groups[mods].names = append(groups[mods].names, n)
	}
	label := func(n string) string {
		switch n {
		case "scroll":
			return "bigger / smaller"
		case "list":
			return "hide this list"
		}
		return hintLabel(n, live, pinned)
	}

	rows := presetRows(c, presets, active)
	gap := func() {
		if len(rows) > 0 {
			rows = append(rows, draw.Row{})
		}
	}
	var alone []draw.Row
	for _, m := range order {
		g := groups[m]
		if len(g.names) == 1 {
			alone = append(alone, draw.Row{Key: keys[g.names[0]] + ":", Label: label(g.names[0])})
			continue
		}
		gap()
		rows = append(rows, draw.Row{Key: g.written + "+<key>:", Head: true})
		for _, n := range g.names {
			_, _, key := splitKey(keys[n])
			rows = append(rows, draw.Row{Key: key + ":", Label: label(n)})
		}
	}
	if len(alone) > 0 {
		gap()
		rows = append(rows, alone...)
	}
	return rows
}

// lampLocked is the lamp above the frame and what it says. While the frame is
// annotated the editor has its own. Called with a.mu held.
func (a *App) lampLocked() (draw.Feed, string) {
	switch {
	case a.live && a.conf.ShowLamp:
		return draw.FeedLive, draw.FeedLive.String()
	case !a.live && a.wentOff:
		says := draw.FeedOff.String()
		if k := a.conf.Shortcuts.Toggle; k != "" {
			says += " | " + k + " to go live"
		}
		return draw.FeedOff, says
	}
	return draw.NoFeed, ""
}

// updatePanel refreshes the lamp and the presets above the frame and the list
// beside it.
// It runs on several goroutines, and one that read the state first must not
// show it last.
func (a *App) updatePanel() {
	if a.ui == nil {
		return
	}
	a.panelMu.Lock()
	defer a.panelMu.Unlock()
	a.mu.Lock()
	c, presets, active, live, pinned, drawn := a.conf, a.presets, a.active, a.live, a.pinned, a.drawn
	feed, says := a.lampLocked()
	a.mu.Unlock()
	a.ui.SetLamp(feed, says, a.steady.Load())
	held, items := presetItems(c, presets)
	a.ui.SetPresets(held, items, c.ShowPresets && !drawn)
	var list []draw.Row
	if c.ShowList {
		list = listRows(c, presets, active, live, pinned)
	}
	a.ui.SetPanel(list)
}

// toggleList is the list shortcut. It hides a list that is on screen and
// otherwise shows it, so with the camera off it never seems to do nothing.
func (a *App) toggleList() {
	a.mu.Lock()
	visible := a.conf.ShowList && (a.live || a.ui.Shown().W > 0)
	a.mu.Unlock()
	a.setListShown(!visible)
}

// setListShown turns the full list on or off. With the camera off it also
// puts the frame up for the list to sit beside, until the list is turned off,
// the camera starts or a new area is drawn. It never starts the camera.
func (a *App) setListShown(on bool) {
	px, py, err := a.ui.Pointer()
	a.mu.Lock()
	if a.annotating {
		a.mu.Unlock()
		return
	}
	a.conf.ShowList = on
	c := a.conf
	if !on && a.helping && !a.waiting {
		a.ui.Hide() // still locked, so not once an editor has opened
	}
	a.helping = on && !a.live
	var show viewport.Rect
	if a.helping {
		if !a.waiting && !(a.pinned && a.rect.W > 0) {
			a.rect = a.currentRectLocked()
			if err == nil {
				a.rect = viewport.CenteredOn(px, py, a.w, a.h, a.screenW, a.screenH)
			}
		}
		show = a.rect
	}
	a.mu.Unlock()
	a.refresh()
	a.mu.Lock()
	if show.W > 0 && !a.annotating {
		a.ui.Move(show)
	}
	a.mu.Unlock()
	a.saveConfig(c, "Could not save the shortcut list setting")
}

func (a *App) setPresetsShown(on bool) {
	a.mu.Lock()
	a.conf.ShowPresets = on
	a.drawn = a.drawn && !on // asked for just now, so show them on this frame too
	c := a.conf
	a.mu.Unlock()
	a.saveConfig(c, "Could not save the presets setting")
	a.refresh()
}

func (a *App) saveConfig(c config.Config, failed string) {
	if err := config.SaveConfig(a.configPath, c); err != nil {
		notify(failed, err.Error())
	}
}

package tui

import (
	"fmt"
	"time"

	"github.com/gdamore/tcell/v2"
)

type upgrade struct {
	version   string
	restart   bool
	since     time.Time
	choose    func(bool)
	reconnect func()
}

func (m *model) upgradeKey(e *tcell.EventKey) {
	u := m.upgrade
	k, ch := e.Key(), e.Rune()
	switch {
	case k == tcell.KeyCtrlC || k == tcell.KeyRune && ch == 'q':
		m.quit = true
	case !u.since.IsZero():
		if k == tcell.KeyEsc {
			u.reconnect()
		}
	case k == tcell.KeyEsc:
		u.choose(false)
	case k == tcell.KeyTab || k == tcell.KeyBacktab:
		u.restart = !u.restart
	case k == tcell.KeyLeft || k == tcell.KeyRune && ch == 'h':
		u.restart = false
	case k == tcell.KeyRight || k == tcell.KeyRune && ch == 'l':
		u.restart = true
	case k == tcell.KeyEnter:
		if u.restart {
			u.since = m.now
		}
		u.choose(u.restart)
	}
}

func (m *model) drawUpgrade(c canvas) {
	u := m.upgrade
	waiting := !u.since.IsZero()
	title := "Restart the local daemon?"
	if waiting {
		title = fmt.Sprintf("Waiting for idle · %s", m.now.Sub(u.since).Truncate(time.Second))
	}
	version := u.version
	if version == "" {
		version = "Legacy build (unknown)"
	}
	w, h := min(c.w, 62), min(c.h, 12)
	x, y := (c.w-w)/2, (c.h-h)/2
	c.box(x, y, w, h, title, teal)
	x, y, w = x+2, y+1, w-4
	if h >= 11 {
		y++
	}
	c.put(x, y, 11, "Running", muted)
	c.put(x+11, y, w-11, version, amber)
	c.put(x, y+1, 11, "Client", muted)
	c.put(x+11, y+1, w-11, m.version, sky.Bold(true))
	y += 2
	if h >= 11 {
		y++
	}
	message := "Restart waits for runs, reviews and other terminals."
	if waiting {
		message = "Finish reviews and close other terrafin terminals."
	}
	for _, line := range wrapText(message, w, true) {
		c.put(x, y, w, line, base)
		y++
	}
	if u.version == "" {
		c.put(x, y, w, "Exits after 30 idle seconds.", amber)
	} else {
		c.put(x, y, w, "Run history stays on disk.", muted)
	}
	bottom := (c.h-h)/2 + h - 2
	if waiting {
		c.keys(x, bottom, w, "Esc", "Reconnect", "q", "Quit")
		return
	}
	keep, restart := teal.Bold(true).Reverse(true), base
	cursor := x
	if u.restart {
		keep, restart = restart, keep
		cursor += 19
	}
	c.put(cursor, bottom-1, 1, "›", teal)
	c.put(x+2, bottom-1, w-2, "[ Keep running ]", keep)
	c.put(x+21, bottom-1, w-21, "[ Restart ]", restart)
	c.keys(x, bottom, w, "Tab", "Switch", "Enter", "Choose", "Esc", "Keep", "q", "Quit")
}

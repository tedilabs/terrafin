package tui

import (
	"context"
	"fmt"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/tedilabs/terrafin/internal/core"
	d "github.com/tedilabs/terrafin/internal/daemon"
)

type upgrade struct {
	version                    string
	restart                    bool
	since                      time.Time
	choose                     func(bool)
	reconnect                  func()
	force                      func(core.RestartStatus)
	status                     core.RestartStatus
	ready, confirming, forcing bool
	unavailable                bool
	offset, page               int
	typed, problem             string
}

func (u *upgrade) watch(ctx context.Context, client *d.Client, answers chan<- func()) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		status, err := client.RestartStatus(ctx)
		select {
		case answers <- func() { u.update(status, err) }:
		case <-ctx.Done():
			return
		}
		select {
		case <-tick.C:
		case <-ctx.Done():
			return
		}
	}
}

func (u *upgrade) update(status core.RestartStatus, err error) {
	u.ready = err == nil
	u.unavailable = err != nil
	if u.confirming && (err != nil || !u.status.Equal(status)) {
		u.typed, u.problem = "", "Runs changed. Review again."
	}
	if u.ready {
		u.status = status
	}
}

func (m *model) upgradeKey(e *tcell.EventKey) {
	u := m.upgrade
	k, ch := e.Key(), e.Rune()
	switch {
	case k == tcell.KeyCtrlC:
		m.quit = true
	case u.forcing:
	case k == tcell.KeyUp || !u.confirming && k == tcell.KeyRune && ch == 'k':
		u.offset = max(0, u.offset-1)
	case k == tcell.KeyDown || !u.confirming && k == tcell.KeyRune && ch == 'j':
		u.offset++
	case k == tcell.KeyPgUp:
		u.offset = max(0, u.offset-u.page)
	case k == tcell.KeyPgDn:
		u.offset += u.page
	case u.confirming:
		switch k {
		case tcell.KeyEsc:
			u.confirming, u.typed, u.problem = false, "", ""
		case tcell.KeyBackspace, tcell.KeyBackspace2:
			if len(u.typed) > 0 {
				u.typed = u.typed[:len(u.typed)-1]
			}
		case tcell.KeyCtrlU:
			u.typed = ""
		case tcell.KeyRune:
			if u.ready && ch >= ' ' && ch <= '~' && len(u.typed) < 12 {
				u.problem = ""
				u.typed += string(ch)
			}
		case tcell.KeyEnter:
			if u.ready && u.typed == "force" {
				u.forcing, u.confirming, u.typed = true, false, ""
				u.force(u.status)
			}
		}
	case k == tcell.KeyRune && ch == 'q':
		m.quit = true
	case k == tcell.KeyRune && ch == 'f' && u.ready:
		u.confirming, u.problem, u.typed = true, "", ""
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
	title, accent := "Restart the local daemon?", teal
	switch {
	case u.forcing:
		title, accent = "Stopping the daemon…", red
	case u.confirming:
		title, accent = "Force daemon restart?", red
		if u.problem != "" {
			title = u.problem
		}
	case waiting:
		title = fmt.Sprintf("Waiting for idle · %s", m.now.Sub(u.since).Truncate(time.Second))
	}
	version := u.version
	if version == "" {
		version = "Legacy build"
	}
	height := 11 + min(6, len(u.status.Blocking))
	if u.confirming {
		height += 2
	}
	w, h := min(c.w, 76), min(c.h, height)
	x, y := (c.w-w)/2, (c.h-h)/2
	c.box(x, y, w, h, title, accent)
	bottom := y + h - 2
	x, y, w = x+2, y+1, w-4
	padded := h >= 11 && !u.confirming || h >= 13
	if padded {
		y++
		bottom--
	}
	if !u.confirming || h >= 11 {
		if w >= 48 {
			c.put(x, y, 9, "Running", muted)
			c.put(x+9, y, w/2-10, version, amber)
			c.put(x+w/2, y, 8, "Client", muted)
			c.put(x+w/2+8, y, w-w/2-8, m.version, sky.Bold(true))
		} else {
			c.put(x, y, w, clip(version, w/2-1)+" → "+clip(m.version, w-w/2-2), bright)
		}
		y++
	}
	if padded {
		y++
	}
	end := bottom - 3
	if u.confirming {
		end = bottom - 5
	}
	if waiting && !u.confirming {
		end++
	}
	u.drawRuns(c, x, y, w, end-y+1, m.now)

	if u.confirming {
		c.put(x, bottom-4, w, "Other terminals will disconnect.", red)
		c.put(x, bottom-3, w, u.forceImpact(), red)
		warning := "Terraform may still write."
		if w >= 48 {
			warning += " Check state and locks."
		}
		c.put(x, bottom-2, w, warning, amber)
		next := c.put(x, bottom-1, w, "Type force › ", bright)
		c.put(next, bottom-1, w-(next-x), u.typed+"_", red.Bold(true))
		c.keys(x, bottom, w, "Enter", "Force restart", "Esc", "Back")
		return
	}
	note, st := "Detach other terrafin terminals.", muted
	if len(u.status.Blocking) > 0 && w >= 54 {
		note = "Finish blocking runs and detach other terminals."
	}
	if u.version == "" {
		note = "30 idle seconds once clear."
		if w >= 56 {
			note = "30 idle seconds after runs finish and terminals detach."
		}
	}
	if u.problem != "" {
		note, st = u.problem, red
	}
	if u.forcing {
		c.put(x, bottom-1, w, "Waiting for the daemon to exit…", amber)
		return
	}
	if u.unavailable {
		note, st = "Force unavailable. Retrying…", red
	}
	if waiting {
		c.put(x, bottom-1, w, note, st)
		c.keys(x, bottom, w, "Esc", "Reconnect", "f", "Force", "q", "Quit")
		return
	}
	c.put(x, bottom-2, w, note, st)
	keep, restart := teal.Bold(true).Reverse(true), base
	cursor := x
	if u.restart {
		keep, restart = restart, keep
		cursor += 19
	}
	c.put(cursor, bottom-1, 1, "›", teal)
	c.put(x+2, bottom-1, w-2, "[ Keep running ]", keep)
	c.put(x+21, bottom-1, w-21, "[ Restart ]", restart)
	if w < 50 {
		c.put(x, bottom, w, "Tab ↔  Enter OK  f Force  Esc Keep", base)
	} else {
		c.keys(x, bottom, w, "Tab", "Switch", "Enter", "Choose", "f", "Force", "Esc", "Keep", "q", "Quit")
	}
}

func (u *upgrade) forceImpact() string {
	var queued, reviews int
	for _, r := range u.status.Blocking {
		switch r.Status {
		case core.Queued:
			queued++
		case core.Pending:
			reviews++
		}
	}
	switch {
	case queued > 0 && reviews > 0:
		return fmt.Sprintf("Cancel %d queued · Lose %s", queued, countLabel(reviews, "review"))
	case reviews > 0:
		return countLabel(reviews, "review") + " will expire."
	case queued > 0:
		return countLabel(queued, "queued run") + " will be canceled."
	case u.status.Saved > 0:
		return countLabel(u.status.Saved, "saved plan") + " can reopen."
	default:
		return "The daemon will stop immediately."
	}
}

func (u *upgrade) drawRuns(c canvas, x, y, w, h int, now time.Time) {
	if !u.ready {
		if u.unavailable {
			c.put(x, y, w, "Cannot read blocking runs", red)
		} else {
			c.put(x, y, w, "Checking blocking runs…", muted)
		}
		return
	}
	runs := u.status.Blocking
	n := len(runs)
	u.page = max(0, h-1)
	u.offset = min(u.offset, max(0, n-u.page))
	last := min(u.offset+u.page, n)
	heading, st := "No blocking runs", green
	if n > 0 {
		heading, st = countLabel(n, "blocking run"), amber
	}
	if u.status.Saved > 0 {
		heading += fmt.Sprintf(" · %d saved", u.status.Saved)
	}
	if n > u.page {
		scroll := fmt.Sprintf("%d–%d/%d ↑↓", u.offset+1, last, n)
		c.put(x+w-width(scroll), y, width(scroll), scroll, muted)
		heading = clip(heading, w-width(scroll)-1)
	}
	c.put(x, y, w, heading, st.Bold(true))
	for _, run := range runs[u.offset:last] {
		y++
		left := fmt.Sprintf("#%d %s %s ", run.ID, run.Status, run.Action)
		if w >= 48 {
			left = fmt.Sprintf("#%-5d %-10s %-9s ", run.ID, run.Status, run.Action)
		}
		room := w
		if w >= 56 && !run.Expires.IsZero() {
			ttl := max(0, run.Expires.Sub(now)).Round(time.Second).String() + " left"
			room -= width(ttl) + 2
			c.put(x+room+2, y, w-room-2, ttl, muted)
		}
		next := c.put(x, y, room, left, color(string(run.Status)))
		c.put(next, y, room-(next-x), tail(run.Target, room-(next-x)), base)
	}
}

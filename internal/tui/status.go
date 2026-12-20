package tui

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/tedilabs/terrafin/internal/core"
)

func (m *model) header(c canvas) {
	x := c.put(0, 0, 10, " terrafin ", teal.Bold(true).Reverse(true)) + 1
	location := filepath.Base(m.snap.Catalog.Root)
	if m.view == runs {
		location = "All projects"
	} else if m.snap.Catalog.Root == "" {
		location = ""
	}
	if c.w < 64 {
		c.put(x, 0, c.w-x-10, tail(location, c.w-x-10), bright)
		c.keys(c.w-8, 0, 7, "?", "Keys")
		return
	}
	links := []string{"?", "Keys", "q", "Detach"}
	if c.w >= 80 {
		links = append([]string{"/", "Find"}, links...)
	}
	if c.w >= 110 && len(m.snap.Catalog.Projects) > 0 {
		links = append([]string{"1", "Explorer"}, links...)
	}
	right := c.w + 1
	for i := 0; i < len(links); i += 2 {
		right -= width(links[i]+links[i+1]) + 3
	}
	nav := right - 40
	visible := views
	if nav < x {
		visible = []string{projects, workspaces, runs}
		if m.view == modules {
			visible = []string{projects, modules, runs}
		}
		nav = right - 31
	}
	if w := nav - x - 1; w >= width(location) || w >= 10 {
		c.put(x, 0, w, tail(location, w), bright)
	}
	for _, view := range visible {
		label, st := ":"+view, muted
		if view == m.view || view == workspaces && m.view == stateView {
			label = "[" + label + "]"
			st = teal.Bold(true).Background(surface)
		}
		nav = c.put(nav, 0, len(label), label, st) + 1
	}
	c.keys(right, 0, c.w-right, links...)
}

type activity struct{ running, queued, review, failed, checks int }

func (m *model) activity() (a activity) {
	for i := range m.snap.Runs {
		r := &m.snap.Runs[i]
		switch {
		case !r.Open():
		case r.Unresolved:
			a.checks++
		case r.Status == core.Queued:
			a.queued++
		case r.Status.Active():
			a.running++
		case r.Status == core.Pending:
			a.review++
		case r.Status == core.Failed:
			a.failed++
		}
	}
	return a
}

// Render the shared queue outside the viewport used by dialogs and prompts.
// On small screens abbreviate the counts before dropping any of them.
func (m *model) statusBar(c canvas) {
	y := c.h - 1
	c.fill(0, y, c.w, base.Background(surface))
	accent, _, _ := teal.Decompose()
	mode, arrow := bright.Background(accent).Foreground(ocean), "▶"
	if c.plain {
		mode, arrow = bright.Background(selected), ">"
	}
	name := " " + strings.ToUpper(m.view) + " "
	left := c.put(0, y, len(name), name, mode)
	left = c.put(left, y, 1, arrow, teal.Background(surface))
	right := c.w
	a := m.activity()
	total := max(m.snap.Total, len(m.snap.Runs))
	limit := m.snap.Settings.MaxParallel
	type counter struct {
		n           int
		long, short string
		style       tcell.Style
	}
	items := []counter{
		{a.checks, countLabel(a.checks, "check"), "chk", red.Bold(true)},
		{a.failed, fmt.Sprintf("%d failed", a.failed), "fail", red},
		{a.review, fmt.Sprintf("%d review", a.review), "rev", amber.Bold(true)},
		{a.queued, fmt.Sprintf("%d queued", a.queued), "q", amber},
	}
	if m.snap.Warning != "" {
		right -= 11
		c.put(right, y, 11, " LOG ERROR ", red.Background(surface).Bold(true))
	}
	gap := 1
	fit := func(label string, st tcell.Style) {
		w := width(label) + gap
		if right-w <= left {
			return
		}
		right -= w
		c.put(right, y, w, label, st.Background(surface))
	}
	all := countLabel(total, "run")
	running := strconv.Itoa(a.running)
	room := right - left - len(all) - len(running) - 12
	for _, it := range items {
		if it.n > 0 {
			room -= len(it.long) + 1
		}
	}
	if room >= 34 && (c.w >= 90 || m.view != workspaces) {
		gap = 2
	}
	if limit > 0 {
		arg := strconv.Itoa(limit)
		if room >= len(arg)+13 {
			fit(":parallel "+arg, sky)
		} else {
			running += "/" + arg
			room -= len(arg) + 1
		}
	}
	if room >= 0 {
		running += " running"
	}
	fit(running, teal.Bold(true))
	for _, it := range items {
		if it.n == 0 {
			continue
		}
		text := it.long
		if room < 0 {
			text = strconv.Itoa(it.n) + it.short
		}
		fit(text, it.style)
	}
	fit(all, bright)
	if right-left >= 11 {
		right -= 10
		c.put(right, y, 8, " Shared ", sky.Bold(true).Background(selected))
		c.put(right+8, y, 1, arrow, base.Foreground(selected).Background(surface))
	}
	if m.dialog != nil || m.help {
		return
	}
	hint := ""
	switch {
	case m.scan:
		hint = "Rescanning…"
	case m.view == runs && m.cursor[runs] != "" && len(m.runRows()) > 0:
		if m.timeline && c.h >= 11 {
			hint = "Timeline · "
		}
		hint += "#" + m.cursor[runs]
	case m.view == workspaces && m.focus != explorer:
		for _, t := range m.snap.Workspaces[m.root] {
			if t.Current {
				hint = "Terraform current · " + t.Workspace
				break
			}
		}
	}
	if hint != "" && width(hint)+2 <= right-left {
		c.put(left+1, y, right-left-2, hint, sky.Background(surface))
	}
}

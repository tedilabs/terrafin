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
	var links []string
	switch {
	case m.mouse.active():
		links = []string{"Selecting", "· view paused"}
	case m.now.Before(m.mouse.sentUntil):
		links = []string{"Copy", "sent to terminal"}
	case m.dialog != nil && m.dialog.targets != nil && !m.help:
		links = []string{"Esc", m.dialog.targets.backLabel()}
	case m.dialog != nil || m.help || m.graph != nil || m.runGraph != nil || m.output != nil:
		links = []string{"Esc", "Back"}
	case m.input != nil:
		links = []string{"Esc", "Cancel"}
	case m.picker != nil:
		links = []string{"0–6", "Set"}
		if m.picker.action {
			links = []string{"1–3", "Toggle"}
		}
	}
	right := c.w + 1
	for i := 0; i < len(links); i += 2 {
		right -= width(links[i]+links[i+1]) + 3
	}
	room := right - x - 1
	c.put(x, 0, room, m.version, sky)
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
	if m.nerdFont {
		arrow = "\ue0b0"
	}
	name := " " + strings.ToUpper(m.view) + " "
	if m.graph != nil {
		name = " GRAPH "
	} else if m.dialog != nil && m.dialog.targets != nil {
		name = " TARGETS "
	}
	left := c.put(0, y, len(name), name, mode)
	left = c.put(left, y, 1, arrow, teal.Background(surface))
	scope := ""
	if m.graph != nil {
		scope = m.label(m.graph.target)
		if m.graph.target.Root == "" {
			scope = "Module calls"
		}
	} else if m.output != nil {
		scope = fmt.Sprintf("Output #%d", m.output.id)
	} else if m.runGraph != nil {
		scope = fmt.Sprintf("Graph #%d", m.runGraph.id)
	} else if m.dialog != nil && m.dialog.targets != nil {
		scope = m.label(m.dialog.targets.target)
	} else if m.view == configView {
		if c.w >= 44 {
			scope = "Runtime"
		}
	} else if m.view == runs {
		scope = "All projects"
		if c.w < 50 {
			scope = "Global"
		}
	} else if m.snap.Catalog.Root != "" {
		scope = filepath.Base(m.snap.Catalog.Root)
	}
	right := c.w
	if m.snap.Warning != "" {
		warning := " LOG ERROR "
		if c.w < 50 {
			warning = " LOG! "
		}
		right -= len(warning)
		c.put(right, y, len(warning), warning, red.Background(surface).Bold(true))
	}
	// Reserve the second segment before choosing full labels or symbols.
	budget := right - left - 1
	if scope != "" {
		budget -= min(width(scope), 12, max(3, budget-26)) + 3
	}
	right = m.counts(c, y, right, budget)
	if scope != "" {
		label := " " + tail(scope, right-left-4) + " "
		left = c.put(left, y, width(label), label, bright.Background(surface))
		left = c.put(left, y, 1, arrow, muted.Background(surface))
	}
	if m.dialog != nil || m.help || m.graph != nil || m.runGraph != nil || m.output != nil {
		return
	}
	hint := ""
	switch {
	case m.scan:
		hint = "Rescanning…"
	case m.focus == explorer:
		if r, ok := m.current(true); ok {
			hint = m.projectName(r.project.Path) + " · all workspaces"
			if r.kind == workspaces {
				hint = m.label(r.target)
			}
		}
	case m.view == runs && m.cursor[runs] != "" && len(m.runRows()) > 0:
		if m.timeline && c.h >= 11 {
			hint = "Timeline · "
		}
		hint += "#" + m.cursor[runs]
	case m.view == workspaces:
		for _, t := range m.snap.Workspaces[m.root] {
			if t.Current {
				hint = "Terraform current · " + t.Workspace
				if width(hint)+2 > right-left {
					hint = "* " + t.Workspace
				}
				break
			}
		}
	}
	if hint != "" && width(hint)+2 <= right-left {
		c.put(left+1, y, right-left-2, hint, sky.Background(surface))
	}
}

// Draw from the right so execution and recovery counts survive tight layouts.
func (m *model) counts(c canvas, y, right, budget int) int {
	a := m.activity()
	total := max(m.snap.Total, len(m.snap.Runs))
	type counter struct {
		n                   int
		label, symbol, icon string
		style               tcell.Style
	}
	items := []counter{
		{a.checks, countLabel(a.checks, "check"), "!", "\uf071", red.Bold(true)},
		{a.failed, fmt.Sprintf("%d failed", a.failed), "×", "\uf00d", red},
		{a.review, fmt.Sprintf("%d review", a.review), "○", "\uf06e", amber.Bold(true)},
		{a.queued, fmt.Sprintf("%d queued", a.queued), "…", "\uf017", amber},
		{total, countLabel(total, "run"), "Σ", "\uf03a", bright},
	}
	running := strconv.Itoa(a.running)
	limit := ""
	if m.snap.Settings.MaxParallel > 0 {
		limit = strconv.Itoa(m.snap.Settings.MaxParallel)
	}
	full := len(running+" running") + 1
	for i, item := range items {
		if item.n != 0 || i == len(items)-1 {
			full += len(item.label) + 1
		}
	}
	compact := m.nerdFont || full+len(limit)+1 > budget
	gap := 1
	if budget >= full+len(limit)+24 {
		gap = 2
	}
	fit := func(label string, st tcell.Style) {
		n := width(label) + gap
		if n <= budget {
			right -= n
			budget -= n
			c.put(right, y, n, label, st.Background(surface))
		}
	}
	if limit != "" {
		if !compact && full+len(limit)+11 <= budget {
			fit(":parallel "+limit, sky)
		} else {
			running += "/" + limit
		}
	}
	if m.nerdFont {
		running = "\uf04b " + running
	} else if compact {
		running = "●" + running
	} else {
		running += " running"
	}
	fit(running, teal.Bold(true))
	for i, item := range items {
		if item.n == 0 && i != len(items)-1 {
			continue
		}
		label := item.label
		if m.nerdFont {
			label = item.icon + " " + strconv.Itoa(item.n)
		} else if compact {
			label = item.symbol + strconv.Itoa(item.n)
		}
		fit(label, item.style)
	}
	return right
}

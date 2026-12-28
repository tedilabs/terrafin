package tui

import (
	"fmt"
	"strings"

	"github.com/tedilabs/terrafin/internal/core"
	tf "github.com/tedilabs/terrafin/internal/terraform"
)

func (c canvas) footerKeys(pairs ...string) {
	c.keys(1, c.h-1, c.w-2, pairs...)
}

func (m *model) footer(c canvas, r row, selected []row) {
	y := c.h - 1
	if m.picker != nil {
		hints := []string{"Enter", "Set", "Esc", "Back"}
		if m.picker.action {
			hints = append([]string{"Space", "Toggle"}, hints...)
		}
		hints = append(hints, "←→", "Move", "0", "Any")
		c.footerKeys(hints...)
		return
	}
	if m.input != nil {
		in := m.input
		c.fill(0, y, c.w, base.Background(surface))
		x := c.put(1, y, 1, string(in.prefix), teal.Bold(true).Background(surface))
		x = c.drawInput(in.caret, x, y, c.w-3, in.value, true)
		if len(in.marked) > 0 && !strings.EqualFold(in.previous, in.value) {
			hint := "Enter clears " + countLabel(len(in.marked), "mark") + " · Esc restores"
			c.put(x+3, y, c.w-x-4, hint, amber.Background(surface))
		} else if in.prefix == '/' && in.previous != "" {
			c.put(x+3, y, c.w-x-4, "Ctrl+U Clear · Enter Keep · Esc Cancel", muted.Background(surface))
		}
		if in.prefix == ':' {
			m.commandBar(c, x+3, y)
		}
		return
	}
	// Reserve the right edge before fitting complete shortcut pairs. A
	// long notice can use the entire row until it expires.
	banner := m.banner != "" && m.now.Before(m.until)
	const helpWidth = len("? Help")
	if !banner || width(m.banner) <= c.w-helpWidth-4 {
		c.keys(c.w-helpWidth-1, y, helpWidth, "?", "Help")
		c.w -= helpWidth + 2
	}
	if banner {
		style := teal
		if m.alert {
			style = red
		}
		c.put(1, y, c.w-2, m.banner, style)
		return
	}
	switch {
	case m.focus == explorer:
		m.explorerFooter(c)
	case m.view == configView:
		switch {
		case m.focus == preview:
			c.footerKeys("↑↓", "Scroll", "Esc", "List", "/", "Filter")
		case m.filter != "" && r.kind == "":
			c.footerKeys("Esc", "Clear filter", "/", "Edit filter")
		case m.filter != "":
			c.footerKeys("Esc", "Clear filter", "Enter", "Details", "/", "Edit", "Shift+K", "Key", "Shift+S", "Source")
		default:
			c.footerKeys("/", "Filter", "Enter", "Details", "Esc", "Back", "Shift+K", "Key", "Shift+S", "Source", ":", "Views")
		}
	case m.focus == list && m.view != runs && m.snap.Catalog.Root == "" && m.filter == "":
		if m.snap.Total > 0 {
			c.footerKeys(":runs", "Open history", "q", "Detach")
		} else {
			c.footerKeys("q", "Detach")
		}
	case isDependencyView(m.view):
		m.dependencyFooter(c, r)
	case m.focus == preview:
		m.previewFooter(c)
	case m.view == runs:
		m.runFooter(c, r)
	case r.kind == "" && m.filter != "":
		c.footerKeys("Esc", "Clear filter", "/", "Edit filter")
	case len(m.marked) != len(selected):
		c.footerKeys("Esc", "Clear changed selection", "Ctrl+A", "Select visible again")
	case m.view == stateView:
		stateFooter(c, r, selected)
	case m.view == projects || m.view == workspaces:
		m.targetFooter(c, r)
	default:
		c.footerKeys(":", "Views", "/", "Filter", "Enter", "Open", "1", "Explorer", "Tab", "Focus")
	}
}

func stateFooter(c canvas, cursor row, selected []row) {
	if cursor.kind == "" {
		c.footerKeys("Esc", "Workspaces", "s", "Reload")
		return
	}
	mark, back := "Toggle", "Clear"
	if len(selected) == 0 {
		selected = []row{cursor}
		mark, back = "Mark", "Back"
	}
	hints := []string{"Space", mark, "p", "Plan", "a", "Review", "b", "Targets"}
	if targetIssue("taint", selected) == "" {
		hints = append(hints, "t", "Taint")
	} else if targetIssue("untaint", selected) == "" {
		hints = append(hints, "u", "Untaint")
	}
	if len(selected) == 1 {
		hints = append(hints, "Enter", "Inspect")
	}
	hints = append(hints, "Esc", back, "d", "Destroy")
	if targetIssue("replace", selected) == "" {
		hints = append(hints, "e", "Replace")
	}
	if len(selected) == 1 {
		hints = append(hints, "m", "Move", ":forget", "Unbind")
	}
	c.footerKeys(append(hints, "Ctrl+G", "Graph", "s", "Reload")...)
}

func (m *model) previewFooter(c canvas) {
	switch {
	case m.view != runs:
		c.footerKeys("↑↓", "Scroll", "Esc", "List")
	case m.logFilter != "":
		c.footerKeys("Esc", "Clear filter", "/", "Edit filter", "o", "Output", "↑↓", "Scroll", "End", "Follow")
	case c.w < 49:
		c.footerKeys("2", "Runs", "o", "Output", "/", "Find", "End", "Live", "↑↓", "Scroll")
	default:
		c.footerKeys("2", "Runs & filters", "o", "Output", "/", "Find", "↑↓", "Scroll", "End", "Follow", "Esc", "List")
	}
}

func (m *model) dependencyFooter(c canvas, r row) {
	key, other := m.otherDependency()
	withGraph := func(first, label string, rest ...string) {
		pairs := []string{first, label}
		if m.view == modules {
			pairs = append(pairs, "Ctrl+G", "Graph")
		}
		c.footerKeys(append(pairs, rest...)...)
	}
	switch {
	case m.focus == preview:
		withGraph("↑↓", "Scroll", "Esc", "List", "Ctrl+L", "Reload names")
	case m.filter != "" && m.dependencies.choosing:
		c.footerKeys("Esc", "Clear filter", "Enter", "Choose scope", "/", "Edit filter")
	case m.dependencies.choosing:
		c.footerKeys("Enter", "Choose scope", "/", "Filter", "Esc", "Back")
	case m.missingDependencyScope():
		c.footerKeys("s", "Scope", "Ctrl+R", "Rescan")
	case m.dependencies.err != "" || m.dependencies.loading:
		c.footerKeys("Esc", "Back", "Ctrl+R", "Rescan")
	case m.filter != "" && r.kind != "":
		withGraph("Esc", "Clear filter", "Enter", "Consumers", "s", "Scope", "/", "Edit filter")
	case len(m.dependencies.issues) > 0 && r.kind == "":
		c.footerKeys("!", "Issues", "s", "Scope", string(key), titles[other], "Ctrl+R", "Rescan")
	case len(m.dependencies.issues) > 0:
		withGraph("!", "Issues", "Enter", "Consumers", "s", "Scope", "/", "Filter", string(key), titles[other], "Ctrl+R", "Rescan")
	case m.filter != "":
		c.footerKeys("Esc", "Clear filter", "/", "Edit filter")
	case r.kind == "":
		c.footerKeys("s", "Scope", string(key), titles[other], "Ctrl+R", "Rescan", "Esc", "Back")
	default:
		withGraph("Enter", "Consumers", "s", "Scope", "/", "Filter", string(key), titles[other], "Ctrl+R", "Rescan")
	}
}

func (m *model) explorerFooter(c canvas) {
	node, ok := m.current(true)
	if !ok && m.treeFilter != "" {
		c.footerKeys("Esc", "Clear filter", "/", "Edit filter", "2", "List")
		return
	}
	if !ok {
		c.footerKeys("↑↓", "Select target", "Esc", "List")
		return
	}
	if node.project.Problem != "" {
		c.footerKeys("Ctrl+R", "Rescan", "Esc", "List")
		return
	}
	plan, review := "Plan", "Review"
	if node.kind == projects {
		plan, review = "Plan all", "Review all"
	}
	back := "List"
	if m.treeFilter != "" {
		back = "Clear filter"
	}
	pairs := []string{"p", plan, "a", review, "Enter", "Browse", "Esc", back, "/", "Filter"}
	if node.kind == workspaces {
		pairs = append(pairs, "s", "State", "b", "Targets")
	}
	c.footerKeys(append(pairs, "Ctrl+G", "Graph", "d", "Destroy", "r", "Refresh", "m", "Modules", "o", "Providers", "←→", "Expand")...)
}

func (m *model) targetFooter(c canvas, r row) {
	if n := len(m.marked); n > 0 {
		scope := fmt.Sprint(n)
		if m.view == projects {
			scope = countLabel(n, "project")
		}
		c.footerKeys("p", "Plan "+scope, "a", fmt.Sprintf("Review %d", n), "Esc", "Clear", "Space", "Toggle", "Ctrl+A", "All visible", ":destroy-plan", "Plan only")
		return
	}
	switch {
	case m.view == projects && (r.kind == "" || r.project.Problem != ""), m.view == workspaces && m.blockedRoot():
		c.footerKeys("Ctrl+R", "Rescan", ":", "Views")
		return
	case m.view == workspaces && r.kind == "":
		c.footerKeys("Ctrl+L", "Reload", "Ctrl+R", "Rescan", ":", "Views")
		return
	}
	action, plan := "State", "Plan"
	if m.view == projects {
		plan = "Plan all"
		action = "Browse"
		if n := m.workspaceCount(r); n > 0 {
			plan += fmt.Sprintf(" %d", n)
		}
	}
	pairs := []string{"Enter", action, "Space", "Select", "p", plan, "a", "Review"}
	if m.view == workspaces {
		pairs = append(pairs, "b", "Targets")
	}
	pairs = append(pairs, "Ctrl+G", "Graph", "Ctrl+L", "Reload")
	if c.w < 110 {
		pairs = append(pairs, "1", "Explorer")
	}
	c.footerKeys(append(pairs, "m", "Modules", "o", "Providers", "Ctrl+A", "All visible", "d", "Destroy", "r", "Refresh")...)
}

func (m *model) runFooter(c canvas, r row) {
	if r.run == nil {
		mode := "Timeline"
		if m.timeline {
			mode = "Table"
		}
		_, hints := m.emptyRuns()
		c.footerKeys(append(hints, "t", mode, "w", "Time", "x", "Action", "/", "Filter", ":", "Views")...)
		return
	}
	pairs := []string{"3", "Log"}
	if r.run.Status != core.Pending || !r.run.Open() {
		if m.timeline && c.h < 8 {
			pairs = append(pairs, "t", "Exit chart")
		} else {
			pairs = append(m.runViewKeys(c.w), pairs...)
		}
	}
	if _, ok := m.nextFailure(); ok {
		pairs = append(pairs, "f", "Next failure")
	}
	var links []string
	if id := m.linkedID(r.run, '>'); id > 0 {
		label := fmt.Sprintf("#%d", id)
		if next := m.snap.Run(id); next != nil {
			label += " " + next.DisplayStatus()
		}
		links = append(links, ">", label)
	}
	if id := m.linkedID(r.run, '<'); id > 0 {
		links = append(links, "<", fmt.Sprintf("#%d", id))
	}
	pairs = append(links, pairs...)
	if r.run.Open() {
		pairs = m.openRunHints(r, c.w, pairs)
	}
	if r.run.Status == core.Failed && r.run.HasRunGraph() {
		pairs = append([]string{"o", "Diagnose"}, pairs...)
	}
	if r.run.Status != core.Pending || r.run.Job.Action.IsState() {
		pairs = append(pairs, "Ctrl+G", "Graph")
	}
	c.footerKeys(append(pairs, "/", "Filter", ":", "Views")...)
}

func (m *model) openRunHints(r row, w int, pairs []string) []string {
	reload := m.retryNeedsReload(r.run)
	switch {
	case r.run.Unresolved:
		pairs = append(pairs, "!", "Check")
	case r.run.Status == core.Pending:
		pairs = m.reviewHints(r, w, pairs)
	case r.run.Status == core.Queued || r.run.Status == core.Running:
		if w < 68 {
			pairs = append([]string{"c", "Cancel #" + r.id}, pairs...)
		} else {
			pairs = append(pairs, "c", "Cancel #"+r.id)
		}
	case r.run.Job.Action.EditsInstance() && (r.run.Status == core.Failed || r.run.Status == core.Canceled || r.run.Status == core.Interrupted):
		pairs = append([]string{"r", "Reload state"}, pairs...)
		if r.run.LockID != "" {
			pairs = append(pairs, ":unlock", "Review lock")
		}
	case r.run.LockID != "":
		pairs = append(pairs, ":unlock", "Review lock", "r", "Retry")
	case reload:
		pairs = append([]string{"Ctrl+L", "Reload inputs"}, pairs...)
	case r.run.Job.Action != tf.Unlock && (r.run.Status == core.Failed || r.run.Status == core.Canceled):
		label := "Retry"
		if r.run.Commit && r.run.Action == tf.Apply {
			label = "Replan"
		}
		if next := m.snap.Run(m.snap.Retries[r.run.ID]); next == nil || !next.NeedsAttention() {
			pairs = append([]string{"r", label}, pairs...)
		}
	}
	if !r.run.Status.Active() && r.run.Status != core.Pending && m.filter == "" && m.filters == (core.RunFilter{}) {
		n := 0
		for _, visible := range m.runRows() {
			if visible.Status == core.Pending {
				n++
			}
		}
		if n > 0 {
			pairs = append(pairs, "8", fmt.Sprintf("Reviews (%d)", n))
		}
	}
	if !reload {
		pairs = append(pairs, "Ctrl+L", "Workspaces")
	}
	return pairs
}

func (m *model) runViewKeys(w int) []string {
	if !m.timeline {
		return []string{"t", "Timeline"}
	}
	scope := "All groups"
	if m.runGroup == 0 {
		scope = "Group"
	} else if w < 88 {
		scope = "All"
	}
	return []string{"t", "Table", "[]", "Group", "*", scope}
}

func (m *model) reviewHints(r row, w int, pairs []string) []string {
	review := "Review"
	if !r.run.Job.Action.IsState() {
		pairs = append([]string{"Ctrl+G", "Graph"}, pairs...)
		if w >= 60 {
			review = fmt.Sprintf("Review G%d", r.run.Group)
		}
		if w >= 72 && (!m.timeline || w >= 88) {
			pending := 0
			for i := range m.snap.Runs {
				if run := &m.snap.Runs[i]; run.Group == r.run.Group && run.Status == core.Pending {
					pending++
				}
			}
			if pending > 1 || w >= 88 {
				review += fmt.Sprintf(" (%d pending)", pending)
			}
		}
	}
	hints := []string{"Enter", "Inspect", "a", review}
	hints = append(hints, m.runViewKeys(w)...)
	hints = append(hints, "c", "Discard #"+r.id)
	return append(hints, pairs...)
}

func (m *model) runTitleKeys(c canvas, run *core.Run, room int) {
	hint := ""
	if m.canQuickApply(run) {
		hint = fmt.Sprintf(" %s Apply #%d now ", c.bindings.Label("Ctrl+Y"), run.ID)
	}
	if canPickPlan(run) && run.Expires.After(m.now) {
		targets := " " + c.bindings.Label("b") + " Targets "
		if width(hint+targets) <= room {
			hint += targets
		}
	}
	if run.HasRunGraph() {
		graph := " " + c.bindings.Label("v") + " Run graph "
		if width(hint+graph) <= room {
			hint += graph
		}
	}
	if n := width(hint); n > 0 && n <= room {
		c.put(c.w-n-2, 1, n, hint, sky.Bold(true))
	}
}

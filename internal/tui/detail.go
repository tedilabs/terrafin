package tui

import (
	"fmt"
	"strings"

	"github.com/tedilabs/terrafin/internal/core"
	tf "github.com/tedilabs/terrafin/internal/terraform"
)

func (m *model) workspaceCount(r row) int {
	if ts, ok := m.snap.Workspaces[r.project.Path]; ok {
		return len(ts)
	}
	if r.project.Preview != nil {
		return len(r.project.Preview)
	}
	return -1
}

func (m *model) body(r row, w int, stacked bool) (string, string) {
	s := &m.snap
	field := func(label, value string) string {
		if stacked {
			return label + "\n" + value + "\n"
		}
		return fmt.Sprintf("%-13s%s", label, strings.Join(wrapText(value, w-13, true), "\n             "))
	}
	switch r.kind {
	case projects:
		p := r.project
		title := "Project  /  " + m.projectName(p.Path)
		var lines []string
		if n := m.workspaceCount(r); n >= 0 {
			label := "Workspaces"
			summary := countLabel(n, "workspace") + m.inventoryTotal(p.Path, false)
			if stacked {
				label = summary
			} else {
				title += " · " + summary
			}
			names := p.Preview
			if targets, ok := s.Workspaces[p.Path]; ok {
				names = make([]string, len(targets))
				for i, t := range targets {
					names[i] = t.Workspace
				}
			}
			lines = append(lines, field(label, strings.Join(names, ", ")))
		}
		lines = append(lines, field("Backend", p.Kind), field("Directory", p.Path))
		if p.Candidate {
			lines = append(lines, "Local root or reusable module. Confirm before running.")
		}
		if p.MissingConfig() {
			lines = append(lines, "No Terraform files here · "+scanHint)
		} else if p.Problem != "" {
			lines = append(lines, field("Blocked", p.Problem))
			lines = append(lines, "Fix the configuration, then press Ctrl+R to rescan")
		}
		if m.issues[p.Path] != "" {
			lines = append(lines, m.issues[p.Path])
		}
		if p.Problem == "" && m.issues[p.Path] == "" {
			enter := "Enter  Browse workspaces"
			if _, opened := s.Workspaces[p.Path]; !opened {
				enter = "Enter  Load workspaces and check state"
			}
			switch m.focus {
			case list:
				lines = append(lines, "", enter, "p      Check the scope and plan all workspaces")
			case explorer:
				lines = append(lines, "", enter, "p      Plan all workspaces", "a      Review plans before applying")
			case preview:
				lines = append(lines, "", "Esc    Return to the list")
			}
		}
		if s.Catalog.Warning != "" {
			lines = append(lines, s.Catalog.Warning)
		}
		return title, strings.Join(lines, "\n")
	case workspaces:
		t := r.target
		location := location(t)
		if m.focus == preview {
			location = t.Location
		}
		var lines []string
		if r.run != nil {
			result := r.run.Result
			if r.run.ReloadInputs && t.VarFile != r.run.Job.Target.VarFile {
				result = "Inputs reloaded · verify before planning"
			} else if r.run.Status == core.Pending {
				result = "Review · " + counts(r.run)
			} else if result == "" {
				result = r.status
			}
			lines = append(lines, field(fmt.Sprintf("Run #%d", r.run.ID), string(r.run.Action)+" · "+result))
			for i := len(s.Runs) - 1; i >= 0; i-- {
				older := &s.Runs[i]
				if older.ID < r.run.ID && older.Status == core.Pending && older.Job.Target.Key == t.Key {
					lines = append(lines, field("Older review", fmt.Sprintf(":runs #%d · %s", older.ID, older.Action)))
					break
				}
			}
		}
		switch {
		case t.Problem != "":
			lines = append(lines, field("Blocked", t.Problem))
		case r.inventory.Problem != "":
			lines = append(lines, field("State", r.inventory.Problem+" · Ctrl+L to retry"))
		case r.inventory.Ready:
			status := "No state yet"
			if !r.inventory.Empty {
				status = fmt.Sprintf("%d managed · serial %d", r.inventory.Managed, r.inventory.Serial)
			}
			if !r.inventory.Checked.IsZero() {
				status += " · " + inventoryLabel(r) + " " + r.inventory.Checked.Local().Format("15:04:05")
			}
			lines = append(lines, field("State", status))
		}
		if t.Current {
			lines = append(lines, field("Selection", "* Current Terraform workspace"))
		}
		if stacked {
			lines = append(lines, field("Backend · "+t.Backend, location))
		} else {
			lines = append(lines, field("Backend", t.Backend+" · "+location))
		}
		if m.focus == preview {
			lines = append(lines, field("Directory", r.project.Path))
		}
		variables := t.VarFile
		if variables == "" {
			variables = "No workspace file"
		}
		lines = append(lines, field("Variables", variables))
		if t.ServerID != "" {
			lines = append(lines, field("Server ID", t.ServerID))
		}
		return "Workspace  /  " + t.Workspace, strings.Join(lines, "\n")
	case stateView:
		workspace := tail(m.label(r.target), (w-5)/2)
		return workspace + " · " + tail(r.name, w-5-width(workspace)), r.name + "\n\n" + r.details
	}
	return "Details", m.empty()
}

func (m *model) selectionDetails(cursor row, selected []row) (string, string) {
	if len(selected) == 0 {
		return "Selection changed", "A marked target changed or disappeared. Press Esc to clear and select again."
	}
	browsing := cursor.name + " · outside selection"
	if m.marked.contains(cursor) {
		browsing = cursor.name + " · selected"
	}
	lines := []string{"Browsing     " + browsing}
	for i, r := range selected {
		label := "             "
		if i == 0 {
			label = "Targets      "
		}
		target := r.name
		if r.kind == projects {
			target += " · all workspaces"
		} else if r.kind == workspaces && r.target.VarFile != "" {
			target += " · " + r.target.VarFile
		}
		lines = append(lines, label+target)
	}
	return "Selection  /  " + countLabel(len(selected), "target"), strings.Join(lines, "\n")
}

func (m *model) details(c canvas, x, y, w, h int, r row, selected []row) {
	var title string
	var lines, info []string
	stacked := m.focus == explorer && w-6 < 55
	if r.kind == runs {
		title, lines = m.logPreview(r, w-6)
		if m.focus == preview && m.logFilter == "" && h >= 7 {
			// Keep the identity and archive time visible while following events.
			t := r.target
			status := archiveLabel(r.run)
			info = wrapText(t.Root+" · "+t.Workspace+"\n"+t.Backend+" · "+t.Location+"\n"+status, w-6, true)
			if len(info) > h-5 {
				lines = append(info, lines...)
				info = nil
			}
		}
		if next := m.nextAttempt(r.run.ID); next != "" && !strings.Contains(title, next) && len(info) < h-4 {
			info = append(info, next)
		}
	} else if isDependencyView(r.kind) {
		title, lines = m.dependencyDetails(r, w-6)
	} else {
		var content string
		if m.focus == list && len(m.marked) != 0 {
			title, content = m.selectionDetails(r, selected)
		} else {
			title, content = m.body(r, w-6, stacked)
		}
		lines = wrapText(content, w-6, r.kind == workspaces || r.kind == projects)
	}
	c.pane(x, y, w, h, "3 "+title, m.focus == preview)
	for i, line := range info {
		c.put(x+3, y+i+1, w-6, line, sky)
	}
	y += len(info)
	h -= len(info)
	if m.focus == preview {
		m.page = h - 2
	}
	m.limit = max(0, len(lines)-(h-2))
	if r.kind == runs && m.follow {
		m.scroll = m.limit
	}
	m.scroll = min(m.limit, m.scroll)
	for i, line := range lines[m.scroll:] {
		if i >= h-2 {
			break
		}
		style := base
		if isDependencyView(r.kind) && r.dependency != nil {
			switch {
			case i+m.scroll == 0:
				style = sky.Bold(true)
			case strings.HasPrefix(line, "  EXPLICIT "), strings.HasPrefix(line, "  IMPLICIT "), strings.HasPrefix(line, "  Last init "), strings.HasPrefix(line, "  Locked "):
				style = muted
			case strings.Contains(line, "Ctrl+L to retry"), strings.HasPrefix(line, "Latest unavailable"):
				style = amber
			}
		}
		if strings.HasPrefix(line, "Blocked") || strings.Contains(line, "failed") {
			style = red
		}
		py := y + i + 1
		if r.kind == runs && len(line) >= 10 && line[2] == ':' && line[5] == ':' {
			c.put(x+3, py, 8, line[:8], muted)
			c.put(x+13, py, w-16, line[10:], eventStyle(line[10:]))
		} else {
			c.put(x+3, py, w-6, line, style)
			if r.kind == projects || r.kind == workspaces {
				if stacked && (m.scroll+i == 0 || lines[m.scroll+i-1] == "") {
					c.put(x+3, py, w-6, line, sky.Bold(true))
				} else if label, _, ok := strings.Cut(line, "  "); ok && width(label) <= 12 {
					c.put(x+3, py, 12, label, muted)
				}
			}
		}
	}
	if m.limit > 0 {
		note := fmt.Sprintf(" %d / %d ", m.scroll+1, m.limit+1)
		c.put(x+w-width(note)-3, y+h-1, width(note), note, muted)
	}
}

func (m *model) footer(c canvas, r row, changed bool) {
	y := c.h - 1
	if m.picker != nil {
		hints := []string{"Enter", "Set", "Esc", "Back"}
		if m.picker.action {
			hints = append([]string{"Space", "Toggle"}, hints...)
		}
		hints = append(hints, "←→", "Move", "0", "Any")
		c.keys(1, y, c.w-2, hints...)
		return
	}
	if m.input != nil {
		in := m.input
		c.fill(0, y, c.w, base.Background(surface))
		x := c.put(1, y, 1, string(in.prefix), teal.Bold(true).Background(surface))
		x = in.caret.draw(c, x, y, c.w-3, in.value, true)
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
	if m.focus == preview && m.view == runs && m.logFilter != "" {
		c.keys(1, y, c.w-2, "Esc", "Clear filter", "/", "Edit filter", "↑↓", "Scroll", "End", "Follow")
		return
	}
	keys := func(pairs ...string) {
		c.keys(1, y, c.w-2, pairs...)
	}
	if m.focus == list && m.view != runs && m.snap.Catalog.Root == "" && m.filter == "" {
		if m.snap.Total > 0 {
			keys(":runs", "Open history", "q", "Detach")
		} else {
			keys("q", "Detach")
		}
		return
	}
	if isDependencyView(m.view) && m.focus != explorer {
		key := "o"
		if m.view == providers {
			key = "m"
		}
		withGraph := func(first, label string, rest ...string) {
			pairs := []string{first, label}
			if m.view == modules {
				pairs = append(pairs, "Ctrl+G", "Graph")
			}
			keys(append(pairs, rest...)...)
		}
		switch {
		case m.focus == preview:
			withGraph("↑↓", "Scroll", "Esc", "List", "Ctrl+L", "Reload names")
		case m.filter != "" && m.dependencies.choosing:
			keys("Esc", "Clear filter", "Enter", "Choose scope", "/", "Edit filter")
		case m.dependencies.choosing:
			keys("Enter", "Choose scope", "/", "Filter", "Esc", "Back")
		case m.missingDependencyScope():
			keys("s", "Scope", "Ctrl+R", "Rescan")
		case m.dependencies.err != "" || m.dependencies.loading:
			keys("Esc", "Back", "Ctrl+R", "Rescan")
		case m.filter != "" && r.kind != "":
			withGraph("Esc", "Clear filter", "Enter", "Consumers", "s", "Scope", "/", "Edit filter")
		case len(m.dependencies.issues) > 0 && r.kind == "":
			keys("!", "Issues", "s", "Scope", key, titles[dependencyView(key)], "Ctrl+R", "Rescan")
		case len(m.dependencies.issues) > 0:
			withGraph("!", "Issues", "Enter", "Consumers", "s", "Scope", "/", "Filter", key, titles[dependencyView(key)], "Ctrl+R", "Rescan")
		case m.filter != "" && r.kind == "":
			keys("Esc", "Clear filter", "/", "Edit filter")
		default:
			if r.kind == "" {
				keys("s", "Scope", key, titles[dependencyView(key)], "Ctrl+R", "Rescan", "Esc", "Back")
			} else {
				withGraph("Enter", "Consumers", "s", "Scope", "/", "Filter", key, titles[dependencyView(key)], "Ctrl+R", "Rescan")
			}
		}
		return
	}
	if m.focus == preview {
		if m.view == runs {
			if c.w < 49 {
				keys("2", "Runs", "/", "Find", "End", "Live", "↑↓", "Scroll")
			} else {
				keys("2", "Runs & filters", "/", "Find", "↑↓", "Scroll", "End", "Follow", "Esc", "List")
			}
		} else {
			keys("↑↓", "Scroll", "Esc", "List")
		}
		return
	}
	if m.focus == list && r.kind == "" && m.view == runs {
		mode := "Timeline"
		if m.timeline {
			mode = "Table"
		}
		_, hints := m.emptyRuns()
		keys(append(hints, "t", mode, "w", "Time", "x", "Action", "/", "Filter", ":", "Views")...)
		return
	}
	if m.focus == list && r.kind == "" && m.filter != "" {
		keys("Esc", "Clear filter", "/", "Edit filter")
		return
	}
	if m.focus == explorer {
		node, ok := m.current(true)
		if !ok {
			keys("↑↓", "Select target", "Esc", "List")
			return
		}
		if node.project.Problem != "" {
			keys("Ctrl+R", "Rescan", "Esc", "List")
			return
		}
		plan, review := "Plan", "Review"
		if node.kind == projects {
			plan, review = "Plan all", "Review all"
		}
		pairs := []string{"p", plan, "a", review, "Enter", "Browse", "Esc", "List"}
		if node.kind == workspaces {
			pairs = append(pairs, "s", "State")
		}
		keys(append(pairs, "Ctrl+G", "Graph", "d", "Destroy", "r", "Refresh", "m", "Modules", "o", "Providers", "←→", "Expand")...)
		return
	}
	if changed {
		keys("Esc", "Clear changed selection", "Ctrl+A", "Select visible again")
		return
	}
	if m.focus == list && len(m.marked) == 0 {
		switch {
		case m.view == projects && (r.kind == "" || r.project.Problem != ""), m.view == workspaces && m.blockedRoot():
			keys("Ctrl+R", "Rescan", ":", "Views")
			return
		case m.view == workspaces && r.kind == "":
			keys("Ctrl+L", "Reload", "Ctrl+R", "Rescan", ":", "Views")
			return
		}
	}
	action := "Open"
	if m.view == runs {
		pairs := []string{"t", "Timeline", "3", "Log"}
		if m.timeline {
			scope := "All groups"
			if m.runGroup == 0 {
				scope = "Group"
			}
			pairs = []string{"t", "Table", "[]", "Group", "*", scope, "3", "Log"}
			if c.h < 8 {
				pairs = []string{"3", "Log", "t", "Exit chart"}
			}
		}
		if _, ok := m.nextFailure(); ok {
			pairs = append(pairs, "f", "Next failure")
		}
		if r.run != nil {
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
		}
		if r.kind == runs && r.run.Open() {
			reload := m.retryNeedsReload(r.run)
			switch {
			case r.run.Unresolved:
				pairs = append(pairs, "!", "Check")
			case r.run.Status == core.Pending:
				review := "Review"
				if !r.run.Job.Action.IsState() {
					pairs = append([]string{"Ctrl+G", "Graph"}, pairs...)
					review = fmt.Sprintf("Review G%d", r.run.Group)
					if c.w >= 72 && (!m.timeline || c.w >= 88) {
						pending := 0
						for i := range m.snap.Runs {
							if run := &m.snap.Runs[i]; run.Group == r.run.Group && run.Status == core.Pending {
								pending++
							}
						}
						review += fmt.Sprintf(" (%d pending)", pending)
					}
				}
				if c.w < 68 {
					pairs = append([]string{"Enter", "Inspect", "c", "Discard #" + r.id}, pairs...)
				} else {
					pairs = append([]string{"Enter", "Inspect", "a", review, "c", "Discard #" + r.id}, pairs...)
				}
			case r.run.Status == core.Queued || r.run.Status == core.Running:
				if c.w < 68 {
					pairs = append([]string{"c", "Cancel #" + r.id}, pairs...)
				} else {
					pairs = append(pairs, "c", "Cancel #"+r.id)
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
					if visible.run.Status == core.Pending {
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
		}
		if r.kind == runs && (r.run.Status != core.Pending || r.run.Job.Action.IsState()) {
			pairs = append(pairs, "Ctrl+G", "Graph")
		}
		pairs = append(pairs, "/", "Filter", ":", "Views")
		keys(pairs...)
		return
	}
	if m.view == stateView {
		if r.kind == "" {
			keys("Esc", "Workspaces", "s", "Reload")
		} else {
			keys("Enter", "Inspect", "Ctrl+G", "Graph", "m", "Move", ":forget", "Unbind", "d", "Destroy", "p", "Target", "e", "Replace", "Esc", "Back", "s", "Reload")
		}
		return
	}
	if m.view == projects || m.view == workspaces {
		if n := len(m.marked); n > 0 {
			scope := fmt.Sprint(n)
			if m.view == projects {
				scope = countLabel(n, "project")
			}
			keys("p", "Plan "+scope, "a", fmt.Sprintf("Review %d", n), "Esc", "Clear", "Space", "Toggle", "Ctrl+A", "All visible", ":destroy-plan", "Plan only")
			return
		}
		action = "State"
		plan := "Plan"
		if m.view == projects {
			plan = "Plan all"
			action = "Browse"
			if n := m.workspaceCount(r); n > 0 {
				plan += fmt.Sprintf(" %d", n)
			}
		}
		pairs := []string{"Enter", action, "Space", "Select", "p", plan, "a", "Review", "Ctrl+G", "Graph", "Ctrl+L", "Reload"}
		if c.w < 110 {
			pairs = append(pairs, "1", "Explorer")
		}
		keys(append(pairs, "m", "Modules", "o", "Providers", "Ctrl+A", "All visible", "d", "Destroy", "r", "Refresh")...)
		return
	}
	keys(":", "Views", "/", "Filter", "Enter", action, "1", "Explorer", "Tab", "Focus")
}

package tui

import (
	"fmt"
	"strings"

	"github.com/tedilabs/terrafin/internal/core"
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
	case configView:
		return r.name, configDetails(r)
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
			keys := m.keybindings[projects]
			switch m.focus {
			case list:
				lines = append(lines, "", enter, fmt.Sprintf("%-6s Check the scope and plan all workspaces", keys.Label("p")))
			case explorer:
				lines = append(lines, "", enter, fmt.Sprintf("%-6s Plan all workspaces", keys.Label("p")),
					fmt.Sprintf("%-6s Review plans before applying", keys.Label("a")))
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
		if m.focus == explorer {
			lines = append(lines, field("Project", m.projectName(t.Root)))
		}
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
		return "Workspace  /  " + middle(t.Workspace, w-16), strings.Join(lines, "\n")
	case stateView:
		workspace := tail(m.label(r.target), (w-5)/2)
		return workspace + " · " + m.state.keys.label(r.name, w-5-width(workspace)), r.name + "\n\n" + r.details
	}
	if m.focus == explorer && m.treeFilter != "" {
		return "Details", "No matching target selected · Esc clears the filter"
	}
	return "Details", m.empty()
}

func (m *model) selectionDetails(cursor row, selected []row, w, end int) (string, string, int) {
	if len(selected) == 0 {
		return "Selection changed", "A marked target changed or disappeared. Press Esc to clear and select again.", 0
	}
	title := "Selection  /  " + countLabel(len(selected), "target")
	browsing := cursor.name + " · outside selection"
	if m.marked.contains(cursor) {
		browsing = cursor.name + " · selected"
	}
	// Each target takes at least one line. Count the rest for the scroll
	// indicator without wrapping thousands of addresses on every move.
	const indent = "             "
	hidden := 0
	if cursor.kind == stateView && len(selected) > end {
		s := &m.state
		if s.lineWidth != w {
			s.lineWidth = w
			s.heights = make([]int, len(s.resources))
		}
		for i := end; i < len(selected); i++ {
			r := &selected[i]
			if s.heights[r.resourceIndex] == 0 {
				s.heights[r.resourceIndex] = len(wrap(indent+r.name, w))
			}
			hidden += s.heights[r.resourceIndex]
		}
		selected = selected[:end]
	}
	lines := []string{"Browsing     " + browsing}
	for i, r := range selected {
		label := indent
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
	return title, strings.Join(lines, "\n"), hidden
}

func (m *model) details(c canvas, x, y, w, h int, r row, selected []row) {
	var title string
	var lines, info []string
	hidden := 0
	stacked := m.focus == explorer && w-6 < 55
	filter := paneFilter{room: w}
	if r.kind == runs {
		filter = filterFor(w, m.logFilter)
		title, lines = m.logPreview(r, w-6, filter.room-6)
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
			title, content, hidden = m.selectionDetails(r, selected, w-6, m.scroll+h-2)
		} else {
			title, content = m.body(r, w-6, stacked)
		}
		lines = wrapText(content, w-6, r.kind == workspaces || r.kind == projects || r.kind == configView)
	}
	c.padding = 2
	c.filteredPane(x, y, w, h, "3 "+title, m.focus == preview, filter)
	if r.kind == runs && m.focus == list && !(r.run.Status == core.Failed && r.run.HasRunGraph()) {
		hint := " " + c.bindings.Label("o") + " Output "
		if n := width(hint); width(title)+n+9 <= filter.room {
			c.put(x+filter.room-n-2, y, n, hint, sky.Bold(true))
		}
	}
	for i, line := range info {
		c.put(x+3, y+i+1, w-6, line, sky)
	}
	y += len(info)
	h -= len(info)
	if m.focus == preview {
		m.page = h - 2
	}
	m.limit = max(0, len(lines)+hidden-(h-2))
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

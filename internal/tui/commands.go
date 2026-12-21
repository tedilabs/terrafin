package tui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/gdamore/tcell/v2"
)

func (m *model) commandBar(c canvas, x, y int) {
	in := m.input
	hint := func(label string, st tcell.Style) {
		if width(label) > c.w-x-1 {
			label, _, _ = strings.Cut(label, " · ")
		}
		if width(label) > c.w-x-1 {
			c.fill(0, y-1, c.w, base.Background(surface))
			c.put(1, y-1, c.w-2, label, st.Background(surface))
			return
		}
		c.put(x, y, c.w-x-1, label, st.Background(surface))
	}
	if id, ok := runLookup(in.value); ok {
		if id > 0 {
			hint(fmt.Sprintf("Enter Open #%d", id), muted)
		} else {
			hint("Use :runs #12", amber)
		}
		return
	}
	if n, ok := parallelLimit(in.value); ok {
		current := m.snap.Settings.MaxParallel
		action := "Type a positive integer"
		short := "Enter integer ≥1"
		switch {
		case !strings.Contains(in.value, " "):
			action, short = "Enter Edit · Esc Cancel", "Enter Edit"
		case n > current:
			action, short = "Enter reviews a higher shared limit", "Enter Raise limit"
		case n > 0 && n < current:
			action, short = "Enter reviews a lower shared limit", "Enter Lower limit"
		case n == current:
			action, short = "Unchanged · Enter Close", "Enter Close"
		}
		label := fmt.Sprintf("Current %d · %s", current, action)
		if width(label) > c.w-x-1 {
			label = short
		}
		hint(label, muted)
		return
	}
	value := strings.ToLower(in.value)
	if value == "sessions" {
		hint("Enter Open shared Runs", muted)
		return
	}
	options := in.matches
	choice := -1
	if options == nil {
		options = m.matches(value)
	} else {
		choice = in.choice
	}
	if len(options) == 0 {
		for _, cmd := range m.commands() {
			if strings.HasPrefix(cmd, value) {
				hint(m.commandIssue(cmd), amber)
				return
			}
		}
		hint("Unknown command", red)
		return
	}
	exact := slices.Contains(options, value)
	switch {
	case exact && slices.Contains(m.commands(), value):
		if issue := m.commandIssue(value); issue != "" {
			hint(issue, amber)
			return
		}
		hint("Enter Review · Esc Cancel", muted)
	case exact:
		hint("Enter Open · Esc Cancel", muted)
	default:
		hint("Tab Complete · ↑↓ Cycle", muted)
	}
	height := min(len(options), c.h-4)
	start := window(max(0, choice), len(options), height)
	title := "Commands"
	if choice >= 0 {
		title += fmt.Sprintf(" · %d/%d", choice+1, len(options))
	} else if height < len(options) {
		title += fmt.Sprintf(" · %d more", len(options)-height)
	}
	c.box(0, y-height-2, c.w, height+2, title, teal)
	for i, cmd := range options[start : start+height] {
		row := y - height - 1 + i
		text, name := muted, bright
		if start+i == choice || value == cmd {
			c.fill(1, row, c.w-2, base.Background(selected))
			text, name = bright.Background(selected), teal.Background(selected)
			c.put(1, row, 1, "›", name)
		}
		c.put(3, row, 18, ":"+cmd, name)
		c.put(22, row, c.w-24, m.commandDescription(cmd), text)
	}
}

func (m *model) commandDescription(cmd string) string {
	switch cmd {
	case projects:
		return "Project roots"
	case workspaces:
		if isDependencyView(m.view) && m.focus != explorer && len(m.snap.Catalog.Projects) > 0 {
			p, ok := m.dependencyWorkspaceProject()
			if !ok {
				return "Choose project"
			}
			prefix := "Open "
			if p.project.Path == m.root {
				prefix = "Return to "
			}
			if width(prefix+p.name) > m.w-24 {
				prefix = "→ "
			}
			return prefix + tail(p.name, m.w-24-width(prefix))
		}
		return "Workspaces"
	case modules:
		return "Module usage"
	case providers:
		return "Provider usage"
	case runs:
		return "Runs or #ID"
	case "parallel":
		return fmt.Sprintf("Run limit · %d", m.snap.Settings.MaxParallel)
	case "fmt":
		return "Rewrite files"
	case "destroy-plan":
		return "Plan only"
	}
	if rows := m.selection(); len(rows) == 1 {
		return rows[0].name
	}
	return ""
}

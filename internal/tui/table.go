package tui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/tedilabs/terrafin/internal/config"
	"github.com/tedilabs/terrafin/internal/core"
	tf "github.com/tedilabs/terrafin/internal/terraform"
)

type column struct {
	title  string
	size   int
	format func(row) string
}

func (m *model) columns(w int, rows []row) []column {
	var before, after []column
	title := "PROJECT"
	short := w < 60
	status := column{"STATUS", 11, func(r row) string { return r.status }}
	switch m.view {
	case configView:
		return m.configColumns(w)
	case modules, providers:
		return m.dependencyColumns(w)
	case projects:
		if !short {
			after = append(after, column{"WORKSPACES", 11, func(r row) string {
				if n := m.workspaceCount(r); n >= 0 {
					return strconv.Itoa(n)
				}
				return "—"
			}})
		}
		if w >= 68 {
			after = append(after, column{"MANAGED", 10, func(r row) string {
				return m.inventoryTotal(r.project.Path, true)
			}})
		}
		if w >= 42 {
			after = append(after, column{"BACKEND", 10, func(r row) string { return r.project.Kind }})
		}
	case workspaces:
		return workspaceColumns(w, rows)
	case stateView:
		n := w - 4 - status.size
		return []column{{"RESOURCE ADDRESS", n, func(r row) string { return m.state.keys.label(r.name, n-1) }}, status}
	case runs:
		title = "TARGET"
		before = append(before, column{"RUN", 7, func(r row) string { return "#" + r.id }})
		if w >= 87 {
			before = append(before, column{"GROUP", 7, func(r row) string { return "G" + strconv.Itoa(r.run.Group) }})
		}
		if w >= 47 {
			after = append(after, column{"ACTION", 9, func(r row) string { return string(r.run.Action) }})
		}
		if w >= 68 {
			after = append(after, column{"CHANGES", 15, func(r row) string { return counts(r.run) }})
		}
		if w >= 82 {
			after = append(after, column{"TIME", 8, func(r row) string { return elapsed(r.run, m.now) }})
		}
	}
	after = append(after, status)
	n := w - 4
	for _, col := range before {
		n -= col.size
	}
	for _, col := range after {
		n -= col.size
	}
	cols := append(before, column{title, n, func(r row) string {
		if r.kind == runs {
			if r.run.Job.Targeted() {
				label := " · " + countLabel(len(r.run.Job.Addresses), "target")
				if n-width(label) < 12 {
					label = fmt.Sprintf(" [%d]", len(r.run.Job.Addresses))
				}
				return runTarget(r, n-1-width(label)) + label
			}
			return runTarget(r, n-1)
		}
		return middle(r.name, n-1)
	}})
	return append(cols, after...)
}

func counts(r *core.Run) string {
	if r.Status == core.Pending && !r.Job.Action.IsState() {
		return planImpact(r.Counts)
	}
	if r.Status == core.Clean {
		return "no changes"
	}
	if r.Counts == (tf.Counts{}) {
		return "—"
	}
	return r.Counts.String()
}
func elapsed(r *core.Run, now time.Time) string {
	if r.Started.IsZero() {
		return "—"
	}
	if !r.Ended.IsZero() {
		now = r.Ended
	}
	d := now.Sub(r.Started)
	if d < time.Second {
		return "<1s"
	}
	return d.Round(time.Second).String()
}

func (m *model) table(c canvas, x, y, w, h int, rows rowList) {
	if m.focus == list {
		m.page = h
	}
	markWidth := 0
	if len(m.marked) > 0 {
		markWidth = 4
	}
	cols := m.columns(w-markWidth, rows.items)
	left := x + 3 + markWidth
	pos := left
	for _, col := range cols {
		label, st := col.title, muted.Bold(true)
		if arrow := m.columnArrow(col.title); arrow != "" {
			label += arrow
			st = teal.Bold(true)
		}
		c.put(pos, y-1, col.size-1, label, st)
		pos += col.size
	}
	if rows.len() == 0 {
		m.drawEmpty(c, x, y, w, h)
		return
	}
	start := window(rows.index, rows.len(), h)
	for k := start; k < min(rows.len(), start+h); k++ {
		r := m.rowAt(rows, k)
		ty := y + k - start
		active := rows.index == k
		bg := ocean
		if active && m.focus != explorer {
			bg = c.selectedRow(x, ty, w, m.focus == list)
		}
		if r.kind == runs && m.quick == allRuns && !r.run.Open() {
			c.put(x+2, ty, 1, "A", muted.Bold(true).Background(bg))
		}
		if markWidth > 0 {
			if m.marked.contains(r) {
				c.put(x+3, ty, 3, "[x]", teal.Bold(true).Background(bg))
			} else {
				c.put(x+3, ty, 3, "[ ]", muted.Background(bg))
			}
		}
		pos = left
		for _, col := range cols {
			value := col.format(r)
			if col.title == "CHANGES" {
				c.changes(pos, ty, col.size-1, value, bg)
			} else {
				c.put(pos, ty, col.size-1, value, col.style(&r, value, active).Background(bg))
			}
			pos += col.size
		}
	}
}

func (col column) style(r *row, value string, active bool) tcell.Style {
	switch col.title {
	case "EFFECTIVE":
		if value != r.setting.Default {
			return teal.Bold(true)
		}
		return base
	case "SOURCE":
		switch config.Source(value) {
		case config.SourceDefault:
			return muted
		case config.SourceRuntime, daemonSource:
			return amber
		}
		return sky
	case "STATUS", "RESULT":
		return color(r.status)
	case "MANAGED":
		if value == "0" || value == "—" {
			return muted
		}
		return bright
	case "STATE":
		return inventoryColor(value)
	case "KEY", "PROJECT", "WORKSPACE", "ROOT", "TARGET", "MODULE", "PROVIDER", "SCOPE":
		return base.Bold(active)
	case "KIND":
		if r.project.Problem != "" {
			return amber
		}
	case "TYPE":
		if r.dependency.implicit {
			return teal
		}
	case "VERSION", "RUN":
		return sky
	case "LOCKED":
		switch value {
		case "mixed":
			return amber
		case "—":
			return muted
		}
	case "LATEST":
		switch value {
		case "—", "…":
			return muted
		case "!":
			return amber
		default:
			return teal
		}
	case "WS", "WORKSPACES":
		if isDependencyView(r.kind) {
			return teal
		}
	case "ACTION":
		if value == "destroy" {
			return red
		}
	default:
		return muted
	}
	return base
}

func (m *model) blockedRoot() bool {
	p, ok := m.snap.Project(m.root)
	return ok && p.Problem != ""
}

// A resumed client has no directory to rescan until it opens a run.
func (m *model) resumeHint() string {
	if m.snap.Total == 0 && len(m.snap.Runs) == 0 {
		return "No runs · q then terrafin -a"
	}
	return "Select a run in :runs · Ctrl+L"
}

const scanHint = "q then run terrafin -a"

func (m *model) drawEmpty(c canvas, x, y, w, h int) {
	for i, line := range wrapText(m.empty(), w-5, m.view == runs && m.timeline) {
		if i >= h {
			break
		}
		c.put(x+2, y+i, w-4, line, muted)
	}
}

func (m *model) empty() string {
	if isDependencyView(m.view) && !m.dependencies.choosing && m.missingDependencyScope() {
		return "Scope missing · " + m.keybindings[m.view].Label("s") + " Scope"
	}
	if m.view == runs {
		message, _ := m.emptyRuns()
		return message
	}
	if m.filter != "" {
		return "No matches · Esc clears the filter"
	}
	if m.snap.Catalog.Root == "" {
		return m.resumeHint()
	}
	switch m.view {
	case modules, providers:
		switch {
		case m.dependencies.loading:
			return "Reading " + dependencyName(m.view) + " declarations…"
		case m.dependencies.err != "":
			return m.dependencies.err
		case len(m.snap.Catalog.Projects) == 0:
			return "No projects · Ctrl+R to rescan"
		case len(m.dependencies.issues) > 0:
			return "Incomplete scan · " + strings.Join(m.dependencies.issues, "\n")
		}
		return "No " + dependencyName(m.view) + " declarations in this scope · " + m.keybindings[m.view].Label("s") + " Scope"
	case projects:
		return "No Terraform projects found\n" + m.snap.Catalog.Root + "\n\nCtrl+R to rescan"
	case stateView:
		if m.state.stale {
			return "State changed · " + m.keybindings[stateView].Label("s") + " to reload"
		}
		return "No resource instances · state may still contain outputs"
	case workspaces:
		if m.loading[m.root] {
			return "Loading workspaces…"
		}
		if p, ok := m.snap.Project(m.root); !ok {
			return "No project selected · :projects to browse"
		} else if p.MissingConfig() {
			return "No Terraform files here\n" + scanHint + "\n" + p.Path
		} else if p.Problem != "" {
			return "Blocked · " + p.Problem + "\n" + p.Path + "\n\nFix the configuration, then press Ctrl+R to rescan"
		}
		if issue := m.issues[m.root]; issue != "" {
			return issue + "\nCtrl+L to retry"
		}
		return "No workspaces · Ctrl+L to reload"
	}
	return ""
}

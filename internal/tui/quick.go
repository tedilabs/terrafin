package tui

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/tedilabs/terrafin/internal/core"
)

type quickFilter int

const (
	openRuns quickFilter = iota
	allRuns
	archivedRuns
	archivePage = 200
)

func (f quickFilter) includesArchive() bool { return f == allRuns || f == archivedRuns }

func (f quickFilter) matches(r *core.Run) bool {
	return f == allRuns || f == openRuns && r.Open() || f == archivedRuns && !r.Open()
}

// Explain the narrowest constraint first. Resetting the quick filters
// leaves both the text query and the selected timeline group intact.
func (m *model) emptyRuns() (string, []string) {
	keys := m.keybindings[runs]
	f := m.filters
	switch {
	case m.quick == archivedRuns && !f.Issues && (f.Active || f.Review):
		return keys.Label("5") + " OPEN · active runs & reviews", []string{"5", "Open", "4", "All", "0", "Reset filters"}
	case m.quick == openRuns && m.snap.Total > 0 && !slices.ContainsFunc(m.snap.Runs, core.Run.Open):
		return "No open runs · " + keys.Label("6") + " Archived", []string{"6", "Archived", "4", "All"}
	case m.timeline && m.runGroup != 0 && (m.quick == openRuns || m.filter == ""):
		message := "No matches in G" + strconv.Itoa(m.runGroup)
		if m.runList.otherRuns > 0 {
			message += "\n" + countLabel(m.runList.otherRuns, "run") + " in " + countLabel(m.runList.otherGroups, "other group")
			message += " · " + shortcutLabel(keys, "[]") + " Jump"
		}
		if m.filter != "" {
			return message, []string{"Esc", "Clear text", "*", "All groups", "0", "Reset"}
		}
		return message, []string{"*", "All groups", "0", "Reset filters"}
	case m.filter != "":
		if m.quick != openRuns || f != (core.RunFilter{}) {
			return "No matches · " + keys.Label("0") + " Reset filters", []string{"Esc", "Clear text", "0", "Reset"}
		}
		return "No matches · Esc clears the filter", []string{"Esc", "Clear filter"}
	case f != (core.RunFilter{}):
		message := "No matching runs"
		if m.quick == openRuns {
			switch f {
			case core.RunFilter{Review: true}:
				message = "No pending reviews"
			case core.RunFilter{Active: true}:
				message = "No active runs"
			case core.RunFilter{Issues: true}:
				message = "No open issues"
			}
		}
		return message, []string{"0", "Reset filters"}
	case m.quick == archivedRuns:
		return "No archived runs · " + keys.Label("4") + " ALL", []string{"4", "All"}
	case m.snap.Catalog.Root == "":
		return m.resumeHint(), []string{"q", "Detach"}
	case len(m.snap.Catalog.Projects) == 0:
		return "No projects · Ctrl+R to rescan", []string{"Ctrl+R", "Rescan"}
	default:
		return "No runs yet · :workspaces to choose a target, then " + m.keybindings[workspaces].Label("p") + " to plan.", nil
	}
}

func (m *model) pinnedLog() int {
	if m.output != nil {
		return m.output.id
	}
	if m.runGraph != nil {
		return m.runGraph.id
	}
	if m.view == runs && m.focus == preview {
		id, _ := strconv.Atoi(m.cursor[runs])
		return id
	}
	return 0
}

func (m *model) archiveQuery() core.ArchiveQuery {
	if m.view != runs {
		return core.ArchiveQuery{}
	}
	query := core.ArchiveQuery{Focus: m.pinnedLog()}
	if m.jumpRun > 0 {
		query.Focus = m.jumpRun
	}
	if m.quick.includesArchive() {
		query.Limit = max(archivePage, m.archiveLimit)
		query.Search, query.Filters = m.filter, m.filters
		query.Column, query.Descending = m.sortColumn, m.descending
		if m.timeline {
			query.Timeline = true
			query.Group = m.runGroup
		}
		// A retry jump or sort change can land outside the first archive page.
		if id, _ := strconv.Atoi(m.cursor[runs]); query.Focus == 0 && id > 0 && (m.snap.MoreArchives || m.snap.Revision.Archive.Focus == id) {
			if selected := m.snap.Run(id); selected != nil && !selected.Open() && selected.Matches(m.filter) && m.filters.Matches(selected, m.now) && (query.Group == 0 || query.Group == selected.Group) {
				query.Focus = id
			}
		}
	}
	return query
}

func (m *model) quickKey(ch rune) bool {
	switch ch {
	case 'v':
		m.openProgress()
		return true
	case '4':
		m.quick = allRuns
	case '5':
		m.quick = openRuns
	case '6':
		m.quick = archivedRuns
	case '7':
		m.filters.Active = !m.filters.Active
	case '8':
		m.filters.Review = !m.filters.Review
	case '9':
		m.filters.Issues = !m.filters.Issues
	case 'w':
		m.picker = &filterPicker{index: slices.Index(windows, m.filters.Window), draft: m.filters}
		return true
	case 'x':
		m.picker = &filterPicker{action: true, index: 1, draft: m.filters}
		return true
	case '0':
		m.quick, m.filters = openRuns, core.RunFilter{}
	default:
		column := sortKey(runs, ch)
		if column == 0 {
			return false
		}
		m.descending = m.sortColumn == column && !m.descending
		m.sortColumn = column
	}
	m.archiveLimit = 0
	m.refresh()
	return true
}

var windows = []time.Duration{0, 15 * time.Minute, 30 * time.Minute, time.Hour, 3 * time.Hour, 12 * time.Hour, 24 * time.Hour}
var windowNames = []string{"Any", "15m", "30m", "1h", "3h", "12h", "1d"}
var actionNames = []string{"Any", "Plan", "Apply", "Destroy"}

type filterPicker struct {
	action bool
	index  int
	draft  core.RunFilter
}

func (m *model) pickerKey(e *tcell.EventKey) {
	if e.Modifiers() != 0 {
		return
	}
	p := m.picker
	n := len(windows)
	if p.action {
		n = len(actionNames)
	}
	k, ch := e.Key(), e.Rune()
	switch {
	case k == tcell.KeyEsc || k == tcell.KeyCtrlC || k == tcell.KeyRune && ch == 'q':
		m.picker = nil
		return
	case k == tcell.KeyLeft || k == tcell.KeyUp || ch == 'h' || ch == 'k':
		p.index = (p.index + n - 1) % n
		return
	case k == tcell.KeyRight || k == tcell.KeyDown || ch == 'l' || ch == 'j':
		p.index = (p.index + 1) % n
		return
	case k == tcell.KeyRune && ch >= '0' && int(ch-'0') < n:
		p.index = int(ch - '0')
	case k != tcell.KeyEnter && ch != ' ':
		return
	}
	if !p.action {
		p.draft.Window = windows[p.index]
	} else if k != tcell.KeyEnter {
		switch p.index {
		case 0:
			p.draft.Plan, p.draft.Apply, p.draft.Destroy = false, false, false
		case 1:
			p.draft.Plan = !p.draft.Plan
		case 2:
			p.draft.Apply = !p.draft.Apply
		case 3:
			p.draft.Destroy = !p.draft.Destroy
		}
		return
	}
	m.filters, m.picker = p.draft, nil
	m.archiveLimit = 0
	m.refresh()
}

// Reserve both brackets even when unselected so shortcuts stay put.
func filterLabel(c canvas, x, y int, label string, on bool) int {
	if mapped := c.bindings.Label(label[:1]); mapped != label[:1] {
		label = mapped + label[1:]
	}
	if on {
		return c.put(x, y, len(label)+2, "["+label+"]", teal.Background(selected).Bold(true))
	}
	x = c.put(x+1, y, 1, label[:1], sky.Bold(true))
	return c.put(x, y, len(label)-1, label[1:], base) + 1
}

func (p *filterPicker) draw(c canvas) {
	title, choices := "Time", windowNames
	f := p.draft
	if p.action {
		title, choices = "Action", actionNames
	}
	x, y := c.put(1, 1, len(title), title, muted.Bold(true))+1, 1
	for i, choice := range choices {
		if c.w < 80 && (p.action && i == 2 || !p.action && i == 4) {
			x, y = len(title)+2, 2
		}
		if i == p.index {
			c.put(x, y, 1, "›", teal.Bold(true))
		}
		on := false
		if p.action {
			on = [...]bool{!f.Plan && !f.Apply && !f.Destroy, f.Plan, f.Apply, f.Destroy}[i]
		} else {
			on = f.Window == windows[i]
		}
		x = filterLabel(c, x+1, y, strconv.Itoa(i)+" "+choice, on)
		if c.w >= 80 {
			x++
		}
	}
}

func actionLabel(f core.RunFilter, room int) string {
	var names []string
	for i, on := range []bool{f.Plan, f.Apply, f.Destroy} {
		if on {
			names = append(names, actionNames[i+1])
		}
	}
	if len(names) == 0 {
		if room < 9 {
			return "x Act"
		}
		return "x Action"
	}
	if label := "x " + strings.Join(names, "+"); len(label)+2 <= room {
		return label
	}
	for i := range names {
		names[i] = names[i][:1]
	}
	if room < 9 && len(names) == 3 {
		return "x " + strings.Join(names, "")
	}
	return "x " + strings.Join(names, "+")
}

func (m *model) quickBar(c canvas) int {
	rows := 1
	if c.w < 80 {
		rows = 2
	}
	if m.picker != nil {
		m.picker.draw(c)
		return rows
	}
	x, y := 0, 1
	if c.w >= 110 {
		x = c.put(1, y, 12, "Quick Filter", muted.Bold(true)) + 1
	}
	x = filterLabel(c, x, y, "4 ALL", m.quick == allRuns)
	x = filterLabel(c, x, y, "5 OPEN", m.quick == openRuns)
	x = filterLabel(c, x, y, "6 ARCHIVED", m.quick == archivedRuns)
	divider := "│"
	if c.w >= 96 {
		divider = " │ "
	}
	timeX := x
	if rows == 1 {
		x = c.put(x, y, 3, divider, border)
	} else {
		x, y = 0, 2
	}
	f := m.filters
	x = filterLabel(c, x, y, "7 ACTIVE", f.Active)
	x = filterLabel(c, x, y, "8 REVIEW", f.Review)
	x = filterLabel(c, x, y, "9 ISSUES", f.Issues)
	if rows == 1 {
		timeX = c.put(x, y, 3, divider, border)
	}
	label := "w Time"
	if f.Window != 0 {
		label = "w " + windowNames[slices.Index(windows, f.Window)]
	}
	filterLabel(c, timeX, 1, label, f.Window != 0)
	// Keep reset at a fixed column as the action summary grows.
	reset := "Reset"
	if rows == 1 && c.w < 85 || rows == 2 && c.w < 43 {
		reset = "↺"
	}
	resetX := c.w - width(reset) - 2
	c.keys(resetX, 1, c.w-resetX, "0", reset)
	room := c.w - x
	if rows == 1 {
		x = timeX + 8
		room = resetX - x - 1
	}
	filterLabel(c, x, y, actionLabel(f, room), f.Plan || f.Apply || f.Destroy)
	return rows
}

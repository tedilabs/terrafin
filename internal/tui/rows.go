package tui

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/tedilabs/terrafin/internal/config"
	"github.com/tedilabs/terrafin/internal/core"
	"github.com/tedilabs/terrafin/internal/project"
	tf "github.com/tedilabs/terrafin/internal/terraform"
)

type row struct {
	id, kind, name, status string
	details                string
	project                project.Project
	target                 tf.Target
	run                    *core.Run
	resourceIndex          int
	dependency             *dependencyGroup
	setting                *config.Entry
	inventory              core.InventoryStatus
}

// A long workspace can occur in several projects. Keep both parts visible.
func runTarget(r row, n int) string {
	ws := r.target.Workspace
	root, ok := strings.CutSuffix(r.name, "/"+ws)
	if !ok || ws == "" || n < 10 || width(r.name) <= n {
		return tail(r.name, n)
	}
	room := max(7, n/3, n-1-width(ws))
	// A shared leaf such as blue/cache and green/cache can hide the
	// distinguishing parent when only the tail of the path fits.
	if parent, leaf := filepath.Split(root); parent != "" && width(root) > room && width(leaf)+3 > room {
		room = max(room, n*2/5)
		left := max(4, room*2/3)
		root = tail(strings.TrimSuffix(parent, "/"), left) + "/" + tail(leaf, room-left-1)
	} else {
		root = tail(root, room)
	}
	return root + "/" + middle(ws, n-width(root)-1)
}

func middle(ws string, n int) string {
	if width(ws) <= n {
		return ws
	}
	first, _ := cut(ws, n*2/5)
	return first + tail(ws, n-width(first))
}

func (m *model) targetLabel(t tf.Target, n int) string {
	return runTarget(row{name: m.label(t), target: t}, n)
}

func (m *model) projectName(root string) string {
	if m.projectNames == nil {
		m.projectNames = projectLabels(&m.snap)
	}
	if name := m.projectNames[root]; name != "" {
		return name
	}
	return filepath.Base(root)
}

func (m *model) label(t tf.Target) string {
	name := m.projectName(t.Root)
	if t.Workspace != "" {
		name += "/" + t.Workspace
	}
	return name
}

func (m *model) projectRow(p project.Project) row {
	status := "ready"
	if _, ok := m.snap.Workspaces[p.Path]; ok {
		status = "loaded"
	}
	if p.Candidate {
		status = "candidate"
	}
	if p.Problem != "" || m.issues[p.Path] != "" {
		status = "blocked"
	}
	if m.loading[p.Path] {
		status = "loading"
	}
	return row{id: p.Path, kind: projects, name: m.projectName(p.Path), status: status, project: p}
}

// Index once per snapshot for both the explorer and workspace list.
// Preserve recovery and active work. A completed state read must not
// hide a pending decision, but a later plan must show its own outcome.
func (m *model) workspaceRun(key string) *core.Run {
	if m.workspaceRuns == nil && len(m.snap.Runs) != 0 {
		m.workspaceRuns = map[string]*core.Run{}
		for i := range m.snap.Runs {
			r := &m.snap.Runs[i]
			if !r.Open() {
				continue
			}
			k := r.Job.Target.Key
			prev := m.workspaceRuns[k]
			if prev != nil && !r.Unresolved {
				if prev.Unresolved || prev.Status.Active() && !r.Status.Active() {
					continue
				}
				if prev.Status == core.Pending && r.Action == tf.State && !r.Status.Active() {
					continue
				}
			}
			m.workspaceRuns[k] = r
		}
	}
	return m.workspaceRuns[key]
}

func (m *model) workspaceRow(p project.Project, t tf.Target) row {
	status := "idle"
	last := m.workspaceRun(t.Key)
	if last != nil {
		status = string(last.Status)
		if last.Unresolved {
			status = "check"
		}
	}
	if t.Problem != "" {
		status = "blocked"
	}
	return row{id: t.Workspace, kind: workspaces, name: t.WorkspaceLabel(), status: status, project: p, target: t, run: last,
		inventory: m.snap.Inventory[t.Root][t.Workspace]}
}

// Keep projects with identical base names distinguishable across checkouts.
func projectLabels(s *core.Snapshot) map[string]string {
	labels := make(map[string]string)
	for i := range s.Runs {
		labels[s.Runs[i].Job.Target.Root] = ""
	}
	for _, p := range s.Catalog.Projects {
		labels[p.Path] = p.Name
	}
	suffixes := make(map[string]int)
	for root := range labels {
		for path := strings.TrimPrefix(root, "/"); path != ""; {
			suffixes[path]++
			_, path, _ = strings.Cut(path, "/")
		}
	}
	for root, relative := range labels {
		if relative != "" && relative != "." && suffixes[relative] <= 1 {
			continue
		}
		labels[root] = root
		for path := strings.TrimPrefix(root, "/"); suffixes[path] == 1; {
			labels[root] = path
			_, path, _ = strings.Cut(path, "/")
		}
	}
	return labels
}

// Reuse only the storage. Release snapshot references after drawing a pane.
func (m *model) releaseRows(rows []row) {
	clear(rows)
	m.rowScratch = rows[:0]
}

func (m *model) treeRows(rows []row) []row {
	s := &m.snap
	// A workspace filter stays under the original parent. Never leave
	// an actionable project row behind an empty workspace search.
	query := ""
	if m.focus == explorer {
		query = strings.ToLower(m.treeFilter)
	}
	root, _, child := strings.Cut(m.cursor["tree"], "\x00")
	rows = slices.Grow(rows, len(s.Catalog.Projects))
	for _, p := range s.Catalog.Projects {
		if query == "" || !child {
			r := m.projectRow(p)
			if query == "" || r.matches(query) {
				rows = append(rows, r)
			}
		}
		if m.expanded[p.Path] && (query == "" || child && p.Path == root) {
			for _, t := range s.Workspaces[p.Path] {
				r := m.workspaceRow(p, t)
				if query == "" || r.matches(query) {
					r.id = p.Path + "\x00" + r.id
					rows = append(rows, r)
				}
			}
		}
	}
	return rows
}

func (m *model) rows(tree bool) []row {
	if tree {
		return m.treeRows(nil)
	}
	s := &m.snap
	var rows []row
	switch m.view {
	case projects:
		for _, p := range s.Catalog.Projects {
			rows = append(rows, m.projectRow(p))
		}
	case workspaces:
		p, _ := s.Project(m.root)
		for _, t := range s.Workspaces[m.root] {
			rows = append(rows, m.workspaceRow(p, t))
		}
	case modules, providers:
		return m.dependencyRows()
	case configView:
		return m.configRows()
	}
	if m.filter != "" {
		query := strings.ToLower(m.filter)
		rows = slices.DeleteFunc(rows, func(r row) bool { return !r.matches(query) })
	}
	return rows
}

func (r row) matches(query string) bool {
	text := r.name
	switch r.kind {
	case projects:
		text += " " + r.project.Kind
	case workspaces:
		text = r.target.Workspace + " " + r.target.ServerName
	}
	return strings.Contains(strings.ToLower(text), query)
}

// Reuse a snapshot's rows until the filters change or a run ages out.
type runView struct {
	quick      quickFilter
	filters    core.RunFilter
	column     rune
	descending bool
	filter     string
	timeline   bool
	group      int
}

type runList struct {
	view                   runView
	nextChange             time.Time
	peak                   int
	rows                   []*core.Run
	summary                []*core.Run
	otherRuns, otherGroups int
}

func (m *model) runRows() []*core.Run {
	view := runView{m.quick, m.filters, m.sortColumn, m.descending, m.filter, m.timeline, m.runGroup}
	if m.runList.rows != nil && view == m.runList.view && (m.runList.nextChange.IsZero() || m.now.Before(m.runList.nextChange)) {
		return m.runList.rows
	}
	s := &m.snap
	var nextChange time.Time
	matches := core.RunMatcher(m.filter)
	rows := make([]*core.Run, 0, len(s.Runs))
	pinned := m.timeline && m.runGroup != 0
	// Only OPEN contains a complete group. Archive pages can omit peers.
	openGroup := pinned && m.quick == openRuns
	filtered := m.filter != "" || m.filters != (core.RunFilter{})
	var summary []*core.Run
	for i := len(s.Runs) - 1; i >= 0; i-- {
		r := &s.Runs[i]
		if pinned && r.Group != m.runGroup || !m.quick.matches(r) {
			continue
		}
		if openGroup && filtered {
			summary = append(summary, r)
		}
		if !m.filters.Matches(r, m.now) || !matches(r) {
			continue
		}
		nextChange = m.filters.NextChange(r, nextChange)
		rows = append(rows, r)
	}
	if m.sortColumn != 0 {
		slices.SortFunc(rows, func(a, b *core.Run) int { return core.CompareRuns(a, b, m.sortColumn, m.descending) })
	} else if m.timeline {
		slices.Reverse(rows)
	}
	m.runList = runList{view: view, rows: rows, nextChange: nextChange}
	if m.timeline {
		if summary == nil {
			summary = rows
		}
		m.runList.summary = summary
		m.runList.peak = peakRuns(summary, m.now)
	}
	if openGroup && len(rows) == 0 {
		groups := make(map[int]bool)
		for i := range s.Runs {
			r := &s.Runs[i]
			if r.Group != m.runGroup && r.Open() && m.filters.Matches(r, m.now) && matches(r) {
				groups[r.Group] = true
				m.runList.otherRuns++
				m.runList.nextChange = m.filters.NextChange(r, m.runList.nextChange)
			}
		}
		m.runList.otherGroups = len(groups)
	}
	return rows
}

func (m *model) runRow(r *core.Run) row {
	return row{id: strconv.Itoa(r.ID), kind: runs, run: r, name: m.label(r.Job.Target), target: r.Job.Target, status: r.DisplayStatus()}
}

func (m *model) runIndex(rows []*core.Run) int {
	id, _ := strconv.Atoi(m.cursor[runs])
	for i, r := range rows {
		if r.ID == id {
			return i
		}
	}
	return 0
}

func (m *model) nextFailure() (row, bool) {
	rows := m.runRows()
	if len(rows) > 1 {
		idx := m.runIndex(rows)
		for step := 1; step < len(rows); step++ {
			r := rows[(idx+step)%len(rows)]
			if r.Group == rows[idx].Group && (r.Status == core.Failed || r.Unresolved) {
				return m.runRow(r), true
			}
		}
	}
	return row{}, false
}

// Build full run and resource rows on demand.
type rowList struct {
	items     []row
	runs      []*core.Run
	resources []int
	project   project.Project
	index     int
}

func (m *model) listRows(tree bool) rowList {
	if !tree && m.view == runs {
		rows := m.runRows()
		return rowList{runs: rows, index: m.runIndex(rows)}
	}
	if !tree && m.view == stateView {
		rows := m.state.matching(m.filter)
		id := m.cursor[stateView]
		idx := slices.IndexFunc(rows, func(i int) bool { return m.state.resources[i].Address == id })
		p, _ := m.snap.Project(m.state.target.Root)
		return rowList{resources: rows, project: p, index: max(0, idx)}
	}
	rows := m.rows(tree)
	return rowList{items: rows, index: m.index(rows, tree)}
}

func (l rowList) len() int { return len(l.items) + len(l.runs) + len(l.resources) }

func (m *model) rowAt(l rowList, i int) row {
	if l.runs != nil {
		return m.runRow(l.runs[i])
	}
	if l.resources != nil {
		idx := l.resources[i]
		r := m.state.resources[idx]
		return row{id: r.Address, kind: stateView, name: r.Address, status: stateStatus(r),
			details: r.Details, resourceIndex: idx, project: l.project, target: m.state.target}
	}
	return l.items[i]
}

func (m *model) cursorKey(tree bool) string {
	if tree {
		return "tree"
	}
	return m.view
}
func (m *model) index(rows []row, tree bool) int {
	id := m.cursor[m.cursorKey(tree)]
	for i := range rows {
		r := &rows[i]
		if r.id == id || id == "" && !tree && r.kind == workspaces && r.target.Current {
			return i
		}
	}
	return 0
}
func (m *model) visibleNode(r row) (row, bool) {
	if m.focus == explorer && m.treeFilter != "" && !r.matches(strings.ToLower(m.treeFilter)) {
		return row{}, false
	}
	return r, true
}

func (m *model) current(tree bool) (row, bool) {
	// Resolve only the focused node. A workspace can disappear on reload,
	// and falling back to the first project would widen the next action.
	if id := m.cursor["tree"]; tree && id != "" {
		root, ws, child := strings.Cut(id, "\x00")
		p, ok := m.snap.Project(root)
		if ok && !child {
			return m.visibleNode(m.projectRow(p))
		}
		if ok && m.expanded[root] {
			for _, t := range m.snap.Workspaces[root] {
				if t.Workspace == ws {
					r := m.workspaceRow(p, t)
					r.id = id
					return m.visibleNode(r)
				}
			}
		}
		return row{}, false
	}
	if !tree {
		if id := m.pinnedLog(); id > 0 {
			r := m.snap.Run(id)
			if r == nil {
				return row{}, false
			}
			return m.runRow(r), true
		}
	}
	rows := m.listRows(tree)
	if rows.len() == 0 {
		return row{}, false
	}
	return m.rowAt(rows, rows.index), true
}

func (m *model) move(delta int) {
	if m.focus == preview {
		if m.follow {
			m.pausedAt = len(m.events)
		}
		m.follow = delta > 1<<20
		m.scroll = min(m.limit, max(0, m.scroll+delta))
		return
	}
	tree := m.focus == explorer
	rows := m.listRows(tree)
	if rows.len() == 0 {
		return
	}
	idx := max(0, min(rows.len()-1, rows.index+delta))
	m.cursor[m.cursorKey(tree)] = m.rowAt(rows, idx).id
	m.scroll = 0
	m.follow = true
	if !tree && m.view == runs {
		if m.snap.MoreArchives && m.quick.includesArchive() && (idx >= rows.len()-1 || m.timeline && m.sortColumn == 0 && idx == 0) {
			m.archiveLimit = max(m.archiveLimit, archivePage) + archivePage
			m.refresh()
		}
		m.readLog()
	}
}

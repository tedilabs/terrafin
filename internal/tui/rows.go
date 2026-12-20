package tui

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"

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
	summary                core.Summary
	inventory              core.InventoryStatus
	legacy                 bool
}

func shortID(s string) string { return s[:min(len(s), 8)] }

// A long workspace can occur in several projects. Keep both parts visible.
func runTarget(r row, n int) string {
	ws := r.target.Workspace
	root, ok := strings.CutSuffix(r.name, "/"+ws)
	if !ok || ws == "" || n < 10 || width(r.name) <= n {
		return tail(r.name, n)
	}
	root = tail(root, max(7, n/3, n-1-width(ws)))
	room := n - width(root) - 1
	if width(ws) > room {
		first, _ := cut(ws, room/2)
		ws = first + tail(ws, room-width(first))
	}
	return root + "/" + ws
}

func name(p project.Project) string {
	if p.Name == "." || p.Name == "" {
		return filepath.Base(p.Path)
	}
	return p.Name
}
func (m *model) label(t tf.Target) string {
	p, ok := m.snap.Session.Project(t.Root)
	if !ok {
		return t.Label()
	}
	if t.Workspace == "" {
		return name(p)
	}
	return name(p) + "/" + t.Workspace
}
func (m *model) projectRow(p project.Project) row {
	status := "ready"
	if _, ok := m.snap.Session.Workspaces[p.Path]; ok {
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
	return row{id: p.Path, kind: projects, name: name(p), status: status, project: p}
}

// Index once per snapshot for both the explorer and workspace list.
// A pending decision or active run takes priority over a later read.
func (m *model) workspaceRun(key string) *core.Run {
	if m.workspaceRuns == nil && len(m.snap.Session.Runs) != 0 {
		m.workspaceRuns = map[string]*core.Run{}
		for i := range m.snap.Session.Runs {
			r := &m.snap.Session.Runs[i]
			k := r.Job.Target.Key
			prev := m.workspaceRuns[k]
			if prev == nil || !needsAttention(prev) || needsAttention(r) {
				m.workspaceRuns[k] = r
			}
		}
	}
	return m.workspaceRuns[key]
}

func needsAttention(r *core.Run) bool {
	return r.Status.Active() || r.Status == core.Pending || r.Unresolved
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
	label := t.Workspace
	// Prefix selectors already supply the short CLI name. A fixed-name
	// remote backend needs its server name to disambiguate "default".
	if label == "default" && t.ServerName != "" && t.ServerName != label {
		label += " → " + t.ServerName
	}
	return row{id: t.Workspace, kind: workspaces, name: label, status: status, project: p, target: t, run: last,
		inventory: m.snap.Inventory[t.Root][t.Workspace], legacy: !m.snap.SupportsInventory}
}

// Use the shortest distinct suffix. Sessions opened in the same directory
// share the label and remain distinguishable by session ID.
func sessionLabels(items []core.Summary) map[string]string {
	labels := make(map[string]string)
	suffixes := make(map[string]int)
	for _, item := range items {
		if _, seen := labels[item.Root]; seen {
			continue
		}
		labels[item.Root] = item.Root
		for path := strings.TrimPrefix(item.Root, "/"); path != ""; {
			suffixes[path]++
			_, path, _ = strings.Cut(path, "/")
		}
	}
	for root := range labels {
		for path := strings.TrimPrefix(root, "/"); suffixes[path] == 1; {
			labels[root] = path
			_, path, _ = strings.Cut(path, "/")
		}
	}
	return labels
}

func (m *model) rows(tree bool) []row {
	s := &m.snap.Session
	var rows []row
	if tree {
		rows = make([]row, 0, len(s.Catalog.Projects))
		for _, p := range s.Catalog.Projects {
			rows = append(rows, m.projectRow(p))
			if m.expanded[p.Path] {
				for _, t := range s.Workspaces[p.Path] {
					r := m.workspaceRow(p, t)
					r.id = p.Path + "\x00" + r.id
					rows = append(rows, r)
				}
			}
		}
		return rows
	}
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
	case stateView:
		p, _ := s.Project(m.state.target.Root)
		for _, resource := range m.state.resources {
			rows = append(rows, row{id: resource.Address, kind: stateView, name: resource.Address, details: resource.Details, project: p, target: m.state.target})
		}
	case runs:
		return m.runRows()
	case sessions:
		labels := sessionLabels(m.recent)
		for _, item := range m.recent {
			status := "detached"
			if item.Controlled {
				status = "attached"
			}
			if item.ID == s.ID {
				status = "current"
				if m.snap.ReadOnly {
					status = "viewing"
					if m.snap.ControlAvailable {
						status = "available"
					}
				}
			}
			if item.Unresolved > 0 {
				status = "check"
			}
			rows = append(rows, row{id: item.ID, kind: sessions, name: labels[item.Root], status: status, summary: item})
		}
	}
	if m.filter != "" {
		query := strings.ToLower(m.filter)
		rows = slices.DeleteFunc(rows, func(r row) bool {
			text := r.name
			switch r.kind {
			case projects:
				text += " " + r.project.Kind
			case workspaces:
				text = r.target.Workspace + " " + r.target.ServerName
			case sessions:
				text = r.summary.Root + " " + r.id + " " + r.status
			}
			return !strings.Contains(strings.ToLower(text), query)
		})
	}
	return rows
}

// Run order and labels are fixed for the lifetime of one immutable snapshot.
// Selection, scrolling and event arrivals can all reuse this projection.
type runList struct {
	peak     int
	filter   string
	rows     []row
	timeline bool
	group    int
	retries  map[int]*core.Run
}

func (m *model) runRows() []row {
	if m.runList.rows != nil && m.runList.filter == m.filter && m.runList.timeline == m.timeline && m.runList.group == m.runGroup {
		return m.runList.rows
	}
	s := &m.snap.Session
	names := make(map[string]string, len(s.Catalog.Projects))
	for _, p := range s.Catalog.Projects {
		names[p.Path] = name(p)
	}
	query := strings.ToLower(m.filter)
	rows := make([]row, 0, len(s.Runs))
	retries := make(map[int]*core.Run)
	for i := len(s.Runs) - 1; i >= 0; i-- {
		r := &s.Runs[i]
		// Resolve chains before filtering. A write also has a parent,
		// but it consumes a review and is never a retry.
		if r.Parent > 0 && !r.Commit {
			last := r
			if retry := retries[r.ID]; retry != nil {
				last = retry
			}
			if prev := retries[r.Parent]; prev == nil || prev.ID < last.ID {
				retries[r.Parent] = last
			}
		}
		if m.timeline && m.runGroup != 0 && r.Group != m.runGroup {
			continue
		}
		t := r.Job.Target
		label, ok := names[t.Root]
		if !ok {
			label = t.Label()
		} else if t.Workspace != "" {
			label += "/" + t.Workspace
		}
		status := string(r.Status)
		if r.Unresolved {
			status = "check"
		}
		id := strconv.Itoa(r.ID)
		if query != "" {
			text := label + " " + status + " " + string(r.Action) + " #" + id + " g" + strconv.Itoa(r.Group)
			if !strings.Contains(strings.ToLower(text), query) {
				continue
			}
		}
		rows = append(rows, row{id: id, kind: runs, name: label, status: status, run: r, target: t})
	}
	if m.timeline {
		slices.Reverse(rows)
	}
	m.runList = runList{filter: m.filter, rows: rows, timeline: m.timeline, group: m.runGroup, retries: retries}
	if m.timeline {
		m.runList.peak = peakRuns(rows, m.now)
	}
	return rows
}

func (m *model) nextFailure() (row, bool) {
	rows := m.runRows()
	if len(rows) > 1 {
		idx := m.index(rows, false)
		for step := 1; step < len(rows); step++ {
			r := rows[(idx+step)%len(rows)]
			if r.run.Group == rows[idx].run.Group && (r.run.Status == core.Failed || r.run.Unresolved) {
				return r, true
			}
		}
	}
	return row{}, false
}

func (m *model) cursorKey(tree bool) string {
	if tree {
		return "tree"
	}
	return m.view
}
func (m *model) index(rows []row, tree bool) int {
	id := m.cursor[m.cursorKey(tree)]
	for i, r := range rows {
		if r.id == id || id == "" && !tree && r.kind == workspaces && r.target.Current {
			return i
		}
	}
	return 0
}
func (m *model) current(tree bool) (row, bool) {
	rows := m.rows(tree)
	if len(rows) == 0 {
		return row{}, false
	}
	return rows[m.index(rows, tree)], true
}

func (m *model) move(delta int) {
	if m.help {
		m.helpPos = min(m.helpMax, max(0, m.helpPos+delta))
		return
	}
	if m.focus == preview {
		if m.follow {
			m.pausedAt = len(m.events)
		}
		m.follow = delta > 1<<20
		m.scroll = min(m.limit, max(0, m.scroll+delta))
		return
	}
	tree := m.focus == explorer
	rows := m.rows(tree)
	if len(rows) == 0 {
		return
	}
	idx := max(0, min(len(rows)-1, m.index(rows, tree)+delta))
	m.cursor[m.cursorKey(tree)] = rows[idx].id
	m.scroll = 0
	m.follow = true
	if !tree && m.view == runs {
		m.readLog()
	}
}

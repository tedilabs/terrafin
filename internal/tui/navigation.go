package tui

import (
	"slices"

	"github.com/tedilabs/terrafin/internal/core"
	tf "github.com/tedilabs/terrafin/internal/terraform"
)

func (m *model) switchTo(view string) {
	m.switchToScope(view, dependencyScope{})
}

func (m *model) switchToScope(view string, scope dependencyScope) {
	if view == workspaces {
		if p, ok := m.current(m.focus == explorer); ok && (m.view == projects || m.view == runs || m.focus == explorer) {
			root := p.project.Path
			if p.kind == runs {
				root = p.target.Root
				if _, found := m.snap.Project(root); !found {
					m.openRecorded(p.run, func() { m.showWorkspaces(p.target) })
					return
				}
			}
			if m.root != root {
				delete(m.cursor, workspaces)
			}
			m.root = root
			m.cursor[projects] = root
			m.cursor["tree"] = root
			if p.target.Workspace != "" {
				m.cursor[workspaces] = p.target.Workspace
				m.cursor["tree"] = root + "\x00" + p.target.Workspace
			}
		}
		if m.root == "" && len(m.snap.Catalog.Projects) > 0 {
			m.root = m.snap.Catalog.Projects[0].Path
		}
	}
	m.marked = nil
	if m.view == stateView && view != stateView {
		m.state = stateTable{}
	}
	back := m.view
	if view == configView {
		if isDependencyView(back) {
			back = m.dependencies.back
		}
		if back == stateView {
			back = workspaces
		}
		if back != configView {
			m.configBack = back
		}
	}
	m.view = view
	m.filter = ""
	if isDependencyView(view) {
		if isDependencyView(back) {
			sameView := back == view
			back = m.dependencies.back
			if !sameView {
				m.closeDependencies()
			}
		}
		if back == stateView {
			back = workspaces
		}
		m.loadDependencies(scope, back)
	} else {
		m.closeDependencies()
	}
	if view != runs {
		m.jumpRun = 0
	}
	m.focus = list
	m.scroll = 0
	m.follow = true
	if view == workspaces {
		m.expanded[m.root] = true
		if _, loaded := m.snap.Workspaces[m.root]; !loaded {
			m.load(m.root)
		}
	}
	m.refresh()
}

func (m *model) showWorkspaces(t tf.Target) {
	m.root = t.Root
	m.cursor[projects] = t.Root
	m.cursor[workspaces] = t.Workspace
	m.cursor["tree"] = t.Root + "\x00" + t.Workspace
	m.view = workspaces
	m.switchTo(workspaces)
}

func (m *model) open(r row) {
	switch r.kind {
	case modules, providers:
		if m.dependencies.choosing {
			m.dependencies.scope = dependencyScope{r.status, r.details}
			m.dependencies.choosing = false
			m.filter, m.cursor[m.view] = "", ""
			m.groupDependencies()
			return
		}
		m.setFocus(preview)
	case projects:
		if m.root != r.project.Path {
			delete(m.cursor, workspaces)
		}
		m.root = r.project.Path
		m.cursor[projects] = m.root
		m.cursor["tree"] = m.root
		m.switchTo(workspaces)
	case workspaces:
		if m.focus == explorer {
			m.root = r.project.Path
			m.cursor[workspaces] = r.target.Workspace
			m.switchTo(workspaces)
		} else if len(m.marked) > 0 {
			m.stateAction("s")
		} else {
			m.startState(tf.Job{Target: r.target, Action: tf.State})
		}
	case stateView, configView:
		m.setFocus(preview)
	case runs:
		if !r.run.Open() {
			m.setFocus(preview)
			return
		}
		if r.run.Job.Action.IsState() && (r.run.Status == core.Pending || r.run.Job.Action == tf.State && r.run.Status == core.Succeeded && slices.Contains(m.snap.StateReads, r.run.ID)) {
			m.inspectState(r.run, false)
			return
		}
		if r.run.Status == "review" && !r.run.Job.Action.IsState() {
			m.runAction(r.run, "a")
			if p := m.dialog; p != nil && p.review != nil {
				m.inspectPlan(p, &p.review.items[p.review.cursor], false)
			}
		} else {
			m.setFocus(preview)
		}
	}
}

func (m *model) setFocus(next pane) {
	if next == explorer && len(m.snap.Catalog.Projects) == 0 {
		next = list
	}
	if next == explorer && next != m.focus {
		m.treeFilter = ""
		m.followTarget()
	}
	if next == preview && m.view == runs {
		if r, ok := m.current(false); ok {
			m.cursor[runs] = r.id
		}
	}
	m.focus = next
	if isDependencyView(m.view) && next == preview {
		m.dependencyWorkspaces(false)
	}
	m.scroll = 0
	m.follow = true
}

func (m *model) escape() {
	switch {
	case m.focus == explorer && m.treeFilter != "":
		m.treeFilter = ""
	case m.view == runs && m.focus == preview && m.logFilter != "":
		m.logFilter = ""
	case m.focus != list:
		m.setFocus(list)
	case len(m.marked) > 0:
		m.marked = nil
	case m.filter != "":
		m.filter = ""
	case m.view == configView:
		m.switchTo(m.configBack)
	case isDependencyView(m.view) && m.dependencies.choosing:
		m.dependencies.choosing = false
		m.cursor[m.view], m.filter = m.dependencies.savedID, m.dependencies.savedFilter
	case isDependencyView(m.view):
		m.switchTo(m.dependencies.back)
	case m.view == runs && m.timeline:
		m.timelineKey('t')
	case m.view == workspaces && m.snap.All:
		m.switchTo(projects)
	case m.view == runs && m.root == "" && len(m.snap.Catalog.Projects) == 0:
		return
	case m.view != projects && m.view != workspaces:
		if m.root != "" {
			// Esc returns to this terminal's project, even on a foreign run.
			if m.view == runs {
				m.view = workspaces
			}
			m.switchTo(workspaces)
		} else {
			m.switchTo(projects)
		}
	}
}

func (m *model) expand(open bool) {
	if m.focus != explorer {
		if open && m.focus == preview {
			return
		}
		if open {
			if r, ok := m.current(false); ok {
				m.open(r)
			}
		} else {
			m.escape()
		}
		return
	}
	r, ok := m.current(true)
	if !ok {
		return
	}
	m.treeFilter = ""
	root := r.project.Path
	if r.kind == workspaces {
		if open {
			m.open(r)
		} else {
			m.cursor["tree"] = root
		}
		return
	}
	if open && m.expanded[root] {
		if ws := m.snap.Workspaces[root]; len(ws) > 0 {
			m.cursor["tree"] = root + "\x00" + ws[0].Workspace
		}
		return
	}
	m.expanded[root] = open
	if open {
		if _, ok := m.snap.Workspaces[root]; !ok {
			m.load(root)
		}
	}
}

func (m *model) cycleFocus(back bool) {
	panes := []pane{list, preview}
	if len(m.snap.Catalog.Projects) > 0 {
		panes = append(panes, explorer)
	}
	i := slices.Index(panes, m.focus)
	if i < 0 {
		return
	}
	step := 1
	if back {
		step = -1
	}
	m.setFocus(panes[(i+step+len(panes))%len(panes)])
}

func (m *model) reload() {
	if m.focus != explorer {
		switch m.view {
		case modules, providers:
			m.dependencyWorkspaces(true)
			return
		case runs:
			m.reloadRun()
			return
		case stateView:
			m.targetAction("s")
			return
		}
	}
	if r, ok := m.current(m.focus == explorer); ok && r.project.Path != "" {
		m.load(r.project.Path)
	} else {
		m.load(m.root)
	}
}

package tui

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/tedilabs/terrafin/internal/core"
	d "github.com/tedilabs/terrafin/internal/daemon"
	tf "github.com/tedilabs/terrafin/internal/terraform"
)

// Keep the calling view, pane, marks and filters intact beneath the viewer.
// Each graph retains its own focus and navigation while the viewer is open.
type graphViewer struct {
	target        tf.Target
	call, address string
	plan          int
	revision      uint64
	kind          core.GraphKind
	pages         map[core.GraphKind]*graphPage
	picker        *graphPage
	options       []graphChoice
	loading       uint64
	observed      bool
}

type graphChoice struct {
	target tf.Target
	call   string
}

func (g *graphViewer) kinds() []core.GraphKind {
	if g.target.Workspace == "" {
		return []core.GraphKind{core.GraphModules}
	}
	kinds := []core.GraphKind{core.GraphLinks, core.GraphResources, core.GraphModules}
	if g.plan != 0 {
		kinds = append(kinds, core.GraphPlan)
	}
	return kinds
}

func (g *graphViewer) page() *graphPage {
	if g.picker != nil {
		return g.picker
	}
	return g.pages[g.kind]
}

func (m *model) openGraph() {
	r, ok := m.current(m.focus == explorer)
	if !ok {
		m.notice("Select a project, workspace, module or run")
		return
	}
	switch r.kind {
	case projects:
		m.beginGraph(&graphViewer{target: tf.Target{Root: r.project.Path}, kind: core.GraphModules})
	case workspaces:
		m.beginGraph(&graphViewer{target: r.target, kind: core.GraphLinks})
	case stateView:
		m.beginGraph(&graphViewer{target: r.target, kind: core.GraphResources, address: r.id})
	case modules:
		if r.dependency == nil || m.dependencies.choosing {
			return
		}
		var choices []graphChoice
		for _, use := range r.dependency.uses {
			for _, call := range slices.Concat(use.calls, use.nested) {
				choices = append(choices, graphChoice{tf.Target{Root: use.project.Root}, call})
			}
		}
		if len(choices) == 1 {
			m.beginGraph(&graphViewer{target: choices[0].target, kind: core.GraphModules, call: choices[0].call})
		} else if len(choices) > 1 {
			m.graph = &graphViewer{}
			m.graphChoices("Choose a module call", choices)
		}
	case runs:
		m.openRunGraph(r.run)
	default:
		m.notice("Graph is available in Projects, Workspaces, Modules, State and Runs")
	}
}

func sameWorkspace(a, b tf.Target) bool {
	return a.Key != "" && a.Key == b.Key && a.Root == b.Root && a.Workspace == b.Workspace
}

func (m *model) reviewGraphAvailable(r *core.Run) bool {
	return r != nil && r.Open() && r.Status == core.Pending && !r.Job.Action.IsState() &&
		(r.Expires.IsZero() || m.now.Before(r.Expires))
}

func (m *model) reviewGraphRun() *core.Run {
	p := m.dialog
	if p.typing() || p.waiting {
		return nil
	}
	item := p.plan
	if p.review != nil {
		item = &p.review.items[p.review.cursor]
	}
	if item == nil || !m.ready(item) {
		return nil
	}
	run := m.snap.Run(item.id)
	if !m.reviewGraphAvailable(run) {
		return nil
	}
	return run
}

func (m *model) openRunGraph(run *core.Run) {
	open := func() {
		current := m.snap.Run(run.ID)
		if current == nil || current.Revision != run.Revision {
			m.message("Run changed", "Select the run again.")
			return
		}
		if run.Job.Action.Project() {
			m.beginGraph(&graphViewer{target: tf.Target{Root: run.Job.Target.Root}, kind: core.GraphModules})
			return
		}
		for _, target := range m.snap.Workspaces[run.Job.Target.Root] {
			if sameWorkspace(target, run.Job.Target) {
				g := &graphViewer{target: target, kind: core.GraphLinks}
				if m.reviewGraphAvailable(current) {
					g.kind, g.plan, g.revision = core.GraphPlan, current.ID, current.Revision
				}
				m.beginGraph(g)
				return
			}
		}
		m.message("Workspace unavailable", "Return to Runs and press Ctrl+L to reload this project.")
	}
	if m.needsLoad(run) {
		m.openRecorded(run, open)
	} else {
		open()
	}
}

func (m *model) beginGraph(g *graphViewer) {
	m.stopGraphRead()
	g.pages = map[core.GraphKind]*graphPage{}
	m.graph = g
	m.checkGraph()
	m.showGraph(g.kind)
}

func (m *model) graphChoices(title string, options []graphChoice) {
	g := m.graph
	m.stopGraphRead()
	g.options = options
	var data tf.Graph
	for i, opt := range options {
		label := m.label(opt.target)
		if opt.call != "" {
			label += "  ·  " + opt.call
		}
		data.Nodes = append(data.Nodes, tf.GraphNode{ID: fmt.Sprint(i), Label: label, Detail: opt.target.Root})
	}
	g.picker = newGraphPage(data, "")
	g.picker.title = title
	g.picker.list = true
}

func (m *model) chooseGraphWorkspace() {
	g := m.graph
	root := g.target.Root
	pick := func() {
		var options []graphChoice
		var current string
		for i, t := range m.snap.Workspaces[root] {
			opt := graphChoice{target: t}
			if g.kind != core.GraphLinks {
				opt.call = g.call
			}
			if sameWorkspace(t, g.target) {
				current = fmt.Sprint(i)
			}
			options = append(options, opt)
		}
		m.graphChoices("Choose a workspace", options)
		if current != "" {
			g.picker.cursor = current
		}
		if len(options) == 0 {
			g.picker.problem = "No loaded workspaces"
		}
	}
	if len(m.snap.Workspaces[root]) != 0 {
		pick()
		return
	}
	// A project or module can be browsed without loading remote names.
	// Only an explicit workspace choice opts into the normal project lookup.
	m.graphChoices("Loading workspaces", nil)
	picker := g.picker
	m.send(d.Request{Op: d.Load, Root: root}, func(_ d.Response, err error) {
		if m.graph != g || g.picker != picker {
			return
		}
		if err != nil {
			picker.problem = err.Error()
			return
		}
		m.send(d.Request{Op: d.Snapshot, Archive: m.archiveQuery()}, func(out d.Response, err error) {
			if m.graph != g || g.picker != picker {
				return
			}
			if err != nil {
				picker.problem = err.Error()
				return
			}
			m.setSnapshot(out.Snapshot)
			pick()
		})
	})
}

func (m *model) stopGraphRead() {
	if g := m.graph; g != nil && g.loading != 0 {
		id := g.loading
		g.loading = 0
		delete(g.pages, g.kind)
		m.send(d.Request{Op: d.StopGraph, GraphID: id}, func(d.Response, error) {})
	}
}

func (m *model) closeGraph() {
	m.stopGraphRead()
	m.graph = nil
	m.help = false
}

func (m *model) checkGraph() {
	g := m.graph
	if g == nil || g.target.Workspace == "" {
		return
	}
	if g.plan == 0 {
		for i := range m.snap.Runs {
			r := &m.snap.Runs[i]
			if r.ID > g.plan && m.reviewGraphAvailable(r) && sameWorkspace(r.Job.Target, g.target) {
				g.plan, g.revision = r.ID, r.Revision
			}
		}
		return
	}
	r := m.snap.Run(g.plan)
	if m.reviewGraphAvailable(r) && r.Revision == g.revision && sameWorkspace(r.Job.Target, g.target) {
		return
	}
	// Another terminal may have approved or discarded the review.
	if g.kind == core.GraphPlan || g.kind == core.GraphLinks && g.observed {
		m.stopGraphRead()
	}
	delete(g.pages, core.GraphPlan)
	if g.observed {
		delete(g.pages, core.GraphLinks)
	}
	g.observed = false
	g.plan = 0
	if g.kind == core.GraphPlan || g.pages[g.kind] == nil && g.loading == 0 {
		g.kind = core.GraphLinks
		g.pages[g.kind] = &graphPage{problem: "Plan no longer available · Ctrl+L to reload links"}
	}
}

func (m *model) showGraph(kind core.GraphKind) {
	g := m.graph
	m.stopGraphRead()
	g.kind = kind
	if g.pages[kind] != nil {
		return
	}
	q := core.GraphQuery{Kind: kind, Target: g.target}
	if kind == core.GraphPlan || kind == core.GraphLinks && g.observed {
		q.Run, q.Revision = g.plan, g.revision
	}
	g.pages[kind] = &graphPage{}
	m.graphID++
	seq := m.graphID
	g.loading = seq
	m.send(d.Request{Op: d.Graph, Graph: q, GraphID: seq}, func(out d.Response, err error) {
		if m.graph != g || g.loading != seq {
			return
		}
		g.loading = 0
		if err != nil {
			msg := err.Error()
			if msg == "unknown request" {
				msg = "Restart the daemon to enable graphs"
			}
			g.pages[kind].problem = msg
			return
		}
		if kind == core.GraphPlan && !g.observed {
			g.observed = true
			delete(g.pages, core.GraphLinks)
		}
		seed := out.Graph.Focus
		switch kind {
		case core.GraphResources, core.GraphPlan:
			seed = graphResource(out.Graph, g.call, g.address)
		case core.GraphModules:
			if g.call != "" {
				seed = g.call
			}
		}
		page := newGraphPage(out.Graph, seed)
		var notice string
		switch {
		case kind == core.GraphResources && seed == "" && g.address != "":
			notice = "Selection absent from configuration · showing other resources"
		case kind == core.GraphResources && seed == "" && g.call != "":
			notice = "No resource blocks under " + g.call + " · showing project"
		case kind == core.GraphPlan && seed == "" && (g.call != "" || g.address != ""):
			notice = "Selection has no changes · showing other changes"
		case kind == core.GraphModules && g.call != "" && page.center != g.call:
			notice = "Selected call unavailable · showing other calls"
		}
		if notice != "" {
			page.fallback = page.center
			if page.notice != "" {
				notice += " · " + page.notice
			}
			page.notice = notice
		}
		g.pages[kind] = page
	})
}

var instanceKey = regexp.MustCompile(`\[(?:"(?:\\.|[^"\\])*"|[0-9]+)\]`)

func graphResource(graph tf.Graph, call, address string) string {
	block := instanceKey.ReplaceAllString(address, "")
	candidate := ""
	for _, n := range graph.Nodes {
		if n.ID == address {
			return address
		}
		if candidate == "" {
			id := instanceKey.ReplaceAllString(n.ID, "")
			if id == block || block == "" && call != "" && strings.HasPrefix(id, call+".") {
				candidate = n.ID
			}
		}
	}
	return candidate
}

var modulePrefix = regexp.MustCompile(`^module\.([^.\[]+(?:\[(?:"(?:\\.|[^"\\])*"|[0-9]+)\])?)\.`)

func resourceCall(address string) string {
	name := instanceKey.ReplaceAllString(address, "")
	rest := name
	for strings.HasPrefix(rest, "module.") {
		_, remaining, ok := strings.Cut(rest[len("module."):], ".")
		if !ok {
			break
		}
		rest = remaining
	}
	return strings.TrimSuffix(strings.TrimSuffix(name, rest), ".")
}

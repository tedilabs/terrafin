package tui

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/tedilabs/terrafin/internal/core"
	d "github.com/tedilabs/terrafin/internal/daemon"
	tf "github.com/tedilabs/terrafin/internal/terraform"
)

const (
	blockID    = "module.vpc.terraform_data.worker"
	instanceID = `module.vpc["a.b"].terraform_data.worker["east.az1"]`
)

func graphFixture(m *model) *[]core.GraphQuery {
	base := m.send
	var reads []core.GraphQuery
	m.send = func(req d.Request, reply func(d.Response, error)) {
		if req.Op != d.Graph {
			base(req, reply)
			return
		}
		q := req.Graph
		reads = append(reads, q)
		g := tf.Graph{}
		node := func(id, kind string) {
			g.Nodes = append(g.Nodes, tf.GraphNode{ID: id, Label: id, Kind: kind})
		}
		connect := func(from, to, via string) {
			g.Edges = append(g.Edges, tf.GraphEdge{From: from, To: to, Detail: via})
		}
		switch q.Kind {
		case core.GraphLinks:
			g.Focus = "network/" + q.Target.Workspace
			node("shared/default", "local")
			node(g.Focus, "s3")
			node("api/dev", "remote")
			connect("shared/default", g.Focus, "Declared · data.terraform_remote_state.shared")
			if q.Run != 0 {
				connect("shared/default", g.Focus, "Observed · data.terraform_remote_state.shared")
			}
			connect(g.Focus, "api/dev", "Declared · data.tfe_outputs.network")
		case core.GraphResources:
			node("terraform_data.untouched", "")
			node(blockID, "")
			node("terraform_data.root", "")
			node("terraform_data.next", "")
			connect("terraform_data.root", blockID, "")
			connect("terraform_data.next", "terraform_data.root", "")
		case core.GraphPlan:
			node(instanceID, "create")
			node("terraform_data.root", "update")
			connect("terraform_data.root", instanceID, "")
		case core.GraphModules:
			g.Focus = "root"
			node("root", "Root")
			node("module.vpc", "EXPLICIT")
			node("module.mirror", "EXPLICIT")
			node("module.vpc.module.private", "IMPLICIT")
			connect("root", "module.vpc", "")
			connect("root", "module.mirror", "")
			connect("module.vpc", "module.vpc.module.private", "")
		}
		reply(d.Response{Graph: g}, nil)
	}
	return &reads
}

func TestGraphShortcutKeepsWorkspaceAndCallingSelection(t *testing.T) {
	m := sample()
	reads := graphFixture(m)
	if len(m.matches("graph")) != 0 {
		t.Fatal("graph must not be a command")
	}
	typeText(m, "/dev")
	press(m, tcell.KeyEnter)
	typeText(m, " ")
	m.paste = true
	press(m, tcell.KeyCtrlG)
	m.paste = false
	if m.graph != nil || len(*reads) != 0 {
		t.Fatal("paste opened a graph")
	}
	press(m, tcell.KeyCtrlG)
	if m.graph == nil || m.graph.kind != core.GraphLinks || m.graph.page().center != "network/dev" {
		t.Fatal(render(t, m, 80, 24))
	}
	page := m.graph.page()
	typeText(m, ":padc ")
	if m.input != nil || m.dialog != nil || m.graph.page() != page {
		t.Fatal("command or action leaked through viewer")
	}
	typeText(m, "jl")
	if page.center != "api/dev" {
		t.Fatal("could not follow consumer")
	}
	typeText(m, "h")
	if page.center != "network/dev" || page.cursor != "api/dev" {
		t.Fatal("history lost the selected consumer")
	}
	press(m, tcell.KeyTab)
	if m.graph.kind != core.GraphResources || m.graph.page().center != "terraform_data.root" {
		t.Fatal("missing resources or no default focus on connected blocks")
	}
	typeText(m, "/UNTOUCHED")
	press(m, tcell.KeyEnter)
	if p := m.graph.page(); !p.list || p.cursor != "terraform_data.untouched" {
		t.Fatal("search must include disconnected blocks")
	}
	press(m, tcell.KeyEnter)
	if v := render(t, m, 80, 24); !strings.Contains(v, "Independent node") {
		t.Fatal(v)
	}
	press(m, tcell.KeyEsc)
	press(m, tcell.KeyEsc)
	typeText(m, "v]")
	if m.graph.kind != core.GraphModules || len(m.graph.kinds()) != 3 {
		t.Fatal("a workspace without a saved plan should have three graphs")
	}
	typeText(m, "]")
	if m.graph.page() != page || page.cursor != "api/dev" || len(*reads) != 3 {
		t.Fatal("cycled graph lost position or repeated a read")
	}
	for _, q := range *reads {
		if q.Target != m.snap.Workspaces[m.root][1] || q.Run != 0 {
			t.Fatalf("changed target: %+v", q)
		}
	}
	typeText(m, "?")
	if v := render(t, m, 100, 24); !strings.Contains(v, "Next graph") {
		t.Fatal(v)
	}
	press(m, tcell.KeyCtrlG)
	if m.help || m.graph != nil || m.quit || m.view != workspaces || m.filter != "dev" || len(m.marked) != 1 {
		t.Fatal("viewer changed the calling view")
	}
}

func TestGraphOverlaysConsumeKeysBeforeTheViewer(t *testing.T) {
	for _, view := range []string{"dependencies", "progress"} {
		t.Run(view, func(t *testing.T) {
			m := parallelSample()
			if view == "dependencies" {
				graphFixture(m)
				press(m, tcell.KeyCtrlG)
			} else {
				m.cursor[runs] = "1"
				m.send = func(req d.Request, reply func(d.Response, error)) {
					switch req.Op {
					case d.RunGraph:
						reply(d.Response{RunGraph: tf.RunGraph{Changes: []tf.ResourceChange{{Address: "test.db", Action: "create"}}}}, nil)
					case d.Events:
						reply(d.Response{}, nil)
					default:
						t.Fatal(req.Op)
					}
				}
				typeText(m, "v")
			}
			before := render(t, m, 80, 24)
			typeText(m, "/")
			m.paste = true
			typeText(m, "?qv")
			press(m, tcell.KeyEnter)
			press(m, tcell.KeyEsc)
			m.paste = false
			if v := render(t, m, 80, 24); !strings.Contains(v, "/?qv") {
				t.Fatal("paste escaped the graph filter", v)
			}
			press(m, tcell.KeyCtrlC)
			if v := render(t, m, 80, 24); v != before {
				t.Fatal("canceling search changed the graph selection", v)
			}
			typeText(m, "i?q")
			if v := render(t, m, 80, 24); !strings.Contains(v, "↑↓ Scroll  Esc Back") {
				t.Fatal("closing help also closed details", v)
			}
			typeText(m, "q")
			if v := render(t, m, 80, 24); v != before || m.quit {
				t.Fatal("closing details also closed the graph", v)
			}
		})
	}
}

func TestGraphFromExplorerStateAndCallSite(t *testing.T) {
	m := sample()
	graphFixture(m)
	m.focus = explorer
	m.cursor["tree"] = m.root + "\x00prod"
	press(m, tcell.KeyCtrlG)
	if m.graph.target.Workspace != "prod" {
		t.Fatal("Explorer selection lost")
	}
	typeText(m, "q")
	m.cursor["tree"] = m.root
	press(m, tcell.KeyCtrlG)
	if m.graph.kind != core.GraphModules || len(m.graph.kinds()) != 1 {
		t.Fatal("project should start on module calls")
	}
	typeText(m, "jw")
	if m.graph.picker == nil || len(m.graph.options) != 4 {
		t.Fatal("no workspace choice")
	}
	typeText(m, "j")
	press(m, tcell.KeyEnter)
	if m.graph.kind != core.GraphResources || m.graph.target.Workspace != "dev" || m.graph.page().center != blockID {
		t.Fatal("wrong block for chosen workspace and module", render(t, m, 110, 26))
	}
	typeText(m, "q")
	m.view, m.focus = stateView, list
	m.state = stateTable{target: m.snap.Workspaces[m.root][1], resources: []tf.Resource{{Address: instanceID}}}
	press(m, tcell.KeyCtrlG)
	if m.graph.kind != core.GraphResources || m.graph.page().center != blockID {
		t.Fatal("indexed state instance did not map to its resource block")
	}
	press(m, tcell.KeyTab)
	if m.graph.page().center != "module.vpc" {
		t.Fatal("module focus lost")
	}

	m, _ = moduleFixture(t)
	reads := graphFixture(m)
	if v := render(t, m, 80, 24); !strings.Contains(v, "Ctrl+G Graph") || !strings.Contains(v, "Enter Consumers") {
		t.Fatal(v)
	}
	press(m, tcell.KeyCtrlG)
	if len(*reads) != 0 || m.graph.picker == nil {
		t.Fatal("silently selected an ambiguous module")
	}
	typeText(m, "/mirror")
	press(m, tcell.KeyEnter)
	typeText(m, "i")
	if v := render(t, m, 80, 24); !strings.Contains(v, "/infra/apps/api") || !strings.Contains(v, "module.mirror") {
		t.Fatal(v)
	}
	press(m, tcell.KeyEsc)
	press(m, tcell.KeyEnter)
	if m.graph.page().center != "module.mirror" || m.graph.target.Root != "/infra/apps/api" || len(*reads) != 1 {
		t.Fatal("wrong module call", render(t, m, 100, 24))
	}
}

func TestGraphPlanAndEvidenceStayReadOnly(t *testing.T) {
	m := parallelSample()
	m.cursor[runs] = "1"
	run := m.snap.Run(1)
	run.Revision = 17
	run.Expires = m.now.Add(time.Hour)
	reads := graphFixture(m)
	if v := render(t, m, 80, 24); !strings.Contains(v, "Ctrl+G Graph") || !strings.Contains(v, "c Discard #1") {
		t.Fatal(v)
	}
	press(m, tcell.KeyCtrlG)
	if len(*reads) != 1 || (*reads)[0].Kind != core.GraphPlan || (*reads)[0].Run != 1 || (*reads)[0].Revision != 17 {
		t.Fatal("wrong saved plan", *reads)
	}
	if v := render(t, m, 124, 32); !strings.Contains(v, "[Plan #1]") || !strings.Contains(v, instanceID) {
		t.Fatal(v)
	}
	if v := render(t, m, 38, 9); !strings.Contains(v, "[Plan #1]") || !strings.Contains(v, "east.az1") {
		t.Fatal(v)
	}
	press(m, tcell.KeyTab)
	if q := (*reads)[1]; q.Kind != core.GraphLinks || q.Run != 1 || q.Revision != 17 {
		t.Fatal("missing observed evidence")
	}
	if v := render(t, m, 80, 24); !strings.Contains(v, "Observed") || !strings.Contains(v, "Declared") || !strings.Contains(v, "Inputs · 1") {
		t.Fatal(v)
	}
	typeText(m, "ki")
	if v := render(t, m, 84, 24); !strings.Contains(v, "Observed · data.") || !strings.Contains(v, "Declared · data.") {
		t.Fatal(v)
	}
	press(m, tcell.KeyCtrlG)
	m.compare([]reviewItem{{id: 1, job: run.Job}})
	parent := m.dialog
	press(m, tcell.KeyCtrlG)
	if m.graph == nil || m.graph.kind != core.GraphPlan {
		t.Fatal("could not open from comparison")
	}
	typeText(m, " apd:")
	press(m, tcell.KeyBacktab)
	if m.graph.kind != core.GraphModules {
		t.Fatal("Backtab should go to Modules")
	}
	typeText(m, "]q")
	if m.dialog != parent || parent.review.items[0].seen || parent.review.items[0].included || m.input != nil {
		t.Fatal("inspection/approval leaked from graph")
	}
	press(m, tcell.KeyCtrlG)
	next := m.snap
	next.Runs = slices.Clone(m.snap.Runs)
	next.Run(1).Status = core.Canceled
	m.setSnapshot(next)
	if m.graph.plan != 0 || m.graph.pages[core.GraphPlan] != nil || m.graph.page().problem == "" || m.graph.observed {
		t.Fatal("stale review graph after external discard")
	}
	press(m, tcell.KeyCtrlL)
	if q := (*reads)[len(*reads)-1]; q.Run != 0 || q.Kind != core.GraphLinks {
		t.Fatal("read discarded evidence")
	}
}

func TestGraphRejectsLateReplies(t *testing.T) {
	m := sample()
	var ids, stops []uint64
	var replies []func(d.Response, error)
	m.send = func(req d.Request, reply func(d.Response, error)) {
		switch req.Op {
		case d.Graph:
			ids = append(ids, req.GraphID)
			replies = append(replies, reply)
		case d.StopGraph:
			stops = append(stops, req.GraphID)
		default:
			t.Fatal(req.Op)
		}
	}
	press(m, tcell.KeyCtrlG)
	press(m, tcell.KeyTab)
	press(m, tcell.KeyCtrlL)
	replies[1](d.Response{}, errors.New("old error"))
	if m.graph.loading != ids[2] || m.graph.page().problem != "" || !slices.Equal(stops, ids[:2]) {
		t.Fatal(ids, stops)
	}
	replies[2](d.Response{}, errors.New("unknown request"))
	if v := render(t, m, 80, 24); !strings.Contains(v, "Restart the daemon") {
		t.Fatal(v)
	}
	press(m, tcell.KeyCtrlL)
	typeText(m, "q")
	replies[0](d.Response{}, nil)
	replies[3](d.Response{}, nil)
	if m.graph != nil || !slices.Equal(stops, []uint64{ids[0], ids[1], ids[3]}) {
		t.Fatal("closed viewer accepted a stale reply")
	}
}

func TestGraphCompactAndPagedNeighbors(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	m := sample()
	g := tf.Graph{Nodes: []tf.GraphNode{{ID: "root", Label: "network/dev", Kind: "local"}}, Focus: "root", Notice: "Partial scope"}
	for i := range 40 {
		id := fmt.Sprintf("child-%02d", i)
		g.Nodes = append(g.Nodes, tf.GraphNode{ID: id, Label: "서울/" + id, Kind: "s3"})
		g.Edges = append(g.Edges, tf.GraphEdge{From: "root", To: id})
	}
	m.send = func(req d.Request, reply func(d.Response, error)) {
		reply(d.Response{Graph: g}, nil)
	}
	press(m, tcell.KeyCtrlG)
	press(m, tcell.KeyEnd)
	for _, size := range [][2]int{{38, 9}, {60, 14}, {70, 16}, {80, 24}, {118, 30}, {180, 56}} {
		v := render(t, m, size[0], size[1])
		if !strings.Contains(v, "child-39") || !strings.Contains(v, "? Help") {
			t.Fatal(v)
		}
		for _, line := range strings.Split(v, "\n") {
			if width(line) > size[0] {
				t.Fatal("overflow", line)
			}
		}
	}
	typeText(m, "gi")
	render(t, m, 80, 24)
	press(m, tcell.KeyEnd)
	if v := render(t, m, 80, 24); !strings.Contains(v, "child-39") {
		t.Fatal(v)
	}
	typeText(m, "i/서울")
	press(m, tcell.KeyEnter)
	if v := render(t, m, 80, 24); !strings.Contains(v, "─ /서울 ─╮") {
		t.Fatal(v)
	}
	if v := render(t, m, 38, 9); !strings.Contains(v, "/서울") {
		t.Fatal(v)
	}
	kind, name := graphLabel(tf.GraphNode{ID: instanceID, Label: instanceID})
	if kind != "terraform_data" || name != `vpc["a.b"].worker["east.az1"]` {
		t.Fatal(kind, name)
	}
}

func TestGraphMissingSelectionAndWorkspaceLookup(t *testing.T) {
	m := sample()
	m.view = stateView
	m.state = stateTable{target: m.snap.Workspaces[m.root][2], resources: []tf.Resource{{Address: "terraform_data.removed"}}}
	reads := graphFixture(m)
	press(m, tcell.KeyCtrlG)
	if v := render(t, m, 92, 25); !strings.Contains(v, "Selection absent") {
		t.Fatal(v)
	}
	typeText(m, "w")
	if p := m.graph.picker; p == nil || m.graph.options[2].target.Workspace != "prod" || p.cursor != "2" {
		t.Fatal("workspace chooser lost current target")
	}
	press(m, tcell.KeyEsc)
	typeText(m, "q")
	m.view = projects
	targets := m.snap.Workspaces[m.root]
	delete(m.snap.Workspaces, m.root)
	var pending func(d.Response, error)
	orig := m.send
	m.send = func(req d.Request, reply func(d.Response, error)) {
		if req.Op == d.Load {
			if req.Root != m.root {
				t.Fatalf("unexpected root %q", req.Root)
			}
			pending = reply
			return
		}
		orig(req, reply)
	}
	press(m, tcell.KeyCtrlG)
	if pending != nil || len(*reads) != 2 {
		t.Fatal("opening a project eagerly loaded workspaces")
	}
	typeText(m, "w")
	if pending == nil {
		t.Fatal("no requested workspace load")
	}
	press(m, tcell.KeyEsc)
	pending(d.Response{}, nil)
	if m.graph.picker != nil || m.graph.kind != core.GraphModules {
		t.Fatal("stale lookup replaced module view")
	}
	typeText(m, "w")
	m.snap.Workspaces[m.root] = targets
	pending(d.Response{}, nil)
	if len(m.graph.options) != len(targets) {
		t.Fatal(m.graph.options)
	}
}

func TestGraphCallWithoutResourcesKeepsItsPlace(t *testing.T) {
	m := sample()
	m.view = projects
	graphFixture(m)
	press(m, tcell.KeyCtrlG)
	typeText(m, "jjw")
	press(m, tcell.KeyEnter)
	if v := render(t, m, 80, 24); !strings.Contains(v, "No resource blocks under module.mirror") {
		t.Fatal(v)
	}
	press(m, tcell.KeyTab)
	if m.graph.page().center != "module.mirror" {
		t.Fatal("automatic fallback replaced the chosen call")
	}
}

func TestGraphDoesNotReuseExpiredOrUnrelatedPlan(t *testing.T) {
	m := parallelSample()
	m.view = workspaces
	r := m.snap.Run(1)
	r.Expires = m.now.Add(-time.Second)
	reads := graphFixture(m)
	press(m, tcell.KeyCtrlG)
	if len(m.graph.kinds()) != 3 || m.graph.plan != 0 {
		t.Fatal("expired plan tab")
	}
	next := m.snap
	next.Runs = slices.Clone(m.snap.Runs)
	fresh := next.Run(1)
	fresh.Expires = m.now.Add(time.Hour)
	fresh.Job.Target.Key = "different-state"
	m.setSnapshot(next)
	if m.graph.plan != 0 {
		t.Fatal("plan matched by workspace name alone")
	}
	fresh.Job.Target = m.snap.Workspaces[m.root][0]
	m.setSnapshot(next)
	if len(m.graph.kinds()) != 4 || m.graph.plan != 1 {
		t.Fatal("missing pending plan")
	}
	typeText(m, "[")
	if len(*reads) != 2 || (*reads)[1].Run != 1 {
		t.Fatal("missing saved plan read")
	}
}

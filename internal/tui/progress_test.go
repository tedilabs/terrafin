package tui

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/tedilabs/terrafin/internal/core"
	d "github.com/tedilabs/terrafin/internal/daemon"
	tf "github.com/tedilabs/terrafin/internal/terraform"
)

func TestProgressReplacementRequiresBothPhases(t *testing.T) {
	for _, phases := range []string{"create/delete", "delete/create"} {
		r := &core.Run{Action: tf.Apply, Status: core.Running}
		s := resourceStep{action: phases}
		for i, action := range strings.Split(phases, "/") {
			if s.state(r) != "waiting" {
				t.Fatal("premature completion", s)
			}
			for _, kind := range []string{"apply_start", "apply_progress", "apply_complete"} {
				s.observe(tf.ResourceEvent{Kind: kind, Action: action}, time.Now())
				if kind != "apply_complete" && s.state(r) != "running" {
					t.Fatal(s)
				}
			}
			if i == 0 {
				r.Status = core.Interrupted
				if s.state(r) != "partial" {
					t.Fatal(s)
				}
				r.Status = core.Running
			}
		}
		if s.state(r) != "done" {
			t.Fatal(s)
		}
	}
}

func TestProgressRunsArePinnedAndReadOnly(t *testing.T) {
	m := parallelSample()
	r := m.snap.Run(2)
	r.Action, r.Commit = tf.Apply, true
	m.filters.Active = true
	worker := `test.worker["서울.a"]`
	g := tf.RunGraph{
		Changes: []tf.ResourceChange{
			{Address: "test.root", Action: "create"}, {Address: worker, Action: "update", Fields: []string{"tags"}},
			{Address: "test.db", Action: "delete/create"}, {Address: "test.gateway", Action: "delete"},
		},
		Edges: []tf.GraphEdge{{From: "test.root", To: "test.worker"}, {From: "test.root", To: "test.db"}, {From: "test.db", To: "test.gateway"}, {From: "test.worker", To: "test.gateway"}},
	}
	var events []core.Event
	record := func(kind, address, action string) {
		events = append(events, core.Event{Run: 2, Sequence: int64(len(events) + 1), Time: m.now, Resource: &tf.ResourceEvent{Kind: kind, Address: address, Action: action}})
	}
	record("apply_complete", "test.root", "create")
	record("apply_start", "test.db", "delete")
	record("apply_start", worker, "update")
	sends := 0
	m.send = func(q d.Request, reply func(d.Response, error)) {
		switch q.Op {
		case d.RunGraph:
			if q.Run != 2 {
				t.Fatal("lost selection", q.Run)
			}
			sends++
			reply(d.Response{RunGraph: g}, nil)
		case d.Events:
			if q.Run == 2 {
				reply(d.Response{Events: events[q.After:]}, nil)
			} else {
				reply(d.Response{}, nil)
			}
		case d.Snapshot:
			reply(d.Response{Snapshot: m.snap}, nil)
		default:
			t.Fatal("unexpected write or checkout request", q.Op)
		}
	}
	if v := render(t, m, 80, 24); !strings.Contains(v, "v Run graph") {
		t.Fatal(v)
	}
	typeText(m, "tv")
	p := m.runGraph
	for _, size := range [][2]int{{80, 24}, {148, 36}, {38, 9}, {52, 15}, {64, 17}} {
		v := render(t, m, size[0], size[1])
		if !strings.Contains(v, "Run graph") || !strings.Contains(v, "#2") {
			t.Fatal(v)
		}
		if size[0] >= 80 {
			for _, want := range []string{"2 running", "1 done", "1 waiting", "± replace", "~ update", "running 1/2", "test.gateway", "┴", "test.root"} {
				if !strings.Contains(v, want) {
					t.Fatalf("missing %q\n%s", want, v)
				}
			}
		}
	}
	if len(p.rows) != 4 || p.cursor != "test.db" || p.rows[0].step.address != "test.root" {
		t.Fatal(p.rows)
	}
	typeText(m, "/서울.")
	press(m, tcell.KeyEnter)
	if v := render(t, m, 80, 24); !strings.Contains(v, "1/1") || !strings.Contains(v, "Fields   tags") ||
		!strings.HasSuffix(strings.Split(v, "\n")[3], "─ /서울. ─╮") {
		t.Fatal(v)
	}
	typeText(m, "i")
	if v := render(t, m, 80, 24); !strings.Contains(v, "Needs    test.root") || !strings.Contains(v, "Used by  test.gateway") {
		t.Fatal(v)
	}
	press(m, tcell.KeyEsc)
	press(m, tcell.KeyEsc)
	record("apply_errored", "test.db", "delete")
	m.readLog()
	p.observe(events)
	r.Status = core.Failed
	m.syncProgress()
	if v := render(t, m, 100, 24); !strings.Contains(v, "failed") || !strings.Contains(v, "stopped") || !strings.Contains(v, "unconfirmed") || strings.Contains(v, "running 1/2") {
		t.Fatal(v)
	}
	typeText(m, "?")
	if v := render(t, m, 80, 24); !strings.Contains(v, "unconfirmed apply") {
		t.Fatal("the ? marker also covers missing apply results", v)
	}
	press(m, tcell.KeyEsc)
	if m.pinnedLog() != 2 || m.archiveQuery().Focus != 2 || sends != 1 {
		t.Fatal("lost pin or refetched saved metadata")
	}
	typeText(m, "acp:3")
	if m.dialog != nil || m.input != nil || m.runGraph != p {
		t.Fatal("graph exposed an action")
	}
	typeText(m, "v")
	if !m.timeline || m.runGroup != 1 || !m.filters.Active || m.runGraph != nil {
		t.Fatal("lost timeline state")
	}
}

func TestProgressPreviewIsProvisional(t *testing.T) {
	m := parallelSample()
	var preview func(d.Response, error)
	var stops, reads int
	m.send = func(q d.Request, reply func(d.Response, error)) {
		switch q.Op {
		case d.Graph:
			if q.Graph.Run != 2 || q.Graph.Kind != core.GraphResources {
				t.Fatal(q.Graph)
			}
			preview = reply
		case d.StopGraph:
			stops++
		case d.RunGraph:
			reads++
			reply(d.Response{RunGraph: tf.RunGraph{Changes: []tf.ResourceChange{{Address: "test.item[1]", Action: "update", Fields: []string{"name"}}}}}, nil)
		case d.Events:
			reply(d.Response{}, nil)
		default:
			t.Fatal(q.Op)
		}
	}
	typeText(m, "v")
	old := preview
	typeText(m, "vv")
	nodes := []tf.GraphNode{{ID: "test.item"}, {ID: "test.other"}}
	preview(d.Response{Graph: tf.Graph{Nodes: nodes}}, nil)
	old(d.Response{Graph: tf.Graph{Nodes: []tf.GraphNode{{ID: "wrong.preview"}}}}, nil)
	p := m.runGraph
	p.observe([]core.Event{{Run: 2, Sequence: 10, Line: "refresh start  test.item[1]"}})
	if v := render(t, m, 80, 24); !strings.Contains(v, "1 unseen") || !strings.Contains(v, "1 running") || len(p.rows) != 2 || stops != 1 || reads != 0 {
		t.Fatal(v, stops, reads)
	}
	p.observe([]core.Event{{Run: 2, Sequence: 11, Line: "refresh complete  test.item[1]"}})
	m.snap.Run(2).Status = core.Pending
	m.syncProgress()
	if v := render(t, m, 80, 24); !strings.Contains(v, "1 planned") || strings.Contains(v, "other") || len(p.rows) != 1 || reads != 1 {
		t.Fatal(v)
	}
	typeText(m, "t")
	if !m.timeline || m.cursor[runs] != "2" {
		t.Fatal("lost run on timeline")
	}
}

func TestProgressLegacyAndUnavailableHistory(t *testing.T) {
	m := parallelSample()
	m.cursor[runs] = "1"
	m.snap.Run(1).Status = core.Expired
	m.send = func(q d.Request, reply func(d.Response, error)) {
		switch q.Op {
		case d.Events:
			reply(d.Response{Events: []core.Event{{Run: 1, Sequence: 1, Line: `replace  test.name["a  b"]`}, {Run: 1, Sequence: 2, Line: "diagnostic  failed.example"}}}, nil)
		case d.RunGraph:
			reply(d.Response{}, errors.New("unknown request"))
		default:
			t.Fatal(q.Op)
		}
	}
	typeText(m, "v")
	if v := render(t, m, 80, 24); !strings.Contains(v, "Restart the daemon") || !strings.Contains(v, "new plans") || !strings.Contains(v, `test.name["a  b"]`) || strings.Contains(v, "failed.example") {
		t.Fatal(v)
	}
	m.snap.Runs = slices.Delete(m.snap.Runs, 0, 1)
	if v := render(t, m, 80, 24); !strings.Contains(v, "#1 is no longer available") {
		t.Fatal(v)
	}
}

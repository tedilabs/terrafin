package daemon

import (
	"context"
	"errors"
	"net"
	"net/rpc"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/tedilabs/terrafin/internal/config"
	"github.com/tedilabs/terrafin/internal/core"
	tf "github.com/tedilabs/terrafin/internal/terraform"
)

func TestReadGraphsDoesNotReview(t *testing.T) {
	bin, err := exec.LookPath("terraform")
	if err != nil {
		t.Skip("Terraform unavailable")
	}
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(home, "project")
	if err = os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, "main.tf"), []byte(`resource "terraform_data" "sample" {}`), 0600); err != nil {
		t.Fatal(err)
	}
	settings := config.Defaults()
	srv, err := core.Open(filepath.Join(home, "private"), settings)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	conn, peer := net.Pipe()
	closed := make(chan struct{})
	go func() { defer close(closed); serveConn(srv, peer, Build{}, new(atomic.Bool)) }()
	c := &Client{rpc: rpc.NewClient(conn)}
	defer func() { _ = c.Close(); <-closed }()
	hello := Greeting{Version: protocol, Environment: []string{"HOME=" + home, "CHECKPOINT_DISABLE=1", "PATH=" + filepath.Dir(bin) + ":/bin:/usr/bin"}}
	if err := c.rpc.Call("Core.Hello", hello, &c.Build); err != nil {
		t.Fatal(err)
	}
	call(t, c, Request{Op: Start, Root: root, Settings: settings})
	call(t, c, Request{Op: Load, Root: root})
	target := call(t, c, Request{Op: Snapshot}).Snapshot.Workspaces[root][0]
	seq := uint64(0)
	graph := func(q core.GraphQuery) (tf.Graph, error) {
		seq++
		out, err := c.Call(Request{Op: Graph, GraphID: seq, Graph: q})
		return out.Graph, err
	}
	if _, err := graph(core.GraphQuery{Target: tf.Target{Root: home}, Kind: core.GraphModules}); err == nil {
		t.Fatal("foreign checkout accepted")
	}
	for _, kind := range []core.GraphKind{core.GraphModules, core.GraphLinks, core.GraphResources} {
		g, err := graph(core.GraphQuery{Target: target, Kind: kind})
		if err != nil || len(g.Nodes) != 1 {
			t.Fatal(kind, g, err)
		}
	}
	if len(call(t, c, Request{Op: Snapshot}).Snapshot.Runs) != 0 {
		t.Fatal("viewing a graph created runs")
	}
	id := call(t, c, Request{Op: Submit, Batch: core.Batch{Request: "plan", Jobs: []tf.Job{{Target: target, Action: tf.Plan}}}}).IDs[0]
	var run *core.Run
	until(t, func() bool {
		snap := call(t, c, Request{Op: Snapshot}).Snapshot
		run = snap.Run(id)
		if run.Status == core.Failed {
			t.Fatal(run.Result)
		}
		return run.Status == core.Pending
	})
	q := core.GraphQuery{Target: target, Kind: core.GraphPlan, Run: id, Revision: run.Revision}
	progress := call(t, c, Request{Op: RunGraph, Run: id}).RunGraph
	if len(progress.Changes) != 1 || progress.Changes[0].Action != "create" {
		t.Fatal(progress)
	}
	if _, err := graph(core.GraphQuery{Target: target, Kind: core.GraphResources, Run: id, Revision: run.Revision}); err == nil {
		t.Fatal("substituted current config for a completed run")
	}
	g, err := graph(q)
	if err != nil || len(g.Nodes) != 1 || g.Nodes[0].Kind != "create" {
		t.Fatal(g, err)
	}
	q.Kind = core.GraphLinks
	if _, err = graph(q); err != nil {
		t.Fatal(err)
	}
	if _, err = c.Call(Request{Op: Approve, Approval: core.Approval{Request: "no-inspection", Confirmed: true, Items: []core.Choice{{ID: id, Revision: run.Revision}}}}); err == nil || !strings.Contains(err.Error(), "inspect and confirm") {
		t.Fatal("graph granted approval", err)
	}
	snap := call(t, c, Request{Op: Snapshot}).Snapshot
	if latest := snap.Run(id); latest.Revision != run.Revision || latest.Expires != run.Expires {
		t.Fatal("graph renewed or changed the review")
	}
	details := call(t, c, Request{Op: Inspect, Run: id}).Details
	apply := call(t, c, Request{Op: Approve, Approval: core.Approval{Request: "apply", Confirmed: true, Items: []core.Choice{{ID: id, Revision: details.Revision, Challenge: details.Challenge}}}}).IDs[0]
	if got := call(t, c, Request{Op: RunGraph, Run: apply}).RunGraph; !reflect.DeepEqual(got, progress) {
		t.Fatal("apply did not inherit the reviewed changes", got)
	}
	until(t, func() bool {
		s := call(t, c, Request{Op: Snapshot}).Snapshot
		status := s.Run(apply).Status
		if !status.Active() && status != core.Succeeded {
			t.Fatal(s.Run(apply))
		}
		return status == core.Succeeded
	})
	if _, err := graph(q); err == nil {
		t.Fatal("accepted consumed plan")
	}
	for _, event := range call(t, c, Request{Op: Events, Run: apply}).Events {
		if e := event.Resource; e != nil && e.Kind == "apply_complete" && e.Address == "terraform_data.sample" && e.Action == "create" && event.Line == e.Line() {
			return
		}
	}
	t.Fatal("missing typed apply completion")
}

func TestGraphRequestsAreOrderedPerConnection(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	h := handler{client: &core.Client{}, graphID: 2, stopGraph: cancel}
	if err := h.Do(Request{Op: StopGraph, GraphID: 1}, &Response{}); !errors.Is(err, context.Canceled) || ctx.Err() != nil {
		t.Fatal("older cancellation stopped current read")
	}
	if err := h.Do(Request{Op: StopGraph, GraphID: 3}, &Response{}); err != nil || ctx.Err() == nil {
		t.Fatal("new selection did not release old work")
	}
	if err := h.Do(Request{Op: Graph, GraphID: 3}, &Response{}); !errors.Is(err, context.Canceled) {
		t.Fatal("canceled read restarted")
	}
}

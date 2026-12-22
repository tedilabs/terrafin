// Package daemon connects the terminal to the run scheduler.
package daemon

import (
	"context"
	"errors"
	"net"
	"net/rpc"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/tedilabs/terrafin/internal/config"
	"github.com/tedilabs/terrafin/internal/core"
	"github.com/tedilabs/terrafin/internal/project"
	tf "github.com/tedilabs/terrafin/internal/terraform"
)

const protocol = 2

type Operation string

const (
	Start            Operation = "start"
	OpenTarget       Operation = "open-target"
	Snapshot         Operation = "snapshot"
	Events           Operation = "events"
	Output           Operation = "output"
	SetLimit         Operation = "set-max-parallel"
	Rescan           Operation = "rescan"
	Load             Operation = "load"
	Modules          Operation = "modules"
	Providers        Operation = "providers"
	ModuleWorkspaces Operation = "module-workspaces"
	Graph            Operation = "graph"
	RunGraph         Operation = "run-graph"
	StopGraph        Operation = "stop-graph"
	Submit           Operation = "submit"
	Inspect          Operation = "inspect"
	Approve          Operation = "approve"
	Cancel           Operation = "cancel"
	Resolve          Operation = "resolve"
	ExitWhenIdle     Operation = "exit-when-idle"
)

type Request struct {
	Op             Operation
	Graph          core.GraphQuery
	GraphID        uint64
	Root, Warning  string
	All            bool
	Nested         bool
	Archive        core.ArchiveQuery
	Settings       config.Settings
	Run            int
	ExpectedStatus core.Status
	After          int64
	OutputPage     core.OutputPage
	Known          core.Revision
	RunRevision    uint64
	ExpectedLimit  int
	Batch          core.Batch
	Approval       core.Approval
	Confirmation   string
}

type Response struct {
	Graph     tf.Graph
	RunGraph  tf.RunGraph
	Snapshot  core.Snapshot
	Blocked   *core.Blocked
	Events    []core.Event
	Output    core.Output
	IDs       []int
	Details   core.Details
	Modules   []core.DependencyProject
	Providers []core.DependencyProject
	Nested    bool
	Names     []string
}

type Client struct {
	rpc       *rpc.Client
	Build     Build
	dir, path string
	endpoint  os.FileInfo
	peer      int
}

func (c *Client) Call(r Request) (Response, error) {
	var out Response
	err := c.rpc.Call("Core.Do", r, &out)
	if err == nil && out.Blocked != nil {
		err = out.Blocked
	}
	return out, err
}
func (c *Client) Close() error { return c.rpc.Close() }

type Greeting struct {
	Version     int
	Environment []string
}

type handler struct {
	mu           sync.Mutex
	graphID      uint64
	stopGraph    context.CancelFunc
	build        Build
	exitWhenIdle *atomic.Bool
	core         *core.Core
	client       *core.Client
	ctx          context.Context
	conn         net.Conn
}

func (h *handler) Hello(req Greeting, out *Build) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if req.Version != protocol {
		return errors.New("incompatible daemon. Finish open reviews and detach all terminals before updating")
	}
	if h.client != nil {
		return errors.New("connection already initialized")
	}
	h.client = h.core.Connect(req.Environment)
	*out = h.build
	return h.conn.SetDeadline(time.Time{})
}

func (h *handler) Do(r Request, out *Response) (err error) {
	h.mu.Lock()
	a := h.client
	h.mu.Unlock()
	if a == nil {
		return errors.New("missing handshake")
	}
	defer func() {
		if errors.As(err, &out.Blocked) {
			err = nil
		}
	}()
	switch r.Op {
	case Start:
		err = a.Start(h.ctx, r.Root, r.Warning, r.All, r.Settings)
	case OpenTarget:
		err = a.OpenTarget(h.ctx, r.Run, r.RunRevision)
	case Snapshot:
		out.Snapshot, err = a.SnapshotSince(r.Known, r.Archive)
	case Events:
		out.Events, err = a.Events(r.Run, r.After)
	case Output:
		out.Output, err = a.Output(r.Run, r.After, r.OutputPage)
	case RunGraph:
		out.RunGraph, err = a.RunGraph(r.Run)
	case SetLimit:
		err = a.SetMaxParallel(r.ExpectedLimit, r.Settings.MaxParallel)
	case Rescan:
		err = a.Rescan(h.ctx)
	case Load:
		err = a.Load(h.ctx, r.Root)
	case Modules, Providers:
		// An older terminal expects only direct declarations. Echo support
		// so newer terminals can flag an incomplete result from an old daemon.
		query := project.DependencyQuery{Providers: r.Op == Providers, Nested: r.Nested}
		out.Nested = r.Nested
		if query.Providers {
			out.Providers, err = a.Dependencies(h.ctx, query)
		} else {
			out.Modules, err = a.Dependencies(h.ctx, query)
		}
	case ModuleWorkspaces:
		out.Names, err = a.ModuleWorkspaces(h.ctx, r.Root)
	case Graph, StopGraph:
		// RPC requests can arrive out of order. A late cancel must never
		// interrupt another selection, terminal or Terraform run.
		h.mu.Lock()
		if r.GraphID < h.graphID || r.GraphID == h.graphID && r.Op == Graph {
			h.mu.Unlock()
			return context.Canceled
		}
		h.graphID = r.GraphID
		if h.stopGraph != nil {
			h.stopGraph()
		}
		if r.Op == StopGraph {
			h.mu.Unlock()
			return nil
		}
		ctx, stop := context.WithCancel(h.ctx)
		h.stopGraph = stop
		h.mu.Unlock()
		defer stop()
		out.Graph, err = a.Graph(ctx, r.Graph)
	case Submit:
		out.IDs, err = a.Submit(h.ctx, r.Batch)
	case Inspect:
		out.Details, err = a.Inspect(h.ctx, r.Run)
	case Approve:
		out.IDs, err = a.Approve(h.ctx, r.Approval)
	case Cancel:
		err = a.Cancel(r.Run, r.ExpectedStatus, r.RunRevision)
	case Resolve:
		err = a.Resolve(r.Run, r.RunRevision, r.Confirmation)
	case ExitWhenIdle:
		// Only skip the idle grace period. The accept loop remains the
		// sole owner of shutdown and still checks all clients and work.
		h.exitWhenIdle.Store(true)
	default:
		err = errors.New("unknown request")
	}
	return err
}

// A disconnect cancels discovery and backend lookups. Submitted jobs own
// separate contexts, including jobs that are waiting for a scheduling slot.
type connection struct {
	net.Conn
	cancel context.CancelFunc
}

func (c connection) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	if err != nil {
		c.cancel()
	}
	return n, err
}

func serveConn(c *core.Core, conn net.Conn, build Build, exitWhenIdle *atomic.Bool) {
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h := &handler{core: c, ctx: ctx, conn: conn, build: build, exitWhenIdle: exitWhenIdle}
	server := rpc.NewServer()
	if server.RegisterName("Core", h) != nil {
		return
	}
	server.ServeConn(connection{conn, cancel})
	if h.client != nil {
		h.client.Close()
	}
}

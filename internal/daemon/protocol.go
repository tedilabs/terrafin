// Package daemon connects the terminal and the local session owner.
package daemon

import (
	"context"
	"errors"
	"net"
	"net/rpc"
	"sync"
	"time"

	"github.com/tedilabs/terrafin/internal/config"
	"github.com/tedilabs/terrafin/internal/core"
)

const protocol = 1

type Operation string

const (
	Start    Operation = "start"
	Attach   Operation = "attach"
	Claim    Operation = "claim"
	Recent   Operation = "recent"
	Snapshot Operation = "snapshot"
	Events   Operation = "events"
	Navigate Operation = "navigate"
	SetLimit Operation = "set-max-parallel"
	Rescan   Operation = "rescan"
	Load     Operation = "load"
	Submit   Operation = "submit"
	Inspect  Operation = "inspect"
	Approve  Operation = "approve"
	Cancel   Operation = "cancel"
	Resolve  Operation = "resolve"
)

type Request struct {
	Op                     Operation
	Root, Warning, Session string
	All                    bool
	ViewOnly               bool
	Settings               config.Settings
	Run                    int
	ExpectedStatus         core.Status
	After                  int64
	Known                  core.Revision
	Navigation             core.Navigation
	Batch                  core.Batch
	Approval               core.Approval
	Confirmation           string
}

type Response struct {
	Snapshot core.Snapshot
	Sessions []core.Summary
	Events   []core.Event
	IDs      []int
	Details  core.Details
}

type Client struct{ rpc *rpc.Client }

func (c *Client) Call(r Request) (Response, error) {
	var out Response
	err := c.rpc.Call("Core.Do", r, &out)
	return out, err
}
func (c *Client) Close() error { return c.rpc.Close() }

type Greeting struct {
	Version     int
	Environment []string
}

type handler struct {
	mu     sync.Mutex
	core   *core.Core
	client *core.Client
	ctx    context.Context
	conn   net.Conn
}

func (h *handler) Hello(req Greeting, _ *struct{}) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if req.Version != protocol {
		return errors.New("incompatible daemon. Finish open reviews and detach all terminals before updating")
	}
	if h.client != nil {
		return errors.New("connection already initialized")
	}
	h.client = h.core.Connect(req.Environment)
	return h.conn.SetDeadline(time.Time{})
}

func (h *handler) Do(r Request, out *Response) (err error) {
	h.mu.Lock()
	a := h.client
	h.mu.Unlock()
	if a == nil {
		return errors.New("missing handshake")
	}
	switch r.Op {
	case Start:
		err = a.Start(h.ctx, r.Root, r.Warning, r.All, r.Settings)
	case Attach:
		err = a.Attach(r.Session, r.ViewOnly)
	case Claim:
		if err = a.Claim(r.Session); err == nil {
			out.Snapshot, err = a.Snapshot("")
		}
	case Recent:
		out.Sessions = a.Recent()
	case Snapshot:
		out.Snapshot, err = a.SnapshotSince(r.Session, r.Known)
	case Events:
		out.Events, err = a.Events(r.Session, r.Run, r.After)
	case Navigate:
		err = a.Navigate(r.Navigation)
	case SetLimit:
		err = a.SetMaxParallel(r.Settings.MaxParallel)
	case Rescan:
		err = a.Rescan(h.ctx)
	case Load:
		err = a.Load(h.ctx, r.Root)
	case Submit:
		out.IDs, err = a.Submit(h.ctx, r.Batch)
	case Inspect:
		out.Details, err = a.Inspect(r.Run)
	case Approve:
		out.IDs, err = a.Approve(r.Approval)
	case Cancel:
		err = a.Cancel(r.Run, r.ExpectedStatus)
	case Resolve:
		err = a.Resolve(r.Run, r.Confirmation)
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

func serveConn(c *core.Core, conn net.Conn) {
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h := &handler{core: c, ctx: ctx, conn: conn}
	server := rpc.NewServer()
	if server.RegisterName("Core", h) != nil {
		return
	}
	server.ServeConn(connection{conn, cancel})
	if h.client != nil {
		h.client.Close()
	}
}

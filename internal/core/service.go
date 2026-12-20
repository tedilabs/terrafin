package core

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/tedilabs/terrafin/internal/config"
	"github.com/tedilabs/terrafin/internal/project"
	tf "github.com/tedilabs/terrafin/internal/terraform"
)

type executor interface {
	List(context.Context, string) ([]tf.Target, error)
	Prepare(context.Context, tf.Job, tf.Log) (tf.Outcome, error)
	Commit(context.Context, *tf.Review, string, tf.Log) (tf.Outcome, error)
}
type key struct {
	session string
	run     int
}

func (k key) slot() string { return fmt.Sprintf("%s-%d", k.session, k.run) }

type Core struct {
	mu           sync.Mutex
	dir          string
	history      *history
	inventory    *inventoryDB
	probes       sync.WaitGroup
	probeSlots   chan struct{}
	sessions     map[string]*Session
	clients      map[*Client]bool
	tasks        []*task
	reviews      map[key]*tf.Review
	resources    map[key][]tf.Resource
	makeExecutor func([]string, time.Duration, string) executor
	failure      error
	generation   uint64
}

type Client struct {
	core     *Core
	env      []string
	session  *Session
	readOnly bool
	seen     map[int]bool
	// Reject older network responses after a newer rescan or lookup.
	scan      uint64
	loading   map[string]uint64
	inventory map[string]map[string]*check
}

func Open(dir string) (*Core, error) {
	h, err := openHistory(dir)
	if err != nil {
		return nil, err
	}
	sessions, err := h.load()
	if err != nil {
		return nil, errors.Join(err, h.Close())
	}
	c := &Core{dir: dir, history: h, sessions: sessions, clients: map[*Client]bool{}, reviews: map[key]*tf.Review{}, resources: map[key][]tf.Resource{}}
	c.makeExecutor = func(env []string, timeout time.Duration, slot string) executor {
		r := tf.Runner{Data: dir, Slot: slot, Env: env, Timeout: timeout}
		if slot == "" {
			return &tf.Discovery{Runner: r}
		}
		if c.inventory != nil && c.inventory.keys != nil {
			r.Details = c.inventory
		}
		return r
	}
	c.restore()
	c.Tick(time.Now())
	if c.failure != nil {
		return nil, errors.Join(c.failure, h.Close())
	}
	c.inventory, _ = openInventory(dir)
	c.probeSlots = make(chan struct{}, 4)
	return c, nil
}

func (c *Core) Connect(env []string) *Client {
	c.mu.Lock()
	defer c.mu.Unlock()
	client := &Client{core: c, env: slices.Clone(env), seen: map[int]bool{}, loading: map[string]uint64{}}
	client.inventory = map[string]map[string]*check{}
	c.clients[client] = true
	return client
}

func (a *Client) Close() {
	c := a.core
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.clients, a)
	a.clearInventory("")
	a.env = nil
	if a.session != nil && !a.readOnly {
		a.session.Updated = time.Now()
		_ = c.save(a.session, nil)
	}
	if a.session != nil {
		c.forgetResources(a.session)
	}
	a.session = nil
}

func (c *Core) Idle() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.clients) == 0 && len(c.tasks) == 0 && len(c.reviews) == 0
}

func (c *Core) Close() error {
	c.mu.Lock()
	if len(c.tasks) != 0 {
		c.mu.Unlock()
		return errors.New("cannot stop during a run")
	}
	var err error
	for _, v := range c.reviews {
		err = errors.Join(err, v.Discard())
	}
	for a := range c.clients {
		a.clearInventory("")
	}
	c.mu.Unlock()
	c.probes.Wait()
	if c.inventory != nil {
		err = errors.Join(err, c.inventory.Close())
	}
	return errors.Join(err, c.history.Close())
}

// Latch the first storage failure so every controller and subsequent
// snapshot sees it, including errors raised on a worker goroutine.
func (c *Core) fail(err error) error {
	if err != nil && c.failure == nil {
		c.failure = fmt.Errorf("history incomplete. New runs disabled: %w", err)
	}
	return c.failure
}

func (c *Core) save(s *Session, runs []Run, events ...Event) error {
	// A write can invalidate other sessions that share the same state.
	// Live event tails have their own sequence and do not need a new catalog.
	c.generation++
	return c.fail(c.history.save(s, runs, events...))
}

func (a *Client) Start(ctx context.Context, root, warning string, all bool, settings config.Settings) error {
	if !filepath.IsAbs(root) || settings.MaxParallel < 1 || settings.LockTimeout <= 0 || settings.RetentionDays < 1 {
		return errors.New("invalid session options")
	}
	canonical, err := filepath.EvalSymlinks(root)
	if err != nil || canonical != root {
		return errors.New("project root unavailable")
	}
	catalog, err := project.Scan(ctx, root, all)
	if err != nil {
		return err
	}
	catalog.Warning = warning
	c := a.core
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.clients[a] || a.session != nil {
		return errors.New("client is already attached or closed")
	}
	if c.failure != nil {
		return c.failure
	}
	var id [12]byte
	if _, err := rand.Read(id[:]); err != nil {
		return err
	}
	now := time.Now()
	nav := Navigation{View: "projects"}
	if !all {
		nav = Navigation{View: "workspaces", Project: root}
	}
	s := &Session{ID: hex.EncodeToString(id[:]), Created: now, Updated: now, Catalog: catalog, All: all, Settings: settings, Navigation: nav, Workspaces: map[string][]tf.Target{}}
	if err = c.save(s, nil); err != nil {
		return err
	}
	c.sessions[s.ID] = s
	a.session = s
	return nil
}

// Call with the core lock held, including while testing and claiming a slot.
func (c *Core) controlled(s *Session) bool {
	for cl := range c.clients {
		if cl.session == s && !cl.readOnly {
			return true
		}
	}
	return false
}

func (a *Client) Attach(id string, viewOnly bool) error {
	c := a.core
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.clients[a] || a.session != nil {
		return errors.New("client is already attached or closed")
	}
	s, ok := c.sessions[id]
	if !ok {
		return errors.New("session no longer exists")
	}
	a.readOnly = viewOnly || c.controlled(s)
	if !a.readOnly {
		c.generation++
	}
	a.session = s
	for root, targets := range s.Workspaces {
		// The controller reloads the visible workspace list on resume.
		if a.readOnly || s.Navigation.View != "workspaces" || s.Navigation.Project != root {
			a.checkInventory(c.makeExecutor(a.env, s.Settings.LockTimeout, ""), targets)
		}
	}
	return nil
}

// Claim never changes sessions or displaces a controller. A viewer must
// inspect each pending review again after acquiring control.
func (a *Client) Claim(id string) error {
	c := a.core
	c.mu.Lock()
	defer c.mu.Unlock()
	if a.session == nil || a.session.ID != id || !a.readOnly {
		return errors.New("select the attached read-only session")
	}
	if c.failure != nil {
		return c.failure
	}
	if c.controlled(a.session) {
		return errors.New("another terminal controls this session")
	}
	clear(a.seen)
	a.readOnly = false
	c.generation++
	return nil
}

type Summary struct {
	ID, Root                          string
	Created, Updated                  time.Time
	Runs, Active, Pending, Unresolved int
	Controlled                        bool
}

func (a *Client) Recent() []Summary {
	c := a.core
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []Summary
	for _, s := range c.sessions {
		row := Summary{ID: s.ID, Root: s.Catalog.Root, Created: s.Created, Updated: s.Updated, Runs: len(s.Runs)}
		row.Controlled = c.controlled(s)
		for _, r := range s.Runs {
			if r.Status.Active() {
				row.Active++
			}
			if r.Status == Pending {
				row.Pending++
			}
			if r.Unresolved {
				row.Unresolved++
			}
		}
		out = append(out, row)
	}
	slices.SortFunc(out, func(a, b Summary) int { return b.Updated.Compare(a.Updated) })
	return out
}

// A revision is only meaningful on this connection to a running core.
type Revision struct {
	Session    string
	Generation uint64
}

type Snapshot struct {
	SupportsInventory bool
	SupportsLiveLimit bool
	ChecksOutputs     bool
	ChecksCancel      bool
	Inventory         map[string]map[string]InventoryStatus
	Revision          Revision
	Unchanged         bool
	StateReads        []int
	Session           Session
	ReadOnly          bool
	ControlAvailable  bool
	Warning           string
}

// A session ID different from the attached one gives history-only access.
func (a *Client) Snapshot(id string) (Snapshot, error) {
	return a.SnapshotSince(id, Revision{})
}

func (a *Client) SnapshotSince(id string, known Revision) (Snapshot, error) {
	c := a.core
	c.mu.Lock()
	defer c.mu.Unlock()
	s := a.session
	if id != "" {
		s = c.sessions[id]
	}
	if s == nil {
		return Snapshot{}, errors.New("session unavailable")
	}
	revision := Revision{Session: s.ID, Generation: c.generation}
	if known == revision && c.failure == nil {
		return Snapshot{Revision: revision, Unchanged: true}, nil
	}
	snap := Snapshot{
		Revision: revision, Session: *s, ReadOnly: a.readOnly || s != a.session,
		SupportsInventory: true, SupportsLiveLimit: true, ChecksOutputs: true, ChecksCancel: true,
	}
	if s == a.session {
		snap.ControlAvailable = a.readOnly && c.failure == nil && !c.controlled(s)
		snap.Inventory = a.inventorySnapshot()
	}
	for k := range c.resources {
		if k.session == s.ID {
			snap.StateReads = append(snap.StateReads, k.run)
		}
	}
	if c.failure != nil {
		snap.Warning = c.failure.Error()
	}
	// Targets and address slices are immutable once published.
	snap.Session.Workspaces = maps.Clone(s.Workspaces)
	snap.Session.Runs = slices.Clone(s.Runs)
	return snap, nil
}

func (a *Client) Events(session string, run int, after int64) ([]Event, error) {
	c := a.core
	c.mu.Lock()
	defer c.mu.Unlock()
	if session == "" && a.session != nil {
		session = a.session.ID
	}
	return c.history.events(session, run, after)
}

func (a *Client) control() error {
	if a.session == nil {
		return errors.New("attach a session first")
	}
	if a.readOnly {
		return errors.New("another terminal controls this session")
	}
	return a.core.failure
}

func (a *Client) SetMaxParallel(n int) error {
	c := a.core
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := a.control(); err != nil {
		return err
	}
	if n < 1 {
		return errors.New("run limit must be a positive integer")
	}
	if n == a.session.Settings.MaxParallel {
		return nil
	}
	// Persist the new limit before admitting any queued work. Running
	// tasks keep their slots even when the limit is reduced.
	next := *a.session
	next.Settings.MaxParallel = n
	next.Updated = time.Now()
	if err := c.save(&next, nil); err != nil {
		return err
	}
	a.session.Settings.MaxParallel = n
	a.session.Updated = next.Updated
	c.schedule()
	return c.failure
}

func (a *Client) Navigate(n Navigation) error {
	c := a.core
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := a.control(); err != nil {
		return err
	}
	a.session.Navigation = n
	a.session.Updated = time.Now()
	return c.save(a.session, nil)
}

func (a *Client) Rescan(ctx context.Context) error {
	c := a.core
	c.mu.Lock()
	if err := a.control(); err != nil {
		c.mu.Unlock()
		return err
	}
	s := a.session
	a.scan++
	seq := a.scan
	root := s.Catalog.Root
	c.mu.Unlock()
	catalog, err := project.Scan(ctx, root, s.All)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if a.session != s || seq != a.scan {
		return errors.New("rescan superseded")
	}
	s.Catalog = catalog
	for client := range c.clients {
		if client.session == s {
			client.clearInventory("")
		}
	}
	s.Workspaces = map[string][]tf.Target{}
	s.Updated = time.Now()
	return c.save(s, nil)
}

func (s *Session) Project(root string) (project.Project, bool) {
	for _, p := range s.Catalog.Projects {
		if p.Path == root {
			return p, true
		}
	}
	return project.Project{}, false
}

func (a *Client) Load(ctx context.Context, root string) error {
	c := a.core
	c.mu.Lock()
	if err := a.control(); err != nil {
		c.mu.Unlock()
		return err
	}
	s := a.session
	p, found := s.Project(root)
	if !found || p.Problem != "" {
		c.mu.Unlock()
		return errors.New("unavailable project. Rescan with Ctrl+R")
	}
	a.loading[root]++
	generation, seq := a.scan, a.loading[root]
	runner := c.makeExecutor(a.env, s.Settings.LockTimeout, "")
	c.mu.Unlock()
	targets, err := runner.List(ctx, root)
	c.mu.Lock()
	defer c.mu.Unlock()
	if a.session != s || generation != a.scan || seq != a.loading[root] {
		return errors.New("lookup superseded")
	}
	for i, p := range s.Catalog.Projects {
		if p.Path == root && p.Preview != nil {
			// Earlier snapshots may still be on their way to another terminal.
			s.Catalog.Projects = slices.Clone(s.Catalog.Projects)
			s.Catalog.Projects[i].Preview = nil
			break
		}
	}
	if err != nil {
		delete(s.Workspaces, root)
	} else {
		s.Workspaces[root] = targets
	}
	for client := range c.clients {
		if client.session != s {
			continue
		}
		client.clearInventory(root)
		if err == nil {
			reader := runner
			if client != a {
				reader = c.makeExecutor(client.env, s.Settings.LockTimeout, "")
			}
			client.checkInventory(reader, targets)
		}
	}
	s.Updated = time.Now()
	return errors.Join(err, c.save(s, nil))
}

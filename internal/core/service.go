package core

import (
	"context"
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
	CheckReviews(context.Context, []*tf.Review) error
	Commit(context.Context, *tf.Review, string, tf.Log) (tf.Outcome, error)
}

type Core struct {
	mu            sync.Mutex
	dir           string
	history       *history
	output        outputCache
	inventory     *inventoryDB
	probes        sync.WaitGroup
	probeSlots    chan struct{}
	clients       map[*Client]bool
	runs          []Run
	lastID, limit int
	limitSource   config.Source
	tasks         []*task
	reviews       map[int]*tf.Review
	makeExecutor  func([]string, time.Duration, string) executor
	failure       error
	generation    uint64
}

type Client struct {
	core      *Core
	env       []string
	scope     *Scope
	seen      map[int]uint64
	resources map[int]tf.StateRead
	// Reject older network responses after a newer rescan or lookup.
	scan      uint64
	loading   map[string]uint64
	inventory map[string]map[string]*check
}

func Open(dir string, settings config.Settings) (*Core, error) {
	if !settings.Valid() {
		return nil, errors.New("invalid daemon settings")
	}
	h, err := openHistory(dir, settings.ArchiveAfter)
	if err != nil {
		return nil, err
	}
	runs, last, err := h.load()
	if err != nil {
		return nil, errors.Join(err, h.Close())
	}
	c := &Core{
		dir: dir, history: h, runs: runs, lastID: last, generation: 1,
		limit: settings.MaxParallel, limitSource: settings.LimitSource,
		clients: map[*Client]bool{}, reviews: map[int]*tf.Review{},
	}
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
	c.archive(time.Now())
	if c.failure != nil {
		return nil, errors.Join(c.failure, h.Close())
	}
	c.output.open(dir, h.DB, systemKeys(dir), c.runs)
	c.inventory, _ = openInventory(dir)
	c.probeSlots = make(chan struct{}, 4)
	return c, nil
}

func (c *Core) Connect(env []string) *Client {
	c.mu.Lock()
	defer c.mu.Unlock()
	client := &Client{core: c, env: slices.Clone(env), seen: map[int]uint64{}, resources: map[int]tf.StateRead{}, loading: map[string]uint64{}}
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
	a.resources = nil
	a.seen = nil
	a.scope = nil
}

// Stay available for automatic expiry while detached. During an explicit
// upgrade the successor can take over the original saved-plan deadlines.
func (c *Core) CanStop(restart bool) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.clients) != 0 || len(c.tasks) != 0 {
		return false
	}
	for id := range c.reviews {
		if !restart || c.run(id).plan == nil {
			return false
		}
	}
	return true
}

func (c *Core) Close() error {
	c.mu.Lock()
	if len(c.tasks) != 0 {
		c.mu.Unlock()
		return errors.New("cannot stop during a run")
	}
	var err error
	for id, v := range c.reviews {
		if c.run(id).plan == nil {
			err = errors.Join(err, v.Discard())
		}
	}
	for a := range c.clients {
		a.clearInventory("")
	}
	c.mu.Unlock()
	c.probes.Wait()
	c.output.close()
	if c.inventory != nil {
		err = errors.Join(err, c.inventory.Close())
	}
	return errors.Join(err, c.history.Close())
}

// Latch the first storage failure so every terminal and subsequent
// snapshot sees it, including errors raised on a worker goroutine.
func (c *Core) fail(err error) error {
	if err != nil && c.failure == nil {
		c.failure = fmt.Errorf("history incomplete. New runs disabled: %w", err)
	}
	return c.failure
}

func (c *Core) run(id int) *Run { return findRun(c.runs, id) }

// Publish a group and consume approvals only after their transaction commits.
func (c *Core) save(runs []Run, events ...Event) error {
	for i := range runs {
		runs[i].Revision++
	}
	c.generation++
	if err := c.fail(c.history.save(runs, events...)); err != nil {
		return err
	}
	for _, r := range runs {
		if r.ID > c.lastID {
			c.runs = append(c.runs, r)
			c.lastID = r.ID
		} else {
			*c.run(r.ID) = r
		}
	}
	return nil
}

func (a *Client) Start(ctx context.Context, root, warning string, all bool, settings config.Settings) error {
	if !settings.Valid() || root == "" && all {
		return errors.New("invalid startup settings")
	}
	var catalog project.Catalog
	if root != "" {
		canonical, err := filepath.EvalSymlinks(root)
		if err != nil || !filepath.IsAbs(root) || canonical != root {
			return errors.New("project root unavailable")
		}
		catalog, err = project.Scan(ctx, root, all)
		if err != nil {
			return err
		}
		catalog.Warning = warning
	}
	c := a.core
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.clients[a] || a.scope != nil {
		return errors.New("client already started or closed")
	}
	a.scope = &Scope{Catalog: catalog, All: all, Settings: settings, Workspaces: map[string][]tf.Target{}}
	return nil
}

type ArchiveQuery struct {
	Limit, Focus, Group  int
	Column               rune
	Descending, Timeline bool
	Search               string
	Filters              RunFilter
}

type Revision struct {
	Generation uint64
	Archive    ArchiveQuery
	NextChange time.Time
}

type Snapshot struct {
	Scope
	Runs                    []Run
	RequestedLimit, Total   int
	Retries                 map[int]int
	Applies                 map[int]ApplyLink
	ArchiveGroups           []int
	Inventory               map[string]map[string]InventoryStatus
	Revision                Revision
	Unchanged, MoreArchives bool
	StateReads              []int
	Warning                 string
}

func (s *Snapshot) Run(id int) *Run { return findRun(s.Runs, id) }

func (a *Client) Snapshot() (Snapshot, error) {
	return a.SnapshotSince(Revision{}, ArchiveQuery{})
}

func (a *Client) SnapshotSince(known Revision, query ArchiveQuery) (Snapshot, error) {
	c := a.core
	c.mu.Lock()
	defer c.mu.Unlock()
	if a.scope == nil {
		return Snapshot{}, errors.New("start a terminal first")
	}
	now := time.Now()
	if known.Generation == c.generation && known.Archive == query && c.failure == nil &&
		(known.NextChange.IsZero() || now.Before(known.NextChange)) {
		return Snapshot{Revision: known, Unchanged: true}, nil
	}
	revision := Revision{Generation: c.generation, Archive: query}
	snap := Snapshot{Scope: *a.scope, Revision: revision, RequestedLimit: a.scope.Settings.MaxParallel, Inventory: a.inventorySnapshot()}
	snap.Settings.MaxParallel, snap.Settings.LimitSource = c.limit, c.limitSource
	snap.Workspaces = maps.Clone(a.scope.Workspaces)
	// Always include open work. Filter and order the archive before paging
	// it, then merge by ID so callers can look up sparse run numbers.
	snap.Total = len(c.runs)
	retries, applies := RunLinks(c.runs)
	var archived []*Run
	groups := map[int]bool{}
	open := 0
	matches := RunMatcher(query.Search)
	for i := range c.runs {
		r := &c.runs[i]
		if r.Open() {
			open++
		} else if query.Limit > 0 && query.Filters.Matches(r, now) && matches(r) {
			snap.Revision.NextChange = query.Filters.NextChange(r, snap.Revision.NextChange)
			if query.Timeline && !groups[r.Group] {
				groups[r.Group] = true
				snap.ArchiveGroups = append(snap.ArchiveGroups, r.Group)
			}
			if query.Group == 0 || r.Group == query.Group {
				archived = append(archived, r)
			}
		}
	}
	if query.Limit > 0 && len(archived) > query.Limit {
		if query.Column != 0 {
			slices.SortFunc(archived, func(a, b *Run) int { return CompareRuns(a, b, query.Column, query.Descending) })
			archived = archived[:query.Limit]
		} else {
			archived = archived[len(archived)-query.Limit:]
		}
		snap.MoreArchives = true
	}
	page := make(map[int]bool, len(archived)+1)
	for _, r := range archived {
		page[r.ID] = true
	}
	if query.Focus > 0 {
		page[query.Focus] = true
	}
	snap.Runs = make([]Run, 0, open+len(page))
	snap.Retries = map[int]int{}
	snap.Applies = map[int]ApplyLink{}
	for i := range c.runs {
		r := &c.runs[i]
		if r.Open() || page[r.ID] {
			snap.Runs = append(snap.Runs, *r)
			if retry := retries[r.ID]; retry > 0 {
				snap.Retries[r.ID] = retry
			}
			for _, id := range [...]int{r.ID, retries[r.ID], r.Parent} {
				if link, ok := applies[id]; ok {
					snap.Applies[id] = link
				}
			}
		}
	}
	for id := range a.resources {
		snap.StateReads = append(snap.StateReads, id)
	}
	if c.failure != nil {
		snap.Warning = c.failure.Error()
	}
	return snap, nil
}

func (a *Client) Events(id int, after int64) ([]Event, error) {
	c := a.core
	c.mu.Lock()
	defer c.mu.Unlock()
	if a.scope == nil {
		return nil, errors.New("start a terminal first")
	}
	return c.history.events(id, after)
}

func (a *Client) ready() error {
	if a.scope == nil {
		return errors.New("start a terminal first")
	}
	return a.core.failure
}

func (a *Client) SetMaxParallel(expected, n int) error {
	c := a.core
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := a.ready(); err != nil {
		return err
	}
	if n < 1 {
		return errors.New("run limit must be a positive integer")
	}
	if expected != c.limit {
		return fmt.Errorf("run limit changed to %d. Confirm again", c.limit)
	}
	c.limit = n
	c.generation++
	c.schedule()
	if c.failure != nil {
		c.limit = expected
	} else if n != expected {
		c.limitSource = config.SourceRuntime
	}
	return c.failure
}

func (a *Client) Rescan(ctx context.Context) error {
	c := a.core
	c.mu.Lock()
	if err := a.ready(); err != nil {
		c.mu.Unlock()
		return err
	}
	s := a.scope
	if s.Catalog.Root == "" {
		c.mu.Unlock()
		return errors.New("open a project from Runs first")
	}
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
	if a.scope != s || seq != a.scan {
		return errors.New("rescan superseded")
	}
	s.Catalog = catalog
	a.clearInventory("")
	s.Workspaces = map[string][]tf.Target{}
	c.generation++
	return nil
}

// Only an explicit choice of a recorded run may extend this terminal's
// explorer. Re-read the checkout and use this connection's credentials.
func (a *Client) OpenTarget(ctx context.Context, id int, rev uint64) error {
	c := a.core
	c.mu.Lock()
	if err := a.ready(); err != nil {
		c.mu.Unlock()
		return err
	}
	r := c.run(id)
	if r == nil || r.Revision != rev {
		c.mu.Unlock()
		return errors.New("run changed. Select it again")
	}
	s, seq, root := a.scope, a.scan, r.Job.Target.Root
	c.mu.Unlock()
	path, err := filepath.EvalSymlinks(root)
	if err != nil || path != root || !filepath.IsAbs(root) {
		return errors.New("checkout unavailable. Logs are still available")
	}
	catalog, err := project.Scan(ctx, root, false)
	if err != nil {
		return err
	}
	if len(catalog.Projects) != 1 || catalog.Projects[0].Path != root || catalog.Projects[0].Problem != "" {
		return errors.New("recorded project unavailable")
	}
	c.mu.Lock()
	if a.scope != s || a.scan != seq || c.run(id) == nil || c.run(id).Revision != rev {
		c.mu.Unlock()
		return errors.New("run or project changed. Select it again")
	}
	if s.Catalog.Root == "" {
		s.Catalog = catalog
	} else if _, ok := s.Project(root); !ok {
		s.Catalog.Projects = append(slices.Clone(s.Catalog.Projects), catalog.Projects[0])
	}
	c.generation++
	c.mu.Unlock()
	return a.Load(ctx, root)
}

func (s *Scope) Project(root string) (project.Project, bool) {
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
	if err := a.ready(); err != nil {
		c.mu.Unlock()
		return err
	}
	s := a.scope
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
	if a.scope != s || generation != a.scan || seq != a.loading[root] {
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

	a.clearInventory(root)
	if err == nil {
		a.checkInventory(runner, targets)
	}
	c.generation++
	return err
}

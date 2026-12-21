package core

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	tf "github.com/tedilabs/terrafin/internal/terraform"
)

// Request is generated once per user intent and reused only on delivery retry.
type Batch struct {
	Request       string
	Jobs          []tf.Job
	Confirmed     bool
	Retry         int
	RetryRevision uint64
	StateRead     int `json:",omitempty"`
}
type Choice struct {
	ID            int
	Revision      uint64
	Challenge     string
	WriterStopped bool
}
type Approval struct {
	Request   string
	Items     []Choice
	Confirmed bool
}

type Details struct {
	Body, Challenge string
	Revision        uint64
	Resources       []tf.Resource
	StateVersion    string
}

func (a *Client) Inspect(ctx context.Context, id int) (Details, error) {
	c := a.core
	c.mu.Lock()
	defer c.mu.Unlock()
	if a.scope == nil {
		return Details{}, errors.New("start a terminal first")
	}
	r := c.run(id)
	if !r.actionable(time.Now()) {
		return Details{}, errors.New("run details unavailable")
	}
	if v := c.reviews[id]; v != nil && time.Now().Before(v.Expires) {
		if r.plan != nil && v.Body == "" {
			record, revision := r.plan, r.Revision
			runner := tf.Runner{Data: c.dir, Env: a.env, Timeout: a.scope.Settings.LockTimeout}
			c.mu.Unlock()
			reopened, err := runner.Reopen(ctx, v, record)
			c.mu.Lock()
			r = c.run(id)
			if a.scope == nil || r == nil || r.Revision != revision || c.reviews[id] != v || !time.Now().Before(v.Expires) {
				return Details{}, errors.New("review changed. Inspect it again")
			}
			if err != nil {
				if errors.Is(err, tf.ErrPlanInvalid) {
					c.drop(id, Expired, err.Error(), time.Now())
				}
				return Details{}, err
			}
			v = reopened
			c.reviews[id] = v
		}
		a.seen[id] = r.Revision
		return Details{Body: v.Body, Challenge: v.Challenge, Revision: r.Revision}, nil
	}
	if read, ok := a.resources[id]; ok {
		return Details{Resources: read.Resources, StateVersion: read.Version, Revision: r.Revision}, nil
	}
	return Details{}, errors.New("details unavailable. Reload state or prepare a new plan")
}

// These concrete request types contain no credentials. Persist a digest
// so a transport retry cannot authorize a different selection.
func intent[T Batch | Approval](v T) string {
	b, _ := json.Marshal(v)
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

func (c *Core) submitted(request, digest string) ([]int, error) {
	var ids []int
	for _, r := range c.runs {
		if r.Request == request && r.Origin == nil {
			if r.Intent != digest {
				return nil, errors.New("request ID reused for a different action")
			}
			ids = append(ids, r.ID)
		}
	}
	return ids, nil
}

func (s *Scope) validate(j tf.Job, confirmed bool) error {
	t := j.Target
	p, ok := s.Project(t.Root)
	if !ok || p.Problem != "" {
		return errors.New("project unavailable. Rescan first")
	}
	if p.Candidate && !confirmed {
		return errors.New("confirm this directory is a root module")
	}
	for to, from := range j.MovedFrom {
		_, hasSource := slices.BinarySearch(j.Addresses, from)
		_, hasDestination := slices.BinarySearch(j.Addresses, to)
		if j.Action != tf.Destroy || !hasSource || !hasDestination || from == to {
			return errors.New("select both addresses of each moved instance")
		}
	}
	if j.Action.Project() {
		if t != (tf.Target{Root: p.Path}) || len(j.Addresses) != 0 || j.Destination != "" {
			return errors.New("invalid project action")
		}
		if j.Action != tf.Validate && !confirmed {
			return errors.New("confirm project changes first")
		}
		return nil
	}
	if t.Key == "" || t.Backend != p.Kind || !slices.Contains(s.Workspaces[t.Root], t) {
		return errors.New("workspace changed. Reload before running")
	}
	if t.Problem != "" {
		return errors.New(t.Problem)
	}
	if j.Action != tf.Move && j.Action != tf.Unlock && j.Destination != "" {
		return errors.New("unexpected destination")
	}
	switch j.Action {
	case tf.Unlock:
		if (t.Backend != "s3" && !t.Hosted()) || j.Destination == "" || len(j.Addresses) > 0 {
			return errors.New("one remote workspace and its lock ID are required")
		}
	case tf.State, tf.Refresh, tf.Delete:
		if len(j.Addresses) > 0 {
			return errors.New("unexpected resource selection")
		}
	case tf.Taint, tf.Untaint:
		if len(j.Addresses) != 1 {
			return errors.New("choose one managed instance")
		}
	case tf.Plan, tf.Destroy, tf.Move, tf.Forget, tf.Replace:
	default:
		return errors.New("invalid action. Apply a reviewed plan instead")
	}
	return nil
}

func (a *Client) Submit(ctx context.Context, b Batch) ([]int, error) {
	c := a.core
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := a.ready(); err != nil {
		return nil, err
	}
	s := a.scope
	if b.Request == "" || len(b.Jobs) == 0 {
		return nil, errors.New("select a target")
	}
	digest := intent(b)
	if prev, err := c.submitted(b.Request, digest); len(prev) > 0 || err != nil {
		return prev, err
	}
	if len(b.Jobs) > 1 && (!b.Confirmed || b.Jobs[0].Action.IsState()) {
		return nil, errors.New("confirm a valid batch first")
	}
	if b.Retry != 0 {
		old := c.run(b.Retry)
		if !old.actionable(time.Now()) || old.Revision != b.RetryRevision || old.Unresolved || len(b.Jobs) != 1 ||
			old.Status != Failed && old.Status != Canceled && old.Status != Interrupted || old.Job.Action == tf.Unlock {
			return nil, errors.New("cannot retry this run")
		}
		j := b.Jobs[0]
		if old.Job.Target != j.Target || old.Job.Action != j.Action || old.Job.Destination != j.Destination || !slices.Equal(old.Job.Addresses, j.Addresses) || !maps.Equal(old.Job.MovedFrom, j.MovedFrom) {
			return nil, errors.New("cannot retry this run")
		}
	}
	targets := map[string]bool{}
	var tasks []*task
	for _, j := range b.Jobs {
		if err := s.validate(j, b.Confirmed); err != nil {
			return nil, err
		}
		id := j.Target.Key
		if j.Action.Project() {
			id = j.Target.Root
		}
		if targets[id] || j.Action != b.Jobs[0].Action {
			return nil, errors.New("duplicate target or mixed actions")
		}
		targets[id] = true
		if err := c.allowed(j); err != nil {
			return nil, err
		}
		if j.Action == tf.Unlock || j.Action == tf.Delete {
			if !c.available(j) {
				return nil, errors.New("workspace or queue busy. Check running jobs")
			}
		}
		if j.Action.EditsInstance() {
			read, ok := a.resources[b.StateRead]
			if !ok || b.Retry != 0 || c.run(b.StateRead).Job.Target != j.Target {
				return nil, errors.New("reload state in this terminal and select the instance again")
			}
			var err error
			if j, err = read.Bind(j); err != nil {
				return nil, err
			}
		}
		j.SourceHash = ""
		j.Addresses = slices.Clone(j.Addresses)
		j.MovedFrom = maps.Clone(j.MovedFrom)
		tasks = append(tasks, &task{job: j, parent: b.Retry, stateRead: b.StateRead})
	}
	if action := tasks[0].job.Action; !action.IsState() && !action.Project() {
		// Hash once per root, outside the scheduler lock. Recheck ownership,
		// submission identity and the catalog after filesystem I/O.
		runner := tf.Runner{Data: c.dir, Env: a.env}
		c.mu.Unlock()
		err := pin(ctx, runner, tasks)
		c.mu.Lock()
		if err != nil {
			return nil, err
		}
		if err = a.ready(); err != nil {
			return nil, err
		}
		if a.scope != s {
			return nil, errors.New("project scope changed")
		}
		if prev, err := c.submitted(b.Request, digest); len(prev) > 0 || err != nil {
			return prev, err
		}
		if b.Retry != 0 {
			old := c.run(b.Retry)
			if !old.actionable(time.Now()) || old.Revision != b.RetryRevision {
				return nil, errors.New("retry target changed")
			}
		}
		for _, t := range tasks {
			if err = s.validate(t.job, b.Confirmed); err != nil {
				return nil, err
			}
			if err = c.allowed(t.job); err != nil {
				return nil, err
			}
		}
	}
	// Check under the scheduler lock after pinning. Two terminals may
	// have requested a retry while the same files were being read.
	if b.Retry != 0 {
		for i := len(c.runs) - 1; i >= 0 && c.runs[i].ID > b.Retry; i-- {
			r := &c.runs[i]
			if !r.NeedsAttention() {
				continue
			}
			for attempt := r; attempt != nil && attempt.Parent >= b.Retry; attempt = c.run(attempt.Parent) {
				if attempt.Parent == b.Retry {
					return nil, &Blocked{r.ID, fmt.Sprintf("Retry already in progress · #%d %s", r.ID, r.DisplayStatus())}
				}
			}
		}
	}
	return a.enqueue(b.Request, digest, tasks)
}

func pin(ctx context.Context, runner tf.Runner, tasks []*task) error {
	digests := map[string]string{}
	for _, t := range tasks {
		root := t.job.Target.Root
		if digests[root] == "" {
			digest, err := runner.InputDigest(ctx, root)
			if err != nil {
				return err
			}
			digests[root] = digest
		}
		t.job.SourceHash = digests[root]
	}
	return nil
}

func (a *Client) Approve(ctx context.Context, b Approval) ([]int, error) {
	c := a.core
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := a.ready(); err != nil {
		return nil, err
	}
	if b.Request == "" || !b.Confirmed || len(b.Items) == 0 {
		return nil, errors.New("confirm at least one reviewed plan")
	}
	digest := intent(b)
	if prev, err := c.submitted(b.Request, digest); len(prev) > 0 || err != nil {
		return prev, err
	}
	tasks, err := a.approvalTasks(b)
	if err != nil {
		return nil, err
	}
	reviews := make([]*tf.Review, len(tasks))
	for i, t := range tasks {
		reviews[i] = t.review
	}
	runner := c.makeExecutor(a.env, a.scope.Settings.LockTimeout, "")
	c.mu.Unlock()
	check := runner.CheckReviews(ctx, reviews)
	c.mu.Lock()

	// Credentials helpers and input checks may race another approval, a
	// rescan or a cancellation. Recheck the entire selection under the lock.
	if err = a.ready(); err != nil {
		return nil, err
	}
	if prev, err := c.submitted(b.Request, digest); len(prev) > 0 || err != nil {
		return prev, err
	}
	tasks, err = a.approvalTasks(b)
	if err != nil {
		return nil, err
	}
	if check != nil {
		var failed *tf.PlanCheckError
		if errors.As(check, &failed) {
			id := b.Items[failed.Index].ID
			return nil, &Blocked{id, fmt.Sprintf("Plan #%d · %s", id, failed)}
		}
		return nil, check
	}
	return a.enqueue(b.Request, digest, tasks)
}

func (a *Client) approvalTasks(b Approval) ([]*task, error) {
	c, s := a.core, a.scope
	seen := map[string]bool{}
	var tasks []*task
	for _, item := range b.Items {
		v := c.reviews[item.ID]
		r := c.run(item.ID)
		if r != nil && r.Status == Used {
			for _, child := range c.runs {
				if child.Commit && child.Parent == item.ID {
					return nil, &Blocked{child.ID, fmt.Sprintf("Plan #%d already approved. Enter to inspect %s #%d", item.ID, child.Action, child.ID)}
				}
			}
		}
		if v == nil || r == nil || !r.Open() || r.Revision != item.Revision || r.Status != Pending || !time.Now().Before(v.Expires) {
			return nil, errors.New("review no longer valid")
		}
		j := v.Job
		if len(tasks) > 0 && tasks[0].job.Action != j.Action || len(b.Items) > 1 && j.Action.IsState() {
			return nil, errors.New("cannot combine these approvals")
		}
		if a.seen[item.ID] == 0 || a.seen[item.ID] != item.Revision || item.Challenge != v.Challenge {
			return nil, fmt.Errorf("inspect and confirm #%d first", item.ID)
		}
		if j.Action == tf.Unlock && !item.WriterStopped {
			return nil, errors.New("verify the writer stopped and state is safe")
		}
		if err := s.validate(j, true); err != nil {
			return nil, err
		}
		if err := c.allowed(j); err != nil {
			return nil, err
		}
		if seen[j.Target.Key] || c.busy(j) {
			return nil, fmt.Errorf("%s is busy or selected twice", j.Target.Label())
		}
		if (j.Action == tf.Unlock || j.Action == tf.Delete) && !c.available(j) {
			return nil, errors.New("no free slot. Review again when idle")
		}
		seen[j.Target.Key] = true
		tasks = append(tasks, &task{job: j, parent: item.ID, review: v, challenge: item.Challenge})
	}
	return tasks, nil
}

func (a *Client) enqueue(request, digest string, tasks []*task) ([]int, error) {
	c, s := a.core, a.scope
	group := c.lastID + 1
	now := time.Now()
	ids := make([]int, len(tasks))
	changes := make([]Run, 0, len(tasks))
	events := make([]Event, len(tasks))

	for i, t := range tasks {
		id := group + i
		ids[i] = id
		t.run = id
		t.owner = a
		run := Run{ID: id, Group: group, Parent: t.parent, Request: request, Intent: digest, Job: t.job, Action: t.job.Action, Status: Queued, Submitted: now, ArchiveAfter: s.Settings.ArchiveAfter, RetentionDays: s.Settings.RetentionDays}
		t.executor = c.makeExecutor(a.env, s.Settings.LockTimeout, run.slot())
		if t.review != nil {
			run.Commit = true
			if !run.Action.IsState() {
				run.Action = tf.Apply
			}
			r := *c.run(t.parent)
			r.Status = Used
			r.Result = fmt.Sprintf("Approved for %s #%d", run.Action, id)
			r.settle(now)
			changes = append(changes, r)
		}
		changes = append(changes, run)

		line := "Queued " + string(run.Action) + " · " + t.job.Target.Label()
		if run.Commit {
			line = fmt.Sprintf("Confirmed #%d · %s", t.parent, t.job.Target.Location)
		}
		if len(t.job.Addresses) > 0 {
			line += " · " + strings.Join(t.job.Addresses, ", ")
			if t.job.Action == tf.Move {
				line += " → " + t.job.Destination
			}
		}
		events[i] = Event{Run: id, Time: now, Line: line}
	}
	if err := c.save(changes, events...); err != nil {
		return nil, err
	}
	for _, t := range tasks {
		if t.review != nil {
			delete(c.reviews, t.parent)
			c.forget(t.parent)
		}
	}
	c.tasks = append(c.tasks, tasks...)
	c.schedule()
	return ids, nil
}

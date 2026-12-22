package core

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	tf "github.com/tedilabs/terrafin/internal/terraform"
)

type task struct {
	run       int
	owner     *Client
	executor  executor
	job       tf.Job
	parent    int
	stateRead int
	review    *tf.Review
	challenge string
	cancel    context.CancelFunc
}

func conflicts(a, b tf.Job) bool {
	exclusive := a.Action.Project() || b.Action.Project() || a.Action == tf.Delete || b.Action == tf.Delete
	return (exclusive && a.Target.Root == b.Target.Root) || (a.Target.Key != "" && a.Target.Key == b.Target.Key)
}

func (c *Core) busy(j tf.Job) bool {
	return slices.ContainsFunc(c.tasks, func(t *task) bool { return conflicts(j, t.job) })
}

func (c *Core) available(j tf.Job) bool {
	if c.busy(j) {
		return false
	}
	n := 0
	for _, t := range c.tasks {
		if t.cancel != nil {
			n++
		}
	}
	return n < c.limit
}

// Blocked carries the exact run to inspect across project boundaries.
type Blocked struct {
	ID      int
	Message string
}

func (b *Blocked) Error() string { return b.Message }

func (c *Core) allowed(j tf.Job) error {
	if j.Action == tf.State || j.Action == tf.Unlock {
		return nil
	}
	for _, r := range c.runs {
		if r.Unresolved && conflicts(j, r.Job) {
			return &Blocked{r.ID, fmt.Sprintf("%s blocked for %s. Enter to inspect %s #%d", j.Action, j.Target.Label(), r.Action, r.ID)}
		}
	}
	return nil
}

// Called with the core lock. A queued request reserves order only against
// earlier jobs on the same state or project. Unrelated work can pass it.
func (c *Core) schedule() {
	running := 0
	for _, t := range c.tasks {
		if t.cancel != nil {
			running++
		}
	}
	for i := 0; i < len(c.tasks) && c.failure == nil; i++ {
		t := c.tasks[i]
		if t.cancel != nil || running >= c.limit {
			continue
		}
		if slices.ContainsFunc(c.tasks[:i], func(older *task) bool { return conflicts(t.job, older.job) }) {
			continue
		}
		r := c.run(t.run)
		if err := c.allowed(t.job); err != nil {
			c.cancelQueued(i, err.Error())
			i--
			continue
		}
		if t.review != nil || t.job.Action.Project() && t.job.Action != tf.Validate {
			c.invalidate(t.job)
			if c.failure != nil {
				break
			}
		}
		start := *r
		start.Status = Running
		start.Started = time.Now()
		if c.save([]Run{start}, Event{Run: r.ID, Time: start.Started, Line: "Started"}) != nil {
			break
		}
		ctx, cancel := context.WithCancel(context.Background())
		t.cancel = cancel
		running++
		go c.execute(ctx, t)
	}
	c.drainOnFailure()
}

// A failed journal can no longer authorize new work. Finish children already
// running, discard unusable approvals and let a detached core exit normally.
func (c *Core) drainOnFailure() {
	if c.failure == nil {
		return
	}
	for i := len(c.tasks) - 1; i >= 0; i-- {
		if c.tasks[i].cancel == nil {
			c.cancelQueued(i, "Canceled before starting because history is unavailable")
		}
	}
	for k := range c.reviews {
		c.drop(k, Stale, "Review discarded because history is unavailable", time.Now())
	}
}

func (c *Core) execute(ctx context.Context, t *task) {
	var lastLine string
	record := func(line string, resource *tf.ResourceEvent) {
		c.mu.Lock()
		defer c.mu.Unlock()
		lastLine = line
		_ = c.fail(insertEvent(c.history, Event{Run: t.run, Time: time.Now(), Line: line, Resource: resource}))
	}
	log := func(line string) { record(line, nil) }
	executor := t.executor
	if runner, ok := executor.(tf.Runner); ok {
		runner.OnResource = func(e tf.ResourceEvent) { record(e.Line(), &e) }
		runner.OnOutput = func(line tf.OutputLine) { c.output.add(t.run, line) }
		executor = runner
	}
	var out tf.Outcome
	var err error
	if t.review != nil {
		out, err = executor.Commit(ctx, t.review, t.challenge, log)
	} else {
		out, err = executor.Prepare(ctx, t.job, log)
	}
	c.output.finish(t.run, time.Now())
	c.mu.Lock()
	defer c.mu.Unlock()
	t.cancel()
	r := c.run(t.run)
	r.Ended = time.Now()
	r.Counts, r.Backup, r.Recovery = out.Counts, out.Backup, out.Recovery
	switch {
	case out.Recovery != "":
		r.Status = Failed
		r.Unresolved = true
		r.Result = "State recovery required · " + out.Recovery
	case errors.Is(err, context.Canceled):
		r.Status = Canceled
		r.Result = "Canceled · check state before retrying"
		if r.Commit {
			r.Unresolved = true
		}
	case err != nil:
		r.Status = Failed
		if errors.Is(err, tf.ErrStateSelection) {
			delete(t.owner.resources, t.stateRead)
		}
		r.Unresolved = errors.Is(err, tf.ErrUnlockUncertain)
		r.ReloadInputs = errors.Is(err, tf.ErrWorkspaceFileChanged)
		var conflict *tf.LockError
		if r.Job.Target.Backend == "s3" && r.Job.Action != tf.Unlock && errors.As(err, &conflict) {
			r.LockID = conflict.ID
		}
		r.Result = err.Error()
	case out.Review != nil:
		if r.Status == Canceling {
			out.CleanupErr = out.Review.Discard()
			r.Status = Canceled
			r.Result = "Review discarded"
		} else {
			r.Status = Pending
			r.Expires = out.Review.Expires
			r.plan = out.Review.Record()
			c.reviews[t.run] = out.Review
			r.Result = "Ready for review"
		}
	case out.Clean:
		r.Status = Clean
		r.Result = "No changes"
	default:
		r.Status = Succeeded
		r.Result = "Succeeded"
		if t.job.Action == tf.State {
			if c.clients[t.owner] {
				t.owner.resources[t.run] = out.StateRead
			}
			r.Result = fmt.Sprintf("Read %d resource", len(out.Resources))
			if len(out.Resources) != 1 {
				r.Result += "s"
			}
			r.StateCache = out.StateCache
			if out.StateCache != "" {
				r.Result += " · " + out.StateCache
			}
		}
		if t.review != nil && t.job.Action == tf.Delete {
			for client := range c.clients {
				if client.scope == nil {
					continue
				}
				for root, targets := range client.scope.Workspaces {
					if slices.ContainsFunc(targets, func(target tf.Target) bool { return target.Key == t.job.Target.Key }) {
						delete(client.scope.Workspaces, root)
						client.clearInventory(root)
					}
				}
			}
		}
	}
	if t.review != nil && t.job.Action != tf.Unlock || t.job.Action == tf.State && err == nil && out.StateCache != "verified cache" {
		c.recheckInventory(t.job.Target.Key)
	}
	r.noteCleanup(out.CleanupErr)
	r.settle(r.Ended)
	// Streaming diagnostics may already have recorded the final error.
	if r.Result == lastLine && out.RunGraph == nil {
		_ = c.save([]Run{*r})
	} else {
		_ = c.save([]Run{*r}, Event{Run: r.ID, Time: r.Ended, Line: r.Result, graph: out.RunGraph})
	}
	i := slices.Index(c.tasks, t)
	c.tasks = slices.Delete(c.tasks, i, i+1)
	c.schedule()
}

func (c *Core) invalidate(j tf.Job) {
	for k, v := range c.reviews {
		if conflicts(j, v.Job) {
			c.drop(k, Stale, "Invalidated by a new write. Review again", time.Now())
		}
	}
	for a := range c.clients {
		for id := range a.resources {
			if conflicts(j, c.run(id).Job) {
				delete(a.resources, id)
			}
		}
	}
}

// A successful apply stays successful even if private files need manual removal.
func (r *Run) noteCleanup(err error) {
	if err != nil {
		r.Result += " · " + err.Error()
	}
}

func (c *Core) drop(id int, status Status, line string, now time.Time) {
	r := c.run(id)
	r.Status = status
	r.Result = line
	r.settle(now)
	r.noteCleanup(c.reviews[id].Discard())
	_ = c.save([]Run{*r}, Event{Run: id, Time: now, Line: r.Result})
	delete(c.reviews, id)
	c.forget(id)
}

func (c *Core) cancelQueued(i int, reason string) {
	t := c.tasks[i]
	r := c.run(t.run)
	r.Status, r.Result, r.Ended = Canceled, reason, time.Now()
	r.settle(r.Ended)
	if t.review != nil {
		r.noteCleanup(t.review.Discard())
	}
	_ = c.save([]Run{*r}, Event{Run: r.ID, Time: r.Ended, Line: r.Result})
	c.tasks = slices.Delete(c.tasks, i, i+1)
}

func (a *Client) Cancel(id int, expected Status, revision uint64) error {
	c := a.core
	c.mu.Lock()
	defer c.mu.Unlock()
	// Cancellation remains possible even if history storage is unavailable.
	if a.scope == nil {
		return errors.New("start a terminal first")
	}
	if r := c.run(id); r == nil || r.Revision != revision || !r.Open() || r.Status != expected {
		return fmt.Errorf("run #%d changed. Check its status and confirm again", id)
	}
	if _, ok := c.reviews[id]; ok {
		c.drop(id, Canceled, "Review discarded", time.Now())
		return c.failure
	}
	for i, t := range c.tasks {
		if t.run != id {
			continue
		}
		if t.cancel == nil {
			c.cancelQueued(i, "Canceled before starting")
			c.schedule()
		} else if r := c.run(id); r.Status == Running {
			r.Status = Canceling
			t.cancel()
			_ = c.save([]Run{*r}, Event{Run: id, Time: time.Now(), Line: "Cancellation requested · waiting for Terraform"})
		}
		return c.failure
	}
	return errors.New("run already finished")
}

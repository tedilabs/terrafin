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
	key
	executor  executor
	job       tf.Job
	parent    int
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

func (c *Core) available(s *Session, j tf.Job) bool {
	if c.busy(j) {
		return false
	}
	n := 0
	for _, t := range c.tasks {
		if t.session == s.ID && t.cancel != nil {
			n++
		}
	}
	return n < s.Settings.MaxParallel
}

func (c *Core) allowed(j tf.Job) error {
	if j.Action == tf.State || j.Action == tf.Unlock {
		return nil
	}
	for _, session := range c.sessions {
		for _, r := range session.Runs {
			if r.Unresolved && conflicts(j, r.Job) {
				return fmt.Errorf("check interrupted work in session %.8s run #%d first", session.ID, r.ID)
			}
		}
	}
	return nil
}

// Called with the core lock. A queued request reserves order only against
// earlier jobs on the same state or project. Unrelated work can pass it.
func (c *Core) schedule() {
	running := map[string]int{}
	for _, t := range c.tasks {
		if t.cancel != nil {
			running[t.session]++
		}
	}
	for i := 0; i < len(c.tasks) && c.failure == nil; i++ {
		t := c.tasks[i]
		s := c.sessions[t.session]
		if t.cancel != nil || running[s.ID] >= s.Settings.MaxParallel {
			continue
		}
		if slices.ContainsFunc(c.tasks[:i], func(older *task) bool { return conflicts(t.job, older.job) }) {
			continue
		}
		r := s.Run(t.run)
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
		s.Updated = start.Started
		if c.save(s, []Run{start}, Event{Run: r.ID, Time: start.Started, Line: "Started"}) != nil {
			break
		}
		*r = start
		ctx, cancel := context.WithCancel(context.Background())
		t.cancel = cancel
		running[s.ID]++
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
		c.drop(k, Stale, "Review discarded because history is unavailable")
	}
}

func (c *Core) execute(ctx context.Context, t *task) {
	var lastLine string
	log := func(line string) {
		c.mu.Lock()
		defer c.mu.Unlock()
		lastLine = line
		_ = c.fail(insertEvent(c.history, t.session, Event{Run: t.run, Time: time.Now(), Line: line}))
	}
	var out tf.Outcome
	var err error
	if t.review != nil {
		out, err = t.executor.Commit(ctx, t.review, t.challenge, log)
	} else {
		out, err = t.executor.Prepare(ctx, t.job, log)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	t.cancel()
	s := c.sessions[t.session]
	r := s.Run(t.run)
	r.Ended = time.Now()
	r.Counts, r.Backup, r.Recovery = out.Counts, out.Backup, out.Recovery
	s.Updated = r.Ended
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
			c.reviews[t.key] = out.Review
			r.Result = "Ready for review"
		}
	case out.Clean:
		r.Status = Clean
		r.Result = "No changes"
	default:
		r.Status = Succeeded
		r.Result = "Succeeded"
		if t.job.Action == tf.State {
			c.resources[t.key] = out.Resources
			c.forgetResources(s)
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
			for _, session := range c.sessions {
				for root, targets := range session.Workspaces {
					if slices.ContainsFunc(targets, func(target tf.Target) bool { return target.Key == t.job.Target.Key }) {
						delete(session.Workspaces, root)
						for client := range c.clients {
							if client.session == session {
								client.clearInventory(root)
							}
						}
						_ = c.save(session, nil)
					}
				}
			}
		}
	}
	if t.review != nil && t.job.Action != tf.Unlock || t.job.Action == tf.State && err == nil && out.StateCache != "verified cache" {
		c.recheckInventory(t.job.Target.Key)
	}
	r.noteCleanup(out.CleanupErr)
	// Streaming diagnostics may already have recorded the final error.
	if r.Result == lastLine {
		_ = c.save(s, []Run{*r})
	} else {
		_ = c.save(s, []Run{*r}, Event{Run: r.ID, Time: r.Ended, Line: r.Result})
	}
	i := slices.Index(c.tasks, t)
	c.tasks = slices.Delete(c.tasks, i, i+1)
	c.schedule()
}

func (c *Core) invalidate(j tf.Job) {
	for k, v := range c.reviews {
		if conflicts(j, v.Job) {
			c.drop(k, Stale, "Invalidated by a new write. Review again")
		}
	}
	for k := range c.resources {
		if conflicts(j, c.sessions[k.session].Run(k.run).Job) {
			delete(c.resources, k)
		}
	}
}

// A successful apply stays successful even if private files need manual removal.
func (r *Run) noteCleanup(err error) {
	if err != nil {
		r.Result += " · " + err.Error()
	}
}

func (c *Core) drop(k key, status Status, line string) {
	s := c.sessions[k.session]
	r := s.Run(k.run)
	r.Status = status
	r.Result = line
	r.noteCleanup(c.reviews[k].Discard())
	_ = c.save(s, []Run{*r}, Event{Run: r.ID, Time: time.Now(), Line: r.Result})
	delete(c.reviews, k)
}

func (c *Core) cancelQueued(i int, reason string) {
	t := c.tasks[i]
	s := c.sessions[t.session]
	r := s.Run(t.run)
	r.Status, r.Result, r.Ended = Canceled, reason, time.Now()
	s.Updated = r.Ended
	if t.review != nil {
		r.noteCleanup(t.review.Discard())
	}
	_ = c.save(s, []Run{*r}, Event{Run: r.ID, Time: r.Ended, Line: r.Result})
	c.tasks = slices.Delete(c.tasks, i, i+1)
}

func (a *Client) Cancel(id int, expected Status) error {
	c := a.core
	c.mu.Lock()
	defer c.mu.Unlock()
	// Cancellation remains possible even if history storage is unavailable.
	if a.session == nil || a.readOnly {
		return errors.New("session control required")
	}
	s := a.session
	k := key{s.ID, id}
	// Older clients omit the status. New confirmations cover exactly one
	// operation: remove a queue entry, interrupt a process or discard a review.
	if r := s.Run(id); expected != "" && (r == nil || r.Status != expected) {
		return fmt.Errorf("run #%d changed. Check its status and confirm again", id)
	}
	if _, ok := c.reviews[k]; ok {
		c.drop(k, Canceled, "Review discarded")
		return c.failure
	}
	for i, t := range c.tasks {
		if t.key != k {
			continue
		}
		if t.cancel == nil {
			c.cancelQueued(i, "Canceled before starting")
			c.schedule()
		} else if r := s.Run(id); r.Status == Running {
			r.Status = Canceling
			t.cancel()
			_ = c.save(s, []Run{*r}, Event{Run: id, Time: time.Now(), Line: "Cancellation requested · waiting for Terraform"})
		}
		return c.failure
	}
	return errors.New("run already finished")
}

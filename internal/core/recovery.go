package core

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	tf "github.com/tedilabs/terrafin/internal/terraform"
)

func (r Run) slot() string {
	if r.Origin != nil {
		return fmt.Sprintf("%s-%d", r.Origin.Session, r.Origin.ID)
	}
	return fmt.Sprintf("run-%d", r.ID)
}

// Jobs lose their execution context with the daemon. A surviving child may
// still own a lock, so retain uncertain directories and never replay a write.
func (c *Core) restore() {
	now := time.Now()

	for i := range c.runs {
		r := &c.runs[i]
		slot := r.slot()
		if r.Commit {
			parent := c.run(r.Parent)
			if parent == nil {
				_ = c.fail(errors.New("missing parent plan"))
				return
			}
			slot = parent.slot()
		}
		if !filepath.IsLocal(slot) || filepath.Base(slot) != slot {
			_ = c.fail(errors.New("invalid run path"))
			return
		}
		path := filepath.Join(c.dir, "work", slot)
		alreadyInterrupted := r.Status == Interrupted
		switch r.Status {
		case Queued, Pending:
			if r.Status == Pending {
				if !r.Commit && r.Open() && r.Action == r.Job.Action && now.Before(r.Expires) &&
					checkOwner(path, os.ModeDir|0700) == nil {
					if v := r.plan.Restore(path, r.Job, r.Counts, r.Expires); v != nil {
						c.reviews[r.ID] = v
						continue
					}
				}
				r.Status, r.Result = Expired, "Review expired on daemon restart"
			} else {
				r.Status, r.Result = Canceled, "Queued run canceled on daemon restart"
			}
			if err := os.RemoveAll(path); err != nil {
				_ = c.fail(err)
			}
		case Running, Canceling, Interrupted:
			// Older daemons blocked even read-only inspections. Repair only
			// those records, without acknowledging or replaying a write.
			if alreadyInterrupted && !r.Unresolved {
				continue
			}
			inspection := r.interruptedInspection(path)
			if alreadyInterrupted && !inspection {
				continue
			}
			r.Status, r.Unresolved = Interrupted, !inspection
			r.Result = "Daemon stopped during execution. Verify Terraform processes, state and locks"
			if inspection {
				r.Result = "State inspection interrupted. Read state again for current details"
			}
			if _, err := os.Lstat(path); err == nil && r.Recovery == "" {
				r.Recovery = path
			}
		default:
			continue
		}
		// A pending review stopped executing before the restart.
		if r.Ended.IsZero() {
			r.Ended = now
		}

		r.settle(now)
		_ = c.save([]Run{*r}, Event{Run: r.ID, Time: now, Line: r.Result})
	}
}

// A work directory alone is not a failed upload. Preserve the block if
// the journal or the staged tree contains evidence of a possible write.
func (r *Run) interruptedInspection(path string) bool {
	if r.Commit || r.Action != tf.State || r.Job.Action != tf.State {
		return false
	}
	if r.Backup != "" || r.Recovery != "" && r.Recovery != path {
		return false
	}
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return true
	}
	if err != nil || !info.IsDir() {
		return false
	}
	return filepath.WalkDir(path, func(_ string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.Name() == "errored.tfstate" {
			return errors.New("possible failed state upload")
		}
		return nil
	}) == nil
}

// An acknowledgement records a human reconciliation. It never modifies the
// backend, removes a recovery file, or launches another Terraform operation.
func (a *Client) Resolve(id int, revision uint64, confirmation string) error {
	c := a.core
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := a.ready(); err != nil {
		return err
	}
	r := c.run(id)
	if r == nil || r.Revision != revision || !r.Open() || !r.Unresolved || confirmation != fmt.Sprintf("checked %d", id) {
		return errors.New("verify processes, locks and state first")
	}
	if c.busy(r.Job) {
		return errors.New("wait for the active job")
	}
	c.invalidate(r.Job)
	r.Unresolved = false
	now := time.Now()
	r.settle(now)
	return c.save([]Run{*r}, Event{Run: id, Time: now, Line: "Operator verified processes, locks and state"})
}

func (c *Core) Tick(now time.Time) {
	c.output.expire(now)
	c.mu.Lock()
	defer c.mu.Unlock()
	for id, v := range c.reviews {
		if !now.Before(v.Expires) {
			c.drop(id, Expired, "Review expired. Prepare it again", v.Expires)
		}
	}
	if c.failure == nil {
		c.archive(now)
	}
	if c.failure != nil {
		c.drainOnFailure()
		return
	}
	ids := expiredRuns(c.runs, now)
	if len(ids) == 0 || c.fail(c.history.remove(ids)) != nil {
		return
	}
	c.runs = slices.DeleteFunc(c.runs, func(r Run) bool {
		_, drop := slices.BinarySearch(ids, r.ID)
		if drop {
			c.output.remove(r.ID)
			c.forget(r.ID)
		}
		return drop
	})
	c.generation++
}

func (c *Core) forget(id int) {
	for a := range c.clients {
		delete(a.resources, id)
		delete(a.seen, id)
	}
}

func (c *Core) archive(now time.Time) {
	var changes []Run
	for _, r := range c.runs {
		if !r.Open() {
			continue
		}
		due := r.ArchiveDue()
		if !due.IsZero() && !now.Before(due) {
			r.Archived = due.UTC()
			changes = append(changes, r)
		}
	}
	if len(changes) == 0 || c.save(changes) != nil {
		return
	}
	for _, r := range changes {
		c.forget(r.ID)
	}
}

func (r Run) pastRetention(now time.Time) bool {
	return !r.NeedsAttention() && !r.Settled.IsZero() && !r.RetainFrom.IsZero() && r.RetentionDays > 0 && int(now.Sub(r.RetainFrom)/(24*time.Hour)) >= r.RetentionDays
}

// Protect an entire linked history while any group member, retry or apply
// is still live or retained. An apply group can span several plan groups.
func expiredRuns(runs []Run, now time.Time) []int {
	if !slices.ContainsFunc(runs, func(r Run) bool { return r.pastRetention(now) }) {
		return nil
	}
	links := map[int][]int{}
	keep := map[int]bool{}
	var queue []int
	for _, r := range runs {
		for _, id := range []int{r.Group, r.Parent} {
			if id > 0 && id != r.ID {
				links[id] = append(links[id], r.ID)
				links[r.ID] = append(links[r.ID], id)
			}
		}
		if !r.pastRetention(now) {
			keep[r.ID] = true
			queue = append(queue, r.ID)
		}
	}
	for i := 0; i < len(queue); i++ {
		for _, id := range links[queue[i]] {
			if !keep[id] {
				keep[id] = true
				queue = append(queue, id)
			}
		}
	}
	var ids []int
	for _, r := range runs {
		if !keep[r.ID] {
			ids = append(ids, r.ID)
		}
	}
	return ids
}

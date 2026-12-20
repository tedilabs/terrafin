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

// Jobs lose their execution context with the daemon. A surviving child may
// still own a lock, so retain uncertain directories and never replay a write.
func (c *Core) restore() {
	now := time.Now()
	for _, s := range c.sessions {
		for i := range s.Runs {
			r := &s.Runs[i]
			parent := r.ID
			if r.Commit {
				parent = r.Parent
			}
			slot := (key{s.ID, parent}).slot()
			if !filepath.IsLocal(slot) || filepath.Base(slot) != slot {
				_ = c.fail(errors.New("invalid session path"))
				return
			}
			path := filepath.Join(c.dir, "work", slot)
			alreadyInterrupted := r.Status == Interrupted
			switch r.Status {
			case Queued, Pending:
				if r.Status == Pending {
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
			if !alreadyInterrupted {
				s.Updated = now
			}
			_ = c.save(s, []Run{*r}, Event{Run: r.ID, Time: now, Line: r.Result})
		}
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
func (a *Client) Resolve(id int, confirmation string) error {
	c := a.core
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := a.control(); err != nil {
		return err
	}
	s := a.session
	r := s.Run(id)
	if r == nil || !r.Unresolved || confirmation != fmt.Sprintf("checked %d", id) {
		return errors.New("verify processes, locks and state first")
	}
	if c.busy(r.Job) {
		return errors.New("wait for the active job")
	}
	c.invalidate(r.Job)
	r.Unresolved = false
	s.Updated = time.Now()
	return c.save(s, []Run{*r}, Event{Run: id, Time: s.Updated, Line: "Operator verified processes, locks and state"})
}

func (c *Core) Tick(now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, v := range c.reviews {
		if !now.Before(v.Expires) {
			c.drop(k, Expired, "Review expired. Prepare it again")
		}
	}
	if c.failure != nil {
		c.drainOnFailure()
		return
	}
	protected := map[string]bool{}
	for a := range c.clients {
		if a.session != nil {
			protected[a.session.ID] = true
		}
	}
	for id, s := range c.sessions {
		if protected[id] || int(now.Sub(s.Updated).Hours()/24) < s.Settings.RetentionDays {
			continue
		}
		if slices.ContainsFunc(s.Runs, func(r Run) bool { return r.Status.Active() || r.Status == Pending || r.Unresolved }) {
			continue
		}
		if c.fail(c.history.remove(id)) != nil {
			return
		}
		delete(c.sessions, id)
		for k := range c.resources {
			if k.session == id {
				delete(c.resources, k)
			}
		}
	}
}

func (c *Core) forgetResources(s *Session) {
	for client := range c.clients {
		if client.session == s {
			return
		}
	}
	for k := range c.resources {
		if k.session == s.ID {
			delete(c.resources, k)
		}
	}
}

// Package core owns the shared run history and the lifecycle of Terraform jobs.
package core

import (
	"bytes"
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/tedilabs/terrafin/internal/config"
	"github.com/tedilabs/terrafin/internal/project"
	tf "github.com/tedilabs/terrafin/internal/terraform"
)

// Scope belongs to one connection. Neither the catalog nor its credentials
// can be restored from another terminal's history.
type Scope struct {
	All        bool
	Settings   config.Settings
	Catalog    project.Catalog
	Workspaces map[string][]tf.Target
}

type Status string

const (
	Queued      Status = "queued"
	Running     Status = "running"
	Canceling   Status = "canceling"
	Canceled    Status = "canceled"
	Failed      Status = "failed"
	Succeeded   Status = "succeeded"
	Clean       Status = "clean"
	Pending     Status = "review"
	Used        Status = "used"
	Expired     Status = "expired"
	Stale       Status = "stale"
	Interrupted Status = "interrupted"
)

func (s Status) Active() bool { return s == Queued || s == Running || s == Canceling }

type Run struct {
	ID, Group, Parent                  int
	Request, Intent                    string
	Revision                           uint64
	Origin                             *Origin `json:",omitempty"`
	ArchiveAfter                       time.Duration
	RetentionDays                      int
	RetainFrom, Settled, Archived      time.Time
	Job                                tf.Job
	Action                             tf.Action
	Status                             Status
	Submitted, Started, Ended, Expires time.Time
	Counts                             tf.Counts
	StateCache                         string `json:",omitempty"`
	Result, Backup, Recovery           string
	Unresolved, Commit                 bool
	ReloadInputs                       bool   `json:",omitempty"`
	LockID                             string `json:",omitempty"`
	plan                               *tf.PlanRecord
}

// Origin preserves the identifiers used in pre-upgrade logs and work paths.
type Origin struct {
	Session   string
	ID, Group int
}

func (r Run) Open() bool { return r.Archived.IsZero() }

func (r Run) HasRunGraph() bool {
	switch r.Action {
	case tf.Plan, tf.Destroy, tf.Refresh, tf.Replace, tf.Apply:
		return true
	}
	return false
}

// A stale client can act between the archive deadline and the next tick.
func (r *Run) actionable(now time.Time) bool {
	if r == nil || !r.Open() {
		return false
	}
	due := r.ArchiveDue()
	return due.IsZero() || now.Before(due)
}

func (r Run) NeedsAttention() bool { return r.Status.Active() || r.Status == Pending || r.Unresolved }

func (r *Run) settle(now time.Time) {
	if r.Status != Pending {
		r.plan = nil
	}
	if r.NeedsAttention() || !r.Settled.IsZero() {
		return
	}
	r.Settled = now.UTC()
	if r.RetainFrom.IsZero() {
		r.RetainFrom = r.Settled
	}
}

func (r Run) ArchiveDue() time.Time {
	if r.ArchiveAfter <= 0 || r.Settled.IsZero() || r.NeedsAttention() {
		return time.Time{}
	}
	return r.Settled.Add(r.ArchiveAfter)
}

func (r *Run) DisplayStatus() string {
	if r.Unresolved {
		return "check"
	}
	return string(r.Status)
}

func (r *Run) Matches(query string) bool {
	return RunMatcher(query)(r)
}

// RunMatcher folds the query once for the whole table or archive search.
func RunMatcher(query string) func(*Run) bool {
	query = strings.ToLower(query)
	return func(r *Run) bool { return r.matches(query) }
}

func (r *Run) matches(needle string) bool {
	if needle == "" {
		return true
	}
	// Build one literal search string so queries can cross field boundaries.
	// Short labels fit on the stack. Longer paths grow as needed.
	t := &r.Job.Target
	var buf [128]byte
	label := append(buf[:0], strings.ToLower(t.Root)...)
	if t.Workspace != "" {
		label = append(label, '/')
		label = append(label, strings.ToLower(t.Workspace)...)
	}
	label = append(label, ' ')
	label = append(label, strings.ToLower(r.DisplayStatus())...)
	label = append(label, ' ')
	label = append(label, strings.ToLower(string(r.Action))...)
	label = append(label, ' ', '#')
	label = strconv.AppendInt(label, int64(r.ID), 10)
	label = append(label, ' ', 'g')
	label = strconv.AppendInt(label, int64(r.Group), 10)
	return bytes.Contains(label, []byte(needle))
}

// Use the same ordering for archived pages and the live table.
func CompareRuns(a, b *Run, column rune, descending bool) int {
	var order int
	switch column {
	case 'G':
		order = cmp.Compare(a.Group, b.Group)
	case 'T':
		order = cmp.Compare(a.Job.Target.Label(), b.Job.Target.Label())
	case 'A':
		order = cmp.Compare(a.Action, b.Action)
	case 'S':
		order = cmp.Compare(a.DisplayStatus(), b.DisplayStatus())
	}
	if order == 0 {
		order = cmp.Compare(a.ID, b.ID)
	}
	if descending {
		return -order
	}
	return order
}

type ApplyLink struct {
	ID     int
	Status string
}

// RunLinks keeps the reviewed plan separate from its apply. A later
// approval can supersede a sibling retry invalidated by that very write.
func RunLinks(runs []Run) (map[int]int, map[int]ApplyLink) {
	retries := map[int]int{}
	applies := map[int]ApplyLink{}
	for i := len(runs) - 1; i >= 0; i-- {
		r := &runs[i]
		if r.Parent == 0 {
			continue
		}
		if r.Commit {
			if r.Action == tf.Apply {
				applies[r.Parent] = ApplyLink{r.ID, r.DisplayStatus()}
			}
			continue
		}
		next, previous := max(r.ID, retries[r.ID]), retries[r.Parent]
		if max(next, applies[next].ID) > max(previous, applies[previous].ID) {
			retries[r.Parent] = next
		}
	}
	return retries, applies
}

// IDs survive retention gaps and filtered snapshots.
func findRun(runs []Run, id int) *Run {
	i, found := slices.BinarySearchFunc(runs, id, func(r Run, n int) int { return cmp.Compare(r.ID, n) })
	if !found || id <= 0 {
		return nil
	}
	return &runs[i]
}

type Event struct {
	Sequence int64
	Run      int
	Time     time.Time
	Line     string
	Resource *tf.ResourceEvent
	graph    *tf.RunGraph
}

// Package core owns the shared run history and the lifecycle of Terraform jobs.
package core

import (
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
}

// Origin preserves the identifiers used in pre-upgrade logs and work paths.
type Origin struct {
	Session   string
	ID, Group int
}

func (r Run) Open() bool { return r.Archived.IsZero() }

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
	if query == "" {
		return true
	}
	t := r.Job.Target
	path := t.Root
	if t.Workspace != "" {
		path += "/" + t.Workspace
	}
	label := path + " " + r.DisplayStatus() + " " + string(r.Action) + " #" + strconv.Itoa(r.ID) + " g" + strconv.Itoa(r.Group)
	return strings.Contains(strings.ToLower(label), strings.ToLower(query))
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

// RetryLinks resolves the newest attempt across groups and archive pages.
// An apply consumes a review, so it is never a retry of its parent plan.
func RetryLinks(runs []Run) map[int]int {
	links := map[int]int{}
	for i := len(runs) - 1; i >= 0; i-- {
		r := &runs[i]
		if r.Parent > 0 && !r.Commit {
			links[r.Parent] = max(links[r.Parent], r.ID, links[r.ID])
		}
	}
	return links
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
}

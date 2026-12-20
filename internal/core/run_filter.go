package core

import (
	"time"

	tf "github.com/tedilabs/terrafin/internal/terraform"
)

// RunFilter is shared by the live table and the archive query. An empty
// status or action group imposes no restriction.
type RunFilter struct {
	Active, Review, Issues bool
	Plan, Apply, Destroy   bool
	Window                 time.Duration
}

func (f RunFilter) Matches(r *Run, now time.Time) bool {
	return f.Reveal(r, now) == f
}

// Reveal clears only dimensions that would hide a linked attempt.
func (f RunFilter) Reveal(r *Run, now time.Time) RunFilter {
	if !(f.Active && r.Status.Active() || f.Review && r.Status == Pending ||
		f.Issues && (r.Unresolved || r.Status == Failed)) {
		f.Active, f.Review, f.Issues = false, false, false
	}
	if !(f.Plan && r.Action == tf.Plan || f.Apply && r.Action == tf.Apply || f.Destroy && r.Action == tf.Destroy) {
		f.Plan, f.Apply, f.Destroy = false, false, false
	}
	// A job in the queue or executing is active now. A pending review
	// keeps its finish time until the operator acts on it.
	if f.Window > 0 && !r.Status.Active() && !r.lastActivity().Add(f.Window).After(now) {
		f.Window = 0
	}
	return f
}

func (r *Run) lastActivity() time.Time {
	// Approving, discarding or resolving a review can happen well after
	// Terraform exits. Automatic archival is not operator activity.
	if !r.Settled.IsZero() {
		return r.Settled
	}
	if !r.Ended.IsZero() {
		return r.Ended
	}
	if !r.Started.IsZero() {
		return r.Started
	}
	return r.Submitted
}

// NextChange returns the first time a matching run ages out. Idle clients
// can reuse the current result until then, even across many clock ticks.
func (f RunFilter) NextChange(r *Run, next time.Time) time.Time {
	if f.Window > 0 && !r.Status.Active() {
		until := r.lastActivity().Add(f.Window)
		if next.IsZero() || until.Before(next) {
			return until.UTC()
		}
	}
	return next
}

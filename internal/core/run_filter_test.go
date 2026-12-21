package core

import (
	"slices"
	"strings"
	"testing"
	"time"

	tf "github.com/tedilabs/terrafin/internal/terraform"
)

func TestRunSearchMatchesLiteralDisplayText(t *testing.T) {
	r := Run{ID: 128, Group: 42, Status: Interrupted, Unresolved: true, Action: tf.Apply}
	r.Job.Target = tf.Target{Root: "/Équipe/서울 west", Workspace: "PrÖd"}
	const text = "/équipe/서울 west/pröd check apply #128 g42"
	for _, query := range []string{"", "ÉQUIPE", "서울 W", "st/prÖd", "PRÖD CHECK", "check apply", "apply #12", "28 G4", "#128", "G42", "8", " ", "  ", "west check", "interrupted", "g128", " #42"} {
		if r.Matches(query) != strings.Contains(text, strings.ToLower(query)) {
			t.Errorf("unexpected match for %q in %q", query, text)
		}
	}
	r.Job.Target.Workspace = ""
	if !r.Matches("west check") || r.Matches("west/") {
		t.Error("project run acquired a workspace separator")
	}
}

func TestRunFilterActivityAndDimensions(t *testing.T) {
	now := time.Now().UTC()
	old := now.Add(-time.Hour)
	f := RunFilter{Window: 15 * time.Minute}
	for _, tc := range []struct {
		run   Run
		match bool
	}{
		{Run{Status: Queued, Submitted: old}, true},
		{Run{Status: Running, Started: old}, true},
		{Run{Status: Canceling, Started: old}, true},
		{Run{Status: Pending, Ended: old}, false},
		{Run{Status: Pending, Ended: now.Add(-time.Minute)}, true},
		{Run{Status: Interrupted, Unresolved: true, Ended: old}, false},
		{Run{Status: Interrupted, Ended: old, Settled: now}, true},
		{Run{Status: Used, Ended: old, Settled: now.Add(-time.Minute)}, true},
		{Run{Status: Failed, Ended: old, Archived: now}, false},
		{Run{Status: Succeeded, Ended: now.Add(-15 * time.Minute)}, false},
		{Run{Status: Canceled, Ended: now.Add(-14 * time.Minute)}, true},
	} {
		if f.Matches(&tc.run, now) != tc.match {
			t.Errorf("status %s", tc.run.Status)
		}
	}
	f.Active, f.Issues, f.Plan, f.Destroy = true, true, true, true
	for _, tc := range []struct {
		status Status
		action tf.Action
		match  bool
	}{
		{Running, tf.Plan, true}, {Failed, tf.Destroy, true}, {Pending, tf.Plan, false},
		{Running, tf.Apply, false}, {Failed, tf.Apply, false}, {Canceled, tf.Plan, false},
	} {
		r := Run{Status: tc.status, Action: tc.action, Ended: now}
		if f.Matches(&r, now) != tc.match {
			t.Error(tc)
		}
	}
}

func TestRunFiltersBeforeArchivePaging(t *testing.T) {
	now := time.Now().UTC()
	c := &Core{generation: 1}
	for i := 1; i <= 420; i++ {
		r := Run{ID: i, Group: i, Status: Succeeded, Action: tf.Apply, Archived: now, Settled: now.Add(-5 * time.Minute)}
		r.Job.Target = tf.Target{Root: "/infra/network", Workspace: "dev"}
		c.runs = append(c.runs, r)
	}
	c.runs[0].Status = Failed
	c.runs[1].Status = Failed
	c.runs[2].Status = Failed
	c.runs[2].Action = tf.Plan
	c.runs[3].Status = Failed
	c.runs[3].Settled = now.Add(-3 * time.Hour)
	c.runs[4].Status = Failed
	c.runs[4].Job.Target.Workspace = "prod"
	c.runs[419].Archived = time.Time{}
	a := Client{core: c, scope: &Scope{}}
	q := ArchiveQuery{Limit: 1, Timeline: true, Search: "dev", Filters: RunFilter{Window: time.Hour, Issues: true, Apply: true}}
	s, err := a.SnapshotSince(Revision{}, q)
	if err != nil || !s.MoreArchives || s.Run(2) == nil || s.Run(420) == nil || len(s.Runs) != 2 || !slices.Equal(s.ArchiveGroups, []int{1, 2}) || !s.Revision.NextChange.Equal(c.runs[0].Settled.Add(time.Hour)) {
		t.Fatal("archive must narrow before paging without dropping global counters", err, s.ArchiveGroups, len(s.Runs), s.Revision.NextChange)
	}
	same, err := a.SnapshotSince(s.Revision, q)
	if err != nil || !same.Unchanged {
		t.Fatal("unnecessary reload", err)
	}
	expired := s.Revision
	expired.NextChange = now.Add(-time.Second)
	if refreshed, err := a.SnapshotSince(expired, q); err != nil || refreshed.Unchanged {
		t.Fatal("expired window reused", err)
	}
	q.Filters.Apply = false
	q.Filters.Plan = true
	different, err := a.SnapshotSince(s.Revision, q)
	if err != nil || different.Unchanged || different.MoreArchives || different.Run(3) == nil || different.Run(2) != nil || !slices.Equal(different.ArchiveGroups, []int{3}) {
		t.Fatal("action filter reused old page", err)
	}
}

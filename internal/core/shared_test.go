package core

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/tedilabs/terrafin/internal/config"
	tf "github.com/tedilabs/terrafin/internal/terraform"
)

func TestSharedHistoryDifferentScopes(t *testing.T) {
	z := setup(t)
	a := z.client("original", 1)
	z.send(a, "plan", z.job(0, tf.Plan), z.job(1, tf.Plan))
	active := z.next()
	a.Close()
	other := filepath.Join(filepath.Dir(z.root), "other")
	if err := os.Mkdir(other, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(other, "main.tf"), []byte("terraform {}"), 0600); err != nil {
		t.Fatal(err)
	}
	b := z.Connect([]string{"next"})
	if err := b.Start(t.Context(), other, "", false, config.Defaults()); err != nil {
		t.Fatal(err)
	}
	snap, err := b.Snapshot()
	if err != nil || snap.Catalog.Root != other || len(snap.Runs) != 2 || snap.Run(2).Status != Queued || snap.Settings.MaxParallel != 1 {
		t.Fatal("lost context or queue", err)
	}
	if _, ok := snap.Project(z.root); ok {
		t.Fatal("loaded foreign root implicitly")
	}
	active.done <- nil
	next := z.next()
	if next.env != "original" {
		t.Fatal("queued job inherited next terminal credentials")
	}
	next.done <- nil
	plan := z.wait(b, 1, Pending)
	detail, err := b.Inspect(t.Context(), 1)
	if err != nil || detail.Revision != plan.Revision {
		t.Fatal(err)
	}
	approval := Approval{Request: "from-next", Confirmed: true, Items: []Choice{{ID: 1, Revision: plan.Revision}}}
	if _, err = b.Approve(t.Context(), approval); err == nil {
		t.Fatal("approved unloaded target")
	}
	if err = b.OpenTarget(t.Context(), 1, plan.Revision); err != nil {
		t.Fatal(err)
	}
	snap, err = b.Snapshot()
	if err != nil || snap.Catalog.Root != other || len(snap.Workspaces[z.root]) != 3 {
		t.Fatal("other root replaced", err)
	}
	if _, err = b.Approve(t.Context(), approval); err != nil {
		t.Fatal(err)
	}
	apply := z.next()
	if !apply.commit || apply.env != "next" {
		t.Fatal("wrong apply credentials")
	}
	apply.done <- nil
	z.wait(b, 3, Succeeded)
	b.Close()
	resume := z.Connect([]string{"history-only"})
	if err = resume.Start(t.Context(), "", "", false, config.Defaults()); err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(z.root, z.root+"-gone"); err != nil {
		t.Fatal(err)
	}
	if err = resume.OpenTarget(t.Context(), 3, z.wait(resume, 3, Succeeded).Revision); err == nil {
		t.Fatal("opened missing root")
	}
	if events, err := resume.Events(3, 0); err != nil || len(events) == 0 {
		t.Fatal("missing root hid logs", err)
	}
}

func TestSharedApprovalRace(t *testing.T) {
	z := setup(t)
	a, b := z.client("a", 1), z.client("b", 1)
	z.send(a, "make", z.job(0, tf.Plan))
	z.next().done <- nil
	r := z.wait(a, 1, Pending)
	results := make(chan error, 2)
	for _, client := range []*Client{a, b} {
		if _, err := client.Inspect(t.Context(), 1); err != nil {
			t.Fatal(err)
		}
		if err := client.Cancel(1, Pending, r.Revision-1); err == nil {
			t.Fatal("stale cancellation")
		}
	}
	for i, client := range []*Client{a, b} {
		go func() {
			_, err := client.Approve(t.Context(), Approval{Request: []string{"A", "B"}[i], Confirmed: true, Items: []Choice{{ID: 1, Revision: r.Revision}}})
			results <- err
		}()
	}
	first, second := <-results, <-results
	if first == nil {
		first, second = second, first
	}
	var blocked *Blocked
	if second != nil || !errors.As(first, &blocked) || blocked.ID != 2 {
		t.Fatal("missing existing apply", first, second)
	}
	z.next().done <- nil
	z.wait(a, 2, Succeeded)
	snap, _ := b.Snapshot()
	if len(snap.Runs) != 2 || len(z.calls) != 0 || snap.Run(1).Settled.IsZero() {
		t.Fatal("duplicate approval or missing settlement")
	}
	if result := snap.Run(1).Result; result != "Approved for apply #2" {
		t.Fatal("other terminal still sees an actionable review", result)
	}
}

func TestArchiveAndRetention(t *testing.T) {
	z := setup(t)
	a := z.client("one", 2)
	z.send(a, "both", z.job(0, tf.Plan), z.job(1, tf.Plan))
	first, second := z.next(), z.next()
	if first.job.Target.Workspace != "dev" {
		first, second = second, first
	}
	first.done <- errors.New("failed")
	second.done <- nil
	failed := z.wait(a, 1, Failed)
	pending := z.wait(a, 2, Pending)
	if !pending.ArchiveDue().IsZero() {
		t.Fatal("review countdown started early")
	}
	if err := a.Cancel(2, Pending, pending.Revision); err != nil {
		t.Fatal(err)
	}
	canceled := z.wait(a, 2, Canceled)
	if canceled.Settled.Before(canceled.Ended) || canceled.Ended != pending.Ended {
		t.Fatal("approval time counted as execution")
	}
	due := failed.Ended.Add(12 * time.Hour)
	z.Tick(due.Add(-time.Nanosecond))
	z.wait(a, 1, Failed)
	z.Tick(due)
	snap, err := a.Snapshot()
	if err != nil || snap.Run(1) != nil {
		t.Fatal("expired run present in default view", err)
	}
	if _, err = a.Submit(t.Context(), Batch{Request: "retry", Retry: 1, RetryRevision: failed.Revision, Jobs: []tf.Job{failed.Job}}); err == nil {
		t.Fatal("retried an archived run")
	}
	z.Tick(due.Add(time.Hour))
	z.Tick(due.Add(-time.Hour))
	history, err := a.SnapshotSince(Revision{}, ArchiveQuery{Limit: 1})
	if err != nil || len(history.Runs) != 1 || !history.MoreArchives || history.Run(2) == nil {
		t.Fatal("wrong archive page", err)
	}
	history, err = a.SnapshotSince(history.Revision, ArchiveQuery{Limit: 1, Search: "DEV"})
	if err != nil || history.MoreArchives || history.Run(1) == nil || !history.Run(1).Archived.Equal(due) || history.Run(1).Status != Failed {
		t.Fatal("search must precede paging", err)
	}
	pinned, _ := a.SnapshotSince(Revision{}, ArchiveQuery{Focus: 1})
	if pinned.Run(1) == nil || pinned.Run(1).Open() {
		t.Fatal("lost active log")
	}
	if events, err := a.Events(1, 0); err != nil || len(events) < 3 {
		t.Fatal("lost events", err)
	}
	z.Tick(canceled.Settled.Add(31 * 24 * time.Hour))
	if len(z.runs) != 0 {
		t.Fatal("retention not applied")
	}
	ids := z.send(a, "another", z.job(2, tf.Plan))
	if !slices.Equal(ids, []int{3}) {
		t.Fatal("reused run ID", ids)
	}
	z.next().done <- nil
	z.wait(a, 3, Pending)
}

func TestRetentionProtectsLinkedRuns(t *testing.T) {
	now := time.Now()
	old := now.Add(-40 * 24 * time.Hour)
	var runs []Run
	for i := 1; i <= 7; i++ {
		runs = append(runs, Run{ID: i, Group: i, Status: Clean, Settled: old, RetainFrom: old, RetentionDays: 30})
	}
	runs[1].Group = 1
	runs[3].Parent = 2
	runs[4].Group = 4
	runs[4].Parent = 3
	runs[5].Parent = 5
	runs[5].Unresolved = true
	if ids := expiredRuns(runs, now); !slices.Equal(ids, []int{7}) {
		t.Fatal(ids)
	}
	if !runs[5].ArchiveDue().IsZero() {
		t.Fatal("unresolved write archived")
	}
	runs[5].Unresolved = false
	runs[5].RetainFrom = now
	if ids := expiredRuns(runs, now); !slices.Equal(ids, []int{7}) {
		t.Fatal(ids)
	}
	if ids := expiredRuns(runs, now.Add(30*24*time.Hour)); len(ids) != 7 {
		t.Fatal(ids)
	}
}

func TestArchivePagingWithSparseGroupsAndRetryLinks(t *testing.T) {
	now := time.Now()
	var runs []Run
	for _, id := range []int{2, 5, 8, 13, 21, 34} {
		r := Run{ID: id, Group: id, Status: Failed, Archived: now, Action: tf.Plan}
		r.Job.Target = tf.Target{Root: "/infra/team", Workspace: "dev"}
		runs = append(runs, r)
	}
	runs[1].Parent = 2
	runs[2].Parent = 5
	runs[2].Job.Target.Workspace = "qa"
	runs[3].Group = 8
	runs[4].Parent = 5
	runs[4].Commit = true
	runs[5].Archived = time.Time{}
	runs[5].Status = Running
	c := &Core{generation: 1, runs: runs}
	a := Client{core: c, scope: &Scope{}}
	q := ArchiveQuery{Limit: 1, Search: "dev", Column: 'I', Timeline: true}
	page, err := a.SnapshotSince(Revision{}, q)
	if err != nil || !page.MoreArchives || page.Total != 6 || page.Run(2) == nil || page.Run(34) == nil || page.Retries[2] != 8 || len(page.Runs) != 2 || !slices.Equal(page.ArchiveGroups, []int{2, 5, 8, 21}) {
		t.Fatal("wrong first page", err, page.ArchiveGroups, page.Retries)
	}
	q.Descending = true
	q.Focus = 8
	other, err := a.SnapshotSince(page.Revision, q)
	if err != nil || other.Unchanged || other.Run(21) == nil || other.Run(8) == nil || other.Run(34) == nil || len(other.Runs) != 3 {
		t.Fatal("wrong page after sort", err)
	}
	q.Focus = 0
	q.Group = 8
	inGroup, err := a.SnapshotSince(other.Revision, q)
	if err != nil || inGroup.MoreArchives || inGroup.Run(13) == nil || inGroup.Run(8) != nil || len(inGroup.ArchiveGroups) != 4 {
		t.Fatal("search lost adjacent groups", err)
	}
}

func TestArchiveCatchesUpBeforeFirstSnapshot(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "history")
	h, err := openHistory(dir, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	settled := time.Now().UTC().Add(-13 * time.Hour).Truncate(time.Second)
	var runs []Run
	for id, delay := range []time.Duration{12 * time.Hour, 0, 14 * time.Hour} {
		r := Run{ID: id + 1, Group: id + 1, Status: Clean, Ended: settled, RetentionDays: 30, ArchiveAfter: delay}
		r.settle(settled)
		runs = append(runs, r)
	}
	if err = h.save(runs); err != nil {
		t.Fatal(err)
	}
	if err = h.Close(); err != nil {
		t.Fatal(err)
	}
	settings := config.Defaults()
	settings.ArchiveAfter = time.Minute
	for range 2 {
		c, err := Open(dir, settings)
		if err != nil {
			t.Fatal(err)
		}
		a := c.Connect(nil)
		if err = a.Start(t.Context(), "", "", false, settings); err != nil {
			t.Fatal(err)
		}
		snap, err := a.Snapshot()
		if err != nil || snap.Run(1) != nil || snap.Run(2) == nil || snap.Run(3) == nil || snap.Total != 3 {
			t.Fatal("incorrect restart catch-up", err)
		}
		r := c.run(1)
		if r.Revision != 1 || !r.Archived.Equal(settled.Add(12*time.Hour)) || r.Archived.Location() != time.UTC {
			t.Fatal("repeated or rescheduled archive", r)
		}
		a.Close()
		if err = c.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestStateDetailsStayWithReaderAndRetryBindsJob(t *testing.T) {
	z := setup(t)
	a, b := z.client("one", 2), z.client("two", 2)
	z.send(a, "read", z.job(0, tf.State))
	z.next().done <- nil
	z.wait(a, 1, Succeeded)
	if got, err := a.Inspect(t.Context(), 1); err != nil || len(got.Resources) == 0 {
		t.Fatal(err)
	}
	if _, err := b.Inspect(t.Context(), 1); err == nil {
		t.Fatal("exposed another terminal's state details")
	}
	if s, _ := b.Snapshot(); len(s.StateReads) > 0 || s.Run(1) == nil {
		t.Fatal("state read visibility")
	}
	j := z.job(1, tf.Plan)
	j.Addresses = []string{"terraform_data.first"}
	z.send(a, "first", j)
	z.next().done <- errors.New("failed")
	r := z.wait(b, 2, Failed)
	j.Addresses = []string{"terraform_data.second"}
	retry := Batch{Request: "retry", Retry: 2, RetryRevision: r.Revision, Jobs: []tf.Job{j}}
	if _, err := b.Submit(t.Context(), retry); err == nil {
		t.Fatal("retargeted retry")
	}
	retry.Jobs[0] = r.Job
	z.mu.Lock()
	z.run(2).Settled = time.Now().Add(-13 * time.Hour)
	z.mu.Unlock()
	if _, err := b.Submit(t.Context(), retry); err == nil {
		t.Fatal("retry between archive deadline and tick")
	}
}

func TestConcurrentRetriesPointToExistingAttempt(t *testing.T) {
	z := setup(t)
	a, b := z.client("ONE", 1), z.client("TWO", 1)
	j := z.job(0, tf.Plan)
	z.send(a, "initial", j)
	z.next().done <- errors.New("failed")
	r := z.wait(a, 1, Failed)
	batch := Batch{Request: "first", Retry: 1, RetryRevision: r.Revision, Confirmed: true, Jobs: []tf.Job{r.Job}}
	if _, err := a.Submit(t.Context(), batch); err != nil {
		t.Fatal(err)
	}
	st := z.next()
	if ids, err := a.Submit(t.Context(), batch); err != nil || !slices.Equal(ids, []int{2}) {
		t.Fatal("lost idempotent response", err, ids)
	}
	batch.Request = "second"
	for _, status := range []Status{Running, Pending} {
		z.wait(a, 2, status)
		_, err := b.Submit(t.Context(), batch)
		var blocked *Blocked
		if !errors.As(err, &blocked) || blocked.ID != 2 {
			t.Fatalf("duplicate while %s: %v", status, err)
		}
		if status == Running {
			st.done <- nil
		}
	}
	pending := z.wait(a, 2, Pending)
	if err := a.Cancel(2, Pending, pending.Revision); err != nil {
		t.Fatal(err)
	}
	if ids, err := b.Submit(t.Context(), batch); err != nil || !slices.Equal(ids, []int{3}) {
		t.Fatal("retry stayed blocked", err, ids)
	}
	z.next().done <- nil
	z.wait(b, 3, Pending)
}

func TestRetryLinkPrefersSubsequentApprovalAcrossPages(t *testing.T) {
	now := time.Now()
	runs := []Run{
		{ID: 16, Action: tf.Apply, Status: Canceled, Commit: true},
		{ID: 17, Action: tf.Plan, Status: Used, Parent: 16, Archived: now},
		{ID: 18, Action: tf.Plan, Status: Stale, Parent: 16, Archived: now},
		{ID: 19, Action: tf.Apply, Status: Succeeded, Parent: 17, Commit: true, Archived: now},
	}
	c := &Core{generation: 1, runs: runs}
	a := Client{core: c, scope: &Scope{}}
	s, err := a.Snapshot()
	if err != nil || s.Retries[16] != 17 || s.Applies[17] != (ApplyLink{19, "succeeded"}) || len(s.Runs) != 1 {
		t.Fatal(err, s.Retries)
	}
}

package core

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tedilabs/terrafin/internal/config"
	tf "github.com/tedilabs/terrafin/internal/terraform"
)

func TestRecoverOnlyIntactUnexpiredPlans(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "history")
	h, err := openHistory(dir, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	record := &tf.PlanRecord{Version: "test", File: fmt.Sprintf("%x", sha256.Sum256([]byte("plan"))), Binding: "test"}
	for i, kind := range []string{"intact", "expired", "tamper", "legacy", "state", "missing"} {
		job := tf.Job{Target: targets("root")[0], Action: tf.Plan, SourceHash: "source"}
		r := Run{ID: i + 1, Group: 1, Job: job, Action: tf.Plan, Status: Pending, Ended: now, Expires: now.Add(time.Hour), plan: record}
		path := filepath.Join(dir, "work", r.slot())
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
		body := "plan"
		switch kind {
		case "expired":
			r.Expires = now.Add(-time.Minute)
		case "tamper":
			body = "edited"
		case "legacy":
			r.plan = nil
		case "state":
			r.Action, r.Job.Action = tf.Unlock, tf.Unlock
		}
		if kind != "missing" {
			if err := os.WriteFile(filepath.Join(path, "plan.tfplan"), []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
		}
		if err := h.save([]Run{r}); err != nil {
			t.Fatal(err)
		}
	}
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	c, err := Open(dir, config.Defaults())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	if c.CanStop(false) || !c.CanStop(true) || len(c.reviews) != 1 || c.run(1).Status != Pending {
		t.Fatal("only a confirmed restart should hand off the intact plan")
	}
	for _, r := range c.runs[1:] {
		if _, err := os.Stat(filepath.Join(dir, "work", r.slot())); !errors.Is(err, os.ErrNotExist) || r.Status != Expired || r.plan != nil {
			t.Fatalf("invalid plan #%d survived", r.ID)
		}
	}
	c.Tick(now.Add(time.Hour))
	if !c.CanStop(false) || c.run(1).Status != Expired || c.run(1).plan != nil {
		t.Fatal("restart renewed the review deadline")
	}
}

func TestRecoverInterruptedWork(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "history")
	h, err := openHistory(dir, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	var previous []Run
	finished := time.Now().Add(-time.Minute).Round(0)

	for i, status := range []Status{Running, Queued, Pending, Canceling} {
		r := Run{ID: i + 1, Job: tf.Job{Target: targets("root")[i%3], Action: tf.Plan}, Status: status}
		if status == Pending {
			r.Ended = finished
		}
		r.Group = 1
		r.Origin = &Origin{Session: "previous", ID: r.ID, Group: 1}
		r.RetentionDays = 30
		previous = append(previous, r)
		if err = os.MkdirAll(filepath.Join(dir, "work", r.slot()), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err = h.save(previous); err != nil {
		t.Fatal(err)
	}
	if err = h.Close(); err != nil {
		t.Fatal(err)
	}
	c, err := Open(dir, config.Defaults())
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := c.Close(); err != nil {
			t.Error(err)
		}
	}()
	if !c.CanStop(false) {
		t.Fatal("replayed interrupted work")
	}
	c.Tick(time.Now().Add(365 * 24 * time.Hour))
	a := c.Connect(nil)
	if err = a.Start(t.Context(), "", "", false, config.Defaults()); err != nil {
		t.Fatal(err)
	}
	snap, err := a.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []Status{Interrupted, Canceled, Expired, Interrupted} {
		r := snap.Runs[i]
		if want == Expired && !r.Ended.Equal(finished) {
			t.Fatal("review time counted as execution")
		}
		if r.Status != want || r.Unresolved != (want == Interrupted) {
			t.Fatal(i, r)
		}
		_, err = os.Stat(filepath.Join(dir, "work", r.slot()))
		if (err == nil) != r.Unresolved {
			t.Fatal(r, err)
		}
	}
	if c.allowed(previous[0].Job) == nil {
		t.Fatal("unresolved writes must be checked first")
	}
	if err = a.Resolve(1, snap.Run(1).Revision, "yes"); err == nil {
		t.Fatal("weak acknowledgement")
	}
	if err = a.Resolve(1, snap.Run(1).Revision, "checked 1"); err != nil {
		t.Fatal(err)
	}
	if err = a.Resolve(4, snap.Run(4).Revision, "checked 4"); err != nil {
		t.Fatal(err)
	}
	if err = c.allowed(previous[0].Job); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(snap.Runs[0].Recovery); err != nil {
		t.Fatal(err)
	}
}

func TestHistoryFailureStopsDispatch(t *testing.T) {
	z := setup(t)
	a := z.client("safe", 1)
	if _, err := z.history.Exec("PRAGMA query_only=ON"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Submit(t.Context(), Batch{Request: "fail", Jobs: []tf.Job{z.job(0, tf.Plan)}}); err == nil {
		t.Fatal("accepted a job without logging")
	}
	if _, err := z.history.Exec("PRAGMA query_only=OFF"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Submit(t.Context(), Batch{Request: "again", Jobs: []tf.Job{z.job(0, tf.Plan)}}); err == nil {
		t.Fatal("accepted a job after incomplete history")
	}
	snap, err := a.Snapshot()
	if err != nil || len(snap.Runs) != 0 || snap.Warning == "" || len(z.calls) > 0 {
		t.Fatalf("unexpected memory after rollback %#v %v", snap, err)
	}
}
func TestJournalLossDrainsQueue(t *testing.T) {
	z := setup(t)
	a := z.client("A", 1)
	z.send(a, "requests", z.job(0, tf.Plan), z.job(1, tf.Plan))
	active := z.next()
	if _, err := z.history.Exec("PRAGMA query_only=ON"); err != nil {
		t.Fatal(err)
	}
	active.done <- errors.New("worker finished")
	z.wait(a, 1, Failed)
	snap, err := a.Snapshot()
	if err != nil || snap.Warning == "" || snap.Run(2).Status != Canceled {
		t.Errorf("waiting after journal failure · %s %s %v", snap.Run(2).Status, snap.Warning, err)
	}
	if len(z.calls) > 0 {
		t.Fatal("dispatched after journal failure")
	}
	if _, err = z.history.Exec("PRAGMA query_only=OFF"); err != nil {
		t.Fatal(err)
	}
	a.Close()
	if !z.CanStop(false) {
		t.Error("core cannot exit")
	}
}

func TestProjectPlanAfterStateInspection(t *testing.T) {
	for _, status := range []Status{Running, Canceling, Interrupted} {
		t.Run(string(status), func(t *testing.T) {
			z := setup(t)
			before := time.Now()
			z.runs = []Run{{ID: 1, Group: 1, Origin: &Origin{Session: "previous", ID: 1}}}
			z.lastID = 1
			path := filepath.Join(z.dir, "work", "previous-1")
			if err := os.MkdirAll(path, 0700); err != nil {
				t.Fatal(err)
			}
			r := &z.runs[0]
			r.Job, r.Action, r.Status = z.job(0, tf.State), tf.State, status
			if status == Interrupted {
				// Older daemons marked every interruption as a possible write.
				r.Unresolved, r.Recovery, r.Ended = true, path, before
			}
			if err := z.history.save(z.runs); err != nil {
				t.Fatal(err)
			}
			z.restore()
			z.restore()
			if events, err := z.history.events(1, 0); err != nil || len(events) != 1 {
				t.Fatalf("expected one interruption notice across restarts: %v, %v", events, err)
			}
			a := z.client("new", 3)
			z.send(a, "inspect", z.job(2, tf.State))
			z.next().done <- nil
			z.wait(a, 2, Succeeded)
			if err := a.Load(t.Context(), z.root); err != nil {
				t.Fatal(err)
			}
			ids := z.send(a, "project plan", z.job(0, tf.Plan), z.job(1, tf.Plan), z.job(2, tf.Plan))
			if len(ids) != 3 {
				t.Fatalf("expected all three plans, got %v", ids)
			}
			for range ids {
				z.next().done <- nil
			}
			for _, id := range ids {
				z.wait(a, id, Pending)
			}
			history, _, err := z.history.load()
			if err != nil {
				t.Fatal(err)
			}
			saved := findRun(history, 1)
			if saved.Status != Interrupted || saved.Unresolved || saved.Recovery != path {
				t.Fatalf("lost interrupted inspection: %+v", saved)
			}
			if _, err := os.Stat(path); err != nil {
				t.Fatal(err)
			}
			if status == Interrupted && !saved.Ended.Equal(before) {
				t.Error("changed the finish time")
			}
		})
	}
}

func TestInterruptedWriteStillBlocksWholePlan(t *testing.T) {
	z := setup(t)
	job := z.job(1, tf.Move)
	z.runs = []Run{
		{ID: 1, Job: job, Action: tf.Move, Status: Used},
		{ID: 2, Parent: 1, Job: job, Action: tf.Move, Commit: true, Status: Interrupted, Unresolved: true},
	}
	z.lastID = 2
	z.restore()
	a := z.client("new", 3)
	jobs := []tf.Job{z.job(0, tf.Plan), z.job(1, tf.Plan)}
	ids, err := a.Submit(t.Context(), Batch{Request: "batch", Jobs: jobs, Confirmed: true})
	if err == nil || len(ids) != 0 || len(z.runs) != 2 || !z.run(2).Unresolved {
		t.Fatalf("queued a partial group or cleared an uncertain write: %v, %v", ids, err)
	}
}

func TestInspectionWithRecoveryEvidenceStaysBlocked(t *testing.T) {
	z := setup(t)
	z.runs = []Run{{ID: 1, Group: 1, Status: Running, Origin: &Origin{Session: "previous", ID: 1}}}
	r := &z.runs[0]
	r.Job, r.Action = z.job(0, tf.State), tf.State
	z.lastID = 1
	source := filepath.Join(z.dir, "work", "previous-1", "source", "app")
	if err := os.MkdirAll(source, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(source, "errored.tfstate")
	if err := os.WriteFile(file, []byte("preserve"), 0600); err != nil {
		t.Fatal(err)
	}
	z.restore()
	z.restore()
	if !r.Unresolved || z.allowed(z.job(0, tf.Plan)) == nil {
		t.Fatal("ignored a possible failed upload")
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != "preserve" {
		t.Fatal("recovery file changed", err)
	}
}

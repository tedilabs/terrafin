package core

import (
	"errors"
	tf "github.com/tedilabs/terrafin/internal/terraform"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRecoverInterruptedWork(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "history")
	h, err := openHistory(dir)
	if err != nil {
		t.Fatal(err)
	}
	s := record("previous")
	finished := time.Now().Add(-time.Minute).Round(0)
	s.Workspaces = map[string][]tf.Target{}
	for i, status := range []Status{Running, Queued, Pending, Canceling} {
		r := Run{ID: i + 1, Job: tf.Job{Target: targets("root")[i%3], Action: tf.Plan}, Status: status}
		if status == Pending {
			r.Ended = finished
		}
		if i == 0 {
			s.Runs[0] = r
		} else {
			s.Runs = append(s.Runs, r)
		}
		if err = os.MkdirAll(filepath.Join(dir, "work", key{s.ID, i + 1}.slot()), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err = h.save(s, s.Runs); err != nil {
		t.Fatal(err)
	}
	if err = h.Close(); err != nil {
		t.Fatal(err)
	}
	c, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := c.Close(); err != nil {
			t.Error(err)
		}
	}()
	if !c.Idle() {
		t.Fatal("replayed interrupted work")
	}
	c.Tick(time.Now().Add(365 * 24 * time.Hour))
	a := c.Connect(nil)
	if err = a.Attach(s.ID, false); err != nil {
		t.Fatal(err)
	}
	snap, err := a.Snapshot("")
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []Status{Interrupted, Canceled, Expired, Interrupted} {
		r := snap.Session.Runs[i]
		if want == Expired && !r.Ended.Equal(finished) {
			t.Fatal("review time counted as execution")
		}
		if r.Status != want || r.Unresolved != (want == Interrupted) {
			t.Fatal(i, r)
		}
		_, err = os.Stat(filepath.Join(dir, "work", key{s.ID, i + 1}.slot()))
		if (err == nil) != r.Unresolved {
			t.Fatal(r, err)
		}
	}
	if c.allowed(s.Run(1).Job) == nil {
		t.Fatal("unresolved writes must be checked first")
	}
	if err = a.Resolve(1, "yes"); err == nil {
		t.Fatal("weak acknowledgement")
	}
	if err = a.Resolve(1, "checked 1"); err != nil {
		t.Fatal(err)
	}
	if err = a.Resolve(4, "checked 4"); err != nil {
		t.Fatal(err)
	}
	if err = c.allowed(s.Run(1).Job); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(snap.Session.Runs[0].Recovery); err != nil {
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
	snap, err := a.Snapshot("")
	if err != nil || len(snap.Session.Runs) != 0 || snap.Warning == "" || len(z.calls) > 0 {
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
	snap, err := a.Snapshot("")
	if err != nil || snap.Warning == "" || snap.Session.Run(2).Status != Canceled {
		t.Errorf("waiting after journal failure · %s %s %v", snap.Session.Run(2).Status, snap.Warning, err)
	}
	if len(z.calls) > 0 {
		t.Fatal("dispatched after journal failure")
	}
	if _, err = z.history.Exec("PRAGMA query_only=OFF"); err != nil {
		t.Fatal(err)
	}
	a.Close()
	if !z.Idle() {
		t.Error("core cannot exit")
	}
}

func TestProjectPlanAfterStateInspection(t *testing.T) {
	for _, status := range []Status{Running, Canceling, Interrupted} {
		t.Run(string(status), func(t *testing.T) {
			z := setup(t)
			prev := record("previous")
			path := filepath.Join(z.dir, "work", "previous-1")
			if err := os.MkdirAll(path, 0700); err != nil {
				t.Fatal(err)
			}
			r := &prev.Runs[0]
			r.Job, r.Action, r.Status = z.job(0, tf.State), tf.State, status
			if status == Interrupted {
				// Older daemons marked every interruption as a possible write.
				r.Unresolved, r.Recovery, r.Ended = true, path, prev.Updated
			}
			before := prev.Updated
			z.sessions[prev.ID] = prev
			if err := z.history.save(prev, prev.Runs); err != nil {
				t.Fatal(err)
			}
			z.restore()
			z.restore()
			if events, err := z.history.events(prev.ID, 1, 0); err != nil || len(events) != 1 {
				t.Fatalf("expected one interruption notice across restarts: %v, %v", events, err)
			}
			a := z.client("new", 3)
			z.send(a, "inspect", z.job(2, tf.State))
			z.next().done <- nil
			z.wait(a, 1, Succeeded)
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
			history, err := z.history.load()
			if err != nil {
				t.Fatal(err)
			}
			saved := history[prev.ID].Run(1)
			if saved.Status != Interrupted || saved.Unresolved || saved.Recovery != path {
				t.Fatalf("lost interrupted inspection: %+v", saved)
			}
			if _, err := os.Stat(path); err != nil {
				t.Fatal(err)
			}
			if status == Interrupted && (!saved.Ended.Equal(before) || !history[prev.ID].Updated.Equal(before)) {
				t.Error("existing history moved to the top of the session list")
			}
		})
	}
}

func TestInterruptedWriteStillBlocksWholePlan(t *testing.T) {
	z := setup(t)
	prev := record("previous")
	job := z.job(1, tf.Move)
	prev.Runs = []Run{
		{ID: 1, Job: job, Action: tf.Move, Status: Used},
		{ID: 2, Parent: 1, Job: job, Action: tf.Move, Commit: true, Status: Interrupted, Unresolved: true},
	}
	z.sessions[prev.ID] = prev
	z.restore()
	a := z.client("new", 3)
	jobs := []tf.Job{z.job(0, tf.Plan), z.job(1, tf.Plan)}
	ids, err := a.Submit(t.Context(), Batch{Request: "batch", Jobs: jobs, Confirmed: true})
	if err == nil || len(ids) != 0 || len(a.session.Runs) != 0 || !prev.Run(2).Unresolved {
		t.Fatalf("queued a partial group or cleared an uncertain write: %v, %v", ids, err)
	}
}

func TestInspectionWithRecoveryEvidenceStaysBlocked(t *testing.T) {
	z := setup(t)
	prev := record("previous")
	r := &prev.Runs[0]
	r.Job, r.Action = z.job(0, tf.State), tf.State
	z.sessions[prev.ID] = prev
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

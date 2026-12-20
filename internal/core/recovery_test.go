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

package core

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	tf "github.com/tedilabs/terrafin/internal/terraform"
)

func TestReadRestartStatus(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "history")
	if _, err := ReadRestartStatus(t.Context(), dir); err == nil {
		t.Fatal("read created its own history")
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("touched missing database", err)
	}
	h, err := openHistory(dir, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	var runs []Run
	for i, s := range []Status{Pending, Queued, Running, Failed, Canceling, Pending, Succeeded, Expired, Pending} {
		r := Run{ID: i + 1, Revision: uint64(i + 1), Status: s, Action: tf.Plan, Job: tf.Job{Target: tf.Target{Root: "/repo/network", Workspace: "prod"}}}
		if i == 5 {
			r.plan = &tf.PlanRecord{Version: "test"}
		}
		if i == 8 {
			r.Action = tf.Unlock
		}
		runs = append(runs, r)
	}
	if err := h.save(runs); err != nil {
		t.Fatal(err)
	}
	status, err := ReadRestartStatus(t.Context(), dir)
	if err != nil || status.Saved != 1 || len(status.Blocking) != 5 {
		t.Fatal(status, err)
	}
	for i, id := range []int{3, 5, 2, 1, 9} {
		r := status.Blocking[i]
		if r.ID != id || r.Status != runs[id-1].Status || r.Target != "network/prod" || r.Action != runs[id-1].Action {
			t.Fatalf("row %d: %+v", i, r)
		}
	}
	runs[2].Revision++
	if err := h.save(runs); err != nil {
		t.Fatal(err)
	}
	updated, err := ReadRestartStatus(t.Context(), dir)
	if err != nil || updated.Equal(status) {
		t.Fatal("missed committed run revision", err)
	}
}

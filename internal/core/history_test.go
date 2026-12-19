package core

import (
	"github.com/tedilabs/terrafin/internal/config"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func record(id string) *Session {
	now := time.Now()
	return &Session{ID: id, Created: now, Updated: now, Settings: config.Settings{MaxParallel: 3, LockTimeout: time.Second, RetentionDays: 30}, Runs: []Run{{ID: 1, Status: Running, Submitted: now}}}
}

func TestCommitAndResume(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data ?#")
	h, err := openHistory(dir)
	if err != nil {
		t.Fatal(err)
	}
	a, b := record("a"), record("b")
	var events []Event
	for range 503 {
		events = append(events, Event{Run: 1, Time: time.Now(), Line: "event\x1b[2J\u202e\nabc"})
	}
	if err = h.save(a, a.Runs, events...); err != nil {
		t.Fatal(err)
	}
	if err = h.save(b, b.Runs, Event{Run: 1, Time: time.Now(), Line: "other"}); err != nil {
		t.Fatal(err)
	}
	a.Runs[0].Status = Canceled
	if err = h.save(a, a.Runs, Event{Run: 2, Time: time.Now(), Line: "no such run"}); err == nil {
		t.Fatal("missing foreign key")
	}
	if err = h.Close(); err != nil {
		t.Fatal(err)
	}
	h, err = openHistory(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := h.Close(); err != nil {
			t.Error(err)
		}
	}()
	all, err := h.load()
	if err != nil || len(all) != 2 || all["a"].Run(1).Status != Running {
		t.Fatal(all, err)
	}
	first, err := h.events("a", 1, 0)
	if err != nil || len(first) != 500 || strings.ContainsAny(first[0].Line, "\x1b\u202e\n") {
		t.Fatal(len(first), err)
	}
	tail, err := h.events("a", 1, first[499].Sequence)
	if err != nil || len(tail) != 3 || tail[0].Sequence <= first[499].Sequence || !tail[0].Time.Equal(events[500].Time) {
		t.Fatal(tail, err)
	}
	if err = h.remove("a"); err != nil {
		t.Fatal(err)
	}
	if got, e := h.events("a", 1, 0); e != nil || len(got) > 0 {
		t.Fatal(len(got), e)
	}
	if got, e := h.events("b", 1, 0); e != nil || len(got) != 1 || got[0].Line != "other" {
		t.Fatal(got, e)
	}
}

func TestPrivateStateDirectoryWithInheritedGroup(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, os.ModeSetgid|0700); err != nil {
		t.Fatal(err)
	}
	if err := PrivateDir(dir); err != nil {
		t.Fatalf("owner-only directory rejected: %v", err)
	}
	if err := os.Chmod(dir, os.ModeSetgid|0750); err != nil {
		t.Fatal(err)
	}
	if err := PrivateDir(dir); err == nil {
		t.Fatal("group-readable directory accepted")
	}
}

func TestUnsafeStorage(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := openHistory(dir); err == nil {
		t.Fatal("public directory accepted")
	}
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "elsewhere"), filepath.Join(dir, "terrafin.db")); err != nil {
		t.Fatal(err)
	}
	if _, err := openHistory(dir); err == nil {
		t.Fatal("linked database accepted")
	}
}

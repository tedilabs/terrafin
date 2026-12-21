package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/tedilabs/terrafin/internal/config"
	tf "github.com/tedilabs/terrafin/internal/terraform"
)

const legacySchema = `
PRAGMA foreign_keys=ON;
PRAGMA journal_mode=WAL;
PRAGMA synchronous=FULL;
CREATE TABLE IF NOT EXISTS sessions (
 id TEXT PRIMARY KEY, data BLOB NOT NULL
);
CREATE TABLE IF NOT EXISTS runs (
 session TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
 id INTEGER NOT NULL, data BLOB NOT NULL,
 PRIMARY KEY(session,id)
);
CREATE TABLE IF NOT EXISTS events (
 seq INTEGER PRIMARY KEY AUTOINCREMENT, session TEXT NOT NULL, run INTEGER NOT NULL,
 stamp INTEGER NOT NULL, line TEXT NOT NULL,
 FOREIGN KEY(session,run) REFERENCES runs(session,id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS by_run ON events(session,run,seq);
PRAGMA user_version=1;
`

func TestCommitAndResume(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data ?#")
	h, err := openHistory(dir, config.Defaults().ArchiveAfter)
	if err != nil {
		t.Fatal(err)
	}
	a, b := Run{ID: 1, Group: 1, Status: Running}, Run{ID: 2, Group: 2, Status: Clean}
	var events []Event
	for range 503 {
		events = append(events, Event{Run: 1, Time: time.Now(), Line: "event\x1b[2J\u202e\nabc"})
	}
	if err = h.save([]Run{a}, events...); err != nil {
		t.Fatal(err)
	}
	if err = h.save([]Run{b}, Event{Run: 2, Time: time.Now(), Line: "other"}); err != nil {
		t.Fatal(err)
	}
	a.Status = Canceled
	if err = h.save([]Run{a}, Event{Run: 3, Time: time.Now(), Line: "no such run"}); err == nil {
		t.Fatal("missing foreign key")
	}
	if err = h.Close(); err != nil {
		t.Fatal(err)
	}
	h, err = openHistory(dir, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	all, last, err := h.load()
	if err != nil || len(all) != 2 || last != 2 || all[0].Status != Running {
		t.Fatal(all, err)
	}
	first, err := h.events(1, 0)
	if err != nil || len(first) != 500 || strings.ContainsAny(first[0].Line, "\x1b\u202e\n") {
		t.Fatal(len(first), err)
	}
	tail, err := h.events(1, first[499].Sequence)
	if err != nil || len(tail) != 3 || tail[0].Sequence <= first[499].Sequence || !tail[0].Time.Equal(events[500].Time) {
		t.Fatal(tail, err)
	}
	if err = h.remove([]int{1}); err != nil {
		t.Fatal(err)
	}
	if got, e := h.events(1, 0); e != nil || len(got) != 0 {
		t.Fatal(got, e)
	}
	if got, e := h.events(2, 0); e != nil || len(got) != 1 || got[0].Line != "other" {
		t.Fatal(got, e)
	}
	if err = h.remove([]int{2}); err != nil {
		t.Fatal(err)
	}
	if got, last, e := h.load(); e != nil || last != 2 || len(got) != 0 {
		t.Fatal("retention reset the ID sequence", last, e)
	}
}

func writeLegacyHistory(t *testing.T, dir string, broken bool) time.Time {
	t.Helper()
	db, err := privateDB(dir, "terrafin.db")
	if err != nil {
		t.Fatal(err)
	}
	// Keep this connection open during migration so the backup must include WAL pages.
	t.Cleanup(func() { db.Close() })
	if _, err = db.Exec(legacySchema); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Microsecond).Add(-14 * time.Hour)
	for _, name := range []string{"b", "a"} {
		meta, _ := json.Marshal(map[string]any{"ID": name, "Updated": now.Add(time.Hour), "Settings": config.Defaults()})
		if _, err = db.Exec("INSERT INTO sessions VALUES(?,?)", name, meta); err != nil {
			t.Fatal(err)
		}
		for i := 1; i <= 3; i++ {
			r := Run{ID: i, Group: 1, Status: Failed, Submitted: now, Ended: now.Add(time.Minute)}
			if i == 3 {
				r.Group = 3
				r.Parent = 1
				r.Submitted = now.Add(time.Minute)
				r.Ended = now.Add(2 * time.Minute)
			}
			if i == 3 && broken {
				r.Parent = 22
			}
			data, _ := json.Marshal(r)
			if _, err = db.Exec("INSERT INTO runs VALUES(?,?,?)", name, i, data); err != nil {
				t.Fatal(err)
			}
			if _, err = db.Exec("INSERT INTO events(session,run,stamp,line) VALUES(?,?,?,?)", name, i, r.Ended.UnixNano(), name); err != nil {
				t.Fatal(err)
			}
		}
	}
	return now
}

func TestMigrateSharedRuns(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "history")
	now := writeLegacyHistory(t, dir, false)
	for i, delay := range []time.Duration{time.Hour, 0} {
		h, err := openHistory(dir, delay)
		if err != nil {
			t.Fatal(err)
		}
		all, last, err := h.load()
		if err != nil || len(all) != 6 || last != 6 {
			t.Fatal(len(all), last, err)
		}
		for j, r := range all {
			if r.ID != j+1 || r.Group != []int{1, 1, 3, 3, 5, 6}[j] || r.Parent != []int{0, 0, 0, 0, 1, 3}[j] || r.Origin == nil || r.Origin.ID != []int{1, 2, 1, 2, 3, 3}[j] {
				t.Fatal("invalid run links", r)
			}
			if !r.Settled.Equal(r.Ended) || !r.RetainFrom.Equal(now.Add(time.Hour)) || r.ArchiveAfter != time.Hour {
				t.Fatal("incorrect timer", r)
			}
			ev, err := h.events(r.ID, 0)
			if err != nil || len(ev) != 1 || ev[0].Line != r.Origin.Session || !ev[0].Time.Equal(r.Ended) || ev[0].Sequence != []int64{4, 5, 1, 2, 6, 3}[j] {
				t.Fatal("wrong event", ev, err)
			}
		}
		if err = h.Close(); err != nil {
			t.Fatal(err)
		}
		matches, _ := filepath.Glob(filepath.Join(dir, "terrafin-v1-*.db"))
		if len(matches) != 1 {
			t.Fatal("expected one private backup", i, matches)
		}
		f, err := os.Stat(matches[0])
		if err != nil || f.Mode().Perm() != 0600 {
			t.Fatal(f, err)
		}
		b, err := privateDB(dir, filepath.Base(matches[0]))
		if err != nil {
			t.Fatal(err)
		}
		var n int
		if err = b.QueryRow("SELECT count(*) FROM events WHERE session='b'").Scan(&n); err != nil || n != 3 {
			t.Fatal("incomplete backup", err, n)
		}
		b.Close()
	}
}

func TestRollbackBrokenHistory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "history")
	writeLegacyHistory(t, dir, true)
	if h, err := openHistory(dir, time.Hour); err == nil {
		h.Close()
		t.Fatal("lost a parent")
	}
	db, err := privateDB(dir, "terrafin.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var version, n int
	if err = db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != 1 {
		t.Fatal(version, err)
	}
	if err = db.QueryRow("SELECT count(*) FROM events WHERE session='a'").Scan(&n); err != nil || n != 3 {
		t.Fatal("missing events", err, n)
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
	if _, err := openHistory(dir, time.Hour); err == nil {
		t.Fatal("public directory accepted")
	}
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "elsewhere"), filepath.Join(dir, "terrafin.db")); err != nil {
		t.Fatal(err)
	}
	if _, err := openHistory(dir, time.Hour); err == nil {
		t.Fatal("linked database accepted")
	}
}

func TestMigrationRollsBackReplacedTables(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "history")
	writeLegacyHistory(t, dir, false)
	db, err := privateDB(dir, "terrafin.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// A damaged event link is detected after the new tables have been filled.
	if _, err = db.Exec("PRAGMA foreign_keys=OFF; INSERT INTO events(session,run,stamp,line) VALUES('a',99,1,'orphan')"); err != nil {
		t.Fatal(err)
	}
	if h, err := openHistory(dir, time.Hour); err == nil {
		h.Close()
		t.Fatal("discarded orphan event")
	}
	var version, total int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != 1 {
		t.Fatal(err, version)
	}
	if err := db.QueryRow("SELECT count(*) FROM events WHERE session='a'").Scan(&total); err != nil || total != 4 {
		t.Fatal("rollback lost original events", err, total)
	}
}

func TestRunGraphSurvivesRetentionAndHistoryUpgrade(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	db, err := privateDB(dir, "terrafin.db")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(strings.Replace(schema, ", resource BLOB", "", 1) + `
	INSERT INTO runs(id,data) VALUES(1,'{"ID":1}');
	INSERT INTO events(run,stamp,line) VALUES(1,1,'create  example.item');`); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	h, err := openHistory(dir, 0)
	if err != nil {
		t.Fatal(err)
	}
	if events, err := h.events(1, 0); err != nil || len(events) != 1 || events[0].Line != "create  example.item" {
		t.Fatal(err, events)
	}
	g := tf.RunGraph{Changes: []tf.ResourceChange{{Address: "example.item", Action: "create"}}}
	if err := h.save([]Run{{ID: 1, Status: Pending}}, Event{Run: 1, graph: &g}); err != nil {
		t.Fatal(err)
	}
	if err := h.save([]Run{{ID: 2, Parent: 1, Action: tf.Apply, Commit: true, Status: Queued}}); err != nil {
		t.Fatal(err)
	}
	if err = h.remove([]int{1}); err != nil {
		t.Fatal(err)
	}
	if err = h.Close(); err != nil {
		t.Fatal(err)
	}
	h, err = openHistory(dir, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if got, err := h.runGraph(1); err != nil || len(got.Changes) != 0 {
		t.Fatal("expired graph", got, err)
	}
	if got, err := h.runGraph(2); err != nil || !reflect.DeepEqual(got, g) {
		t.Fatal("apply history lost", got, err)
	}
}

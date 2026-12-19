package core

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode"

	_ "modernc.org/sqlite"
)

// PrivateDir is also used before creating a socket or the daemon launch lock.
func PrivateDir(dir string) error {
	if !filepath.IsAbs(dir) {
		return errors.New("state directory must be absolute")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	return checkOwner(dir, os.ModeDir|0700)
}

func checkOwner(path string, want os.FileMode) error {
	f, err := os.Lstat(path)
	if err != nil {
		return err
	}
	st := f.Sys().(*syscall.Stat_t)
	mode := f.Mode()
	if mode.IsDir() {
		// A setgid parent can pass group ownership to new directories.
		// The inherited bit does not grant group access.
		mode &^= os.ModeSetgid
	}
	if int(st.Uid) != os.Geteuid() || mode != want || mode.IsRegular() && st.Nlink != 1 {
		return fmt.Errorf("unsafe ownership, file type or permissions on %s (require %04o)", path, want.Perm())
	}
	return nil
}

type history struct{ *sql.DB }

const schema = `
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

func privateDB(dir, name string) (*sql.DB, error) {
	if err := PrivateDir(dir); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, name)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err == nil {
		if err = f.Close(); err != nil {
			return nil, err
		}
	} else if !os.IsExist(err) {
		return nil, err
	}
	if err = checkOwner(path, 0600); err != nil {
		return nil, err
	}
	file := url.URL{Scheme: "file", Path: path}
	db, err := sql.Open("sqlite", file.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

func openHistory(dir string) (*history, error) {
	db, err := privateDB(dir, "terrafin.db")
	if err != nil {
		return nil, err
	}
	var version int
	if err = db.QueryRow("PRAGMA user_version").Scan(&version); err == nil {
		if version > 1 {
			err = errors.New("history requires a newer version of terrafin")
		} else {
			_, err = db.Exec(schema)
		}
	}
	if err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return &history{db}, nil
}

// Keep attempt rows and event cursors independent of potentially large catalogs.
func (h *history) save(s *Session, runs []Run, events ...Event) error {
	tx, err := h.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }() // A committed transaction is already closed.
	meta := *s
	meta.Runs = nil
	b, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	if _, err = tx.Exec(`INSERT INTO sessions(id,data) VALUES(?,?) ON CONFLICT(id) DO UPDATE SET data=excluded.data`, s.ID, b); err != nil {
		return err
	}
	for _, run := range runs {
		b, err = json.Marshal(run)
		if err != nil {
			return err
		}
		if _, err = tx.Exec(`INSERT INTO runs(session,id,data) VALUES(?,?,?) ON CONFLICT(session,id) DO UPDATE SET data=excluded.data`, s.ID, run.ID, b); err != nil {
			return err
		}
	}
	for _, e := range events {
		if err = insertEvent(tx, s.ID, e); err != nil {
			return err
		}
	}
	return tx.Commit()
}

type execer interface {
	Exec(string, ...any) (sql.Result, error)
}

func insertEvent(db execer, id string, e Event) error {
	line := strings.Map(func(c rune) rune {
		if unicode.IsControl(c) || unicode.In(c, unicode.Cf, unicode.Zl, unicode.Zp) {
			return ' '
		}
		return c
	}, e.Line)
	_, err := db.Exec(`INSERT INTO events(session,run,stamp,line) VALUES(?,?,?,?)`, id, e.Run, e.Time.UnixNano(), line)
	return err
}

func (h *history) events(id string, run int, after int64) ([]Event, error) {
	rows, err := h.Query(`SELECT seq,stamp,line FROM events WHERE session=? AND run=? AND seq>? ORDER BY seq LIMIT 500`, id, run, after)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Event
	for rows.Next() {
		e := Event{Run: run}
		var stamp int64
		if err = rows.Scan(&e.Sequence, &stamp, &e.Line); err != nil {
			return nil, err
		}
		e.Time = time.Unix(0, stamp)
		out = append(out, e)
	}
	return out, rows.Err()
}

func (h *history) load() (map[string]*Session, error) {
	result := map[string]*Session{}
	rows, err := h.Query("SELECT id,data FROM sessions")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id string
		var b []byte
		if err = rows.Scan(&id, &b); err != nil {
			return nil, err
		}
		var s Session
		if json.Unmarshal(b, &s) != nil || s.ID != id || s.Settings.MaxParallel <= 0 || s.Settings.RetentionDays <= 0 || s.Settings.LockTimeout <= 0 {
			return nil, errors.New("invalid session record")
		}
		result[id] = &s
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	runs, err := h.Query("SELECT session,id,data FROM runs ORDER BY session,id")
	if err != nil {
		return nil, err
	}
	defer func() { _ = runs.Close() }()
	for runs.Next() {
		var id string
		var n int
		var b []byte
		if err = runs.Scan(&id, &n, &b); err != nil {
			return nil, err
		}
		var run Run
		s := result[id]
		if s == nil || n != len(s.Runs)+1 || json.Unmarshal(b, &run) != nil || n != run.ID {
			return nil, errors.New("invalid run history")
		}
		s.Runs = append(s.Runs, run)
	}
	return result, runs.Err()
}

func (h *history) remove(id string) error {
	_, err := h.Exec("DELETE FROM sessions WHERE id=?", id)
	return err
}

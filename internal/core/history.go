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

	tf "github.com/tedilabs/terrafin/internal/terraform"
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
CREATE TABLE runs (
 id INTEGER PRIMARY KEY AUTOINCREMENT, data BLOB NOT NULL
);
CREATE TABLE events (
 seq INTEGER PRIMARY KEY AUTOINCREMENT, run INTEGER NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
 stamp INTEGER NOT NULL, line TEXT NOT NULL, resource BLOB
);
CREATE INDEX by_run ON events(run,seq);
PRAGMA user_version=2;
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

func openHistory(dir string, delay time.Duration) (*history, error) {
	db, err := privateDB(dir, "terrafin.db")
	if err != nil {
		return nil, err
	}
	var version int
	if err = db.QueryRow("PRAGMA user_version").Scan(&version); err == nil && version > 2 {
		err = errors.New("history requires a newer version of terrafin")
	}
	if err == nil {
		_, err = db.Exec("PRAGMA foreign_keys=ON; PRAGMA journal_mode=WAL; PRAGMA synchronous=FULL;")
	}
	h := &history{db}
	if err == nil {
		switch version {
		case 0:
			_, err = db.Exec("BEGIN;" + schema + "COMMIT;")
		case 1:
			err = h.migrate(dir, delay)
		case 2:
			// Nullable metadata keeps earlier v2 log writers compatible.
			var present bool
			err = db.QueryRow("SELECT EXISTS(SELECT 1 FROM pragma_table_info('events') WHERE name='resource')").Scan(&present)
			if err == nil && !present {
				_, err = db.Exec("ALTER TABLE events ADD COLUMN resource BLOB")
			}
		}
	}
	if err == nil {
		_, err = db.Exec(`CREATE TABLE IF NOT EXISTS run_graphs (
 run INTEGER PRIMARY KEY REFERENCES runs(id) ON DELETE CASCADE, data BLOB NOT NULL
)`)
	}
	if err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return h, nil
}

// Keep the verification record out of terminal snapshots and RPC replies.
type storedRun struct {
	Run
	Plan *tf.PlanRecord `json:",omitempty"`
}

func saveRun(tx *sql.Tx, run Run) error {
	b, err := json.Marshal(storedRun{run, run.plan})
	if err != nil {
		return err
	}
	_, err = tx.Exec("INSERT INTO runs(id,data) VALUES(?,?) ON CONFLICT(id) DO UPDATE SET data=excluded.data", run.ID, b)
	return err
}

func (h *history) save(runs []Run, events ...Event) error {
	tx, err := h.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, r := range runs {
		if err = saveRun(tx, r); err != nil {
			return err
		}
		if r.Status == Queued && r.Commit && r.Action == tf.Apply {
			// A retained apply must still make sense after its plan is pruned.
			if _, err = tx.Exec("INSERT OR IGNORE INTO run_graphs(run,data) SELECT ?,data FROM run_graphs WHERE run=?", r.ID, r.Parent); err != nil {
				return err
			}
		}
	}
	for _, e := range events {
		if err = insertEvent(tx, e); err != nil {
			return err
		}
	}
	return tx.Commit()
}

type execer interface {
	Exec(string, ...any) (sql.Result, error)
}

func insertEvent(db execer, e Event) error {
	line := strings.Map(func(c rune) rune {
		if unicode.IsControl(c) || unicode.In(c, unicode.Cf, unicode.Zl, unicode.Zp) {
			return ' '
		}
		return c
	}, e.Line)
	if e.graph != nil {
		data, err := json.Marshal(e.graph)
		if err != nil {
			return err
		}
		if _, err = db.Exec("INSERT INTO run_graphs(run,data) VALUES(?,?)", e.Run, data); err != nil {
			return err
		}
	}
	var resource []byte
	var err error
	if e.Resource != nil {
		resource, err = json.Marshal(e.Resource)
		if err != nil {
			return err
		}
	}
	_, err = db.Exec(`INSERT INTO events(run,stamp,line,resource) VALUES(?,?,?,?)`, e.Run, e.Time.UnixNano(), line, resource)
	return err
}

func (h *history) runGraph(id int) (tf.RunGraph, error) {
	var g tf.RunGraph
	var data []byte
	err := h.QueryRow("SELECT data FROM run_graphs WHERE run=?", id).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return g, nil
	}
	if err == nil {
		err = json.Unmarshal(data, &g)
	}
	return g, err
}

func (h *history) events(run int, after int64) ([]Event, error) {
	rows, err := h.Query(`SELECT seq,stamp,line,resource FROM events WHERE run=? AND seq>? ORDER BY seq LIMIT 500`, run, after)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Event
	for rows.Next() {
		e := Event{Run: run}
		var stamp int64
		var data []byte
		if err = rows.Scan(&e.Sequence, &stamp, &e.Line, &data); err != nil {
			return nil, err
		}
		if len(data) > 0 {
			if err = json.Unmarshal(data, &e.Resource); err != nil {
				return nil, err
			}
		}
		e.Time = time.Unix(0, stamp)
		out = append(out, e)
	}
	return out, rows.Err()
}

func (h *history) load() ([]Run, int, error) {
	var last int
	if err := h.QueryRow("SELECT COALESCE((SELECT seq FROM sqlite_sequence WHERE name='runs'),0)").Scan(&last); err != nil {
		return nil, 0, err
	}
	rows, err := h.Query("SELECT id,data FROM runs ORDER BY id")
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []Run
	for rows.Next() {
		var n int
		var b []byte
		if err = rows.Scan(&n, &b); err != nil {
			return nil, 0, err
		}
		var r storedRun
		if n < 1 || n > last || json.Unmarshal(b, &r) != nil || r.ID != n {
			return nil, 0, errors.New("invalid run history")
		}
		r.plan = r.Plan
		out = append(out, r.Run)
	}
	return out, last, rows.Err()
}

func (h *history) remove(ids []int) error {
	tx, err := h.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, id := range ids {
		if _, err = tx.Exec("DELETE FROM runs WHERE id=?", id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

package core

import (
	"cmp"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/tedilabs/terrafin/internal/config"
	"github.com/tedilabs/terrafin/internal/project"
)

// The daemon holds its exclusive process lock. VACUUM INTO includes committed
// WAL pages and writes a complete, standalone SQLite database.
func (h *history) backup(dir string) error {
	f, err := os.CreateTemp(dir, "terrafin-v1-*.db")
	if err != nil {
		return err
	}
	path := f.Name()
	if err = f.Close(); err == nil {
		_, err = h.Exec("VACUUM INTO ?", path)
	}
	if err != nil {
		return errors.Join(err, os.Remove(path))
	}
	return checkOwner(path, 0600)
}

type original struct {
	session string
	id      int
}

func legacyRuns(tx *sql.Tx, delay time.Duration, now time.Time) ([]Run, error) {
	rows, err := tx.Query(`SELECT r.session,r.id,r.data,s.data,
  COALESCE((SELECT MAX(e.stamp) FROM events e WHERE e.session=r.session AND e.run=r.id),0)
  FROM runs r JOIN sessions s ON r.session=s.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var runs []Run
	usedAt := map[original]time.Time{}
	for rows.Next() {
		var key original
		var data, meta []byte
		var stamp int64
		if err = rows.Scan(&key.session, &key.id, &data, &meta, &stamp); err != nil {
			return nil, err
		}
		var s struct {
			ID       string
			Updated  time.Time
			Settings config.Settings
		}
		var r Run
		if json.Unmarshal(meta, &s) != nil || s.ID != key.session || !project.ValidName(s.ID) || s.Settings.RetentionDays < 1 ||
			json.Unmarshal(data, &r) != nil || key.id <= 0 || r.ID != key.id || r.Group <= 0 || r.Group > r.ID || r.Parent < 0 || r.Parent >= r.ID {
			return nil, errors.New("invalid legacy history")
		}
		r.Origin = &Origin{Session: s.ID, ID: r.ID, Group: r.Group}
		r.Revision = 1
		r.ArchiveAfter = delay
		r.RetentionDays = s.Settings.RetentionDays
		if r.Commit {
			usedAt[original{s.ID, r.Parent}] = r.Submitted
		}
		if !r.NeedsAttention() {
			r.RetainFrom = s.Updated.UTC()
			settled := r.Ended
			if last := time.Unix(0, stamp); stamp > 0 && last.After(settled) {
				settled = last
			}
			if settled.IsZero() || r.Status == Used || stamp == 0 && (r.Status == Expired || r.Status == Stale || r.Status == Canceled) {
				settled = now
			}
			r.settle(settled)
		}
		runs = append(runs, r)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	slices.SortFunc(runs, func(a, b Run) int {
		return cmp.Or(a.Submitted.Compare(b.Submitted), cmp.Compare(a.Origin.Session, b.Origin.Session), cmp.Compare(a.ID, b.ID))
	})
	mapping := make(map[original]int, len(runs))
	for i, r := range runs {
		mapping[original{r.Origin.Session, r.ID}] = i + 1
	}
	for i := range runs {
		r := &runs[i]
		session := r.Origin.Session
		if t := usedAt[original{session, r.ID}]; r.Status == Used && !t.IsZero() {
			r.Settled = t.UTC()
		}
		r.ID = i + 1
		r.Group = mapping[original{session, r.Group}]
		if r.Group == 0 {
			return nil, errors.New("missing legacy group")
		}
		if r.Parent != 0 {
			r.Parent = mapping[original{session, r.Parent}]
			if r.Parent == 0 {
				return nil, errors.New("missing legacy parent")
			}
		}
	}
	return runs, nil
}

func (h *history) migrate(dir string, delay time.Duration) error {
	if err := h.backup(dir); err != nil {
		return fmt.Errorf("cannot back up run history: %w", err)
	}
	tx, err := h.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	runs, err := legacyRuns(tx, delay, time.Now())
	if err != nil {
		return err
	}
	if _, err = tx.Exec(`
 ALTER TABLE events RENAME TO old_events;
 ALTER TABLE runs RENAME TO old_runs;
 DROP INDEX by_run;
 CREATE TEMP TABLE mapping(session TEXT, old_id INTEGER, new_id INTEGER UNIQUE, PRIMARY KEY(session,old_id));
 ` + schema); err != nil {
		return err
	}
	for _, r := range runs {
		if err = saveRun(tx, r); err != nil {
			return err
		}
		if _, err = tx.Exec("INSERT INTO mapping VALUES(?,?,?)", r.Origin.Session, r.Origin.ID, r.ID); err != nil {
			return err
		}
	}
	if _, err = tx.Exec(`INSERT INTO events(seq,run,stamp,line)
  SELECT e.seq,m.new_id,e.stamp,e.line FROM old_events e
  JOIN mapping m ON e.session=m.session AND e.run=m.old_id ORDER BY e.seq`); err != nil {
		return err
	}
	var valid bool
	err = tx.QueryRow(`SELECT (SELECT count(*) FROM runs)=(SELECT count(*) FROM old_runs)
 AND (SELECT count(*) FROM events)=(SELECT count(*) FROM old_events)
 AND NOT EXISTS (SELECT 1 FROM pragma_foreign_key_check)`).Scan(&valid)
	if err != nil {
		return err
	}
	if !valid {
		return errors.New("history migration lost run or log references")
	}
	if _, err = tx.Exec("DROP TABLE old_events; DROP TABLE old_runs; DROP TABLE sessions; DROP TABLE mapping"); err != nil {
		return err
	}
	return tx.Commit()
}

package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"time"

	tf "github.com/tedilabs/terrafin/internal/terraform"
)

type RestartRun struct {
	ID       int
	Revision uint64
	Action   tf.Action
	Status   Status
	Target   string
	Expires  time.Time
}

type RestartStatus struct {
	Blocking []RestartRun
	Saved    int
}

func (s RestartStatus) Equal(other RestartStatus) bool {
	return s.Saved == other.Saved && slices.Equal(s.Blocking, other.Blocking)
}

// Poll only the committed journal. Opening another daemon connection would
// reset a legacy daemon's idle timer every time we refreshed the popup.
func ReadRestartStatus(ctx context.Context, dir string) (RestartStatus, error) {
	var status RestartStatus
	if err := checkOwner(dir, os.ModeDir|0700); err != nil {
		return status, err
	}
	path := filepath.Join(dir, "terrafin.db")
	if err := checkOwner(path, 0600); err != nil {
		return status, err
	}
	file := url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro"}
	db, err := sql.Open("sqlite", file.String())
	if err != nil {
		return status, err
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, `SELECT id, data FROM (
			SELECT id, data, json_extract(CAST(data AS TEXT), '$.Status') AS status FROM runs
		) WHERE status IN (?, ?, ?, ?)
		ORDER BY CASE status WHEN ? THEN 2 WHEN ? THEN 1 ELSE 0 END, id`,
		Running, Canceling, Queued, Pending, Pending, Queued)
	if err != nil {
		return status, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int
		var b []byte
		if err := rows.Scan(&id, &b); err != nil {
			return status, err
		}
		var r storedRun
		if json.Unmarshal(b, &r) != nil || r.ID != id {
			return status, errors.New("invalid run history")
		}
		if r.Status == Pending && r.Plan != nil {
			status.Saved++
			continue
		}
		status.Blocking = append(status.Blocking, RestartRun{r.ID, r.Revision, r.Action, r.Status, r.Job.Target.Label(), r.Expires.UTC()})
	}
	return status, rows.Err()
}

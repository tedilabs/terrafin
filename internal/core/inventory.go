package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	tf "github.com/tedilabs/terrafin/internal/terraform"
)

// Only these summaries travel to the workspace list. The persistent index
// and any resource attributes stay out of session history and snapshots.
type InventoryStatus struct {
	Ready, Cached, Empty bool
	Managed              int
	Serial               int64
	Checked              time.Time
	Problem              string
}

type inventoryDB struct {
	*sql.DB
	keys   *keyStore
	unlock chan struct{}
}

func openInventory(dir string) (*inventoryDB, error) {
	db, err := privateDB(dir, "inventory.db")
	if err != nil {
		return nil, err
	}
	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS inventory (
        identity TEXT PRIMARY KEY, version TEXT NOT NULL, checked INTEGER NOT NULL,
        managed INTEGER NOT NULL, serial INTEGER NOT NULL, lineage TEXT NOT NULL,
        digest TEXT NOT NULL, addresses BLOB NOT NULL
    );
    CREATE TABLE IF NOT EXISTS cache_key (
        slot INTEGER PRIMARY KEY CHECK(slot=1), id TEXT NOT NULL, seals INTEGER NOT NULL DEFAULT 0
    );
    CREATE TABLE IF NOT EXISTS details (
        identity TEXT PRIMARY KEY, payload BLOB NOT NULL
    );
    CREATE TRIGGER IF NOT EXISTS forget_details AFTER DELETE ON inventory
        BEGIN DELETE FROM details WHERE identity=OLD.identity; END;
    CREATE TRIGGER IF NOT EXISTS replace_details AFTER UPDATE ON inventory
        WHEN NEW.version!=OLD.version OR NEW.digest!=OLD.digest
        BEGIN DELETE FROM details WHERE identity=OLD.identity; END;`)
	if err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return &inventoryDB{DB: db, keys: systemKeys(dir), unlock: make(chan struct{}, 1)}, nil
}

// A missing or unavailable cache costs a live read. It never blocks a run.
func (db *inventoryDB) lookup(ctx context.Context, src tf.StateSource) InventoryStatus {
	s := InventoryStatus{Checked: time.Now(), Empty: src.Empty}
	if src.Empty {
		s.Ready = true
		if db != nil {
			_, _ = db.ExecContext(ctx, "DELETE FROM inventory WHERE identity=? AND checked<=?", src.Key, s.Checked.UnixNano())
		}
		return s
	}
	if db != nil && src.Version != "" {
		err := db.QueryRowContext(ctx, "SELECT managed,serial FROM inventory WHERE identity=? AND version=?", src.Key, src.Version).Scan(&s.Managed, &s.Serial)
		if err == nil {
			s.Ready, s.Cached = true, true
			return s
		}
	}
	idx, err := src.Read(ctx)
	if err != nil {
		return InventoryStatus{Problem: err.Error()}
	}
	s.Ready, s.Managed, s.Serial = true, idx.Managed, idx.Serial
	if db != nil && src.Version != "" {
		addresses, _ := json.Marshal(idx.Resources)
		_, _ = db.ExecContext(ctx, `INSERT INTO inventory(identity,version,checked,managed,serial,lineage,digest,addresses)
        VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(identity) DO UPDATE SET
        version=excluded.version,checked=excluded.checked,managed=excluded.managed,serial=excluded.serial,
        lineage=excluded.lineage,digest=excluded.digest,addresses=excluded.addresses
        WHERE inventory.checked<=excluded.checked`,
			src.Key, src.Version, s.Checked.UnixNano(), idx.Managed, idx.Serial, idx.Lineage, idx.Hash, addresses)
	}
	return s
}

type stateReader interface {
	StateSource(context.Context, tf.Target) (tf.StateSource, error)
}

type check struct {
	cancel context.CancelFunc
	status InventoryStatus
}

func (a *Client) clearInventory(root string) {
	for path, items := range a.inventory {
		if root != "" && path != root {
			continue
		}
		for _, item := range items {
			item.cancel()
		}
		delete(a.inventory, path)
	}
}

// The caller holds the core mutex. A late response can only update its own
// check, never a replacement from a reload or a subsequent state change.
func (a *Client) checkInventory(r executor, targets []tf.Target) {
	reader, ok := r.(stateReader)
	if !ok || len(targets) == 0 {
		return
	}
	c := a.core
	root := targets[0].Root
	if a.inventory[root] == nil {
		a.inventory[root] = map[string]*check{}
	}
	items := a.inventory[root]
	for _, t := range targets {
		if t.Problem != "" {
			continue
		}
		if old := items[t.Workspace]; old != nil {
			old.cancel()
		}
		ctx, cancel := context.WithCancel(context.Background())
		item := &check{cancel: cancel}
		items[t.Workspace] = item
		c.probes.Go(func() {
			defer cancel()
			select {
			case c.probeSlots <- struct{}{}:
				defer func() { <-c.probeSlots }()
			case <-ctx.Done():
				return
			}
			limit, stop := context.WithTimeout(ctx, 2*time.Minute)
			defer stop()
			src, err := reader.StateSource(limit, t)
			var s InventoryStatus
			if err != nil {
				s.Problem = err.Error()
			} else {
				s = c.inventory.lookup(limit, src)
			}
			c.mu.Lock()
			defer c.mu.Unlock()
			if ctx.Err() == nil {
				item.status = s
				c.generation++
			}
		})
	}
}

func (a *Client) inventorySnapshot() map[string]map[string]InventoryStatus {
	result := make(map[string]map[string]InventoryStatus, len(a.inventory))
	for path, items := range a.inventory {
		result[path] = make(map[string]InventoryStatus, len(items))
		for name, item := range items {
			result[path][name] = item.status
		}
	}
	return result
}

// Writers can partially succeed, even on cancellation. Check all live
// aliases using each terminal's own credentials.
func (c *Core) recheckInventory(key string) {
	for a := range c.clients {
		if a.session == nil {
			continue
		}
		for root, targets := range a.session.Workspaces {
			for _, target := range targets {
				if target.Key == key && a.inventory[root] != nil {
					r := c.makeExecutor(a.env, a.session.Settings.LockTimeout, "")
					a.checkInventory(r, []tf.Target{target})
				}
			}
		}
	}
}

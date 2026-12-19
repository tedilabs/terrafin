package core

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	tf "github.com/tedilabs/terrafin/internal/terraform"
)

type detailEntry struct {
	serial             int64
	lineage, hash      string
	addresses, payload []byte
}

func (db *inventoryDB) entry(ctx context.Context, src tf.StateSource) (detailEntry, bool) {
	var e detailEntry
	if db == nil || db.keys == nil || src.Empty || src.Version == "" {
		return e, false
	}
	err := db.QueryRowContext(ctx, `SELECT serial,lineage,digest,addresses,payload
        FROM inventory LEFT JOIN details USING(identity)
        WHERE identity=? AND version=?`, src.Key, src.Version).Scan(&e.serial, &e.lineage, &e.hash, &e.addresses, &e.payload)
	return e, err == nil
}

// Only the ciphertext goes to SQLite. Include the renderer and index in
// the authenticated context so a different checkout cannot reuse old masks.
func (e detailEntry) aad(id string, src tf.StateSource, binding string) []byte {
	b, _ := json.Marshal([]any{"terrafin/details/v1", id, src.Key, src.Version, e.serial, e.lineage, e.hash, sha256.Sum256(e.addresses), binding})
	return b
}

func (db *inventoryDB) ReadDetails(ctx context.Context, src tf.StateSource, binding string) ([]tf.Resource, error) {
	e, ok := db.entry(ctx, src)
	if !ok || len(e.payload) == 0 {
		return nil, nil
	}
	key := db.key(ctx, false)
	if key.aead == nil {
		return nil, errors.New("cache key unavailable")
	}
	if len(e.payload) < key.aead.Overhead() {
		return nil, nil
	}
	plaintext, err := key.aead.Open(nil, nil, e.payload, e.aad(key.id, src, binding))
	if err != nil {
		return nil, nil
	}
	defer clear(plaintext)
	var rows []tf.Resource
	if json.Unmarshal(plaintext, &rows) != nil || len(rows) == 0 {
		return nil, nil
	}
	return rows, nil
}

func (db *inventoryDB) StoreDetails(ctx context.Context, src tf.StateSource, binding string, rows []tf.Resource) bool {
	e, ok := db.entry(ctx, src)
	// A live inspection may be the first observation of an external write.
	if !ok && db != nil && db.keys != nil && src.Read != nil && src.Version != "" && db.lookup(ctx, src).Ready {
		e, ok = db.entry(ctx, src)
	}
	if !ok || len(rows) == 0 {
		return false
	}
	var addresses []tf.Address
	if json.Unmarshal(e.addresses, &addresses) != nil || len(addresses) != len(rows) {
		return false
	}
	slices.SortFunc(addresses, func(a, b tf.Address) int { return strings.Compare(a.Address, b.Address) })
	for i, a := range addresses {
		if rows[i].Address != a.Address {
			return false
		}
	}
	key := db.key(ctx, true)
	if key.aead == nil {
		return false
	}
	// Reserve a seal before use, including attempts lost to cancellation.
	res, err := db.ExecContext(ctx, "UPDATE cache_key SET seals=seals+1 WHERE id=? AND seals>=0 AND seals<4294967295", key.id)
	if err != nil {
		return false
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return false
	}
	plaintext, err := json.Marshal(rows)
	if err != nil {
		return false
	}
	defer clear(plaintext)
	ciphertext := key.aead.Seal(nil, nil, plaintext, e.aad(key.id, src, binding))
	res, err = db.ExecContext(ctx, `INSERT OR REPLACE INTO details(identity,payload)
        SELECT identity,? FROM inventory WHERE identity=? AND version=? AND digest=?`, ciphertext, src.Key, src.Version, e.hash)
	if err != nil {
		return false
	}
	n, _ := res.RowsAffected()
	return n == 1
}

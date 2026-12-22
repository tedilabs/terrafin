package core

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"time"

	"github.com/zalando/go-keyring"
)

const keyService = "io.tedilabs.terrafin.state"

type keyStore struct {
	get    func(service, id string) (string, error)
	set    func(service, id, value string) error
	remove func(service, id string) error
}

// A demo, test or custom HOME must never prompt for or alter credentials
// in the user's real desktop session.
func systemKeys(dir string) *keyStore {
	account, err := user.LookupId(strconv.Itoa(os.Geteuid()))
	if err != nil || account.HomeDir == "" {
		return nil
	}
	actual, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil
	}
	expected, err := filepath.EvalSymlinks(filepath.Join(account.HomeDir, ".local", "state", "terrafin"))
	if err != nil || actual != expected {
		return nil
	}
	if runtime.GOOS == "linux" && os.Getenv("DBUS_SESSION_BUS_ADDRESS") == "" && os.Getenv("XDG_RUNTIME_DIR") == "" {
		return nil
	}
	return &keyStore{get: keyring.Get, set: keyring.Set, remove: keyring.Delete}
}

// Each cache uses its own database and OS keyring service. SQLite holds
// only the key fingerprint and nonce budget.
type keySlot struct {
	*sql.DB
	service string
	keys    *keyStore
	unlock  chan struct{}
}

func newKeySlot(db *sql.DB, service string, keys *keyStore) (keySlot, error) {
	_, err := db.Exec(`CREATE TABLE IF NOT EXISTS cache_key (
        slot INTEGER PRIMARY KEY CHECK(slot=1), id TEXT NOT NULL, seals INTEGER NOT NULL DEFAULT 0
    )`)
	return keySlot{DB: db, service: service, keys: keys, unlock: make(chan struct{}, 1)}, err
}

// Reserve uses before sealing, including attempts lost to cancellation.
func (db *keySlot) reserve(ctx context.Context, id string, count int) bool {
	res, err := db.ExecContext(ctx, "UPDATE cache_key SET seals=seals+? WHERE id=? AND seals>=0 AND seals<=4294967295-?", count, id, count)
	if err != nil {
		return false
	}
	n, _ := res.RowsAffected()
	return n == 1
}

type cacheKey struct {
	id   string
	aead cipher.AEAD
}

// Limit a stuck keychain prompt to a single outstanding OS operation.
func (db *keySlot) key(ctx context.Context, create bool) cacheKey {
	if db.keys == nil || ctx.Err() != nil {
		return cacheKey{}
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	select {
	case db.unlock <- struct{}{}:
	case <-ctx.Done():
		return cacheKey{}
	}
	done := make(chan cacheKey, 1)
	go func() {
		defer func() { <-db.unlock }()
		done <- db.loadKey(ctx, create)
	}()
	select {
	case k := <-done:
		return k
	case <-ctx.Done():
		return cacheKey{}
	}
}

func keyID(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func (db *keySlot) loadKey(ctx context.Context, create bool) cacheKey {
	var id string
	err := db.QueryRowContext(ctx, "SELECT id FROM cache_key WHERE slot=1").Scan(&id)
	fresh := errors.Is(err, sql.ErrNoRows) && create
	if fresh {
		raw := make([]byte, 32)
		defer clear(raw)
		if _, err = rand.Read(raw); err != nil {
			return cacheKey{}
		}
		id = keyID(raw)
		if db.keys.set(db.service, id, base64.StdEncoding.EncodeToString(raw)) != nil {
			return cacheKey{}
		}
		// Roll back only the item we just created if verification or the
		// initial SQLite insert fails. Never remove an existing key.
		defer func() {
			if fresh && db.keys.remove != nil {
				_ = db.keys.remove(db.service, id)
			}
		}()
	} else if err != nil || len(id) != 64 {
		return cacheKey{}
	}
	if _, err = hex.DecodeString(id); err != nil || ctx.Err() != nil {
		return cacheKey{}
	}
	// Never generate a replacement for an existing ID, even on ErrNotFound.
	value, err := db.keys.get(db.service, id)
	if err != nil || ctx.Err() != nil {
		return cacheKey{}
	}
	raw, err := base64.StdEncoding.DecodeString(value)
	defer clear(raw)
	if err != nil || len(raw) != 32 || keyID(raw) != id {
		return cacheKey{}
	}
	if fresh {
		if _, err = db.ExecContext(ctx, "INSERT INTO cache_key(slot,id) VALUES(1,?)", id); err != nil {
			return cacheKey{}
		}
		fresh = false
	}
	block, err := aes.NewCipher(raw)
	if err != nil {
		return cacheKey{}
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return cacheKey{}
	}
	return cacheKey{id, aead}
}

package core

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tedilabs/terrafin/internal/config"
	tf "github.com/tedilabs/terrafin/internal/terraform"
)

type testKeys struct {
	mu          sync.Mutex
	id, secret  string
	saves, gets int
	denied      bool
}

func (k *testKeys) store() *keyStore {
	return k.forService(keyService)
}

func (k *testKeys) forService(name string) *keyStore {
	return &keyStore{
		set: func(service, id, value string) error {
			k.mu.Lock()
			defer k.mu.Unlock()
			if k.denied || service != name {
				return errors.New("PRIVATE_FAILURE")
			}
			k.saves++
			k.id, k.secret = id, value
			return nil
		},
		get: func(service, id string) (string, error) {
			k.mu.Lock()
			defer k.mu.Unlock()
			k.gets++
			if k.denied || service != name || id != k.id {
				return "", errors.New("PRIVATE_FAILURE")
			}
			return k.secret, nil
		},
	}
}

func testVersion(key, version string) tf.StateSource {
	return tf.StateSource{Key: key, Version: version, Read: func(context.Context) (tf.Inventory, error) {
		return tf.Inventory{Managed: 1, Serial: 15, Lineage: "first", Hash: strings.Repeat("a", 64), Resources: []tf.Address{{Address: "resource.example", Type: "resource"}}}, nil
	}}
}
func TestEncryptedDetailsBoundToVersionAndContext(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	ring := &testKeys{}
	open := func() *inventoryDB {
		db, err := openInventory(dir)
		if err != nil {
			t.Fatal(err)
		}
		if db.keys != nil {
			t.Fatal("temporary home used system key store")
		}
		db.keys = ring.store()
		return db
	}
	db := open()
	ctx := t.Context()
	a, b := testVersion("first", "etag"), testVersion("second", "etag")
	for _, src := range []tf.StateSource{a, b} {
		if s := db.lookup(ctx, src); !s.Ready {
			t.Fatal(s)
		}
	}
	rows := []tf.Resource{{Address: "resource.example", Details: `{"token":"DETAIL_SECRET","pw":"(sensitive)"}`}}
	const binding = "PRIVATE_CONTEXT"
	if got, err := db.ReadDetails(ctx, a, binding); err != nil || got != nil || ring.gets != 0 || ring.saves != 0 {
		t.Fatal("accessed key store on a cold miss")
	}
	if !db.StoreDetails(ctx, a, binding, rows) || ring.saves != 1 || ring.gets == 0 {
		t.Fatal("unable to save after checking the new key")
	}
	get := func(src tf.StateSource, binding string, want bool) {
		t.Helper()
		got, err := db.ReadDetails(ctx, src, binding)
		if err != nil || (got != nil) != want || want && !slices.Equal(rows, got) {
			t.Fatalf("unexpected hit %t for %s: %v", got != nil, src.Key, err)
		}
	}
	get(a, binding, true)
	get(b, binding, false)
	get(a, "other", false)
	get(testVersion("first", "other"), binding, false)
	raw, err := base64.StdEncoding.DecodeString(ring.secret)
	if err != nil || len(raw) != 32 || ring.id == "" {
		t.Fatal("invalid stored key")
	}
	for _, pattern := range []string{"*.db*", "*.journal"} {
		files, _ := filepath.Glob(filepath.Join(dir, pattern))
		for _, file := range files {
			data, e := os.ReadFile(file)
			if e != nil {
				t.Fatal(e)
			}
			for _, secret := range [][]byte{[]byte("DETAIL_SECRET"), []byte(binding), []byte(ring.secret), raw} {
				if bytes.Contains(data, secret) {
					t.Fatalf("secret in %s", file)
				}
			}
		}
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db = open()
	defer func() { _ = db.Close() }()
	get(a, binding, true)
	read := func() []byte {
		var p []byte
		if e := db.QueryRow("SELECT payload FROM details WHERE identity=?", a.Key).Scan(&p); e != nil {
			t.Fatal(e)
		}
		return p
	}
	old := read()
	if !db.StoreDetails(ctx, a, binding, rows) || bytes.Equal(old, read()) {
		t.Fatal("nonce was reused")
	}
	if _, err = db.Exec("INSERT INTO details(identity,payload) VALUES(?,?)", b.Key, old); err != nil {
		t.Fatal(err)
	}
	get(b, binding, false)
	old[len(old)-1] ^= 1
	if _, err = db.Exec("UPDATE details SET payload=? WHERE identity=?", old, a.Key); err != nil {
		t.Fatal(err)
	}
	get(a, binding, false)
	ring.denied = true
	if db.StoreDetails(ctx, a, binding, rows) {
		t.Fatal("key store denied")
	}
	ring.denied = false
	key := ring.secret
	ring.secret = base64.StdEncoding.EncodeToString(make([]byte, 32))
	if db.StoreDetails(ctx, a, binding, rows) {
		t.Fatal("wrong key used")
	}
	ring.secret = ""
	if db.StoreDetails(ctx, a, binding, rows) || ring.saves != 1 {
		t.Fatal("lost key overwritten")
	}
	ring.secret = key
	if !db.StoreDetails(ctx, a, binding, rows) {
		t.Fatal("key did not recover")
	}
	if s := db.lookup(ctx, testVersion(a.Key, "new")); !s.Ready {
		t.Fatal(s)
	}
	get(a, binding, false)
	if e := db.QueryRow("SELECT payload FROM details WHERE identity=?", a.Key).Scan(new([]byte)); !errors.Is(e, sql.ErrNoRows) {
		t.Fatal("obsolete details retained", e)
	}
	if _, err = db.Exec("UPDATE cache_key SET seals=4294967295"); err != nil {
		t.Fatal(err)
	}
	if db.StoreDetails(ctx, b, binding, rows) {
		t.Fatal("exceeded GCM key limit")
	}
}

func TestKeyStoreCancellationAndNoPlaintextFallback(t *testing.T) {
	db, err := openInventory(filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	ctx := t.Context()
	src := testVersion("a", "one")
	db.lookup(ctx, src)
	rows := []tf.Resource{{Address: "resource.example", Details: "SECRET"}}
	if db.StoreDetails(ctx, src, "v1", rows) {
		t.Fatal("saved with no key store")
	}
	started, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	db.keys = &keyStore{set: func(_, _, _ string) error {
		close(started)
		<-release
		return errors.New("denied")
	}}
	canceled, cancel := context.WithCancel(ctx)
	defer cancel()
	result := make(chan bool, 1)
	go func() { result <- db.StoreDetails(canceled, src, "v1", rows) }()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("no key request")
	}
	cancel()
	select {
	case stored := <-result:
		if stored {
			t.Fatal("saved after cancel")
		}
	case <-time.After(time.Second):
		t.Fatal("key prompt blocked worker")
	}
	var count int
	if err = db.QueryRow("SELECT count(*) FROM details").Scan(&count); err != nil || count != 0 {
		t.Fatal(count, err)
	}
}

func TestStateInspectionCachesOnlyMaskedResources(t *testing.T) {
	bin, err := exec.LookPath("terraform")
	if err != nil {
		t.Skip("Terraform CLI unavailable")
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "project")
	if err = os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	main := `resource "terraform_data" "example" {
  input = sensitive("SENTINEL_SECRET")
}
resource "terraform_data" "other" {
  input = "DETAIL_SECRET"
}`
	if err = os.WriteFile(filepath.Join(root, "main.tf"), []byte(main), 0600); err != nil {
		t.Fatal(err)
	}
	env := []string{"HOME=" + base, "PATH=" + filepath.Dir(bin) + ":/usr/bin:/bin", "CHECKPOINT_DISABLE=1"}
	for _, args := range [][]string{{"init", "-input=false"}, {"apply", "-input=false", "-auto-approve"}} {
		cmd := exec.CommandContext(t.Context(), bin, args...)
		cmd.Dir, cmd.Env = root, env
		if err = cmd.Run(); err != nil {
			t.Fatal(err)
		}
	}
	dir := filepath.Join(base, "data")
	c, err := Open(dir, config.Defaults())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	ring := &testKeys{}
	c.inventory.keys = ring.store()
	a := c.Connect(env)
	defer a.Close()
	if err = a.Start(t.Context(), root, "", false, config.Settings{MaxParallel: 1, LockTimeout: time.Second, RetentionDays: 1}); err != nil {
		t.Fatal(err)
	}
	if err = a.Load(t.Context(), root); err != nil {
		t.Fatal(err)
	}
	c.probes.Wait()
	snap, err := a.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if ring.saves+ring.gets != 0 {
		t.Fatal("startup accessed credential store")
	}
	z := rig{T: t, Core: c, root: root}
	job := tf.Job{Target: snap.Workspaces[root][0], Action: tf.State}
	read := func(req, want string) int {
		t.Helper()
		id := z.send(a, req, job)[0]
		run := z.wait(a, id, Succeeded)
		if run.StateCache != want {
			t.Fatalf("%s: want %s, got %+v", req, want, run)
		}
		d, err := a.Inspect(t.Context(), id)
		if err != nil || d.StateVersion == "" || len(d.Resources) != 2 || !strings.Contains(d.Resources[0].Details, "(sensitive)") || !strings.Contains(d.Resources[1].Details, "DETAIL_SECRET") {
			t.Fatal("incorrect masked state view", err)
		}
		events, err := a.Events(id, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, event := range events {
			if strings.Contains(event.Line, "SECRET") || want == "verified cache" && strings.Contains(event.Line, "Initializing") {
				t.Fatal("leaked data or initialized on cache hit")
			}
		}
		return id
	}
	read("first", "encrypted locally")
	cached := read("second", "verified cache")
	if err = os.WriteFile(filepath.Join(root, "main.tf"), []byte(main+"\n# provider inputs changed"), 0600); err != nil {
		t.Fatal(err)
	}
	read("inputs", "encrypted locally")
	// Replace the state at the same serial while the workspace is open.
	path := filepath.Join(root, "terraform.tfstate")
	f, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, append(f, '\n'), 0600); err != nil {
		t.Fatal(err)
	}
	rejectChange := func(req string, id int) {
		t.Helper()
		change := tf.Job{Target: job.Target, Action: tf.Taint, Addresses: []string{"terraform_data.example"}}
		ids, err := a.Submit(t.Context(), Batch{Request: req, StateRead: id, Jobs: []tf.Job{change}})
		if err != nil {
			t.Fatal(err)
		}
		out := z.wait(a, ids[0], Failed)
		if out.Result != tf.ErrStateSelection.Error() || out.Backup != "" {
			t.Fatal("did not reject stale preview", out.Result)
		}
		if _, err := a.Inspect(t.Context(), id); err == nil {
			t.Fatal("stale read remained available")
		}
	}
	rejectChange("same serial", cached)
	read("external", "encrypted locally")
	read("after replacement", "verified cache")
	ring.mu.Lock()
	gets := ring.gets
	ring.denied = true
	ring.mu.Unlock()
	read("locked", "memory only")
	ring.mu.Lock()
	attempts := ring.gets - gets
	ring.denied = false
	ring.mu.Unlock()
	if attempts != 1 {
		t.Errorf("denied key prompted %d times for one inspection", attempts)
	}
	id := read("unlocked", "verified cache")
	cmd := exec.CommandContext(t.Context(), bin, "apply", "-auto-approve", "-input=false", "-replace=terraform_data.example")
	cmd.Dir, cmd.Env = root, env
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	rejectChange("same address", id)
	if data, err := os.ReadFile(path); err != nil || bytes.Contains(data, []byte("tainted")) {
		t.Fatal("replacement unexpectedly tainted", err)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.db*"))
	for _, file := range files {
		b, e := os.ReadFile(file)
		if e != nil || bytes.Contains(b, []byte("DETAIL_SECRET")) || bytes.Contains(b, []byte("SENTINEL_SECRET")) {
			t.Fatal("private detail in DB or WAL", e)
		}
	}
}

func TestFreshKeyVerificationRollback(t *testing.T) {
	db, err := openInventory(filepath.Join(t.TempDir(), "private"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var created, removed string
	db.keys = &keyStore{
		set:    func(_, id, _ string) error { created = id; return nil },
		get:    func(_, _ string) (string, error) { return "", errors.New("denied") },
		remove: func(_, id string) error { removed = id; return nil },
	}
	if key := db.key(t.Context(), true); key.aead != nil || created == "" || removed != created {
		t.Fatal("did not roll back unverified key")
	}
	var n int
	if err = db.QueryRow("SELECT count(*) FROM cache_key").Scan(&n); err != nil || n != 0 {
		t.Fatal("committed unverified key")
	}
}

func TestCanceledInitialSaveDoesNotRegisterAKey(t *testing.T) {
	db, err := openInventory(filepath.Join(t.TempDir(), "private"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var saved, removed, secret string
	db.keys = &keyStore{
		set: func(_, id, value string) error {
			saved, secret = id, value
			cancel()
			return nil
		},
		get: func(_, _ string) (string, error) {
			t.Error("requested a second prompt after cancel")
			return secret, nil
		},
		remove: func(_, id string) error { removed = id; return nil },
	}
	if key := db.loadKey(ctx, true); key.aead != nil || saved == "" || removed != saved {
		t.Fatal("late save survived cancellation")
	}
	var n int
	if err = db.QueryRow("SELECT count(*) FROM cache_key").Scan(&n); err != nil || n != 0 {
		t.Fatal("stored a key pointer after cancellation")
	}
}

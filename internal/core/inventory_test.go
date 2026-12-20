package core

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/tedilabs/terrafin/internal/config"
	tf "github.com/tedilabs/terrafin/internal/terraform"
)

func TestInventoryVersionAndPhysicalKey(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private")
	db, err := openInventory(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	reads := 0
	src := tf.StateSource{Key: "first", Version: "tag-a", Read: func(ctx context.Context) (tf.Inventory, error) {
		reads++
		return tf.Inventory{Serial: 42, Lineage: "lineage", Hash: strings.Repeat("1", 64), Managed: reads, Resources: []tf.Address{{Address: "kind.first", Type: "kind"}}}, nil
	}}
	check := func(n int, hit bool) {
		t.Helper()
		status := db.lookup(ctx, src)
		if status.Problem != "" || !status.Ready || status.Managed != n || status.Serial != 42 || status.Cached != hit || status.Checked.IsZero() {
			t.Fatalf("%+v reads %d", status, reads)
		}
	}
	check(1, false)
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = openInventory(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	check(1, true)
	src.Version = "tag-b"
	check(2, false)
	src.Key = "second"
	check(3, false)
	src.Key = "first"
	check(2, true)
	src.Empty = true
	if s := db.lookup(ctx, src); !s.Ready || !s.Empty || s.Managed != 0 {
		t.Fatalf("%+v", s)
	}
	src.Empty = false
	check(4, false)
	if reads != 4 {
		t.Fatal(reads)
	}
}

func TestInventoryLoadIsIndependentOfRunHistory(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(t.TempDir(), "data")
	if err := os.WriteFile(filepath.Join(root, "main.tf"), []byte("terraform {}"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, ws := range []string{"dev", "prod"} {
		dir := filepath.Join(root, "terraform.tfstate.d", ws)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		state := `{"version":4,"serial":7,"lineage":"lineage","resources":[{"mode":"managed","type":"kind","name":"name","instances":[{"attributes":{"password":"MY_SECRET"}}]}]}`
		if ws == "dev" {
			state = "MY_SECRET_BAD_STATE"
		}
		if err := os.WriteFile(filepath.Join(dir, "terraform.tfstate"), []byte(state), 0600); err != nil {
			t.Fatal(err)
		}
	}
	c, err := Open(data, config.Defaults())
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if e := c.Close(); e != nil {
			t.Error(e)
		}
	}()
	a := c.Connect(nil)
	defer a.Close()
	if err = a.Start(t.Context(), root, "", false, config.Settings{MaxParallel: 1, LockTimeout: time.Second, RetentionDays: 30}); err != nil {
		t.Fatal(err)
	}
	for _, warm := range []bool{false, true} {
		if err = a.Load(t.Context(), root); err != nil {
			t.Fatal(err)
		}
		until := time.Now().Add(3 * time.Second)
		for {
			snap, e := a.Snapshot()
			if e != nil {
				t.Fatal(e)
			}
			statuses := snap.Inventory[root]
			if statuses["prod"].Ready && statuses["default"].Ready && statuses["dev"].Problem != "" {
				if !statuses["default"].Empty || statuses["prod"].Cached != warm || statuses["prod"].Serial != 7 || statuses["prod"].Managed != 1 || len(snap.Runs) != 0 {
					t.Fatalf("%+v", statuses)
				}
				got, _ := json.Marshal(snap)
				if strings.Contains(string(got), "MY_SECRET") {
					t.Fatal("state leaked into snapshot")
				}
				break
			}
			if time.Now().After(until) {
				t.Fatalf("waiting for inventory: %+v", statuses)
			}
			time.Sleep(time.Millisecond)
		}
	}
	files, err := filepath.Glob(filepath.Join(data, "*.db*"))
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range files {
		b, e := os.ReadFile(path)
		if e != nil || strings.Contains(string(b), "MY_SECRET") {
			t.Fatalf("unexpected database contents %s: %v", path, e)
		}
		if e := checkOwner(path, 0600); e != nil {
			t.Fatal(e)
		}
	}
	if err := a.Rescan(t.Context()); err != nil {
		t.Fatal(err)
	}
	if s, e := a.Snapshot(); e != nil || len(s.Inventory) != 0 {
		t.Fatal("rescan retained inventory")
	}
}

type inventoryProbe struct {
	probe
	count   int
	started chan context.Context
}

func (p inventoryProbe) List(ctx context.Context, root string) ([]tf.Target, error) {
	ts := make([]tf.Target, p.count)
	for i := range ts {
		ws := strconv.Itoa(i)
		ts[i] = tf.Target{Root: root, Backend: "local", Key: "file" + ws, Workspace: ws}
	}
	return ts, nil
}

func (p inventoryProbe) StateSource(ctx context.Context, t tf.Target) (tf.StateSource, error) {
	select {
	case p.started <- ctx:
	case <-ctx.Done():
		return tf.StateSource{}, ctx.Err()
	}
	<-ctx.Done()
	return tf.StateSource{}, ctx.Err()
}

func TestInventoryConcurrencyCancellationAndDisabledCache(t *testing.T) {
	z := setup(t)
	started := make(chan context.Context, 20)
	z.makeExecutor = func(env []string, d time.Duration, slot string) executor {
		return inventoryProbe{count: 20, started: started}
	}
	a := z.client("one", 1)
	defer a.Close()
	var active []context.Context
	for range 4 {
		select {
		case ctx := <-started:
			active = append(active, ctx)
		case <-time.After(3 * time.Second):
			t.Fatal("probes did not run concurrently")
		}
	}
	select {
	case <-started:
		t.Fatal("too many simultaneous reads")
	default:
	}
	s, err := a.Snapshot()
	if err != nil || len(s.Runs) != 0 || len(s.Inventory[z.root]) != 20 {
		t.Fatal("blocked snapshot or user-visible checks")
	}
	if err = a.Rescan(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, ctx := range active {
		select {
		case <-ctx.Done():
		case <-time.After(2 * time.Second):
			t.Fatal("orphan after rescan")
		}
	}
	// An unsafe cache path cannot be used, but live reads must still work.
	dir := filepath.Join(t.TempDir(), "private")
	if err = PrivateDir(dir); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(filepath.Join(dir, "terrafin.db"), filepath.Join(dir, "inventory.db")); err != nil {
		t.Fatal(err)
	}
	c, err := Open(dir, config.Defaults())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	if c.inventory != nil {
		t.Fatal("unsafe cache was opened")
	}
	status := c.inventory.lookup(t.Context(), tf.StateSource{Key: "one", Version: "v1", Read: func(context.Context) (tf.Inventory, error) {
		return tf.Inventory{Managed: 123}, nil
	}})
	if status.Managed != 123 || !status.Ready || status.Cached {
		t.Fatal(status)
	}
}

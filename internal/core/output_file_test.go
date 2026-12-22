package core

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tf "github.com/tedilabs/terrafin/internal/terraform"
)

func outputFixture(t *testing.T, dir string, keys *keyStore, runs ...Run) *outputCache {
	t.Helper()
	db, err := privateDB(dir, "terrafin.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	c := &outputCache{}
	c.open(dir, db, keys, runs)
	t.Cleanup(c.close)
	return c
}

func TestEncryptedRunOutput(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	ring := &testKeys{}
	keys := ring.forService(outputKeyService)
	c := outputFixture(t, dir, keys)
	if ring.gets != 0 || ring.saves != 0 {
		t.Fatal("discovery prompted for output key")
	}
	line := tf.OutputLine{Command: "apply", Text: "PRIVATE-OUTPUT-한글", Stderr: true, Clipped: true}
	c.add(1, line)
	c.add(1, tf.OutputLine{Command: "apply"})
	if got := c.read(1, 0); len(got.Lines) != 2 || got.Lines[0] != line {
		t.Fatal("missing live output")
	}
	run := Run{ID: 1, Ended: time.Now()}
	c.finish(1, run.Ended)
	c.close()
	path := c.path(1)
	data, err := os.ReadFile(path)
	if err != nil || len(data) == 0 || bytes.Contains(data, []byte("PRIVATE-OUTPUT")) {
		t.Fatal("missing or unprotected output", err)
	}
	if checkOwner(filepath.Dir(path), os.ModeDir|0700) != nil || checkOwner(path, 0600) != nil {
		t.Fatal("not private")
	}
	if ring.saves != 1 || ring.gets != 1 {
		t.Fatal("expected one verified key")
	}
	c = outputFixture(t, dir, keys, run)
	got := c.read(1, 0)
	if !got.Encrypted || len(got.Lines) != 2 || got.Lines[0] != line || got.Lines[1].Text != "" {
		t.Fatal("lost encrypted log after restart")
	}
	if len(c.read(1, 2).Lines) != 0 {
		t.Fatal("duplicate tail")
	}
	if err := os.WriteFile(c.path(2), data, 0600); err != nil {
		t.Fatal(err)
	}
	data[len(data)/2] ^= 1
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	c = outputFixture(t, dir, keys, run, Run{ID: 2, Ended: run.Ended})
	for _, id := range []int{1, 2} {
		if out := c.read(id, 0); len(out.Lines) != 0 || out.Problem == "" {
			t.Fatalf("accepted corrupt or swapped output for #%d", id)
		}
	}
}

func TestOutputCompressionAndPages(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "store")
	c := outputFixture(t, dir, (&testKeys{}).forService(outputKeyService))
	line := tf.OutputLine{Command: "plan", Text: strings.Repeat("provider.terraform/resource ", 150)}
	c.add(1, line)
	c.waitKey()
	const n = 520
	for i := 1; i < n; i++ {
		c.add(1, line)
	}
	c.finish(1, time.Now())
	file, err := os.Stat(c.path(1))
	if err != nil || file.Size() >= int64(n*len(line.Text)/4) {
		t.Fatal("expected compressed blocks", err)
	}
	tail := c.read(1, 0)
	if tail.Before == 0 || tail.Skipped+int64(len(tail.Lines)) != n || len(tail.Lines) > 90 {
		t.Fatal("expected bounded last page", tail.Skipped, len(tail.Lines))
	}
	for tail.Before != 0 {
		prev := c.page(1, 0, OutputPage{Offset: tail.Before})
		if prev.Skipped+int64(len(prev.Lines)) != tail.Skipped || prev.Next != tail.Before || prev.Before >= tail.Before {
			t.Fatal("gap or overlap paging backwards")
		}
		tail = prev
	}
	if tail.Skipped != 0 {
		t.Fatal(tail.Skipped)
	}
	for tail.Next != 0 {
		next := c.page(1, 0, OutputPage{Offset: tail.Next, Forward: true})
		if next.Skipped != tail.Skipped+int64(len(tail.Lines)) || next.Before != tail.Next || len(next.Lines) == 0 {
			t.Fatal("gap or overlap paging forwards")
		}
		tail = next
	}
	if tail.Skipped+int64(len(tail.Lines)) != n {
		t.Fatal("missing end")
	}
}

func TestOutputExpiryAndDiskBudget(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "store")
	keys := (&testKeys{}).forService(outputKeyService)
	c := outputFixture(t, dir, keys)
	now := time.Now()
	add := func(id int, ended time.Time) {
		c.add(id, tf.OutputLine{Command: "plan", Text: "example"})
		c.waitKey()
		c.finish(id, ended)
	}
	missing := func(id int) {
		t.Helper()
		if _, err := os.Stat(c.path(id)); !os.IsNotExist(err) || len(c.read(id, 0).Lines) > 0 {
			t.Fatalf("still retained #%d", id)
		}
	}
	add(1, now.Add(-time.Hour))
	add(2, now)
	c.limit = c.used
	add(3, now)
	missing(1)
	if c.used > c.limit || len(c.read(2, 0).Lines) != 1 || len(c.read(3, 0).Lines) != 1 {
		t.Fatal("wrong eviction order", c.used)
	}
	c.add(4, tf.OutputLine{Command: "init", Text: "active"})
	c.remove(3)
	missing(3)
	c.expire(now.Add(outputAge))
	missing(2)
	if len(c.read(4, 0).Lines) != 1 || c.used != 0 {
		t.Fatal("expired active run or leaked file")
	}
	c.finish(4, now)
	add(5, now)
	c.close()
	// A daemon can be gone for longer than the retention period. #5
	// represents a journal entry already pruned while the cache was offline.
	c = outputFixture(t, dir, keys, Run{ID: 4, Ended: now.Add(-outputAge)})
	missing(4)
	missing(5)
}

func TestOutputKeyringDelayAndFailure(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "store")
	locked := make(chan struct{})
	resume := make(chan struct{})
	ring := &testKeys{}
	keys := ring.forService(outputKeyService)
	save := keys.set
	keys.set = func(s, id, value string) error { close(locked); <-resume; return save(s, id, value) }
	c := outputFixture(t, dir, keys)
	line := tf.OutputLine{Command: "plan", Text: "PRIVATE-TEST-OUTPUT"}
	c.add(1, line)
	<-locked
	pending := c.read(1, 0)
	c.finish(1, time.Now())
	close(resume)
	c.waitKey()
	if !pending.Saving || len(pending.Lines) != 1 || !c.read(1, 0).Encrypted {
		t.Fatal("lost output while opening keyring")
	}
	c.close()
	ring.denied = true
	c = outputFixture(t, dir, keys, Run{ID: 1, Ended: time.Now()})
	if out := c.read(1, 0); len(out.Lines) != 0 || out.Problem == "" || strings.Contains(out.Problem, "PRIVATE") {
		t.Fatal("locked output exposed")
	}
	for range 400 {
		c.add(2, tf.OutputLine{Command: "apply", Text: strings.Repeat("x", 1024)})
	}
	c.add(2, line)
	c.finish(2, time.Now())
	out := c.read(2, 0)
	if out.Encrypted || out.Saving || out.Skipped == 0 || out.Lines[len(out.Lines)-1] != line || c.size > outputPageSize {
		t.Fatal("unbounded or lost fallback")
	}
	if _, err := os.Stat(c.path(2)); !os.IsNotExist(err) || ring.saves != 1 {
		t.Fatal("created a file or replaced a key")
	}
	c.close()
	ring.denied = false
	c = outputFixture(t, dir, keys, Run{ID: 1, Ended: time.Now()}, Run{ID: 2, Ended: time.Now()})
	if len(c.read(1, 0).Lines) != 1 || len(c.read(2, 0).Lines) != 0 {
		t.Fatal("unexpected persistence across a locked keyring")
	}
	files, err := filepath.Glob(filepath.Join(dir, "terrafin.db*"))
	if err != nil || len(files) == 0 {
		t.Fatal(err)
	}
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil || bytes.Contains(data, []byte(ring.secret)) || bytes.Contains(data, []byte(line.Text)) {
			t.Fatal("private data reached SQLite", err)
		}
	}
}

func TestOutputRefusesUnsafeFiles(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "store")
	c := outputFixture(t, dir, (&testKeys{}).forService(outputKeyService))
	target := filepath.Join(dir, "other")
	if err := os.WriteFile(target, []byte("unrelated"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, c.path(1)); err != nil {
		t.Fatal(err)
	}
	c.add(1, tf.OutputLine{Text: "do not append"})
	c.waitKey()
	c.finish(1, time.Now())
	if out := c.read(1, 0); out.Encrypted || out.Saving || len(out.Lines) != 1 {
		t.Fatal("write failure should preserve the live tail")
	}
	c.remove(1)
	if data, err := os.ReadFile(target); err != nil || string(data) != "unrelated" {
		t.Fatal("followed symlink")
	}
	if _, err := c.slot.Exec("UPDATE cache_key SET seals=4294967295"); err != nil {
		t.Fatal(err)
	}
	c.seals = 0
	c.add(2, tf.OutputLine{Text: "budget exhausted"})
	c.finish(2, time.Now())
	if _, err := os.Stat(c.path(2)); !os.IsNotExist(err) || c.read(2, 0).Encrypted {
		t.Fatal("exceeded seal budget")
	}
}

func TestLiveOutputLargeLines(t *testing.T) {
	c := outputFixture(t, filepath.Join(t.TempDir(), "store"), (&testKeys{}).forService(outputKeyService))
	line := tf.OutputLine{Command: "apply", Text: strings.Repeat("x", 1<<20), Clipped: true}
	for id := 1; id <= 10; id++ {
		c.add(id, tf.OutputLine{Command: "init", Text: "hello"})
		c.waitKey()
		c.add(id, line)
	}
	for id := 1; id <= 10; id++ {
		c.finish(id, time.Now())
		out := c.read(id, 1)
		if len(out.Lines) != 1 || out.Lines[0] != line || out.Problem != "" {
			t.Fatalf("missing long line from #%d: %s", id, out.Problem)
		}
	}
}

func TestOutputRawTailSkipsLargeSavedDiff(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	keys := (&testKeys{}).forService(outputKeyService)
	c := outputFixture(t, dir, keys)
	plan := tf.OutputLine{Command: "plan", Text: "end of machine-readable output"}
	c.add(1, plan)
	c.waitKey()
	for range 140 {
		c.add(1, tf.OutputLine{Command: "show", Text: strings.Repeat("diff", 2000)})
	}
	now := time.Now()
	c.finish(1, now)
	c.close()
	c = outputFixture(t, dir, keys, Run{ID: 1, Ended: now})
	if text := c.read(1, 0); text.Before == 0 || text.Lines[0].Command != "show" {
		t.Fatal("expected a page of saved diff")
	}
	for _, forward := range []bool{true, false} {
		raw := c.page(1, 0, OutputPage{Raw: true, Forward: forward})
		if raw.Next != 0 || raw.Before != 0 || len(raw.Lines) == 0 || raw.Lines[0] != plan {
			t.Fatal("raw view did not seek directly to the command stream")
		}
	}
}

func TestOutputDirectoryPrivacy(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "store")
	c := outputFixture(t, dir, (&testKeys{}).forService(outputKeyService))
	line := tf.OutputLine{Command: "plan", Text: "private"}
	c.add(1, line)
	c.waitKey()
	c.finish(1, time.Now())
	if err := os.Chmod(c.dir, 0755); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(c.dir, 0700)
	if out := c.read(1, 0); len(out.Lines) != 0 || out.Problem == "" {
		t.Fatal("read through non-private directory")
	}
	c.add(2, line)
	c.finish(2, time.Now())
	if _, err := os.Stat(c.path(2)); !os.IsNotExist(err) || len(c.read(2, 0).Lines) != 1 {
		t.Fatal("expected memory-only output")
	}
}

func TestOutputInterruptedAndTruncated(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "store")
	keys := (&testKeys{}).forService(outputKeyService)
	c := outputFixture(t, dir, keys)
	line := tf.OutputLine{Command: "apply", Text: strings.Repeat("value", 15000)}
	c.add(1, line)
	c.waitKey()
	live, err := os.Stat(c.path(1))
	if err != nil {
		t.Fatal(err)
	}
	run := Run{ID: 1, Ended: time.Now(), Status: Interrupted}
	c.close()
	c = outputFixture(t, dir, keys, run)
	if out := c.read(1, 0); len(out.Lines) != 1 || out.Lines[0] != line {
		t.Fatal("verified output lost across interruption")
	}
	c.add(2, line)
	c.finish(2, run.Ended)
	if err = os.Truncate(c.path(2), live.Size()); err != nil {
		t.Fatal(err)
	}
	c.close()
	c = outputFixture(t, dir, keys, run, Run{ID: 2, Ended: run.Ended, Status: Succeeded})
	if out := c.read(2, 0); len(out.Lines) != 0 || out.Problem == "" {
		t.Fatal("truncated output appeared complete")
	}
}

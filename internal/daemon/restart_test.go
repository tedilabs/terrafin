package daemon

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tedilabs/terrafin/internal/config"
	"github.com/tedilabs/terrafin/internal/core"
	tf "github.com/tedilabs/terrafin/internal/terraform"
)

func TestUpgradeWaitsForAllTerminalsAndReviews(t *testing.T) {
	bin, err := exec.LookPath("terraform")
	if err != nil {
		t.Skip("Terraform CLI not installed")
	}
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(home, "repo")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "main.tf"), []byte(`resource "terraform_data" "demo" {}`), 0600); err != nil {
		t.Fatal(err)
	}
	env := []string{"HOME=" + home, "PATH=" + filepath.Dir(bin) + ":/usr/bin:/bin", "CHECKPOINT_DISABLE=1"}
	path, err := socket(Dir(home))
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(path) != Dir(home) {
		defer func() { _ = os.Remove(filepath.Dir(path)) }()
	}
	cmd := startDisposableDaemon(t, home)
	dial := func() *Client {
		t.Helper()
		c, err := Dial(t.Context(), home, env, config.Defaults())
		if err != nil {
			t.Fatal(err)
		}
		if c.Build.Version != "test" {
			t.Fatal("missing daemon build", c.Build)
		}
		return c
	}
	a := dial()
	call(t, a, Request{Op: Start, Root: root, Settings: config.Defaults()})
	call(t, a, Request{Op: Load, Root: root})
	s := call(t, a, Request{Op: Snapshot}).Snapshot
	job := tf.Job{Target: s.Workspaces[root][0], Action: tf.Plan}
	call(t, a, Request{Op: Submit, Batch: core.Batch{Request: "upgrade", Jobs: []tf.Job{job}}})
	waiter := dial()
	waiting := make(chan error, 1)
	go func() { waiting <- waiter.Shutdown(t.Context()) }()
	until(t, func() bool {
		s = call(t, a, Request{Op: Snapshot}).Snapshot
		return s.Run(1).Status == core.Pending
	})
	_ = a.Close()
	// Leave only the pending review through a full idle check.
	select {
	case err := <-waiting:
		t.Fatalf("exited during review: %v", err)
	case <-time.After(1200 * time.Millisecond):
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := dial().Shutdown(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("cannot leave restart wait: %v", err)
	}
	b := dial()
	call(t, b, Request{Op: Start, Settings: config.Defaults()})
	details := call(t, b, Request{Op: Inspect, Run: 1}).Details
	if !strings.Contains(details.Body, "terraform_data.demo") {
		t.Fatal("lost saved plan")
	}
	call(t, b, Request{Op: Cancel, Run: 1, ExpectedStatus: core.Pending, RunRevision: details.Revision})
	before := call(t, b, Request{Op: Events, Run: 1}).Events
	_ = b.Close()
	select {
	case err := <-waiting:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("daemon failed to stop when idle")
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal("unclean daemon exit", err)
	}
	c := dial()
	call(t, c, Request{Op: Start, Settings: config.Defaults()})
	s = call(t, c, Request{Op: Snapshot}).Snapshot
	after := call(t, c, Request{Op: Events, Run: 1}).Events
	if len(s.Runs) != 1 || s.Run(1).Status != core.Canceled || len(before) == 0 || len(before) != len(after) {
		t.Fatal("run or log lost on restart")
	}
	if err := c.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
}

// Start the test's own daemon directly so a hard stop can only target this
// child. Dial should recover the abandoned socket and SQLite journal later.
func startDisposableDaemon(t *testing.T, home string) *exec.Cmd {
	t.Helper()
	name := filepath.Join(home, "startup")
	ready, err := os.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), os.Args[0], HiddenCommand)
	cmd.Env = []string{"HOME=" + home, "TERRAFIN_NOTIFY=3", `TERRAFIN_START_SETTINGS={"MaxParallel":1}`}
	cmd.ExtraFiles = []*os.File{ready}
	err = cmd.Start()
	_ = ready.Close()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	})
	until(t, func() bool {
		b, _ := os.ReadFile(name)
		if len(b) > 0 && string(b) != "ready\n" {
			t.Fatalf("daemon failed to start: %q", b)
		}
		return len(b) != 0
	})
	return cmd
}

func TestDaemonLossDuringBatch(t *testing.T) {
	bin, err := exec.LookPath("terraform")
	if err != nil {
		t.Skip("Terraform CLI not installed")
	}
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(home, "repo")
	for _, ws := range []string{"dev", "stage"} {
		if err = os.MkdirAll(filepath.Join(root, "terraform.tfstate.d", ws), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err = os.WriteFile(filepath.Join(root, "main.tf"), []byte(`resource "terraform_data" "demo" {}`), 0600); err != nil {
		t.Fatal(err)
	}
	// Use real CLI plans. Model a provider write that continues after losing
	// the daemon, without leaving an uncontrolled writer or backend lock.
	shim := `#!/bin/sh
if [ "$2" != apply ]; then exec "$CLI" "$@"; fi
echo "$TF_WORKSPACE" >> "$HOME/writes"
for i in 1 2 3 4 5 6 7 8 9 10; do
    [ -f "$HOME/release" ] && break
    sleep 0.2
done
echo done > "$HOME/finished"
`
	if err = os.WriteFile(filepath.Join(home, "terraform"), []byte(shim), 0700); err != nil {
		t.Fatal(err)
	}
	env := []string{"HOME=" + home, "CLI=" + bin, "PATH=" + home + ":/usr/bin:/bin", "CHECKPOINT_DISABLE=1"}
	path, err := socket(Dir(home))
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(path) != Dir(home) {
		defer func() { _ = os.Remove(filepath.Dir(path)) }()
	}
	cmd := startDisposableDaemon(t, home)
	a, err := Dial(t.Context(), home, env, config.Defaults())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = a.Close() }()
	call(t, a, Request{Op: Start, Root: root, Settings: config.Settings{MaxParallel: 1, LockTimeout: time.Second, RetentionDays: 30}})
	call(t, a, Request{Op: Load, Root: root})
	s := call(t, a, Request{Op: Snapshot}).Snapshot
	batch := core.Batch{Request: "plan", Confirmed: true}
	for _, target := range s.Workspaces[root] {
		batch.Jobs = append(batch.Jobs, tf.Job{Action: tf.Plan, Target: target})
	}
	call(t, a, Request{Op: Submit, Batch: batch})
	until(t, func() bool {
		snap := call(t, a, Request{Op: Snapshot}).Snapshot
		if len(snap.Runs) != 3 {
			return false
		}
		for _, r := range snap.Runs {
			if r.Status != core.Pending {
				return false
			}
		}
		return true
	})
	approval := core.Approval{Request: "apply", Confirmed: true}
	for _, id := range []int{1, 2} {
		d := call(t, a, Request{Op: Inspect, Run: id}).Details
		approval.Items = append(approval.Items, core.Choice{ID: id, Revision: d.Revision})
	}
	call(t, a, Request{Op: Approve, Approval: approval})
	writes := filepath.Join(home, "writes")
	until(t, func() bool { _, e := os.Stat(writes); return e == nil })
	if err = cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if cmd.Wait() == nil {
		t.Fatal("expected an abrupt exit")
	}
	if err = os.WriteFile(filepath.Join(home, "release"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	until(t, func() bool { _, e := os.Stat(filepath.Join(home, "finished")); return e == nil })

	b, err := Dial(t.Context(), home, env, config.Defaults())
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = b.Close()
		until(t, func() bool { _, e := os.Lstat(path); return os.IsNotExist(e) })
	}()
	call(t, b, Request{Op: Start, Root: root, Settings: config.Defaults()})
	call(t, b, Request{Op: Load, Root: root})
	resumed := call(t, b, Request{Op: Snapshot}).Snapshot
	for i, status := range []core.Status{core.Used, core.Used, core.Expired, core.Interrupted, core.Canceled} {
		if run := resumed.Run(i + 1); run == nil || run.Status != status || run.Unresolved != (status == core.Interrupted) {
			t.Fatalf("run #%d: %+v", i+1, run)
		}
	}
	for id := 1; id <= 3; id++ {
		p := filepath.Join(Dir(home), "work", fmt.Sprintf("run-%d", id))
		_, e := os.Stat(filepath.Join(p, "plan.tfplan"))
		if id == 1 && (e != nil || p != resumed.Run(4).Recovery) || id != 1 && !os.IsNotExist(e) {
			t.Fatalf("unexpected retained plan %d: %v", id, e)
		}
	}
	lines := call(t, b, Request{Op: Events, Run: 4}).Events
	if len(lines) < 3 || !strings.Contains(lines[len(lines)-1].Line, "Daemon stopped") {
		t.Fatalf("incomplete interrupted history: %v", lines)
	}
	batch.Request = "conflicting"
	if _, err = b.Call(Request{Op: Submit, Batch: batch}); err == nil || !strings.Contains(err.Error(), "apply #4") {
		t.Fatal("expected the interrupted target to block a new batch", err)
	}
	if data, e := os.ReadFile(writes); e != nil || string(data) != "default\n" || len(resumed.Runs) != 5 {
		t.Fatalf("unexpected write replay: %q, %v", data, e)
	}
}

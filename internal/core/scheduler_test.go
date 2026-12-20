package core

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tedilabs/terrafin/internal/config"
	tf "github.com/tedilabs/terrafin/internal/terraform"
)

type probe struct {
	env   string
	calls chan step
}
type step struct {
	log    tf.Log
	job    tf.Job
	commit bool
	env    string
	done   chan error
}

func targets(root string) []tf.Target {
	var ts []tf.Target
	for _, ws := range []string{"dev", "prod", "qa"} {
		ts = append(ts, tf.Target{Root: root, Workspace: ws, Key: "bucket/" + ws, Location: "bucket/" + ws, Backend: "s3"})
	}
	return ts
}
func (p probe) List(ctx context.Context, root string) ([]tf.Target, error) { return targets(root), nil }
func (p probe) Prepare(ctx context.Context, j tf.Job, log tf.Log) (tf.Outcome, error) {
	return p.step(ctx, j, false, log)
}
func (p probe) Commit(ctx context.Context, v *tf.Review, challenge string, log tf.Log) (tf.Outcome, error) {
	return p.step(ctx, v.Job, true, log)
}
func (p probe) step(ctx context.Context, j tf.Job, commit bool, log tf.Log) (tf.Outcome, error) {
	log("started probe")
	x := step{job: j, commit: commit, env: p.env, done: make(chan error, 1), log: log}
	p.calls <- x
	select {
	case <-ctx.Done():
		return tf.Outcome{}, ctx.Err()
	case err := <-x.done:
		if err != nil || commit || j.Action.Project() {
			return tf.Outcome{}, err
		}
		if j.Action == tf.State {
			return tf.Outcome{Resources: []tf.Resource{{Address: "x.y", Details: "SECRET"}}}, nil
		}
		v := &tf.Review{Job: j, Body: "PRIVATE", Expires: time.Now().Add(time.Hour)}
		if j.Action == tf.Unlock || j.Action == tf.Destroy {
			v.Challenge = "challenge"
		}
		return tf.Outcome{Review: v}, nil
	}
}

type rig struct {
	*testing.T
	*Core
	calls chan step
	root  string
}

func setup(t *testing.T) *rig {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "root")
	if err = os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, "backend.tf"), []byte("terraform {\n backend \"s3\" {}\n}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := Open(filepath.Join(base, "history"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := c.Close(); err != nil {
			t.Error(err)
		}
	})
	calls := make(chan step, 20)
	c.makeExecutor = func(env []string, d time.Duration, slot string) executor { return probe{env: env[0], calls: calls} }
	return &rig{t, c, calls, root}
}
func (z *rig) client(env string, max int) *Client {
	z.Helper()
	a := z.Connect([]string{env})
	if err := a.Start(z.Context(), z.root, "", false, config.Settings{MaxParallel: max, LockTimeout: time.Second, RetentionDays: 30}); err != nil {
		z.Fatal(err)
	}
	if err := a.Load(z.Context(), z.root); err != nil {
		z.Fatal(err)
	}
	return a
}
func (z *rig) job(i int, action tf.Action) tf.Job {
	j := tf.Job{Target: targets(z.root)[i], Action: action}
	if action == tf.Unlock {
		j.Destination = "manual-id"
	}
	return j
}
func (z *rig) next() step {
	z.Helper()
	select {
	case st := <-z.calls:
		return st
	case <-time.After(3 * time.Second):
		z.Fatal("expected a scheduled job")
		return step{}
	}
}
func (z *rig) wait(a *Client, id int, status Status) Run {
	z.Helper()
	until := time.Now().Add(3 * time.Second)
	for {
		snap, err := a.Snapshot("")
		if err != nil {
			z.Fatal(err)
		}
		r := snap.Session.Run(id)
		if r != nil && r.Status == status {
			return *r
		}
		if time.Now().After(until) {
			z.Fatalf("wanted %s, got %+v", status, r)
		}
		time.Sleep(time.Millisecond)
	}
}
func (z *rig) send(a *Client, request string, jobs ...tf.Job) []int {
	z.Helper()
	ids, err := a.Submit(z.Context(), Batch{Request: request, Jobs: jobs, Confirmed: true})
	if err != nil {
		z.Fatal(err)
	}
	return ids
}

func TestCancelOnlyTheConfirmedStatus(t *testing.T) {
	z := setup(t)
	a := z.client("ONE", 1)
	z.send(a, "batch", z.job(0, tf.Plan), z.job(1, tf.Plan))
	first := z.next()
	z.wait(a, 2, Queued)
	first.done <- nil
	second := z.next()
	if err := a.Cancel(2, Queued); err == nil {
		t.Error("queue removal interrupted a running plan")
	}
	if err := a.Cancel(1, Running); err == nil {
		t.Error("interrupt discarded a completed review")
	}
	second.done <- nil
	z.wait(a, 2, Pending)
	if err := a.Cancel(1, Pending); err != nil {
		t.Fatal(err)
	}
	z.wait(a, 1, Canceled)
}

func TestChangeParallelLimitWithQueuedRuns(t *testing.T) {
	z := setup(t)
	a := z.client("ONE", 1)
	z.send(a, "batch", z.job(0, tf.Plan), z.job(1, tf.Plan), z.job(2, tf.Plan))
	first := z.next()
	before, _ := a.Snapshot("")
	viewer := z.Connect([]string{"VIEWER"})
	if err := viewer.Attach(before.Session.ID, false); err != nil {
		t.Fatal(err)
	}
	if viewer.SetMaxParallel(3) == nil || a.SetMaxParallel(0) == nil || a.SetMaxParallel(-1) == nil {
		t.Fatal("accepted read-only or invalid limit")
	}
	z.wait(a, 2, Queued)
	if err := a.SetMaxParallel(2); err != nil {
		t.Fatal(err)
	}
	second := z.next()
	after, err := viewer.SnapshotSince("", before.Revision)
	if err != nil || after.Unchanged || after.Session.Settings.MaxParallel != 2 {
		t.Fatal("limit not visible to viewer", err)
	}
	z.wait(a, 3, Queued)
	if err := a.SetMaxParallel(1); err != nil {
		t.Fatal(err)
	}
	first.done <- nil
	z.wait(a, 1, Pending)
	z.wait(a, 2, Running)
	z.wait(a, 3, Queued)
	second.done <- nil
	z.next().done <- nil
	z.wait(a, 3, Pending)
	if err := a.SetMaxParallel(7); err != nil {
		t.Fatal(err)
	}
	stored, err := z.history.load()
	if err != nil || stored[before.Session.ID] == nil || stored[before.Session.ID].Settings.MaxParallel != 7 {
		t.Fatal("session limit was not saved", err)
	}
}

func TestLimitChangeRequiresHistory(t *testing.T) {
	z := setup(t)
	a := z.client("ONE", 1)
	z.send(a, "batch", z.job(0, tf.Plan), z.job(1, tf.Plan))
	first := z.next()
	if _, err := z.history.Exec("PRAGMA query_only=ON"); err != nil {
		t.Fatal(err)
	}
	if err := a.SetMaxParallel(2); err == nil {
		t.Fatal("accepted an unsaved limit")
	}
	first.done <- errors.New("worker stopped")
	z.wait(a, 1, Failed)
	snap, err := a.Snapshot("")
	if err != nil || snap.Session.Settings.MaxParallel != 1 || snap.Session.Run(2).Status != Canceled || len(z.calls) != 0 {
		t.Fatal("published the new limit or dispatched queued work after a failed save", err)
	}
}

func TestViewersMustClaimReleasedControl(t *testing.T) {
	z := setup(t)
	owner := z.client("ONE", 1)
	z.send(owner, "start", z.job(0, tf.Plan))
	z.next().done <- nil
	z.wait(owner, 1, Pending)
	id := owner.session.ID
	first, second := z.Connect([]string{"TWO"}), z.Connect([]string{"THREE"})
	if err := first.Attach(id, false); err != nil {
		t.Fatal(err)
	}
	before, _ := first.Snapshot("")
	if !before.ReadOnly || before.ControlAvailable || first.Claim(id) == nil {
		t.Fatal("displaced the active controller")
	}
	owner.Close()
	// The owner left between rendering the picker and opening the row.
	if err := second.Attach(id, true); err != nil {
		t.Fatal(err)
	}
	available, _ := first.SnapshotSince("", before.Revision)
	if !available.ControlAvailable || !available.ReadOnly || first.Claim("other") == nil {
		t.Fatal("unexpected control after detach")
	}
	for _, viewer := range []*Client{first, second} {
		if _, err := viewer.Inspect(1); err != nil {
			t.Fatal(err)
		}
	}
	results := make(chan error, 2)
	for _, viewer := range []*Client{first, second} {
		go func() { results <- viewer.Claim(id) }()
	}
	one, two := <-results, <-results
	if (one == nil) == (two == nil) {
		t.Fatal("expected exactly one controller")
	}
	for _, viewer := range []*Client{first, second} {
		after, err := viewer.SnapshotSince("", available.Revision)
		if err != nil || after.Unchanged || after.ControlAvailable {
			t.Fatal("control change did not invalidate the snapshot", err)
		}
		if err := viewer.SetMaxParallel(2); (err != nil) != after.ReadOnly {
			t.Fatal("unexpected control", err)
		}
		if _, err := viewer.Approve(Approval{Request: "stale", Confirmed: true, Items: []Choice{{ID: 1}}}); err == nil {
			t.Fatal("approved using inspection from before taking control")
		}
	}
}

func TestIndependentQueuesAndReconnect(t *testing.T) {
	z := setup(t)
	a, b := z.client("ONE", 2), z.client("TWO", 2)
	p, q, r := z.job(0, tf.Plan), z.job(1, tf.Plan), z.job(2, tf.Plan)
	got := z.send(a, "request", p, q, r)
	if !slices.Equal(got, z.send(a, "request", p, q, r)) || len(got) != 3 {
		t.Fatal(got)
	}
	first, second := z.next(), z.next()
	if first.job.Target.Key == second.job.Target.Key || first.env != "ONE" || second.env != "ONE" {
		t.Fatal(first, second)
	}
	z.send(b, "second", p)
	if err := b.SetMaxParallel(10); err != nil {
		t.Fatal(err)
	}
	z.wait(a, 3, Queued)
	z.wait(b, 1, Queued)
	if _, err := b.Submit(t.Context(), Batch{Request: "unlock", Jobs: []tf.Job{z.job(0, tf.Unlock)}}); err == nil {
		t.Fatal("queued an unsafe unlock")
	}
	snap, _ := a.Snapshot("")
	viewer := z.Connect([]string{"VIEWER"})
	if err := viewer.Attach(snap.Session.ID, false); err != nil {
		t.Fatal(err)
	}
	if err := viewer.Cancel(1, ""); err == nil {
		t.Fatal("read-only cancellation")
	}
	a.Close()
	if first.job.Target.Key != p.Target.Key {
		first, second = second, first
	}
	first.done <- nil
	third, fourth := z.next(), z.next()
	if third.env == "TWO" {
		third, fourth = fourth, third
	}
	if third.env != "ONE" || third.job.Target.Key != r.Target.Key || fourth.env != "TWO" || fourth.job.Target.Key != p.Target.Key {
		t.Fatal(third, fourth)
	}
	second.done <- nil
	third.done <- nil
	fourth.done <- nil
	a = z.Connect([]string{"RESUMED"})
	if err := a.Attach(snap.Session.ID, false); err != nil {
		t.Fatal(err)
	}
	for _, i := range got {
		z.wait(a, i, Pending)
	}
	z.wait(b, 1, Pending)
	approval := Approval{Request: "go", Confirmed: true, Items: []Choice{{ID: 1}, {ID: 2}}}
	if _, err := a.Approve(approval); err == nil {
		t.Fatal("approved without inspection")
	}
	for _, i := range got[:2] {
		if _, err := a.Inspect(i); err != nil {
			t.Fatal(err)
		}
	}
	ids, err := a.Approve(approval)
	if err != nil || !slices.Equal(ids, []int{4, 5}) {
		t.Fatal(ids, err)
	}
	if again, err := a.Approve(approval); err != nil || !slices.Equal(again, ids) {
		t.Fatal(again, err)
	}
	approval.Request = "replay"
	if _, err = a.Approve(approval); err == nil {
		t.Fatal("review replayed")
	}
	for range 2 {
		now := z.next()
		if !now.commit || now.env != "RESUMED" {
			t.Fatal(now)
		}
		now.done <- nil
	}
	z.wait(b, 1, Stale)
	z.wait(a, 4, Succeeded)
	z.wait(a, 5, Succeeded)
	events, err := viewer.Events("", 1, 0)
	if err != nil || len(events) < 3 {
		t.Fatal(events, err)
	}
}

func TestCancellationExclusionAndInvalidRequests(t *testing.T) {
	z := setup(t)
	a := z.client("ONE", 1)
	p, q := z.job(0, tf.Plan), z.job(1, tf.Plan)
	for _, b := range []Batch{
		{Request: "duplicate", Jobs: []tf.Job{p, p}, Confirmed: true},
		{Request: "invalid", Jobs: []tf.Job{{Action: tf.Apply, Target: p.Target}}},
		{Request: "outside", Jobs: []tf.Job{{Action: tf.Format, Target: tf.Target{Root: "/"}}}, Confirmed: true},
		{Request: "unconfirmed", Jobs: []tf.Job{p, q}},
		{Request: "stale", Jobs: []tf.Job{{Action: tf.Plan, Target: tf.Target{Root: z.root, Key: p.Target.Key, Workspace: "other"}}}},
		{Request: "bulk", Jobs: []tf.Job{z.job(0, tf.Unlock), z.job(1, tf.Unlock)}, Confirmed: true},
	} {
		if _, err := a.Submit(t.Context(), b); err == nil {
			t.Fatal(b)
		}
	}
	z.send(a, "start", p, q)
	z.next()
	if err := a.Cancel(2, Queued); err != nil {
		t.Fatal(err)
	}
	if err := a.Cancel(1, Running); err != nil {
		t.Fatal(err)
	}
	z.wait(a, 1, Canceled)
	z.wait(a, 2, Canceled)
	if len(z.calls) > 0 {
		t.Fatal("queued job ran")
	}
	z.send(a, "prepare", z.job(0, tf.Unlock))
	z.next().done <- nil
	z.wait(a, 3, Pending)
	if _, err := a.Inspect(3); err != nil {
		t.Fatal(err)
	}
	confirm := Approval{Request: "confirm", Confirmed: true, Items: []Choice{{ID: 3, Challenge: "challenge"}}}
	if _, err := a.Approve(confirm); err == nil {
		t.Fatal("missing writer check")
	}
	confirm.Items[0].WriterStopped = true
	b := z.client("OTHER", 2)
	z.send(b, "other", p)
	st := z.next()
	if _, err := a.Approve(confirm); err == nil {
		t.Fatal("concurrent unlock")
	}
	st.done <- errors.New("locked")
	z.wait(b, 1, Failed)
	if _, err := a.Approve(confirm); err != nil {
		t.Fatal(err)
	}
	z.next().done <- nil
	z.wait(a, 4, Succeeded)
}
func TestExpiryAndPrivacy(t *testing.T) {
	z := setup(t)
	a := z.client("ENV_SECRET", 1)
	z.send(a, "read", z.job(0, tf.State))
	z.next().done <- nil
	if run := z.wait(a, 1, Succeeded); run.Result != "Read 1 resource" {
		t.Fatal(run.Result)
	}
	d, err := a.Inspect(1)
	if err != nil || len(d.Resources) != 1 {
		t.Fatal(d, err)
	}
	z.send(a, "plan", z.job(0, tf.Plan))
	z.next().done <- nil
	z.wait(a, 2, Pending)
	z.Tick(time.Now().Add(31 * 24 * time.Hour))
	z.wait(a, 2, Expired)
	a.Close()
	if !z.Idle() {
		t.Fatal("idle core should be reclaimable")
	}
	if len(z.resources) > 0 {
		t.Fatal("resource cache survived detach")
	}
	for _, file := range []string{"terrafin.db", "terrafin.db-wal"} {
		b, err := os.ReadFile(filepath.Join(z.dir, file))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), "SECRET") || strings.Contains(string(b), "PRIVATE") {
			t.Fatal("sensitive data on disk")
		}
	}
	z.Tick(time.Now().Add(31 * 24 * time.Hour))
	if len(z.sessions) != 0 {
		t.Fatal("retention failed")
	}
}
func TestDeletionNeedsProjectAndState(t *testing.T) {
	p := tf.Job{Target: targets("/one")[0], Action: tf.Delete}
	q := tf.Job{Target: targets("/two")[0], Action: tf.Plan}
	r := tf.Job{Target: targets("/one")[1], Action: tf.Plan}
	if !conflicts(p, q) || !conflicts(p, r) || !conflicts(r, p) || conflicts(q, r) {
		t.Fatal("deletion should exclude the whole project and aliases of the same state")
	}
}

func TestCodeChangeWhileQueued(t *testing.T) {
	bin, err := exec.LookPath("terraform")
	if err != nil {
		t.Skip("Terraform CLI not installed")
	}
	z := setup(t)
	if err := os.WriteFile(filepath.Join(z.root, "backend.tf"), []byte("terraform {\n backend \"local\" {}\n}\nresource \"terraform_data\" \"initial\" {}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(z.root, "terraform.tfstate.d", "stage"), 0700); err != nil {
		t.Fatal(err)
	}
	z.makeExecutor = func(env []string, timeout time.Duration, slot string) executor {
		if strings.HasSuffix(slot, "-1") {
			return probe{env: env[0], calls: z.calls}
		}
		return tf.Runner{Data: z.dir, Slot: slot, Timeout: timeout, Env: []string{"HOME=" + filepath.Dir(z.root), "PATH=" + filepath.Dir(bin) + ":/usr/bin:/bin", "CHECKPOINT_DISABLE=1"}}
	}
	a := z.client("ONE", 1)
	snap, _ := a.Snapshot("")
	ts := snap.Session.Workspaces[z.root]
	z.send(a, "queued", tf.Job{Target: ts[0], Action: tf.Plan}, tf.Job{Target: ts[1], Action: tf.Plan})
	first := z.next()
	if err := os.WriteFile(filepath.Join(z.root, "late.tf"), []byte("resource \"terraform_data\" \"unreviewed\" {}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	first.done <- nil
	until := time.Now().Add(5 * time.Second)
	for {
		snap, err = a.Snapshot("")
		if err != nil {
			t.Fatal(err)
		}
		r := snap.Session.Run(2)
		if !r.Status.Active() || time.Now().After(until) {
			if r.Status != Failed || !strings.Contains(r.Result, "changed") {
				t.Fatalf("second target used different code, got %s %q", r.Status, r.Result)
			}
			break
		}
		time.Sleep(time.Millisecond)
	}
}
func TestWorkspacePreviewIsAdvisoryAndImmutable(t *testing.T) {
	z := setup(t)
	if err := os.WriteFile(filepath.Join(z.root, "backend.tf"), []byte("terraform {\n backend \"local\" {}\n}"), 0600); err != nil {
		t.Fatal(err)
	}
	c := z.Connect([]string{"sample"})
	defer c.Close()
	settings := config.Settings{MaxParallel: 2, LockTimeout: time.Second, RetentionDays: 1}
	if err := c.Start(t.Context(), z.root, "", true, settings); err != nil {
		t.Fatal(err)
	}
	before, err := c.Snapshot("")
	if err != nil || len(before.Session.Workspaces) != 0 {
		t.Fatal("a preview cannot supply execution targets", err)
	}
	if err := c.Load(t.Context(), z.root); err != nil {
		t.Fatal(err)
	}
	after, err := c.Snapshot("")
	if err != nil || after.Session.Catalog.Projects[0].Preview != nil || len(after.Session.Workspaces[z.root]) == 0 {
		t.Fatal("lookup did not replace the preview", err)
	}
	if !slices.Equal(before.Session.Catalog.Projects[0].Preview, []string{"default"}) {
		t.Fatal("lookup mutated a published snapshot")
	}
}

func TestChangedWorkspaceFileNeedsReload(t *testing.T) {
	z := setup(t)
	a := z.client("dev", 1)
	z.send(a, "stale", z.job(0, tf.Plan))
	z.next().done <- tf.ErrWorkspaceFileChanged
	if !z.wait(a, 1, Failed).ReloadInputs {
		t.Fatal("missing input reload hint")
	}
}

func TestUncertainUnlockBlocksOtherSessions(t *testing.T) {
	z := setup(t)
	a, b := z.client("operator", 1), z.client("viewer", 1)
	z.send(a, "preview", z.job(0, tf.Unlock))
	z.next().done <- nil
	z.wait(a, 1, Pending)
	if _, err := a.Inspect(1); err != nil {
		t.Fatal(err)
	}
	item := Choice{ID: 1, Challenge: "challenge", WriterStopped: true}
	if _, err := a.Approve(Approval{Request: "confirm", Confirmed: true, Items: []Choice{item}}); err != nil {
		t.Fatal(err)
	}
	z.next().done <- tf.ErrUnlockUncertain
	if !z.wait(a, 2, Failed).Unresolved {
		t.Fatal("failed dual unlock did not require reconciliation")
	}
	plan := z.job(0, tf.Plan)
	if _, err := b.Submit(t.Context(), Batch{Request: "blocked", Jobs: []tf.Job{plan}}); err == nil {
		t.Fatal("second session could plan over uncertain locks")
	}
	if err := a.Resolve(2, "checked 2"); err != nil {
		t.Fatal(err)
	}
	z.send(b, "after", plan)
	z.next().done <- nil
	z.wait(b, 1, Pending)
}

func TestBatchDoesNotCopyCallerDataDirectory(t *testing.T) {
	z := setup(t)
	cache := filepath.Join(z.root, ".cli-data")
	if err := os.Mkdir(cache, 0700); err != nil {
		t.Fatal(err)
	}
	// A linked provider inside a CLI cache is neither a source input nor
	// something to follow into a plan copy.
	if err := os.Symlink("../backend.tf", filepath.Join(cache, "provider")); err != nil {
		t.Fatal(err)
	}
	a := z.client("TF_DATA_DIR=.cli-data", 1)
	z.send(a, "plan", z.job(0, tf.Plan))
	task := z.next()
	task.done <- nil
	z.wait(a, 1, Pending)
	if task.job.SourceHash == "" {
		t.Fatal("missing source digest")
	}
}

func TestLockDiagnosticSurvivesInRunOnce(t *testing.T) {
	z := setup(t)
	a := z.client("dev", 1)
	z.send(a, "plan", z.job(0, tf.Plan))
	lock := &tf.LockError{ID: "12345678-1234-1234-1234-123456789abc", Op: "plan"}
	st := z.next()
	st.log(lock.Error())
	st.done <- lock
	r := z.wait(a, 1, Failed)
	if r.LockID != lock.ID {
		t.Fatal("lost Terraform lock ID")
	}
	lines, err := a.Events("", 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, line := range lines {
		if strings.Contains(line.Line, lock.ID) {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("lock diagnostic logged %d times", n)
	}
}

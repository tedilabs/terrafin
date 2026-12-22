package daemon

import (
	"errors"
	"fmt"
	"net"
	"net/rpc"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tedilabs/terrafin/internal/config"
	"github.com/tedilabs/terrafin/internal/core"
	tf "github.com/tedilabs/terrafin/internal/terraform"
)

func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == HiddenCommand {
		if err := Background(os.Getenv("HOME"), time.Second, Build{Version: "test"}); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func call(t *testing.T, c *Client, r Request) Response {
	t.Helper()
	out, err := c.Call(r)
	if err != nil {
		t.Fatal(r.Op, err)
	}
	return out
}

func until(t *testing.T, check func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for !check() {
		if time.Now().After(deadline) {
			t.Fatal("condition timed out")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestSharedQueueAcrossTerminals(t *testing.T) {
	bin, err := exec.LookPath("terraform")
	if err != nil {
		t.Skip("Terraform CLI not installed")
	}
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(home, "repo")
	if err = os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, "main.tf"), []byte(`variable "label" { type = string }
resource "terraform_data" "node" {
 input=var.label
 provisioner "local-exec" { command="sleep 1" }
}
`), 0600); err != nil {
		t.Fatal(err)
	}
	env := []string{"HOME=" + home, "PATH=" + filepath.Dir(bin) + ":/bin:/usr/bin", "CHECKPOINT_DISABLE=1", "TF_VAR_label=example-private-input"}
	var wg sync.WaitGroup
	clients := make([]*Client, 8)
	for i := range clients {
		wg.Go(func() {
			c, e := Dial(t.Context(), home, env, config.Defaults())
			if e != nil {
				t.Error(e)
				return
			}
			clients[i] = c
		})
	}
	wg.Wait()
	if t.Failed() {
		for _, c := range clients {
			if c != nil {
				_ = c.Close()
			}
		}
		return
	}
	path, err := socket(Dir(home))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if filepath.Dir(path) != Dir(home) {
			_ = os.Remove(filepath.Dir(path))
		}
	}()
	for _, c := range clients[2:] {
		call(t, c, Request{Op: Start, Settings: config.Defaults()})
		if len(call(t, c, Request{Op: Snapshot}).Snapshot.Runs) != 0 {
			t.Fatal("unexpected runs")
		}
		_ = c.Close()
	}
	a, b := clients[0], clients[1]
	defer func() { _ = a.Close() }()
	defer func() { _ = b.Close() }()
	if _, e := lock(t.Context(), filepath.Join(Dir(home), "daemon.lock"), false); e == nil {
		t.Fatal("unprotected daemon")
	}
	call(t, a, Request{Op: Start, Root: root, Settings: config.Settings{MaxParallel: 2, LockTimeout: time.Second, RetentionDays: 30}})
	call(t, a, Request{Op: Load, Root: root})
	// Load returns before background checks finish. Their completion is a
	// real revision change, so wait for the empty default state before polling.
	var initial core.Snapshot
	until(t, func() bool {
		initial = call(t, a, Request{Op: Snapshot}).Snapshot
		return initial.Inventory[root]["default"].Ready
	})
	if !initial.Inventory[root]["default"].Empty {
		t.Fatal("new project should have no state")
	}
	if initial.Settings.MaxParallel != 10 || initial.RequestedLimit != 2 {
		t.Fatal("joining changed limit")
	}
	s := initial
	known := Request{Op: Snapshot, Known: initial.Revision}
	if same := call(t, a, known).Snapshot; !same.Unchanged || len(same.Workspaces) != 0 {
		t.Fatal("idle poll transferred a full snapshot")
	}
	if len(s.Workspaces[root]) != 1 {
		t.Fatal("missing workspace")
	}
	call(t, b, Request{Op: Start, Settings: config.Defaults()})
	if len(call(t, b, Request{Op: Snapshot}).Snapshot.Workspaces) > 0 {
		t.Fatal("inherited terminal scope")
	}
	call(t, a, Request{Op: Submit, Batch: core.Batch{Request: "plan", Jobs: []tf.Job{{Target: s.Workspaces[root][0], Action: tf.Plan}}}})
	status := func(c *Client, id int, want core.Status) {
		t.Helper()
		until(t, func() bool {
			s := call(t, c, Request{Op: Snapshot}).Snapshot
			r := s.Run(id)
			if r != nil && r.Status == core.Failed {
				t.Fatal(r.Result)
			}
			return r != nil && r.Status == want
		})
	}
	status(a, 1, core.Pending)
	if changed := call(t, a, known).Snapshot; changed.Unchanged || changed.Run(1) == nil || changed.Revision == initial.Revision {
		t.Fatal("new run missing after conditional poll")
	}
	details := call(t, a, Request{Op: Inspect, Run: 1}).Details
	if !strings.Contains(details.Body, "example-private-input") {
		t.Fatal("plan did not use the submitting environment")
	}
	approve := Request{Op: Approve, Approval: core.Approval{Confirmed: true, Request: "apply", Items: []core.Choice{{ID: 1, Revision: details.Revision}}}}
	// Inspection is connection-specific. A different environment must leave
	// the pending review intact so the matching terminal can act on it.
	changed, err := Dial(t.Context(), home, append(env[:len(env)-1:len(env)-1], "TF_VAR_label=different-private-value"), config.Defaults())
	if err != nil {
		t.Fatal(err)
	}
	call(t, changed, Request{Op: Start, Settings: config.Defaults()})
	call(t, changed, Request{Op: OpenTarget, Run: 1, RunRevision: details.Revision})
	output := call(t, changed, Request{Op: Output, Run: 1}).Output
	if text := fmt.Sprint(output.Lines); !strings.Contains(text, "example-private-input") || !strings.Contains(text, `"@message"`) {
		t.Fatal("missing plan text or actual Terraform events")
	}
	if delta := call(t, changed, Request{Op: Output, Run: 1, After: int64(len(output.Lines))}); len(delta.Output.Lines) != 0 {
		t.Fatal("repeated completed output")
	}
	for _, suffix := range []string{"", "-wal"} {
		data, e := os.ReadFile(filepath.Join(Dir(home), "terrafin.db"+suffix))
		if e != nil || strings.Contains(string(data), "example-private-input") {
			t.Fatal("journal isolation", suffix, e)
		}
	}
	if _, err = changed.Call(approve); err == nil || !strings.Contains(err.Error(), "inspect and confirm") {
		t.Fatal("inspection leaked", err)
	}
	call(t, changed, Request{Op: Inspect, Run: 1})
	if _, err = changed.Call(approve); err == nil || !strings.Contains(err.Error(), "environment") || strings.Contains(err.Error(), "private-value") {
		t.Fatal("changed inputs consumed the plan", err)
	}
	_ = changed.Close()
	status(b, 1, core.Pending)
	call(t, a, approve)
	approve.Approval.Request = "second-confirmation"
	if _, err = b.Call(approve); err == nil {
		t.Fatal("second apply accepted")
	} else {
		var blocked *core.Blocked
		if !errors.As(err, &blocked) || blocked.ID != 2 {
			t.Fatal("missing link to the existing apply", err)
		}
	}
	status(b, 2, core.Running)
	until(t, func() bool {
		lines := call(t, b, Request{Op: Output, Run: 2}).Output.Lines
		return strings.Contains(fmt.Sprint(lines), "apply_start")
	})
	// Detach both connections while the provider is busy.
	_ = a.Close()
	_ = b.Close()
	until(t, func() bool {
		b, _ := os.ReadFile(filepath.Join(root, "terraform.tfstate"))
		return strings.Contains(string(b), "example-private-input")
	})
	resume := func() *Client {
		c, e := Dial(t.Context(), home, env, config.Defaults())
		if e != nil {
			t.Fatal(e)
		}
		call(t, c, Request{Op: Start, Settings: config.Defaults()})
		status(c, 2, core.Succeeded)
		logs := call(t, c, Request{Op: Events, Run: 2}).Events
		if len(logs) < 3 || strings.Contains(fmt.Sprint(logs), "example-private-input") {
			t.Fatal("log missing or contains inputs")
		}
		return c
	}
	c := resume()
	_ = c.Close()
	stopped := func() bool { _, e := os.Lstat(path); return errors.Is(e, os.ErrNotExist) }
	until(t, stopped)
	c = resume()
	if len(call(t, c, Request{Op: Output, Run: 1}).Output.Lines) != 0 {
		t.Fatal("command output survived a daemon restart")
	}
	_ = c.Close()
	until(t, stopped)
}

func TestRejectUntrustedEndpointAndProtocol(t *testing.T) {
	home := t.TempDir()
	dir := Dir(home)
	path, err := socket(dir)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(path) != dir {
		defer func() { _ = os.Remove(filepath.Dir(path)) }()
	}
	if err = os.WriteFile(path, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Remove(path) }()
	if _, err = Dial(t.Context(), home, nil, config.Defaults()); err == nil {
		t.Fatal("unexpected socket accepted")
	}
	if data, _ := os.ReadFile(path); string(data) != "keep" {
		t.Fatal("removed an unrelated file")
	}
	c, err := core.Open(dir, config.Defaults())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	server, client := net.Pipe()
	var exitWhenIdle atomic.Bool
	go serveConn(c, server, Build{Version: "test"}, &exitWhenIdle)
	conn := rpc.NewClient(client)
	defer func() { _ = conn.Close() }()
	if err = conn.Call("Core.Hello", Greeting{Version: protocol - 1}, &struct{}{}); err == nil {
		t.Fatal("protocol mismatch")
	}
	if err = conn.Call("Core.Do", Request{Op: Snapshot}, &Response{}); err == nil {
		t.Fatal("handshake bypass")
	}
	if err = conn.Call("Core.Do", Request{Op: ExitWhenIdle}, &Response{}); err == nil || exitWhenIdle.Load() {
		t.Fatal("accepted an unauthenticated shutdown")
	}
	if err = conn.Call("Core.Hello", Greeting{Version: protocol}, &struct{}{}); err != nil {
		t.Fatal("an older client must still be able to attach", err)
	}
}

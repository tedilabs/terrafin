package daemon

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tedilabs/terrafin/internal/config"
	"github.com/tedilabs/terrafin/internal/core"
)

func TestForceStopChecksPeerAndRunSelection(t *testing.T) {
	home := t.TempDir()
	path, err := socket(Dir(home))
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(path) != Dir(home) {
		defer func() { _ = os.Remove(filepath.Dir(path)) }()
	}
	dial := func() *Client {
		t.Helper()
		c, err := Dial(t.Context(), home, nil, config.Defaults())
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	cmd := startDisposableDaemon(t, home)
	other := dial()
	defer other.Close()
	c := dial()
	if c.peer != cmd.Process.Pid {
		t.Fatalf("socket peer %d does not match test daemon %d", c.peer, cmd.Process.Pid)
	}
	before, err := c.RestartStatus(t.Context())
	if err != nil || len(before.Blocking) != 0 {
		t.Fatal("unexpected restart state", before, err)
	}
	stale := before
	stale.Blocking = []core.RestartRun{{ID: 1}}
	if err = c.ForceStop(t.Context(), stale); err == nil || !strings.Contains(err.Error(), "runs changed") {
		t.Fatal("stale confirmation", err)
	}
	c.peer = os.Getpid()
	if err = c.ForceStop(t.Context(), before); err == nil {
		t.Fatal("accepted the terminal's own PID")
	}
	c.peer = cmd.Process.Pid
	call(t, other, Request{Op: Start, Settings: config.Defaults()})
	// The prompt may already have detached and be waiting for this terminal.
	ctx, cancel := context.WithCancel(t.Context())
	wait := make(chan error, 1)
	go func() { wait <- c.Shutdown(ctx) }()
	until(t, func() bool {
		_, err := c.Call(Request{Op: Snapshot})
		return err != nil && strings.Contains(err.Error(), "shut down")
	})
	if err = c.ForceStop(t.Context(), before); err != nil {
		t.Fatal(err)
	}
	cancel()
	if err := <-wait; err != nil && !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if cmd.Wait() == nil {
		t.Fatal("expected the disposable daemon to stop abruptly")
	}
	// A stale socket must be reclaimed by Dial. A delayed confirmation from
	// either terminal must leave that new owner untouched.
	next := dial()
	if next.peer == c.peer || next.peer <= 1 {
		t.Fatal("missing replacement")
	}
	if err := c.ForceStop(t.Context(), before); err == nil {
		t.Fatal("accepted confirmation for the previous daemon")
	}
	call(t, next, Request{Op: Start, Settings: config.Defaults()})
	if err = next.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
}

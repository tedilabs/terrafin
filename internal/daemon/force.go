package daemon

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/tedilabs/terrafin/internal/core"
)

// Only the kernel identity of the private socket peer can authorize a stop.
// A failed lookup leaves normal startup and graceful shutdown available.
func peerPID(conn net.Conn) int {
	raw, err := conn.(*net.UnixConn).SyscallConn()
	if err != nil {
		return 0
	}
	var pid int
	err = raw.Control(func(fd uintptr) {
		p, uid, err := socketPeer(int(fd))
		if err == nil && p > 1 && p != os.Getpid() && uid == os.Geteuid() {
			pid = p
		}
	})
	if err != nil {
		return 0
	}
	return pid
}

func (c *Client) RestartStatus(ctx context.Context) (core.RestartStatus, error) {
	return core.ReadRestartStatus(ctx, c.dir)
}

// ForceStop also works after Shutdown has detached the original connection.
// Serialize with launches, recheck the confirmation, and never signal a whole
// process group. Recovery treats any surviving Terraform writer as uncertain.
func (c *Client) ForceStop(ctx context.Context, expected core.RestartStatus) error {
	if c.peer <= 1 || c.peer == os.Getpid() {
		return errors.New("cannot verify the daemon process")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	guard, err := lock(ctx, filepath.Join(c.dir, "launch.lock"), true)
	if err != nil {
		return err
	}
	defer guard.Close()
	changed := errors.New("daemon changed. Reconnect to check it")
	owner, err := lock(ctx, filepath.Join(c.dir, "daemon.lock"), false)
	if err == nil {
		_ = owner.Close()
		return changed
	}
	if !errors.Is(err, syscall.EWOULDBLOCK) {
		return err
	}
	info, err := checkSocket(c.path)
	if err != nil || !c.sameEndpoint(info) {
		return changed
	}
	process, err := os.FindProcess(c.peer)
	if err != nil {
		return err
	}
	defer process.Release()
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", c.path)
	if err != nil {
		return changed
	}
	defer conn.Close()
	if peerPID(conn) != c.peer {
		return changed
	}
	current, err := c.RestartStatus(ctx)
	if err != nil {
		return errors.New("cannot verify blocking runs")
	}
	if !current.Equal(expected) {
		return errors.New("runs changed. Check them and confirm again")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := process.Kill(); err != nil {
		return err
	}
	// A killed daemon leaves its socket behind. Wait for actual ownership
	// release before sending the caller through the normal startup path.
	owner, err = lock(ctx, filepath.Join(c.dir, "daemon.lock"), true)
	if err != nil {
		return err
	}
	return owner.Close()
}

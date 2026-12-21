package daemon

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/rpc"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/tedilabs/terrafin/internal/config"
	"github.com/tedilabs/terrafin/internal/core"
)

func Dir(home string) string { return filepath.Join(home, ".local", "state", "terrafin") }

func socket(dir string) (string, error) {
	if err := core.PrivateDir(dir); err != nil {
		return "", err
	}
	path := filepath.Join(dir, "core.sock")
	// macOS has a 104-byte sun_path. Long home paths still need a private
	// socket. The directory hash keeps separate homes and test runs apart.
	if len(path) > 100 {
		real, err := filepath.EvalSymlinks(dir)
		if err != nil {
			return "", err
		}
		short := fmt.Sprintf("/tmp/terrafin-%d-%.16x", os.Geteuid(), sha256.Sum256([]byte(real)))
		if err := core.PrivateDir(short); err != nil {
			return "", err
		}
		path = filepath.Join(short, "core.sock")
	}
	return path, nil
}

func lock(ctx context.Context, path string, wait bool) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || int(info.Sys().(*syscall.Stat_t).Uid) != os.Geteuid() {
		_ = f.Close()
		return nil, errors.New("unsafe daemon lock")
	}
	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return f, nil
		}
		if !wait || !errors.Is(err, syscall.EWOULDBLOCK) {
			_ = f.Close()
			return nil, err
		}
		select {
		case <-ctx.Done():
			_ = f.Close()
			return nil, ctx.Err()
		case <-time.After(25 * time.Millisecond):
		}
	}
}

func checkSocket(path string) (os.FileInfo, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if info.Mode() != os.ModeSocket|0600 || int(info.Sys().(*syscall.Stat_t).Uid) != os.Geteuid() {
		return nil, fmt.Errorf("unsafe local socket %s", path)
	}
	return info, nil
}

func (c *Client) sameEndpoint(info os.FileInfo) bool {
	return os.SameFile(c.endpoint, info) && c.endpoint.ModTime().Equal(info.ModTime())
}

func connect(dir, path string, env []string) (*Client, error) {
	endpoint, err := checkSocket(path)
	if err != nil {
		return nil, err
	}
	conn, err := net.DialTimeout("unix", path, 2*time.Second)
	if err != nil {
		return nil, err
	}
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	server := rpc.NewClient(conn)
	var build Build
	if err = server.Call("Core.Hello", Greeting{protocol, env}, &build); err != nil {
		_ = server.Close()
		return nil, err
	}
	_ = conn.SetDeadline(time.Time{})
	return &Client{rpc: server, Build: build, dir: dir, path: path, endpoint: endpoint, peer: peerPID(conn)}, nil
}

func missing(err error) bool {
	return errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ECONNREFUSED)
}

// Shutdown consumes this startup connection. Do not hold launch.lock while
// waiting: another terminal may need to attach to finish a review. Canceling
// the wait lets the caller reconnect to whichever daemon owns the history.
func (c *Client) Shutdown(ctx context.Context) error {
	var err error
	if c.Build.Version != "" {
		// Pre-version daemons only support their normal idle timeout.
		call := c.rpc.Go("Core.Do", Request{Op: ExitWhenIdle}, &Response{}, nil)
		select {
		case <-ctx.Done():
			err = ctx.Err()
		case result := <-call.Done:
			err = result.Error
		case <-time.After(10 * time.Second):
			err = errors.New("daemon did not acknowledge the restart")
		}
	}
	if err = errors.Join(err, c.Close()); err != nil {
		return err
	}
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
			info, err := os.Lstat(c.path)
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			if err != nil {
				return err
			}
			// A concurrent upgrader may already have replaced the socket.
			if !c.sameEndpoint(info) {
				return nil
			}
		}
	}
}

func Dial(ctx context.Context, home string, env []string, settings config.Settings) (*Client, error) {
	dir := Dir(home)
	path, err := socket(dir)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	guard, err := lock(ctx, filepath.Join(dir, "launch.lock"), true)
	if err != nil {
		return nil, err
	}
	defer func() { _ = guard.Close() }()
	if cl, e := connect(dir, path, env); !missing(e) {
		return cl, e
	}
	// The listener disappears before the previous owner finishes closing
	// inventory probes and SQLite. Wait for that owner under the launch lock.
	owner, err := lock(ctx, filepath.Join(dir, "daemon.lock"), true)
	if err != nil {
		return nil, err
	}
	if err := owner.Close(); err != nil {
		return nil, err
	}
	if err := launch(ctx, home, settings); err != nil {
		return nil, err
	}
	return connect(dir, path, env)
}

const HiddenCommand = "__daemon"

func launch(ctx context.Context, home string, settings config.Settings) error {
	bin, err := os.Executable()
	if err != nil {
		return err
	}
	r, w, err := os.Pipe()
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	cmd := exec.Command(bin, HiddenCommand)
	cmd.Dir = "/"
	// Only the spawning terminal sets the daemon's initial limit and
	// the archive delay for a one-time history upgrade.
	opts, err := json.Marshal(settings)
	if err != nil {
		return err
	}
	cmd.Env = []string{"HOME=" + home, "TERRAFIN_NOTIFY=3", "TERRAFIN_START_SETTINGS=" + string(opts)}
	if runtime.GOOS == "linux" {
		// Locate the user's Secret Service without inheriting CLI credentials.
		for _, name := range []string{"DBUS_SESSION_BUS_ADDRESS", "XDG_RUNTIME_DIR"} {
			if value := os.Getenv(name); value != "" {
				cmd.Env = append(cmd.Env, name+"="+value)
			}
		}
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.ExtraFiles = []*os.File{w}
	err = cmd.Start()
	_ = w.Close()
	if err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	ready := make(chan string, 1)
	go func() {
		scan := bufio.NewScanner(r)
		if scan.Scan() {
			ready <- scan.Text()
		} else {
			ready <- "daemon stopped before startup"
		}
	}()
	select {
	case msg := <-ready:
		if msg != "ready" {
			return errors.New(msg)
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Background is the entry point in the detached copy of this executable.
func Background(home string, idle time.Duration, build Build) error {
	if os.Getenv("TERRAFIN_NOTIFY") != "3" {
		return errors.New("start terrafin from a terminal")
	}
	pipe := os.NewFile(3, "startup")
	if pipe == nil {
		return errors.New("missing startup pipe")
	}
	syscall.Umask(0077)
	notify := func(msg string) {
		_, _ = fmt.Fprintln(pipe, msg)
		_ = pipe.Close()
	}
	started := false
	settings := config.Defaults()
	if raw := os.Getenv("TERRAFIN_START_SETTINGS"); raw != "" {
		if err := json.Unmarshal([]byte(raw), &settings); err != nil {
			notify("invalid daemon settings")
			return err
		}
	}
	err := serve(Dir(home), settings, idle, build, func() { started = true; notify("ready") })
	if !started {
		notify(fmt.Sprint(err))
	}
	return err
}

func serve(dir string, settings config.Settings, idle time.Duration, build Build, ready func()) (result error) {
	path, err := socket(dir)
	if err != nil {
		return err
	}
	var closing *os.File
	defer func() {
		if closing != nil {
			result = errors.Join(result, closing.Close())
		}
	}()
	owner, err := lock(context.Background(), filepath.Join(dir, "daemon.lock"), false)
	if err != nil {
		return fmt.Errorf("cannot acquire daemon lock: %w", err)
	}
	defer func() { result = errors.Join(result, owner.Close()) }()
	if _, err = checkSocket(path); err == nil {
		if err = os.Remove(path); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	c, err := core.Open(dir, settings)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, c.Close()) }()
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, l.Close()) }()
	if err = os.Chmod(path, 0600); err != nil {
		return err
	}
	ready()
	var active atomic.Int64
	var exitWhenIdle atomic.Bool
	var quiet time.Time
	last := time.Now()
	for {
		_ = l.SetDeadline(last.Add(time.Second))
		conn, err := l.AcceptUnix()
		if err == nil {
			active.Add(1)
			quiet = time.Time{}
			go func() { defer active.Add(-1); serveConn(c, conn, build, &exitWhenIdle) }()
		} else if !errors.Is(err, os.ErrDeadlineExceeded) {
			return err
		}
		now := time.Now()
		if now.Sub(last) < time.Second {
			continue
		}
		last = now
		c.Tick(now)
		if active.Load() != 0 || !c.CanStop(exitWhenIdle.Load()) {
			quiet = time.Time{}
			continue
		}
		if quiet.IsZero() {
			quiet = now
		}
		if exitWhenIdle.Load() || now.Sub(quiet) >= idle {
			// A Dial may be queued in the listener between Accept and this
			// tick. Give it the next accept, or hold off new dials until all
			// deferred cleanup (including daemon.lock) has finished.
			closing, err = lock(context.Background(), filepath.Join(dir, "launch.lock"), false)
			if !errors.Is(err, syscall.EWOULDBLOCK) {
				return err
			}
		}
	}
}

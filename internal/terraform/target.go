package terraform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/tedilabs/terrafin/internal/project"
)

type Runner struct {
	Data      string
	Slot      string
	Env       []string
	Timeout   time.Duration
	Details   DetailCache
	transport http.RoundTripper
}

type Target struct {
	Root, Workspace, Backend, Key, Location string
	ServerID, ServerName                    string
	VarFile                                 string
	Current                                 bool
	Problem                                 string
}

func (t Target) Label() string {
	if t.Workspace == "" {
		return filepath.Base(t.Root)
	}
	return filepath.Base(t.Root) + "/" + t.Workspace
}

func (r Runner) List(ctx context.Context, root string) ([]Target, error) {
	return (&Discovery{Runner: r}).List(ctx, root)
}

// A Discovery belongs to one project lookup and its associated state checks.
// No helper result survives the batch or crosses terminal environments.
type Discovery struct {
	Runner
	once   sync.Once
	root   string
	conf   project.Config
	host   hostedAPI
	listed map[string]serverWorkspace
	err    error
}

func (r *Discovery) setup(ctx context.Context, root string) error {
	r.once.Do(func() {
		r.root = root
		r.conf, r.err = project.Inspect(root)
		if r.conf.Kind == "s3" && r.conf.S3.Endpoint == "" && r.get("AWS_ENDPOINT_URL_S3") == "" {
			r.conf.S3.Endpoint = r.get("AWS_S3_ENDPOINT")
		}
		if r.err == nil && (r.conf.Kind == "cloud" || r.conf.Kind == "remote") {
			r.host, r.err = r.hosted(ctx, r.conf)
		}
	})
	if root != r.root {
		return errors.New("project changed during lookup")
	}
	return r.err
}

func (r *Discovery) List(ctx context.Context, root string) ([]Target, error) {
	if err := r.setup(ctx, root); err != nil {
		return nil, err
	}
	c := r.conf
	var err error
	var names []string
	switch c.Kind {
	case "local":
		names, err = c.LocalWorkspaces(root)
	case "s3":
		if err = checkS3(c); err != nil {
			return nil, err
		}
		// Even unselected init downloads the default state. Use the read-only
		// object listing for discovery and leave run preflight to Terraform.
		if !c.S3.Unsupported {
			res, e := r.s3Probe(ctx, root, s3Request{Config: c.S3, Bucket: c.Bucket, Key: c.Key, ListPrefix: &c.Prefix})
			if e != nil {
				return nil, errors.New("cannot list S3 workspaces. Check the AWS profile, region and ListBucket access")
			}
			names = res.Names
			break
		}
		w, e := r.stage(ctx, root, c)
		if e != nil {
			return nil, e
		}
		if err = r.init(ctx, w, ""); err == nil {
			names, err = r.names(ctx, w)
		}
		err = errors.Join(err, w.remove())
	case "cloud", "remote":
		r.listed = map[string]serverWorkspace{}
		targets, e := r.host.list(ctx, root, r.listed)
		current := r.selected(root)
		for i := range targets {
			targets[i].Current = targets[i].Current || current == targets[i].Workspace
			targets[i].VarFile = varFile(root, targets[i].Workspace)
		}
		return targets, e
	default:
		return nil, fmt.Errorf("unsupported backend %q", c.Kind)
	}
	if err != nil {
		return nil, err
	}
	current := r.selected(root)
	var targets []Target
	for _, name := range names {
		t, e := targetFor(root, c, name)
		if e != nil {
			return nil, e
		}
		t.Current = name == current
		t.VarFile = varFile(root, name)
		targets = append(targets, t)
	}
	return targets, nil
}

func varFile(root, ws string) string {
	name := ws + ".tfvars"
	if info, err := os.Lstat(filepath.Join(root, name)); err == nil && info.Mode().IsRegular() {
		return name
	}
	return ""
}

// Read the caller's selection without passing its data directory to workers.
func (r Runner) sourceDataDir(root string) string {
	dir := r.get("TF_DATA_DIR")
	if dir == "" {
		dir = ".terraform"
	}
	if filepath.IsAbs(dir) {
		return filepath.Clean(dir)
	}
	return filepath.Join(root, dir)
}

func selection(dir string) (string, error) {
	file := filepath.Join(dir, "environment")
	info, err := os.Stat(file)
	if errors.Is(err, os.ErrNotExist) {
		return "default", nil
	}
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("cannot verify Terraform workspace selection")
	}
	b, err := os.ReadFile(file)
	return strings.TrimSpace(string(b)), err
}

func (r Runner) selected(root string) string {
	if ws := r.get("TF_WORKSPACE"); ws != "" {
		return ws
	}
	current, _ := selection(r.sourceDataDir(root))
	return current
}

func checkS3(c project.Config) error {
	if c.Bucket == "" || c.Key == "" {
		return errors.New("S3 requires a complete bucket and key in the project")
	}
	if !c.Lockfile && c.LockTable == "" {
		return errors.New("S3 state locking is required. Enable use_lockfile in the backend")
	}
	return nil
}

func targetFor(root string, c project.Config, ws string) (Target, error) {
	t := Target{Root: root, Workspace: ws, Backend: c.Kind}
	if !project.ValidName(ws) {
		return t, errors.New("invalid workspace name")
	}
	switch c.Kind {
	case "local":
		file, dir := c.LocalPaths(root)
		if ws != "default" {
			file = filepath.Join(dir, ws, "terraform.tfstate")
		}
		t.Location = canonical(file)
		t.Key = "local:" + t.Location
	case "s3":
		if err := checkS3(c); err != nil {
			return t, err
		}
		key := c.Key
		if ws != "default" {
			key = path.Join(c.Prefix, ws, key)
		}
		t.Location = "s3://" + c.Bucket + "/" + key
		t.Key = t.Location
	default:
		return t, errors.New("unresolved backend")
	}
	return t, nil
}

func canonical(file string) string {
	parent := file
	for {
		if real, err := filepath.EvalSymlinks(parent); err == nil {
			suffix, _ := filepath.Rel(parent, file)
			return filepath.Join(real, suffix)
		}
		next := filepath.Dir(parent)
		if next == parent {
			return file
		}
		parent = next
	}
}

func (r Runner) names(ctx context.Context, w work) ([]string, error) {
	b, err := r.capture(ctx, w, "", "workspace", "list", "-json")
	if err != nil {
		return nil, err
	}
	var result struct {
		Workspaces  []struct{ Name string }
		Diagnostics []struct{ Severity string }
	}
	if json.Unmarshal(b, &result) != nil || len(result.Workspaces) == 0 {
		return nil, errors.New("the Terraform workspace list -json result is unavailable or empty")
	}
	for _, d := range result.Diagnostics {
		if d.Severity == "error" {
			return nil, errors.New("workspace listing incomplete")
		}
	}
	var names []string
	for _, item := range result.Workspaces {
		if !project.ValidName(item.Name) || slices.Contains(names, item.Name) {
			return nil, errors.New("invalid or duplicate workspace in CLI response")
		}
		names = append(names, item.Name)
	}
	return names, nil
}

// Terraform's shared plugin cache is not safe for concurrent installation.
var installing = make(chan struct{}, 1)

func (r Runner) install(ctx context.Context, w work, ws string, args ...string) error {
	if r.get("TF_PLUGIN_CACHE_DIR") != "" || r.get("TF_CLI_CONFIG_FILE") != "" || hasCLIConfig(r.get("HOME")) {
		select {
		case installing <- struct{}{}:
			defer func() { <-installing }()
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	_, err := r.capture(ctx, w, ws, append([]string{"init", "-no-color", "-input=false"}, args...)...)
	return err
}

func (r Runner) init(ctx context.Context, w work, ws string) error {
	args := []string{"-lockfile=readonly"}
	if w.conf.Kind == "s3" {
		// Passing a stale TF_WORKSPACE to init can silently create an empty
		// state for a deleted workspace. Initialize unselected, list the
		// existing names and pass the verified target to later commands.
		ws = ""
	}
	if w.conf.Kind == "local" {
		file, dir := w.conf.LocalPaths(w.root)
		args = append(args, "-backend-config=path="+file, "-backend-config=workspace_dir="+dir)
	}
	return r.install(ctx, w, ws, args...)
}

func (r Runner) verify(ctx context.Context, v *Review) error {
	t, w := v.Job.Target, v.work
	c, err := project.Inspect(t.Root)
	if err != nil {
		return err
	}
	if t.Hosted() {
		h, e := r.reviewHost(ctx, c, v)
		if e != nil {
			return e
		}
		_, err = h.verify(ctx, t)
		return err
	}
	resolved, err := targetFor(t.Root, c, t.Workspace)
	if err != nil {
		return err
	}
	if resolved.Key != t.Key || resolved.Backend != t.Backend {
		return errors.New("backend changed. Reload the project")
	}
	var names []string
	if c.Kind == "local" {
		names, err = c.LocalWorkspaces(t.Root)
	} else {
		names, err = r.names(ctx, w)
	}
	if err != nil {
		return err
	}
	if !slices.Contains(names, t.Workspace) {
		return errors.New("workspace no longer exists")
	}
	return nil
}
func hasCLIConfig(home string) bool {
	_, err := os.Stat(filepath.Join(home, ".terraformrc"))
	return err == nil
}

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
	Data    string
	Slot    string
	Env     []string
	Timeout time.Duration
	Details DetailCache
	// OnResource records the allowlisted event in place of its plain log line.
	OnResource func(ResourceEvent)
	// OnOutput receives stdout and stderr concurrently for an explicit run.
	OnOutput  func(OutputLine)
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

func (r Runner) Dependencies(ctx context.Context, root string, query project.DependencyQuery) ([]project.Dependency, error) {
	return query.Read(ctx, root, r.sourceDataDir(root))
}

// Never initialize a backend for the dependency browser. Even an unselected
// Terraform init can download the default workspace's state.
func (r Runner) ModuleWorkspaces(ctx context.Context, root string) ([]string, error) {
	c, err := project.InspectBackend(root)
	if err != nil {
		return nil, err
	}
	switch c.Kind {
	case "local":
		return c.LocalWorkspaces(root)
	case "s3":
		if c.S3.Unsupported {
			return nil, errors.New("open Workspaces first for this S3 configuration")
		}
		return r.s3WorkspaceNames(ctx, root, c)
	}
	host, err := r.hosted(ctx, c)
	if err != nil {
		return nil, err
	}
	targets, err := host.list(ctx, root, map[string]serverWorkspace{})
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(targets))
	for _, t := range targets {
		names = append(names, t.WorkspaceLabel())
	}
	return names, nil
}

func (t Target) WorkspaceLabel() string {
	if t.Workspace == "default" && t.ServerName != "" && t.ServerName != t.Workspace {
		return t.Workspace + " → " + t.ServerName
	}
	return t.Workspace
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
			names, err = r.s3WorkspaceNames(ctx, root, c)
			break
		}
		w, e := r.stage(ctx, root, c)
		if e != nil {
			return nil, e
		}
		if err = r.init(ctx, w, "", nil); err == nil {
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

func (r Runner) s3WorkspaceNames(ctx context.Context, root string, c project.Config) ([]string, error) {
	if err := checkS3Location(c); err != nil {
		return nil, err
	}
	res, err := r.s3Probe(ctx, root, s3Request{Config: c.S3, Bucket: c.Bucket, Key: c.Key, ListPrefix: &c.Prefix})
	if err != nil {
		return nil, errors.New("cannot list S3 workspaces. Check the AWS profile, region and ListBucket access")
	}
	return res.Names, nil
}

func checkS3Location(c project.Config) error {
	if c.Bucket == "" || c.Key == "" {
		return errors.New("S3 requires a complete bucket and key in the project")
	}
	return nil
}

func checkS3(c project.Config) error {
	if err := checkS3Location(c); err != nil {
		return err
	}
	if !c.Lockfile && c.LockTable == "" {
		return errors.New("S3 state locking is required. Enable use_lockfile in the backend")
	}
	return nil
}

func localStatePath(root string, c project.Config, ws string) string {
	file, dir := c.LocalPaths(root)
	if ws != "default" {
		file = filepath.Join(dir, ws, "terraform.tfstate")
	}
	return canonical(file)
}

func s3StateLocation(c project.Config, ws string) string {
	key := c.Key
	if ws != "default" {
		key = path.Join(c.Prefix, ws, key)
	}
	return c.Bucket + "/" + key
}

func targetFor(root string, c project.Config, ws string) (Target, error) {
	t := Target{Root: root, Workspace: ws, Backend: c.Kind}
	if !project.ValidName(ws) {
		return t, errors.New("invalid workspace name")
	}
	switch c.Kind {
	case "local":
		t.Location = localStatePath(root, c, ws)
		t.Key = "local:" + t.Location
	case "s3":
		if err := checkS3(c); err != nil {
			return t, err
		}
		t.Location = "s3://" + s3StateLocation(c, ws)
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

func (r Runner) init(ctx context.Context, w work, ws string, log Log) error {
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
	return r.install(ctx, w, ws, log, args...)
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

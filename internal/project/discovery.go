package project

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

type Project struct {
	Path, Name, Kind, Problem string
	Candidate                 bool
	Preview                   []string `json:",omitempty"`
}

type Catalog struct {
	Root, Warning string
	Projects      []Project
}

func Discover(ctx context.Context, cwd string, all bool) (Catalog, error) {
	root, warning, err := Scope(ctx, cwd, all)
	if err != nil {
		return Catalog{}, err
	}
	c, err := Scan(ctx, root, all)
	c.Warning = warning
	return c, err
}

// Scope resolves the submitting terminal's Git worktree before contacting the core.
func Scope(ctx context.Context, cwd string, all bool) (string, string, error) {
	root, err := filepath.Abs(cwd)
	if err != nil {
		return "", "", err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return "", "", err
	}
	var warning string
	if all {
		cmd := exec.CommandContext(ctx, "git", "rev-parse", "--show-toplevel")
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "LC_ALL=C")
		out, err := cmd.Output()
		if err == nil {
			root = strings.TrimSuffix(string(out), "\n")
		} else {
			var exit *exec.ExitError
			if !errors.As(err, &exit) || !strings.Contains(string(exit.Stderr), "not a git repository") {
				warning = "Git root unavailable. Searching from " + root
			}
		}
	}
	return root, warning, nil
}

// Scan is read-only. A rescan keeps the original discovery root.
func Scan(ctx context.Context, root string, all bool) (Catalog, error) {
	c := Catalog{Root: root}
	seen := map[string]bool{}
	add := func(path string, issue error) {
		if seen[path] {
			return
		}
		seen[path] = true
		name, _ := filepath.Rel(root, path)
		p := Project{Path: path, Name: name}
		if issue == nil {
			var conf Config
			conf, issue = Inspect(path)
			p.Kind = conf.Kind
			p.Candidate = all && !conf.Explicit
			// A preview cannot authorize a run. Leave remote requests, module
			// candidates and custom workspace paths for an explicit lookup.
			if issue == nil && all && conf.Explicit && conf.Kind == "local" && conf.WorkspaceDir == "terraform.tfstate.d" {
				_, dir := conf.LocalPaths(path)
				info, err := os.Lstat(dir)
				if errors.Is(err, os.ErrNotExist) || err == nil && info.IsDir() {
					p.Preview, _ = conf.LocalWorkspaces(path)
				}
			}
		}
		if issue != nil {
			p.Problem = issue.Error()
		}
		c.Projects = append(c.Projects, p)
	}
	if !all {
		add(root, nil)
		return c, ctx.Err()
	}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			if path == root {
				return err
			}
			add(path, err)
			return nil
		}
		if d.IsDir() {
			if path != root && SkipDirectory(d.Name()) {
				return fs.SkipDir
			}
		} else if IsConfig(d.Name()) {
			add(filepath.Dir(path), nil)
		}
		return nil
	})
	slices.SortFunc(c.Projects, func(a, b Project) int { return strings.Compare(a.Name, b.Name) })
	return c, err
}

func SkipDirectory(name string) bool {
	return name == ".git" || name == ".terraform" || name == "terraform.tfstate.d"
}

func IsConfig(name string) bool {
	return !strings.HasPrefix(name, ".") && !strings.HasPrefix(name, "#") &&
		(strings.HasSuffix(name, ".tf") || strings.HasSuffix(name, ".tf.json"))
}

func ValidName(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.HasPrefix(name, "-") &&
		!strings.ContainsAny(name, "/\\\x00\r\n\t ") && strings.IndexFunc(name, func(r rune) bool { return r < 32 || r == 127 }) < 0
}

func (c Config) LocalPaths(root string) (string, string) {
	absolute := func(path string) string {
		if filepath.IsAbs(path) {
			return filepath.Clean(path)
		}
		return filepath.Join(root, path)
	}
	return absolute(c.Path), absolute(c.WorkspaceDir)
}

func (c Config) LocalWorkspaces(root string) ([]string, error) {
	_, dir := c.LocalPaths(root)
	items, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read workspace directory: %w", err)
	}
	names := []string{"default"}
	for _, d := range items {
		if d.IsDir() && d.Name() != "default" && ValidName(d.Name()) {
			names = append(names, d.Name())
		}
	}
	return names, nil
}

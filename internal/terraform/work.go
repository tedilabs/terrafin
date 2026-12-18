package terraform

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/tedilabs/terrafin/internal/project"
)

type work struct {
	dir, source, root, hash string
	conf                    project.Config
}

func (w work) remove() error {
	if w.dir != "" {
		if err := os.RemoveAll(w.dir); err != nil {
			return fmt.Errorf("could not remove private files at %s: %w", w.dir, err)
		}
	}
	return nil
}

// Keep the layout of relative module references without copying an unrelated
// checkout, the caller's data directory or any state into the plan.
func (r Runner) stage(ctx context.Context, root string, c project.Config) (work, error) {
	parent := filepath.Join(r.Data, "work")
	if err := os.MkdirAll(parent, 0700); err != nil {
		return work{}, err
	}
	var dir string
	var err error
	if r.Slot != "" {
		if !project.ValidName(r.Slot) {
			return work{}, errors.New("invalid run directory")
		}
		dir = filepath.Join(parent, r.Slot)
		err = os.Mkdir(dir, 0700)
	} else {
		dir, err = os.MkdirTemp(parent, "run-")
	}
	if err != nil {
		return work{}, err
	}
	w := work{dir: dir, root: root, conf: c}
	w.source, w.hash, err = r.snapshot(ctx, root, dir, c)
	if err == nil {
		copied, e := project.Inspect(w.source)
		if e != nil || !reflect.DeepEqual(copied, c) {
			err = errors.New("configuration changed while preparing the run")
		}
	}
	if err == nil && !c.Explicit {
		file, e := os.CreateTemp(w.source, "terrafin-*.tf")
		if e != nil {
			err = e
		} else {
			_, e = file.WriteString("terraform {\n backend \"local\" {}\n}\n")
			err = errors.Join(e, file.Close())
		}
	}
	if err != nil {
		return work{}, errors.Join(err, w.remove())
	}
	return w, nil
}

func moduleRoots(root string) ([]string, string, error) {
	seen := map[string]bool{}
	pending := []string{root}
	base := root
	for len(pending) > 0 {
		dir := pending[0]
		pending = pending[1:]
		if seen[dir] {
			continue
		}
		seen[dir] = true
		if real, err := filepath.EvalSymlinks(dir); err != nil || real != dir {
			return nil, "", fmt.Errorf("local module %s is missing or uses a symlink", dir)
		}
		c, err := project.Inspect(dir)
		if err != nil {
			return nil, "", err
		}
		for _, rel := range c.Modules {
			pending = append(pending, filepath.Join(dir, rel))
		}
		for !inside(base, dir) {
			base = filepath.Dir(base)
		}
	}
	var roots []string
	for dir := range seen {
		nested := false
		for other := range seen {
			if other != dir && inside(other, dir) {
				nested = true
				break
			}
		}
		if !nested {
			roots = append(roots, dir)
		}
	}
	slices.Sort(roots)
	return roots, base, nil
}

func inside(base, p string) bool {
	rel, err := filepath.Rel(base, p)
	return err == nil && filepath.IsLocal(rel)
}

// InputDigest binds all members of a group to the same source. A queued
// job must still find identical files when it creates its private copy.
func (r Runner) InputDigest(ctx context.Context, root string) (string, error) {
	c, err := project.Inspect(root)
	if err != nil {
		return "", err
	}
	_, hash, err := r.snapshot(ctx, root, "", c)
	return hash, err
}

// An empty destination computes the current digest without writing files.
func (r Runner) snapshot(ctx context.Context, root, dest string, c project.Config) (string, string, error) {
	callerData := r.sourceDataDir(root)
	var originalState, workspaceDir string
	if c.Kind == "local" {
		originalState, workspaceDir = c.LocalPaths(root)
		if inside(workspaceDir, root) || originalState == root {
			return "", "", errors.New("state path overlaps source directory")
		}
	}
	dirs, base, err := moduleRoots(root)
	if err != nil {
		return "", "", err
	}
	rel, _ := filepath.Rel(base, root)
	source := filepath.Join(dest, "source", rel)
	h := sha256.New()
	for _, dir := range dirs {
		err = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			name := d.Name()
			if d.IsDir() && (project.SkipDirectory(name) || path == r.Data || path == workspaceDir || path == callerData && path != root) {
				return fs.SkipDir
			}
			if path == originalState || path == originalState+".backup" || name == ".git" || strings.HasSuffix(name, ".tfplan") || strings.HasSuffix(name, ".tfstate") || strings.Contains(name, ".tfstate.") && !project.IsConfig(name) || name == "crash.log" || strings.HasPrefix(name, ".terraform.lock.hcl.") {
				return nil
			}
			sub, _ := filepath.Rel(base, path)
			target := filepath.Join(dest, "source", sub)
			if d.IsDir() {
				if dest != "" {
					return os.MkdirAll(target, 0700)
				}
				return nil
			}
			if !d.Type().IsRegular() {
				return fmt.Errorf("cannot isolate %s: expected regular file", sub)
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			in, err := os.Open(path)
			if err != nil {
				return err
			}
			defer func() { _ = in.Close() }()
			_, _ = fmt.Fprintf(h, "%q %d %o\n", sub, info.Size(), info.Mode().Perm())
			var output io.Writer = h
			var out *os.File
			if dest != "" {
				out, err = os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600|info.Mode().Perm()&0100)
				if err != nil {
					return err
				}
				output = io.MultiWriter(out, h)
			}
			_, err = io.Copy(output, in)
			if out != nil {
				err = errors.Join(err, out.Close())
			}
			return err
		})
		if err != nil {
			return "", "", err
		}
	}
	return source, fmt.Sprintf("%x", h.Sum(nil)), nil
}

func digest(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	_, err = io.Copy(h, f)
	return fmt.Sprintf("%x", h.Sum(nil)), errors.Join(err, f.Close())
}

// Never discard a state file that Terraform could not persist. A failed
// permission change or move leaves the original private directory intact.
func (r Runner) finish(w work, out *Outcome, runErr *error) {
	path := filepath.Join(w.source, "errored.tfstate")
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		out.CleanupErr = w.remove()
		return
	}
	out.Recovery = path
	*runErr = errors.New("state save failed. Inspect the recovery file before proceeding")
	if err != nil || !info.Mode().IsRegular() || os.Chmod(path, 0600) != nil {
		return
	}
	parent := filepath.Join(r.Data, "recovery")
	if os.MkdirAll(parent, 0700) != nil {
		return
	}
	dir, err := os.MkdirTemp(parent, "upload-"+r.Slot+"-")
	if err != nil {
		return
	}
	saved := filepath.Join(dir, "errored.tfstate")
	if err = os.Rename(path, saved); err != nil {
		_ = os.Remove(dir)
		return
	}
	out.Recovery = saved
	out.CleanupErr = w.remove()
}

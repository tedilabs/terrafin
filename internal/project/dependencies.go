package project

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/hashicorp/hcl/v2"
)

// Parent is the declaring module's Terraform address, empty for the root.
// The lock and last init describe the root's selection, never the group key.
type Dependency struct {
	Name, Source, Version string
	Installed, Locked     string
	Parent                string
}

type DependencyQuery struct {
	Providers bool
	Nested    bool
}

type declarations struct {
	modules, providers []Dependency
	blocks             hcl.Blocks
	err                error
}

type dependencyTree struct {
	DependencyQuery
	root, dataDir string
	manifest      map[string]installedModule
	parsed        map[string]declarations
	active        map[string]bool
	result        []Dependency
	issues        []error
	visits        int
	onModule      func(string, string, hcl.Blocks)
}

// Read follows the call graph without running Terraform or scanning unrelated
// directories in an installation. Only the consuming root selects providers.
func (q DependencyQuery) Read(ctx context.Context, root, dataDir string) ([]Dependency, error) {
	return q.read(ctx, root, dataDir, nil)
}

func (q DependencyQuery) read(ctx context.Context, root, dataDir string, onModule func(string, string, hcl.Blocks)) ([]Dependency, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if dataDir == "" {
		dataDir = filepath.Join(root, ".terraform")
	}
	tree := dependencyTree{DependencyQuery: q, root: root, dataDir: dataDir, onModule: onModule,
		parsed: map[string]declarations{}, active: map[string]bool{}}
	if !q.Providers || q.Nested {
		tree.manifest = moduleManifest(root, dataDir)
	}
	tree.visit(ctx, moduleLocation{dir: root})
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if q.Providers && len(tree.result) > 0 {
		locks, err := providerLocks(root)
		if err != nil {
			tree.issues = append(tree.issues, err)
		}
		for i, d := range tree.result {
			tree.result[i].Locked = locks[d.Source]
		}
	}
	return tree.result, errors.Join(tree.issues...)
}

// Parse a shared local directory once, but retain each distinct call path.
func (tree *dependencyTree) directory(dir string) declarations {
	if d, ok := tree.parsed[dir]; ok {
		return d
	}
	if dir != tree.root && !unlinkedDirectory(tree.root, dir) {
		return declarations{err: errors.New("module directory missing or linked")}
	}
	schema := []hcl.BlockHeaderSchema{{Type: "module", LabelNames: []string{"name"}}}
	if tree.Providers || tree.onModule != nil {
		schema = append(schema, hcl.BlockHeaderSchema{Type: "terraform"})
		schema = append(schema, providerBlocks...)
	}
	if tree.onModule != nil {
		schema = append(schema, hcl.BlockHeaderSchema{Type: "variable", LabelNames: []string{"name"}}, hcl.BlockHeaderSchema{Type: "locals"})
	}
	blocks, err := configBlocks(dir, schema)
	if err != nil {
		return declarations{err: err}
	}
	var d declarations
	if tree.onModule != nil {
		d.blocks = blocks
	}
	if tree.Nested || !tree.Providers {
		d.modules, d.err = moduleCalls(dir, blocks)
	}
	if tree.Providers {
		d.providers, err = providerDeclarations(blocks)
		d.err = errors.Join(d.err, err)
	}
	tree.parsed[dir] = d
	return d
}

func moduleAddress(key string) string {
	if key == "" {
		return ""
	}
	return "module." + strings.ReplaceAll(key, ".", ".module.")
}

func (tree *dependencyTree) issue(key string, err error) {
	if key != "" {
		err = fmt.Errorf("%s · %w", moduleAddress(key), err)
	}
	tree.issues = append(tree.issues, err)
}

func (tree *dependencyTree) visit(ctx context.Context, loc moduleLocation) {
	if tree.active[loc.dir] {
		tree.issue(loc.key, errors.New("module cycle"))
		return
	}
	// Acyclic graphs can expand exponentially through repeated calls.
	if len(tree.active) >= 64 {
		tree.issue(loc.key, errors.New("module traversal limit reached"))
		return
	}
	tree.active[loc.dir] = true
	defer delete(tree.active, loc.dir)
	d := tree.directory(loc.dir)
	if d.err != nil {
		tree.issue(loc.key, d.err)
	}
	parent := moduleAddress(loc.key)
	if tree.onModule != nil {
		tree.onModule(parent, loc.dir, d.blocks)
	}
	for _, dep := range d.providers {
		dep.Parent = parent
		tree.result = append(tree.result, dep)
	}
	for _, call := range d.modules {
		if ctx.Err() != nil {
			return
		}
		tree.visits++
		const maxCalls = 10000
		if tree.visits > maxCalls {
			if tree.visits == maxCalls+1 {
				tree.issue(loc.key, errors.New("module traversal limit reached"))
			}
			return
		}
		key := call.Name
		if loc.key != "" {
			key = loc.key + "." + key
		}
		call.Parent = parent
		var next moduleLocation
		var err error
		if filepath.IsAbs(call.Source) {
			next, err = loc.local(key, &call)
			if err != nil {
				tree.issue(key, err)
				continue
			}
		} else if entry, ok := tree.manifest[key]; ok && entry.matches(call) {
			next, err = entry.location(tree.root, tree.dataDir, call)
			if err == nil || !tree.Nested {
				call.Installed = entry.Version
			}
		} else {
			err = errors.New("installation missing or stale")
		}
		if !tree.Providers {
			tree.result = append(tree.result, call)
		}
		if !tree.Nested {
			continue
		}
		if err != nil {
			tree.issue(key, err)
			continue
		}
		tree.visit(ctx, next)
	}
}

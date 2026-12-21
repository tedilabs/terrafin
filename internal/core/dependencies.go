package core

import (
	"context"
	"errors"

	"github.com/tedilabs/terrafin/internal/project"
	tf "github.com/tedilabs/terrafin/internal/terraform"
)

// Keep code references out of recurring run snapshots and the journal.
type DependencyProject struct {
	Root       string
	Calls      []project.Dependency
	Workspaces []string
	Listed     bool
	Problem    string
}

func (a *Client) Modules(ctx context.Context) ([]DependencyProject, error) {
	return a.dependencies(ctx, false)
}

func (a *Client) Providers(ctx context.Context) ([]DependencyProject, error) {
	return a.dependencies(ctx, true)
}

// Read declarations and local workspace names. A backend lookup requires
// a separate choice to inspect a module's or provider's consumers.
func (a *Client) dependencies(ctx context.Context, providers bool) ([]DependencyProject, error) {
	c := a.core
	c.mu.Lock()
	if err := a.ready(); err != nil {
		c.mu.Unlock()
		return nil, err
	}
	catalog := a.scope.Catalog
	read := tf.Runner{Data: c.dir, Env: a.env}.ModuleCalls
	if providers {
		read = project.ReadProviders
	}
	c.mu.Unlock()
	var result []DependencyProject
	for _, p := range catalog.Projects {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		calls, err := read(p.Path)
		if err == nil && len(calls) == 0 {
			continue
		}
		entry := DependencyProject{Root: p.Path, Calls: calls}
		if err != nil {
			entry.Problem = err.Error()
		}
		if len(p.Preview) > 0 {
			entry.Workspaces, entry.Listed = p.Preview, true
		} else if p.Kind == "local" && len(calls) > 0 {
			// Confine automatic enumeration to local paths, even if the
			// configuration has changed since initial discovery.
			if conf, e := project.InspectBackend(p.Path); e == nil && conf.Kind == "local" {
				entry.Workspaces, e = conf.LocalWorkspaces(p.Path)
				entry.Listed = e == nil
			}
		}
		result = append(result, entry)
	}
	return result, nil
}

func (a *Client) ModuleWorkspaces(ctx context.Context, root string) ([]string, error) {
	c := a.core
	c.mu.Lock()
	if err := a.ready(); err != nil {
		c.mu.Unlock()
		return nil, err
	}
	_, found := a.scope.Project(root)
	runner := tf.Runner{Data: c.dir, Env: a.env, Timeout: a.scope.Settings.LockTimeout}
	c.mu.Unlock()
	if !found {
		return nil, errors.New("project unavailable. Rescan first")
	}
	select {
	case c.probeSlots <- struct{}{}:
		defer func() { <-c.probeSlots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return runner.ModuleWorkspaces(ctx, root)
}

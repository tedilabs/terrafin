package core

import (
	"context"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/tedilabs/terrafin/internal/project"
	tf "github.com/tedilabs/terrafin/internal/terraform"
)

type GraphKind string

const (
	GraphLinks     GraphKind = "Links"
	GraphResources GraphKind = "Resources"
	GraphModules   GraphKind = "Modules"
	GraphPlan      GraphKind = "Plan"
)

type GraphQuery struct {
	Kind     GraphKind
	Target   tf.Target
	Run      int
	Revision uint64
}

// RunGraph reads history only. A run may be archived or outside the current
// checkout. Reading a graph can never grant a plan review.
func (a *Client) RunGraph(id int) (tf.RunGraph, error) {
	c := a.core
	c.mu.Lock()
	err := a.ready()
	if r := c.run(id); err == nil && (r == nil || !r.HasRunGraph()) {
		err = errors.New("select a plan or apply run")
	}
	c.mu.Unlock()
	if err != nil {
		return tf.RunGraph{}, err
	}
	return c.history.runGraph(id)
}

// Graphs are connection-scoped reads. They never call Inspect, which records
// an operator's review and can enable a later approval.
func (a *Client) Graph(ctx context.Context, q GraphQuery) (tf.Graph, error) {
	c := a.core
	c.mu.Lock()
	if err := a.ready(); err != nil {
		c.mu.Unlock()
		return tf.Graph{}, err
	}
	scope := a.scope
	scan := a.scan
	runner := tf.Runner{Data: c.dir, Env: a.env, Timeout: scope.Settings.LockTimeout}
	catalog, targets := scope.Catalog, maps.Clone(scope.Workspaces)
	saved, record, err := a.graphTarget(q)
	var source string
	if err == nil && q.Kind == GraphResources && q.Run != 0 {
		source = c.run(q.Run).Job.SourceHash
	}
	c.mu.Unlock()
	if err != nil {
		return tf.Graph{}, err
	}

	select {
	case c.probeSlots <- struct{}{}:
		defer func() { <-c.probeSlots }()
	case <-ctx.Done():
		return tf.Graph{}, ctx.Err()
	}
	var g tf.Graph
	switch q.Kind {
	case GraphModules:
		g, err = runner.ModuleGraph(ctx, q.Target.Root)
	case GraphResources:
		g, err = runner.ResourceGraph(ctx, q.Target, source)
	case GraphPlan:
		g, err = runner.PlanGraph(ctx, saved, record)
	case GraphLinks:
		var refs []project.StateReference
		if saved != nil {
			refs, err = runner.PlanReferences(ctx, saved, record)
			if err != nil {
				return tf.Graph{}, err
			}
		}
		g, err = runner.WorkspaceGraph(ctx, q.Target, catalog, targets, refs)
	default:
		return tf.Graph{}, errors.New("unknown graph")
	}
	if err != nil {
		return tf.Graph{}, err
	}
	if ctx.Err() != nil {
		return tf.Graph{}, ctx.Err()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if a.scope != scope || a.scan != scan {
		return tf.Graph{}, errors.New("project scope changed. Open the graph again")
	}
	if _, _, err = a.graphTarget(q); err != nil {
		return tf.Graph{}, err
	}
	return g, nil
}

// Called under the core mutex before and after any external work.
func (a *Client) graphTarget(q GraphQuery) (*tf.Review, *tf.PlanRecord, error) {
	t := q.Target
	if _, ok := a.scope.Project(t.Root); !ok {
		return nil, nil, errors.New("open this project first")
	}
	if q.Kind == GraphModules {
		return nil, nil, nil
	}
	if t.Key == "" || !slices.Contains(a.scope.Workspaces[t.Root], t) {
		return nil, nil, errors.New("workspace changed. Reload it first")
	}
	if q.Kind == GraphResources && q.Run != 0 {
		r := a.core.run(q.Run)
		if r == nil || !r.HasRunGraph() || r.Commit || !r.Status.Active() || r.Revision != q.Revision ||
			r.Job.Target != t || r.Job.SourceHash == "" {
			return nil, nil, errors.New("live plan changed")
		}
		return nil, nil, nil
	}
	if q.Kind != GraphPlan && (q.Kind != GraphLinks || q.Run == 0) {
		return nil, nil, nil
	}
	run, v := a.core.run(q.Run), a.core.reviews[q.Run]
	if v == nil || run == nil || run.plan == nil || !run.Open() || run.Status != Pending || run.Revision != q.Revision || !time.Now().Before(v.Expires) ||
		v.Job.Target.Root != t.Root || v.Job.Target.Workspace != t.Workspace || v.Job.Target.Key != t.Key {
		return nil, nil, errors.New("saved plan is no longer available for this workspace")
	}
	return v, run.plan, nil
}

package terraform

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/tedilabs/terrafin/internal/project"
)

// ResourceGraph asks Terraform for configuration relationships only.
// Even "graph" can open a backend. Override it inside the isolated copy
// and keep both the default and named state paths private to this read.
func (r Runner) ResourceGraph(ctx context.Context, t Target) (g Graph, err error) {
	c, err := project.Inspect(t.Root)
	if err != nil {
		return g, err
	}
	if !project.ValidName(t.Workspace) || t.Backend != c.Kind {
		return g, errors.New("workspace changed. Reload the project")
	}
	w, err := r.stage(ctx, t.Root, c)
	if err != nil {
		return g, err
	}
	defer func() { err = errors.Join(err, w.remove()) }()
	if varFile(w.source, t.Workspace) != t.VarFile {
		return g, ErrWorkspaceFileChanged
	}
	entries, err := os.ReadDir(w.source)
	if err != nil {
		return g, err
	}
	// Sort after any existing override, including an override in JSON.
	var last string
	for _, entry := range entries {
		if project.IsConfig(entry.Name()) {
			last = entry.Name()
		}
	}
	if err = os.WriteFile(filepath.Join(w.source, last+"_override.tf"), []byte("terraform {\n  backend \"local\" {}\n}\n"), 0600); err != nil {
		return g, err
	}
	w.conf = project.Config{Kind: "local", Path: filepath.Join(w.dir, "empty.tfstate"), WorkspaceDir: filepath.Join(w.dir, "workspaces")}
	args := []string{"graph", "-no-color"}
	var notice string
	if t.VarFile != "" {
		help, e := r.capture(ctx, w, t.Workspace, "graph", "-help")
		if e != nil {
			return g, e
		}
		if bytes.Contains(help, []byte("-var-file=")) {
			args = append(args, "-var-file="+t.VarFile)
		} else {
			notice = "This Terraform version cannot pass workspace variable files to graph"
		}
	}
	if err = r.init(ctx, w, t.Workspace, nil); err != nil {
		return g, err
	}
	raw, err := r.capture(ctx, w, t.Workspace, args...)
	if err != nil {
		return g, err
	}
	g, err = dependencyGraph(raw, nil)
	g.Notice = notice
	return g, err
}

// PlanGraph never records an inspection, consumes the review or extends
// its lifetime. The plan path is derived from a verified daemon record.
func (r Runner) PlanGraph(ctx context.Context, saved *Review, p *PlanRecord) (Graph, error) {
	raw, data, err := r.planData(ctx, saved, p, true)
	if err != nil {
		return Graph{}, err
	}
	defer clear(data)
	// Ignore all values, including sensitive outputs and provider settings.
	var plan struct {
		Changes []struct {
			Address         string
			PreviousAddress string `json:"previous_address"`
			Change          struct {
				Actions   []string
				Importing *struct{}
			}
		} `json:"resource_changes"`
	}
	if json.Unmarshal(data, &plan) != nil {
		return Graph{}, errors.New("cannot read saved plan changes")
	}
	changes := map[string]string{}
	for _, item := range plan.Changes {
		action := strings.Join(item.Change.Actions, "/")
		if item.Change.Importing != nil {
			action = "import"
		} else if item.PreviousAddress != "" && action == "no-op" {
			action = "move"
		}
		if item.Address != "" && action != "" {
			changes[item.Address] = action
		}
	}
	return dependencyGraph(raw, changes)
}

func (r Runner) planData(ctx context.Context, saved *Review, p *PlanRecord, wantGraph bool) ([]byte, []byte, error) {
	if p == nil || saved == nil || saved.consumed.Load() || !time.Now().Before(saved.Expires) {
		return nil, nil, ErrPlanInvalid
	}
	v, err := r.checkedPlan(ctx, saved, p)
	if err != nil {
		return nil, nil, err
	}
	file := filepath.Join(v.work.dir, "plan.tfplan")
	var raw []byte
	if wantGraph {
		raw, err = r.capture(ctx, v.work, v.Job.Target.Workspace, "graph", "-no-color", "-plan="+file)
		if err != nil {
			return nil, nil, err
		}
	}
	data, err := r.capture(ctx, v.work, v.Job.Target.Workspace, "show", "-json", file)
	if err != nil {
		return nil, nil, err
	}

	if saved.consumed.Load() || !time.Now().Before(v.Expires) || !p.matches(v.work.dir) {
		clear(data)
		return nil, nil, ErrPlanInvalid
	}
	return raw, data, nil
}

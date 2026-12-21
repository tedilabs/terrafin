package terraform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/tedilabs/terrafin/internal/project"
	ctyjson "github.com/zclconf/go-cty/cty/json"
)

// Backend identity is private to the lookup. Neither backend arguments nor
// values read from variable files belong in the graph or the journal.
type destination struct{ backend, namespace, location string }

func (r Runner) destination(root, ws string, c project.Config) destination {
	switch c.Kind {
	case "local":
		file, dir := c.LocalPaths(root)
		if ws != "default" {
			file = filepath.Join(dir, ws, "terraform.tfstate")
		}
		return destination{"local", "", canonical(file)}
	case "s3":
		if c.S3.Unsupported || c.Bucket == "" || c.Key == "" {
			return destination{}
		}
		endpoint := c.S3.Endpoint
		if endpoint == "" {
			endpoint = r.get("AWS_ENDPOINT_URL_S3")
		}
		if endpoint == "" {
			endpoint = r.get("AWS_ENDPOINT_URL")
		}
		key := c.Key
		if ws != "default" {
			key = path.Join(c.Prefix, ws, key)
		}
		return destination{"s3", strings.TrimSuffix(endpoint, "/"), c.Bucket + "/" + key}
	case "remote":
		host := strings.ToLower(c.Host)
		if host == "" {
			host = "app.terraform.io"
		}
		if hostPattern.MatchString(host) && project.ValidName(c.Org) && project.ValidName(c.Name) {
			return destination{"remote", host + "/" + c.Org, c.Name}
		}
	}
	return destination{}
}

func (r Runner) loadedDestination(t Target, c project.Config) destination {
	if t.Hosted() {
		// The loaded target already resolved any CLI alias to the full server name.
		namespace, ok := strings.CutSuffix(t.Location, "/"+t.ServerName)
		if t.ServerID == "" || !ok || t.ServerName == "" {
			return destination{}
		}
		return destination{"remote", namespace, t.ServerName}
	}
	return r.destination(t.Root, t.Workspace, c)
}

func workspaceID(root, ws string) string { return root + "\x00" + ws }

// WorkspaceGraph indexes only this terminal's loaded roots and local
// previews. Opening a graph must not enumerate remote projects or load state.
func (r Runner) WorkspaceGraph(ctx context.Context, target Target, catalog project.Catalog, loaded map[string][]Target, observed []project.StateReference) (Graph, error) {
	g := Graph{Focus: workspaceID(target.Root, target.Workspace)}
	nodes := map[string]GraphNode{}
	known := map[destination]string{}
	type reader struct {
		root, id string
		ref      project.StateReference
		evidence string
	}
	var reads []reader
	skipped := 0
	for _, p := range catalog.Projects {
		if ctx.Err() != nil {
			return Graph{}, ctx.Err()
		}
		targets := loaded[p.Path]
		if len(targets) == 0 && len(p.Preview) == 0 {
			if !p.Candidate {
				skipped++
			}
			continue
		}
		c, err := project.InspectBackend(p.Path)
		if err != nil || c.Kind != p.Kind {
			skipped++
			continue
		}
		if len(targets) == 0 && c.Kind == "local" {
			for _, ws := range p.Preview {
				targets = append(targets, Target{Root: p.Path, Workspace: ws, Backend: "local", VarFile: varFile(p.Path, ws)})
			}
		}
		files := map[string]string{}
		name := p.Name
		if name == "" || name == "." {
			name = filepath.Base(p.Path)
		}
		for _, t := range targets {
			id := workspaceID(t.Root, t.Workspace)
			nodes[id] = GraphNode{ID: id, Label: name + "/" + t.Workspace, Kind: t.Backend, Detail: t.WorkspaceLabel()}
			files[t.Workspace] = t.VarFile
			key := r.loadedDestination(t, c)
			if key != (destination{}) {
				if _, exists := known[key]; exists {
					known[key] = ""
				} else {
					known[key] = id
				}
			}
		}
		refs, err := project.ReadReferences(ctx, p.Path, r.sourceDataDir(p.Path), files, r.Env)
		if err != nil {
			skipped++
		}
		for _, ws := range slices.Sorted(maps.Keys(refs)) {
			for _, ref := range refs[ws] {
				reads = append(reads, reader{p.Path, workspaceID(p.Path, ws), ref, "Declared"})
			}
		}
	}
	if ctx.Err() != nil {
		return Graph{}, ctx.Err()
	}
	if _, ok := nodes[g.Focus]; !ok {
		return Graph{}, errors.New("workspace changed. Reload the project")
	}
	for _, ref := range observed {
		reads = append(reads, reader{target.Root, g.Focus, ref, "Observed"})
	}
	adjacent := map[string][]string{}
	for _, read := range reads {
		key := r.destination(read.root, read.ref.Workspace, read.ref.Config)
		from, match := known[key]
		if from == "" {
			kind := "External"
			if key == (destination{}) || match {
				kind = "Unresolved"
			}
			from = read.id + "\x00" + read.ref.Address + "\x00" + read.evidence
			nodes[from] = GraphNode{ID: from, Label: read.ref.Address, Kind: kind, Detail: read.ref.Config.Kind}
		}
		g.Edges = append(g.Edges, GraphEdge{From: from, To: read.id, Detail: read.evidence + " · " + read.ref.Address})
		adjacent[from] = append(adjacent[from], read.id)
		adjacent[read.id] = append(adjacent[read.id], from)
	}
	// Keep the connected component, including upstream and downstream hops.
	seen := map[string]bool{g.Focus: true}
	queue := []string{g.Focus}
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		g.Nodes = append(g.Nodes, nodes[id])
		for _, next := range adjacent[id] {
			if !seen[next] {
				seen[next] = true
				queue = append(queue, next)
			}
		}
	}
	g.Edges = slices.DeleteFunc(g.Edges, func(e GraphEdge) bool { return !seen[e.From] })
	if skipped != 0 {
		g.Notice = fmt.Sprintf("Partial scope · unloaded or incomplete projects %d", skipped)
	}
	return g, nil
}

func (r Runner) ModuleGraph(ctx context.Context, root string) (Graph, error) {
	calls, err := r.Dependencies(ctx, root, project.DependencyQuery{Nested: true})
	if ctx.Err() != nil {
		return Graph{}, ctx.Err()
	}
	g := Graph{Focus: "root", Nodes: []GraphNode{{ID: "root", Label: filepath.Base(root), Kind: "Root", Detail: root}}}
	if err != nil {
		g.Notice = "Partial module tree · " + err.Error()
	}
	for _, call := range calls {
		id, parent, kind := "module."+call.Name, call.Parent, "IMPLICIT"
		if parent == "" {
			parent, kind = "root", "EXPLICIT"
		} else {
			id = parent + "." + id
		}
		source := call.Source
		if filepath.IsAbs(source) {
			if rel, e := filepath.Rel(root, source); e == nil {
				source = rel
			}
		}
		detail := source + " · " + call.Version
		if call.Installed != "" {
			detail += " · installed " + call.Installed
		}
		g.Nodes = append(g.Nodes, GraphNode{ID: id, Label: id, Kind: kind, Detail: detail})
		g.Edges = append(g.Edges, GraphEdge{From: parent, To: id})
	}
	return g, nil
}

// PlanReferences considers only built-in state readers present in this
// plan's prior snapshot. Declarative references may differ from these.
func (r Runner) PlanReferences(ctx context.Context, saved *Review, record *PlanRecord) ([]project.StateReference, error) {
	_, data, err := r.planData(ctx, saved, record, false)
	if err != nil {
		return nil, err
	}
	defer clear(data)
	return observedReferences(data)
}

func observedReferences(data []byte) ([]project.StateReference, error) {
	type module struct {
		Resources []struct {
			Address, Mode, Type string
			Provider            string `json:"provider_name"`
			Values              struct {
				Backend, Workspace, Config json.RawMessage
			}
		}
		Children []module `json:"child_modules"`
	}
	var doc struct {
		Prior struct {
			Values struct {
				Root module `json:"root_module"`
			}
		} `json:"prior_state"`
	}
	if json.Unmarshal(data, &doc) != nil {
		return nil, errors.New("cannot read plan references")
	}
	var refs []project.StateReference
	var inspect func(module)
	inspect = func(m module) {
		for _, resource := range m.Resources {
			if resource.Mode != "data" || resource.Type != "terraform_remote_state" || resource.Provider != project.BuiltinTerraform {
				continue
			}
			var backend, workspace string
			var config ctyjson.SimpleJSONValue
			v := resource.Values
			if json.Unmarshal(v.Backend, &backend) != nil || json.Unmarshal(v.Config, &config) != nil ||
				len(v.Workspace) > 0 && json.Unmarshal(v.Workspace, &workspace) != nil {
				continue
			}
			if workspace == "" {
				workspace = "default"
			}
			refs = append(refs, project.RemoteReference(resource.Address, backend, workspace, config.Value))
		}
		for _, child := range m.Children {
			inspect(child)
		}
	}
	inspect(doc.Prior.Values.Root)
	return refs, nil
}

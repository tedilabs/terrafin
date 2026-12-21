package terraform

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestGraphDOT(t *testing.T) {
	raw := []byte(`digraph G {
 subgraph "cluster_module.web" {
 "module.web.terraform_data.worker" [label="terraform_data.worker"];
 }
 "terraform_data.isolated";
 "terraform_data.gateway" -> "module.web.terraform_data.worker" -> "terraform_data.network";
 "terraform_data.gateway" -> "module.web.terraform_data.worker";
 }`)
	g, err := dependencyGraph(raw, nil)
	if err != nil || len(g.Nodes) != 4 || len(g.Edges) != 2 ||
		!slices.Contains(g.Edges, GraphEdge{From: "module.web.terraform_data.worker", To: "terraform_data.gateway"}) ||
		!slices.Contains(g.Edges, GraphEdge{From: "terraform_data.network", To: "module.web.terraform_data.worker"}) {
		t.Fatal(g, err)
	}
	for _, s := range []string{"", "ERROR private", "graph { a -- b }", "digraph { a -> { b c } }"} {
		if _, err := dependencyGraph([]byte(s), nil); err == nil || strings.Contains(err.Error(), "private") {
			t.Fatal(s, err)
		}
	}
}

func TestGraphPlanProjection(t *testing.T) {
	raw := []byte(`digraph {
 subgraph "root" {
 "[root] terraform_data.front" -> "[root] module.web.output.id (expand)" -> "[root] module.web.terraform_data.worker[\"blue\"]";
 "[root] module.web.terraform_data.worker[\"blue\"]" -> "[root] module.web.terraform_data.worker (expand)" -> "[root] terraform_data.old (destroy)";
 "[root] terraform_data.old (destroy)" -> "[root] provider[\"example\"]";
 }
 }`)
	changes := map[string]string{"terraform_data.front": "update", `module.web.terraform_data.worker["blue"]`: "create", "terraform_data.old": "delete", "terraform_data.unchanged": "no-op"}
	g, err := dependencyGraph(raw, changes)
	if err != nil || len(g.Nodes) != 3 || len(g.Edges) != 2 ||
		!slices.Contains(g.Edges, GraphEdge{From: `module.web.terraform_data.worker["blue"]`, To: "terraform_data.front"}) ||
		!slices.Contains(g.Edges, GraphEdge{From: "terraform_data.old", To: `module.web.terraform_data.worker["blue"]`}) {
		t.Fatal(g, err)
	}
}

func TestGraphWorkspaceAndSavedReview(t *testing.T) {
	r, root := cli(t)
	ctx := t.Context()
	write(t, root, "extra.tf", `resource "terraform_data" "viewer" {
   for_each = toset(["blue","green"])
   input = terraform_data.first.output
 }`)
	ts, err := r.List(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	target := ts[1]
	g, err := r.ResourceGraph(ctx, target, "")
	if err != nil || len(g.Nodes) != 2 || !slices.Contains(g.Edges, GraphEdge{From: "terraform_data.first", To: "terraform_data.viewer"}) {
		t.Fatal(g, err)
	}
	hash, err := r.InputDigest(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.ResourceGraph(ctx, target, "different"); err == nil {
		t.Fatal("allowed live graph from different inputs")
	}
	out, err := r.Prepare(ctx, Job{Target: target, Action: Plan, SourceHash: hash}, func(string) {})
	if err != nil || out.Review == nil {
		t.Fatal(err)
	}
	v := out.Review
	defer v.Discard()
	run := out.RunGraph
	if run == nil || len(run.Changes) != 3 || !slices.Equal(run.Edges, []GraphEdge{{From: "terraform_data.first", To: "terraform_data.viewer"}}) {
		t.Fatal(run)
	}
	if raw, _ := json.Marshal(run); strings.Contains(string(raw), "DO-NOT-LOG") {
		t.Fatal("stored secret in run history")
	}
	record := v.Record()
	saved := record.Restore(v.work.dir, v.Job, v.Counts, v.Expires)
	g, err = r.PlanGraph(ctx, saved, record)
	if err != nil || len(g.Nodes) != 3 || len(g.Edges) != 2 || !slices.Contains(g.Edges, GraphEdge{From: "terraform_data.first", To: `terraform_data.viewer["blue"]`}) {
		t.Fatal(g, err)
	}
	for _, n := range g.Nodes {
		if n.Kind != "create" {
			t.Fatal(n)
		}
	}
	payload, _ := json.Marshal(g)
	if strings.Contains(string(payload), "DO-NOT-LOG") || !record.matches(v.work.dir) || saved.Body != "" || v.consumed.Load() {
		t.Fatal("graph leaked values, changed the plan or consumed the review")
	}
	other := r
	other.Env = append(slices.Clone(r.Env), "AWS_PROFILE=changed")
	if _, err := other.PlanGraph(ctx, v, record); err == nil {
		t.Fatal("wrong environment accepted")
	}
	expired := record.Restore(v.work.dir, v.Job, v.Counts, time.Now().Add(-time.Hour))
	if _, err := r.PlanGraph(ctx, expired, record); err == nil {
		t.Fatal("accepted expired plan")
	}
	write(t, root, "dev.tfvars", `label="changed"`)
	if _, err := r.PlanGraph(ctx, v, record); !errors.Is(err, ErrPlanInvalid) {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(root, ".terraform/environment"))
	if string(b) != "prod" {
		t.Fatal("changed workspace selection")
	}
}

func TestGraphUsesPrivateBackend(t *testing.T) {
	r, root := cli(t)
	write(t, root, "backend.tf", `terraform {
   backend "remote" {
     hostname = "127.0.0.1:7"
     organization = "fiction"
     workspaces { name = "example" }
   }
 }`)
	target := Target{Root: root, Workspace: "default", Backend: "remote", VarFile: "default.tfvars"}
	g, err := r.ResourceGraph(t.Context(), target, "")
	if err != nil || len(g.Nodes) != 1 {
		t.Fatal(g, err)
	}
	entries, err := os.ReadDir(filepath.Join(r.Data, "work"))
	if err != nil || len(entries) > 0 {
		t.Fatal("left a staging directory", err)
	}
	write(t, root, "backend.tf", `terraform {
 backend "local" { path = "unreadable.tfstate" }
 }`)
	write(t, root, "unreadable.tfstate", "invalid")
	target.Backend = "local"
	if _, err := r.ResourceGraph(t.Context(), target, ""); err != nil {
		t.Fatal("read the real backend", err)
	}
	target.VarFile = ""
	if _, err := r.ResourceGraph(t.Context(), target, ""); !errors.Is(err, ErrWorkspaceFileChanged) {
		t.Fatal(err)
	}
}

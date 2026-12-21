package terraform

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/tedilabs/terrafin/internal/project"
)

func TestWorkspaceGraph(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	root := func(name string) string { return filepath.Join(base, name) }
	backend := "terraform {\n backend \"local\" {}\n}\n"
	for _, name := range []string{"network", "web", "edge", "separate"} {
		write(t, root(name), "main.tf", backend)
		for _, ws := range []string{"dev", "stage", "prod"} {
			if err := os.MkdirAll(filepath.Join(root(name), "terraform.tfstate.d", ws), 0700); err != nil {
				t.Fatal(err)
			}
		}
	}
	write(t, root("web"), "inputs.tf", `variable "lane" {}
 data "terraform_remote_state" "network" {
   backend="local"
   workspace=var.lane
   config={workspace_dir="../network/terraform.tfstate.d"}
 }
 data "terraform_remote_state" "external" {
   backend="s3"
   config={bucket="private-endpoint",key="bucket-secret",token="NEVER-SHOW"}
 }
 data "terraform_remote_state" "missing" {
   backend="s3"
   config={bucket="bucket",key=var.unknown}
 }
 `)
	write(t, root("web"), "dev.tfvars", `lane="stage"`)
	write(t, root("web"), "prod.tfvars", `lane="prod"`)
	write(t, root("edge"), "read.tf", `data "terraform_remote_state" "web" {
   backend="local"
   workspace=terraform.workspace
   config={workspace_dir="../web/terraform.tfstate.d"}
 }`)
	cat, err := project.Scan(ctx, base, true)
	if err != nil {
		t.Fatal(err)
	}
	r := Runner{}
	target := Target{Root: root("web"), Workspace: "dev", Backend: "local", VarFile: "dev.tfvars"}
	g, err := r.WorkspaceGraph(ctx, target, cat, nil, nil)
	if err != nil || len(g.Nodes) != 5 || len(g.Edges) != 4 || g.Focus != workspaceID(root("web"), "dev") {
		t.Fatal(g, err)
	}
	if !slices.Contains(g.Edges, GraphEdge{From: workspaceID(root("network"), "stage"), To: g.Focus, Detail: "Declared · data.terraform_remote_state.network"}) || !slices.Contains(g.Edges, GraphEdge{From: g.Focus, To: workspaceID(root("edge"), "dev"), Detail: "Declared · data.terraform_remote_state.web"}) {
		t.Fatal(g)
	}
	body, _ := json.Marshal(g)
	for _, s := range []string{"NEVER-SHOW", "bucket-secret", "private-endpoint", "separate", "prod"} {
		if strings.Contains(string(body), s) {
			t.Fatalf("leaked %s", s)
		}
	}
	if !strings.Contains(string(body), "Unresolved") || !strings.Contains(string(body), "External") {
		t.Fatal(string(body))
	}
}

func TestGraphAndTargetStateLocations(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	local := project.Config{Kind: "local", Path: "private/default.tfstate", WorkspaceDir: "other"}
	s3 := project.Config{Kind: "s3", Bucket: "example", Key: "team/state", Prefix: "env:", Lockfile: true}
	for _, tc := range []struct {
		config   project.Config
		ws, want string
	}{
		{local, "default", filepath.Join(root, "private/default.tfstate")},
		{local, "dev", filepath.Join(root, "other/dev/terraform.tfstate")},
		{s3, "default", "example/team/state"},
		{s3, "dev", "example/env:/dev/team/state"},
	} {
		got := (Runner{}).destination(root, tc.ws, tc.config)
		target, err := targetFor(root, tc.config, tc.ws)
		if err != nil || got.location != tc.want || strings.TrimPrefix(target.Location, "s3://") != tc.want {
			t.Fatalf("%s/%s: graph %q, target %q, want %q: %v", tc.config.Kind, tc.ws, got.location, target.Location, tc.want, err)
		}
	}
	// Read-only references need a location but cannot establish a lock.
	s3.Lockfile = false
	if (Runner{}).destination(root, "dev", s3).location == "" {
		t.Fatal("a read-only S3 reference should resolve without a lock")
	}
	if _, err := targetFor(root, s3, "dev"); err == nil {
		t.Fatal("executable S3 target accepted an unlocked backend")
	}
}

func TestWorkspaceRemoteIdentity(t *testing.T) {
	ctx := t.Context()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	web, s3, other, host := filepath.Join(home, "web"), filepath.Join(home, "s3"), filepath.Join(home, "other"), filepath.Join(home, "host")
	private := filepath.Join(home, "private")
	write(t, web, "main.tf", `terraform {
 backend "local" {}
 }
 data "terraform_remote_state" "storage" {
 backend = "s3"
 workspace = "stage"
 config={bucket="example", key="team/state",workspace_key_prefix="custom"}
 }
 data "tfe_outputs" "hosted" {
 organization="test"
 workspace="test-dev"
 }
 provider "tfe" {
   alias = "private"
   hostname = "private.example.org"
 }
 module "private" {
   source = "./reader"
   providers = { tfe = tfe.private }
 }
 `)
	write(t, web, "reader/main.tf", `data "tfe_outputs" "hosted" {
   organization = "test"
   workspace = "test-dev"
 }
 `)
	for _, dir := range []string{s3, other} {
		extra := ""
		if dir == other {
			extra = `endpoint = "https://storage.example.org"`
		}
		write(t, dir, "main.tf", `terraform {
 backend "s3" {
   bucket = "example"
   key = "team/state"
   workspace_key_prefix = "custom"
   use_lockfile = true
   `+extra+`
 }
 }`)
	}
	write(t, host, "main.tf", `terraform {
 backend "remote" {
   organization = "test"
   workspaces { prefix = "test-" }
 }
 }`)
	write(t, private, "main.tf", `terraform {
 backend "remote" {
   hostname = "private.example.org"
   organization = "test"
   workspaces { prefix = "test-" }
 }
 }`)
	cat, err := project.Scan(ctx, home, true)
	if err != nil {
		t.Fatal(err)
	}
	loaded := map[string][]Target{
		s3:      {{Root: s3, Workspace: "stage", Backend: "s3"}},
		other:   {{Root: other, Workspace: "stage", Backend: "s3"}},
		host:    {{Root: host, Workspace: "dev", ServerName: "test-dev", ServerID: "ws-1", Backend: "remote", Location: "app.terraform.io/test/test-dev"}},
		private: {{Root: private, Workspace: "dev", ServerName: "test-dev", ServerID: "ws-2", Backend: "remote", Location: "private.example.org/test/test-dev"}},
	}
	target := Target{Root: web, Workspace: "default", Backend: "local"}
	g, err := (Runner{}).WorkspaceGraph(ctx, target, cat, loaded, nil)
	if err != nil || len(g.Edges) != 3 || len(g.Nodes) != 4 {
		t.Fatal(g, err)
	}
	for id, reader := range map[string]string{
		workspaceID(s3, "stage"):    "data.terraform_remote_state.storage",
		workspaceID(host, "dev"):    "data.tfe_outputs.hosted",
		workspaceID(private, "dev"): "module.private.data.tfe_outputs.hosted",
	} {
		if !slices.Contains(g.Edges, GraphEdge{From: id, To: g.Focus, Detail: "Declared · " + reader}) {
			t.Fatal(g)
		}
	}
}

func TestModuleGraphCallSites(t *testing.T) {
	root := t.TempDir()
	write(t, root, "main.tf", `module "a" {source="./child"}
 module "b" {source="./child"}
 module "missing" {source="example/missing/aws"}`)
	write(t, root, "child/main.tf", `module "sub" {source="./leaf"}`)
	write(t, root, "child/leaf/main.tf", `output "ok" {value=1}`)
	g, err := (Runner{}).ModuleGraph(t.Context(), root)
	if err != nil || len(g.Nodes) != 6 || len(g.Edges) != 5 || g.Notice == "" || !slices.Contains(g.Edges, GraphEdge{From: "module.b", To: "module.b.module.sub"}) {
		t.Fatal(g, err)
	}
}

func TestObservedReferencesFromSavedPlan(t *testing.T) {
	r, root := cli(t)
	ctx := t.Context()
	path := filepath.Join(filepath.Dir(root), "outside", "state.tfstate")
	write(t, filepath.Dir(path), filepath.Base(path), `{"version":4,"terraform_version":"1.9.8","serial":1,"lineage":"0a58ea51-2e1b-4624-acf4-8d6a0c00ff00","outputs":{"secret":{"value":"DO-NOT-LOG","type":"string","sensitive":true}},"resources":[]}`)
	pathJSON, _ := json.Marshal(path)
	write(t, root, "refs.tf", `data "terraform_remote_state" "sample" {
   backend="local"
   config={path=`+string(pathJSON)+`}
 }
 `)
	ts, err := r.List(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	hash, err := r.InputDigest(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	out, err := r.Prepare(ctx, Job{Target: ts[0], Action: Plan, SourceHash: hash}, func(string) {})
	if err != nil || out.Review == nil {
		t.Fatal(err)
	}
	defer out.Review.Discard()
	refs, err := r.PlanReferences(ctx, out.Review, out.Review.Record())
	if err != nil || len(refs) != 1 || refs[0].Address != "data.terraform_remote_state.sample" || refs[0].Config.Path != path || refs[0].Workspace != "default" {
		t.Fatal(refs, err)
	}
	payload, _ := json.Marshal(refs)
	if strings.Contains(string(payload), "DO-NOT-LOG") {
		t.Fatal("saved output in graph")
	}
}

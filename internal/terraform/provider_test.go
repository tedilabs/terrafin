package terraform

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// This opt-in check downloads the signed random provider from the registry.
// No provider credentials or user Terraform configuration are inherited.
func TestRegistryProvider(t *testing.T) {
	if os.Getenv("TERRAFIN_TEST_RANDOM") != "1" {
		t.Skip("set TERRAFIN_TEST_RANDOM=1 for the public provider registry check")
	}
	r, root := cli(t)
	cache := filepath.Join(r.Data, "provider-cache")
	if err := os.MkdirAll(cache, 0700); err != nil {
		t.Fatal(err)
	}
	r.Env = append(r.Env, "TF_PLUGIN_CACHE_DIR="+cache)
	write(t, root, "main.tf", `terraform {
 backend "local" {}
 required_providers {
   random = { source = "hashicorp/random", version = "3.9.1" }
 }
}
variable "label" { type = string }
resource "random_password" "fixture" {
 length = 24
 keepers = { scope = terraform.workspace, label = var.label }
}
`)
	ctx := t.Context()
	if _, err := r.Prepare(ctx, Job{Action: Init, Target: Target{Root: root}}, func(string) {}); err != nil {
		t.Fatal(err)
	}
	targets, err := r.List(ctx, root)
	if err != nil || len(targets) != 3 {
		t.Fatal("workspace discovery", err)
	}
	var wg sync.WaitGroup
	for _, target := range targets {
		wg.Go(func() {
			var log strings.Builder
			emit := func(line string) { log.WriteString(line) }
			plan, err := r.Prepare(ctx, Job{Action: Plan, Target: target}, emit)
			if err != nil || plan.Review == nil || plan.Counts.Add != 1 {
				t.Error("plan", target.Workspace, err)
				return
			}
			// A warm init must reuse the locked package, leaving the
			// per-run cache for new downloads empty.
			files, err := os.ReadDir(filepath.Join(plan.Review.work.dir, "plugin-cache"))
			if err != nil || len(files) != 0 {
				t.Error("unexpected provider download", target.Workspace, err)
			}
			if _, err := r.Commit(ctx, plan.Review, "", emit); err != nil {
				t.Error("apply", target.Workspace, err)
				return
			}
			show, err := r.Prepare(ctx, Job{Action: State, Target: target}, emit)
			if err != nil || len(show.Resources) != 1 {
				t.Error("state", target.Workspace, err)
				return
			}
			details := show.Resources[0].Details
			if !strings.Contains(details, "label-"+target.Workspace) || strings.Count(details, "(sensitive)") < 2 {
				t.Error("wrong workspace or missing sensitivity mask", target.Workspace)
			}
			raw, err := os.ReadFile(target.Location)
			var state struct {
				Resources []struct {
					Instances []struct{ Attributes map[string]any }
				}
			}
			if err != nil || json.Unmarshal(raw, &state) != nil || len(state.Resources) != 1 || len(state.Resources[0].Instances) != 1 {
				t.Error("unexpected local state", target.Workspace)
				return
			}
			for _, key := range []string{"result", "bcrypt_hash"} {
				value, _ := state.Resources[0].Instances[0].Attributes[key].(string)
				if value == "" || strings.Contains(details, value) || strings.Contains(log.String(), value) {
					t.Error("sensitive field absent from source or exposed in output", key)
				}
			}
		})
	}
	wg.Wait()
	if b, err := os.ReadFile(filepath.Join(root, ".terraform", "environment")); err != nil || string(b) != "prod" {
		t.Fatal("original workspace changed")
	}
}

package project

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestStateReferences(t *testing.T) {
	root := dependencyRoot(t)
	dependencyFile(t, root, "main.tf", `
 variable "lane" { default = "base" }
 locals { key = "env/${terraform.workspace}/state" }
 module "reader" {
   source = "./reader"
   lane = var.lane
 }
 data "terraform_remote_state" "shared" {
   backend = "s3"
   config = {bucket="shared", key=local.key, workspace_key_prefix = "", access_key = var.unknown}
 }
 data "terraform_remote_state" "unknown" {
   backend = "s3"
   workspace = var.missing
   config = {bucket="shared", key="base"}
 }
 data "tfe_outputs" "network" {
   organization="org"
   workspace="network-${terraform.workspace}"
 }
 provider "tfe" { hostname = "tfe.example.org" }
 `)
	dependencyFile(t, root, "reader/main.tf.json", `{"variable":{"lane":{}},"data":{"terraform_remote_state":{"upstream":{"backend":"local","workspace":"${var.lane}","config":{"workspace_dir":"../shared/states"}}}}}`)
	dependencyFile(t, root, "terraform.tfvars", `lane="global"`)
	dependencyFile(t, root, "10.auto.tfvars.json", `{"lane":"auto"}`)
	dependencyFile(t, root, "dev.tfvars", `lane="stage"`)
	for _, tc := range []struct{ ws, file, want string }{{"dev", "dev.tfvars", "stage"}, {"prod", "", "auto"}} {
		refs, err := ReadReferences(t.Context(), root, "", map[string]string{tc.ws: tc.file}, []string{"TF_VAR_lane=env"})
		if err != nil || len(refs[tc.ws]) != 4 {
			t.Fatal(err, refs)
		}
		for _, ref := range refs[tc.ws] {
			c := ref.Config
			switch ref.Address {
			case "module.reader.data.terraform_remote_state.upstream":
				if c.Kind != "local" || ref.Workspace != tc.want || c.WorkspaceDir != "../shared/states" {
					t.Fatal(ref)
				}
			case "data.terraform_remote_state.shared":
				if c.Kind != "s3" || c.Bucket != "shared" || c.Key != "env/"+tc.ws+"/state" || c.Prefix != "" || ref.Workspace != "default" {
					t.Fatal(ref)
				}
			case "data.terraform_remote_state.unknown":
				if c.Kind != "" {
					t.Fatal("guessed workspace", ref)
				}
			case "data.tfe_outputs.network":
				if c.Kind != "remote" || c.Host != "tfe.example.org" || c.Org != "org" || c.Name != "network-"+tc.ws {
					t.Fatal(ref)
				}
			default:
				t.Fatal(ref.Address)
			}
		}
	}
}

func TestStateReferencesPartial(t *testing.T) {
	root := dependencyRoot(t)
	dependencyFile(t, root, "main.tf", `
 terraform {
  required_providers { tfe = { source = "example/tfe" } }
 }
 data "tfe_outputs" "foreign" {
   organization="org"
   workspace="web"
 }
 data "terraform_remote_state" "lane" {
   backend="local"
   workspace=var.undeclared
   config={path="../state"}
 }
 module "missing" { source="example/missing/aws" }
 `)
	refs, err := ReadReferences(t.Context(), root, filepath.Join(root, ".terraform"), map[string]string{"default": ""}, nil)
	if err == nil || !strings.Contains(err.Error(), "missing") || len(refs["default"]) != 1 || refs["default"][0].Config.Kind != "" {
		t.Fatal(refs, err)
	}
}

func TestStateReferencesUseProviderForEachCall(t *testing.T) {
	root := dependencyRoot(t)
	dependencyFile(t, root, "main.tf", `
module "public" {
  source = "./reader"
}
module "private" {
  source = "./through"
  providers = { tfe.partner = tfe.internal }
}
module "unknown" {
  source = "./reader"
  providers = { tfe = tfe.dynamic }
}
provider "tfe" { hostname="public.example.org" }
provider "tfe" {
  alias="internal"
  hostname="private.example.org"
}
provider "tfe" {
  alias="dynamic"
  hostname=var.hostname
}
`)
	dependencyFile(t, root, "through/main.tf.json", `{
  "terraform":{"required_providers":{"tfe":{"source":"hashicorp/tfe","configuration_aliases":["tfe.partner"]}}},
  "module":{"child":{"source":"../reader","providers":{"tfe":"tfe.partner"}}}
}`)
	dependencyFile(t, root, "reader/main.tf", `
data "tfe_outputs" "network" {
  organization = "org"
  workspace = "network-dev"
}`)
	refs, err := ReadReferences(t.Context(), root, "", map[string]string{"dev": ""}, nil)
	if err != nil || len(refs["dev"]) != 3 {
		t.Fatal(err, refs)
	}
	for _, ref := range refs["dev"] {
		switch ref.Address {
		case "module.public.data.tfe_outputs.network":
			if ref.Config.Host != "public.example.org" {
				t.Error(ref.Address, ref.Config.Host)
			}
		case "module.private.module.child.data.tfe_outputs.network":
			if ref.Config.Host != "private.example.org" {
				t.Error(ref.Address, ref.Config.Host)
			}
		case "module.unknown.data.tfe_outputs.network":
			if ref.Config.Kind != "" {
				t.Error("unresolved provider mapped to default", ref.Config.Host)
			}
		default:
			t.Error(ref.Address)
		}
	}
}

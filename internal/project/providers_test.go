package project

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func providerFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for path, body := range files {
		if err := os.WriteFile(filepath.Join(root, path), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestProviderDeclarations(t *testing.T) {
	root := providerFiles(t, map[string]string{
		"main.tf": `terraform {
  required_providers {
    cloud = {
      source = "registry.terraform.io/HashiCorp/aws"
      version = "~>6.0, <6.99"
      configuration_aliases = [cloud.west]
    }
    random = "= 3.6.1"
    team = { source = "registry.example.org:8443/org/tool" }
  }
}
provider "cloud" {
  alias = "west"
  secret_key = "never-display"
}
provider "cloud" { region = var.region }
resource "aws_instance" "vm" {
  provider = cloud.west
  count = 0
}
resource "random_id" "id" {}
data "terraform_remote_state" "network" {}
resource "terraform_data" "data" {}
data "http" "ip" {}
ephemeral "tls_private_key" "key" {}
`,
		".terraform.lock.hcl": `provider "registry.terraform.io/hashicorp/aws" {
 version = "6.75.0"
 hashes = ["never-display"]
}
provider "registry.terraform.io/team/unused" { version = "0.2.0" }
`,
	})
	got, err := (DependencyQuery{Providers: true}).Read(t.Context(), root, "")
	if err != nil {
		t.Fatal(err)
	}
	want := []Dependency{
		{Name: "cloud", Source: "hashicorp/aws", Version: "~> 6.0, < 6.99", Locked: "6.75.0"},
		{Name: "cloud.west", Source: "hashicorp/aws", Version: "~> 6.0, < 6.99", Locked: "6.75.0"},
		{Name: "http", Source: "hashicorp/http", Version: "any"},
		{Name: "random", Source: "hashicorp/random", Version: "3.6.1"},
		{Name: "team", Source: "registry.example.org:8443/org/tool", Version: "any"},
		{Name: "terraform", Source: "terraform.io/builtin/terraform", Version: "built-in"},
		{Name: "tls", Source: "hashicorp/tls", Version: "any"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestProviderJSONAndOverrides(t *testing.T) {
	root := providerFiles(t, map[string]string{
		"versions.tf.json": `{"terraform":{"required_providers":{
		  "cloud":{"source":"custom/one","version":"~> 1.0"},
		  "random":{"version":"3.6.1"}
		}},"provider":{"cloud":{"alias":"eu","region":"secret"}},
		"resource":{"aws_instance":{"vm":{"provider":"cloud.eu"}}}}`,
		"update_override.tf": `terraform {
  required_providers {
    cloud = { source = "custom/two", version = ">= 2" }
  }
}
`,
		"provider.tf": `provider "time" {version = "~>0.10"}`,
	})
	got, err := (DependencyQuery{Providers: true}).Read(t.Context(), root, "")
	want := []Dependency{
		{Name: "cloud", Source: "custom/two", Version: ">= 2"},
		{Name: "cloud.eu", Source: "custom/two", Version: ">= 2"},
		{Name: "random", Source: "hashicorp/random", Version: "3.6.1"},
		{Name: "time", Source: "hashicorp/time", Version: "~> 0.10"},
	}
	if err != nil || !slices.Equal(got, want) {
		t.Fatal(got, err)
	}
}

func TestProviderPartialScan(t *testing.T) {
	root := providerFiles(t, map[string]string{
		"versions.tf": `terraform {
  required_providers {
    ok = { source = "team/okay" }
    bad = { source = "https://credential@host.example.com/a/b" }
    computed = { source = var.name }
    maybe = { version = local.release }
  }
}
provider "computed" {}
resource "bad_key" "this" {}
`,
	})
	got, err := (DependencyQuery{Providers: true}).Read(t.Context(), root, "")
	if err == nil || len(got) != 1 || got[0].Source != "team/okay" || strings.Contains(fmt.Sprint(got, err), "credential") {
		t.Fatal(got, err)
	}
}

func TestResourceOverridePreservesProviderAssignment(t *testing.T) {
	root := providerFiles(t, map[string]string{
		"main.tf": `terraform {
  required_providers {
    cloud = { source = "team/cloud" }
  }
}
resource "aws_instance" "server" { provider = cloud.west }
data "http" "index" {}
`,
		"override.tf": `resource "aws_instance" "server" { count = 0 }
data "http" "index" { provider = cloud.east }
`,
	})
	got, err := (DependencyQuery{Providers: true}).Read(t.Context(), root, "")
	if err != nil || len(got) != 3 || got[0].Name != "cloud" || got[1].Name != "cloud.east" || got[2].Name != "cloud.west" {
		t.Fatal("overrides invented unused providers", got, err)
	}
}

func TestProviderLocksAreAdvisory(t *testing.T) {
	for _, lock := range []string{"link", "broken", `provider "registry.terraform.io/hashicorp/http" {version = "credential"}`} {
		root := providerFiles(t, map[string]string{"main.tf": `data "http" "url" {}`})
		path := filepath.Join(root, ".terraform.lock.hcl")
		if lock == "link" {
			if err := os.Symlink("main.tf", path); err != nil {
				t.Fatal(err)
			}
		} else if err := os.WriteFile(path, []byte(lock), 0600); err != nil {
			t.Fatal(err)
		}
		got, err := (DependencyQuery{Providers: true}).Read(t.Context(), root, "")
		if err == nil || len(got) != 1 || got[0].Locked != "" || !strings.Contains(err.Error(), ".terraform.lock.hcl") || strings.Contains(err.Error(), "credential") {
			t.Fatal(got, err)
		}
	}
}

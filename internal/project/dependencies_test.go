package project

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func dependencyFile(t *testing.T, root, file, content string) {
	t.Helper()
	path := filepath.Join(root, file)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func dependencyRoot(t *testing.T) string {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(base, "app")
}

func TestNestedLocalDependencies(t *testing.T) {
	root := dependencyRoot(t)
	dependencyFile(t, root, "main.tf", `module "one" { source = "../shared" }
module "two" {
  source = "../shared"
  count  = 0
}
terraform {
  required_providers {
    cloud = {source = "hashicorp/aws", version = "~> 6.0"}
  }
}
`)
	dependencyFile(t, root, "../shared/main.tf.json", `{"module":{"child":{"source":"./leaf"}},"terraform":{"required_providers":{"cloud":{"source":"hashicorp/aws","version":"~>6.0"}}}}`)
	dependencyFile(t, root, "../shared/leaf/main.tf", `terraform {
  required_providers {
    log = {source = "test/telemetry", version = ">=0.1"}
  }
}
provider "log" { alias = "west" }
data "http" "lookup" {}
`)
	dependencyFile(t, root, "../shared/leaf/.terraform.lock.hcl", `provider "registry.terraform.io/test/telemetry" { version = "9.0.0" }`)
	dependencyFile(t, root, ".terraform.lock.hcl", `provider "registry.terraform.io/test/telemetry" { version = "0.2.0" }
provider "registry.terraform.io/hashicorp/aws" { version = "6.1.0" }
provider "registry.terraform.io/test/stale" { version = "1.0.0" }`)
	data := filepath.Join(root, ".terraform")
	modules, err := (DependencyQuery{Nested: true}).Read(t.Context(), root, data)
	if err != nil || len(modules) != 4 {
		t.Fatal(modules, err)
	}
	providers, err := (DependencyQuery{Providers: true, Nested: true}).Read(t.Context(), root, data)
	if err != nil || len(providers) != 9 {
		t.Fatal(providers, err)
	}
	for _, parent := range []string{"module.one", "module.two"} {
		if !slices.Contains(modules, Dependency{Parent: parent, Name: "child", Source: filepath.Join(root, "../shared/leaf"), Version: "local"}) {
			t.Fatal(modules)
		}
		for _, d := range []Dependency{
			{Parent: parent, Name: "cloud", Source: "hashicorp/aws", Version: "~> 6.0", Locked: "6.1.0"},
			{Parent: parent + ".module.child", Name: "log.west", Source: "test/telemetry", Version: ">= 0.1", Locked: "0.2.0"},
			{Parent: parent + ".module.child", Name: "http", Source: "hashicorp/http", Version: "any"},
		} {
			if !slices.Contains(providers, d) {
				t.Errorf("missing %+v in %+v", d, providers)
			}
		}
	}
	if _, err := os.Stat(data); !os.IsNotExist(err) {
		t.Fatal("created a Terraform data directory")
	}
}

func TestInstalledModuleTree(t *testing.T) {
	root := dependencyRoot(t)
	data := filepath.Join(root, "custom")
	dependencyFile(t, root, "root.tf", `module "app" {
 source = "org/service/aws//modules/app"
 version = "~> 2.0"
}
`)
	dependencyFile(t, data, "modules/modules.json", `{"Modules":[
{"Key":"","Source":"","Dir":"."},
{"Key":"app","Source":"registry.terraform.io/org/service/aws//modules/app","Dir":"custom/modules/app/modules/app","Version":"2.4.0"},
{"Key":"app.common","Source":"../common","Dir":"custom/modules/app/modules/common"},
{"Key":"app.common.vpc","Source":"registry.terraform.io/org/network/aws","Dir":"custom/modules/app.common.vpc","Version":"1.4.0"},
{"Key":"orphan","Source":"org/missing/aws","Dir":"custom/modules/orphan","Version":"1.0.0"}
]}`)
	dependencyFile(t, data, "modules/app/modules/app/main.tf", `module "common" {source="../common"}`)
	dependencyFile(t, data, "modules/app/modules/common/main.tf", `module "vpc" {
 source = "org/network/aws"
 version = "~> 1"
}`)
	dependencyFile(t, data, "modules/app.common.vpc/main.tf", `resource "random_id" "test" {}`)
	dependencyFile(t, data, "modules/orphan/main.tf", `provider "ignored" {}`)
	got, err := (DependencyQuery{Nested: true}).Read(t.Context(), root, data)
	want := []Dependency{
		{Name: "app", Source: "org/service/aws//modules/app", Version: "~> 2.0", Installed: "2.4.0"},
		{Parent: "module.app", Name: "common", Source: "org/service/aws//modules/common", Version: "~> 2.0", Installed: "2.4.0"},
		{Parent: "module.app.module.common", Name: "vpc", Source: "org/network/aws", Version: "~> 1", Installed: "1.4.0"},
	}
	if err != nil || !slices.Equal(got, want) {
		t.Fatal(got, err)
	}
	deps, err := (DependencyQuery{Providers: true, Nested: true}).Read(t.Context(), root, data)
	if err != nil || !slices.Equal(deps, []Dependency{{Parent: "module.app.module.common.module.vpc", Name: "random", Source: "hashicorp/random", Version: "any"}}) {
		t.Fatal(deps, err)
	}
}

func TestIncompleteModuleTree(t *testing.T) {
	root := dependencyRoot(t)
	dependencyFile(t, root, "app.tf", `module "cycle" {source="./"}
module "missing" {source="team/missing/aws"}
module "healthy" {source="../healthy"}
module "dynamic" {source=local.v}
`)
	dependencyFile(t, root, "../healthy/main.tf", `provider "http" {}`)
	q := DependencyQuery{Providers: true, Nested: true}
	deps, err := q.Read(t.Context(), root, filepath.Join(root, ".terraform"))
	if len(deps) != 1 || deps[0].Parent != "module.healthy" || err == nil {
		t.Fatal(deps, err)
	}
	for _, part := range []string{"module.cycle", "module.dynamic", "module.missing"} {
		if !strings.Contains(err.Error(), part) {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := q.Read(ctx, root, filepath.Join(root, ".terraform")); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestInstalledGitCalls(t *testing.T) {
	root := dependencyRoot(t)
	for _, tc := range []struct{ source, installed string }{
		{"github.com/example/fixture/modules/app", "git::https://github.com/example/fixture.git//modules/app"},
		{"github.com/example/fixture//modules/app", "git::https://github.com/example/fixture.git//modules/app"},
		{"git::ssh://git@example.com/team/app.git//modules/app", "git::ssh://git@example.com/team/app.git//modules/app"},
	} {
		dependencyFile(t, root, "main.tf", fmt.Sprintf(`module "git" {source="%s?ref=v1"}`, tc.source))
		dependencyFile(t, root, ".terraform/modules/git/modules/app/main.tf", `module "base" {source="../base"}`)
		dependencyFile(t, root, ".terraform/modules/git/modules/base/main.tf", `resource "terraform_data" "test" {}`)
		for _, ref := range []string{"v1", "v2"} {
			dependencyFile(t, root, ".terraform/modules/modules.json", fmt.Sprintf(`{"Modules":[
{"Key":"git","Source":"%s?ref=%s","Dir":".terraform/modules/git/modules/app"}
]}`, tc.installed, ref))
			deps, err := (DependencyQuery{Nested: true}).Read(t.Context(), root, "")
			if ref == "v2" {
				if err == nil || len(deps) != 1 {
					t.Fatal("followed a stale Git reference", deps, err)
				}
				continue
			}
			if err != nil || len(deps) != 2 || deps[1].Version != "v1" || !strings.HasSuffix(deps[1].Source, "//modules/base") {
				t.Fatal(deps, err)
			}
		}
	}
}

func TestUntrustedModuleManifest(t *testing.T) {
	for _, issue := range []string{"wrong-source", "wrong-version", "escape", "link", "duplicate", "malformed"} {
		t.Run(issue, func(t *testing.T) {
			root := dependencyRoot(t)
			dependencyFile(t, root, "main.tf", `module "net" {
 source = "team/network/aws"
 version = "~> 2.0"
}
provider "http" {}
`)
			data := filepath.Join(root, ".terraform")
			dependencyFile(t, root, "../private/config.tf", `provider "wrong" {}`)
			row := map[string]string{"Source": "registry.terraform.io/team/network/aws", "Key": "net", "Version": "2.1.0", "Dir": ".terraform/modules/net"}
			if issue == "link" {
				if err := os.MkdirAll(filepath.Join(data, "modules"), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(filepath.Join(root, "../private"), filepath.Join(data, "modules/net")); err != nil {
					t.Fatal(err)
				}
			} else {
				dependencyFile(t, data, "modules/net/main.tf", `provider "wrong" {}`)
			}
			switch issue {
			case "wrong-source":
				row["Source"] = "git::https://secret@example.com/repo"
			case "wrong-version":
				row["Version"] = "1.9.0"
			case "escape":
				row["Dir"] = "../private"
			}
			rows := []map[string]string{row}
			if issue == "duplicate" {
				rows = append(rows, row)
			}
			text, _ := json.Marshal(map[string]any{"Modules": rows})
			if issue == "malformed" {
				text = []byte("secret")
			}
			dependencyFile(t, data, "modules/modules.json", string(text))
			got, err := (DependencyQuery{Providers: true, Nested: true}).Read(t.Context(), root, data)
			if err == nil || !strings.Contains(err.Error(), "module.net") || strings.Contains(fmt.Sprint(got, err), "secret") || len(got) != 1 || got[0].Source != "hashicorp/http" {
				t.Fatal(got, err)
			}
		})
	}
}

func TestInstalledChildCannotLeavePackage(t *testing.T) {
	root := dependencyRoot(t)
	dependencyFile(t, root, "main.tf", `module "net" {source="team/network/aws"}`)
	dependencyFile(t, root, ".terraform/modules/modules.json", `{"Modules":[
{"Key":"net","Source":"team/network/aws","Version":"1.0.0","Dir":".terraform/modules/net"}
]}`)
	dependencyFile(t, root, ".terraform/modules/net/main.tf", `module "outside" {source="../../../private"}
provider "http" {}`)
	dependencyFile(t, root, "private/main.tf", `provider "wrong" {}`)
	deps, err := (DependencyQuery{Nested: true, Providers: true}).Read(t.Context(), root, "")
	if err == nil || !strings.Contains(err.Error(), "module.net.module.outside") || len(deps) != 1 || deps[0].Source != "hashicorp/http" {
		t.Fatal(deps, err)
	}
}

func TestUnversionedRegistryManifestIsIncomplete(t *testing.T) {
	root := dependencyRoot(t)
	dependencyFile(t, root, "main.tf", `module "pkg" { source = "example/network/aws" }`)
	dependencyFile(t, root, ".terraform/modules/modules.json", `{"Modules":[
{"Key":"pkg","Source":"example/network/aws","Dir":".terraform/modules/pkg"}
]}`)
	dependencyFile(t, root, ".terraform/modules/pkg/main.tf", `provider "wrong" {}`)
	deps, err := (DependencyQuery{Nested: true, Providers: true}).Read(t.Context(), root, "")
	if err == nil || !strings.Contains(err.Error(), "module.pkg") || len(deps) != 0 {
		t.Fatal(deps, err)
	}
}

func TestBoundRepeatedModuleCalls(t *testing.T) {
	root := dependencyRoot(t)
	dir := root
	for range 15 {
		dependencyFile(t, dir, "main.tf", `module "a" {source="./child"}
module "b" {source="./child"}`)
		dir = filepath.Join(dir, "child")
	}
	dependencyFile(t, dir, "main.tf", `provider "http" {}`)
	deps, err := (DependencyQuery{Nested: true}).Read(t.Context(), root, "")
	if err == nil || strings.Count(err.Error(), "limit reached") != 1 || len(deps) != 10000 {
		t.Fatal(len(deps), err)
	}
}

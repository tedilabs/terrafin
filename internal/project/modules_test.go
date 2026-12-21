package project

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestModuleDeclarations(t *testing.T) {
	root := t.TempDir()
	data := filepath.Join(root, "custom")
	if err := os.MkdirAll(filepath.Join(data, "modules"), 0700); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"main.tf": `module "vpc" {
  source = "registry.terraform.io/team/network/aws//modules/vpc"
  version = "~>1.2,  <1.5"
  count = 0
}
module "lib" {
  source = "../common"
}
module "repo" {
  source = "git::https://client:secret@git.example.org/app.git//modules/http?token=secret&ref=v1.2.3&depth=1"
}
module "dynamic" {
  source = var.name
}
module "dynamic_version" {
  source = "team/name/aws"
  version = local.release
}
`,
		"extra.tf.json": `{"module":{"db":{"source":"team/database/aws","version":"= 2.1.0"}}}`,
		"custom/modules/modules.json": `{"Modules":[
          {"Key":"vpc","Source":"registry.terraform.io/team/network/aws//modules/vpc","Version":"1.3.4"},
          {"Key":"db","Source":"registry.terraform.io/team/other/aws","Version":"2.1.0"},
          {"Key":"lib.repo","Source":"team/private/aws","Version":"2.0.0"}
        ]}`,
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	calls, err := (DependencyQuery{}).Read(t.Context(), root, data)
	if err == nil || strings.Contains(fmt.Sprint(calls, err), "secret") {
		t.Fatal("partial scan exposed credentials or hid unresolved calls")
	}
	want := map[string]Dependency{
		"vpc":  {Name: "vpc", Source: "team/network/aws//modules/vpc", Version: "~> 1.2, < 1.5", Installed: "1.3.4"},
		"db":   {Name: "db", Source: "team/database/aws", Version: "2.1.0"},
		"repo": {Name: "repo", Source: "git::https://git.example.org/app.git//modules/http", Version: "v1.2.3"},
		"lib":  {Name: "lib", Source: filepath.Join(root, "../common"), Version: "local"},
	}
	for _, c := range calls {
		if expected := want[c.Name]; c != expected {
			t.Fatalf("got %#v want %#v", c, expected)
		}
		delete(want, c.Name)
	}
	if len(want) > 0 {
		t.Fatal("missed calls", want)
	}
}

func TestModuleOverrides(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"z.tf": `module "network" {
  source = "example/old/aws"
  version = "1.0.0"
}
module "storage" {
  source = var.original
}
`,
		"a_override.tf.json": `{"module":{"network":{"version":"1.1.0"}}}`,
		"override.tf": `module "network" { source = "example/new/aws" }
module "storage" { source = "./actual" }`,
		"z_override.tf": `module "network" { version = "2.0.0" }`,
	}
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	calls, err := (DependencyQuery{}).Read(t.Context(), root, root)
	if err != nil || len(calls) != 2 || calls[0].Source != "example/new/aws" || calls[0].Version != "2.0.0" || calls[1].Source != filepath.Join(root, "actual") {
		t.Fatal(calls, err)
	}
}

func TestModuleSources(t *testing.T) {
	for _, tc := range []struct{ raw, source, version string }{
		{"registry.terraform.io/tedilabs/network/aws", "tedilabs/network/aws", "any"},
		{"app.terraform.io/org/demo/aws", "app.terraform.io/org/demo/aws", "any"},
		{"git::ssh://git@host/x.git?ref=release%2Fx", "git::ssh://host/x.git", "release/x"},
		{"git::git@github.com:team/base.git", "git::ssh://github.com/team/base.git", "HEAD"},
		{"git@github.com:acme/infra//app?ref=v1", "git::ssh://github.com/acme/infra//app", "v1"},
		{"git@github.com:acme/infra//app?ref=v2", "git::ssh://github.com/acme/infra//app", "v2"},
		{"https://name:secret@downloads.example/path.zip?signature=secret#fragment", "https://downloads.example/path.zip", "—"},
		{"../lib/../common", "/repo/common", "local"},
		{"./common", "/repo/app/common", "local"},
	} {
		source, version := moduleSource("/repo/app", tc.raw, "")
		if source != tc.source || version != tc.version {
			t.Errorf("%q = %q %q", tc.raw, source, version)
		}
	}
}

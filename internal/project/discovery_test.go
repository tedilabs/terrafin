package project

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

func fixture(t *testing.T, root, path, body string) {
	t.Helper()
	name := filepath.Join(root, path)
	if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestScope(t *testing.T) {
	root := t.TempDir()
	fixture(t, root, "main.tf", "")
	fixture(t, root, "dev/main.tf", `terraform {
   backend "local" { path = "other.tfstate" }
 }`)
	fixture(t, root, "dev/modules/child/main.tf.json", `{"resource":{}}`)
	fixture(t, root, "other/main.tf", "not valid {")
	for _, path := range []string{".git/mock/main.tf", ".terraform/modules/lib/main.tf", "terraform.tfstate.d/a/main.tf", ".temp.tf", "dev/child/.ignore.tf"} {
		fixture(t, root, path, "")
	}
	if err := os.Symlink(root, filepath.Join(root, "dev/loop")); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	assert := func(sub string, all bool, names ...string) Catalog {
		t.Helper()
		c, err := Discover(ctx, filepath.Join(root, sub), all)
		if err != nil {
			t.Fatal(err)
		}
		var actual []string
		for _, p := range c.Projects {
			actual = append(actual, p.Name)
		}
		if !slices.Equal(actual, names) {
			t.Fatalf("%+v want %v", c, names)
		}
		return c
	}
	assert("dev", false, ".")
	assert("dev", true, ".", "modules/child")
	assert("dev/child", true)
	if assert("dev/child", false, ".").Projects[0].Problem == "" {
		t.Fatal("empty root accepted")
	}
	if out, err := exec.Command("git", "-C", root, "init", "-q").CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	c := assert("dev", true, ".", "dev", "dev/modules/child", "other")
	if !c.Projects[0].Candidate || c.Projects[1].Candidate || c.Projects[3].Problem == "" {
		t.Fatal(c)
	}
}

func TestBackends(t *testing.T) {
	root := t.TempDir()
	fixture(t, root, "network/backend.tf", `terraform {
 backend "s3" {
   bucket = "example"
   key = "test.tfstate"
   use_lockfile = true
 }
}
module "common" { source = "../common" }`)
	fixture(t, root, "common/main.tf", "")
	conf, err := Inspect(filepath.Join(root, "network"))
	if err != nil || conf.Kind != "s3" || !conf.Lockfile || conf.Prefix != "env:" || conf.Bucket != "example" || !slices.Equal(conf.Modules, []string{"../common"}) {
		t.Fatal(conf, err)
	}
	fixture(t, root, "common/main.tf.json", `{"terraform":{"cloud":{"organization":"example","workspaces":{"tags":["app","platform"]}}}}`)
	cloud, err := Inspect(filepath.Join(root, "common"))
	if err != nil || cloud.Kind != "cloud" || cloud.Org != "example" || len(cloud.Tags) != 2 {
		t.Fatal(cloud, err)
	}
	fixture(t, root, "network/other.tf", `terraform {
   backend "local" {}
 }`)
	if _, err = Inspect(filepath.Join(root, "network")); err == nil {
		t.Fatal("ambiguous backend accepted")
	}
}
func TestLocalPathsAndSelection(t *testing.T) {
	root := t.TempDir()
	fixture(t, root, "root.tf", `terraform {
 backend "local" {
   path = "default.tfstate"
   workspace_dir = "workspaces"
 }
}`)
	fixture(t, root, "workspaces/staging/terraform.tfstate", "{}")
	fixture(t, root, "workspaces/dev/terraform.tfstate", "{}")
	fixture(t, root, "workspaces/file", "")
	fixture(t, root, ".terraform/environment", "staging")
	c, err := Inspect(root)
	if err != nil {
		t.Fatal(err)
	}
	names, err := c.LocalWorkspaces(root)
	if err != nil || !slices.Equal(names, []string{"default", "dev", "staging"}) {
		t.Fatal(names, err)
	}
	state, dir := c.LocalPaths(root)
	if state != filepath.Join(root, "default.tfstate") || dir != filepath.Join(root, "workspaces") {
		t.Fatal(state, dir)
	}
	for _, name := range []string{"", "..", "a/b", "a b", "foo\n", "-flag"} {
		if ValidName(name) {
			t.Errorf("invalid workspace %q", name)
		}
	}
}

func TestDiscoveryFromLinkedWorktree(t *testing.T) {
	root := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v", b, err)
		}
	}
	git("init", "-q")
	git("-c", "user.name=Test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false", "commit", "--allow-empty", "-m", "init")
	// A .git file has the same root semantics as a linked checkout.
	gitdir := filepath.Join(root, "git-data")
	if err := os.Rename(filepath.Join(root, ".git"), gitdir); err != nil {
		t.Fatal(err)
	}
	fixture(t, root, ".git", "gitdir: "+gitdir+"\n")
	fixture(t, root, "child/main.tf", "")
	fixture(t, root, "other/main.tf", "")
	c, err := Discover(context.Background(), filepath.Join(root, "child"), true)
	if err != nil || len(c.Projects) != 2 {
		t.Fatal(c, err)
	}
}
func TestWorkspacePreviewStaysInsideLocalRoots(t *testing.T) {
	root := t.TempDir()
	for _, dir := range []string{"api", "linked"} {
		fixture(t, root, dir+"/main.tf", "terraform {\n backend \"local\" {}\n}")
	}
	fixture(t, root, "api/terraform.tfstate.d/dev/item", "")
	fixture(t, root, "api/terraform.tfstate.d/prod/item", "")
	fixture(t, root, "module/main.tf", "")
	fixture(t, root, "s3/main.tf", "terraform {\n backend \"s3\" {}\n}")
	fixture(t, root, "outside/main.tf", "terraform {\n backend \"local\" { workspace_dir = \"../api/terraform.tfstate.d\" }\n}")
	if err := os.Symlink("../api/terraform.tfstate.d", filepath.Join(root, "linked/terraform.tfstate.d")); err != nil {
		t.Fatal(err)
	}
	c, err := Scan(t.Context(), root, true)
	if err != nil || len(c.Projects) != 5 {
		t.Fatal(c, err)
	}
	for _, p := range c.Projects {
		if p.Name == "api" {
			if !slices.Equal(p.Preview, []string{"default", "dev", "prod"}) {
				t.Fatal(p)
			}
		} else if len(p.Preview) != 0 {
			t.Fatal("previewed an external, ambiguous or remote root", p)
		}
	}
}

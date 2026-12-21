package core

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/tedilabs/terrafin/internal/config"
	"github.com/tedilabs/terrafin/internal/project"
)

func TestDependenciesDoNotLoadInventoryOrAuthorizeTargets(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(home, "api")
	if err = os.MkdirAll(filepath.Join(root, "terraform.tfstate.d", "dev"), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, "main.tf"), []byte(`module "network" { source="../network" }
provider "random" {}`), 0600); err != nil {
		t.Fatal(err)
	}
	settings := config.Defaults()
	c, err := Open(filepath.Join(home, "private"), settings)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	a := c.Connect([]string{"HOME=" + home})
	defer a.Close()
	if err = a.Start(t.Context(), root, "", false, settings); err != nil {
		t.Fatal(err)
	}
	b := c.Connect(nil)
	defer b.Close()
	if err = b.Start(t.Context(), "", "", false, settings); err != nil {
		t.Fatal(err)
	}
	unstaged := c.Connect(nil)
	defer unstaged.Close()
	for _, other := range []*Client{b, unstaged} {
		if _, err := other.ModuleWorkspaces(t.Context(), root); err == nil {
			t.Fatal("foreign root listed")
		}
	}
	providerQuery := project.DependencyQuery{Providers: true}
	moduleQuery := project.DependencyQuery{}
	providers, err := a.Dependencies(t.Context(), providerQuery)
	if err != nil || len(providers) != 1 || len(providers[0].Calls) != 1 || providers[0].Calls[0].Source != "hashicorp/random" || !slices.Equal(providers[0].Workspaces, []string{"default", "dev"}) {
		t.Fatal(providers, err)
	}
	if got, err := b.Dependencies(t.Context(), providerQuery); err != nil || len(got) > 0 {
		t.Fatal("providers leaked to an unrelated terminal", got, err)
	}
	list, err := a.Dependencies(t.Context(), moduleQuery)
	if err != nil || len(list) != 1 || len(list[0].Calls) != 1 || !list[0].Listed || !slices.Equal(list[0].Workspaces, []string{"default", "dev"}) {
		t.Fatal(list, err)
	}
	if err = os.Mkdir(filepath.Join(root, "terraform.tfstate.d", "stage"), 0700); err != nil {
		t.Fatal(err)
	}
	ws, err := a.ModuleWorkspaces(t.Context(), root)
	if err != nil || !slices.Equal(ws, []string{"default", "dev", "stage"}) {
		t.Fatal(ws, err)
	}
	if err = os.WriteFile(filepath.Join(root, "other.tf"), []byte(`module "other" { source = var.path }`), 0600); err != nil {
		t.Fatal(err)
	}
	if err = a.Rescan(t.Context()); err != nil {
		t.Fatal(err)
	}
	list, err = a.Dependencies(t.Context(), moduleQuery)
	if err != nil || len(list) != 1 || len(list[0].Calls) != 1 || list[0].Problem == "" || !slices.Equal(list[0].Workspaces, ws) {
		t.Fatal("unresolved sibling hid a static call's consumers", list, err)
	}
	if names, err := a.ModuleWorkspaces(t.Context(), root); err != nil || !slices.Equal(names, ws) {
		t.Fatal("unresolved sibling blocked reload", names, err)
	}
	if err = a.Load(t.Context(), root); err == nil {
		t.Fatal("module lookup bypassed normal project validation")
	}
	if list, err := b.Dependencies(t.Context(), moduleQuery); err != nil || len(list) > 0 {
		t.Fatal(list, err)
	}
	s, err := a.Snapshot()
	if err != nil || len(s.Workspaces) != 0 || len(s.Inventory) != 0 || len(s.Runs) != 0 {
		t.Fatal("module listing loaded state or created work", err)
	}
}

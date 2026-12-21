package tui

import (
	"context"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
	"github.com/tedilabs/terrafin/internal/core"
	d "github.com/tedilabs/terrafin/internal/daemon"
	"github.com/tedilabs/terrafin/internal/project"
)

func TestDependencyTypesAndCallPaths(t *testing.T) {
	for _, view := range []string{modules, providers} {
		t.Run(view, func(t *testing.T) {
			m := sample()
			m.view = projects
			name := dependencyName(view)
			m.lookupVersions = func(_ context.Context, packages []string, report func(string, string, error)) {
				for _, pkg := range packages {
					report(pkg, "6.1.0", nil)
				}
			}
			base := m.send
			m.send = func(r d.Request, reply func(d.Response, error)) {
				if r.Op != d.Modules && r.Op != d.Providers {
					base(r, reply)
					return
				}
				direct := project.Dependency{Name: "storage", Source: "/infra/shared", Version: "local"}
				leaf := project.Dependency{Name: "leaf", Source: "/infra/leaf", Version: "local", Parent: "module.service"}
				if view == providers {
					direct.Source, direct.Version = "hashicorp/aws", "~> 6.0"
					leaf.Source, leaf.Version = "hashicorp/http", "any"
				}
				indirect := direct
				indirect.Parent = "module.service.module.logs"
				entries := []core.DependencyProject{
					{Root: "/infra/apps/api", Calls: []project.Dependency{direct, indirect, leaf}, Listed: true, Workspaces: []string{"dev", "prod"}},
					{Root: "/infra/web", Calls: []project.Dependency{direct}, Listed: true, Workspaces: []string{"dev"}},
				}
				reply(d.Response{Modules: entries, Providers: entries, Nested: r.Nested}, nil)
			}
			command(m, view)
			if len(m.rows(false)) != 2 {
				t.Fatal("expected one row per source and version")
			}
			typeText(m, "T")
			v := render(t, m, 112, 28)
			for _, text := range []string{"TYPE↑", "EXPLICIT+IMPLICIT", "IMPLICIT"} {
				if !strings.Contains(v, text) {
					t.Fatalf("missing %q\n%s", text, v)
				}
			}
			if m.rows(false)[0].dependency.count() != "3" {
				t.Fatal("repeated references double counted consumers")
			}
			for _, width := range []int{38, 48, 60, 80} {
				if v := render(t, m, width, 12); !strings.Contains(v, "TYPE↑") || !strings.Contains(v, "E+I") {
					t.Fatalf("missing compact type or sort indicator at %d\n%s", width, v)
				}
			}
			typeText(m, "T")
			if m.rows(false)[0].dependency.count() != "2" {
				t.Fatal("reverse type sort")
			}
			typeText(m, "/implicit")
			press(m, tcell.KeyEnter)
			if len(m.rows(false)) != 2 {
				t.Fatal("missing a transitive consumer group")
			}
			press(m, tcell.KeyEsc)
			typeText(m, "/module.service.module.logs")
			press(m, tcell.KeyEnter)
			if len(m.rows(false)) != 1 {
				t.Fatal("call path search")
			}
			press(m, tcell.KeyEnter)
			v = render(t, m, 112, 28)
			for _, text := range []string{"2 projects · 3 workspaces", "EXPLICIT  " + name + ".storage", "IMPLICIT  module.service.module.logs." + name + ".storage"} {
				if !strings.Contains(v, text) {
					t.Fatalf("missing %q\n%s", text, v)
				}
			}
			press(m, tcell.KeyEsc)
			press(m, tcell.KeyEsc)
			m.dependencies.scope = dependencyScope{"Project", "/infra/web"}
			m.groupDependencies()
			if v = render(t, m, 80, 24); !strings.Contains(v, "EXPLICIT") || strings.Contains(v, "IMPLICIT") {
				t.Fatal("type leaked across scopes", v)
			}
		})
	}
}

func TestDirectOnlyDaemonLabelsIncompleteInventory(t *testing.T) {
	m := sample()
	m.send = func(r d.Request, reply func(d.Response, error)) {
		reply(d.Response{Modules: []core.DependencyProject{{Root: m.root, Calls: []project.Dependency{{Name: "a", Source: "/infra/a", Version: "local"}}}}}, nil)
	}
	command(m, modules)
	if v := render(t, m, 80, 24); !strings.Contains(v, "direct only") || !strings.Contains(v, "EXPLICIT") {
		t.Fatal(v)
	}
	typeText(m, "!")
	if v := render(t, m, 80, 24); !strings.Contains(v, "Restart the daemon") {
		t.Fatal(v)
	}
}

func TestDependencyLayoutPreservesNamesAndSelectedSort(t *testing.T) {
	m, _ := providerFixture(t)
	command(m, providers)
	g := m.dependencies.rows[0].dependency
	g.implicit = true
	g.version = ">= 4.1.0, < 12.99.123"
	g.locked = "10.123.456-rc1"
	g.latest.version = "10.123.456.999"
	for _, key := range "NTVKLPW" {
		m.dependencies.column = key
		for w := 38; w <= 124; w++ {
			cols := m.dependencyColumns(w)
			fits := false
			total := 4
			for _, c := range cols {
				total += c.size
				if dependencySortKey(c.title) == key {
					fits = c.size >= width(c.title)+2
				}
			}
			if !fits || cols[0].size < 10 || total > w {
				t.Fatalf("unreadable column at width %d, sort %c: %+v", w, key, cols)
			}
		}
	}
}

package tui

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
	"github.com/tedilabs/terrafin/internal/core"
	d "github.com/tedilabs/terrafin/internal/daemon"
	"github.com/tedilabs/terrafin/internal/project"
)

func providerFixture(t *testing.T) (*model, *[]string) {
	t.Helper()
	m := sample()
	m.view = projects
	m.snap.All = true
	m.snap.Catalog.Projects = []project.Project{{Path: "/infra/apps/api"}, {Path: "/infra/apps/web"}, {Path: "/infra/apps-old/api"}}
	m.root = "/infra/apps/api"
	aws := project.Dependency{Name: "aws", Source: "hashicorp/aws", Version: "~> 6.0", Locked: "6.10.0"}
	alias, other, older := aws, aws, aws
	alias.Name = "aws.west"
	other.Locked = "6.9.0"
	older.Version, older.Locked = "~> 5.0", "5.70.0"
	builtin := project.Dependency{Name: "terraform", Source: project.BuiltinTerraform, Version: "built-in"}
	all := []core.DependencyProject{
		{Root: m.root, Calls: []project.Dependency{aws, alias, builtin}, Listed: true, Workspaces: []string{"default", "dev"}},
		{Root: "/infra/apps/web", Calls: []project.Dependency{other}},
		{Root: "/infra/apps-old/api", Calls: []project.Dependency{older}, Listed: true, Workspaces: []string{"prod"}},
	}
	var requests []string
	m.lookupVersions = func(_ context.Context, packages []string, report func(string, string, error)) {
		if m.view != providers || !slices.Equal(packages, []string{"registry.terraform.io/hashicorp/aws"}) {
			t.Fatalf("expected one provider lookup, got %s %v", m.view, packages)
		}
		requests = append(requests, packages...)
		report(packages[0], "6.99.0", nil)
	}
	base := m.send
	m.send = func(req d.Request, reply func(d.Response, error)) {
		switch req.Op {
		case d.Providers:
			if !req.Nested {
				t.Fatal("missing nested provider request")
			}
			reply(d.Response{Nested: true, Providers: all}, nil)
		case d.Modules:
			reply(d.Response{Nested: true}, nil)
		case d.ModuleWorkspaces:
			requests = append(requests, req.Root)
			reply(d.Response{Names: []string{"default", "stage"}}, nil)
		default:
			base(req, reply)
		}
	}
	return m, &requests
}

func TestProviderBrowser(t *testing.T) {
	m, requests := providerFixture(t)
	if !slices.Equal(m.matches("p"), []string{projects}) || !slices.Equal(m.matches("pro"), []string{projects, providers}) {
		t.Fatal("project command changed", m.matches("p"), m.matches("pro"))
	}
	typeText(m, ":prov")
	press(m, tcell.KeyTab)
	if v := render(t, m, 80, 24); !strings.Contains(v, "› :providers") || !strings.Contains(v, "Provider usage") {
		t.Fatal(v)
	}
	press(m, tcell.KeyEnter)
	if m.view != providers || len(m.rows(false)) != 3 || len(*requests) != 1 {
		t.Fatal("wrong view or unexpected network lookup", m.view, len(m.rows(false)), *requests)
	}
	typeText(m, "j")
	for _, size := range [][2]int{{38, 9}, {52, 15}, {80, 24}, {120, 34}} {
		v := render(t, m, size[0], size[1])
		for _, text := range []string{"PROVIDERS", "VERSION", "LATEST", "6.99.0"} {
			if !strings.Contains(v, text) {
				t.Fatalf("missing %s\n%s", text, v)
			}
		}
		if size[0] >= 80 && (!strings.Contains(v, "LOCKED") || !strings.Contains(v, "mixed") || !strings.Contains(v, "≥2")) {
			t.Fatal(v)
		}
		if size[0] == 38 && !strings.Contains(v, "…/aws") {
			t.Fatal("compact addresses should end on a component", v)
		}
		if size[0] == 80 && (!strings.Contains(v, "Locks vary by project") || !strings.Contains(v, "6.10.0") || !strings.Contains(v, "6.9.0")) {
			t.Fatal("different locks should be visible without opening details", v)
		}
	}
	typeText(m, " p a i u d v r x")
	press(m, tcell.KeyCtrlA)
	if m.dialog != nil || len(m.marked) != 0 || len(*requests) != 1 {
		t.Fatal("leaked an action")
	}
	press(m, tcell.KeyEnter)
	v := render(t, m, 110, 28)
	for _, text := range []string{"2 projects · 4 workspaces", "default, dev", "default, stage", "aws.west", "Locked 6.10.0", "Locked 6.9.0"} {
		if !strings.Contains(v, text) {
			t.Fatalf("missing %s\n%s", text, v)
		}
	}
	if !slices.Equal(*requests, []string{"registry.terraform.io/hashicorp/aws", "/infra/apps/web"}) {
		t.Fatal(*requests)
	}
	press(m, tcell.KeyEsc)
	for _, text := range []string{"aws.west", "stage", "6.10.0", "mixed"} {
		typeText(m, "/"+text)
		press(m, tcell.KeyEnter)
		if len(m.rows(false)) != 1 {
			t.Fatal(text)
		}
		press(m, tcell.KeyEsc)
	}
	typeText(m, "s/apps/")
	press(m, tcell.KeyEnter)
	press(m, tcell.KeyEnter)
	if v := render(t, m, 110, 29); !strings.Contains(v, "apps/") || strings.Contains(v, "5.70.0") || len(*requests) != 2 {
		t.Fatal(v, *requests)
	}
	typeText(m, "?")
	v = render(t, m, 110, 40)
	for _, key := range []string{"Shift+N", "Shift+T", "Shift+K", "Shift+V", "Shift+L", "Shift+P", "Shift+W"} {
		if !strings.Contains(v, key) {
			t.Fatal(key, v)
		}
	}
	press(m, tcell.KeyEsc)
	typeText(m, "K")
	if v := render(t, m, 38, 9); !strings.Contains(v, "LOCKED↑") {
		t.Fatal(v)
	}
	press(m, tcell.KeyEsc)
	if m.view != projects {
		t.Fatal(m.view)
	}
}

func TestProviderProjectShortcutAndReturn(t *testing.T) {
	for _, key := range []string{"o", "1jo"} {
		m, _ := providerFixture(t)
		typeText(m, key)
		want := m.root
		if key == "1jo" {
			want = "/infra/apps/web"
		}
		if m.view != providers || m.dependencies.scope.path != want {
			t.Fatal(key, m.view)
		}
		v := render(t, m, 85, 24)
		if strings.Contains(v, "mixed") || strings.Contains(v, "5.70.0") {
			t.Fatal(v)
		}
		typeText(m, "m")
		if m.view != modules || m.dependencies.scope.path != want {
			t.Fatal("lost scope on Modules")
		}
		typeText(m, "o")
		if m.view != providers || m.dependencies.scope.path != want {
			t.Fatal("lost scope on Providers")
		}
		m.snap.Workspaces[want] = nil
		command(m, "workspaces")
		if m.view != workspaces || m.root != want {
			t.Fatal(m.view, m.root)
		}
	}
}

func TestOldDaemonProviderMessage(t *testing.T) {
	m := sample()
	base := m.send
	m.send = func(r d.Request, reply func(d.Response, error)) {
		if r.Op != d.Providers {
			base(r, reply)
			return
		}
		reply(d.Response{}, errors.New("unknown request"))
	}
	command(m, "providers")
	if v := render(t, m, 80, 22); !strings.Contains(v, "Restart the daemon") || strings.Contains(v, "No provider") || strings.Contains(v, "Enter Consumers") {
		t.Fatal(v)
	}
}

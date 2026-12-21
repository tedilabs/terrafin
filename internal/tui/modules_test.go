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

func moduleFixture(t *testing.T) (*model, *[]string) {
	t.Helper()
	m := sample()
	m.lookupVersions = func(_ context.Context, packages []string, report func(string, string, error)) {
		if !slices.Equal(packages, []string{"registry.terraform.io/team/network/aws"}) {
			t.Fatalf("expected a single query across declarations and projects: %v", packages)
		}
		report(packages[0], "2.10.0", nil)
	}
	m.snap.All = true
	m.view = projects
	m.snap.Catalog.Projects = nil
	var lookups []string
	shared := project.Dependency{Name: "vpc", Source: "team/network/aws", Version: "1.0.0", Installed: "1.0.0"}
	other := shared
	other.Name = "mirror"
	newer := shared
	newer.Version = "2.0.0"
	all := []core.DependencyProject{
		{Root: "/infra/apps/api", Calls: []project.Dependency{shared, other, newer}, Listed: true, Workspaces: []string{"default", "dev"}},
		{Root: "/infra/apps/www", Calls: []project.Dependency{shared}, Listed: true, Workspaces: []string{"default", "prod"}},
		{Root: "/infra/apps-old/api", Calls: []project.Dependency{shared}},
	}
	for _, p := range all {
		m.snap.Catalog.Projects = append(m.snap.Catalog.Projects, project.Project{Path: p.Root, Name: strings.TrimPrefix(p.Root, "/infra/")})
	}
	base := m.send
	m.send = func(r d.Request, reply func(d.Response, error)) {
		switch r.Op {
		case d.Modules:
			if !r.Nested {
				t.Fatal("missing nested module request")
			}
			reply(d.Response{Nested: true, Modules: slices.Clone(all)}, nil)
		case d.ModuleWorkspaces:
			lookups = append(lookups, r.Root)
			if len(lookups) == 1 {
				reply(d.Response{}, errors.New("workspace list unavailable"))
				return
			}
			for _, p := range all {
				if r.Root == p.Root && p.Listed {
					reply(d.Response{Names: p.Workspaces}, nil)
					return
				}
			}
			reply(d.Response{Names: []string{"stage"}}, nil)
		default:
			base(r, reply)
		}
	}
	typeText(m, ":mo")
	press(m, tcell.KeyTab)
	if m.input.value != "modules" {
		t.Fatal(m.input.value)
	}
	press(m, tcell.KeyEnter)
	return m, &lookups
}

func TestModuleBrowser(t *testing.T) {
	m, lookups := moduleFixture(t)
	rows := m.rows(false)
	if m.view != modules || len(rows) != 2 || len(*lookups) != 0 {
		t.Fatal("not grouped, or contacted backend on open")
	}
	for _, size := range [][2]int{{38, 9}, {60, 18}, {80, 24}, {124, 32}} {
		v := render(t, m, size[0], size[1])
		for _, term := range []string{"MODULES", "VERSION", "LATEST", "1.0.0", "2.0.0", "2.10.0"} {
			if !strings.Contains(v, term) {
				t.Fatal(v)
			}
		}
	}
	typeText(m, " p a d r i v x")
	press(m, tcell.KeyCtrlA)
	if m.dialog != nil || len(m.marked) != 0 || len(*lookups) != 0 {
		t.Fatal("action leaked into module list")
	}
	press(m, tcell.KeyEnter)
	if v := render(t, m, 113, 30); !strings.Contains(v, "workspace list unavailable") || len(*lookups) != 1 {
		t.Fatal(v, *lookups)
	}
	press(m, tcell.KeyCtrlW)
	v := render(t, m, 113, 32)
	for _, term := range []string{"apps/api", "apps/www", "apps-old/api", "dev", "prod", "stage", "5 workspaces", "module.vpc", "module.mirror", "Last init 1.0.0", "Latest 2.10.0"} {
		if !strings.Contains(v, term) {
			t.Fatalf("missing %q\n%s", term, v)
		}
	}
	if !slices.Equal(*lookups, []string{"/infra/apps-old/api", "/infra/apps/api", "/infra/apps/www", "/infra/apps-old/api"}) {
		t.Fatal(*lookups)
	}
	press(m, tcell.KeyEsc)
	typeText(m, "/mirror")
	press(m, tcell.KeyEnter)
	if len(m.rows(false)) != 1 {
		t.Fatal("alias search")
	}
	press(m, tcell.KeyEsc)
	typeText(m, "V")
	if m.rows(false)[0].dependency.version != "1.0.0" {
		t.Fatal("version sort")
	}
	typeText(m, "V")
	if m.rows(false)[0].dependency.version != "2.0.0" {
		t.Fatal("reverse version sort")
	}
}

func TestModuleScopeExcludesSiblingPrefixes(t *testing.T) {
	m, _ := moduleFixture(t)
	typeText(m, "s/apps")
	press(m, tcell.KeyEnter)
	press(m, tcell.KeyEnter)
	v := render(t, m, 120, 30)
	if !strings.Contains(v, "4 workspaces") || strings.Contains(v, "apps-old/api") || !strings.Contains(v, "apps/www") {
		t.Fatal(v)
	}
	typeText(m, "s")
	press(m, tcell.KeyEsc)
	if v := render(t, m, 120, 30); !strings.Contains(v, "4 workspaces") {
		t.Fatal("scope lost", v)
	}
	typeText(m, ":projects")
	press(m, tcell.KeyEnter)
	m.cursor[projects] = "/infra/apps/www"
	typeText(m, "m")
	if v := render(t, m, 120, 30); len(m.rows(false)) != 1 || !strings.Contains(v, "2 workspaces") || strings.Contains(v, "apps/api") {
		t.Fatal(v)
	}
}

func TestPartialModuleScanStaysVisible(t *testing.T) {
	m, _ := moduleFixture(t)
	m.dependencies.projects[0].Problem = "dynamic module source"
	m.groupDependencies()
	v := render(t, m, 38, 9)
	if !strings.Contains(v, "!1 partial") {
		t.Fatal(v)
	}
	typeText(m, "!")
	if v := render(t, m, 85, 20); !strings.Contains(v, "apps/api") || !strings.Contains(v, "dynamic module source") || !strings.Contains(v, "Ctrl+R") {
		t.Fatal(v)
	}
	press(m, tcell.KeyEsc)
	typeText(m, "s/apps/api")
	press(m, tcell.KeyEnter)
	if v := render(t, m, 80, 24); !strings.Contains(v, "! Project") || !strings.Contains(v, "dynamic module source") {
		t.Fatal(v)
	}
	press(m, tcell.KeyEsc)
	press(m, tcell.KeyEsc)
	typeText(m, "s/apps/www")
	press(m, tcell.KeyEnter)
	press(m, tcell.KeyEnter)
	if v := render(t, m, 80, 24); strings.Contains(v, "partial") || !strings.Contains(v, "apps/www") {
		t.Fatal(v)
	}
}

func TestLateModuleResponsesCannotReplaceAnotherScope(t *testing.T) {
	m, _ := moduleFixture(t)
	base := m.send
	var complete func(d.Response, error)
	m.send = func(req d.Request, reply func(d.Response, error)) {
		if req.Op == d.ModuleWorkspaces {
			complete = reply
			return
		}
		base(req, reply)
	}
	typeText(m, "3")
	if complete == nil || !strings.Contains(render(t, m, 112, 28), "Listing workspaces") {
		t.Fatal("expected a lookup")
	}
	press(m, tcell.KeyEsc)
	press(m, tcell.KeyEsc)
	m.cursor[projects] = "/infra/apps/api"
	typeText(m, "m")
	complete(d.Response{Names: []string{"from-other-root"}}, nil)
	if v := render(t, m, 90, 24); strings.Contains(v, "from-other-root") || !strings.Contains(v, "2 workspaces") {
		t.Fatal(v)
	}
}

func TestModulesNoCheckoutAndPlainSearch(t *testing.T) {
	m, _ := moduleFixture(t)
	typeText(m, "/12!MVLPW")
	press(m, tcell.KeyEnter)
	if m.filter != "12!MVLPW" || m.dependencies.column != 0 || m.dialog != nil {
		t.Fatal("query changed actions")
	}
	press(m, tcell.KeyEsc)
	press(m, tcell.KeyEsc)
	m.snap.Catalog = project.Catalog{}
	m.snap.Total = 1 // A recorded run can provide the checkout.
	m.view = runs
	typeText(m, ":modules")
	press(m, tcell.KeyEnter)
	if v := render(t, m, 80, 22); !strings.Contains(v, "Ctrl+L") || !strings.Contains(v, "MODULES") {
		t.Fatal(v)
	}
	press(m, tcell.KeyEsc)
	if m.view != runs {
		t.Fatal("resume navigation lost")
	}
}

func TestModuleSortKeepsConsumerDetails(t *testing.T) {
	m, _ := moduleFixture(t)
	p := m.dependencies.projects[0]
	p.Calls = p.Calls[2:]
	p.Listed, p.Workspaces = false, nil
	m.groupDependencies()
	base := m.send
	m.send = func(req d.Request, reply func(d.Response, error)) {
		if req.Op == d.ModuleWorkspaces {
			reply(d.Response{Names: []string{"default", "dev", "stage", "prod"}}, nil)
			return
		}
		base(req, reply)
	}
	// Version 2 moves behind version 1 once its four names arrive.
	typeText(m, "W")
	render(t, m, 80, 24)
	id := m.cursor[modules]
	press(m, tcell.KeyEnter)
	if r, ok := m.current(false); !ok || r.id != id || r.dependency.version != "2.0.0" || r.dependency.count() != "4" || m.rows(false)[1].id != id {
		t.Fatal("opening details changed the selected module")
	}
}

func TestModuleEscapeFromFilteredRunLog(t *testing.T) {
	m, _ := moduleFixture(t)
	m.switchTo(runs)
	m.logFilter = "warning"
	m.setFocus(preview)
	typeText(m, ":modules")
	press(m, tcell.KeyEnter)
	press(m, tcell.KeyEnter)
	press(m, tcell.KeyEsc)
	if m.focus != list || m.view != modules || m.logFilter != "warning" {
		t.Fatal("Esc in Consumers should return to Modules without changing a Runs filter")
	}
}

func TestModuleRegistryScopeAndRetry(t *testing.T) {
	m := sample()
	m.view = projects
	m.cursor[projects] = m.root
	a := project.Dependency{Name: "net", Source: "team/network/aws", Version: "~> 1.0"}
	b := project.Dependency{Name: "dns", Source: a.Source + "//modules/dns", Version: "2.0.0"}
	c := project.Dependency{Name: "b", Source: "other/team/aws", Version: "2.9.0"}
	local := project.Dependency{Name: "labels", Source: "/infra/lib", Version: "local"}
	base := m.send
	m.send = func(req d.Request, accept func(d.Response, error)) {
		if req.Op == d.Modules {
			accept(d.Response{Nested: true, Modules: []core.DependencyProject{
				{Root: m.root, Calls: []project.Dependency{a, b, local}, Listed: true},
				{Root: "/infra/서울", Calls: []project.Dependency{a, c}, Listed: true},
			}}, nil)
			return
		}
		base(req, accept)
	}
	var requested []string
	var ctx context.Context
	var complete func(string, string, error)
	m.lookupVersions = func(batch context.Context, packages []string, report func(string, string, error)) {
		ctx, complete = batch, report
		requested = append(requested, packages...)
	}
	typeText(m, "m")
	const network = "registry.terraform.io/team/network/aws"
	if !slices.Equal(requested, []string{network}) {
		t.Fatalf("should only query selected project %v", requested)
	}
	if v := render(t, m, 90, 24); !strings.Contains(v, "…") || !strings.Contains(v, "—") || strings.Contains(v, "DECLARED") {
		t.Fatal(v)
	}
	complete(network, "2.10.0", nil)
	typeText(m, "s")
	press(m, tcell.KeyHome)
	press(m, tcell.KeyEnter)
	const other = "registry.terraform.io/other/team/aws"
	if !slices.Equal(requested, []string{network, other}) {
		t.Fatal("duplicated or missing lookups", requested)
	}
	complete(other, "2.9.0", nil)
	typeText(m, "L")
	if m.rows(false)[0].dependency.source != c.Source {
		t.Fatal("latest version order")
	}
	typeText(m, "L")
	if !strings.HasPrefix(m.rows(false)[0].dependency.source, a.Source) {
		t.Fatal("reverse latest order")
	}
	typeText(m, "/2.10.0")
	press(m, tcell.KeyEnter)
	if len(m.rows(false)) != 2 {
		t.Fatal("missing submodule or version in literal filter")
	}
	press(m, tcell.KeyEsc)
	before, stale := ctx, complete
	m.loadDependencies(dependencyScope{}, projects)
	if before.Err() == nil {
		t.Fatal("prior registry query not canceled on rescan")
	}
	stale(other, "77.0.0", nil)
	complete(network, "", errors.New("registry returned HTTP 503"))
	typeText(m, "/team/network")
	press(m, tcell.KeyEnter)
	if v := render(t, m, 85, 24); !strings.Contains(v, "HTTP 503") || !strings.Contains(v, "Ctrl+R") || strings.Contains(v, "77.0.0") {
		t.Fatal(v)
	}
	press(m, tcell.KeyEsc)
	press(m, tcell.KeyEsc)
	if ctx.Err() == nil {
		t.Fatal("open lookup after leaving Modules")
	}
}

func TestModuleVersionSortUsesNumericComponents(t *testing.T) {
	for _, prefix := range []string{"v", "~> ", ">= ", ""} {
		m, _ := moduleFixture(t)
		p := m.dependencies.projects[0]
		p.Calls = nil
		for _, v := range []string{"1.10.0", "10.0.0", "1.2.0", "2.0.1", "1.9.0"} {
			p.Calls = append(p.Calls, project.Dependency{Name: "vpc", Source: "team/network/aws", Version: prefix + v})
		}
		m.dependencies.projects = m.dependencies.projects[:1]
		m.groupDependencies()
		typeText(m, "V")
		for i, v := range []string{"1.2.0", "1.9.0", "1.10.0", "2.0.1", "10.0.0"} {
			if got := m.rows(false)[i].dependency.version; got != prefix+v {
				t.Fatalf("row %d: got %s, expected %s", i, got, prefix+v)
			}
		}
	}
}

func TestModuleRescanKeepsQueryOrderAndMissingScope(t *testing.T) {
	m, _ := moduleFixture(t)
	typeText(m, "s/apps/api")
	press(m, tcell.KeyEnter)
	press(m, tcell.KeyEnter)
	typeText(m, "VV/mirror")
	press(m, tcell.KeyEnter)
	m.scanned(d.Response{Snapshot: m.snap}, nil)
	if m.filter != "mirror" || m.dependencies.column != 'V' || !m.dependencies.descending || len(m.rows(false)) != 1 {
		t.Fatal("lost query or sort order")
	}
	next := m.snap
	next.Catalog.Projects = next.Catalog.Projects[1:]
	original := m.send
	m.send = func(req d.Request, reply func(d.Response, error)) {
		if req.Op == d.Modules {
			reply(d.Response{}, nil)
			return
		}
		original(req, reply)
	}
	m.scanned(d.Response{Snapshot: next}, nil)
	v := render(t, m, 72, 16)
	for _, text := range []string{"apps/api", "Scope missing", "s Scope"} {
		if !strings.Contains(v, text) {
			t.Fatal(v)
		}
	}
}

func TestCompactModulesKeepFilterAndSelectedCountVisible(t *testing.T) {
	m, _ := moduleFixture(t)
	m.dependencies.scope = dependencyScope{"Directory", "/infra/a/very/long/path/green"}
	m.snap.Catalog.Projects = append(m.snap.Catalog.Projects, project.Project{Path: m.dependencies.scope.path + "/api"})
	typeText(m, "/network")
	press(m, tcell.KeyEnter)
	for _, key := range []string{"P", "W"} {
		typeText(m, key+key)
		v := render(t, m, 38, 12)
		label := map[string]string{"P": "PROJ↓", "W": "WS↓"}[key]
		for _, want := range []string{label, "/network", "green/", "Esc Clear"} {
			if !strings.Contains(v, want) {
				t.Fatalf("missing %s\n%s", want, v)
			}
		}
	}
	typeText(m, "s/apps")
	press(m, tcell.KeyEnter)
	v := render(t, m, 38, 12)
	if !strings.Contains(v, "/apps") || !strings.Contains(v, "Esc Clear") {
		t.Fatal(v)
	}
}

func TestConsumerWorkspaceSearchAndNarrowScroll(t *testing.T) {
	m, _ := moduleFixture(t)
	p := m.dependencies.projects[2]
	p.Listed = true
	p.Workspaces = []string{"default", "long-payments-workers-prod", "long-payments-workers-stage"}
	m.groupDependencies()
	typeText(m, "/workers-stage")
	press(m, tcell.KeyEnter)
	if rows := m.rows(false); len(rows) != 1 || rows[0].dependency.count() != "7" {
		t.Fatal("workspace search must keep the whole consumer group")
	}
	press(m, tcell.KeyEnter)
	render(t, m, 38, 9)
	press(m, tcell.KeyEnd)
	v := render(t, m, 38, 9)
	for _, want := range []string{"workers-stage", "1.0.0", "old/api", "network"} {
		if !strings.Contains(v, want) {
			t.Fatalf("missing %s\n%s", want, v)
		}
	}
	p.Workspaces = []string{"new-name"}
	if len(m.rows(false)) != 0 {
		t.Fatal("stale workspace search after a refresh")
	}
}

func TestWideConsumerWithLongProject(t *testing.T) {
	m, _ := moduleFixture(t)
	p := m.dependencies.projects[0]
	m.projectNames = map[string]string{p.Root: strings.Repeat("region-", 9) + "orders"}
	if got := render(t, m, 80, 24); !strings.Contains(got, "orders") || !strings.Contains(got, "dev") {
		t.Fatal(got)
	}
}

func TestModuleWorkspaceCommandUsesTheDisplayedProject(t *testing.T) {
	for _, tc := range []struct {
		scope dependencyScope
		want  string
	}{
		{dependencyScope{"Project", "/infra/apps/www"}, "/infra/apps/www"},
		{dependencyScope{}, "/infra/apps-old/api"},
		{dependencyScope{"Project", "/infra/removed"}, ""},
		{dependencyScope{"Directory", "/infra/apps"}, ""},
	} {
		m, _ := moduleFixture(t)
		m.root = "/infra/apps-old/api"
		m.cursor[workspaces] = "dev"
		m.dependencies.scope = tc.scope
		m.groupDependencies()
		var load string
		base := m.send
		m.send = func(req d.Request, reply func(d.Response, error)) {
			if req.Op == d.Load {
				load = req.Root
				return
			}
			base(req, reply)
		}
		typeText(m, ":workspaces")
		v := render(t, m, 48, 14)
		preview := "Choose project"
		if tc.want != "" {
			preview = m.projectName(tc.want)
		}
		if !slices.ContainsFunc(strings.Split(v, "\n"), func(line string) bool {
			return strings.Contains(line, ":workspaces") && strings.Contains(line, preview)
		}) {
			t.Fatal("missing destination", preview, v)
		}
		press(m, tcell.KeyEnter)
		if tc.want == "" {
			if m.view != projects || load != "" {
				t.Fatal("silently changed project", m.view, load)
			}
		} else if m.view != workspaces || m.root != tc.want || load != tc.want || m.cursor[projects] != tc.want {
			t.Fatal(m.view, m.root, load, m.cursor)
		}
	}
}

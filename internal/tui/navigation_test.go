package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
	"github.com/tedilabs/terrafin/internal/core"
	d "github.com/tedilabs/terrafin/internal/daemon"
	tf "github.com/tedilabs/terrafin/internal/terraform"
)

func TestStartInEnclosingProject(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	api := filepath.Join(root, "api")
	child := filepath.Join(api, "config")
	if err := os.MkdirAll(child, 0700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(child)
	m := sample()
	s := &m.snap
	s.Catalog.Root = root
	s.Catalog.Projects[0].Path, s.Catalog.Projects[1].Path = root, api

	send := m.send
	m.send = func(r d.Request, reply func(d.Response, error)) {
		if r.Op == d.Start {
			reply(d.Response{}, nil)
			return
		}
		send(r, reply)
	}
	m.begin(d.Request{Op: d.Start, Root: root, All: true})
	if row, _ := m.current(false); row.id != api {
		t.Fatalf("started on %q instead of %q", row.id, api)
	}
}

func TestFirstWorkspaceFollowsTerraformOnce(t *testing.T) {
	m := sample()
	m.snap.All = true
	m.snap.Workspaces[m.root][2].Current = true
	m.switchTo(projects)
	press(m, tcell.KeyEnter)
	if row, _ := m.current(false); row.id != "prod" {
		t.Fatalf("initial workspace %q", row.id)
	}
	typeText(m, "k")
	press(m, tcell.KeyEsc)
	press(m, tcell.KeyEnter)
	if row, _ := m.current(false); row.id != "dev" {
		t.Fatal("lost explicit selection")
	}
}

func TestProjectInventoryBeforeOpening(t *testing.T) {
	m := sample()
	m.switchTo(projects)
	p := &m.snap.Catalog.Projects[0]
	p.Candidate = true
	if r := m.projectRow(*p); r.status != "candidate" {
		t.Errorf("loaded module status %q", r.status)
	}
	delete(m.snap.Workspaces, m.root)
	for _, w := range []int{80, 120} {
		if v := render(t, m, w, 24); !strings.Contains(v, "MANAGED") || !strings.Contains(v, "Load workspaces and check state") {
			t.Fatal(v)
		}
	}
}

func TestNavigationAndScopeStayVisible(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	for _, w := range []int{80, 118} {
		m := sample()
		m.snap.Workspaces[m.root][2].Current = true
		m.cursor[workspaces] = "default"
		view := render(t, m, w, 24)
		for _, text := range []string{"infra", "WORKSPACES", "Space Select", "? Help", "prod *"} {
			if !strings.Contains(view, text) {
				t.Fatalf("missing %q at %d\n%s", text, w, view)
			}
		}
		typeText(m, " j j")
		view = render(t, m, w, 24)
		for _, text := range []string{"2 selected", "[x] default", "[x] dev", "[ ] prod *", "p Plan 2", "a Review 2", "Esc Clear"} {
			if !strings.Contains(view, text) {
				t.Fatalf("missing %q at %d\n%s", text, w, view)
			}
		}
		if len(m.selection()) != 2 || m.cursor[workspaces] != "prod" {
			t.Fatal("current, selected and focused targets were conflated")
		}
		press(m, tcell.KeyEsc)
		m.notice("Testing a notice")
		if v := render(t, m, w, 24); !strings.Contains(v, "WORKSPACES") || !strings.Contains(v, "Testing a notice") || strings.Contains(v, "[x]") {
			t.Fatal(v)
		}
	}
}

func TestHelpStaysAboveTheStatusBar(t *testing.T) {
	for _, size := range [][2]int{{38, 9}, {64, 16}, {80, 24}, {110, 30}, {124, 34}} {
		w, h := size[0], size[1]
		for _, tc := range []struct{ view, keys string }{
			{projects, ""}, {workspaces, "1"}, {workspaces, "3"}, {runs, ""}, {runs, "t"}, {runs, "3"},
		} {
			m := parallelSample()
			m.view = tc.view
			typeText(m, tc.keys)
			view := render(t, m, w, h)
			rows := strings.Split(view, "\n")
			if strings.TrimSpace(rows[0]) != "terrafin  dev-0123456" || !strings.HasSuffix(rows[h-2], "? Help ") || strings.Count(view, "? Help") != 1 {
				t.Fatalf("%dx%d on %+v\n%s", w, h, tc, view)
			}
		}
	}
}

func TestWorkspaceOverviewAcrossViews(t *testing.T) {
	m := sample()
	m.snap.Workspaces[m.root][2].Current = true
	m.cursor[workspaces] = "default"
	m.snap.Inventory = map[string]map[string]core.InventoryStatus{m.root: {
		"default": {Ready: true, Empty: true}, "dev": {Ready: true, Managed: 9},
		"stage": {Ready: true, Managed: 3}, "prod": {Problem: "denied"},
	}}
	typeText(m, "j")
	v := render(t, m, 80, 24)
	if !strings.Contains(v, "Terraform current · prod") || !strings.Contains(v, "› dev") {
		t.Fatal(v)
	}
	typeText(m, "1")
	v = render(t, m, 80, 24)
	if !strings.Contains(v, "MANAGED") || !strings.Contains(v, "3 Workspace  /  dev") || !strings.Contains(v, "9 managed") || !strings.Contains(v, "prod *") {
		t.Fatal(v)
	}
	m.switchTo(projects)
	v = render(t, m, 80, 24)
	if !strings.Contains(v, "≥12") || !strings.Contains(v, "12 managed (3/4 checked)") {
		t.Fatal(v)
	}
	m.snap.Inventory[m.root]["prod"] = core.InventoryStatus{Ready: true, Managed: 4}
	v = render(t, m, 80, 24)
	if !strings.Contains(v, "16 managed") || strings.Contains(v, "≥16") {
		t.Fatal(v)
	}
	for _, line := range strings.Split(v, "\n") {
		if strings.Contains(line, "서울") && !strings.Contains(line, "—") {
			t.Fatal("unopened backend presented as empty")
		}
	}
}

func TestCompactWorkspaceTitleKeepsProjectAndMarks(t *testing.T) {
	m := sample()
	m.snap.Inventory = map[string]map[string]core.InventoryStatus{m.root: {}}
	for _, target := range m.snap.Workspaces[m.root] {
		m.snap.Inventory[m.root][target.Workspace] = core.InventoryStatus{Ready: true, Empty: true}
	}
	for _, w := range []int{38, 48, 60, 80} {
		for _, keys := range []string{"", " "} {
			typeText(m, keys)
			title := strings.Split(render(t, m, w, 12), "\n")[1]
			if !strings.Contains(title, "network") || keys != "" && !strings.Contains(title, "1 selected") {
				t.Fatal("lost the project or selection", title)
			}
			press(m, tcell.KeyEsc)
		}
	}
}

func TestProjectInstructionsFollowFocus(t *testing.T) {
	m := sample()
	m.switchTo(projects)
	for _, focus := range []pane{explorer, preview} {
		m.setFocus(focus)
		v := render(t, m, 80, 24)
		if strings.Contains(v, "Plan all workspaces") != (focus == explorer) || focus == preview && strings.Contains(v, "Browse workspaces") {
			t.Fatal("advertised a shortcut on the wrong pane", v)
		}
	}
}

func TestOnlyFocusedPanelPointsAtAnActionTarget(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	m := sample()
	typeText(m, "j1j")
	if v := render(t, m, 118, 26); strings.Count(v, "›") != 1 || !strings.Contains(v, "3 Workspace  /  prod") {
		t.Fatal(v)
	}
	if targets := m.selection(); len(targets) != 1 || targets[0].target.Workspace != "prod" {
		t.Fatal("selection differs from the preview")
	}
	typeText(m, "2")
	if v := render(t, m, 118, 26); strings.Count(v, "›") != 1 || !strings.Contains(v, "3 Workspace  /  dev") {
		t.Fatal(v)
	}
}

func TestPrefixedWorkspaceLabels(t *testing.T) {
	m := sample()
	dev := tf.Target{Root: m.root, Backend: "remote", Workspace: "dev", ServerName: "asdf-dev", Key: "tfe:example.invalid/ws-dev", Current: true}
	prod := tf.Target{Root: m.root, Backend: "remote", Workspace: "prod", ServerName: "asdf-prod", Key: "tfe:example.invalid/ws-prod"}
	m.snap.Workspaces[m.root] = []tf.Target{dev, prod}
	for _, w := range []int{80, 124} {
		view := render(t, m, w, 24)
		if strings.Contains(view, "asdf-") || !strings.Contains(view, "dev *") || !strings.Contains(view, "prod") {
			t.Fatal(view)
		}
	}
	if r := m.rows(true)[1]; r.name != "dev" || r.id != m.root+"\x00dev" {
		t.Fatalf("unexpected explorer row %q (%q)", r.name, r.id)
	}
	for _, query := range []string{"prod", "ASDF-prod"} {
		m.filter = query
		rows := m.rows(false)
		if len(rows) != 1 || rows[0].target != prod || rows[0].name != "prod" {
			t.Fatalf("filter %q lost the server target", query)
		}
	}
	if !strings.Contains(m.target(tf.Job{Target: prod}), "prod → asdf-prod") {
		t.Fatal("confirmation lost the full server name")
	}
	prod.Workspace = "default"
	if got := m.workspaceRow(m.snap.Catalog.Projects[0], prod).name; got != "default → asdf-prod" {
		t.Fatalf("fixed-name mapping hidden: %s", got)
	}
}

func TestFiltersStayOnTheirOwnTopRightBorder(t *testing.T) {
	m := sample()
	typeText(m, "/dev")
	press(m, tcell.KeyEnter)
	typeText(m, "1/prod")
	press(m, tcell.KeyEnter)
	title := strings.Split(render(t, m, 124, 24), "\n")[1]
	if !strings.Contains(title, "─ /prod ─╮ ╭") || !strings.HasSuffix(title, "─ /dev ─╮") {
		t.Fatal(title)
	}
	press(m, tcell.KeyEsc)
	title = strings.Split(render(t, m, 124, 24), "\n")[1]
	if strings.Contains(title, "/prod") || !strings.HasSuffix(title, "─ /dev ─╮") {
		t.Fatal(title)
	}
}

func TestFilterFitsNarrowPane(t *testing.T) {
	m := sample()
	m.view = projects
	typeText(m, "/"+strings.Repeat("서울", 20))
	press(m, tcell.KeyEnter)
	line := strings.Split(render(t, m, 38, 9), "\n")[1]
	if width(line) != 38 || !strings.Contains(line, "2 Projects · 0/2") || !strings.Contains(line, "─ /서울") || !strings.HasSuffix(line, "… ─╮") {
		t.Fatal(line)
	}
}

func TestFilteredSelectionKeepsProjectAndScope(t *testing.T) {
	m := sample()
	typeText(m, "/dev")
	press(m, tcell.KeyEnter)
	press(m, tcell.KeyCtrlA)
	for _, w := range []int{80, 118} {
		title := strings.Split(render(t, m, w, 24), "\n")[1]
		for _, want := range []string{"1 selected", "network", "1/4", "/dev"} {
			if !strings.Contains(title, want) {
				t.Fatalf("missing %s in %s", want, title)
			}
		}
	}
	typeText(m, "1")
	if m.cursor["tree"] != m.root+"\x00dev" {
		t.Fatal("drawer opened on the wrong workspace")
	}
	m.switchTo(projects)
	typeText(m, "j")
	press(m, tcell.KeyCtrlA)
	if view := render(t, m, 80, 24); !strings.Contains(view, "Plan 2 projects") {
		t.Fatal(view)
	}
	typeText(m, "1")
	if m.cursor["tree"] != m.snap.Catalog.Projects[1].Path {
		t.Fatal("drawer opened on the wrong project")
	}
}

func TestExplorerFollowsTheFocusedTarget(t *testing.T) {
	m := sample()
	m.view = projects
	m.snap.Catalog.Projects[0].Preview = []string{"default", "dev", "prod", "stage", "blue", "green", "test-west", "test-east", "stage-eu"}
	delete(m.snap.Workspaces, m.root)
	v := render(t, m, 118, 28)
	if strings.Contains(v, "1 Explorer ─") || !strings.Contains(v, "2 Projects") {
		t.Fatal("duplicate project lists")
	}
	typeText(m, "1")
	if got := render(t, m, 118, 28); !strings.Contains(got, "1 Explorer ─") {
		t.Fatal("drawer not accessible")
	}
	m = sample()
	m.cursor[workspaces] = "stage"
	render(t, m, 118, 28)
	if m.cursor["tree"] != m.root+"\x00stage" {
		t.Fatal("tree ignored focused workspace")
	}
	m.snap.Runs = []core.Run{{ID: 1, Job: tf.Job{Target: m.snap.Workspaces[m.root][2]}, Status: core.Running}}
	m.view = runs
	render(t, m, 118, 28)
	if m.cursor["tree"] != m.root+"\x00prod" {
		t.Fatal("tree ignored run target")
	}
	typeText(m, "1k")
	render(t, m, 118, 28)
	if m.cursor["tree"] != m.root+"\x00dev" {
		t.Fatal("moving the tree lost focus")
	}
}

func TestWorkspaceRunIndexUpdatesWithNewSnapshot(t *testing.T) {
	m := sample()
	addPlans(m, tf.Plan, 2)
	j := m.snap.Runs[1].Job
	m.snap.Runs = append(m.snap.Runs, core.Run{ID: 3, Status: core.Succeeded, Job: j, Action: tf.State})
	if r := m.workspaceRun(j.Target.Key); r == nil || r.ID != 2 {
		t.Fatal("read hid review")
	}
	next := m.snap
	next.Runs[1].Status = core.Used
	m.setSnapshot(next)
	if r := m.workspaceRun(j.Target.Key); r == nil || r.ID != 3 {
		t.Fatal("outdated action")
	}
}

func TestWorkspaceReportsNewResultsAlongsideOlderReviews(t *testing.T) {
	m := sample()
	addPlans(m, tf.Plan, 2)
	job := m.snap.Run(2).Job
	m.cursor[workspaces] = "dev"
	for _, status := range []core.Status{core.Clean, core.Failed} {
		s := m.snap
		s.Runs = append(s.Runs[:2], core.Run{ID: 3, Job: job, Status: status, Action: tf.Plan})
		m.setSnapshot(s)
		r, _ := m.current(false)
		if r.run == nil || r.run.ID != 3 || r.status != string(status) || m.match(job) != 0 {
			t.Fatal(status, r)
		}
		v := render(t, m, 118, 26)
		for _, want := range []string{"Run #3", "Older review", "#2", ":runs", string(status)} {
			if !strings.Contains(v, want) {
				t.Fatal(want, v)
			}
		}
		for _, r := range m.rows(true) {
			if r.kind == workspaces && r.target == job.Target && r.status != string(status) {
				t.Fatal("explorer hid latest result", status)
			}
		}
	}
	s := m.snap
	s.Runs[1].Unresolved = true
	m.setSnapshot(s)
	if got := m.workspaceRun(job.Target.Key); got.ID != 2 {
		t.Fatal("hid recovery", got)
	}
}

func TestRunNumberCommandRevealsOnlyTheRequestedAttempt(t *testing.T) {
	m := sample()
	addPlans(m, tf.Plan, 2)
	m.timeline, m.runGroup = true, 15
	m.filters.Issues = true
	typeText(m, ":runs #2")
	if v := render(t, m, 38, 9); !strings.Contains(v, "Enter Open #2") {
		t.Fatal(v)
	}
	press(m, tcell.KeyEnter)
	if m.view != runs || m.cursor[runs] != "2" || m.runGroup != 1 || m.filters.Issues || m.focus != list {
		t.Fatal(m.view, m.cursor, m.runGroup, m.filters)
	}
	typeText(m, "8/dev")
	press(m, tcell.KeyEnter)
	typeText(m, "3:runs #2")
	press(m, tcell.KeyEnter)
	if !m.filters.Review || m.filter != "dev" || m.focus != list || m.cursor[runs] != "2" {
		t.Fatal("discarded a matching filter")
	}
	typeText(m, ":runs #4")
	press(m, tcell.KeyEnter)
	if m.cursor[runs] != "2" || !strings.Contains(m.banner, "#4") {
		t.Fatal("missing run changed the selection", m.banner)
	}
	for _, cmd := range []string{":runs #0", ":runs #-1", ":runs #2x", ":runs #", ":runs #99999999999999999999"} {
		typeText(m, cmd)
		press(m, tcell.KeyEnter)
		if m.input == nil || m.cursor[runs] != "2" {
			t.Fatal(cmd)
		}
		press(m, tcell.KeyEsc)
	}
}

func TestRunNumberCommandSelectsBeforeNextKey(t *testing.T) {
	m := sample()
	addPlans(m, tf.Plan, 2)
	m.cursor[runs] = "1"
	m.timeline, m.runGroup, m.polling = true, 9, true
	typeText(m, ":runs #2")
	press(m, tcell.KeyEnter)
	typeText(m, "c")
	if m.dialog == nil || m.dialog.cancelRun == nil || m.dialog.cancelRun.ID != 2 {
		t.Fatal("next key did not refer to the requested run")
	}
}

func TestRunNumberCommandLooksBeyondTheArchivePage(t *testing.T) {
	m := sample()
	m.snap.Total = 380
	archived := core.Run{ID: 17, Group: 12, Status: core.Clean, Archived: m.now, Action: tf.Plan,
		Job: tf.Job{Target: m.snap.Workspaces[m.root][1], Action: tf.Plan}}
	var finish func(d.Response, error)
	base := m.send
	m.send = func(req d.Request, reply func(d.Response, error)) {
		if req.Op == d.Snapshot && m.view == workspaces {
			if req.Archive.Focus != archived.ID {
				t.Fatal("lookup omitted the requested ID")
			}
			finish = reply
			return
		}
		base(req, reply)
	}
	page := m.snap
	page.Runs = []core.Run{archived}
	page.Revision.Archive.Focus = archived.ID
	for _, cancel := range []bool{true, false} {
		typeText(m, ":runs #17")
		press(m, tcell.KeyEnter)
		if finish == nil || m.view != workspaces {
			t.Fatal("changed views before the lookup finished")
		}
		if cancel {
			press(m, tcell.KeyEsc)
		}
		finish(d.Response{Snapshot: page}, nil)
		if cancel && (m.view != workspaces || m.dialog != nil) {
			t.Fatal("canceled lookup changed view")
		}
	}
	typeText(m, "c")
	if m.view != runs || m.quick != allRuns || m.cursor[runs] != "17" || m.dialog != nil || !strings.Contains(m.banner, "read-only") {
		t.Fatal(m.view, m.cursor, m.banner)
	}
}

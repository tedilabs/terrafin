package tui

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/tedilabs/terrafin/internal/core"
	d "github.com/tedilabs/terrafin/internal/daemon"
	"github.com/tedilabs/terrafin/internal/project"
	tf "github.com/tedilabs/terrafin/internal/terraform"
)

func sample() *model {
	m := newModel()
	m.boot = false
	m.w, m.h = 124, 34
	m.root = "/infra/network"
	m.expanded[m.root] = true
	m.view = workspaces
	m.snap.SupportsInventory = true
	m.snap.SupportsLiveLimit = true
	m.snap.ChecksOutputs = true
	m.snap.ChecksCancel = true
	s := &m.snap.Session
	s.Settings.MaxParallel = 10
	s.ID = "abcd1234dead"
	s.Catalog = project.Catalog{Root: "/infra", Projects: []project.Project{{Path: m.root, Name: "network", Kind: "local"}, {Path: "/infra/서울", Name: "서울", Kind: "s3"}}}
	s.Workspaces = map[string][]tf.Target{}
	for _, ws := range []string{"default", "dev", "prod", "stage"} {
		key := m.root + "/" + ws + "/terraform.tfstate"
		s.Workspaces[m.root] = append(s.Workspaces[m.root], tf.Target{Root: m.root, Key: key, Workspace: ws, Location: key, Backend: "local"})
	}
	m.send = func(r d.Request, reply func(d.Response, error)) {
		switch r.Op {
		case d.Snapshot:
			reply(d.Response{Snapshot: m.snap}, nil)
		case d.Events, d.Recent:
			reply(d.Response{}, nil)
		default:
			panic("unexpected request: " + string(r.Op))
		}
	}
	return m
}

func press(m *model, key tcell.Key) { m.key(tcell.NewEventKey(key, 0, 0)) }
func typeText(m *model, s string) {
	for _, r := range s {
		m.key(tcell.NewEventKey(tcell.KeyRune, r, 0))
	}
}

func render(t *testing.T, m *model, w, h int) string {
	t.Helper()
	s := tcell.NewSimulationScreen("UTF-8")
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	defer s.Fini()
	s.SetSize(w, h)
	m.draw(s)
	cells, _, _ := s.GetContents()
	var out strings.Builder
	for y := range h {
		for x := 0; x < w; x++ {
			str := string(cells[y*w+x].Runes)
			if str == "" {
				str = " "
			}
			out.WriteString(str)
			if width(str) > 1 {
				x++
			}
		}
		out.WriteByte('\n')
	}
	return out.String()
}

func TestResponsiveLayout(t *testing.T) {
	m := sample()
	for _, size := range [][2]int{{130, 38}, {100, 20}, {80, 24}, {60, 14}, {38, 9}, {16, 5}, {1, 1}} {
		w, h := size[0], size[1]
		view := render(t, m, w, h)
		if w < 38 {
			continue
		}
		if strings.Contains(view, "╭─ 1 Explorer") != (w >= 100) || strings.Contains(view, "3 Workspace") != (h >= 15) || !strings.Contains(view, "default") || !strings.Contains(view, "MANAGED") {
			t.Fatal(view)
		}
		for _, line := range strings.Split(view, "\n") {
			if width(line) > w {
				t.Fatal(line)
			}
		}
	}
	render(t, m, 80, 24)
	typeText(m, "1")
	if got := render(t, m, 80, 24); !strings.Contains(got, "서울") || strings.Contains(got, "2 Workspaces") {
		t.Fatal(got)
	}
}

func TestCommandsFiltersAndPaste(t *testing.T) {
	m := sample()
	typeText(m, ":ru")
	press(m, tcell.KeyTab)
	if m.input.value != runs {
		t.Fatal(m.input)
	}
	press(m, tcell.KeyEnter)
	if m.view != runs {
		t.Fatal(m.view)
	}
	typeText(m, ":wo")
	press(m, tcell.KeyEnter)
	typeText(m, "/dev")
	press(m, tcell.KeyEnter)
	if m.view != workspaces || len(m.rows(false)) != 1 {
		t.Fatal(m.view, m.filter)
	}
	press(m, tcell.KeyEsc)
	m.paste = true
	typeText(m, "dqu/")
	press(m, tcell.KeyEnter)
	if m.quit || m.input != nil || m.focus != list {
		t.Fatal("paste executed a command")
	}
	m.paste = false
	typeText(m, "/d")
	if got := m.rows(false); len(got) != 3 {
		t.Errorf("/d matched status text, got %d rows", len(got))
	}
}

func TestParallelCommand(t *testing.T) {
	m := sample()
	m.view = runs
	for _, timeline := range []bool{false, true} {
		m.timeline = timeline
		if view := render(t, m, 80, 24); !strings.Contains(view, ":parallel 10") {
			t.Fatal(view)
		}
	}
	typeText(m, ":pa")
	press(m, tcell.KeyTab)
	if m.input == nil || m.input.value != "parallel " || !strings.Contains(render(t, m, 80, 24), "Current 10") {
		t.Fatal("limit editor did not show the current value")
	}
	typeText(m, "12")
	if v := render(t, m, 80, 24); !strings.Contains(v, "queued runs") {
		t.Fatal(v)
	}
	press(m, tcell.KeyEsc)
	typeText(m, ":parallel")
	press(m, tcell.KeyEnter)
	typeText(m, "0")
	press(m, tcell.KeyEnter)
	if m.input == nil || !strings.Contains(render(t, m, 80, 24), "positive integer") {
		t.Fatal("invalid limit was not explained")
	}
	press(m, tcell.KeyEsc)
	send := m.send
	var limit int
	m.send = func(r d.Request, accept func(d.Response, error)) {
		if r.Op == d.SetLimit {
			limit = r.Settings.MaxParallel
			accept(d.Response{}, nil)
			return
		}
		send(r, accept)
	}
	m.filter = "prod"
	typeText(m, ":parallel 6")
	if v := render(t, m, 80, 24); !strings.Contains(v, "running jobs") {
		t.Fatal(v)
	}
	press(m, tcell.KeyEnter)
	if limit != 6 || m.input != nil || m.view != runs || !m.timeline || m.filter != "prod" {
		t.Fatal("changing the run limit lost the current view")
	}
	typeText(m, ":p")
	press(m, tcell.KeyEnter)
	if m.view != projects {
		t.Fatal("lost the :p shortcut")
	}
}

func TestParallelCommandRequiresControl(t *testing.T) {
	m := sample()
	m.snap.ReadOnly = true
	typeText(m, ":parallel 2")
	press(m, tcell.KeyEnter)
	if !strings.Contains(m.banner, "Read only") {
		t.Fatal(m.banner)
	}
	m.snap.ReadOnly = false
	m.snap.SupportsLiveLimit = false
	typeText(m, ":parallel 2")
	press(m, tcell.KeyEnter)
	if !strings.Contains(m.banner, "daemon") {
		t.Fatal(m.banner)
	}
}

func TestRunsHeaderSeparatesExecutingFromQueued(t *testing.T) {
	m := parallelSample()
	r := m.snap.Session.Runs[0]
	r.ID, r.Status = 6, core.Failed
	m.snap.Session.Runs = append(m.snap.Session.Runs, r)
	header, _, _ := strings.Cut(render(t, m, 80, 24), "\n")
	for _, label := range []string{"2 running", "1 queued", "1 failed", ":parallel 10"} {
		if !strings.Contains(header, label) {
			t.Fatal(header)
		}
	}
}

func TestFollowAndStableSelection(t *testing.T) {
	m := sample()
	m.view = runs
	for i := 0; i < 2; i++ {
		m.snap.Session.Runs = append(m.snap.Session.Runs, core.Run{ID: i + 1, Job: tf.Job{Target: m.snap.Session.Workspaces[m.root][i]}, Action: tf.Plan, Status: core.Running, Started: time.Now()})
	}
	render(t, m, 80, 24)
	m.readLog()
	for range 25 {
		m.events = append(m.events, core.Event{Time: time.Now(), Line: "new"})
	}
	typeText(m, "3")
	render(t, m, 80, 24)
	press(m, tcell.KeyUp)
	m.events = append(m.events, core.Event{Time: time.Now(), Line: "after"})
	m.snap.Session.Runs = append(m.snap.Session.Runs, core.Run{ID: 3, Action: tf.Plan, Status: core.Queued})
	got := render(t, m, 80, 24)
	if !strings.Contains(got, "1 new · G follow") || m.cursor[runs] != "2" {
		t.Fatal(got)
	}
	typeText(m, "G")
	if !m.follow {
		t.Fatal("follow paused")
	}
}

func TestWidthAndControl(t *testing.T) {
	for _, s := range []string{"hello", "프로덕션/서울", "e\u0301", "🇰🇷", "a/b/👩‍💻/dev"} {
		for n := 0; n < width(s); n++ {
			if width(clip(s, n)) > n || width(tail(s, n)) > n {
				t.Fatal(n, s, clip(s, n), tail(s, n))
			}
		}
	}
	if strings.ContainsAny(safe("\x1b\x07\u202e"), "\x1b\x07\u202e") {
		t.Fatal("unsafe terminal text")
	}
}
func TestFocusedProjectWinsAndFiltersCancel(t *testing.T) {
	m := sample()
	m.snap.Session.Workspaces["/infra/서울"] = nil
	m.cursor[workspaces] = "prod"
	typeText(m, "/stage")
	render(t, m, 80, 22)
	press(m, tcell.KeyEsc)
	if m.cursor[workspaces] != "prod" {
		t.Errorf("target moved after Escape: %s", m.cursor[workspaces])
	}
	m.view = projects
	m.cursor[projects] = "/infra/서울"
	typeText(m, ":workspaces")
	press(m, tcell.KeyEnter)
	if m.root != "/infra/서울" {
		t.Errorf("wrong target %s", m.root)
	}
}

func TestHelpCanScrollPastShortPreview(t *testing.T) {
	m := sample()
	typeText(m, "?")
	render(t, m, 64, 16)
	typeText(m, "G")
	if got := render(t, m, 64, 16); !strings.Contains(got, "--resume") {
		t.Fatal("cannot reach last page")
	}
}
func TestProjectPreviewAndShortcuts(t *testing.T) {
	m := sample()
	m.view = projects
	m.snap.Session.Catalog.Projects[0].Preview = []string{"default", "dev", "prod", "stage"}
	delete(m.snap.Session.Workspaces, m.root)
	for _, w := range []int{80, 118} {
		view := render(t, m, w, 24)
		for _, want := range []string{"network · 4 workspaces", "default, dev, prod, stage", "Enter Browse", "p Plan all 4"} {
			if !strings.Contains(view, want) {
				t.Errorf("missing %q at %d", want, w)
			}
		}
	}
	typeText(m, "j")
	view := render(t, m, 80, 24)
	if strings.Contains(view, "Plan all 4") || !strings.Contains(view, "Enter Browse") {
		t.Fatal("local count followed the cursor to a remote project")
	}
}
func TestRunListFollowsTheLatestSnapshot(t *testing.T) {
	m := sample()
	m.view = runs
	addPlans(m, tf.Plan, 3)
	m.filter = "review"
	first := m.rows(false)
	if len(first) != 3 {
		t.Fatal(first)
	}
	next := m.snap
	next.Session.Runs = slices.Clone(next.Session.Runs)
	next.Session.Runs[2].Status = core.Succeeded
	m.setSnapshot(next)
	if current, ok := m.current(false); !ok || current.run.ID != 2 {
		t.Fatal("selected a hidden or superseded run")
	}
	m.filter = "succeeded"
	if current, ok := m.current(false); !ok || current.run != &next.Session.Runs[2] || current.name != "network/prod" {
		t.Fatal("run row holds a stale target")
	}
	m.filter = "g1"
	if len(m.rows(false)) != 3 {
		t.Fatal("group filter no longer matches")
	}
}
func TestConditionalPollKeepsStreamingActiveRuns(t *testing.T) {
	m := sample()
	m.view = runs
	addPlans(m, tf.Plan, 1)
	s := m.snap
	s.Revision = core.Revision{Session: s.Session.ID, Generation: 7}
	s.Session.Runs[0].Status = core.Running
	m.setSnapshot(s)
	requests := 0
	m.send = func(req d.Request, reply func(d.Response, error)) {
		switch req.Op {
		case d.Snapshot:
			if req.Known != m.snap.Revision {
				t.Fatal("poll missing the current revision")
			}
			reply(d.Response{Snapshot: core.Snapshot{Unchanged: true}}, nil)
		case d.Events:
			requests++
			reply(d.Response{Events: []core.Event{{Run: 1, Sequence: req.After + 1, Line: "event"}}}, nil)
		default:
			t.Fatal(req.Op)
		}
	}
	m.refresh()
	m.refresh()
	if len(m.events) != 2 || m.events[1].Sequence != 2 {
		t.Fatal("active event tail stopped")
	}
	next := s
	next.Revision.Generation++
	next.Session.Runs = slices.Clone(s.Session.Runs)
	next.Session.Runs[0].Status = core.Succeeded
	m.setSnapshot(next)
	m.refresh()
	m.refresh()
	if requests != 3 || m.snap.Session.ID == "" {
		t.Fatal("idle run kept fetching events", requests)
	}
	m.setSnapshot(s)
	if m.snap.Session.Runs[0].Status != core.Succeeded {
		t.Fatal("late response undid a completed run")
	}
}
func TestCompactTerminalCanReadLogs(t *testing.T) {
	m := sample()
	addPlans(m, tf.Plan, 1)
	m.view = runs
	m.readLog()
	m.events = []core.Event{{Line: "readable event"}}
	render(t, m, 60, 12)
	typeText(m, "3")
	view := render(t, m, 60, 12)
	if !strings.Contains(view, "readable event") || !strings.Contains(view, "3 Log") {
		t.Fatal("log focus unavailable on a short terminal")
	}
	press(m, tcell.KeyEsc)
	view = render(t, m, 60, 12)
	if !strings.Contains(view, "2 Runs") || strings.Contains(view, "readable event") {
		t.Fatal("Escape did not restore runs")
	}
}

func TestWorkspaceCommandFromRunUsesThatTarget(t *testing.T) {
	m := sample()
	other := "/infra/서울"
	ws := tf.Target{Root: other, Workspace: "qa", Backend: "s3", Key: "bucket/qa"}
	m.snap.Session.Workspaces[other] = []tf.Target{{Root: other, Workspace: "default", Key: "bucket/default"}, ws}
	m.snap.Session.Runs = []core.Run{{ID: 1, Job: tf.Job{Target: ws}, Status: core.Succeeded}}
	m.view = runs
	typeText(m, ":wo")
	press(m, tcell.KeyEnter)
	current, ok := m.current(false)
	if !ok || current.target != ws || m.root != other {
		t.Fatalf("wrong target %s %s", m.root, current.name)
	}
}
func TestLogWrapKeepsShortAddressesTogether(t *testing.T) {
	m := sample()
	m.view = runs
	addPlans(m, tf.Plan, 1)
	m.readLog()
	const address = `terraform_data.replica["east"]`
	m.events = []core.Event{{Line: "apply complete  " + address}}
	m.setFocus(preview)
	view := render(t, m, 60, 12)
	if !strings.Contains(view, address) {
		t.Fatal("short address split over two lines")
	}
}

func TestPreviewDoesNotRunHiddenActions(t *testing.T) {
	m := sample()
	m.setFocus(preview)
	render(t, m, 60, 12)
	called := false
	m.send = func(d.Request, func(d.Response, error)) { called = true }
	press(m, tcell.KeyEnter)
	if called || m.focus != list {
		t.Fatal("preview Enter should return to the visible list")
	}
}

func TestResumeKeepsPickerSearchOutOfRunList(t *testing.T) {
	m := sample()
	saved := m.snap
	saved.Session.Navigation = core.Navigation{View: runs, Project: m.root, Run: 4}
	for i := 1; i <= 6; i++ {
		saved.Session.Runs = append(saved.Session.Runs, core.Run{ID: i, Status: core.Succeeded})
	}
	m.snap = core.Snapshot{}
	m.picker, m.view = true, sessions
	m.recent = []core.Summary{{ID: saved.Session.ID, Root: "/infra"}}
	m.send = func(req d.Request, reply func(d.Response, error)) {
		switch req.Op {
		case d.Attach:
			if req.Session != saved.Session.ID {
				t.Fatal("wrong session")
			}
		case d.Snapshot, d.Events:
		default:
			t.Fatal(req.Op)
		}
		reply(d.Response{Snapshot: saved}, nil)
	}
	typeText(m, "/abcd1234")
	press(m, tcell.KeyEnter)
	press(m, tcell.KeyEnter)
	r, ok := m.current(false)
	if !ok || m.view != runs || m.filter != "" || m.focus != list || len(m.rows(false)) != 6 || r.id != "4" {
		t.Fatalf("restored %s filter %q, %d runs, selected %s", m.view, m.filter, len(m.rows(false)), r.id)
	}
}

func TestReloadFollowsRunAcrossProjects(t *testing.T) {
	for _, focus := range []pane{list, preview} {
		m := sample()
		ws := tf.Target{Root: "/infra/서울", Workspace: "qa", Backend: "s3", Key: "bucket/qa"}
		m.snap.Session.Workspaces[ws.Root] = []tf.Target{{Root: ws.Root, Workspace: "default"}, ws}
		m.snap.Session.Runs = []core.Run{{ID: 1, Job: tf.Job{Target: ws, Action: tf.Plan}, Status: core.Failed}}
		m.view, m.focus = runs, focus
		var loaded []string
		other := m.send
		m.send = func(req d.Request, reply func(d.Response, error)) {
			if req.Op == d.Load {
				loaded = append(loaded, req.Root)
				reply(d.Response{}, nil)
				return
			}
			other(req, reply)
		}
		press(m, tcell.KeyCtrlW)
		row, ok := m.current(false)
		if !ok || !slices.Equal(loaded, []string{ws.Root}) || m.view != workspaces || row.target != ws || m.focus != list {
			t.Fatalf("from pane %d loaded %v, selected %s in %s", focus, loaded, row.name, m.view)
		}
	}
}

func TestChangedInputsOfferReloadBeforeRetry(t *testing.T) {
	m := sample()
	m.view = runs
	ws := m.snap.Session.Workspaces[m.root][1]
	ws.VarFile = "dev.tfvars"
	m.snap.Session.Runs = []core.Run{{ID: 1, Action: tf.Plan, Job: tf.Job{Target: ws, Action: tf.Plan}, Status: core.Failed, ReloadInputs: true}}
	if view := render(t, m, 80, 24); !strings.Contains(view, "Reload inputs") || strings.Contains(view, "r Retry") {
		t.Fatal(view)
	}
	other := m.send
	m.send = func(req d.Request, reply func(d.Response, error)) {
		if req.Op == d.Load {
			reply(d.Response{}, nil)
			return
		}
		other(req, reply)
	}
	typeText(m, "r")
	if view := render(t, m, 80, 24); m.view != workspaces || !strings.Contains(view, "No workspace file") || !strings.Contains(view, "p Plan") {
		t.Fatal(view)
	}
	var jobs []tf.Job
	m.send = func(req d.Request, _ func(d.Response, error)) { jobs = req.Batch.Jobs }
	typeText(m, "p")
	if len(jobs) != 1 || jobs[0].Target.Workspace != "dev" || jobs[0].Target.VarFile != "" || m.snap.Session.Run(1).Job.Target.VarFile != "dev.tfvars" {
		t.Fatal("expected a fresh plan without altering the historical target")
	}
}

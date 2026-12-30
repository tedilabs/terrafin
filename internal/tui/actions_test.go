package tui

import (
	"github.com/gdamore/tcell/v2"
	"github.com/tedilabs/terrafin/internal/core"
	d "github.com/tedilabs/terrafin/internal/daemon"
	tf "github.com/tedilabs/terrafin/internal/terraform"
	"slices"
	"strings"
	"testing"
	"time"
)

func addPlans(m *model, action tf.Action, n int) {
	for i, t := range m.snap.Workspaces[m.root][:n] {
		j := tf.Job{Target: t, Action: action}
		m.snap.Runs = append(m.snap.Runs, core.Run{ID: i + 1, Group: 1, Job: j, Action: action, Status: core.Pending, Expires: m.now.Add(time.Hour)})
	}
}

func TestScopeStaysVisibleAndExplainsSavedPlans(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	m := sample()
	addPlans(m, tf.Plan, 1)
	var jobs []tf.Job
	for _, target := range m.snap.Workspaces[m.root] {
		jobs = append(jobs, tf.Job{Target: target, Action: tf.Plan})
	}
	second := jobs[1]
	second.Target.Root = "/infra/서울"
	second.Target.Location = strings.Repeat("directory/", 12) + "terraform.tfstate"
	second.Target.VarFile = "dev.tfvars"
	jobs = append(jobs, second)
	m.plan(jobs, true, true)
	v := render(t, m, 80, 18)
	for _, want := range []string{"2 projects", "All 5 workspaces", "4 new", "1 saved", "saved #1", "Tab Focus", "[ Start 4 plans ]"} {
		if !strings.Contains(v, want) {
			t.Fatalf("no %q\n%s", want, v)
		}
	}
	fields := strings.Join(strings.Fields(v), " ")
	if strings.Contains(v, "Enter Confirm") || m.dialog.limit != 0 || !strings.Contains(fields, "network dev new") || !strings.Contains(fields, "서울 dev new") {
		t.Fatal(v)
	}
	typeText(m, "i")
	if details := render(t, m, 80, 18); m.dialog.limit == 0 || !strings.Contains(details, "/infra/network") {
		t.Fatal(details)
	}
	press(m, tcell.KeyEnd)
	press(m, tcell.KeyTab)
	v = render(t, m, 80, 18)
	for _, want := range []string{"2 projects", "All 5 workspaces", "4 new", "1 saved", "서울", "dev", "dev.tfvars", "› [ Enter Start 4 plans ]", "Esc Back"} {
		if !strings.Contains(v, want) {
			t.Fatalf("missing %q after paging\n%s", want, v)
		}
	}
}

func TestIntentAndReview(t *testing.T) {
	m := sample()
	addPlans(m, tf.Plan, 3)
	m.view = runs
	m.cursor[runs] = "2"
	var approval core.Approval
	helper := m.send
	m.send = func(req d.Request, reply func(d.Response, error)) {
		switch req.Op {
		case d.Inspect:
			reply(d.Response{Details: core.Details{Body: "visible plan"}}, nil)
		case d.Approve:
			approval = req.Approval
			reply(d.Response{IDs: []int{4}}, nil)
		default:
			helper(req, reply)
		}
	}
	typeText(m, "a")
	if m.dialog.review.cursor != 1 {
		t.Errorf("wrong review index %d", m.dialog.review.cursor)
	}
	m.dialog.review.cursor = 1
	typeText(m, " ")
	if m.dialog.review.items[1].included {
		t.Fatal("included before inspection")
	}
	press(m, tcell.KeyEnter)
	if !strings.Contains(m.dialog.body, "visible plan") {
		t.Fatal("missing review")
	}
	typeText(m, " ")
	press(m, tcell.KeyTab)
	if len(approval.Items) != 0 || !m.dialog.focused {
		t.Fatal("applied without explicit action")
	}
	press(m, tcell.KeyEnter)
	if len(approval.Items) != 1 || approval.Items[0].ID != 2 {
		t.Fatal(approval)
	}
	render(t, m, 80, 24)
	m.snap.Runs = append(m.snap.Runs, core.Run{ID: 4, Action: tf.Apply, Status: core.Running})
	m.refresh()
	if m.cursor[runs] != "4" {
		t.Error("older snapshot moved selected run", m.cursor[runs])
	}
}

func TestProjectScopeAndSelection(t *testing.T) {
	m := sample()
	var batch core.Batch
	helper := m.send
	m.send = func(req d.Request, reply func(d.Response, error)) {
		switch req.Op {
		case d.Load:
			reply(d.Response{}, nil)
		case d.Submit:
			batch = req.Batch
			reply(d.Response{IDs: []int{1, 2, 3, 4}}, nil)
		default:
			helper(req, reply)
		}
	}
	typeText(m, ":projects")
	press(m, tcell.KeyEnter)
	typeText(m, "/network")
	press(m, tcell.KeyEnter)
	typeText(m, "p")
	if m.dialog == nil || !strings.Contains(m.dialog.scope, "All 4 workspaces") || !strings.Contains(render(t, m, 80, 24), "prod") {
		t.Fatal(m.dialog)
	}
	press(m, tcell.KeyEnter)
	if len(batch.Jobs) > 0 {
		t.Fatal("premature submission")
	}
	press(m, tcell.KeyTab)
	press(m, tcell.KeyEnter)
	if len(batch.Jobs) != 4 {
		t.Fatal(batch)
	}
	m.view = workspaces
	typeText(m, "j j ")
	if got := m.selection(); len(got) != 2 || got[0].id != "dev" || got[1].id != "prod" {
		t.Fatal(got)
	}
	typeText(m, "/prod")
	if len(m.marked) != 0 {
		t.Fatal("selection survived filter")
	}
}

func TestReviewNeverSubstitutesPlanModes(t *testing.T) {
	m := sample()
	addPlans(m, tf.Destroy, 3)
	m.snap.Runs[0].Job.Action = tf.Plan
	m.snap.Runs[0].Job.Addresses = []string{"terraform_data.test"}
	for _, r := range m.snap.Runs {
		j := tf.Job{Action: tf.Plan, Target: r.Job.Target}
		if m.match(j) != 0 {
			t.Fatal("wrong plan mode matched")
		}
		if m.match(r.Job) != r.ID {
			t.Fatal("exact match missed")
		}
	}
	if !slices.Equal(m.snap.Runs[0].Job.Addresses, []string{"terraform_data.test"}) {
		t.Fatal("target mutated")
	}
}
func TestDestroyRequiresTargetAndStaysUnselected(t *testing.T) {
	m := sample()
	addPlans(m, tf.Destroy, 2)
	m.view = runs
	m.cursor[runs] = "1"
	m.snap.Runs[0].Counts.Remove = 2
	helper := m.send
	m.send = func(r d.Request, reply func(d.Response, error)) {
		if r.Op == d.Inspect {
			reply(d.Response{Details: core.Details{Challenge: "network/default", Body: "- delete"}}, nil)
			return
		}
		helper(r, reply)
	}
	press(m, tcell.KeyEnter)
	if view := render(t, m, 80, 24); !strings.Contains(view, "Check deletions") {
		t.Fatal(view)
	}
	typeText(m, " ")
	typeText(m, "wrong")
	press(m, tcell.KeyTab)
	press(m, tcell.KeyEnter)
	if m.dialog.error == "" {
		t.Fatal("wrong challenge accepted")
	}
	press(m, tcell.KeyCtrlU)
	typeText(m, "network/default")
	press(m, tcell.KeyTab)
	press(m, tcell.KeyEnter)
	if !m.dialog.review.items[0].included || m.dialog.review.items[1].included || m.dialog.focused {
		t.Fatal("unexpected batch selection")
	}
	m.snap.Runs[0].Status = core.Stale
	press(m, tcell.KeyTab)
	press(m, tcell.KeyEnter)
	if m.dialog.error == "" {
		t.Fatal("stale plan accepted")
	}
}

func TestJumpToFailuresInThisGroup(t *testing.T) {
	m := sample()
	m.view = runs
	addPlans(m, tf.Plan, 4)
	m.snap.Runs[0].Status = core.Failed
	m.snap.Runs[1].Status = core.Failed
	m.snap.Runs[2].Status = core.Failed
	m.snap.Runs[2].Group = 3
	m.cursor[runs] = "4"
	typeText(m, "f")
	if m.cursor[runs] != "2" || m.logID != "2" {
		t.Fatal("did not skip unrelated failure")
	}
	typeText(m, "ftf")
	if m.cursor[runs] != "2" || !m.timeline || m.runGroup != 1 {
		t.Fatal("failure navigation changed timeline scope")
	}
	typeText(m, "/stage")
	press(m, tcell.KeyEnter)
	typeText(m, "f")
	if m.cursor[runs] != "2" || len(m.runRows()) != 1 || m.filter != "stage" {
		t.Fatal("hidden failure escaped filter")
	}
}

func TestDistinctRunTargetsAndVisibleLogFilter(t *testing.T) {
	m := sample()
	m.view = runs
	addPlans(m, tf.Plan, 2)
	for i, region := range []string{"asia", "europe"} {
		p := &m.snap.Catalog.Projects[i]
		p.Name = "operations-network-" + region
		target := &m.snap.Runs[i].Job.Target
		target.Root, target.Workspace = p.Path, "production-payments-processing-long-name"
	}
	for _, w := range []int{80, 120} {
		v := render(t, m, w, 24)
		if !strings.Contains(v, "asia/") || !strings.Contains(v, "europe/") {
			t.Fatal(v)
		}
	}
	typeText(m, "t")
	if v := render(t, m, 80, 24); !strings.Contains(v, "asia/") || !strings.Contains(v, "europe/") {
		t.Fatal(v)
	}
	typeText(m, "t")
	m.readLog()
	typeText(m, "3/failed")
	press(m, tcell.KeyEnter)
	v := render(t, m, 80, 24)
	if !strings.Contains(v, "─ /failed ─╮") || !strings.Contains(v, "Esc Clear filter") {
		t.Fatal(v)
	}
}

func TestLogFilterDoesNotChangeRun(t *testing.T) {
	m := sample()
	addPlans(m, tf.Plan, 2)
	m.view = runs
	m.readLog()
	m.events = []core.Event{{Line: "visible"}, {Line: "filtered out"}}
	typeText(m, "3/visible")
	press(m, tcell.KeyEnter)
	got := render(t, m, 80, 24)
	if m.filter != "" || strings.Contains(got, "filtered out") || !strings.Contains(got, "visible") || m.cursor[runs] != "2" {
		t.Fatal(got)
	}
	press(m, tcell.KeyEsc)
	if m.logFilter != "" || m.focus != preview {
		t.Fatal("unexpected filter handling")
	}
}
func TestUndersizedWindowHasNoActions(t *testing.T) {
	m := sample()
	render(t, m, 32, 7)
	called := false
	m.send = func(d.Request, func(d.Response, error)) { called = true }
	typeText(m, "pd:XU")
	if called || m.input != nil || m.dialog != nil {
		t.Fatal("command against invisible selection")
	}
	typeText(m, "q")
	if !m.quit {
		t.Fatal("cannot detach from small screen")
	}
}

func TestFinalSummaryMatchesCheckedTargets(t *testing.T) {
	m := sample()
	addPlans(m, tf.Plan, 4)
	m.view = runs
	m.cursor[runs] = "3"
	typeText(m, "a")
	p := m.dialog
	for _, i := range []int{1, 3} {
		p.review.items[i].seen = true
		p.review.items[i].included = true
		m.snap.Runs[i].Counts = tf.Counts{Add: 1, Change: 2, Remove: 1}
	}
	press(m, tcell.KeyTab)
	view := render(t, m, 80, 24)
	if strings.Contains(view, "network/prod") || !strings.Contains(view, "network/dev") || !strings.Contains(view, "network/stage") || !strings.Contains(view, "+2  ~4  -2") {
		t.Fatal("confirmation should show exactly the included targets and totals")
	}
}

func TestCompactBatchAndFilteredTarget(t *testing.T) {
	m := sample()
	m.view = projects
	m.cursor[projects] = m.root
	helper := m.send
	m.send = func(r d.Request, reply func(d.Response, error)) {
		if r.Op == d.Load {
			reply(d.Response{}, nil)
			return
		}
		helper(r, reply)
	}
	typeText(m, "p")
	view := render(t, m, 80, 24)
	if strings.Count(view, "/infra/network") != 1 || !strings.Contains(view, "stage") {
		t.Error("scope repeats project paths or hides a workspace")
	}
	press(m, tcell.KeyEsc)
	m.view = stateView
	m.state.target = m.snap.Workspaces[m.root][2]
	m.state.resources = []tf.Resource{{Address: "terraform_data.item"}}
	typeText(m, "/item")
	if view = render(t, m, 80, 24); !strings.Contains(view, "2 State  /  network/prod") {
		t.Error("filter hid the workspace")
	}
}
func TestReviewKeysFollowTheInspectedSelection(t *testing.T) {
	m := sample()
	m.snap.Workspaces[m.root][1].VarFile = "dev.tfvars"
	addPlans(m, tf.Plan, 2)
	m.snap.Runs[1].Counts = tf.Counts{Add: 2, Change: 3}
	m.view = runs
	m.cursor[runs] = "2"
	send := m.send
	m.send = func(r d.Request, reply func(d.Response, error)) {
		if r.Op == d.Inspect {
			reply(d.Response{Details: core.Details{Body: "visible plan"}}, nil)
			return
		}
		send(r, reply)
	}
	typeText(m, "a")
	wide := render(t, m, 118, 29)
	table := strings.SplitN(wide, "│›", 2)
	if len(table) != 2 || !strings.Contains(table[0], "INPUTS") || !strings.Contains(strings.Split(table[1], "\n")[0], "dev.tfvars") {
		t.Error("review table hides the inputs")
	}
	if strings.Contains(wide, "Space Include") {
		t.Error("offered inclusion before inspection")
	}
	press(m, tcell.KeyEnter)
	if !strings.Contains(render(t, m, 80, 24), "Space Include") {
		t.Fatal("inspect should offer to include")
	}
	typeText(m, " ")
	for _, w := range []int{80, 118} {
		view := render(t, m, w, 24)
		if !strings.Contains(view, "Space Exclude") || !strings.Contains(view, "1 included  ·  +2  ~3  -0") {
			t.Errorf("missing selection summary or action at %d columns", w)
		}
	}
	press(m, tcell.KeyEnter)
	if !strings.Contains(render(t, m, 80, 24), "Space Exclude") {
		t.Error("reopening an included plan presents the wrong action")
	}
	typeText(m, " ")
	if m.dialog.review.items[1].included || !strings.Contains(render(t, m, 80, 24), "Space Include") {
		t.Error("excluding should restore the inclusion action")
	}
}
func TestLongChallengeNeverCoversTheTarget(t *testing.T) {
	m := sample()
	submitted := false
	m.confirm("Unlock", "private-network/production", "Unlock", true, func(string) { submitted = true })
	p := m.dialog
	p.ownerCheck, p.checked = true, true
	p.challenge = "unlock " + strings.Repeat("long-name-", 16)
	p.answer = p.challenge
	compact := render(t, m, 48, 14)
	press(m, tcell.KeyTab)
	press(m, tcell.KeyEnter)
	if submitted || !strings.Contains(compact, "Resize") {
		t.Fatal("accepted a confirmation with no room to show the target")
	}
	if !strings.Contains(render(t, m, 80, 24), p.body) {
		t.Fatal("target missing after resize")
	}
	press(m, tcell.KeyTab)
	press(m, tcell.KeyEnter)
	if !submitted {
		t.Fatal("could not submit after resizing")
	}
}
func TestRunGroupAndPendingWork(t *testing.T) {
	m := sample()
	addPlans(m, tf.Plan, 4)
	m.view = runs
	m.cursor[runs] = "2"
	m.readLog()
	for _, w := range []int{80, 118} {
		view := render(t, m, w, 24)
		if !strings.Contains(view, "a Review G1 (4 pending)") || !strings.Contains(view, "Log  #2  /  network/dev  ·  G1") {
			t.Errorf("missing review scope at %d columns", w)
		}
	}
	r := &m.snap.Runs[1]
	r.Status = core.Succeeded
	r.Parent, r.Commit, r.Action = 1, true, tf.Apply
	r.Job.Action = tf.Destroy
	r.Job.Target.Location = m.root + "/terraform.tfstate.d/dev/terraform.tfstate"
	raw := "Confirmed #1 · " + r.Job.Target.Location
	m.events = []core.Event{{Line: raw}, {Line: strings.Repeat("a", 64) + "continued"}}
	view := render(t, m, 80, 24)
	for _, want := range []string{"8 Reviews (3)", "apply #1 (destroy)", "Confirmed #1 · terraform.tfstate.d/dev/terraform.tfstate", "│            continued"} {
		if !strings.Contains(view, want) {
			t.Errorf("missing %q", want)
		}
	}
	if m.events[0].Line != raw {
		t.Error("log presentation changed a recorded event")
	}
	typeText(m, "3")
	if !strings.Contains(render(t, m, 118, 29), raw) {
		t.Error("full event unavailable in focused log")
	}
	typeText(m, "2/review")
	press(m, tcell.KeyEnter)
	if n := len(m.runRows()); n != 3 {
		t.Fatalf("got %d rows for /review", n)
	}
}
func TestEscapePrefixedKeysCannotExecuteCommands(t *testing.T) {
	m := sample()
	var started, confirmed bool
	m.send = func(d.Request, func(d.Response, error)) { started = true }
	m.key(tcell.NewEventKey(tcell.KeyRune, 'p', tcell.ModAlt))
	m.confirm("Confirm", "network", "Apply", true, func(string) { confirmed = true })
	m.dialog.focused = true
	m.key(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModAlt))
	if started || confirmed {
		t.Fatalf("unbound modified shortcut started=%t confirmed=%t", started, confirmed)
	}
}
func TestReviewDistinguishesForgetFromDestroy(t *testing.T) {
	m := sample()
	addPlans(m, tf.Plan, 1)
	m.view = runs
	m.snap.Runs[0].Counts = tf.Counts{Forget: 1}
	send := m.send
	m.send = func(req d.Request, reply func(d.Response, error)) {
		if req.Op == d.Inspect {
			reply(d.Response{Details: core.Details{Body: "removed"}}, nil)
			return
		}
		send(req, reply)
	}
	press(m, tcell.KeyEnter)
	if view := render(t, m, 80, 24); !strings.Contains(view, "forget 1") || strings.Contains(view, "Check deletions") {
		t.Fatal("inspection should explain the state removal")
	}
	typeText(m, " ")
	if m.dialog.review == nil || !m.dialog.review.items[0].included {
		t.Fatal("inspected removal should be included directly")
	}
	press(m, tcell.KeyTab)
	if view := render(t, m, 80, 24); !strings.Contains(view, "1 selected   ·   forget 1") {
		t.Fatal("final approval lost the state removal")
	}
}

func TestSinglePlanReviewLabel(t *testing.T) {
	m := sample()
	addPlans(m, tf.Plan, 1)
	m.view = runs
	typeText(m, "a")
	if !strings.Contains(render(t, m, 80, 24), "1 workspace  ·  0 included") {
		t.Fatal("expected a single workspace")
	}
}

func TestPlanScopeReportsDifferentSavedInputsWithoutConsumingThePlan(t *testing.T) {
	m := sample()
	addPlans(m, tf.Plan, 2)
	one, two := m.snap.Run(1), m.snap.Run(2)
	one.Job.SourceHash, two.Job.SourceHash = "old-digest", "new-digest"
	m.plan([]tf.Job{one.Job, two.Job}, true, true)
	v := render(t, m, 80, 24)
	for _, text := range []string{"2 saved", "saved #1", "#2 used different inputs", "Review plans"} {
		if !strings.Contains(v, text) {
			t.Fatal(text, v)
		}
	}
	if strings.Contains(v, "replan before applying") || strings.Contains(v, "digest") {
		t.Fatal(v)
	}
	press(m, tcell.KeyTab)
	press(m, tcell.KeyEnter)
	if m.dialog.review == nil || m.dialog.review.items[0].id != one.ID || !m.ready(&m.dialog.review.items[0]) {
		t.Fatal("historical differences must not invalidate or replace the plan")
	}
}

func TestCandidateStillRequiresRootConfirmation(t *testing.T) {
	m := sample()
	m.snap.Catalog.Projects[0].Candidate = true
	j := tf.Job{Target: m.snap.Workspaces[m.root][0], Action: tf.Plan}
	m.plan([]tf.Job{j}, false, false)
	if m.dialog == nil || !strings.Contains(m.dialog.body, "Confirm each candidate") {
		t.Fatal("unmarked workspace skipped root confirmation")
	}
	other := j
	other.Target.Root = m.snap.Catalog.Projects[1].Path
	second := j
	second.Target = m.snap.Workspaces[m.root][1]
	m.dialog = nil
	m.plan([]tf.Job{other, j, second}, true, true)
	if v := render(t, m, 100, 30); strings.Count(v, "confirm local root") != 1 || !strings.Contains(v, "Confirm each candidate") {
		t.Fatal("missing or repeated candidate warning for the second root", v)
	}
}

package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/tedilabs/terrafin/internal/core"
	d "github.com/tedilabs/terrafin/internal/daemon"
	tf "github.com/tedilabs/terrafin/internal/terraform"
)

func parallelSample() *model {
	m := sample()
	m.now = time.Date(2026, 12, 19, 15, 4, 12, 0, time.Local)
	at := func(sec int) time.Time { return m.now.Add(time.Duration(sec-12) * time.Second) }
	m.view = runs
	for i, status := range []core.Status{core.Pending, core.Running, core.Running, core.Queued, core.Clean} {
		j := tf.Job{Target: m.snap.Workspaces[m.root][i%4], Action: tf.Plan}
		r := core.Run{ID: i + 1, Group: 1, Job: j, Action: tf.Plan, Status: status, Submitted: at(0), Started: at(0)}
		switch i {
		case 0:
			r.Ended = at(4)
		case 2:
			r.Started = at(4)
		case 3:
			r.Started = time.Time{}
		case 4:
			r.Group = 5
			r.Ended = at(2)
		}
		m.snap.Runs = append(m.snap.Runs, r)
	}
	m.cursor[runs] = "2"
	return m
}

func TestRunTimelineScopeSelectionAndLogs(t *testing.T) {
	m := parallelSample()
	m.readLog()
	m.events = []core.Event{{Time: m.now, Line: "same live stream"}}
	if v := render(t, m, 80, 24); !strings.Contains(v, "t Timeline") || strings.Contains(v, "━ execute") {
		t.Fatal(v)
	}
	typeText(m, "t")
	view := render(t, m, 80, 24)
	for _, want := range []string{"Timeline", "G1", "2 running", "1 queued", "· wait", "━ execute", "prod", "same live stream", "t Table", "12s", "Log  #2"} {
		if !strings.Contains(view, want) {
			t.Fatalf("missing %q\n%s", want, view)
		}
	}
	if strings.Contains(view, "#5") || len(m.runRows()) != 4 || m.runRows()[0].ID != 1 || m.cursor[runs] != "2" {
		t.Fatal(view)
	}
	if !m.timeline || m.runGroup != 1 {
		t.Fatal("missing timeline position")
	}
	typeText(m, "j")
	if m.cursor[runs] != "3" || m.logID != "3" {
		t.Fatal("lane navigation did not follow log")
	}
	typeText(m, "]")
	if current, ok := m.current(false); !ok || current.id != "5" || len(m.runRows()) != 1 {
		t.Fatal("next group")
	}
	typeText(m, "[")
	if len(m.runRows()) != 4 || m.runGroup != 1 {
		t.Fatal("previous group")
	}
	typeText(m, "*")
	if len(m.runRows()) != 5 || m.runGroup != 0 {
		t.Fatal("all groups")
	}
	typeText(m, "/prod")
	press(m, tcell.KeyEnter)
	if current, _ := m.current(false); current.id != "3" {
		t.Fatal("filter did not select prod")
	}
	typeText(m, "t")
	if m.timeline || m.filter != "prod" || len(m.runRows()) != 1 || m.logID != "3" {
		t.Fatal("toggle lost filter or selected log")
	}
	typeText(m, "t")
	press(m, tcell.KeyEsc)
	if !m.timeline || m.filter != "" {
		t.Fatal("escape did not clear filter first")
	}
	press(m, tcell.KeyEsc)
	if m.timeline || m.view != runs {
		t.Fatal("escape did not restore table")
	}
}

func TestTimelineUsesOneScaleAndFreezesReview(t *testing.T) {
	m := parallelSample()
	typeText(m, "t")
	rows := m.runRows()
	axis := timeAxis(rows, m.now)
	if axis.span != 12*time.Second {
		t.Fatal(axis)
	}
	for i, want := range [][3]int{{0, 0, 4}, {0, 0, 12}, {0, 4, 12}, {0, 12, 12}} {
		a, b, c := axis.cells(rows[i], 12)
		if [3]int{a, b, c} != want {
			t.Errorf("run %d expected %v got %d %d %d", i+1, want, a, b, c)
		}
	}
	m.now = m.now.Add(time.Hour)
	frozen := timeAxis(rows[:1], m.now)
	if frozen.span != 4*time.Second {
		t.Fatal("review stretched across idle time", frozen)
	}
	r := *rows[0]
	r.Started = r.Submitted.Add(time.Millisecond)
	r.Ended = r.Started.Add(time.Millisecond)
	_, b, c := axis.cells(&r, 12)
	if c-b < 1 {
		t.Fatal("short run invisible")
	}
	r.Started = time.Time{}
	r.Status = core.Canceled
	_, b, c = axis.cells(&r, 12)
	if b != c {
		t.Fatal("canceled queue rendered as executing")
	}
}

func TestTimelineWidthsInMonochrome(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	m := parallelSample()

	typeText(m, "t")
	for _, pair := range [][2]int{{38, 9}, {50, 14}, {72, 18}, {80, 24}, {118, 30}, {164, 44}} {
		w, h := pair[0], pair[1]
		v := render(t, m, w, h)
		if !strings.Contains(v, "dev") || h >= 12 && !strings.Contains(v, "━") || strings.Contains(v, "1 Explorer ─") {
			t.Fatal(v)
		}
		for _, line := range strings.Split(v, "\n") {
			if width(line) > w {
				t.Fatal(line)
			}
		}
	}
	typeText(m, "1")
	if v := render(t, m, 120, 33); !strings.Contains(v, "1 Explorer") || strings.Contains(v, "━ execute") {
		t.Fatal(v)
	}
	typeText(m, "2t")
	if !strings.Contains(render(t, m, 120, 33), "1 Explorer") {
		t.Fatal("explorer not restored")
	}
}

func TestTimelineShowsVisibleRangeForLongGroups(t *testing.T) {
	m := parallelSample()
	for id := 6; id <= 14; id++ {
		r := m.snap.Runs[1]
		r.ID = id
		m.snap.Runs = append(m.snap.Runs, r)
	}
	typeText(m, "t")
	if v := render(t, m, 80, 24); !strings.Contains(v, "1–9 of 13") {
		t.Fatal(v)
	}
	press(m, tcell.KeyEnd)
	if v := render(t, m, 80, 24); !strings.Contains(v, "5–13 of 13") {
		t.Fatal(v)
	}
	if v := render(t, m, 118, 40); strings.Contains(v, " of 13") {
		t.Fatal(v)
	}
}

func TestTimelineEdgesAndGroupColumns(t *testing.T) {
	m := parallelSample()
	m.snap.Runs[3].Job.Target.Workspace = "test-green"
	typeText(m, "t")
	v := render(t, m, 80, 24)
	for _, label := range []string{"WORKSPACE", "test-green", "WAIT", "EXEC", "1 review", "Peak 2", "5 runs"} {
		if !strings.Contains(v, label) {
			t.Fatalf("no %q\n%s", label, v)
		}
	}
	if strings.Contains(v, "ACTION") {
		t.Fatal("repeated group action")
	}
	typeText(m, "*/default")
	press(m, tcell.KeyEnter)
	for i, key := range []tcell.Key{tcell.KeyHome, tcell.KeyEnd} {
		press(m, key)
		id, log := m.cursor[runs], m.logID
		typeText(m, []string{"[", "]"}[i])
		if m.runGroup != 0 || m.cursor[runs] != id || m.logID != log || len(m.runRows()) != 2 || m.filter != "default" {
			t.Fatal("changed scope at group boundary")
		}
	}
	press(m, tcell.KeyEsc)
	m.snap.Runs[4].Job.Target.Root = "/infra/서울"
	m.snap.Runs[4].Action = tf.Apply
	m.snap.Runs[4].Status = core.Failed
	m.setSnapshot(m.snap)
	v = render(t, m, 116, 26)
	for _, label := range []string{"ACTION", "TARGET", "서울/default", "network/dev", "1 failed"} {
		if !strings.Contains(v, label) {
			t.Fatalf("no %q\n%s", label, v)
		}
	}
}

func TestTimelineFollowsWorkspaceBetweenPlanAndApply(t *testing.T) {
	m := parallelSample()
	s := &m.snap
	s.Runs[4].Action = tf.Apply
	s.Runs = append(s.Runs, core.Run{
		ID: 6, Group: 5, Action: tf.Apply, Parent: 3,
		Job: s.Runs[2].Job, Status: core.Succeeded,
	})
	m.cursor[runs] = "3"
	typeText(m, "t]")
	if m.cursor[runs] != "6" || m.logID != "6" {
		t.Fatal("next group lost prod")
	}
	typeText(m, "[")
	if m.cursor[runs] != "3" || m.logID != "3" {
		t.Fatal("previous group lost prod")
	}
}

func TestTimelineShowsScopeForReviewAndDiscard(t *testing.T) {
	m := parallelSample()
	typeText(m, "tg")
	if v := render(t, m, 80, 24); !strings.Contains(v, "a Review G1") || !strings.Contains(v, "c Discard #1") {
		t.Fatal(v)
	}
}

func TestRetryLinksSurviveFiltersAndGroups(t *testing.T) {
	m := parallelSample()
	s := &m.snap
	s.Run(2).Status = core.Failed
	s.Run(1).Job.SourceHash = "before"
	s.Run(1).Expires = m.now.Add(time.Hour)
	s.Run(5).Job.SourceHash = "after"
	s.Run(5).Job.Target = s.Run(2).Job.Target
	s.Run(5).Parent = 2
	s.Runs = append(s.Runs, core.Run{ID: 6, Group: 6, Action: tf.Apply, Job: s.Run(3).Job, Parent: 3, Commit: true, Status: core.Failed})
	s.Retries, s.Applies = core.RunLinks(s.Runs)
	typeText(m, "t/failed")
	press(m, tcell.KeyEnter)
	if v := render(t, m, 80, 24); !strings.Contains(v, "retry #5 clean") || !strings.Contains(v, "failed") {
		t.Fatal(v)
	}
	typeText(m, "r")
	if m.dialog == nil || !strings.Contains(m.dialog.body, "retry #5 clean") || !strings.Contains(m.dialog.body, "1 pending plan") {
		t.Fatal(m.dialog)
	}
	press(m, tcell.KeyEsc)
	typeText(m, ">")
	if v := render(t, m, 80, 24); !strings.Contains(v, "retry of #2") || m.runGroup != 5 || m.logID != "5" {
		t.Fatal(v)
	}
	typeText(m, "<")
	if m.runGroup != 1 || m.cursor[runs] != "2" {
		t.Fatal("lost original failure")
	}
	typeText(m, "ka")
	if v := render(t, m, 80, 24); !strings.Contains(v, "#5 used different inputs") {
		t.Fatal(v)
	}
	press(m, tcell.KeyEsc)
	typeText(m, "jj")
	if v := render(t, m, 80, 24); strings.Contains(v, "retry #6") {
		t.Fatal("an approval was shown as a retry")
	}
}

func TestLatestRetryAcrossBranches(t *testing.T) {
	m := parallelSample()
	s := &m.snap
	s.Run(2).Parent = 1
	s.Run(3).Parent = 1
	s.Run(4).Parent = 2
	s.Run(5).Parent = 4
	s.Run(5).Unresolved = true
	s.Retries, s.Applies = core.RunLinks(s.Runs)
	m.cursor[runs] = "1"
	if v := render(t, m, 80, 24); !strings.Contains(v, "retry #5 check") {
		t.Fatal(v)
	}
	typeText(m, ">")
	if m.cursor[runs] != "5" {
		t.Fatal("did not follow the newest descendant")
	}
	typeText(m, "<")
	if m.cursor[runs] != "4" {
		t.Fatal("did not follow the immediate parent")
	}
}

func TestTimelineDistinguishesSharedWorkspaceNames(t *testing.T) {
	m := sample()
	m.view = runs
	addPlans(m, tf.Plan, 3)
	m.snap.Catalog.Projects[0].Name = "operations-network-asia"
	for i, kind := range []string{"analytics", "payments"} {
		m.snap.Runs[i].Job.Target.Workspace = "shared-" + kind + "-processing-long-name"
	}
	m.snap.Runs[2].Job.Target.Root = m.snap.Catalog.Projects[1].Path
	typeText(m, "t")
	v := render(t, m, 80, 24)
	if !strings.Contains(v, "analy") || !strings.Contains(v, "payme") {
		t.Fatal(v)
	}
}

func TestRetireStaleCancelConfirmation(t *testing.T) {
	m := parallelSample()
	typeText(m, "t")
	press(m, tcell.KeyEnd)
	typeText(m, "c")
	press(m, tcell.KeyTab)
	if v := render(t, m, 80, 24); !strings.Contains(v, "Remove from queue") || !strings.Contains(v, "queued") {
		t.Fatal(v)
	}
	next := m.snap
	next.Runs = append([]core.Run(nil), next.Runs...)
	next.Run(4).Status = core.Running
	m.setSnapshot(next)
	press(m, tcell.KeyEnter)
	if v := render(t, m, 80, 24); !strings.Contains(v, "Status changed · #4 running") || m.dialog.submit != nil {
		t.Fatal(v)
	}
	press(m, tcell.KeyEsc)
	typeText(m, "c")
	if v := render(t, m, 80, 24); !strings.Contains(v, "running") || !strings.Contains(v, "Interrupt") {
		t.Fatal(v)
	}
	next.Runs = append([]core.Run(nil), next.Runs...)
	next.Run(4).Status = core.Succeeded
	m.setSnapshot(next)
	if v := render(t, m, 80, 24); !strings.Contains(v, "Status changed · #4 succeeded") || m.dialog.submit != nil {
		t.Fatal(v)
	}
}

func TestTimelineCancelUsesSelectedLane(t *testing.T) {
	m := parallelSample()
	typeText(m, "tj")
	if v := render(t, m, 80, 24); !strings.Contains(v, "c Cancel #3") || !strings.Contains(v, "Ctrl+L Workspaces") {
		t.Fatal(v)
	}
	orig := m.send
	canceled := 0
	m.send = func(req d.Request, reply func(d.Response, error)) {
		if req.Op == d.Cancel {
			if req.ExpectedStatus != core.Running {
				t.Fatal("lost confirmation status")
			}
			canceled = req.Run
			reply(d.Response{}, nil)
			return
		}
		orig(req, reply)
	}
	typeText(m, "c")
	if v := render(t, m, 80, 24); !strings.Contains(v, "#3") || !strings.Contains(v, "prod") {
		t.Fatal(v)
	}
	press(m, tcell.KeyTab)
	press(m, tcell.KeyEnter)
	if canceled != 3 {
		t.Fatalf("canceled #%d", canceled)
	}
}

func TestTimelineFitsConcurrentLanesBeforeOpeningLogs(t *testing.T) {
	m := parallelSample()
	for id := 6; id <= 9; id++ {
		r := m.snap.Runs[1]
		r.ID = id
		m.snap.Runs = append(m.snap.Runs, r)
	}
	typeText(m, "t")
	press(m, tcell.KeyEnd)
	for _, h := range []int{17, 18, 19, 20, 21, 22, 23, 24} {
		v := render(t, m, 72, h)
		if m.page < 6 || m.page < 8 && !strings.Contains(v, "of 8") || !strings.Contains(v, "#9") {
			t.Fatalf("height %d gave %d lanes\n%s", h, m.page, v)
		}
	}
	render(t, m, 72, 18)
	typeText(m, "3")
	if v := render(t, m, 72, 18); !strings.Contains(v, "Log  #9") {
		t.Fatal(v)
	}
}

func TestCompactTimelineIdentifiesSelectedActionAndTarget(t *testing.T) {
	m := parallelSample()
	r := m.snap.Run(5)
	r.Commit, r.Action, r.Parent = true, tf.Apply, 1
	r.Job.Target.Workspace = "pre-production-eu-north"
	m.cursor[runs] = "5"
	typeText(m, "t*")
	for _, w := range []int{38, 48, 54, 72} {
		got := render(t, m, w, 14)
		if !strings.Contains(got, "#5 G5 apply") {
			t.Fatal(got)
		}
	}
	if got := render(t, m, 38, 9); !strings.Contains(got, "#5 G5 apply") {
		t.Fatal(got)
	}
	typeText(m, "3")
	for _, w := range []int{38, 48} {
		got := render(t, m, w, 9)
		if !strings.Contains(got, "#5") || !strings.Contains(got, "north") {
			t.Fatal(got)
		}
	}
	r.Job.Target.Workspace = "prod"
	m.setSnapshot(m.snap)
	if got := render(t, m, 48, 18); !strings.Contains(got, "network/prod") {
		t.Fatal(got)
	}
}

func TestReviewShortcutCountsOnlyVisibleGroup(t *testing.T) {
	m := parallelSample()
	m.cursor[runs] = "5"
	typeText(m, "t")
	if v := render(t, m, 120, 24); strings.Contains(v, "8 Reviews") {
		t.Fatal("a different group's review was offered")
	}
	typeText(m, "*")
	if v := render(t, m, 120, 24); !strings.Contains(v, "8 Reviews (1)") {
		t.Fatal(v)
	}
	typeText(m, "8")
	if rows := m.runRows(); len(rows) != 1 || rows[0].ID != 1 {
		t.Fatal("count disagrees with review filter")
	}
}

func TestTimelineNeverCutsAStatusCountInHalf(t *testing.T) {
	m := parallelSample()
	typeText(m, "t")
	for _, w := range []int{38, 41, 48, 53, 62, 66, 73} {
		v := render(t, m, w, 14)
		for _, line := range strings.Split(v, "\n") {
			if strings.Contains(line, "Peak") && (strings.Contains(line, "…") || !strings.Contains(line, "2 run")) {
				t.Fatal(line)
			}
		}
	}
}

func TestReplanAndFollowReviewedRetry(t *testing.T) {
	m := parallelSample()
	m.view = runs
	s := m.snap
	j := s.Run(2).Job
	s.Runs = []core.Run{
		{ID: 16, Group: 9, Action: tf.Apply, Job: j, Status: core.Canceled, Parent: 8, Commit: true},
		{ID: 17, Group: 17, Action: tf.Plan, Job: j, Status: core.Used, Parent: 16},
		{ID: 18, Group: 18, Action: tf.Apply, Job: j, Status: core.Succeeded, Commit: true, Parent: 17},
	}
	s.Retries = map[int]int{16: 17}
	m.setSnapshot(s)
	m.cursor[runs] = "16"
	typeText(m, "t/dev")
	press(m, tcell.KeyEnter)
	typeText(m, "r")
	v := render(t, m, 80, 24)
	for _, want := range []string{"#16  apply", "canceled", "Replan", "New plan", "apply #18 succeeded"} {
		if !strings.Contains(v, want) {
			t.Fatal(want, v)
		}
	}
	press(m, tcell.KeyEsc)
	for _, step := range []struct{ key, id string }{{">", "17"}, {">", "18"}, {"<", "17"}, {"<", "16"}} {
		typeText(m, step.key)
		if m.cursor[runs] != step.id || m.filter != "dev" {
			t.Fatal(step, m.cursor[runs], m.filter)
		}
	}
	typeText(m, "r")
	original := m.send
	m.send = func(req d.Request, reply func(d.Response, error)) {
		if req.Op == d.Submit {
			if req.Batch.Retry != 16 || len(req.Batch.Jobs) != 1 || req.Batch.Jobs[0].Action != tf.Plan {
				t.Fatal(req)
			}
			s.Runs = append(s.Runs, core.Run{ID: 19, Group: 19, Action: tf.Plan, Job: j, Status: core.Queued, Parent: 16})
			s.Retries = map[int]int{16: 19}
			m.snap = s
			reply(d.Response{IDs: []int{19}}, nil)
			return
		}
		original(req, reply)
	}
	press(m, tcell.KeyTab)
	press(m, tcell.KeyEnter)
	if m.filter != "dev" || m.cursor[runs] != "19" {
		t.Fatal("lost compatible query")
	}
	typeText(m, "<r")
	if m.dialog != nil || m.cursor[runs] != "19" {
		t.Fatal("offered another retry instead of following queued attempt")
	}
}

func TestRetryInFailedGroupIsReadOnly(t *testing.T) {
	m := sample()
	addPlans(m, tf.Plan, 2)
	m.view = runs
	m.cursor[runs] = "1"
	r := m.snap.Run(1)
	r.Status, r.Result = core.Failed, "invalid input variable value"
	retry := *m.snap.Run(2)
	retry.ID, retry.Group, retry.Parent, retry.Job = 3, 3, 1, r.Job
	m.snap.Runs = append(m.snap.Runs, retry)
	m.snap.Retries = map[int]int{1: 3}
	original := m.send
	m.send = func(req d.Request, reply func(d.Response, error)) {
		if req.Op == d.Inspect {
			reply(d.Response{Details: core.Details{Body: "corrected plan"}}, nil)
			return
		}
		original(req, reply)
	}
	typeText(m, "t9")
	if v := render(t, m, 48, 14); !strings.Contains(v, "> #3 review") {
		t.Fatal(v)
	}
	typeText(m, "3")
	if v := render(t, m, 48, 14); !strings.Contains(v, "retry #3 review") {
		t.Fatal(v)
	}
	press(m, tcell.KeyEsc)
	typeText(m, "ag")
	v := render(t, m, 80, 24)
	for _, want := range []string{"invalid input variable value", "retry #3 review", "> Inspect"} {
		if !strings.Contains(v, want) {
			t.Fatal(want, v)
		}
	}
	p := m.dialog
	typeText(m, ">")
	if v := render(t, m, 80, 24); !strings.Contains(v, "corrected plan") || strings.Contains(v, "Space Include") {
		t.Fatal(v)
	}
	typeText(m, " ")
	press(m, tcell.KeyEsc)
	if m.dialog != p || len(p.review.items) != 2 || p.review.cursor != 0 {
		t.Fatal("changed comparison")
	}
	press(m, tcell.KeyEsc)
	typeText(m, ">")
	if m.cursor[runs] != "3" || m.filters.Issues || !strings.Contains(m.banner, "ISSUES") {
		t.Fatal(m.banner)
	}
}

func TestRetryDetectsAlreadyReloadedWorkspace(t *testing.T) {
	m := parallelSample()
	m.snap.Run(2).Status = core.Failed
	m.snap.Workspaces[m.root][1].VarFile = "dev.tfvars"
	m.send = func(req d.Request, _ func(d.Response, error)) {
		if req.Op != d.Load && req.Op != d.Snapshot {
			t.Fatal(req)
		}
	}
	if v := render(t, m, 94, 24); !strings.Contains(v, "Reload inputs") || strings.Contains(v, "r Retry") {
		t.Fatal(v)
	}
	typeText(m, "r")
	if m.view != workspaces || m.dialog != nil || m.cursor[workspaces] != "dev" {
		t.Fatal("stale target offered for retry")
	}
}

func TestTimelineIdentifiesConcurrentGroupsAndWorkspacePrefixes(t *testing.T) {
	m := parallelSample()
	for i, prefix := range []string{"dev", "prod", "stage"} {
		m.snap.Runs[i].Job.Target.Workspace = prefix + "-platform-private-network-management-ap-northeast-2-blue"
	}
	typeText(m, "t")
	for _, w := range []int{64, 80, 156} {
		v := render(t, m, w, 24)
		for _, name := range []string{"#1 dev", "#2 prod", "#3 stage"} {
			if !strings.Contains(strings.Join(strings.Fields(v), " "), name) || strings.Contains(v, "GROUP") {
				t.Errorf("single group at %d lacks %s or repeats its group\n%s", w, name, v)
				break
			}
		}
	}
	m.snap.Run(5).Action = tf.Apply
	m.setSnapshot(m.snap)
	typeText(m, "*")
	for _, w := range []int{76, 80, 156} {
		v := render(t, m, w, 24)
		if w < 80 {
			if !strings.Contains(v, "#2 G1 plan") {
				t.Errorf("missing selected group at %d\n%s", w, v)
			}
			continue
		}
		text := strings.Join(strings.Fields(v), " ")
		for _, want := range []string{"RUN GROUP WORKSPACE ACTION STATUS", "#2 G1 prod", "#5 G5 default apply", "EXEC", "Peak 3"} {
			if !strings.Contains(text, want) {
				t.Errorf("missing %s at %d\n%s", want, w, v)
				break
			}
		}
	}
}

func TestNarrowTimelineDistinguishesSimilarFirstWords(t *testing.T) {
	m := parallelSample()
	for i, name := range []string{"prod", "prodcanary", "production"} {
		m.snap.Runs[i].Job.Target.Workspace = name + "-private-network-ap-northeast-2-blue"
	}
	typeText(m, "t")
	v := strings.Join(strings.Fields(render(t, m, 56, 16)), " ")
	for _, want := range []string{"#1 prod-", "#2 prodcanary", "#3 production"} {
		if !strings.Contains(v, want) {
			t.Fatalf("missing %s in %s", want, v)
		}
	}
}

func TestTimelineKeepsOpenGroupOutcomesWhenActiveRunsFinish(t *testing.T) {
	m := parallelSample()
	for i := range m.snap.Runs {
		r := &m.snap.Runs[i]
		r.Action, r.Commit = tf.Apply, true
	}
	r := m.snap.Run(1)
	r.Status, r.Ended = core.Failed, m.now
	m.snap.Run(5).Status = core.Failed
	typeText(m, "t7")
	v := render(t, m, 80, 24)
	if !strings.Contains(v, "1 failed · 2 running · 1 queued") || !strings.Contains(v, "Peak 3") || len(m.runRows()) != 3 {
		t.Errorf("missing group outcomes during execution\n%s", v)
	}

	m.snap.Run(4).Started = m.now
	m.now = m.now.Add(time.Second)
	for id := 2; id <= 4; id++ {
		r := m.snap.Run(id)
		r.Status, r.Ended = core.Succeeded, m.now
	}
	m.setSnapshot(m.snap)
	for _, w := range []int{56, 80} {
		v = render(t, m, w, 16)
		for _, want := range []string{"G1 · network · apply", "No matches in G1", "1 failed · 3 succeeded", "Peak 3", "0 Reset"} {
			if !strings.Contains(v, want) {
				t.Errorf("missing %q after execution\n%s", want, v)
				break
			}
		}
	}
	if v = render(t, m, 38, 16); !strings.Contains(v, "1 failed · 3 succeeded") || !strings.Contains(v, "Peak 3") {
		t.Fatal("the empty timeline has room for both outcomes", v)
	}
	if _, ok := m.current(false); ok || len(m.runRows()) != 0 {
		t.Fatal("a hidden job became actionable")
	}
	typeText(m, "0")
	if len(m.runRows()) != 4 || m.runGroup != 1 {
		t.Fatal("reset lost group scope")
	}
}

func TestEmptyTimelineFindsOtherOpenGroups(t *testing.T) {
	m := parallelSample()
	// The only archived failure is outside the two matching open groups.
	for _, id := range []int{6, 7, 8} {
		m.snap.Runs = append(m.snap.Runs, core.Run{ID: id, Group: id, Status: core.Failed, Action: tf.Apply, Job: m.snap.Run(2).Job, Ended: m.now})
	}
	m.snap.Run(8).Archived = m.now
	m.keybindings = readBindings(t, `keybindings:
  previous-group: Ctrl+O
  next-group: Ctrl+N
`)
	typeText(m, "t9")
	v := render(t, m, 56, 16)
	if !strings.Contains(v, "2 runs in 2 other groups") || !strings.Contains(v, "Ctrl+O Ctrl+N") || strings.Contains(v, "1 failed") {
		t.Fatal(v)
	}
	press(m, tcell.KeyCtrlN)
	if m.runGroup != 6 || !m.filters.Issues || len(m.runRows()) != 1 {
		t.Fatal("next group lost the filter or selected an archived run")
	}
	typeText(m, "0*7")
	v = render(t, m, 80, 24)
	summary, _, _ := strings.Cut(v, "Peak")
	if !strings.Contains(v, "Peak 2") || strings.Contains(summary, "1 review") {
		t.Fatal("all groups included filtered runs", v)
	}
}

func TestTimelineTotalsRespectArchivePagesAndExpiringMatches(t *testing.T) {
	m := parallelSample()
	m.snap.Run(1).Archived = m.now
	m.snap.Run(5).Status = core.Failed
	m.filters.Window = 15 * time.Minute
	typeText(m, "t9")
	v := render(t, m, 80, 24)
	if !strings.Contains(v, "1 run in 1 other group") || len(m.runList.summary) != 3 {
		t.Fatal("OPEN should exclude archived peers", v)
	}
	m.now = m.snap.Run(5).Ended.Add(m.filters.Window)
	v = render(t, m, 80, 24)
	if strings.Contains(v, "other group") || !m.runList.nextChange.IsZero() {
		t.Fatal("expired matches should not offer a jump", v)
	}
	m.snap.MoreArchives = true
	typeText(m, "047")
	if len(m.runRows()) != 3 || len(m.runList.summary) != 3 {
		t.Fatal("a partial archive page should only summarize matching rows")
	}
}

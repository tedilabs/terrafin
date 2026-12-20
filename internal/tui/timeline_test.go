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
		j := tf.Job{Target: m.snap.Session.Workspaces[m.root][i%4], Action: tf.Plan}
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
		m.snap.Session.Runs = append(m.snap.Session.Runs, r)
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
	if strings.Contains(view, "#5") || len(m.rows(false)) != 4 || m.rows(false)[0].id != "1" || m.cursor[runs] != "2" {
		t.Fatal(view)
	}
	if !m.navigation().Timeline || m.navigation().RunGroup != 1 {
		t.Fatal("missing timeline position")
	}
	typeText(m, "j")
	if m.cursor[runs] != "3" || m.logID != m.snap.Session.ID+"/3" {
		t.Fatal("lane navigation did not follow log")
	}
	typeText(m, "]")
	if current, ok := m.current(false); !ok || current.id != "5" || len(m.rows(false)) != 1 {
		t.Fatal("next group")
	}
	typeText(m, "[")
	if len(m.rows(false)) != 4 || m.runGroup != 1 {
		t.Fatal("previous group")
	}
	typeText(m, "*")
	if len(m.rows(false)) != 5 || m.runGroup != 0 {
		t.Fatal("all groups")
	}
	typeText(m, "/prod")
	press(m, tcell.KeyEnter)
	if current, _ := m.current(false); current.id != "3" {
		t.Fatal("filter did not select prod")
	}
	typeText(m, "t")
	if m.timeline || m.filter != "prod" || len(m.rows(false)) != 1 || m.logID != m.snap.Session.ID+"/3" {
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
	rows := m.rows(false)
	axis := timeAxis(rows, m.now)
	if axis.span != 12*time.Second {
		t.Fatal(axis)
	}
	for i, want := range [][3]int{{0, 0, 4}, {0, 0, 12}, {0, 4, 12}, {0, 12, 12}} {
		a, b, c := axis.cells(rows[i].run, 12)
		if [3]int{a, b, c} != want {
			t.Errorf("run %d expected %v got %d %d %d", i+1, want, a, b, c)
		}
	}
	m.now = m.now.Add(time.Hour)
	frozen := timeAxis(rows[:1], m.now)
	if frozen.span != 4*time.Second {
		t.Fatal("review stretched across idle time", frozen)
	}
	r := *rows[0].run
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

func TestTimelineWidthsAndReadOnly(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	m := parallelSample()
	m.snap.ReadOnly = true
	typeText(m, "t")
	for _, pair := range [][2]int{{38, 9}, {50, 14}, {72, 18}, {80, 24}, {118, 30}, {164, 44}} {
		w, h := pair[0], pair[1]
		v := render(t, m, w, h)
		if !strings.Contains(v, "dev") || !strings.Contains(v, "━") || strings.Contains(v, "1 Explorer ─") || strings.Contains(v, "c Cancel") {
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
		r := m.snap.Session.Runs[1]
		r.ID = id
		m.snap.Session.Runs = append(m.snap.Session.Runs, r)
	}
	typeText(m, "t")
	if v := render(t, m, 80, 24); !strings.Contains(v, "1–10 of 13") {
		t.Fatal(v)
	}
	typeText(m, "G")
	if v := render(t, m, 80, 24); !strings.Contains(v, "4–13 of 13") {
		t.Fatal(v)
	}
	if v := render(t, m, 118, 40); strings.Contains(v, " of 13") {
		t.Fatal(v)
	}
}

func TestTimelineEdgesAndGroupColumns(t *testing.T) {
	m := parallelSample()
	m.snap.Session.Runs[3].Job.Target.Workspace = "test-green"
	typeText(m, "t")
	v := render(t, m, 80, 24)
	for _, label := range []string{"WORKSPACE", "test-green", "WAIT", "EXEC", "1 review", "Peak 2", "Session · 5 runs"} {
		if !strings.Contains(v, label) {
			t.Fatalf("no %q\n%s", label, v)
		}
	}
	if strings.Contains(v, "ACTION") {
		t.Fatal("repeated group action")
	}
	typeText(m, "*/default")
	press(m, tcell.KeyEnter)
	for _, pair := range [][2]string{{"g", "["}, {"G", "]"}} {
		typeText(m, pair[0])
		id, log := m.cursor[runs], m.logID
		typeText(m, pair[1])
		if m.runGroup != 0 || m.cursor[runs] != id || m.logID != log || len(m.rows(false)) != 2 || m.filter != "default" {
			t.Fatal("changed scope at group boundary")
		}
	}
	press(m, tcell.KeyEsc)
	m.snap.Session.Runs[4].Job.Target.Root = "/infra/서울"
	m.snap.Session.Runs[4].Action = tf.Apply
	m.snap.Session.Runs[4].Status = core.Failed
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
	s := &m.snap.Session
	s.Runs[4].Action = tf.Apply
	s.Runs = append(s.Runs, core.Run{
		ID: 6, Group: 5, Action: tf.Apply, Parent: 3,
		Job: s.Runs[2].Job, Status: core.Succeeded,
	})
	m.cursor[runs] = "3"
	typeText(m, "t]")
	if m.cursor[runs] != "6" || m.logID != s.ID+"/6" {
		t.Fatal("next group lost prod")
	}
	typeText(m, "[")
	if m.cursor[runs] != "3" || m.logID != s.ID+"/3" {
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
	s := &m.snap.Session
	s.Run(2).Status = core.Failed
	s.Run(1).Job.SourceHash = "before"
	s.Run(1).Expires = m.now.Add(time.Hour)
	s.Run(5).Job.SourceHash = "after"
	s.Run(5).Job.Target = s.Run(2).Job.Target
	s.Run(5).Parent = 2
	s.Runs = append(s.Runs, core.Run{ID: 6, Group: 6, Action: tf.Apply, Job: s.Run(3).Job, Parent: 3, Commit: true, Status: core.Failed})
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
	if v := render(t, m, 80, 24); !strings.Contains(v, "retry of #2") || m.runGroup != 5 || !strings.HasSuffix(m.logID, "/5") {
		t.Fatal(v)
	}
	typeText(m, "<")
	if m.runGroup != 1 || m.cursor[runs] != "2" {
		t.Fatal("lost original failure")
	}
	typeText(m, "ka")
	if v := render(t, m, 80, 24); !strings.Contains(v, "Project inputs differ from #5") {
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
	s := &m.snap.Session
	s.Run(2).Parent = 1
	s.Run(3).Parent = 1
	s.Run(4).Parent = 2
	s.Run(5).Parent = 4
	s.Run(5).Unresolved = true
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
	m.snap.Session.Catalog.Projects[0].Name = "operations-network-asia"
	for i, kind := range []string{"analytics", "payments"} {
		m.snap.Session.Runs[i].Job.Target.Workspace = "shared-" + kind + "-processing-long-name"
	}
	m.snap.Session.Runs[2].Job.Target.Root = m.snap.Session.Catalog.Projects[1].Path
	typeText(m, "t")
	v := render(t, m, 80, 24)
	if !strings.Contains(v, "analy") || !strings.Contains(v, "payme") {
		t.Fatal(v)
	}
}

func TestRetireStaleCancelConfirmation(t *testing.T) {
	m := parallelSample()
	typeText(m, "tGc")
	press(m, tcell.KeyTab)
	if v := render(t, m, 80, 24); !strings.Contains(v, "Remove from queue") || !strings.Contains(v, "queued") {
		t.Fatal(v)
	}
	next := m.snap
	next.Session.Runs = append([]core.Run(nil), next.Session.Runs...)
	next.Session.Run(4).Status = core.Running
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
	next.Session.Runs = append([]core.Run(nil), next.Session.Runs...)
	next.Session.Run(4).Status = core.Succeeded
	m.setSnapshot(next)
	if v := render(t, m, 80, 24); !strings.Contains(v, "Status changed · #4 succeeded") || m.dialog.submit != nil {
		t.Fatal(v)
	}
}

func TestTimelineCancelUsesSelectedLane(t *testing.T) {
	m := parallelSample()
	typeText(m, "tj")
	if v := render(t, m, 80, 24); !strings.Contains(v, "c Cancel #3") || !strings.Contains(v, "Ctrl+W Workspaces") {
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

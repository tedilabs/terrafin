package tui

import (
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/tedilabs/terrafin/internal/core"
	d "github.com/tedilabs/terrafin/internal/daemon"
	tf "github.com/tedilabs/terrafin/internal/terraform"
)

func TestMixedReviewKeepsPendingSelection(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	m := sample()
	file := "production-west-europe-search-long-name-01.tfvars"
	m.snap.Workspaces[m.root][1].VarFile = file
	addPlans(m, tf.Plan, 4)
	m.snap.Runs[0].Status = core.Clean
	m.snap.Runs[2].Status = core.Failed
	m.view = runs
	m.cursor[runs] = "1"
	typeText(m, "a")
	p := m.dialog
	v := render(t, m, 120, 25)
	if p.review.cursor != 1 || strings.Contains(v, "[ ] #1") || strings.Contains(v, "[ ] #3") || !strings.Contains(v, "state change") || !strings.Contains(v, "01.tfvars") {
		t.Fatal(v)
	}
	typeText(m, "]")
	if p.review.cursor != 3 {
		t.Fatal("did not skip a failed plan")
	}
	typeText(m, "[")
	p.review.items[1].seen = true
	typeText(m, " ")
	press(m, tcell.KeyTab)
	v = render(t, m, 80, 24)
	for _, text := range []string{file, "state change", "› [ Apply 1 ]", "Esc Back"} {
		if !strings.Contains(v, text) {
			t.Fatal(v)
		}
	}
	press(m, tcell.KeyEsc)
	if m.dialog != p || p.focused || p.review.cursor != 1 || !p.review.items[1].included {
		t.Fatal("back lost the comparison")
	}
	press(m, tcell.KeyEsc)
	if m.dialog != nil {
		t.Fatal("second Escape should close comparison")
	}
}

func TestReviewKeepsTheTargetBesideItsTable(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	m := sample()
	m.snap.Workspaces[m.root][3].VarFile = "stage.tfvars"
	addPlans(m, tf.Plan, 4)
	m.snap.Runs[3].Counts = tf.Counts{Add: 1, Remove: 2, Forget: 3}
	m.view = runs
	typeText(m, "a")
	press(m, tcell.KeyEnd)
	item := &m.dialog.review.items[3]
	item.seen, item.included = true, true
	for _, size := range [][2]int{{48, 14}, {80, 24}, {124, 40}} {
		v := render(t, m, size[0], size[1])
		for _, want := range []string{"network/stage", "stage.tfvars", "This plan", "Selection (1)", "Destroy 2", "Forget 3", "Space Exclude", "Tab Review", "1h0m0s"} {
			if !strings.Contains(v, want) {
				t.Fatalf("missing %q at %v\n%s", want, size, v)
			}
		}
		row, detail := -1, -1
		for i, line := range strings.Split(v, "\n") {
			if strings.Contains(line, "[x] #4") {
				row = i
				if !strings.Contains(line, "stage") || strings.Contains(line, "…/stage") {
					t.Fatal(line)
				}
			}
			if strings.Contains(line, "Review  /") && strings.Contains(line, "…") {
				t.Fatal("clipped title")
			}
			if strings.Contains(line, "stage/terraform.tfstate") {
				detail = i
			}
			if width(line) > size[0] {
				t.Fatal(line)
			}
		}
		if row < 0 || detail <= row || detail-row > 4 {
			t.Fatalf("target separated from its plan at %v\n%s", size, v)
		}
	}
	render(t, m, 48, 14)
	press(m, tcell.KeyPgUp)
	if m.dialog.review.cursor == 3 {
		t.Fatal("review did not page")
	}
}

func TestReviewWarnsAboutAnExpiredInclusionBeforeApproval(t *testing.T) {
	m := sample()
	addPlans(m, tf.Plan, 2)
	m.view = runs
	typeText(m, "a")
	for i := range m.dialog.review.items {
		item := &m.dialog.review.items[i]
		item.seen, item.included = true, true
	}
	m.snap.Runs[0].Expires = m.now.Add(-time.Second)
	v := render(t, m, 80, 24)
	if !strings.Contains(v, "Remove unavailable") || strings.Contains(v, "Tab Review") || strings.Contains(v, "-1s") {
		t.Fatal(v)
	}
	press(m, tcell.KeyTab)
	if m.dialog.focused {
		t.Fatal("stale quantities entered final confirmation")
	}
	typeText(m, "g ")
	press(m, tcell.KeyTab)
	if !m.dialog.focused {
		t.Fatal("fresh selection must remain usable")
	}
}

func TestCompactApprovalKeepsBothTargetsAndScrollContext(t *testing.T) {
	m := sample()
	addPlans(m, tf.Plan, 2)
	m.view = runs
	for i, name := range []string{"api", "gateway"} {
		r := &m.snap.Runs[i]
		r.Job.Target.Root = strings.Repeat("/very-long-path", 6) + "/" + name
		r.Job.Target.Workspace = "dev"
		r.Job.Target.Location = r.Job.Target.Root + "/terraform.tfstate.d/dev/terraform.tfstate"
		r.Job.Target.VarFile = "dev.tfvars"
	}
	typeText(m, "a")
	p := m.dialog
	for i := range p.review.items {
		p.review.items[i].seen, p.review.items[i].included = true, true
	}
	press(m, tcell.KeyTab)
	v := render(t, m, 48, 14)
	for _, want := range []string{"#1  api/dev", "#2  gateway/dev", "Apply 2", "Scroll"} {
		if !strings.Contains(v, want) {
			t.Fatalf("missing %s\n%s", want, v)
		}
	}
	press(m, tcell.KeyEnd)
	v = render(t, m, 48, 14)
	if !strings.Contains(v, "#2  gateway/dev") || !strings.Contains(v, "terraform.tfstate") {
		t.Fatal(v)
	}
	v = render(t, m, 124, 32)
	if strings.Contains(v, "q Detach") || strings.Contains(v, "? Help") || strings.Contains(v, "/ Find") {
		t.Fatal(v)
	}
}

func TestChallengeKeepsDestructionVisible(t *testing.T) {
	m := sample()
	addPlans(m, tf.Destroy, 1)
	m.view = runs
	r := &m.snap.Runs[0]
	r.Job.Target.Location = strings.Repeat("long-path/", 20)
	r.Counts.Remove = 2
	typeText(m, "a")
	p := m.dialog
	item := &p.review.items[0]
	item.challenge, item.seen = "apply network/default", true
	m.include(p, item)
	for _, key := range []tcell.Key{tcell.KeyPgUp, tcell.KeyPgDn} {
		press(m, key)
		v := render(t, m, 48, 14)
		if !strings.Contains(v, "Destroy 2 · network/default") || !strings.Contains(v, "Type apply network/default") {
			t.Fatal(v)
		}
	}
}

func TestRejectedBatchRestoresReviewWithInputWarning(t *testing.T) {
	m := sample()
	addPlans(m, tf.Plan, 2)
	m.view = runs
	m.snap.Runs[0].Job.SourceHash = "before"
	m.snap.Runs[1].Job.SourceHash = "after"
	m.cursor[runs] = "2"
	typeText(m, "a")
	p := m.dialog
	for i := range p.review.items {
		p.review.items[i].seen, p.review.items[i].included = true, true
	}
	press(m, tcell.KeyTab)
	for _, w := range []int{48, 96} {
		v := render(t, m, w, 16)
		if !strings.Contains(v, "#1") || !strings.Contains(v, "#2 used different inputs") {
			t.Fatal(v)
		}
	}
	send := m.send
	var attempts int
	m.send = func(req d.Request, reply func(d.Response, error)) {
		if req.Op == d.Approve {
			attempts++
			reply(d.Response{}, errors.New("project inputs changed"))
			return
		}
		send(req, reply)
	}
	press(m, tcell.KeyEnter)
	if m.dialog == nil || !strings.Contains(m.dialog.body, "inputs changed") {
		t.Fatal("missing error")
	}
	press(m, tcell.KeyEsc)
	if m.dialog != p || p.focused || p.review.cursor != 0 || !p.review.items[1].included || attempts != 1 {
		t.Fatal("lost comparison or retried approval")
	}
}

func TestRejectedPlanFocusesOnlyTheAffectedRow(t *testing.T) {
	m := sample()
	addPlans(m, tf.Plan, 3)
	m.view, m.cursor[runs] = runs, "3"
	typeText(m, "a")
	p := m.dialog
	for _, i := range []int{0, 2} {
		item := &p.review.items[i]
		item.seen, item.included = true, true
	}
	send := m.send
	m.send = func(req d.Request, reply func(d.Response, error)) {
		if req.Op == d.Approve {
			reply(d.Response{}, &core.Blocked{ID: 1, Message: "Plan #1 local state changed"})
			return
		}
		send(req, reply)
	}
	press(m, tcell.KeyTab)
	press(m, tcell.KeyEnter)
	if m.dialog == nil || !strings.Contains(m.dialog.body, "#1") || m.dialog.submit != nil {
		t.Fatal("stale approval must return to comparison without jumping to Runs")
	}
	press(m, tcell.KeyEsc)
	if m.dialog != p || p.focused || p.review.cursor != 0 || !p.review.items[0].included {
		t.Fatal("missing checked stale plan")
	}
	typeText(m, " ")
	choices, _, _ := m.choices(p.review)
	if len(choices) != 1 || choices[0].ID != 3 {
		t.Fatal("excluded the wrong plan", choices)
	}
}

func TestFinishedPlanGroupFocusesRequestedAttempt(t *testing.T) {
	m := sample()
	addPlans(m, tf.Plan, 2)
	m.snap.Runs[0].Status = core.Canceled
	m.snap.Runs[1].Status = core.Stale
	m.view = runs
	m.cursor[runs] = "2"
	typeText(m, "a")
	if m.dialog.review.cursor != 1 || strings.Contains(render(t, m, 100, 22), "[ ] Pending") {
		t.Fatal("wrong focus or inactive navigation")
	}
}

func TestSharedPlanWithdrawsStalePromptsAndKeepsKnownOutcomes(t *testing.T) {
	for _, mode := range []string{"used", "canceled", "expired", "changed", "missing"} {
		t.Run(mode, func(t *testing.T) {
			m := sample()
			addPlans(m, tf.Plan, 1)
			m.view = runs
			original := m.send
			m.send = func(req d.Request, reply func(d.Response, error)) {
				if req.Op == d.Inspect {
					reply(d.Response{Details: core.Details{Body: "saved contents", Challenge: "include plan"}}, nil)
					return
				}
				original(req, reply)
			}
			press(m, tcell.KeyEnter)
			if m.dialog == nil || m.dialog.inspect == nil {
				t.Fatal("inspector not open")
			}
			if mode == "canceled" {
				typeText(m, " ")
				if !m.dialog.typing() {
					t.Fatal("missing confirmation")
				}
			}
			next := m.snap
			next.Runs = append([]core.Run(nil), next.Runs...)
			plan := next.Run(1)
			want := mode
			switch mode {
			case "used":
				plan.Status = core.Used
				next.Runs = append(next.Runs, core.Run{ID: 2, Parent: 1, Commit: true, Job: plan.Job, Action: tf.Apply, Status: core.Succeeded})
				want = "Apply #2 · succeeded"
			case "canceled":
				plan.Status = core.Canceled
			case "changed":
				plan.Revision++
				want = "changed"
			case "expired":
				m.now = plan.Expires.Add(time.Second)
			case "missing":
				next.Runs = nil
				want = "unavailable"
			}
			m.setSnapshot(next)
			m.observeState()
			if m.dialog == nil || m.dialog.review == nil || m.dialog.review.items[0].included {
				t.Fatal("stale inspector or challenge still open")
			}
			if mode == "used" || mode == "canceled" {
				next.Runs = nil
				m.setSnapshot(next)
				m.observeState()
			}
			v := render(t, m, 96, 24)
			if !strings.Contains(v, "#1") || !strings.Contains(v, want) || strings.Contains(v, "queued") || strings.Contains(v, "Space Include") || strings.Contains(v, "saved contents") {
				t.Fatal(v)
			}
		})
	}
}

func TestPendingNavigationRemainsVisible(t *testing.T) {
	for _, custom := range []bool{false, true} {
		m := sample()
		m.view, m.cursor[runs] = runs, "2"
		addPlans(m, tf.Plan, 4)
		apply, timeline, targets, graph := "a", "t", "b", "Ctrl+G"
		if custom {
			m.keybindings = customBindings(t)
			apply, timeline, targets, graph = "y", "z", "F5", "F6"
		}
		check := func(w int, want ...string) {
			t.Helper()
			frame := render(t, m, w, w/5+4)
			for _, label := range want {
				if !strings.Contains(frame, label) {
					t.Fatalf("missing %q at %d columns\n%s", label, w, frame)
				}
			}
		}
		for _, w := range []int{60, 80, 124} {
			check(w, apply+" Review", timeline+" Timeline", targets+" Targets", "? Help")
		}
		typeText(m, timeline)
		for _, w := range []int{60, 80, 124} {
			check(w, apply+" Review", timeline+" Table", "[] Group", "* All")
		}
		typeText(m, "?")
		check(60, "matching group", "one group", "run table")
		press(m, tcell.KeyEsc)
		typeText(m, apply)
		p := m.dialog
		item := &p.review.items[p.review.cursor]
		item.seen, item.included = true, true
		for _, w := range []int{60, 80, 124} {
			check(w, "[ ] Pending", "Space Exclude", "Tab Review", "? Help")
		}
		check(80, targets+" Targets")
		typeText(m, "?")
		check(60, "Keys  /  Review", "pending plan", "Space", "Tab", targets, graph)
		typeText(m, " ]")
		press(m, tcell.KeyEnter)
		press(m, tcell.KeyTab)
		if !m.help || m.dialog != p || !item.included || p.focused || p.review.cursor != 1 {
			t.Fatal("help sent input through to review")
		}
		press(m, tcell.KeyEsc)
		typeText(m, "]")
		if m.help || p.review.cursor != 2 || !item.included {
			t.Fatal("lost the checked plan or its neighbor")
		}
		press(m, tcell.KeyTab)
		typeText(m, "?")
		if m.help || !p.focused {
			t.Fatal("approval must stay separate from help")
		}
		m.send = func(req d.Request, _ func(d.Response, error)) {
			t.Fatalf("confirmation sent %s for an unchecked plan", req.Op)
		}
		if custom {
			press(m, tcell.KeyF6)
		} else {
			press(m, tcell.KeyCtrlG)
		}
		if m.graph != nil || m.dialog != p || !p.focused || p.review.cursor != 2 || !item.included {
			t.Fatal("graph shortcut escaped final confirmation")
		}
	}
}

func TestReviewKeepsLongTargetsAndCounts(t *testing.T) {
	m := sample()
	addPlans(m, tf.Plan, 3)
	for i, env := range []string{"dev", "prod", "stage"} {
		r := &m.snap.Runs[i]
		r.Job.Target.Workspace = env + "-platform-private-network-management-ap-northeast-2-blue"
		r.Counts.Add = i + 1
	}
	m.view = runs
	typeText(m, "a")
	for i := range m.dialog.review.items {
		item := &m.dialog.review.items[i]
		item.seen, item.included = true, true
	}
	check := func(w int) {
		t.Helper()
		v := render(t, m, w, 24)
		for i, env := range []string{"dev-", "prod-", "stage-"} {
			id := "#" + strconv.Itoa(i+1) + " "
			_, rest, found := strings.Cut(v, id)
			line, _, _ := strings.Cut(rest, "\n")
			if !found || !strings.Contains(line, env) || !strings.Contains(line, "blue") || !strings.Contains(line, m.snap.Runs[i].Counts.String()) {
				t.Errorf("lost workspace or counts at width %d: %s%s", w, id, line)
			}
		}
	}
	check(80)
	press(m, tcell.KeyTab)
	check(80)
	check(156)
}

func TestReviewDistinguishesSharedProjectNames(t *testing.T) {
	m := sample()
	addPlans(m, tf.Plan, 3)
	for i, color := range []string{"blue", "green", "blue"} {
		r := &m.snap.Runs[i]
		r.Job.Target.Root = "/infra/applications-europe-northern-region-" + color + "/shared-cache"
		r.Job.Target.Workspace = "production-edge-router-primary"
	}
	m.snap.Runs[2].Job.Target.Workspace = "production-edge-router-secondary"
	m.view = runs
	typeText(m, "a")
	v := render(t, m, 56, 16)
	if !strings.Contains(v, "mary") || !strings.Contains(v, "dary") {
		t.Error(v)
	}
	v = render(t, m, 80, 24)
	for _, want := range []string{"blue", "green"} {
		if !strings.Contains(v, want) {
			t.Error(v)
		}
	}
}

func TestReviewDiagnoseKeepsSelection(t *testing.T) {
	m := sample()
	m.keybindings = readBindings(t, "keybindings:\n  run-output: F4\n")
	addPlans(m, tf.Plan, 2)
	m.snap.Runs[1].Status = core.Failed
	m.view = runs
	m.cursor[runs] = "1"
	typeText(m, "a")
	p := m.dialog
	p.review.items[0].seen = true
	typeText(m, " j")
	if v := render(t, m, 80, 24); !strings.Contains(v, "F4 Diagnose") {
		t.Error("no diagnosis shortcut", v)
	}
	m.send = func(req d.Request, reply func(d.Response, error)) {
		switch req.Op {
		case d.Output:
			if req.Run != 2 {
				t.Fatal("wrong failed run", req.Run)
			}
			reply(d.Response{Output: core.Output{Lines: []tf.OutputLine{{Command: "plan", Text: "condition detail"}}}}, nil)
		case d.Events:
			reply(d.Response{}, nil)
		default:
			t.Fatal("unexpected inspection or write", req.Op)
		}
	}
	press(m, tcell.KeyF4)
	if v := render(t, m, 80, 24); !strings.Contains(v, "condition detail") || !strings.Contains(v, "output #2") {
		t.Fatal(v)
	}
	press(m, tcell.KeyEnter)
	press(m, tcell.KeyEsc)
	if m.dialog != p || p.review.cursor != 1 || p.review.items[1].seen || !p.review.items[0].seen || !p.review.items[0].included || m.cursor[runs] != "1" {
		t.Fatal("diagnosis changed the comparison or selection")
	}
	press(m, tcell.KeyTab)
	press(m, tcell.KeyF4)
	if m.output != nil || !p.focused {
		t.Fatal("confirmation let another command through")
	}
}

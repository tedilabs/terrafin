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

func TestUnlockIsExplicitSingleTargetAndTimeLimited(t *testing.T) {
	m := sample()
	command(m, "unlock")
	if m.dialog != nil {
		t.Fatal("local unlock")
	}
	for i := range m.snap.Workspaces[m.root] {
		target := &m.snap.Workspaces[m.root][i]
		target.Backend = "s3"
		target.Location = "s3://example/env:/" + target.Workspace + "/network"
	}
	typeText(m, " j ")
	command(m, "unlock")
	if m.dialog != nil {
		t.Fatal("bulk unlock")
	}
	press(m, tcell.KeyEsc)
	command(m, "unlock")
	if m.dialog == nil || !m.dialog.typing() {
		t.Fatal("missing identifier prompt")
	}
	press(m, tcell.KeyTab)
	press(m, tcell.KeyEnter)
	if m.dialog.error == "" {
		t.Fatal("empty identifier accepted")
	}
	press(m, tcell.KeyEsc)
	r := &core.Run{ID: 42, Job: tf.Job{Target: m.snap.Workspaces[m.root][1], Action: tf.Unlock, Destination: "test-lock"}, Status: core.Pending, Expires: time.Now().Add(time.Minute)}
	info := core.Details{Challenge: "unlock network/dev", Body: "Lock ID: test-lock"}
	m.stateConfirmation(r, info)
	if got := render(t, m, 80, 24); !strings.Contains(got, "test-lock") || !strings.Contains(got, "Unlock network/dev") || !strings.Contains(got, "Writer stopped") {
		t.Fatal(got)
	}
	typeText(m, info.Challenge)
	press(m, tcell.KeyTab)
	press(m, tcell.KeyEnter)
	if m.dialog.error == "" {
		t.Fatal("confirmation without an owner check")
	}
	press(m, tcell.KeyCtrlY)
	press(m, tcell.KeyTab)
	var choice core.Choice
	m.send = func(r d.Request, reply func(d.Response, error)) {
		if r.Op != d.Approve || len(r.Approval.Items) != 1 {
			t.Fatal(r)
		}
		choice = r.Approval.Items[0]
	}
	press(m, tcell.KeyEnter)
	if choice.ID != 42 || choice.Challenge != info.Challenge || !choice.WriterStopped {
		t.Fatal(choice)
	}
	r.Expires = time.Now().Add(-time.Second)
	m.dialog = nil
	m.stateConfirmation(r, info)
	typeText(m, info.Challenge)
	press(m, tcell.KeyCtrlY)
	press(m, tcell.KeyTab)
	press(m, tcell.KeyEnter)
	if m.dialog.error == "" {
		t.Fatal("expired request accepted")
	}
}

func TestNoStaleStateActions(t *testing.T) {
	m := sample()
	m.state = stateTable{run: 4, target: m.snap.Workspaces[m.root][1], resources: []tf.Resource{{Address: "terraform_data.example", Details: "safe"}}}
	m.snap.StateReads = []int{4}
	m.switchTo(stateView)
	typeText(m, "m")
	if m.dialog == nil || !m.dialog.typing() {
		t.Fatal("expected destination input")
	}
	press(m, tcell.KeyEscape)
	typeText(m, "e")
	if m.dialog == nil || !strings.Contains(m.dialog.body, "terraform_data.example") || !strings.Contains(m.dialog.title, "replacement") {
		t.Fatal("missing targeted replacement")
	}
	press(m, tcell.KeyEscape)
	m.snap.StateReads = nil
	m.observeState()
	command(m, "forget")
	if m.dialog != nil || !m.state.stale || len(m.state.resources) != 0 {
		t.Fatal("stale edit allowed")
	}
}

func TestEmptyStateShowsRecoveryKeys(t *testing.T) {
	m := sample()
	m.view = stateView
	m.state.target = m.snap.Workspaces[m.root][1]
	v := render(t, m, 80, 24)
	if !strings.Contains(v, "outputs") || !strings.Contains(v, "Esc Workspaces") || strings.Contains(v, ":forget") || strings.Contains(v, "m Move") {
		t.Fatal(v)
	}
	m.state.cache = "memory only"
	m.state.resources = []tf.Resource{{Address: "terraform_data.demo"}}
	m.filter = "absent"
	if v := render(t, m, 80, 24); !strings.Contains(v, "0/1") || strings.Contains(v, "memory only/1") {
		t.Fatal("state count separated from total")
	}
}

func TestWorkspaceDeletionControls(t *testing.T) {
	m := sample()
	render(t, m, 80, 24)
	command(m, "delete-workspace")
	if m.dialog != nil {
		t.Fatal("default deletion prompt")
	}
	m.snap.Workspaces[m.root][1].Current = true
	typeText(m, "j")
	command(m, "delete-workspace")
	if m.dialog != nil {
		t.Fatal("current deletion prompt")
	}
}

func TestBackFromStateReviewKeepsItPending(t *testing.T) {
	for _, size := range [][2]int{{80, 24}, {112, 27}} {
		m := sample()
		addPlans(m, tf.Forget, 2)
		m.view = runs
		m.cursor[runs] = "1"
		run := m.snap.Run(1)
		m.stateConfirmation(run, core.Details{Challenge: "forget network/default"})
		m.send = func(r d.Request, _ func(d.Response, error)) {
			t.Fatalf("unexpected request %s", r.Op)
		}
		if view := render(t, m, size[0], size[1]); !strings.Contains(view, "Esc Keep pending") {
			t.Error("missing escape outcome")
		}
		typeText(m, "forget network/default")
		press(m, tcell.KeyTab)
		press(m, tcell.KeyEsc)
		row, ok := m.current(false)
		view := render(t, m, size[0], size[1])
		if m.dialog != nil || !ok || row.run != run || run.Status != core.Pending || !strings.Contains(view, "#1 pending") || !strings.Contains(view, "c Discard") {
			t.Fatal("Escape should leave the selected review available with a discard hint")
		}
	}
}

func TestInvalidatedStateReviewClosesPrompt(t *testing.T) {
	m := sample()
	addPlans(m, tf.Move, 1)
	m.view = runs
	r := m.snap.Run(1)
	m.stateConfirmation(r, core.Details{Challenge: "move network/default"})
	r.Status = core.Stale
	m.observeState()
	if m.dialog != nil || !strings.Contains(m.banner, "#1") || !strings.Contains(m.banner, "no longer pending") {
		t.Fatal("stale confirmation still visible")
	}
}

func TestReviewReportedLockFromFailedRun(t *testing.T) {
	m := sample()
	m.view = runs
	target := &m.snap.Workspaces[m.root][1]
	target.Backend, target.Location = "s3", "s3://bucket/env:/dev/state"
	const id = "12345678-1234-1234-1234-123456789abc"
	run := core.Run{ID: 1, Job: tf.Job{Target: *target, Action: tf.Plan}, Status: core.Failed, LockID: id}
	m.snap.Runs = []core.Run{run}
	if view := render(t, m, 80, 24); !strings.Contains(view, ":unlock Review lock") {
		t.Fatal("no recovery path on the failed run")
	}
	var sent []d.Request
	m.send = func(req d.Request, _ func(d.Response, error)) { sent = append(sent, req) }
	command(m, "unlock")
	view := render(t, m, 80, 24)
	for _, want := range []string{"run #1", id, target.Location} {
		if !strings.Contains(view, want) {
			t.Error("missing recovery context", want)
		}
	}
	press(m, tcell.KeyEnter)
	if len(sent) != 0 {
		t.Fatal("pressing Enter began recovery")
	}
	press(m, tcell.KeyTab)
	press(m, tcell.KeyEnter)
	if len(sent) != 1 || sent[0].Op != d.Submit || len(sent[0].Batch.Jobs) != 1 {
		t.Fatal("expected one preview request")
	}
	j := sent[0].Batch.Jobs[0]
	if j.Action != tf.Unlock || j.Target != *target || j.Destination != id {
		t.Fatal("wrong lock target")
	}
	m.dialog = nil
	target.Location = "s3://new-bucket/test"
	command(m, "unlock")
	if m.dialog != nil || len(sent) != 1 {
		t.Fatal("old lock offered for a changed target")
	}
}

const east = `terraform_data.replica["east"]`
const west = `terraform_data.replica["west"]`

func stateSample() *model {
	m := sample()
	m.state = stateTable{run: 4, target: m.snap.Workspaces[m.root][2], resources: []tf.Resource{{Address: east, Details: "id 1"}, {Address: west, Details: "id 2"}}}
	m.snap.StateReads = []int{4}
	m.switchTo(stateView)
	return m
}

func TestStateReloadProtectsMarkedInstances(t *testing.T) {
	for _, scenario := range []string{"same", "filtered", "changed", "stale"} {
		t.Run(scenario, func(t *testing.T) {
			m := stateSample()
			target := m.state.target
			next := []tf.Resource{{Address: east, Details: "id 1"}, {Address: west, Details: "id 2"}}
			typeText(m, "/replica")
			press(m, tcell.KeyEnter)
			typeText(m, " j")
			if scenario == "changed" {
				next[0].Details = "id 3"
			}
			if scenario == "stale" {
				m.snap.StateReads = nil
				m.observeState()
			}
			reads := 0
			m.send = func(req d.Request, reply func(d.Response, error)) {
				switch req.Op {
				case d.Submit:
					if len(req.Batch.Jobs) != 1 || req.Batch.Jobs[0].Action != tf.State || req.Batch.Jobs[0].Target != target {
						t.Fatal(req)
					}
					reads++
					m.snap.StateReads = append(m.snap.StateReads, 5)
					m.snap.Runs = []core.Run{{ID: 5, Job: req.Batch.Jobs[0], Status: core.Succeeded}}
					reply(d.Response{IDs: []int{5}}, nil)
				case d.Inspect:
					reply(d.Response{Details: core.Details{Resources: next}}, nil)
				case d.Snapshot:
					reply(d.Response{Snapshot: m.snap}, nil)
				case d.Events:
					reply(d.Response{}, nil)
				default:
					t.Fatal(req.Op)
				}
			}
			if scenario == "filtered" {
				typeText(m, "3")
				press(m, tcell.KeyCtrlL)
				typeText(m, "2")
			} else {
				typeText(m, "s")
			}
			m.refresh()
			if reads != 1 || m.view != stateView || m.state.run != 5 || m.filter != "replica" {
				t.Fatalf("reads %d, view %s, run %d, filter %q", reads, m.view, m.state.run, m.filter)
			}
			if scenario == "changed" || scenario == "stale" {
				typeText(m, "m")
				if len(m.marked) != 0 || m.dialog == nil || m.dialog.title != "Selection cleared" {
					t.Fatal("changed state permitted a silent retarget")
				}
				return
			}
			typeText(m, "m")
			if m.dialog == nil || !strings.Contains(m.dialog.body, east) || !strings.Contains(render(t, m, 48, 14), "From  "+east) {
				t.Fatal("move no longer targets the marked instance")
			}
		})
	}
}

func TestStateReviewKeepsAddressesVisible(t *testing.T) {
	for _, op := range []tf.Action{tf.Move, tf.Forget} {
		m := stateSample()
		job := tf.Job{Target: m.state.target, Action: op, Addresses: []string{"module.very_long_module_name." + east}}
		if op == tf.Move {
			job.Destination = "module.other_long_module_name." + west
		}
		r := &core.Run{ID: 5, Job: job, Expires: time.Now().Add(time.Minute)}
		m.stateConfirmation(r, core.Details{Challenge: string(op) + " network/prod", Body: strings.Repeat("preview\n", 20)})
		for range 2 {
			got := render(t, m, 48, 14)
			if !strings.Contains(got, east) || !strings.Contains(got, "Type "+string(op)+" network/prod") || op == tf.Move && !strings.Contains(got, west) || op == tf.Forget && !strings.Contains(got, "recreate") {
				t.Fatal(got)
			}
			press(m, tcell.KeyPgDn)
		}
	}
	m := stateSample()
	typeText(m, "j3")
	if got := render(t, m, 38, 9); !strings.Contains(got, "network/prod") || !strings.Contains(got, `["west"]`) {
		t.Fatal(got)
	}
}

func TestStateRefusalLeadsWithReason(t *testing.T) {
	m := stateSample()
	job := tf.Job{Target: m.state.target, Action: tf.Delete}
	job.Target.Root = strings.Repeat("/long", 85) + "/network"
	m.snap.Runs = []core.Run{{ID: 5, Job: job, Action: job.Action, Status: core.Failed, Result: "workspace still has resources"}}
	m.watch(5)
	if got := render(t, m, 48, 14); !strings.Contains(got, "workspace still has resources") || !strings.Contains(got, "network/prod") {
		t.Fatal(got)
	}
}

func TestFailedReloadHidesPreviousState(t *testing.T) {
	m := stateSample()
	typeText(m, " ")
	job := tf.Job{Target: m.state.target, Action: tf.State}
	m.snap.Runs = []core.Run{{ID: 5, Job: job, Action: job.Action, Status: core.Failed, Result: "read failed"}}
	m.watch(5)
	press(m, tcell.KeyEsc)
	typeText(m, "m")
	if m.dialog != nil || !m.state.stale || len(m.state.resources) != 0 {
		t.Fatal("previous read still actionable")
	}
}

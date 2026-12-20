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
	typeText(m, "U")
	if m.dialog != nil {
		t.Fatal("local unlock")
	}
	for i := range m.snap.Session.Workspaces[m.root] {
		target := &m.snap.Session.Workspaces[m.root][i]
		target.Backend = "s3"
		target.Location = "s3://example/env:/" + target.Workspace + "/network"
	}
	typeText(m, " j U")
	if m.dialog != nil {
		t.Fatal("bulk unlock")
	}
	press(m, tcell.KeyEsc)
	typeText(m, "U")
	if m.dialog == nil || !m.dialog.typing() {
		t.Fatal("missing identifier prompt")
	}
	press(m, tcell.KeyTab)
	press(m, tcell.KeyEnter)
	if m.dialog.error == "" {
		t.Fatal("empty identifier accepted")
	}
	press(m, tcell.KeyEsc)
	r := &core.Run{ID: 42, Job: tf.Job{Target: m.snap.Session.Workspaces[m.root][1], Action: tf.Unlock, Destination: "test-lock"}, Status: core.Pending, Expires: time.Now().Add(time.Minute)}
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
	m.state = stateTable{run: 4, target: m.snap.Session.Workspaces[m.root][1], resources: []tf.Resource{{Address: "terraform_data.example", Details: "safe"}}}
	m.snap.StateReads = []int{4}
	m.switchTo(stateView)
	typeText(m, "m")
	if m.dialog == nil || !m.dialog.typing() {
		t.Fatal("expected destination input")
	}
	press(m, tcell.KeyEscape)
	typeText(m, "R")
	if m.dialog == nil || !strings.Contains(m.dialog.body, "terraform_data.example") || !strings.Contains(m.dialog.title, "replacement") {
		t.Fatal("missing targeted replacement")
	}
	press(m, tcell.KeyEscape)
	m.snap.StateReads = nil
	m.observeState()
	typeText(m, "D")
	if m.dialog != nil || !m.state.stale || len(m.state.resources) != 0 {
		t.Fatal("stale edit allowed")
	}
}

func TestDeleteRequiresDaemonWithOutputChecks(t *testing.T) {
	m := sample()
	m.snap.ChecksOutputs = false
	typeText(m, "jX")
	if !strings.Contains(m.banner, "daemon") {
		t.Fatal("old daemon offered an unsafe deletion")
	}
	addPlans(m, tf.Delete, 1)
	m.stateConfirmation(m.snap.Session.Run(1), core.Details{Challenge: "dev"})
	if m.dialog == nil || m.dialog.submit != nil {
		t.Fatal("old deletion review can be submitted")
	}
}

func TestEmptyStateShowsRecoveryKeys(t *testing.T) {
	m := sample()
	m.view = stateView
	m.state.target = m.snap.Session.Workspaces[m.root][1]
	v := render(t, m, 80, 24)
	if !strings.Contains(v, "outputs") || !strings.Contains(v, "Esc Workspaces") || strings.Contains(v, "D Forget") || strings.Contains(v, "m Move") {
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
	typeText(m, "X")
	if m.dialog != nil {
		t.Fatal("default deletion prompt")
	}
	m.snap.Session.Workspaces[m.root][1].Current = true
	typeText(m, "jX")
	if m.dialog != nil {
		t.Fatal("current deletion prompt")
	}
	m.snap.ReadOnly = true
	typeText(m, "jX")
	if m.dialog != nil {
		t.Fatal("viewer could delete")
	}
}

func TestBackFromStateReviewKeepsItPending(t *testing.T) {
	for _, size := range [][2]int{{80, 24}, {112, 27}} {
		m := sample()
		addPlans(m, tf.Forget, 2)
		m.view = runs
		m.cursor[runs] = "1"
		run := m.snap.Session.Run(1)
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
	r := m.snap.Session.Run(1)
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
	target := &m.snap.Session.Workspaces[m.root][1]
	target.Backend, target.Location = "s3", "s3://bucket/env:/dev/state"
	const id = "12345678-1234-1234-1234-123456789abc"
	run := core.Run{ID: 1, Job: tf.Job{Target: *target, Action: tf.Plan}, Status: core.Failed, LockID: id}
	m.snap.Session.Runs = []core.Run{run}
	if view := render(t, m, 80, 24); !strings.Contains(view, "U Review lock") {
		t.Fatal("no recovery path on the failed run")
	}
	var sent []d.Request
	m.send = func(req d.Request, _ func(d.Response, error)) { sent = append(sent, req) }
	typeText(m, "U")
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
	typeText(m, "U")
	if m.dialog != nil || len(sent) != 1 {
		t.Fatal("old lock offered for a changed target")
	}
}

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

func TestWorkspaceDeletionControls(t *testing.T) {
	m := sample()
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

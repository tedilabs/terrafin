package tui

import (
	"slices"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
	"github.com/tedilabs/terrafin/internal/core"
	d "github.com/tedilabs/terrafin/internal/daemon"
	tf "github.com/tedilabs/terrafin/internal/terraform"
)

func TestQuickApplyOnlyHighlightedPlan(t *testing.T) {
	for _, timeline := range []bool{false, true} {
		m := sample()
		addPlans(m, tf.Plan, 3)
		m.view, m.cursor[runs], m.timeline = runs, "2", timeline
		r := m.snap.Run(2)
		r.Revision = 17
		r.Counts = tf.Counts{Add: 1, Remove: 2, Forget: 1}
		r.Job.Addresses = []string{"terraform_data.example"}
		key, label := tcell.KeyCtrlY, "Ctrl+Y"
		if timeline {
			m.keybindings = readBindings(t, "keybindings:\n  quick-apply: F6\n")
			key, label = tcell.KeyF6, "F6"
			press(m, tcell.KeyCtrlY)
		}
		if v := render(t, m, 80, 24); !strings.Contains(v, label+" Apply #2 now") {
			t.Fatal(v)
		}
		typeText(m, "?")
		if v := render(t, m, 118, 32); !strings.Contains(v, label) || !strings.Contains(v, "without review") {
			t.Fatal(v)
		}
		press(m, key)
		press(m, tcell.KeyEsc)
		var approved core.Approval
		send := m.send
		m.send = func(req d.Request, reply func(d.Response, error)) {
			switch req.Op {
			case d.Inspect:
				if req.Run != 2 {
					t.Fatalf("unexpected plan #%d", req.Run)
				}
				reply(d.Response{Details: core.Details{Revision: 17}}, nil)
			case d.Approve:
				approved = req.Approval
				reply(d.Response{IDs: []int{4}}, nil)
			default:
				send(req, reply)
			}
		}
		press(m, key)
		if !approved.Confirmed || approved.Request == "" || !slices.Equal(approved.Items, []core.Choice{{ID: 2, Revision: 17}}) ||
			m.dialog != nil || m.jumpRun != 4 {
			t.Fatalf("approval %+v, jump #%d, dialog %+v", approved, m.jumpRun, m.dialog)
		}
	}
}

func TestQuickApplyRequiresVisiblePendingPlan(t *testing.T) {
	for _, action := range []tf.Action{tf.Destroy, tf.Refresh, tf.Replace, tf.Forget, tf.Unlock} {
		m := sample()
		m.view = runs
		addPlans(m, action, 1)
		if v := render(t, m, 80, 24); strings.Contains(v, "Ctrl+Y") {
			t.Fatal(v)
		}
		press(m, tcell.KeyCtrlY) // sample rejects unexpected daemon calls
	}
	m := sample()
	m.view = runs
	addPlans(m, tf.Plan, 2)
	render(t, m, 80, 24)
	m.key(tcell.NewEventKey(tcell.KeyCtrlY, 0, tcell.ModAlt))
	m.key(tcell.NewEventKey(tcell.KeyCtrlY, 0, tcell.ModCtrl|tcell.ModShift))
	m.paste = true
	press(m, tcell.KeyCtrlY)
	m.paste = false
	for _, focus := range []pane{explorer, preview} {
		m.focus = focus
		press(m, tcell.KeyCtrlY)
	}
	m.focus = list
	m.cursor[runs] = "99" // never use the first row as a fallback
	press(m, tcell.KeyCtrlY)
	m.cursor[runs] = "1"
	r := m.snap.Run(1)
	r.Status = core.Used
	press(m, tcell.KeyCtrlY)
	r.Status, r.Expires = core.Pending, m.now
	press(m, tcell.KeyCtrlY)
}

func TestQuickApplyUnloadedProject(t *testing.T) {
	m := sample()
	m.view, m.cursor[runs] = runs, "1"
	addPlans(m, tf.Plan, 1)
	delete(m.snap.Workspaces, m.root)
	press(m, tcell.KeyCtrlY)
	if v := render(t, m, 80, 24); !strings.Contains(v, "Load & apply #1 now") || !strings.Contains(v, "network/default") {
		t.Fatal(v)
	}
	press(m, tcell.KeyEnter)
	press(m, tcell.KeyEsc)
	if m.dialog != nil {
		t.Fatal("cancel should leave the plan pending")
	}
}

func TestQuickApplyRevalidatesBeforeSubmission(t *testing.T) {
	for _, change := range []string{"revision", "reply", "expired", "challenge", "discarded", "dismissed"} {
		t.Run(change, func(t *testing.T) {
			m := sample()
			m.view, m.cursor[runs] = runs, "1"
			addPlans(m, tf.Plan, 2)
			r := m.snap.Run(1)
			r.Revision = 7
			var respond func(d.Response, error)
			send := m.send
			m.send = func(req d.Request, reply func(d.Response, error)) {
				if req.Op == d.Inspect && respond == nil {
					respond = reply
					return
				}
				send(req, reply)
			}
			press(m, tcell.KeyCtrlY)
			press(m, tcell.KeyCtrlY)
			if respond == nil {
				t.Fatal("missing validation")
			}
			out := d.Response{Details: core.Details{Revision: 7}}
			switch change {
			case "revision":
				r.Revision++
				out.Details.Revision++
			case "reply":
				out.Details.Revision++
			case "expired":
				m.now = r.Expires
			case "challenge":
				out.Details.Challenge = "apply network/default"
			case "discarded":
				r.Status = core.Canceled
			case "dismissed":
				press(m, tcell.KeyEsc)
			}
			respond(out, nil)
		})
	}
}

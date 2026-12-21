package tui

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/tedilabs/terrafin/internal/core"
	d "github.com/tedilabs/terrafin/internal/daemon"
	tf "github.com/tedilabs/terrafin/internal/terraform"
)

func TestTargetPickerKeepsExplicitMarksAcrossFilters(t *testing.T) {
	for _, op := range []string{"p", "a", "d"} {
		m := stateSample()
		typeText(m, "b")
		if view := render(t, m, 80, 24); !strings.Contains(view, "0 selected") || !strings.Contains(view, "Targets") || !strings.Contains(view, west) {
			t.Fatal(view)
		}
		typeText(m, op)
		if view := render(t, m, 80, 24); !strings.Contains(view, "Select at least one") {
			t.Fatal(view)
		}
		typeText(m, "j /east")
		press(m, tcell.KeyEnter)
		if view := render(t, m, 80, 24); !strings.Contains(view, "1 hidden") || strings.Contains(view, west) {
			t.Fatal(view)
		}
		press(m, tcell.KeyCtrlA)
		typeText(m, op)
		if m.dialog == nil || !strings.Contains(m.dialog.scope, "2 targets") || !strings.Contains(m.dialog.body, east) || !strings.Contains(m.dialog.body, west) {
			t.Fatal("scope must include hidden marks")
		}
		press(m, tcell.KeyEscape)
		if view := render(t, m, 80, 24); !strings.Contains(view, "2 selected") {
			t.Fatal(view)
		}
		typeText(m, op)
		var sent []tf.Job
		m.send = func(req d.Request, _ func(d.Response, error)) {
			if req.Op != d.Submit {
				t.Fatal("unexpected request", req.Op)
			}
			sent = req.Batch.Jobs
		}
		press(m, tcell.KeyTab)
		press(m, tcell.KeyEnter)
		if len(sent) != 1 || sent[0].Action != actions[op] || sent[0].Target != m.state.target || !slices.Equal(sent[0].Addresses, []string{east, west}) {
			t.Fatal("incorrect job", sent)
		}
	}
}

func targetRunSample(t *testing.T) *model {
	t.Helper()
	m := parallelSample()
	m.snap.Runs = m.snap.Runs[:1]
	m.snap.Runs[0].Expires = m.now.Add(time.Hour)
	m.cursor[runs] = "1"
	m.send = func(req d.Request, reply func(d.Response, error)) {
		if req.Op != d.RunGraph || req.Run != 1 {
			t.Fatalf("expected a read-only list of plan changes, got %s", req.Op)
		}
		reply(d.Response{RunGraph: tf.RunGraph{Changes: []tf.ResourceChange{
			{Address: west, Action: "create"}, {Address: east, Action: "update"}, {Address: west, Action: "create"},
		}}}, nil)
	}
	return m
}

func TestPlanTargetsCanSelectNewInstances(t *testing.T) {
	m := targetRunSample(t)
	typeText(m, "b")
	if v := render(t, m, 80, 24); !strings.Contains(v, "Plan #1") || !strings.Contains(v, "+ create") || strings.Count(v, west) != 1 {
		t.Fatal(v)
	}
	typeText(m, "/create")
	press(m, tcell.KeyEnter)
	typeText(m, " a")
	if m.dialog == nil || !strings.Contains(m.dialog.body, west) || strings.Contains(m.dialog.body, east) || !strings.Contains(m.dialog.scope, "1 new") || strings.Contains(m.dialog.body, "saved #1") {
		t.Fatal("reused the full plan")
	}
	press(m, tcell.KeyEsc)
	typeText(m, "0")
	press(m, tcell.KeyEsc)
	press(m, tcell.KeyEsc)
	if m.dialog != nil || m.view != runs {
		t.Fatal("back to Runs")
	}
}

func TestTargetPickerGuardsStaleAndPastedSelections(t *testing.T) {
	for _, m := range []*model{targetRunSample(t), stateSample()} {
		typeText(m, "b")
		m.paste = true
		typeText(m, " dp")
		m.paste = false
		if v := render(t, m, 80, 24); !strings.Contains(v, "0 selected") {
			t.Fatal(v)
		}
		typeText(m, " p")
		if m.view == runs {
			m.snap.Runs[0].Revision++
		} else {
			m.state.invalidate()
		}
		press(m, tcell.KeyTab)
		press(m, tcell.KeyEnter)
		if m.dialog == nil || !strings.Contains(m.dialog.error, "changed") {
			t.Fatal("stale selection accepted")
		}
	}
}

func TestPlanTargetSourceMustStillBeOpen(t *testing.T) {
	for _, status := range []core.Status{core.Failed, core.Expired, core.Running} {
		m := targetRunSample(t)
		m.snap.Runs[0].Status = status
		typeText(m, "b")
		if m.dialog != nil || !strings.Contains(m.banner, "pending") {
			t.Fatal(m.banner)
		}
	}
}

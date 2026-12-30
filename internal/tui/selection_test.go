package tui

import (
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
	d "github.com/tedilabs/terrafin/internal/daemon"
)

func TestCancelFilterKeepsMarkedScope(t *testing.T) {
	for _, cancel := range []tcell.Key{tcell.KeyEsc, tcell.KeyCtrlC} {
		m := sample()
		typeText(m, "j j/prod")
		render(t, m, 80, 24)
		press(m, cancel)
		targets := m.selection()
		if len(targets) != 1 || targets[0].id != "dev" || m.cursor[workspaces] != "prod" {
			t.Fatal("canceling the filter changed the target or cursor")
		}
		v := render(t, m, 80, 24)
		if !strings.Contains(v, "outside selection") || !strings.Contains(v, "Targets") {
			t.Fatal(v)
		}
		typeText(m, "p")
		if m.dialog == nil || !strings.Contains(m.dialog.body, "dev") || strings.Contains(m.dialog.body, "prod") {
			t.Fatal("expected a single marked workspace confirmation")
		}
		press(m, tcell.KeyEsc)
		typeText(m, "/prod")
		press(m, tcell.KeyEnter)
		if len(m.marked) > 0 {
			t.Fatal("committed filter retained hidden marks")
		}
	}
}

func TestEditingAFilterWithoutChangingItKeepsThePlanScope(t *testing.T) {
	for _, query := range []string{"", "e"} {
		m := sample()
		m.filter = query
		render(t, m, 80, 24)
		typeText(m, "j j")
		cursor := m.cursor[workspaces]
		m.send = func(r d.Request, _ func(d.Response, error)) { t.Fatalf("unconfirmed request %s", r.Op) }
		typeText(m, "/")
		press(m, tcell.KeyBackspace2)
		if query != "" {
			typeText(m, "default")
			render(t, m, 80, 24)
			press(m, tcell.KeyCtrlU)
			typeText(m, strings.ToUpper(query))
		}
		press(m, tcell.KeyEnter)
		if rows := m.selection(); len(rows) != 1 || rows[0].id != "dev" || m.cursor[workspaces] != cursor || !m.marked.contains(rows[0]) {
			t.Fatal("a no-op edit changed the selected target or cursor", query, m.cursor[workspaces])
		}
		typeText(m, "p")
		if m.dialog == nil || !strings.Contains(m.dialog.body, "dev") || strings.Contains(m.dialog.body, cursor+"/") {
			t.Fatal("expected only the marked workspace in the plan confirmation")
		}
	}
}

func TestChangedFilterWarnsBeforeClearingMarks(t *testing.T) {
	m := sample()
	typeText(m, "j j/prod")
	if !strings.Contains(render(t, m, 38, 9), "Enter clears 1 mark") {
		t.Fatal("no warning about changing the plan scope")
	}
	press(m, tcell.KeyEnter)
	if len(m.marked) != 0 || !strings.Contains(m.banner, "1 mark cleared") {
		t.Fatal("changing the filter should explicitly clear the marks")
	}
}

func TestRescanAndSameViewCommandsRetainMarkedIdentities(t *testing.T) {
	m := sample()
	typeText(m, "j j")
	m.send = func(req d.Request, reply func(d.Response, error)) {
		switch req.Op {
		case d.Rescan:
			reply(d.Response{}, nil)
		case d.Snapshot:
			reply(d.Response{Snapshot: m.snap}, nil)
		case d.Load:
		default:
			t.Fatalf("unexpected request %s", req.Op)
		}
	}
	press(m, tcell.KeyCtrlR)
	command(m, "wo")
	typeText(m, "p")
	if m.dialog == nil || !strings.Contains(m.dialog.body, "dev") || strings.Contains(m.dialog.body, "prod") {
		t.Fatal("rescan or same-view navigation lost the marked target")
	}
	press(m, tcell.KeyEsc)
	m.snap.Workspaces[m.root][1].Key = "another-state"
	press(m, tcell.KeyCtrlR)
	typeText(m, "p")
	if m.dialog != nil || !strings.Contains(m.banner, "Selection changed") {
		t.Fatal("rescan rebound a marked workspace")
	}
}

func TestSelectionCannotShrinkOrChangeIdentityOnReload(t *testing.T) {
	for _, removed := range []bool{false, true} {
		m := sample()
		typeText(m, "j j j")
		targets := m.snap.Workspaces[m.root]
		if removed {
			m.snap.Workspaces[m.root] = targets[2:]
		} else {
			targets[1].Key = "another-state"
		}
		m.send = func(r d.Request, _ func(d.Response, error)) { t.Fatalf("unexpected %s", r.Op) }
		if v := render(t, m, 80, 24); !strings.Contains(v, "Selection changed") || strings.Contains(v, "Plan 2") {
			t.Fatal(v)
		}
		typeText(m, "psa")
		if m.dialog != nil || len(m.selection()) != 0 {
			t.Fatal("accepted an incomplete selection")
		}
		press(m, tcell.KeyEsc)
		if targets := m.selection(); len(targets) != 1 || targets[0].id != "stage" {
			t.Fatal("explicitly clearing the invalid selection did not restore the cursor")
		}
	}
}

func TestMarkedProjectAndLongTitle(t *testing.T) {
	m := sample()
	m.switchTo(projects)
	typeText(m, " j")
	v := render(t, m, 80, 24)
	if !strings.Contains(v, "network · all workspaces") || !strings.Contains(v, "outside selection") || strings.Contains(v, "Check the scope and plan all") {
		t.Fatal(v)
	}
	m = sample()
	m.snap.Catalog.Projects[0].Name = strings.Repeat("region/", 20) + "network"
	m.filter = "prod"
	for _, w := range []int{80, 120} {
		line := strings.Split(render(t, m, w, 24), "\n")[1]
		if !strings.Contains(line, "network · 1/4") || !strings.HasSuffix(line, "─ /prod ─╮") {
			t.Fatal(line)
		}
	}
}

func TestPanelNavigationPreservesTheActionTarget(t *testing.T) {
	for _, panel := range []string{"1", "3"} {
		m := sample()
		typeText(m, "j j"+panel)
		m.send = func(r d.Request, _ func(d.Response, error)) { t.Fatalf("unexpected %s outside the list", r.Op) }
		press(m, tcell.KeyEsc)
		if m.focus != list || len(m.marked) != 1 || m.cursor[workspaces] != "prod" {
			t.Fatal("returning from a panel lost the marked dev target")
		}
		typeText(m, panel+"2p")
		if m.dialog == nil || !strings.Contains(m.dialog.body, "dev") || strings.Contains(m.dialog.body, "prod") {
			t.Fatal("plan did not confirm the original marked workspace")
		}
	}
}

func TestExplorerCannotDispatchRunOrResourceActions(t *testing.T) {
	for _, view := range []string{runs, projects, workspaces, stateView} {
		m := parallelSample()
		m.view = view
		typeText(m, "1")
		m.cursor["tree"] = m.root + "\x00dev"
		m.send = func(r d.Request, _ func(d.Response, error)) { t.Fatalf("%s explorer sent %s", view, r.Op) }
		press(m, tcell.KeyCtrlA)
		for _, key := range []string{" ", "c", "!", "x", "f", "t", "e"} {
			typeText(m, key)
			if m.focus != explorer || m.dialog != nil || m.view != view || m.picker != nil || len(m.marked) != 0 {
				t.Fatalf("%s explorer dispatched %q", view, key)
			}
		}
	}
	m := sample()
	typeText(m, "3")
	m.send = func(r d.Request, _ func(d.Response, error)) { t.Fatalf("details sent %s", r.Op) }
	typeText(m, "l")
	press(m, tcell.KeyRight)
}

func TestModifiedKeysCannotFocusOrConfirmActions(t *testing.T) {
	m := sample()
	m.send = func(r d.Request, _ func(d.Response, error)) { t.Fatalf("modified command sent %s", r.Op) }
	for _, ch := range "p1x" {
		m.key(tcell.NewEventKey(tcell.KeyRune, ch, tcell.ModCtrl|tcell.ModShift))
	}
	if m.focus != list || m.dialog != nil {
		t.Fatal("modified key reached the list")
	}
	m.confirm("Confirm", "test", "Confirm", true, func(string) { t.Fatal("modified Enter confirmed") })
	m.key(tcell.NewEventKey(tcell.KeyTab, 0, tcell.ModCtrl))
	if m.dialog.focused {
		t.Fatal("modified Tab changed focus")
	}
	press(m, tcell.KeyTab)
	for _, mod := range []tcell.ModMask{tcell.ModCtrl, tcell.ModAlt, tcell.ModShift} {
		m.key(tcell.NewEventKey(tcell.KeyEnter, 0, mod))
	}
	if !m.dialog.focused {
		t.Fatal("modifier changed dialog")
	}
}

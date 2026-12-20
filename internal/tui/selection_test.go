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
		if !strings.Contains(line, "network · 1/4  /prod") {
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

func TestExplorerCannotDispatchListActions(t *testing.T) {
	for _, view := range []string{runs, projects, workspaces, stateView} {
		m := parallelSample()
		m.view = view
		typeText(m, "1")
		m.cursor["tree"] = m.root + "\x00dev"
		m.send = func(r d.Request, _ func(d.Response, error)) { t.Fatalf("%s explorer sent %s", view, r.Op) }
		for _, key := range []string{"p", "d", "x", "a", "m", "i", "v", "u", "f", "r", "s", "e"} {
			typeText(m, key)
			if m.focus != explorer || m.dialog != nil || m.view != view {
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

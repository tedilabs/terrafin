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
		targets := m.snap.Session.Workspaces[m.root]
		if removed {
			m.snap.Session.Workspaces[m.root] = targets[2:]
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
	m.snap.Session.Catalog.Projects[0].Name = strings.Repeat("region/", 20) + "network"
	m.filter = "prod"
	for _, w := range []int{80, 120} {
		line := strings.Split(render(t, m, w, 24), "\n")[2]
		if !strings.Contains(line, "network · 1/4  /prod") {
			t.Fatal(line)
		}
	}
}

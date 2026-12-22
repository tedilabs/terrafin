package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
	"github.com/tedilabs/terrafin/internal/config"
	d "github.com/tedilabs/terrafin/internal/daemon"
	tf "github.com/tedilabs/terrafin/internal/terraform"
)

func customBindings(t *testing.T) config.Keybindings {
	t.Helper()
	return readBindings(t, `keybindings:
  plan: Ctrl+P
  apply: y
  state: n
  targets: F5
  taint: z
  mark: "="
  select-visible: F7
  timeline: z
  graph: F6
  graph-info: F2
  sort-status: Shift+B
  filter-review: e
  filter-time: u
  filter-action: x
  run-graph: F3
`)
}

func readBindings(t *testing.T, yaml string) config.Keybindings {
	t.Helper()
	home := t.TempDir()
	dir := filepath.Join(home, ".config", "terrafin")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(yaml), 0600); err != nil {
		t.Fatal(err)
	}
	opt, err := config.Parse(nil, home, func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatal(err)
	}
	return opt.Keybindings
}

func TestTimelineSeparatesCustomGroupKeys(t *testing.T) {
	m := sample()
	m.view = runs
	addPlans(m, tf.Plan, 2)
	m.keybindings = readBindings(t, `keybindings:
  previous-group: Ctrl+O
  next-group: Ctrl+N
`)
	typeText(m, "t")
	if v := render(t, m, 96, 24); !strings.Contains(v, "Ctrl+O Ctrl+N Group") {
		t.Fatal(v)
	}
}

func TestConfiguredActionsFollowFocus(t *testing.T) {
	m := sample()
	m.keybindings = customBindings(t)
	if v := render(t, m, 126, 34); !strings.Contains(v, "Ctrl+P Plan") || !strings.Contains(v, "y Review") || !strings.Contains(v, "F5 Targets") {
		t.Fatal(v)
	}
	typeText(m, "?")
	if v := render(t, m, 126, 34); !strings.Contains(v, "Ctrl+P") || !strings.Contains(v, "Enter / n") || !strings.Contains(v, "F5") {
		t.Fatal(v)
	}
	press(m, tcell.KeyEscape)
	typeText(m, "pasb ")
	if m.dialog != nil || len(m.marked) != 0 {
		t.Fatal("displaced shortcuts still active")
	}
	press(m, tcell.KeyF7)
	if len(m.marked) != 4 {
		t.Fatal("remapped visible selection")
	}
	press(m, tcell.KeyEsc)
	typeText(m, "1")
	m.cursor["tree"] = m.root
	send := m.send
	m.send = func(req d.Request, reply func(d.Response, error)) {
		if req.Op == d.Load {
			reply(d.Response{}, nil)
			return
		}
		send(req, reply)
	}
	press(m, tcell.KeyCtrlP)
	if m.dialog == nil || !strings.Contains(m.dialog.scope, "All 4 workspaces") {
		t.Fatal("wrong Explorer scope")
	}
	press(m, tcell.KeyEsc)
	typeText(m, "2")
	graphFixture(m)
	press(m, tcell.KeyCtrlG)
	if m.graph != nil {
		t.Fatal("old graph key still active")
	}
	press(m, tcell.KeyF6)
	if m.graph == nil {
		t.Fatal("missing graph")
	}
	press(m, tcell.KeyF2)
	if !m.graph.page().info {
		t.Fatal("missing graph details")
	}
	press(m, tcell.KeyF6)
	if m.graph != nil {
		t.Fatal("close graph via remapped key")
	}
}

func TestConfiguredTargetsAndState(t *testing.T) {
	m := stateSample()
	m.keybindings = customBindings(t)
	m.state.resources[0].Mode = "managed"
	typeText(m, "t")
	press(m, tcell.KeyF5)
	typeText(m, "/east")
	press(m, tcell.KeyEnter)
	typeText(m, "=")
	if v := render(t, m, 80, 24); !strings.Contains(v, "1 selected") || !strings.Contains(v, "Ctrl+P Plan") || !strings.Contains(v, "= Unmark") {
		t.Fatal(v)
	}
	press(m, tcell.KeyCtrlP)
	if m.dialog == nil || !strings.Contains(m.dialog.body, east) || strings.Contains(m.dialog.body, west) {
		t.Fatal("selection lost")
	}
	press(m, tcell.KeyEsc)
	typeText(m, "q")
	var sent tf.Job
	m.send = func(req d.Request, _ func(d.Response, error)) {
		if req.Op != d.Submit {
			t.Fatal(req.Op)
		}
		sent = req.Batch.Jobs[0]
	}
	typeText(m, "z")
	if sent.Action != tf.Taint || sent.Addresses[0] != east {
		t.Fatal(sent)
	}
}

func TestConfiguredRunCommandsAndQuickFilters(t *testing.T) {
	m := parallelSample()
	m.keybindings = customBindings(t)
	m.cursor[runs] = "1"
	typeText(m, "8tS")
	if m.timeline || m.sortColumn != 0 || m.filters.Review {
		t.Fatal("old key active")
	}
	typeText(m, "Be")
	if m.sortColumn != 'S' || !m.filters.Review {
		t.Fatal("new key missing")
	}
	if v := render(t, m, 125, 32); !strings.Contains(v, "[e REVIEW]") || !strings.Contains(v, "u Time") || !strings.Contains(v, "F3 Run graph") {
		t.Fatal(v)
	}
	typeText(m, "u")
	if m.picker == nil {
		t.Fatal("missing time picker")
	}
	typeText(m, "3")
	if m.picker != nil || m.filters.Window == 0 {
		t.Fatal("quick picker must own number keys")
	}
	typeText(m, "0z")
	if !m.timeline {
		t.Fatal("timeline")
	}
	typeText(m, "?")
	if v := render(t, m, 130, 56); !strings.Contains(v, "Shift+B") || !strings.Contains(v, "7 e 9") || !strings.Contains(v, "F3") {
		t.Fatal(v)
	}
}

func TestBindingsNeverRewriteTextOrAllowPastedCommands(t *testing.T) {
	m := sample()
	m.keybindings = customBindings(t)
	m.paste = true
	typeText(m, "yp=dz?")
	m.paste = false
	if m.dialog != nil || len(m.marked) != 0 || m.help {
		t.Fatal("paste invoked an action")
	}
	typeText(m, "/y=pbz")
	press(m, tcell.KeyEnter)
	if m.filter != "y=pbz" {
		t.Fatal(m.filter)
	}
	press(m, tcell.KeyEsc)
	typeText(m, ":projects")
	press(m, tcell.KeyEnter)
	if m.view != projects {
		t.Fatal("command was remapped")
	}
	m.confirm("Review", "body", "Confirm", true, func(string) { t.Fatal("unexpected approval") })
	m.dialog.challenge = "type y=p"
	typeText(m, "type y=p")
	if m.dialog.answer != m.dialog.challenge {
		t.Fatal(m.dialog.answer)
	}
	press(m, tcell.KeyF5)
	if m.dialog.focused || m.dialog.targets != nil {
		t.Fatal("shortcut ran over confirmation")
	}
}

func TestProjectDetailsShowConfiguredKeys(t *testing.T) {
	m := sample()
	m.keybindings = customBindings(t)
	m.switchTo(projects)
	for _, cols := range []int{80, 126} {
		m.setFocus(list)
		v := render(t, m, cols, 32)
		if !strings.Contains(v, "Ctrl+P Check the scope") || strings.Contains(v, "p      Check") {
			t.Fatal(v)
		}
		m.setFocus(explorer)
		v = render(t, m, cols, 32)
		if !strings.Contains(v, "Ctrl+P Plan all workspaces") || !strings.Contains(v, "y      Review plans") ||
			strings.Contains(v, "p      Plan") || strings.Contains(v, "a      Review") {
			t.Fatal(v)
		}
	}
}

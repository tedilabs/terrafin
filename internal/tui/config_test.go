package tui

import (
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
	"github.com/tedilabs/terrafin/internal/config"
)

func TestConfigBrowser(t *testing.T) {
	m := sample()
	typeText(m, ":co")
	press(m, tcell.KeyTab)
	if got := render(t, m, 80, 24); !strings.Contains(got, "› :config") || !strings.Contains(got, "Runtime settings") {
		t.Fatal(got)
	}
	press(m, tcell.KeyEnter)
	for _, w := range []int{80, 124} {
		got := render(t, m, w, 24)
		for _, s := range []string{"2 Config", "KEY", "DEFAULT", "EFFECTIVE", "SOURCE", "DESCRIPTION", " CONFIG ", "Runtime", "--max-parallel", "TERRAFIN_MAX_PARALLEL", "keybindings.plan", "? Help"} {
			if !strings.Contains(got, s) {
				t.Fatalf("missing %q at %d columns\n%s", s, w, got)
			}
		}
	}
	typeText(m, "?")
	if got := render(t, m, 104, 33); !strings.Contains(got, ":config") || strings.Contains(got, "Graph of the highlighted target") {
		t.Fatal(got)
	}
	press(m, tcell.KeyEsc)
	for _, query := range []string{"TERRAFIN_LOCK_TIMEOUT", "--lock-timeout", "STATE LOCK"} {
		typeText(m, "/"+query)
		press(m, tcell.KeyEnter)
		if r, ok := m.current(false); !ok || r.id != "lock-timeout" || len(m.rows(false)) != 1 {
			t.Fatalf("filter %q returned %d rows, selected %q", query, len(m.rows(false)), r.id)
		}
		press(m, tcell.KeyEsc)
	}
	typeText(m, "/keybindings.sort-status")
	press(m, tcell.KeyEnter)
	if got := render(t, m, 80, 24); !strings.Contains(got, "Views  runs") || !strings.Contains(got, "File only") || strings.Contains(got, "TERRAFIN_KEYBINDINGS") {
		t.Fatal(got)
	}
	typeText(m, "/zzzz")
	if got := render(t, m, 80, 24); !strings.Contains(got, "No matches") {
		t.Fatal(got)
	}
	press(m, tcell.KeyEsc)
	if m.filter != "keybindings.sort-status" {
		t.Fatal("did not restore filter", m.filter)
	}
	render(t, m, 38, 9)
	press(m, tcell.KeyEnter)
	if got := render(t, m, 38, 9); !strings.Contains(got, "keybindings.sort-status") || !strings.Contains(got, "Sort by run status") {
		t.Fatal(got)
	}
	press(m, tcell.KeyEsc)
	press(m, tcell.KeyEsc)
	press(m, tcell.KeyEsc)
	if m.view != workspaces {
		t.Fatal(m.view)
	}
}

func TestConfigRunLimit(t *testing.T) {
	requested, err := config.Parse([]string{"--resume", "--max-parallel=8"}, t.TempDir(), func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatal(err)
	}
	m := sample()
	m.settings = requested.Entries()
	m.snap.Settings.MaxParallel = 4
	m.snap.Settings.LimitSource = config.SourceFile
	m.snap.RequestedLimit = 8
	m.switchTo(configView)
	check := func(value, source string) {
		t.Helper()
		got := render(t, m, 80, 24)
		for _, s := range []string{"Default  10    Effective  " + value + "    Source  " + source, "This terminal requested 8 (CLI_OPT)"} {
			if !strings.Contains(got, s) {
				t.Fatalf("expected %q\n%s", s, got)
			}
		}
	}
	check("4", "CONFIG_FILE")
	typeText(m, "/runtime")
	press(m, tcell.KeyEnter)
	if len(m.rows(false)) != 0 {
		t.Fatal("unexpected runtime override")
	}
	next := m.snap
	next.Revision.Generation++
	next.Settings.MaxParallel, next.Settings.LimitSource = 8, config.SourceRuntime
	m.setSnapshot(next)
	check("8", "RUNTIME (:parallel)")
	press(m, tcell.KeyEsc)
	next.Settings.LimitSource = ""
	m.setSnapshot(next)
	check("8", "DAEMON")
}

func TestConfigIsReadOnly(t *testing.T) {
	m := sample()
	m.switchTo(configView)
	for _, focus := range []pane{list, preview} {
		m.setFocus(focus)
		typeText(m, " padrsiuvtb")
		for _, key := range []tcell.Key{tcell.KeyCtrlA, tcell.KeyCtrlG, tcell.KeyCtrlL, tcell.KeyCtrlR, tcell.KeyCtrlW} {
			press(m, key)
		}
		if len(m.commands()) != 0 || len(m.marked) > 0 || m.dialog != nil || m.graph != nil || m.view != configView {
			t.Fatal("configuration dispatched a Terraform action")
		}
	}
}

func TestConfigReturnsFromDependencies(t *testing.T) {
	m := sample()
	m.switchTo(configView)
	m.snap.Catalog.Projects = nil
	m.switchTo(modules)
	press(m, tcell.KeyEsc)
	if m.view != configView {
		t.Fatal(m.view)
	}
	press(m, tcell.KeyEsc)
	if m.view != workspaces {
		t.Fatal("stuck in config", m.view)
	}
}

func TestConfigSorting(t *testing.T) {
	m := sample()
	m.settings = []config.Entry{
		{Key: "max-parallel", Source: config.SourceCLI},
		{Key: "nerd-font", Source: config.SourceFile},
		{Key: "lock-timeout", Source: config.SourceEnv},
		{Key: "archive-after", Source: config.SourceFile},
	}
	m.snap.Settings.LimitSource = config.SourceRuntime
	m.sortColumn, m.descending = 'T', true
	m.switchTo(configView)
	check := func(keys, heading, order string) {
		t.Helper()
		typeText(m, keys)
		v := render(t, m, 80, 24)
		var names []string
		for _, r := range m.rows(false) {
			names = append(names, r.name)
		}
		if strings.Join(names, " ") != order || !strings.Contains(v, heading) || m.cursor[configView] != "max-parallel" {
			t.Fatalf("after %q, expected %s and %s\n%s", keys, heading, order, v)
		}
	}
	check("", "KEY", "max-parallel nerd-font lock-timeout archive-after")
	check("K", "KEY↑", "archive-after lock-timeout max-parallel nerd-font")
	check("K", "KEY↓", "nerd-font max-parallel lock-timeout archive-after")
	check("S", "SOURCE↑", "archive-after nerd-font lock-timeout max-parallel")
	check("S", "SOURCE↓", "max-parallel lock-timeout archive-after nerd-font")
	if v := render(t, m, 38, 9); !strings.Contains(v, "SOURCE↓") || !strings.Contains(v, "RUNTIME") {
		t.Fatal(v)
	}
	typeText(m, "/a")
	press(m, tcell.KeyEnter)
	check("S", "SOURCE↑", "archive-after lock-timeout max-parallel")
	if m.sortColumn != 'T' || !m.descending {
		t.Fatal("sorting Config changed Runs")
	}
}

func TestConfigSortBindings(t *testing.T) {
	m := sample()
	m.keybindings = readBindings(t, "keybindings:\n  sort-key: Shift+Y\n  sort-source: Shift+U\n")
	m.switchTo(configView)
	typeText(m, "YS")
	if v := render(t, m, 80, 24); !strings.Contains(v, "KEY↑") || !strings.Contains(v, "Shift+U") {
		t.Fatal(v)
	}
	typeText(m, "/keybindings.")
	press(m, tcell.KeyEnter)
	typeText(m, "UK")
	if v := render(t, m, 80, 24); !strings.Contains(v, "SOURCE↑") || !strings.Contains(v, "Shift+Y") || !strings.Contains(v, "Shift+U") {
		t.Fatal(v)
	}
}

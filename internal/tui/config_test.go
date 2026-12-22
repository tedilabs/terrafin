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

func TestConfigSharedLimit(t *testing.T) {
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

package tui

import (
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
	d "github.com/tedilabs/terrafin/internal/daemon"
	"github.com/tedilabs/terrafin/internal/project"
)

func TestRescanUsesNewCatalog(t *testing.T) {
	for _, removed := range []bool{false, true} {
		m := sample()
		m.snap.All = true
		fresh := m.snap
		fresh.Catalog.Projects = append([]project.Project{}, m.snap.Catalog.Projects...)
		if removed {
			fresh.Catalog.Projects = fresh.Catalog.Projects[1:]
		} else {
			m.snap.Catalog.Projects[0].Problem = "invalid main.tf"
		}
		m.polling = true // A regular poll is already in flight.
		loads := 0
		var complete func(d.Response, error)
		m.send = func(r d.Request, reply func(d.Response, error)) {
			switch r.Op {
			case d.Rescan:
				reply(d.Response{}, nil)
			case d.Snapshot:
				complete = reply
			case d.Load:
				loads++
			}
		}
		press(m, tcell.KeyCtrlR)
		if complete == nil || loads != 0 {
			t.Fatal("rescan must wait for its own fresh snapshot")
		}
		complete(d.Response{Snapshot: fresh}, nil)
		if removed && (m.view != projects || m.root != "" || loads != 0) {
			t.Fatal("reloaded a removed root")
		}
		if !removed && (m.view != workspaces || loads != 1) {
			t.Fatal("repaired project was not loaded")
		}
	}
}

func TestRemovedProjectDoesNotTurnTypingIntoActions(t *testing.T) {
	m := sample()
	typeText(m, "j /de")
	fresh := m.snap
	fresh.Catalog.Projects = fresh.Catalog.Projects[1:]
	m.scanned(d.Response{Snapshot: fresh}, nil)
	typeText(m, "p")
	if m.view != projects || m.input == nil || m.dialog != nil || m.filter != "p" {
		t.Fatal("rescan must keep keystrokes in the filter")
	}
	press(m, tcell.KeyEsc)
	if m.filter != "" || len(m.marked) > 0 {
		t.Fatal("marks leaked into another view")
	}
}

func TestDiscoveryRecoveryHints(t *testing.T) {
	m := sample()
	delete(m.snap.Workspaces, m.root)
	m.snap.Catalog.Projects[0].Problem = "invalid main.tf"
	for _, size := range [][2]int{{80, 24}, {120, 32}} {
		for _, view := range []string{projects, workspaces} {
			m.view = view
			v := render(t, m, size[0], size[1])
			if strings.Count(v, "invalid main.tf") != 1 || !strings.Contains(v, "Ctrl+R") || strings.Contains(v, "p Plan") || strings.Contains(v, "d Destroy") {
				t.Fatal(v)
			}
		}
	}
	m.filter = "nothing"
	for _, view := range []string{projects, workspaces, runs} {
		m.view = view
		v := render(t, m, 80, 24)
		if strings.Count(v, "No matches") != 1 || !strings.Contains(v, "Clear filter") || strings.Contains(v, "p Plan") || strings.Contains(v, "t Timeline") != (view == runs) {
			t.Fatal(v)
		}
	}
}

func TestEmptyResumeOffersReachableFirstStep(t *testing.T) {
	for _, view := range []string{runs, projects, workspaces, modules, providers} {
		m := sample()
		m.snap.Catalog, m.snap.Workspaces = project.Catalog{}, nil
		m.view, m.root = view, ""
		m.dependencies = &dependencyPage{}
		for _, w := range []int{38, 80} {
			v := render(t, m, w, 9)
			if !strings.Contains(v, "terrafin -a") || strings.Contains(v, "Ctrl+R") || strings.Contains(v, "Ctrl+L") || strings.Contains(v, "Consumers") {
				t.Fatal(v)
			}
		}
		press(m, tcell.KeyCtrlR)
		if !strings.Contains(m.banner, "terrafin -a") {
			t.Fatal(m.banner)
		}
		m.snap.Total = 2
		m.banner = ""
		if view != runs {
			if v := render(t, m, 38, 9); !strings.Contains(v, ":runs") || !strings.Contains(v, "Ctrl+L") || strings.Contains(v, "Rescan") {
				t.Fatal(v)
			}
		}
	}
}

func TestMissingConfigurationSuggestsScanWithoutAutomaticDiscovery(t *testing.T) {
	m := sample()
	dir := t.TempDir()
	catalog, err := project.Scan(t.Context(), dir, false)
	if err != nil {
		t.Fatal(err)
	}
	m.snap.Catalog, m.root = catalog, dir
	m.load(dir)
	for _, w := range []int{38, 80} {
		v := render(t, m, w, 9)
		if !strings.Contains(v, "terrafin -a") || strings.Contains(v, "Fix the configuration") {
			t.Fatal(v)
		}
	}
	typeText(m, "?")
	if v := render(t, m, 38, 9); !strings.Contains(v, "terrafin -a") {
		t.Fatal(v)
	}
}

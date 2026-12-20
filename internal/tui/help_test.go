package tui

import (
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
	tf "github.com/tedilabs/terrafin/internal/terraform"
)

func TestGuideFollowsFocusAndRole(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	check := func(m *model, w, h int, want, avoid []string) {
		t.Helper()
		typeText(m, "?")
		v := render(t, m, w, h)
		for _, term := range want {
			if !strings.Contains(v, term) {
				t.Fatalf("missing %q\n%s", term, v)
			}
		}
		for _, term := range avoid {
			if strings.Contains(v, term) {
				t.Fatalf("misleading %q\n%s", term, v)
			}
		}
		press(m, tcell.KeyEsc)
	}
	m := parallelSample()
	typeText(m, "t")
	if v := render(t, m, 64, 18); !strings.Contains(v, "? Keys") {
		t.Error(v)
	}
	check(m, 64, 18, []string{"Timeline", "Next failure", "Latest retry", "Retry", "Inspect one plan", "Compare", "Cancel", "PgDn"}, []string{"Refresh", "Destroy", "Replace"})
	typeText(m, "3")
	check(m, 80, 24, []string{"Run log", "Filter log", "Follow", "Esc"}, []string{"Retry", "Refresh", "Destroy"})
	m = sample()
	m.view = stateView
	m.state.resources = []tf.Resource{{Address: "terraform_data.replica"}}
	check(m, 68, 20, []string{"State", "Destroy targeted", "Forget one binding", "keep the object", "Move", "Replace", "Destroy plan only"}, []string{"Retry", "Refresh", "Upgrade"})
	m = sample()
	check(m, 80, 24, []string{"Inspect state", "refresh-only"}, []string{"Delete one empty", "remote state lock", "Retry"})
	m.cursor[workspaces] = "dev"
	m.snap.Session.Workspaces[m.root][1].Backend = "s3"
	check(m, 80, 24, []string{"Delete one empty", "remote state lock"}, nil)
	m.snap.ReadOnly = true
	avoid := []string{"Apply", "Destroy", "Replace", "Forget", "Upgrade", "Unlock"}
	check(m, 80, 24, []string{"Read only", ":runs", ":sessions"}, avoid)
	m.snap.ControlAvailable = true
	check(m, 64, 18, []string{"Take control", "Tab", "Enter"}, avoid)
	m.history = "other"
	m.view = runs
	check(m, 120, 32, []string{"History", "Read only", "Sessions"}, append(avoid, "Take control"))
	m = sample()
	m.view, m.picker = sessions, true
	check(m, 64, 18, []string{"Resume", "read-only", "path", "Quit"}, avoid)
}

func TestGuideExplainsHowToRecoverAnEmptyList(t *testing.T) {
	m := sample()
	check := func(hint string) {
		t.Helper()
		typeText(m, "?")
		v := render(t, m, 64, 18)
		if !strings.Contains(v, hint) || strings.Contains(v, "Inspect state") || strings.Contains(v, "Destroy") || strings.Contains(v, "Plan changes") || strings.Contains(v, "Format files") {
			t.Errorf("expected recovery hint %q\n%s", hint, v)
		}
		press(m, tcell.KeyEsc)
	}
	m.filter = "nomatch"
	check("Clear the list filter")
	if m.filter != "nomatch" {
		t.Fatal("help changed the query")
	}
	m.filter = ""
	delete(m.snap.Session.Workspaces, m.root)
	check("Reload workspaces")
	m.snap.Session.Catalog.Projects[0].Problem = "invalid configuration"
	check("Rescan after correcting the project")
	m.view = projects
	check("Rescan after correcting the project")
}

func TestGuideDoesNotChangeTargetOrSplitActions(t *testing.T) {
	m := sample()
	m.cursor[workspaces] = "prod"
	typeText(m, " ?")
	for _, w := range []int{38, 48, 64, 80, 118} {
		typeText(m, "g")
		if v := render(t, m, w, 18); !strings.Contains(v, "Workspaces") {
			t.Fatal(v)
		}
		typeText(m, "G")
		v := render(t, m, w, 18)
		if !strings.Contains(v, "--resume") {
			t.Fatal(v)
		}
		for _, line := range strings.Split(v, "\n") {
			if width(line) > w {
				t.Fatal(line)
			}
		}
	}
	typeText(m, "pdD")
	press(m, tcell.KeyEsc)
	if m.help || m.dialog != nil || m.cursor[workspaces] != "prod" || len(m.marked) != 1 {
		t.Fatal("guide lost selection or executed an action")
	}
}

func TestStateDoesNotRouteKeysToWholeProject(t *testing.T) {
	m := sample()
	m.view = stateView
	m.state = stateTable{target: m.snap.Session.Workspaces[m.root][1], resources: []tf.Resource{{Address: "terraform_data.instance"}}}
	for _, key := range []string{"r", "i", "u", "f", "v"} {
		typeText(m, key)
		if m.dialog != nil || m.view != stateView {
			t.Fatalf("%s opened a broader operation from a single instance", key)
		}
	}
}

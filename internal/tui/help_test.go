package tui

import (
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
	tf "github.com/tedilabs/terrafin/internal/terraform"
)

func TestGuideFollowsFocusAndArchive(t *testing.T) {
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
	if v := render(t, m, 64, 18); !strings.Contains(v, "? Help") {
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
	m.snap.Workspaces[m.root][1].Backend = "s3"
	check(m, 80, 24, []string{"Delete one empty", "remote state lock"}, nil)
	m = parallelSample()
	m.snap.Runs[0].Archived = m.now
	m.quick = archivedRuns
	check(m, 100, 32, []string{"archived runs", ":runs", "Open the selected log"}, []string{"Review the reported", "Cancel one", ":sessions"})
}

func TestEmptyTimelineHasAnExitHint(t *testing.T) {
	m := sample()
	m.switchTo(runs)
	typeText(m, "t")
	if !strings.Contains(render(t, m, 38, 9), "t Table") {
		t.Fatal("empty timeline hides its return shortcut")
	}
	typeText(m, "?")
	if !strings.Contains(render(t, m, 80, 24), "Show run table") {
		t.Fatal("missing exit from the empty timeline in help")
	}
}

func TestGuideMapsEachSortKeyToItsColumn(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	check := func(m *model, labels map[string]string) {
		t.Helper()
		typeText(m, "?")
		for _, w := range []int{38, 80, 118} {
			v := render(t, m, w, 24)
			if !strings.Contains(v, "Sort · repeat to reverse") {
				t.Fatal(v)
			}
			text := strings.Join(strings.Fields(v), " ")
			for key, label := range labels {
				if !strings.Contains(text, "Shift+"+key+" "+label) {
					t.Fatalf("missing Shift+%s for %s at %d\n%s", key, label, w, v)
				}
			}
		}
		press(m, tcell.KeyEsc)
	}

	m := parallelSample()
	runKeys := map[string]string{"I": "Run ID", "G": "Group", "T": "Target", "A": "Action", "S": "Status"}
	check(m, runKeys)
	typeText(m, "t")
	check(m, runKeys)
	m.cursor[runs] = "1"
	check(m, runKeys)
	typeText(m, "/not-found")
	press(m, tcell.KeyEnter)
	check(m, runKeys)
	m, _ = moduleFixture(t)
	moduleKeys := map[string]string{"M": "Module", "T": "Type", "V": "Version (Shift+D)", "L": "Latest", "P": "Projects", "W": "Workspaces"}
	check(m, moduleKeys)
	typeText(m, "/not-found")
	press(m, tcell.KeyEnter)
	check(m, moduleKeys)
	press(m, tcell.KeyEsc)
	typeText(m, "s?")
	if v := render(t, m, 80, 24); strings.Contains(v, "Shift+") {
		t.Fatal("scope picker does not sort", v)
	}
	m, _ = providerFixture(t)
	command(m, "providers")
	providerKeys := map[string]string{"N": "Provider name", "V": "Version constraint", "K": "Locked version", "L": "Latest", "P": "Projects", "W": "Workspaces"}
	check(m, providerKeys)
	typeText(m, "/not-found")
	press(m, tcell.KeyEnter)
	check(m, providerKeys)
	m.switchTo(configView)
	configKeys := map[string]string{"K": "Key", "S": "Source"}
	check(m, configKeys)
	typeText(m, "/not-found")
	press(m, tcell.KeyEnter)
	check(m, configKeys)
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
	delete(m.snap.Workspaces, m.root)
	check("Reload workspaces")
	m.snap.Catalog.Projects[0].Problem = "invalid configuration"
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
		press(m, tcell.KeyEnd)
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
	m.state = stateTable{target: m.snap.Workspaces[m.root][1], resources: []tf.Resource{{Address: "terraform_data.instance"}}}
	for _, key := range []string{"r", "i", "u", "f", "v"} {
		typeText(m, key)
		if m.dialog != nil || m.view != stateView {
			t.Fatalf("%s opened a broader operation from a single instance", key)
		}
	}
}

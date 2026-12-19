package tui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/tedilabs/terrafin/internal/core"
	tf "github.com/tedilabs/terrafin/internal/terraform"
)

func TestOlderDaemonDoesNotShowEndlessChecks(t *testing.T) {
	m := sample()
	m.snap.SupportsInventory = false
	v := render(t, m, 80, 24)
	if strings.Contains(v, "checking") || !strings.Contains(v, "OLD DAEMON") || !strings.Contains(v, "30s") || !strings.Contains(v, "Enter State") {
		t.Fatal(v)
	}
}

func TestInventoryReadableWithAndWithoutRuns(t *testing.T) {
	m := sample()
	targets := m.snap.Session.Workspaces[m.root]
	targets[2].Current = true
	m.snap.Inventory = map[string]map[string]core.InventoryStatus{m.root: {
		"default": {Ready: true, Empty: true},
		"dev":     {Ready: true, Serial: 0, Managed: 2},
		"prod":    {Ready: true, Serial: 42, Managed: 235, Cached: true},
		"stage":   {Problem: "access denied"},
	}}
	for i := 4; i < 11; i++ {
		targets = append(targets, tf.Target{Root: m.root, Workspace: fmt.Sprintf("test-%d", i)})
	}
	m.snap.Session.Workspaces[m.root] = targets
	view := render(t, m, 80, 24)
	for _, text := range []string{"MANAGED", "SERIAL", "STATE", "test-10", "prod *", "235", "237 managed", "cached", "error", "empty"} {
		if !strings.Contains(view, text) {
			t.Errorf("missing %s\n%s", text, view)
		}
	}
	if strings.Contains(view, "idle") || strings.Contains(view, "RESULT") {
		t.Error("unnecessary empty run columns")
	}
	for i, values := range [][]string{{"default", "0", "—", "empty"}, {"dev", "2", "0", "checked"}, {"prod *", "235", "42", "cached"}, {"stage", "—", "—", "error"}} {
		if got := strings.Fields(strings.Trim(strings.Split(view, "\n")[4+i], "│ ›")); strings.Join(got, " ") != strings.Join(values, " ") {
			t.Errorf("wrong row %d %q", i, got)
		}
	}
	addPlans(m, tf.Plan, 3)
	m.setSnapshot(m.snap)
	m.cursor[workspaces] = "prod"
	for _, w := range []int{80, 110, 138} {
		view = render(t, m, w, 24)
		for _, text := range []string{"RUN", "RESULT", "235", "42", "#3 plan", "review", "Current Terraform workspace"} {
			if !strings.Contains(view, text) {
				t.Fatalf("missing %s at %d\n%s", text, w, view)
			}
		}
	}
	if got := render(t, m, 38, 9); !strings.Contains(got, "235") || !strings.Contains(got, "prod") {
		t.Fatal(got)
	}
	for w := 36; w <= 170; w++ {
		cols := workspaceColumns(w, m.rows(false))
		if cols[0].size < 10 {
			t.Errorf("workspace column is only %d cells at width %d", cols[0].size, w)
		}
	}
}

package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	tf "github.com/tedilabs/terrafin/internal/terraform"
)

func TestReviewKeepsTheTargetBesideItsTable(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	m := sample()
	m.snap.Session.Workspaces[m.root][3].VarFile = "stage.tfvars"
	addPlans(m, tf.Plan, 4)
	m.snap.Session.Runs[3].Counts = tf.Counts{Add: 1, Remove: 2, Forget: 3}
	m.view = runs
	typeText(m, "aG")
	item := &m.dialog.review.items[3]
	item.seen, item.included = true, true
	for _, size := range [][2]int{{48, 14}, {80, 24}, {124, 40}} {
		v := render(t, m, size[0], size[1])
		for _, want := range []string{"network/stage", "stage.tfvars", "This plan", "Selection (1)", "Destroy 2", "Forget 3", "Space Exclude", "Tab Review", "1h0m0s"} {
			if !strings.Contains(v, want) {
				t.Fatalf("missing %q at %v\n%s", want, size, v)
			}
		}
		row, detail := -1, -1
		for i, line := range strings.Split(v, "\n") {
			if strings.Contains(line, "[x] #4") {
				row = i
				if !strings.Contains(line, "stage") || strings.Contains(line, "…/stage") {
					t.Fatal(line)
				}
			}
			if strings.Contains(line, "Review  /") && strings.Contains(line, "…") {
				t.Fatal("clipped title")
			}
			if strings.Contains(line, "stage/terraform.tfstate") {
				detail = i
			}
			if width(line) > size[0] {
				t.Fatal(line)
			}
		}
		if row < 0 || detail <= row || detail-row > 4 {
			t.Fatalf("target separated from its plan at %v\n%s", size, v)
		}
	}
	render(t, m, 48, 14)
	press(m, tcell.KeyPgUp)
	if m.dialog.review.cursor == 3 {
		t.Fatal("review did not page")
	}
}

func TestReviewWarnsAboutAnExpiredInclusionBeforeApproval(t *testing.T) {
	m := sample()
	addPlans(m, tf.Plan, 2)
	m.view = runs
	typeText(m, "a")
	for i := range m.dialog.review.items {
		item := &m.dialog.review.items[i]
		item.seen, item.included = true, true
	}
	m.snap.Session.Runs[0].Expires = m.now.Add(-time.Second)
	v := render(t, m, 80, 24)
	if !strings.Contains(v, "Remove unavailable") || strings.Contains(v, "Tab Review") || strings.Contains(v, "-1s") {
		t.Fatal(v)
	}
	press(m, tcell.KeyTab)
	if m.dialog.focused {
		t.Fatal("stale quantities entered final confirmation")
	}
	typeText(m, "g ")
	press(m, tcell.KeyTab)
	if !m.dialog.focused {
		t.Fatal("fresh selection must remain usable")
	}
}

package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/tedilabs/terrafin/internal/core"
	tf "github.com/tedilabs/terrafin/internal/terraform"
)

func TestQuickPickersAndReset(t *testing.T) {
	m := sharedSample()
	m.snap.Run(3).Action = tf.Apply
	m.snap.Run(4).Action = tf.Destroy
	m.snap.Run(56).Action = tf.Refresh
	m.snap.Run(58).Action = tf.Apply
	typeText(m, "479Iw3x12")
	if len(m.runRows()) != 6 || m.filters.Window != time.Hour || m.filters.Plan || m.filters.Apply {
		t.Fatal("draft changed results", m.filters)
	}
	press(m, tcell.KeyEnter)
	if got := m.runRows(); len(got) != 4 || got[0].ID != 2 || got[1].ID != 3 || got[2].ID != 57 || got[3].ID != 58 {
		t.Fatal("expected active or issue, plan or apply", m.filters, len(got))
	}
	committed := m.filters
	typeText(m, "x03")
	press(m, tcell.KeyEsc)
	typeText(m, "wl")
	press(m, tcell.KeyEsc)
	if m.filters != committed || m.archiveQuery().Filters != committed {
		t.Fatal("cancel changed live or archived results")
	}
	typeText(m, "6")
	if got := m.runRows(); len(got) != 1 || got[0].ID != 58 || m.filters != committed {
		t.Fatal("ARCHIVED lost the other filters")
	}
	typeText(m, "x0")
	press(m, tcell.KeyRight)
	press(m, tcell.KeyRight)
	typeText(m, " ")
	press(m, tcell.KeyEnter)
	if len(m.runRows()) != 1 || !m.filters.Apply || m.filters.Plan {
		t.Fatal("space must toggle the focused action")
	}
	typeText(m, "w")
	press(m, tcell.KeyLeft)
	press(m, tcell.KeyEnter)
	if m.filters.Window != 30*time.Minute {
		t.Fatal(m.filters)
	}
	typeText(m, "/failed")
	press(m, tcell.KeyEnter)
	typeText(m, "0")
	if m.filters != (core.RunFilter{}) || m.quick != openRuns || m.filter != "failed" || m.sortColumn != 'I' || len(m.runRows()) != 1 || m.runRows()[0].ID != 56 {
		t.Fatal("reset must keep search and sort", m.filters, m.filter, m.sortColumn)
	}
}

func TestQuickWindowAgesWithoutAnotherSnapshot(t *testing.T) {
	m := parallelSample()
	for i, d := range []time.Duration{15 * time.Minute, 30 * time.Minute, time.Hour, 3 * time.Hour, 12 * time.Hour, 24 * time.Hour, 0} {
		typeText(m, "w"+string("1234560"[i]))
		if m.filters.Window != d {
			t.Fatal(i, m.filters)
		}
	}
	typeText(m, "w1")
	if len(m.runRows()) != 5 {
		t.Fatal("missing recent activity")
	}
	end := m.snap.Run(5).Ended.Add(15 * time.Minute)
	m.now = end.Add(-time.Nanosecond)
	if len(m.runRows()) != 5 {
		t.Fatal("expired early")
	}
	m.now = end
	if len(m.runRows()) != 4 || !m.runList.nextChange.Equal(m.snap.Run(1).Ended.Add(15*time.Minute)) {
		t.Fatal("cached row did not expire")
	}
	m.now = m.runList.nextChange
	if len(m.runRows()) != 3 || !m.runList.nextChange.IsZero() || m.activity().review != 1 {
		t.Fatal("the filter should affect idle reviews but preserve the global count")
	}
}

func TestQuickPickerIsolatesShortcuts(t *testing.T) {
	m := sharedSample()
	typeText(m, "x")
	m.paste = true
	typeText(m, "123")
	press(m, tcell.KeyEnter)
	m.paste = false
	m.key(tcell.NewEventKey(tcell.KeyRune, '1', tcell.ModCtrl))
	typeText(m, "8acA/:t")
	press(m, tcell.KeyEnter)
	if m.filters != (core.RunFilter{}) || m.focus != list || m.dialog != nil || m.input != nil || m.timeline || m.sortColumn != 0 {
		t.Fatal("picker leaked a shortcut")
	}
	typeText(m, "/w3x2")
	press(m, tcell.KeyEnter)
	if m.filter != "w3x2" || m.filters != (core.RunFilter{}) {
		t.Fatal("expected literal text")
	}
}

func TestQuickBarNarrowAndWide(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	for _, w := range []int{38, 39, 40, 44, 48, 60, 79, 80, 88, 96, 100, 108, 118, 160} {
		m := sharedSample()
		typeText(m, "479w5x123")
		check := func(terms ...string) {
			t.Helper()
			screen := strings.Split(render(t, m, w, 9), "\n")
			n := 1
			if w < 80 {
				n++
			}
			if m.picker != nil && (strings.Contains(screen[0], "Keys") || strings.Contains(screen[0], "Explorer") || !strings.Contains(screen[0], map[bool]string{true: "1–3 Toggle", false: "0–6 Set"}[m.picker.action])) {
				t.Fatalf("misleading picker shortcuts at %d: %q", w, screen[0])
			}
			bar := strings.Join(screen[1:n+1], " ")
			for _, term := range terms {
				if !strings.Contains(bar, term) || strings.Contains(bar, "…") || !strings.Contains(screen[n+1], "2 Runs") {
					t.Fatalf("missing %q at %d\n%s", term, w, strings.Join(screen, "\n"))
				}
			}
		}
		check("[1 Plan]", "[2 Apply]", "[3 Destroy]", "0 Any")
		press(m, tcell.KeyEnter)
		check("[4 ALL]", "[7 ACTIVE]", "[9 ISSUES]", "w 12h", "x P")
		typeText(m, "w")
		check("0 Any", "1 15m", "2 30m", "3 1h", "4 3h", "[5 12h]", "6 1d")
	}
}

func TestQuickFiltersKeepTextAndReviewScopeVisible(t *testing.T) {
	m := sample()
	addPlans(m, tf.Plan, 4)
	m.view = runs
	m.snap.Run(1).Status = core.Used
	m.snap.Run(3).Status = core.Used
	typeText(m, "8/dev")
	press(m, tcell.KeyEnter)
	v := render(t, m, 118, 24)
	title := strings.Split(v, "\n")[2]
	if !strings.Contains(title, "2 Runs · 1/4") || !strings.Contains(title, "Apply #2 now") || !strings.HasSuffix(title, "─ /dev ─╮") || !strings.Contains(v, "Review G1 (2 pending)") {
		t.Fatal(v)
	}
	typeText(m, "tS0")
	if v := render(t, m, 38, 14); !strings.HasSuffix(strings.Split(v, "\n")[3], "─ /dev ─╮") {
		t.Fatal(v)
	}
}

func TestEmptyRunRecoveryPreservesFilterContext(t *testing.T) {
	m := sharedSample()
	m.snap.Run(58).Group = 58
	typeText(m, "6t0")
	if v := render(t, m, 38, 9); !strings.Contains(v, "G58") || !strings.Contains(v, "* All groups") {
		t.Fatal(v)
	}
	typeText(m, "*68/archived-api")
	press(m, tcell.KeyEnter)
	if v := render(t, m, 38, 9); !strings.Contains(v, "5 OPEN") || !strings.Contains(v, "reviews") {
		t.Fatal(v)
	}
	typeText(m, "9")
	if len(m.runRows()) != 1 {
		t.Fatal("archived issues hidden by review")
	}
	typeText(m, "89x2")
	press(m, tcell.KeyEnter)
	if v := render(t, m, 38, 9); !strings.Contains(v, "Esc Clear text") || !strings.Contains(v, "0 Reset filters") {
		t.Fatal(v)
	}
	m = sharedSample()
	m.snap.Runs = m.snap.Runs[7:]
	m.snap.Total = 1
	typeText(m, "6t0")
	if v := render(t, m, 38, 9); !strings.Contains(v, "6 Archived") {
		t.Fatal(v)
	}
}

func TestMixedRunScopesMarkArchivedRows(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	m := sharedSample()
	typeText(m, "4")
	m.cursor[runs] = "58"
	for _, key := range []string{"", "t"} {
		typeText(m, key)
		for _, w := range []int{48, 83, 114} {
			v := render(t, m, w, 14)
			if !strings.Contains(v, "A#58") || strings.Contains(v, "A#56") || !strings.Contains(v, "failed") {
				t.Fatal(v)
			}
		}
	}
}

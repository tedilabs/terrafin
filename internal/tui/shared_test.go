package tui

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/tedilabs/terrafin/internal/core"
	d "github.com/tedilabs/terrafin/internal/daemon"
	tf "github.com/tedilabs/terrafin/internal/terraform"
)

func sharedSample() *model {
	m := parallelSample()
	for i, status := range []core.Status{core.Failed, core.Interrupted, core.Failed} {
		r := m.snap.Runs[4]
		r.ID, r.Status, r.Unresolved = 56+i, status, i == 1
		r.Group = 56
		r.Job.Target.Root = "/work/archived-api"
		if i == 2 {
			r.Archived = m.now.Add(-time.Minute)
		}
		m.snap.Runs = append(m.snap.Runs, r)
	}
	m.snap.Total = len(m.snap.Runs)
	return m
}

func TestPowerlineAndQuickFilter(t *testing.T) {
	for _, plain := range []string{"", "1"} {
		t.Setenv("NO_COLOR", plain)
		m := sharedSample()
		for _, view := range []string{projects, workspaces, stateView, runs} {
			m.view = view
			for _, w := range []int{38, 48, 52, 59, 60, 64, 74, 80, 96, 120, 172} {
				screen := strings.Split(render(t, m, w, 24), "\n")
				header, status := screen[0], screen[23]
				if !strings.HasPrefix(status, " "+strings.ToUpper(view)+" ") || strings.Contains(header, "running") || strings.Contains(header, "1 check") || strings.Contains(header, ":parallel") {
					t.Fatalf("%d header %q, status %q", w, header, status)
				}
				if w >= 80 {
					for _, label := range []string{"8 runs", "1 review", "1 failed", "1 check", "1 queued", "running", "10"} {
						if !strings.Contains(status, label) {
							t.Fatalf("%s missing at %d in %q", label, w, status)
						}
					}
				}
				if !strings.Contains(header, "terrafin  dev-0123456") || strings.Contains(header, "infra") || strings.Contains(header, "All projects") {
					t.Fatal("expected build beside application name", header)
				}
				scope := "infra"
				if view == runs {
					scope = "All projects"
				}
				if w >= 64 && !strings.Contains(status, scope) {
					t.Fatalf("%d missing %q in %q", w, scope, status)
				}
				if strings.Contains(status, "Shared") || strings.Count(status, "▶")+strings.Count(status, ">") != 2 {
					t.Fatal(status)
				}
				if view != runs {
					continue
				}
				quick := screen[1]
				if w < 80 {
					quick += screen[2]
				}
				for _, label := range []string{"4 ALL", "[5 OPEN]", "6 ARCHIVED", "7 ACTIVE", "8 REVIEW", "9 ISSUES", "w Time", "x Act", "0 "} {
					if !strings.Contains(quick, label) {
						t.Fatalf("missing %q at %d in %q", label, w, quick)
					}
				}
				if w >= 110 && !strings.Contains(quick, "Quick Filter") || strings.Contains(header, "/ Find") {
					t.Fatal(header, quick)
				}
			}
		}
		typeText(m, "6")
		for _, key := range []string{":parallel 5", "/archived", "?", "3"} {
			typeText(m, key)
			v := strings.Split(render(t, m, 80, 24), "\n")
			if strings.Contains(v[22], "? Help") != (key == "3") {
				t.Fatalf("wrong Help availability after %q: %s", key, v[22])
			}
			if !strings.Contains(v[23], "RUNS") || !strings.Contains(v[23], "1 check") || !strings.Contains(v[23], "8 runs") {
				t.Fatal(v[23])
			}
			if key[0] == ':' && (!strings.HasPrefix(v[2], "│ "+key) ||
				!strings.Contains(v[4], "[6 ARCHIVED]") || strings.Contains(v[22], key)) {
				t.Fatalf("expected command above Quick Filter\n%s", strings.Join(v, "\n"))
			}
			if key[0] == '/' && !strings.HasPrefix(v[22], " "+key) {
				t.Fatal(v[22])
			}
			press(m, tcell.KeyEsc)
		}
	}
}

func TestTerminalSymbolsAndScope(t *testing.T) {
	for _, plain := range []string{"", "1"} {
		t.Setenv("NO_COLOR", plain)
		m := sharedSample()
		m.view = workspaces
		m.snap.Catalog.Root = "/home/서울-테스트"
		for _, nerd := range []bool{false, true} {
			m.nerdFont = nerd
			for _, w := range []int{38, 48, 80, 120} {
				screen := strings.Split(render(t, m, w, 24), "\n")
				footer := screen[23]
				if strings.Contains(footer, "\ue0b0") != nerd || strings.Contains(footer, "\uf04b") != nerd {
					t.Fatalf("wrong glyphs for Nerd Font %t in %q", nerd, footer)
				}
				if w >= 80 && !strings.Contains(footer, "서울-테스트") {
					t.Fatal("lost the checkout scope", footer)
				}
				if w == 120 && (strings.Contains(screen[2], "\uf07c") != nerd || strings.Contains(footer, "\uf071 1") != nerd) {
					t.Fatal("wrong tree or recovery symbols", screen[2], footer)
				}
				if w == 38 && !nerd && (!strings.Contains(footer, "●2/10") || !strings.Contains(footer, "!1")) {
					t.Fatal("missing compact execution or recovery count", footer)
				}
				m.snap.Warning = "disk full"
				alert := strings.Split(render(t, m, w, 24), "\n")[23]
				if !strings.Contains(alert, "LOG") || !strings.Contains(alert, "2/10") && !strings.Contains(alert, "2 running") ||
					!strings.Contains(alert, "!1") && !strings.Contains(alert, "\uf071 1") && !strings.Contains(alert, "1 check") {
					t.Fatal("log errors must not hide running or unresolved counts", alert)
				}
				m.snap.Warning = ""
			}
		}
	}
}

func TestReviewHidesUnderlyingListSelection(t *testing.T) {
	m := sample()
	m.view = runs
	addPlans(m, tf.Plan, 4)
	m.cursor[runs] = "1"
	typeText(m, "a")
	press(m, tcell.KeyEnd)
	screen := strings.Split(render(t, m, 118, 24), "\n")
	if !strings.Contains(screen[23], "RUNS") || !strings.Contains(screen[23], "4 review") || strings.Contains(screen[23], "#1") {
		t.Fatal("stale run ID in review", screen[23])
	}
}

func TestQuickScopesSearchAndSortAreIndependent(t *testing.T) {
	m := sharedSample()
	ids := func(want ...int) {
		t.Helper()
		var got []int
		for _, r := range m.runRows() {
			got = append(got, r.ID)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
	ids(57, 56, 5, 4, 3, 2, 1)
	typeText(m, "7")
	ids(4, 3, 2)
	typeText(m, "8")
	ids(4, 3, 2, 1)
	typeText(m, "7")
	ids(1)
	typeText(m, "89I")
	ids(56, 57)
	typeText(m, "/FaIlEd")
	press(m, tcell.KeyEnter)
	ids(56)
	typeText(m, "6")
	ids(58)
	typeText(m, "4")
	ids(56, 58)
	typeText(m, "I")
	ids(58, 56)
	typeText(m, "5")
	ids(56)
	if m.filter != "FaIlEd" || m.sortColumn != 'I' || !m.descending {
		t.Fatal("lost search or ordering")
	}
	press(m, tcell.KeyEsc)
	typeText(m, "/archived")
	press(m, tcell.KeyEnter)
	ids(57, 56)
	typeText(m, "/")
	press(m, tcell.KeyCtrlU)
	typeText(m, "#56")
	press(m, tcell.KeyEnter)
	ids(56)
	typeText(m, "6")
	ids()
	typeText(m, "4")
	ids(56)
	typeText(m, "t")
	if !m.timeline || m.quick != allRuns || m.filter != "#56" || m.runGroup != 56 {
		t.Fatal("layout lost its query")
	}
	typeText(m, "6")
	ids()
	typeText(m, "5")
	ids(56)
	press(m, tcell.KeyEsc)
	ids(57, 56)
	if m.quick != openRuns || !m.timeline {
		t.Fatal("Esc reset quick filter or timeline")
	}
}

func TestDigitsDoNotEscapeInputsOrModifiers(t *testing.T) {
	m := sharedSample()
	m.paste = true
	typeText(m, "6789")
	m.paste = false
	for _, mod := range []tcell.ModMask{tcell.ModAlt, tcell.ModCtrl} {
		ev := tcell.NewEventKey(tcell.KeyRune, '6', mod)
		m.key(ev)
		if m.quick != openRuns {
			t.Fatalf("modifier=%d event=%d", mod, ev.Modifiers())
		}
	}
	typeText(m, "$%^&*(")
	typeText(m, ":parallel 49")
	press(m, tcell.KeyEsc)
	m.confirm("Confirm", "body", "Confirm", true, func(string) { t.Fatal("sent confirmation") })
	m.dialog.challenge = "46789"
	typeText(m, "46789")
	if m.dialog.answer != "46789" {
		t.Fatal(m.dialog.answer)
	}
	press(m, tcell.KeyEsc)
	typeText(m, "3/6")
	press(m, tcell.KeyEnter)
	if m.quick != openRuns || m.logFilter != "6" || m.filter != "" {
		t.Fatalf("digits switched filter: quick=%d log=%q filter=%q focus=%d", m.quick, m.logFilter, m.filter, m.focus)
	}
	press(m, tcell.KeyEsc)
	press(m, tcell.KeyEsc)
	typeText(m, "GSATIFUPXDR")
	if m.dialog != nil || m.sortColumn != 'I' || m.quick != openRuns {
		t.Fatal("shifted letter executed an action")
	}
}

func TestPinnedLogSurvivesArchiveAndArchivedRunsAreReadOnly(t *testing.T) {
	m := sharedSample()
	m.cursor[runs] = "56"
	m.readLog()
	m.events = []core.Event{{Time: m.now, Line: "original failure"}}
	typeText(m, "3")
	if m.archiveQuery().Focus != 56 {
		t.Fatal("log not pinned")
	}
	next := m.snap
	next.Runs = slices.Clone(next.Runs)
	next.Run(56).Archived = m.now
	m.setSnapshot(next)
	m.readLog()
	if slices.ContainsFunc(m.runRows(), func(r *core.Run) bool { return r.ID == 56 }) {
		t.Fatal("pinned log changed OPEN membership")
	}
	v := render(t, m, 100, 26)
	for _, term := range []string{"Archived", "Log  #56", "original failure", "/work/archived-api", "terraform.tfstate"} {
		if !strings.Contains(v, term) {
			t.Fatalf("missing %q\n%s", term, v)
		}
	}
	press(m, tcell.KeyEsc)
	if m.archiveQuery().Focus != 0 || slices.ContainsFunc(m.runRows(), func(r *core.Run) bool { return r.ID == 56 }) {
		t.Fatal("run remained in OPEN")
	}
	typeText(m, "6")
	for _, key := range []string{"a", "r", "c", "!"} {
		typeText(m, key)
		if m.dialog != nil || !strings.Contains(m.banner, "read-only") {
			t.Fatalf("allowed %q on archived work", key)
		}
	}
	press(m, tcell.KeyEnter)
	if m.focus != preview {
		t.Fatal("archived log inaccessible")
	}
}

func TestResumeAndActiveWorkOpenRuns(t *testing.T) {
	for _, tc := range []struct {
		root   string
		status core.Status
		want   string
	}{
		{"", core.Clean, runs}, {"/infra", core.Running, runs}, {"/infra", core.Pending, runs}, {"/infra", core.Failed, projects},
	} {
		m := sample()
		m.snap.Runs = []core.Run{{ID: 33, Group: 33, Status: tc.status}}
		m.snap.RequestedLimit = 20
		other := m.send
		m.send = func(r d.Request, reply func(d.Response, error)) {
			if r.Op == d.Start {
				reply(d.Response{}, nil)
				return
			}
			other(r, reply)
		}
		m.begin(d.Request{Op: d.Start, Root: tc.root, All: tc.root != ""})
		if m.view != tc.want || m.boot || m.quick != openRuns || !strings.Contains(m.banner, "Run limit 10") {
			t.Fatalf("%q started on %s", tc.status, m.view)
		}
		typeText(m, ":sessions")
		if v := render(t, m, 80, 24); !strings.Contains(v, "Enter Open Runs") {
			t.Fatal(v)
		}
		press(m, tcell.KeyEnter)
		if m.view != runs || slices.Contains(m.matches(""), "sessions") {
			t.Fatal("legacy alias should only accept exact input")
		}
	}
}

func TestOpenRecordedRootRequiresASeparateChoice(t *testing.T) {
	m := sharedSample()
	m.cursor[runs] = "56"
	m.snap.Run(56).Revision = 9
	other := m.send
	var opened int
	m.send = func(r d.Request, reply func(d.Response, error)) {
		if r.Op == d.OpenTarget {
			opened++
			if r.Run != 56 || r.RunRevision != 9 {
				t.Fatal("stale open")
			}
			m.snap.Workspaces["/work/archived-api"] = []tf.Target{m.snap.Run(56).Job.Target}
			reply(d.Response{}, nil)
			return
		}
		other(r, reply)
	}
	typeText(m, "3")
	press(m, tcell.KeyEsc)
	press(m, tcell.KeyCtrlW)
	press(m, tcell.KeyEnter)
	if opened != 0 || m.dialog == nil || !strings.Contains(m.dialog.body, "/work/archived-api") {
		t.Fatal("opened unchecked project")
	}
	press(m, tcell.KeyTab)
	press(m, tcell.KeyEnter)
	if opened != 1 || m.view != workspaces || m.root != "/work/archived-api" {
		t.Fatal("did not open the selected run's checkout")
	}
}

func TestConflictJumpAndTargetDisambiguation(t *testing.T) {
	m := sharedSample()
	m.snap.Run(56).Job.Target.Root = "/one/api"
	m.snap.Run(57).Job.Target.Root = "/two/api"
	m.filters.Active = true
	m.filter = "prod"
	base := m.send
	m.send = func(req d.Request, reply func(d.Response, error)) {
		if req.Op == d.Submit {
			reply(d.Response{}, &core.Blocked{ID: 57, Message: "check #57"})
			return
		}
		base(req, reply)
	}
	m.dispatch(d.Request{Op: d.Submit}, nil)
	if m.dialog == nil || !m.dialog.focused {
		t.Fatal("missing jump to blocker")
	}
	press(m, tcell.KeyEnter)
	current, ok := m.current(false)
	if !ok || current.id != "57" || !strings.Contains(current.name, "two/api/") || !current.run.Unresolved {
		t.Fatal("wrong blocking run", current.id, current.name)
	}
}

func TestReviewAndLogKeepDistinctCheckoutLabels(t *testing.T) {
	m := sample()
	addPlans(m, tf.Plan, 1)
	m.view = runs
	a := m.snap.Runs[0]
	a.Job.Target.Root = "/one/api"
	b := a
	b.ID, b.Group, b.Job.Target.Root = 2, 2, "/outside/api"
	m.snap.Runs = []core.Run{a, b}
	m.cursor[runs] = "2"
	typeText(m, "a")
	m.setSnapshot(m.snap) // A poll while reviewing must retain the path.
	if v := render(t, m, 120, 24); strings.Count(v, "outside/api/default") < 2 {
		t.Fatal(v)
	}
	press(m, tcell.KeyEsc)
	typeText(m, "3")
	if v := render(t, m, 120, 24); !strings.Contains(v, "Log  #2  /  outside/api/default") {
		t.Fatal(v)
	}
	press(m, tcell.KeyEsc)
	m.snap.Catalog.Projects[0].Path, m.snap.Catalog.Projects[0].Name = a.Job.Target.Root, "."
	m.snap.Catalog.Projects[1].Path, m.snap.Catalog.Projects[1].Name = b.Job.Target.Root, "."
	m.snap.Runs = nil
	m.setSnapshot(m.snap)
	m.view, m.root = projects, b.Job.Target.Root
	for _, tree := range []bool{false, true} {
		rows := m.rows(tree)
		if len(rows) != 2 || rows[0].name != "one/api" || rows[1].name != "outside/api" {
			t.Fatal("ambiguous catalog", rows)
		}
	}
	m.view = workspaces
	if v := render(t, m, 120, 24); !strings.Contains(v, "Workspaces  /  outside/api") {
		t.Fatal(v)
	}
}

func TestArchivedTimelineFollowsWorkspaceAcrossPages(t *testing.T) {
	m := parallelSample()
	m.timeline, m.runGroup, m.quick = true, 1, archivedRuns
	m.snap.Runs = m.snap.Runs[:2]
	for i := range m.snap.Runs {
		r := &m.snap.Runs[i]
		r.Status, r.Archived = core.Clean, m.now
	}
	m.snap.ArchiveGroups = []int{1, 4}
	m.snap.Revision.Archive = m.archiveQuery()
	m.send = func(req d.Request, reply func(d.Response, error)) {
		if req.Op == d.Events {
			reply(d.Response{}, nil)
			return
		}
		if req.Op != d.Snapshot || req.Archive.Group != 4 {
			t.Fatal(req.Op, req.Archive)
		}
		next := m.snap
		next.Runs = slices.Clone(next.Runs)
		for i := range next.Runs {
			next.Runs[i].ID, next.Runs[i].Group = i+4, 4
		}
		next.Revision.Archive = req.Archive
		reply(d.Response{Snapshot: next}, nil)
	}
	typeText(m, "]")
	if m.cursor[runs] != "5" || m.logID != "5" {
		t.Fatal("switching archive pages lost dev", m.cursor[runs], m.logID)
	}
	typeText(m, "3[")
	if m.runGroup != 4 || m.logID != "5" {
		t.Fatal("timeline navigation replaced a focused log")
	}
}

func TestRecordedProjectExplainsCredentialsBeforeLoading(t *testing.T) {
	m := parallelSample()
	r := m.snap.Run(2)
	r.Job.Target.Root = "/" + strings.Repeat("long-directory/", 8) + "payments"
	r.Job.Target.Location = strings.Repeat("/network", 10)
	m.openRecorded(r, func() { t.Fatal("loaded a project") })
	v := render(t, m, 48, 14)
	if !strings.Contains(v, "this terminal's credentials") || !strings.Contains(v, "payments/dev") || !strings.Contains(v, "Load project") {
		t.Fatal(v)
	}
	press(m, tcell.KeyEnd)
	if v := render(t, m, 48, 14); !strings.Contains(v, "this terminal's credentials") {
		t.Fatal(v)
	}
}

func TestPlainRunFocusAndFilterHints(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	for _, size := range [][2]int{{38, 9}, {48, 14}, {80, 24}, {118, 32}} {
		m := parallelSample()
		for _, key := range []string{"3", "t3"} {
			typeText(m, key)
			v := render(t, m, size[0], size[1])
			if !strings.Contains(v, "▶ 3 Log") || !strings.Contains(v, "2 Runs") || strings.Contains(v, "›") || strings.Contains(v, "9 ISSUES") || strings.Contains(v, "x Act") || strings.Contains(v, "▶ 2 Runs") {
				t.Fatal(v)
			}
			typeText(m, "9x")
			if m.picker != nil || m.filters.Issues || m.focus != preview {
				t.Fatal("log keys changed the run list")
			}
			typeText(m, "2")
			v = render(t, m, size[0], size[1])
			if !strings.Contains(v, "▶ 2 Runs") || !strings.Contains(v, "9 ISSUES") || strings.Contains(v, "▶ 3 Log") {
				t.Fatal(v)
			}
		}
	}
}

func TestCompactStatusLegendKeepsSymbolsWithMeanings(t *testing.T) {
	for _, nerd := range []bool{false, true} {
		m := parallelSample()
		m.nerdFont = nerd
		typeText(m, "?")
		render(t, m, 38, 9)
		press(m, tcell.KeyEnd)
		v := render(t, m, 38, 9)
		for range 3 {
			press(m, tcell.KeyPgUp)
			v += render(t, m, 38, 9)
		}
		symbols := "Σ…○×!●"
		if nerd {
			symbols = "\uf03a\uf017\uf06e\uf00d\uf071\uf04b"
		}
		for i, label := range []string{"Runs", "Queued", "Review", "Failed", "Needs check", "Running/limit"} {
			if !strings.Contains(strings.Join(strings.Fields(v), " "), string([]rune(symbols)[i])+" "+label) {
				t.Fatal(label, v)
			}
		}
	}
}

func TestPlainFocusKeepsReverseVideo(t *testing.T) {
	c := canvas{plain: true}
	want := tcell.StyleDefault.Bold(true).Reverse(true)
	for _, st := range []tcell.Style{red.Bold(true).Reverse(true), bright.Background(selected)} {
		if got := c.style(st); got != want {
			t.Fatal("focused controls must stand out without color", got)
		}
	}
}

package tui

import (
	"slices"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
	d "github.com/tedilabs/terrafin/internal/daemon"
	tf "github.com/tedilabs/terrafin/internal/terraform"
)

func command(m *model, name string) {
	typeText(m, ":"+name)
	press(m, tcell.KeyEnter)
}

func TestMotionAcrossPanesAndReviews(t *testing.T) {
	m := sample()
	m.page = 4
	press(m, tcell.KeyCtrlD)
	if m.cursor[workspaces] != "prod" || m.dialog != nil {
		t.Fatal("half-page down opened an action or missed the target")
	}
	press(m, tcell.KeyCtrlU)
	if m.cursor[workspaces] != "default" || m.dialog != nil {
		t.Fatal("half-page up did not return to the top")
	}
	typeText(m, "3")
	m.limit = 12
	press(m, tcell.KeyCtrlD)
	if m.follow || m.scroll != 2 {
		t.Fatal("preview did not pause and scroll")
	}
	typeText(m, "?")
	render(t, m, 56, 16)
	press(m, tcell.KeyCtrlD)
	if m.helpPos != m.page/2 || m.scroll != 2 {
		t.Fatal("help did not take focus")
	}
	press(m, tcell.KeyEsc)
	m.compare(make([]reviewItem, 12))
	p := m.dialog
	p.page, p.limit = 6, 9
	press(m, tcell.KeyCtrlD)
	if p.review.cursor != 3 {
		t.Fatal("comparison did not move half a page")
	}
	p.focused = true
	press(m, tcell.KeyPgDn)
	press(m, tcell.KeyCtrlU)
	if p.offset != 3 || p.review.cursor != 3 {
		t.Fatal("focused summary scrolled the underlying selection")
	}
}

func TestCancelLeavesOnlyTheInnermostLayer(t *testing.T) {
	for _, cancel := range []func(*model){
		func(m *model) { press(m, tcell.KeyCtrlC) },
		func(m *model) { typeText(m, "q") },
		func(m *model) { press(m, tcell.KeyEsc) },
	} {
		m := parallelSample()
		typeText(m, "x1")
		cancel(m)
		if m.picker != nil || m.filters.Plan || m.quit {
			t.Fatal("picker cancellation changed the filter or detached")
		}
		typeText(m, "?")
		cancel(m)
		if m.help || m.quit {
			t.Fatal("help cancellation detached")
		}
		m.compare([]reviewItem{{}})
		m.dialog.focused = true
		cancel(m)
		if m.dialog == nil || m.dialog.focused || m.quit {
			t.Fatal("expected to return to selection")
		}
		cancel(m)
		if m.dialog != nil || m.quit {
			t.Fatal("expected to return to runs")
		}
	}
	m := sample()
	m.confirm("Move", "", "Inspect", false, func(string) { t.Fatal("submitted") })
	m.dialog.prompt = "Address"
	typeText(m, "q")
	if m.dialog == nil || m.dialog.answer != "q" {
		t.Fatal("prompt swallowed the letter q")
	}
	press(m, tcell.KeyCtrlC)
	if m.dialog != nil || m.quit {
		t.Fatal("canceling a prompt detached")
	}
	press(m, tcell.KeyCtrlC)
	if !m.quit {
		t.Fatal("Ctrl+C in the main view should detach")
	}
}

func TestMaintenanceCommandsRequireActionFocusAndFullName(t *testing.T) {
	m := sample()
	var jobs []tf.Job
	m.send = func(req d.Request, _ func(d.Response, error)) {
		if req.Op != d.Submit {
			t.Fatal(req.Op)
		}
		jobs = append(jobs, req.Batch.Jobs...)
	}
	typeText(m, "jxf")
	if m.dialog != nil || len(jobs) != 0 {
		t.Fatal("a retired shortcut started work")
	}
	typeText(m, "3")
	command(m, "delete-workspace")
	if m.input == nil || m.dialog != nil || len(jobs) != 0 {
		t.Fatal("accepted a command in Details")
	}
	press(m, tcell.KeyEsc)
	typeText(m, "2")
	command(m, "des")
	if m.input == nil || m.input.value != "destroy-plan" || m.dialog != nil {
		t.Fatal("a prefix must only complete an action")
	}
	press(m, tcell.KeyEnter)
	if m.dialog == nil || m.dialog.title != "Plan destruction" {
		t.Fatal("expected a destroy plan preview")
	}
	press(m, tcell.KeyEsc)
	command(m, "fmt")
	if m.dialog == nil || !strings.Contains(m.dialog.body, "in place") {
		t.Fatal("expected format confirmation")
	}
	press(m, tcell.KeyEsc)
	typeText(m, ":del")
	press(m, tcell.KeyTab)
	if m.input.value != "delete-workspace" || len(jobs) != 0 {
		t.Fatal("completion should only edit the command line")
	}
	press(m, tcell.KeyEnter)
	if len(jobs) != 1 || jobs[0].Action != tf.Delete || jobs[0].Target.Workspace != "dev" {
		t.Fatal(jobs)
	}
}

func TestScopedCommandCompletion(t *testing.T) {
	m := sample()
	check := func(name string, want bool) {
		t.Helper()
		if got := slices.Contains(m.matches(""), name); got != want {
			t.Errorf("expected %s available %t, got %v", name, want, m.matches(""))
		}
	}
	check("unlock", false)
	check("delete-workspace", false)
	typeText(m, "j")
	check("delete-workspace", true)
	m.snap.Workspaces[m.root][1].Backend = "s3"
	typeText(m, " j")
	check("unlock", true)
	typeText(m, " ")
	check("unlock", false)
	check("delete-workspace", false)
	check("destroy-plan", true)
	typeText(m, ":del")
	if v := render(t, m, 64, 15); !strings.Contains(v, "one workspace") || strings.Contains(v, "Enter Review") {
		t.Fatal(v)
	}
}

func TestCommandBoxWaitsForInput(t *testing.T) {
	m := sample()
	typeText(m, ":")
	empty := render(t, m, 80, 24)
	lines := strings.Split(empty, "\n")
	if !strings.HasPrefix(lines[1], "╭─ Command ") || !strings.HasSuffix(lines[1], "╮") ||
		!strings.HasPrefix(lines[2], "│ :") || !strings.HasSuffix(lines[2], "│") ||
		!strings.HasPrefix(lines[3], "╰─") || !strings.HasSuffix(lines[3], "╯") ||
		strings.Contains(empty, ":projects") || strings.Contains(empty, "Tab Complete") {
		t.Fatal(empty)
	}
	for _, k := range []tcell.Key{tcell.KeyTab, tcell.KeyBacktab, tcell.KeyUp, tcell.KeyDown, tcell.KeyEnter} {
		press(m, k)
		if m.input == nil || m.input.value != "" {
			t.Fatalf("key %v changed an empty command", k)
		}
	}
	typeText(m, "r")
	if v := render(t, m, 80, 24); !strings.Contains(v, ":runs") || strings.Contains(v, ":projects") {
		t.Fatal(v)
	}
	press(m, tcell.KeyBackspace2)
	if v := render(t, m, 80, 24); v != empty {
		t.Fatal(v)
	}
	typeText(m, "pr")
	press(m, tcell.KeyTab)
	press(m, tcell.KeyCtrlU)
	if v := render(t, m, 80, 24); v != empty {
		t.Fatal(v)
	}
}

func TestCommandsShowTheWholeActiveMatch(t *testing.T) {
	m := sample()
	typeText(m, "j:d")
	for _, w := range []int{38, 48, 80} {
		v := render(t, m, w, 12)
		lines := strings.Split(v, "\n")
		if !strings.Contains(lines[0], "terrafin") || !strings.HasPrefix(lines[2], "│ :d") || !strings.Contains(lines[2], "Tab") ||
			!strings.Contains(lines[4], ":destroy-plan") || !strings.Contains(lines[5], ":delete-workspace") {
			t.Fatal(v)
		}
	}
	press(m, tcell.KeyUp)
	if m.input.value != "delete-workspace" {
		t.Fatal(m.input.value)
	}
	v := render(t, m, 38, 9)
	if !strings.HasPrefix(strings.Split(v, "\n")[2], "│ :delete-workspace") ||
		!strings.Contains(v, "› :delete-workspace") || !strings.Contains(v, "dev") {
		t.Fatal(v)
	}
	press(m, tcell.KeyDown)
	if m.input.value != "destroy-plan" {
		t.Fatal("expected forward cycle")
	}
}

func TestLongCommandKeepsHeaderAndStatus(t *testing.T) {
	m := sample()
	before := render(t, m, 38, 9)
	typeText(m, ":"+strings.Repeat("x", 60))
	v := render(t, m, 38, 9)
	lines := strings.Split(v, "\n")
	if !strings.Contains(lines[0], "terrafin") || !strings.HasPrefix(lines[2], "│ :") ||
		!strings.Contains(lines[3], "Unknown command") || !strings.Contains(lines[8], "WORKSPACES") {
		t.Fatal(v)
	}
	press(m, tcell.KeyEsc)
	if v := render(t, m, 38, 9); v != before {
		t.Fatalf("Esc did not restore the workspace list\n%s", v)
	}
}

func TestCompactLimitAndBindingCompletion(t *testing.T) {
	m := sample()
	typeText(m, ":pa")
	press(m, tcell.KeyTab)
	typeText(m, "-4")
	if v := render(t, m, 38, 9); !strings.Contains(v, "Enter integer ≥1") {
		t.Fatal(v)
	}
	press(m, tcell.KeyEsc)
	m.view = stateView
	m.state.resources = []tf.Resource{{Address: "terraform_data.bar"}, {Address: "terraform_data.baz"}}
	press(m, tcell.KeyCtrlA)
	typeText(m, ":f")
	press(m, tcell.KeyTab)
	if v := render(t, m, 48, 16); !strings.Contains(v, "Select one binding") || strings.Contains(v, "Enter Review") {
		t.Fatal(v)
	}
}

func TestEditQueriesAndAddressesByCharacter(t *testing.T) {
	m := sample()
	typeText(m, "/개발e\u0301X")
	press(m, tcell.KeyLeft)
	press(m, tcell.KeyBackspace2)
	if m.filter != "개발X" {
		t.Fatal("expected one grapheme removed", m.filter)
	}
	press(m, tcell.KeyDelete)
	press(m, tcell.KeyHome)
	press(m, tcell.KeyRight)
	typeText(m, "인")
	if m.filter != "개인발" {
		t.Fatal(m.filter)
	}
	press(m, tcell.KeyEsc)
	typeText(m, ":parallel 120")
	press(m, tcell.KeyLeft)
	press(m, tcell.KeyDelete)
	if m.input.value != "parallel 12" {
		t.Fatal(m.input.value)
	}
	press(m, tcell.KeyCtrlW)
	if m.input.value != "parallel " {
		t.Fatal(m.input.value)
	}
	press(m, tcell.KeyEsc)
	m.confirm("Move", "", "Preview", false, func(string) { t.Fatal("submitted") })
	m.dialog.prompt = "Address"
	typeText(m, "terraform_data.srever")
	press(m, tcell.KeyHome)
	for range len("terraform_data.s") {
		press(m, tcell.KeyRight)
	}
	press(m, tcell.KeyDelete)
	press(m, tcell.KeyRight)
	typeText(m, "r")
	if m.dialog.answer != "terraform_data.server" {
		t.Fatal(m.dialog.answer)
	}
}

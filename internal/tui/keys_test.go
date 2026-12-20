package tui

import (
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

func TestMaintenanceCommandsRequireAnExplicitListAndFullName(t *testing.T) {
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
	for _, focus := range []string{"1", "3"} {
		typeText(m, focus)
		command(m, "delete-workspace")
		if m.input == nil || m.dialog != nil || len(jobs) != 0 {
			t.Fatal("accepted a command outside the list")
		}
		press(m, tcell.KeyEsc)
	}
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

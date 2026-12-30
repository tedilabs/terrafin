package tui

import (
	"errors"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
	"github.com/tedilabs/terrafin/internal/core"
	d "github.com/tedilabs/terrafin/internal/daemon"
	tf "github.com/tedilabs/terrafin/internal/terraform"
)

func TestRunOutput(t *testing.T) {
	m := parallelSample()
	m.cursor[runs] = "1"
	m.readLog()
	m.events = []core.Event{{Line: "journal summary"}}
	send := m.send
	reads := 0
	m.send = func(req d.Request, reply func(d.Response, error)) {
		if req.Op != d.Output {
			send(req, reply)
			return
		}
		if req.Run != 1 || req.After != 0 {
			t.Fatal(req)
		}
		reads++
		reply(d.Response{Output: core.Output{Lines: []tf.OutputLine{
			{Command: "plan", Text: `{"@message":"Plan to create","type":"planned_change","extra":"raw-only"}`},
			{Command: "plan", Text: "actual stderr", Stderr: true},
			{Command: "show", Text: "  + input = \"demo\""},
		}}}, nil)
	}
	check := func(keys string, wants ...string) string {
		t.Helper()
		typeText(m, keys)
		v := render(t, m, 96, 24)
		for _, s := range wants {
			if !strings.Contains(v, s) {
				t.Fatalf("after %q expected %q\n%s", keys, s, v)
			}
		}
		return v
	}
	if v := check("", "journal summary"); reads != 0 || strings.Contains(v, "raw-only") {
		t.Fatal(v)
	}
	if v := check("o", "Terraform output", "Plan to create", "stderr", "actual stderr", "+ input", "o Raw"); strings.Contains(v, "raw-only") {
		t.Fatal(v)
	}
	if v := check("o", "Raw output", `"@message":"Plan to create"`, "raw-only", "actual stderr"); strings.Contains(v, "journal summary") {
		t.Fatal(v)
	}
	check("/RAW-only", "raw-only")
	press(m, tcell.KeyEnter)
	if v := check("", "raw-only"); strings.Contains(v, "actual stderr") {
		t.Fatal(v)
	}
	press(m, tcell.KeyEsc)
	check("?", "Raw", "End")
	press(m, tcell.KeyEsc)
	check("acrv", "Raw output")
	press(m, tcell.KeyEsc)
	check("", "journal summary")
	if reads != 1 || m.cursor[runs] != "1" || m.dialog != nil || m.runGraph != nil || m.focus != list {
		t.Fatal("viewer changed selection or dispatched an action")
	}
}

func TestLiveOutputFollowsThePinnedRun(t *testing.T) {
	m := parallelSample()
	m.keybindings = readBindings(t, "keybindings:\n  run-output: F4\n")
	m.readLog()
	send := m.send
	var reply func(d.Response, error)
	var req d.Request
	m.send = func(r d.Request, f func(d.Response, error)) {
		if r.Op != d.Output {
			send(r, f)
			return
		}
		req, reply = r, f
	}
	typeText(m, "t3o")
	if reply != nil {
		t.Fatal("displaced default still opens output")
	}
	open := func() { m.key(tcell.NewEventKey(tcell.KeyF4, 0, 0)) }
	open()
	if m.archiveQuery().Focus != 2 || req.Run != 2 {
		t.Fatal(req)
	}
	old := reply
	press(m, tcell.KeyEsc)
	if m.focus != preview || !m.timeline {
		t.Fatal("lost preview or timeline")
	}
	open()
	old(d.Response{Output: core.Output{Lines: []tf.OutputLine{{Text: "stale"}}}}, nil)
	if v := render(t, m, 80, 24); strings.Contains(v, "stale") {
		t.Fatal(v)
	}
	reply(d.Response{}, errors.New("unknown request"))
	if v := render(t, m, 80, 24); !strings.Contains(v, "Restart the daemon") {
		t.Fatal(v)
	}
	press(m, tcell.KeyEsc)
	open()
	first := []tf.OutputLine{{Command: "apply", Text: "first\x1b[99m"}}
	for range 24 {
		first = append(first, tf.OutputLine{Command: "apply", Text: "progress"})
	}
	reply(d.Response{Output: core.Output{Lines: first}}, nil)
	render(t, m, 80, 24)
	typeText(m, "g")
	if v := render(t, m, 80, 24); !strings.Contains(v, "first") || strings.Contains(v, "\x1b") || !strings.Contains(v, "F4 Raw") {
		t.Fatal(v)
	}
	m.readLog()
	if req.After != int64(len(first)) || req.Run != 2 {
		t.Fatal(req)
	}
	reply(d.Response{Output: core.Output{Lines: []tf.OutputLine{{Command: "apply", Text: "new output"}}}}, nil)
	if v := render(t, m, 80, 24); !strings.Contains(v, "first") || strings.Contains(v, "new output") {
		t.Fatal(v)
	}
	press(m, tcell.KeyEnd)
	if v := render(t, m, 38, 9); !strings.Contains(v, "new output") {
		t.Fatal(v)
	}
	press(m, tcell.KeyEsc)
	if m.focus != preview || m.cursor[runs] != "2" || m.quit {
		t.Fatal("did not return to pinned log")
	}
}

func TestOutputLayout(t *testing.T) {
	line := tf.OutputLine{Command: "plan", Text: `{"@level":"error","@message":"Error: missing value","diagnostic":{"detail":"Choose a value","range":{"filename":"main.tf","start":{"line":9}}}}`}
	if text, style := outputText(line, false); text != "Error: missing value\nmain.tf:9\nChoose a value" || style != red {
		t.Fatal(text)
	}
	if text, style := outputText(line, true); text != line.Text || style != red {
		t.Fatal(text)
	}
	rows := []tf.OutputLine{
		{Command: "init", Text: "01234567890123456789"},
		{Command: "init", Text: "서울 🐢\x1b[2J"},
		{Command: "init", Text: "stderr", Stderr: true, Clipped: true},
	}
	var l outputLayout
	l.update(rows[:1], 9, true, "")
	l.update(rows, 9, true, "")
	if len(l.rows) < 7 || l.rows[1].text+l.rows[2].text+l.rows[3].text != rows[0].Text {
		t.Fatal(l.rows)
	}
	for _, r := range l.rows {
		if strings.Contains(r.text, "\x1b") {
			t.Fatal("terminal control in output")
		}
	}
	if !strings.HasPrefix(l.rows[4].text, "서울 🐢") || !strings.Contains(l.rows[len(l.rows)-1].text, "clipped") {
		t.Fatal(l.rows)
	}
	l.update(rows, 48, true, "서울")
	if len(l.rows) != 2 || !strings.HasPrefix(l.rows[1].text, "서울 🐢") {
		t.Fatal(l.rows)
	}
}

func TestOutputHandlesEvictionAndFinalPoll(t *testing.T) {
	m := parallelSample()
	var requests []d.Request
	var accept func(d.Response, error)
	m.send = func(r d.Request, f func(d.Response, error)) {
		if r.Op != d.Output {
			t.Fatal(r.Op)
		}
		requests = append(requests, r)
		accept = f
	}
	typeText(m, "o")
	accept(d.Response{Output: core.Output{Lines: []tf.OutputLine{{Command: "plan", Text: "old"}}}}, nil)
	render(t, m, 80, 24)
	m.readLog()
	m.snap.Run(2).Status = core.Succeeded
	accept(d.Response{Output: core.Output{Skipped: 3, Lines: []tf.OutputLine{{Command: "plan", Text: "current"}}}}, nil)
	m.readLog()
	accept(d.Response{Output: core.Output{Skipped: 3, Lines: []tf.OutputLine{{Command: "plan", Text: "last"}}}}, nil)
	m.readLog()
	if len(requests) != 3 || requests[1].After != 1 || requests[2].After != 4 {
		t.Fatal(requests)
	}
	v := render(t, m, 80, 24)
	if strings.Contains(v, "old") || !strings.Contains(v, "current") || !strings.Contains(v, "last") || !strings.Contains(v, "evicted") {
		t.Fatal(v)
	}
}

func TestOutputPagesStayPinnedAndPreserveFilter(t *testing.T) {
	m := parallelSample()
	m.snap.Run(2).Status = core.Succeeded
	var reads int
	m.send = func(req d.Request, reply func(d.Response, error)) {
		if req.Op != d.Output || req.Run != 2 || req.After != 0 {
			t.Fatal(req)
		}
		reads++
		page := req.OutputPage
		p := core.Output{Encrypted: true}
		switch page {
		case core.OutputPage{}:
			p.Before, p.Skipped = 20, 2
		case core.OutputPage{Offset: 20}, core.OutputPage{Offset: 10, Forward: true}:
			p.Before, p.Next, p.Skipped = 10, 20, 1
		case core.OutputPage{Offset: 10}, core.OutputPage{Forward: true}:
			p.Next = 10
		default:
			t.Fatal(page)
		}
		p.Lines = []tf.OutputLine{{Command: "init", Text: []string{"first-log", "middle-log", "last-log"}[p.Skipped]}}
		reply(d.Response{Output: p}, nil)
	}
	check := func(want string) {
		t.Helper()
		if screen := render(t, m, 112, 18); !strings.Contains(screen, want) || !strings.Contains(screen, "encrypted") || strings.Contains(screen, "evicted") {
			t.Fatal(screen)
		}
	}
	typeText(m, "o")
	check("last-log")
	press(m, tcell.KeyPgUp)
	check("middle-log")
	typeText(m, "g")
	check("first-log")
	typeText(m, "/middle")
	press(m, tcell.KeyEnter)
	if v := render(t, m, 112, 18); !strings.HasSuffix(strings.Split(v, "\n")[1], "─ /middle ─╮") || strings.Count(v, "/middle") != 1 {
		t.Fatal(v)
	}
	check("No matches")
	press(m, tcell.KeyPgDn)
	check("middle-log")
	press(m, tcell.KeyEsc)
	press(m, tcell.KeyEnd)
	check("last-log")
	if !m.output.follow || reads != 5 {
		t.Fatal(reads)
	}
}

func TestOutputModeChangedDuringPageRead(t *testing.T) {
	m := parallelSample()
	m.snap.Run(2).Status = core.Succeeded
	var req d.Request
	var accept func(d.Response, error)
	m.send = func(r d.Request, f func(d.Response, error)) { req, accept = r, f }
	typeText(m, "oo")
	accept(d.Response{Output: core.Output{Encrypted: true, PagedDiff: true, Before: 123, Lines: []tf.OutputLine{{Command: "show", Text: "last diff"}}}}, nil)
	if !req.OutputPage.Raw {
		t.Fatal("raw stream was hidden behind a saved diff")
	}
	accept(d.Response{Output: core.Output{Encrypted: true, PagedDiff: true, Lines: []tf.OutputLine{{Command: "plan", Text: "terminal stream"}}}}, nil)
	if s := render(t, m, 110, 21); !strings.Contains(s, "terminal stream") {
		t.Fatal(s)
	}
	typeText(m, "o")
	if req.OutputPage.Raw {
		t.Fatal("did not return to saved diff")
	}
}

func TestFailedRunDiagnosis(t *testing.T) {
	m := parallelSample()
	m.keybindings = readBindings(t, "keybindings:\n  run-output: F4\n")
	r := m.snap.Run(2)
	r.Status = core.Failed
	r.Job.Target.Workspace = "private-management-ap-northeast-2-stage"
	m.send = func(req d.Request, reply func(d.Response, error)) {
		if req.Run != 2 {
			t.Fatal("lost the failed run", req)
		}
		switch req.Op {
		case d.Output:
			reply(d.Response{Output: core.Output{Lines: []tf.OutputLine{{Command: "plan", Text: "private details"}}}}, nil)
		case d.Events, d.RunGraph:
			reply(d.Response{}, nil)
		default:
			t.Fatal(req.Op)
		}
	}
	v := render(t, m, 80, 24)
	if !strings.Contains(v, "F4 Diagnose") || strings.Contains(v, "private details") {
		t.Error(v)
	}
	typeText(m, "v")
	p := m.runGraph
	if v := render(t, m, 80, 24); !strings.Contains(v, "F4 Output") || strings.Contains(v, "Enter Details") {
		t.Error(v)
	}
	press(m, tcell.KeyF4)
	if v := render(t, m, 80, 24); !strings.Contains(v, "Terraform output #2") || !strings.Contains(v, "-stage") || !strings.Contains(v, "private details") {
		t.Fatal(v)
	}
	typeText(m, "/foo")
	press(m, tcell.KeyEnter)
	if m.output.filter != "foo" {
		t.Fatal("remapping ate filter text")
	}
	press(m, tcell.KeyEsc)
	press(m, tcell.KeyF4)
	if v := render(t, m, 80, 24); !strings.Contains(v, "Raw output #2") {
		t.Fatal(v)
	}
	press(m, tcell.KeyEsc)
	if m.output != nil || m.runGraph != p || m.pinnedLog() != 2 {
		t.Fatal("lost the graph")
	}
}

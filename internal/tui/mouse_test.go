package tui

import (
	"image"
	"testing"

	"github.com/gdamore/tcell/v2"
	"github.com/tedilabs/terrafin/internal/core"
	tf "github.com/tedilabs/terrafin/internal/terraform"
)

func mouseScreen(t *testing.T, m *model, w, h int) (tcell.SimulationScreen, func(...tcell.Event)) {
	t.Helper()
	s := tcell.NewSimulationScreen("UTF-8")
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Fini)
	s.SetSize(w, h)
	m.draw(s)
	return s, func(events ...tcell.Event) {
		for _, e := range events {
			m.terminalEvent(s, e)
			m.draw(s)
		}
	}
}

func drag(x, y int) tcell.Event    { return tcell.NewEventMouse(x, y, tcell.Button1, 0) }
func release(x, y int) tcell.Event { return tcell.NewEventMouse(x, y, tcell.ButtonNone, 0) }

func TestMouseCopyLiveLog(t *testing.T) {
	for _, size := range []image.Point{{124, 34}, {80, 24}, {56, 20}} {
		m := parallelSample()
		m.mouse.enabled = true
		m.readLog()
		m.events = []core.Event{{Time: m.now, Line: "서울 │ plan"}, {Time: m.now, Line: "  + bucket"}, {Time: m.now, Line: "완료"}}
		s, send := mouseScreen(t, m, size.X, size.Y)

		// Drag from the trailing cell of 료 across the other panes and the header.
		body := m.mouse.panes[len(m.mouse.panes)-1]
		x, y := body.Min.X+12+width("완료")-1, body.Min.Y+2
		_, original, _ := s.Get(x-1, y)
		send(drag(x, y), drag(0, 0), release(0, 0))
		if text, style, _ := s.Get(x-1, y); text != "료" || style == original || len(s.GetClipboardData()) != 0 {
			t.Fatalf("%v: selection %q, clipboard %q", size, text, s.GetClipboardData())
		}
		for i := 0; i < size.Y; i++ {
			m.events = append(m.events, core.Event{Time: m.now, Line: "new data"})
		}
		m.draw(s)
		send(tcell.NewEventKey(tcell.KeyRune, 'y', 0))
		want := "15:04:12  서울 │ plan\n15:04:12    + bucket\n15:04:12  완료"
		if got := string(s.GetClipboardData()); got != want {
			t.Errorf("%v: copied %q, want %q", size, got, want)
		}
		if text, _, _ := s.Get(body.Min.X+12, y); text != "n" || !m.follow {
			t.Fatalf("%v: log did not resume: %q", size, text)
		}
	}
}

func TestMouseCopyRawOutput(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	m := parallelSample()
	m.mouse.enabled = true
	m.output = &outputView{id: 1, raw: true, data: core.Output{Lines: []tf.OutputLine{
		{Command: "plan", Text: "  + 서울"},
		{Command: "plan", Text: ""},
		{Command: "plan", Text: "    e\u0301 │ 완료"},
	}}}
	s, send := mouseScreen(t, m, 80, 24)
	copyKey := tcell.NewEventKey(tcell.KeyRune, 'y', 0)
	_, before, _ := s.Get(12, 5)
	send(drag(1, 3), drag(79, 5), drag(8, 5))
	if _, st, _ := s.Get(12, 5); st != before {
		t.Fatal("shrinking a drag left a stale highlight")
	}
	send(release(79, 5), copyKey)
	if got := string(s.GetClipboardData()); got != "  + 서울\n\n    e\u0301 │ 완료" {
		t.Fatalf("lost indentation, blank line or grapheme: %q", got)
	}
	send(drag(8, 3), release(10, 3), copyKey)
	if got := string(s.GetClipboardData()); got != "서울" {
		t.Fatalf("partial wide cells: %q", got)
	}
}

func TestMouseCopyInputIsolation(t *testing.T) {
	m := sample()
	s, send := mouseScreen(t, m, 124, 34)
	send(drag(3, 2), release(18, 2))
	if m.mouse.active() || len(m.mouse.panes) != 0 {
		t.Fatal("mouse captured while disabled")
	}
	m.mouse.enabled = true
	m.draw(s)
	send(drag(0, 2), drag(4, 2), release(16, 2))
	if m.mouse.active() {
		t.Fatal("selection started on a pane border")
	}
	send(drag(5, 2), release(5, 2))
	if m.mouse.active() {
		t.Fatal("click selected text")
	}
	send(drag(3, 2), drag(10, 2), tcell.NewEventKey(tcell.KeyEsc, 0, 0), drag(15, 2), release(21, 2))
	if m.mouse.active() {
		t.Fatal("motion after Esc restarted a canceled drag")
	}
	s.SetClipboard([]byte("keep"))
	m.confirm("Confirm", "Example target", "Apply", true, func(string) { t.Fatal("selection submitted a dialog") })
	m.dialog.focused = true
	m.draw(s)
	send(drag(3, 3), release(11, 3), tcell.NewEventKey(tcell.KeyEnter, 0, 0),
		tcell.NewEventPaste(true), tcell.NewEventKey(tcell.KeyRune, 'y', 0), tcell.NewEventPaste(false),
		tcell.NewEventKey(tcell.KeyRune, 'y', tcell.ModAlt))
	if !m.mouse.active() || string(s.GetClipboardData()) != "keep" {
		t.Fatal("unrequested copy")
	}
	send(tcell.NewEventKey(tcell.KeyEsc, 0, 0))
	if m.mouse.active() || m.dialog == nil || !m.dialog.focused {
		t.Fatal("Esc reached the underlying dialog")
	}
	send(drag(3, 3), release(12, 3))
	s.SetSize(80, 24)
	send(tcell.NewEventResize(80, 24))
	if m.mouse.active() || string(s.GetClipboardData()) != "keep" {
		t.Fatal("resize did not cancel selection")
	}
	m.dialog = nil
	typeText(m, ":")
	m.draw(s)
	send(drag(4, 3), release(10, 3), tcell.NewEventKey(tcell.KeyRune, 'y', 0))
	if m.mouse.active() || m.input.value != "y" {
		t.Fatal("copy intercepted a command")
	}
}

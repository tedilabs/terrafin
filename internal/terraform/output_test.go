package terraform

import (
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

func TestCommandOutput(t *testing.T) {
	root := t.TempDir()
	installHelper(t, root, "terraform", `
case "$2" in
  plan)
    printf '%s\n' '{"type":"version","ui":"1.3"}' '{"type":"provision_progress","@message":"PRIVATE"}'
    printf 'diagnostic PRIVATE' >&2
    echo '{"type":"change_summary","changes":{"add":1,"change":0,"remove":0}}'
    exit 2 ;;
  show) if [ "$3" = "-no-color" ]; then printf '  + name = "display"\n'; else echo PRIVATE_STATE; fi ;;
  init) printf 'line one\r\n\npartial'; printf 'PRIVATE init error\n' >&2; exit 1 ;;
  validate) echo '{"valid":false,"error_count":1,"diagnostics":[]}'; exit 1 ;;
  *) echo PRIVATE_STATE ;;
esac
`)
	var mu sync.Mutex
	var lines []OutputLine
	r := Runner{Env: []string{"PATH=" + root}, OnOutput: func(line OutputLine) {
		mu.Lock()
		defer mu.Unlock()
		lines = append(lines, line)
	}}
	w := work{root: root, source: root}
	var logLines []string
	log := func(line string) { logLines = append(logLines, line) }
	var out Outcome
	code, err := r.stream(t.Context(), w, "", log, &out, "plan", "-json")
	if err != nil || code != 2 || out.Counts.Add != 1 {
		t.Fatal(code, err, out.Counts)
	}
	if _, err := r.capture(t.Context(), w, "", "init", "-no-color"); err == nil || strings.Contains(err.Error(), "PRIVATE") {
		t.Fatal(err)
	}
	if err := r.validate(t.Context(), w, log); err == nil {
		t.Fatal("expected validation failure")
	}
	if _, err := r.capture(t.Context(), w, "", "show", "-no-color", filepath.Join(root, "plan.tfplan")); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"show", "-json"}, {"show", "-json", "plan.tfplan"}, {"show", "-no-color"}, {"state", "pull"}, {"version", "-json"}} {
		if _, err := r.capture(t.Context(), w, "", args...); err != nil {
			t.Fatal(err)
		}
	}
	if strings.Contains(strings.Join(logLines, "\n"), "PRIVATE") {
		t.Fatal("command output leaked into event log")
	}
	for _, want := range []OutputLine{
		{Command: "plan", Text: `{"type":"provision_progress","@message":"PRIVATE"}`},
		{Command: "plan", Text: "diagnostic PRIVATE", Stderr: true},
		{Command: "init", Text: "line one"}, {Command: "init"}, {Command: "init", Text: "partial"},
		{Command: "init", Text: "PRIVATE init error", Stderr: true},
		{Command: "validate", Text: `{"valid":false,"error_count":1,"diagnostics":[]}`},
		{Command: "show", Text: `  + name = "display"`},
	} {
		if !slices.Contains(lines, want) {
			t.Errorf("missing %+v", want)
		}
	}
	if len(lines) != 10 {
		t.Fatalf("expected ten lines with no state or metadata, got %v", lines)
	}
}

func TestOutputWriterBoundsLongAndSplitLines(t *testing.T) {
	var lines []OutputLine
	w := outputWriter{line: OutputLine{Stderr: true}, send: func(line OutputLine) { lines = append(lines, line) }}
	for _, s := range []string{"north\r", "\n한국", "어\n", strings.Repeat("x", maxOutputLine), "ignored\nend"} {
		if n, err := w.Write([]byte(s)); n != len(s) || err != nil {
			t.Fatal(n, err)
		}
	}
	w.flush()
	if len(w.diagnostic) != maxOutputLine {
		t.Fatal("unbounded diagnostic buffer", len(w.diagnostic))
	}
	if len(lines) != 4 || lines[0].Text != "north" || lines[1].Text != "한국어" || !lines[2].Clipped || len(lines[2].Text) != maxOutputLine || lines[3].Clipped || lines[3].Text != "end" {
		t.Fatal("lost or merged lines")
	}
}

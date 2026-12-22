package terraform

import (
	"bytes"
	"io"
	"os/exec"
	"path/filepath"
	"strings"
)

// OutputLine is private command output, never a journal event. Keep the two
// pipes separate so diagnostics cannot change the JSON used for approvals.
type OutputLine struct {
	Command, Text   string
	Stderr, Clipped bool
}

// Only capture user-facing commands. In particular, state pull and show
// -json can include the entire unmasked state or plan.
func outputCommand(args []string) string {
	switch args[0] {
	case "init", "fmt", "validate", "taint", "untaint", "force-unlock":
		return args[0]
	case "state":
		if len(args) > 1 && (args[1] == "mv" || args[1] == "rm") {
			return "state " + args[1]
		}
	case "workspace":
		if len(args) > 1 && args[1] == "delete" {
			return "workspace delete"
		}
	case "show":
		if len(args) == 3 && args[1] == "-no-color" && filepath.Base(args[2]) == "plan.tfplan" {
			return "show"
		}
	}
	return ""
}

// A command may split a line across writes or exit without a final newline.
// Bound even a single unterminated line and always drain the child.
const maxOutputLine = 1 << 20

type outputWriter struct {
	send       func(OutputLine)
	line       OutputLine
	buf        strings.Builder
	diagnostic []byte
}

func (r Runner) outputWriters(name string) (stdout, stderr *outputWriter) {
	return &outputWriter{send: r.OnOutput, line: OutputLine{Command: name}},
		&outputWriter{send: r.OnOutput, line: OutputLine{Command: name, Stderr: true}}
}

func (w *outputWriter) Write(p []byte) (int, error) {
	n := len(p)
	// Keep only a bounded prefix for classifying failures. The viewer
	// still receives every line, even after this prefix fills up.
	if w.line.Stderr {
		w.diagnostic = append(w.diagnostic, p[:min(n, maxOutputLine-len(w.diagnostic))]...)
	}
	if w.send == nil {
		return n, nil
	}
	for len(p) > 0 {
		part, rest, newline := bytes.Cut(p, []byte{'\n'})
		room := maxOutputLine - w.buf.Len()
		if len(part) > room {
			w.line.Clipped = true
			part = part[:room]
		}
		w.buf.Write(part)
		if newline {
			w.emit()
		}
		p = rest
	}
	return n, nil
}

func (w *outputWriter) emit() {
	w.line.Text = strings.TrimSuffix(w.buf.String(), "\r")
	w.send(w.line)
	w.buf.Reset()
	w.line.Clipped = false
}

func (w *outputWriter) flush() {
	if w.buf.Len() > 0 {
		w.emit()
	}
}

func (r Runner) output(cmd *exec.Cmd, args ...string) ([]byte, error) {
	name := outputCommand(args)
	if r.OnOutput == nil || name == "" {
		return cmd.Output()
	}
	var out bytes.Buffer
	stdout, stderr := r.outputWriters(name)
	cmd.Stdout = io.MultiWriter(&out, stdout)
	cmd.Stderr = stderr
	err := cmd.Run()
	stdout.flush()
	stderr.flush()
	if exit, ok := err.(*exec.ExitError); ok {
		exit.Stderr = stderr.diagnostic
	}
	return out.Bytes(), err
}

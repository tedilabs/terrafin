package tui

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/gdamore/tcell/v2"
	tf "github.com/tedilabs/terrafin/internal/terraform"
)

type outputRow struct {
	text  string
	style tcell.Style
}

// Reflow only on mode, filter or width changes. Polling an active run
// normally appends just a few new lines.
type outputLayout struct {
	width, count   int
	raw            bool
	filter, source string
	rows           []outputRow
}

func (l *outputLayout) update(lines []tf.OutputLine, w int, raw bool, filter string) {
	if l.width != w || l.raw != raw || l.filter != filter {
		*l = outputLayout{width: w, raw: raw, filter: filter, rows: l.rows[:0]}
	}
	for _, line := range lines[l.count:] {
		// The human-readable saved diff supplements the JSON plan stream.
		if raw && line.Command == "show" {
			continue
		}
		text, style := outputText(line, raw)
		if filter != "" && !strings.Contains(strings.ToLower(text), filter) {
			continue
		}
		source := "terraform " + line.Command
		switch line.Command {
		case "plan", "apply", "validate":
			source += " -json"
		case "show":
			source += " · saved plan"
		}
		if line.Stderr {
			source += " · stderr"
		} else {
			source += " · stdout"
		}
		if l.source != source {
			l.rows = append(l.rows, outputRow{source, teal.Bold(true)})
			l.source = source
		}
		// Machine UI lines are usually long, printable ASCII. Each byte
		// occupies one cell. Keep Unicode and controls on the safe path.
		if raw && strings.IndexFunc(text, func(r rune) bool { return r < ' ' || r > '~' }) == -1 {
			for len(text) > w {
				l.rows = append(l.rows, outputRow{text[:w], style})
				text = text[w:]
			}
			l.rows = append(l.rows, outputRow{text, style})
		} else {
			for _, part := range wrapText(text, w, !raw && line.Command != "show") {
				l.rows = append(l.rows, outputRow{part, style})
			}
		}
		if line.Clipped {
			l.rows = append(l.rows, outputRow{"… line clipped at 1 MiB", amber})
		}
	}
	l.count = len(lines)
}

func outputText(line tf.OutputLine, raw bool) (string, tcell.Style) {
	if line.Stderr {
		return line.Text, red
	}
	if line.Command == "show" {
		return line.Text, planLineStyle(line.Text)
	}
	if line.Command != "plan" && line.Command != "apply" {
		return line.Text, base
	}
	var e struct {
		Message    string `json:"@message"`
		Level      string `json:"@level"`
		Type       string
		Diagnostic struct {
			Detail string
			Range  *struct {
				Filename string
				Start    struct{ Line int }
			}
		}
	}
	if json.Unmarshal([]byte(line.Text), &e) != nil {
		return line.Text, base
	}
	style := base
	switch {
	case e.Level == "error" || e.Type == "apply_errored":
		style = red
	case e.Level == "warn" || e.Level == "warning":
		style = amber
	case e.Type == "apply_complete" || e.Type == "change_summary":
		style = green
	case e.Type == "apply_start" || e.Type == "planned_change":
		style = sky
	}
	if raw || e.Message == "" {
		return line.Text, style
	}
	text := e.Message
	if where := e.Diagnostic.Range; where != nil {
		text += fmt.Sprintf("\n%s:%d", where.Filename, where.Start.Line)
	}
	if e.Diagnostic.Detail != "" {
		text += "\n" + e.Diagnostic.Detail
	}
	return text, style
}

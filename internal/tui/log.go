package tui

import (
	"fmt"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/tedilabs/terrafin/internal/core"
	tf "github.com/tedilabs/terrafin/internal/terraform"
)

func eventStyle(line string) tcell.Style {
	action, _, _ := strings.Cut(line, "  ")
	switch action {
	case "Succeeded", "No changes", "apply complete", "create":
		return green
	case "delete", "replace", "forget", "remove", "apply errored":
		return red
	case "Ready for review", "update", "resource drift":
		return amber
	case "Started", "apply start":
		return sky
	}
	if strings.Contains(line, "failed") || strings.HasPrefix(line, "State recovery required") {
		return red
	}
	if strings.HasPrefix(line, "Terraform warning") || strings.HasPrefix(line, "Cancel") {
		return amber
	}
	return base
}

// Events append in sequence order. Reflow the existing lines only on a
// change of width, filter or focus. Long continuations keep the time gutter.
type formattedLog struct {
	width, count int
	filter       string
	compact      bool
	lines        []string
}

func retryLabel(r *core.Run) string {
	status := r.Status
	if r.Unresolved {
		status = "check"
	}
	return fmt.Sprintf("retry #%d %s", r.ID, status)
}

func (m *model) logPreview(r row, w int) (string, []string) {
	run := r.run
	prefix := fmt.Sprintf("Log  #%d  /  ", run.ID)
	suffix := fmt.Sprintf("  ·  G%d", run.Group)
	if run.Commit && run.Action == tf.Apply {
		suffix += fmt.Sprintf("  ·  apply #%d", run.Parent)
		if run.Job.Action != tf.Plan {
			suffix += " (" + string(run.Job.Action) + ")"
		}
	} else if run.Parent > 0 && !run.Commit {
		suffix += fmt.Sprintf("  ·  retry of #%d", run.Parent)
	}
	if retry := m.runList.retries[run.ID]; retry != nil {
		suffix += "  ·  " + retryLabel(retry)
	}
	if !m.follow && len(m.events) > m.pausedAt {
		prefix = fmt.Sprintf("%d new · G follow  /  ", len(m.events)-m.pausedAt) + prefix
	}
	if m.logFilter != "" {
		prefix = "/" + m.logFilter + "  ·  " + prefix
	}
	title := prefix + runTarget(r, w-2-width(prefix+suffix)) + suffix
	if m.logID != m.snap.Session.ID+"/"+r.id {
		return title, []string{"Loading events…"}
	}
	v := &m.formatted
	compact := m.focus != preview && m.logFilter == ""
	filter := strings.ToLower(m.logFilter)
	if w != v.width || filter != v.filter || compact != v.compact {
		*v = formattedLog{width: w, filter: filter, compact: compact}
	}
	for _, e := range m.events[v.count:] {
		if filter != "" && !strings.Contains(strings.ToLower(e.Line), filter) {
			continue
		}
		text := e.Line
		if compact && run.Commit && run.Job.Target.Backend == "local" {
			text = strings.Replace(text, run.Job.Target.Location, location(run.Job.Target), 1)
		}
		prefix := e.Time.Local().Format("15:04:05") + "  "
		for _, line := range wrapText(text, w-10, true) {
			v.lines = append(v.lines, prefix+line)
			prefix = "          "
		}
	}
	v.count = len(m.events)
	if filter != "" {
		if len(v.lines) == 0 {
			return title, wrap("No matching log entries · Esc clears the filter", w)
		}
	} else if len(v.lines) == 0 && (run.Status == core.Failed || run.Unresolved) {
		return title, wrap(run.Result, w)
	}
	return title, v.lines
}

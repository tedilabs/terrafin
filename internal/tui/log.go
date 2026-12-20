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

func archiveLabel(r *core.Run) string {
	const layout = "2006-01-02 15:04:05 MST"
	if !r.Open() {
		return "Archived " + r.Archived.Local().Format(layout)
	}
	if r.ArchiveAfter == 0 {
		return "Auto-archive off"
	}
	if at := r.ArchiveDue(); !at.IsZero() {
		return "Archives " + at.Local().Format(layout)
	}
	return fmt.Sprintf("Archives %s after settlement", r.ArchiveAfter)
}

func (m *model) retryLabel(id int) string {
	next := m.snap.Retries[id]
	if next == 0 {
		return ""
	}
	label := fmt.Sprintf("retry #%d", next)
	if apply, ok := m.snap.Applies[next]; ok {
		return fmt.Sprintf("%s → apply #%d %s", label, apply.ID, apply.Status)
	}
	if r := m.snap.Run(next); r != nil {
		label += " " + r.DisplayStatus()
	}
	return label
}

func (m *model) nextAttempt(id int) string {
	if apply, ok := m.snap.Applies[id]; ok {
		return fmt.Sprintf("apply #%d %s", apply.ID, apply.Status)
	}
	return m.retryLabel(id)
}

func (m *model) logPreview(r row, w int) (string, []string) {
	run := r.run
	prefix := fmt.Sprintf("Log  #%d  /  ", run.ID)
	if !run.Open() {
		prefix = "Archived · " + prefix
	}
	suffix := fmt.Sprintf("  ·  G%d", run.Group)
	if run.Commit && run.Action == tf.Apply {
		suffix += fmt.Sprintf("  ·  apply #%d", run.Parent)
		if run.Job.Action != tf.Plan {
			suffix += " (" + string(run.Job.Action) + ")"
		}
	} else if run.Parent > 0 && !run.Commit {
		suffix += fmt.Sprintf("  ·  retry of #%d", run.Parent)
	}
	if next := m.nextAttempt(run.ID); next != "" {
		suffix += "  ·  " + next
	}
	newEvents := len(m.events) - m.pausedAt
	if !m.follow && newEvents > 0 {
		prefix = fmt.Sprintf("%d new · End follow  /  ", newEvents) + prefix
	}
	if m.logFilter != "" {
		prefix = "/" + m.logFilter + "  ·  " + prefix
	}
	// Drop lineage before squeezing the target out of a short log title.
	room := w - 2 - min(20, width(r.name))
	if width(prefix+suffix) > room {
		suffix = ""
	}
	if width(prefix) > room {
		prefix = fmt.Sprintf("#%d ", run.ID)
		if !run.Open() {
			prefix += "Archived "
		}
		if !m.follow && newEvents > 0 {
			prefix += fmt.Sprintf("+%d ", newEvents)
		}
		if m.logFilter != "" {
			prefix += clip("/"+m.logFilter, max(3, w-15-width(prefix))) + " "
		}
	}
	title := prefix + runTarget(r, w-2-width(prefix+suffix)) + suffix
	if m.logID != r.id {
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

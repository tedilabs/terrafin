package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/tedilabs/terrafin/internal/core"
	tf "github.com/tedilabs/terrafin/internal/terraform"
)

func progressStyle(state string) (string, tcell.Style) {
	switch state {
	case "running":
		return "▶", teal.Bold(true)
	case "failed", "partial", "stopped":
		return "×", red
	case "waiting":
		return "○", amber
	case "unconfirmed", "unseen":
		return "?", muted
	case "planned":
		return "✓", sky
	default:
		return "✓", green
	}
}

func changeLabel(action string) string {
	switch action {
	case "create":
		return "+ create"
	case "delete":
		return "− delete"
	case "update":
		return "~ update"
	case "delete/create", "create/delete", "replace":
		return "± replace"
	case "create/forget":
		return "+/− rebind"
	case "read":
		return "↳ read"
	case "forget", "remove":
		return "− forget"
	case "":
		return "·"
	default:
		return action
	}
}

func (s *resourceStep) elapsed(r *core.Run, now time.Time) string {
	if s.started.IsZero() {
		return "—"
	}
	end := s.ended
	if s.running {
		end = now
		if !r.Ended.IsZero() {
			end = r.Ended
		}
	}
	return timelineTime(end.Sub(s.started))
}

func (m *model) drawProgress(c canvas) {
	p := m.runGraph
	r := m.snap.Run(p.id)
	if r == nil {
		c.keys(1, c.h-1, c.w-10, "v", "Back")
		c.put(1, 2, c.w-2, fmt.Sprintf("Run #%d is no longer available", p.id), amber)
		return
	}
	p.layout(r)
	p.footer(c)
	title := fmt.Sprintf("#%d  %s  ", r.ID, r.Action)
	x := c.put(1, 1, c.w-2, title, bright)
	x = c.put(x, 1, c.w-x-1, r.DisplayStatus(), color(r.DisplayStatus()).Bold(true)) + 2
	duration := elapsed(r, m.now)
	c.put(c.w-2-width(duration), 1, width(duration), duration, muted)
	c.put(x, 1, c.w-x-width(duration)-4, tail(m.label(r.Job.Target), c.w-x-width(duration)-4), sky)
	p.summary(c, r)
	y, h := 3, c.h-4
	if len(p.rows) == 0 {
		c.filteredPane(0, y, c.w, h, "Run graph", true, filterFor(c.w, p.filter))
		message := "No resource events recorded"
		switch {
		case p.filter != "":
			message = "No matches · Esc clears the filter"
		case p.notice != "":
			message = p.notice
		case r.Status == core.Queued:
			message = "Queued · waiting for a run slot"
		case r.Status.Active():
			message = "Waiting for Terraform resource events…"
		case !p.ready || m.reading:
			message = "Reading run history…"
		case r.Status == core.Clean:
			message = "No changes"
		case r.Status == core.Pending:
			message = "No resource events · check the review for output or state changes"
		case r.Status == core.Failed:
			message = "Failed before resource events · check Terraform output"
		}
		for i, line := range wrapText(message, c.w-6, true) {
			if i >= h-2 {
				break
			}
			c.put(3, y+1+i, c.w-6, line, muted)
		}
		return
	}
	idx := max(0, p.index())
	row := p.rows[idx]
	if p.info {
		p.details(c, 0, y, c.w, h, row, r, m.now)
		return
	}
	w := c.w
	if w >= 118 && h >= 11 {
		dw := min(52, w/3)
		w -= dw + 1
		p.details(c, w+1, y, dw, h, row, r, m.now)
	} else if h >= 12 {
		dh := min(8, max(5, h/3))
		h -= dh + 1
		p.details(c, 0, y+h+1, w, dh, row, r, m.now)
	}
	p.table(c, w, y, h, idx, r, m.now)
}

func (p *progressView) summary(c canvas, r *core.Run) {
	if p.notice != "" {
		c.put(1, 2, c.w-2, p.notice, amber)
		return
	}
	var done, planned, active, waiting, issues, unseen int
	for _, row := range p.rows {
		switch row.state {
		case "running":
			active++
		case "waiting":
			waiting++
		case "unseen":
			unseen++
		case "planned":
			planned++
		case "partial", "failed", "stopped", "unconfirmed":
			issues++
		default:
			done++
		}
	}
	doneLabel := "done"
	if r.Action != tf.Apply {
		doneLabel = "checked"
	}
	x := 1
	metric := func(n int, label, symbol string, style tcell.Style) {
		text := fmt.Sprintf("%s %d %s", symbol, n, label)
		if c.w < 62 {
			text = fmt.Sprintf("%s%d", symbol, n)
		}
		x = c.put(x, 2, c.w-x-1, text, style) + 2
	}
	metric(active, "running", "▶", teal)
	if done > 0 || r.Action == tf.Apply {
		metric(done, doneLabel, "✓", green)
	}
	if planned > 0 {
		metric(planned, "planned", "✓", sky)
	}
	if r.Action == tf.Apply {
		metric(waiting, "waiting", "○", amber)
	}
	if unseen > 0 {
		metric(unseen, "unseen", "?", muted)
	}
	if issues > 0 {
		metric(issues, "issues", "×", red)
	}
	if w := min(30, c.w-x-2); p.filter == "" && w >= 10 && len(p.rows) > 0 {
		n := w * (done + planned) / len(p.rows)
		c.put(c.w-2-w, 2, n, strings.Repeat("━", n), green)
		c.put(c.w-2-w+n, 2, w-n, strings.Repeat("─", w-n), muted)
	}
}

func (p *progressView) table(c canvas, w, y, h, idx int, r *core.Run, now time.Time) {
	title := fmt.Sprintf("Run graph · %d/%d", idx+1, len(p.rows))
	if p.follow && r.Status.Active() {
		title += " · follow"
	}
	if w >= 52 {
		switch {
		case len(p.preview.Nodes) > 0:
			title += " · config preview"
		case len(p.edges) > 0:
			title += " · block references"
		default:
			title += " · events"
		}
	}
	c.filteredPane(0, y, w, h, title, true, filterFor(w, p.filter))
	y++
	h -= 2
	change, status, clock := w-13, w-26, 0
	if w < 52 {
		status = change
	} else if w >= 64 {
		change, status, clock = w-22, w-35, w-11
	}
	if h >= 5 {
		c.put(4, y, status-5, "RESOURCE", muted)
		c.put(status, y, change-status-1, "STATUS", muted)
		c.put(change, y, 10, "CHANGE", muted)
		if clock > 0 {
			c.put(clock, y, 9, "TIME", muted)
		}
		y++
		h--
	}
	p.page = h
	start := window(idx, len(p.rows), h)
	for i, row := range p.rows[start:min(len(p.rows), start+h)] {
		s := row.step
		bg := ocean
		if start+i == idx {
			bg = c.selectedRow(1, y+i, w-2, true)
		}
		icon, style := progressStyle(row.state)
		rail := row.rail
		if len(rail) > 0 {
			rail = tail(rail, max(0, min(12, status-15)))
		}
		x := c.put(3, y+i, 12, rail, sky.Background(bg))
		x = c.put(x, y+i, 1, icon, style.Background(bg)) + 2
		room := status - x - 1
		label := s.address
		if width(label) > room {
			_, label = graphLabel(tf.GraphNode{ID: s.address, Label: s.address})
		}
		c.put(x, y+i, room, tail(label, room), base.Background(bg))
		state := row.state
		if s.replacement() && r.Action == tf.Apply && (row.state == "running" || s.complete == 1 && row.state == "waiting") {
			state = fmt.Sprintf("%s %d/2", state, min(2, s.complete+1))
		}
		c.put(status, y+i, change-status-1, state, style.Background(bg))
		c.put(change, y+i, 10, changeLabel(s.action), graphStyle(s.action).Background(bg))
		if clock > 0 {
			c.put(clock, y+i, 9, s.elapsed(r, now), muted.Background(bg))
		}
	}
}

func (p *progressView) details(c canvas, x, y, w, h int, row progressRow, r *core.Run, now time.Time) {
	s := row.step
	title := "Resource · Enter expands"
	if p.info {
		title = "Resource · Esc back"
	}
	c.pane(x, y, w, h, title, p.info)
	lines := []string{s.address}
	what := changeLabel(s.action)
	if s.replacement() {
		what = s.action
	}
	step := row.state
	if s.running && s.phase != "" && s.phase != s.action {
		step += " " + s.phase
	}
	if s.action != "" {
		step += "  ·  " + what
	}
	if !s.started.IsZero() {
		step += "  ·  " + s.elapsed(r, now)
	}
	lines = append(lines, step)
	if len(s.fields) > 0 {
		lines = append(lines, "Fields   "+strings.Join(s.fields, ", "))
	}
	if needs := p.in[s.block]; len(needs) > 0 {
		lines = append(lines, "Needs    "+strings.Join(needs, ", "))
	}
	if uses := p.out[s.block]; len(uses) > 0 {
		lines = append(lines, "Used by  "+strings.Join(uses, ", "))
	}
	if row.state == "unseen" {
		lines = append(lines, "Declared block · no instance reported yet")
	}
	if p.info {
		if !s.started.IsZero() {
			lines = append(lines, "Started  "+s.started.Local().Format("15:04:05.000"))
		}
		if !s.ended.IsZero() && !s.running {
			lines = append(lines, "Ended    "+s.ended.Local().Format("15:04:05.000"))
		}
		if len(p.in[s.block])+len(p.out[s.block]) > 0 {
			lines = append(lines, "Links show configuration references. Timing comes from Terraform events.")
		}
	}
	lines = wrapText(strings.Join(lines, "\n"), w-5, true)
	start := 0
	if p.info {
		p.limit = max(0, len(lines)-h+2)
		p.page = h - 2
		start = min(p.scroll, p.limit)
	}
	for i, line := range lines[start:min(len(lines), start+h-2)] {
		style := base
		if i+start == 0 {
			style = sky.Bold(true)
		}
		c.put(x+2, y+1+i, w-4, line, style)
	}
}

func (p *progressView) footer(c canvas) {
	y := c.h - 1
	if p.overlayFooter(c, teal) {
		return
	}
	if len(p.rows) == 0 {
		if p.filter != "" {
			c.keys(1, y, c.w-10, "Esc", "Clear filter", "/", "Edit filter", "o", "Output", "v", "Back")
		} else {
			c.keys(1, y, c.w-10, "o", "Output", "v", "Back", "t", "Timeline")
		}
		return
	}
	follow := "Follow"
	if p.follow {
		follow = "Pause"
	}
	c.keys(1, y, c.w-10, "Enter", "Details", "/", "Filter", "f", follow, "o", "Output", "v", "Back", "t", "Timeline", "j/k", "Move")
}

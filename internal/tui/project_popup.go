package tui

import (
	"fmt"

	"github.com/gdamore/tcell/v2"
)

type projectTarget struct {
	header, project, workspace, plan string
	state, varFile, warning          string
	confirmRoot                      bool
	start                            int
}

type projectLine struct {
	text, workspace, plan string
	style                 tcell.Style
}

type projectPopup struct {
	root string
	rows []projectTarget

	width, project, workspace int
	compact, details          bool
	fixed, lines              []projectLine
}

func projectText(lines []projectLine, text string, w int, st tcell.Style) []projectLine {
	if text != "" {
		for _, part := range wrapText(text, w, true) {
			lines = append(lines, projectLine{text: part, style: st})
		}
	}
	return lines
}

func (p *projectPopup) detail(label, value string, w int) {
	if value == "" {
		return
	}
	for _, part := range wrap(value, w-12) {
		p.lines = append(p.lines, projectLine{text: fmt.Sprintf("  %-10s%s", label, part), style: muted})
		label = ""
	}
}

// The target list is fixed after lookup. Reflow on resize or a details toggle.
func (p *projectPopup) layout(d *dialog, w int, compact bool) {
	if len(p.rows) == 0 {
		p.lines = projectText(nil, d.body, w, base)
		return
	}
	if p.width == w && p.compact == compact {
		return
	}
	p.width, p.compact = w, compact
	p.fixed = projectText(nil, d.scope, w, sky.Bold(true))
	p.fixed = projectText(p.fixed, d.body, w, base)
	if !compact {
		p.fixed = append(p.fixed, projectLine{})
	}
	// Pin one common root when it fits. Other paths are available in details.
	pinRoot := !compact && width(p.root) <= w
	if pinRoot {
		p.fixed = projectText(p.fixed, p.root, w, sky)
	}
	// Keep the same workspace at the top when details add or remove lines.
	first := 0
	project, workspace, plan := len("PROJECT"), len("WORKSPACE"), max(len("PLAN"), w/6)
	for i, row := range p.rows {
		if row.start > 0 && row.start <= d.offset {
			first = i
		}
		project = max(project, width(row.project))
		workspace = max(workspace, width(row.workspace))
		plan = max(plan, width(row.plan))
	}
	// Aim for a 1:2 split, giving either name more room to avoid truncation.
	room := w - plan - 4
	p.project = min(project, max(room/3, room-workspace))
	if project+workspace <= room {
		p.project = max(project, min(room/3, room-workspace))
	}
	p.workspace = room - p.project

	p.lines = nil
	for i, row := range p.rows {
		p.rows[i].start = len(p.lines)
		if p.details || row.confirmRoot {
			p.lines = projectText(p.lines, row.header, w, sky)
		}
		name, ws := middle(row.project, p.project), middle(row.workspace, p.workspace)
		p.lines = append(p.lines, projectLine{name, ws, row.plan, base})
		if p.details {
			if name != row.project {
				p.detail("Project", row.project, w)
			}
			if ws != row.workspace {
				p.detail("Workspace", row.workspace, w)
			}
			p.detail("State", row.state, w)
			p.detail("Var file", row.varFile, w)
		}
		if row.warning != "" {
			p.lines = projectText(p.lines, "! "+row.warning, w, red)
		}
	}
	if !pinRoot && (p.details || p.rows[0].confirmRoot) {
		p.lines = projectText(p.lines, p.root, w, sky)
	}
	d.offset = p.rows[first].start
}

func (m *model) drawProjectPopup(c canvas, d *dialog) {
	// Leave the list visible, but limit mouse selection to the popup.
	behind := c
	behind.dim, behind.mouse = true, nil
	m.drawPanes(behind)
	c.fill(0, c.h-1, c.w, base)
	if c.w < 48 || c.h < d.minHeight(c.w) {
		y := (c.h - 4) / 2
		c.box(2, y, c.w-4, 4, d.title, teal)
		c.put(4, y+1, c.w-8, "Resize to 48 × 14 for review", amber)
		c.keys(4, y+2, c.w-8, "Esc", "Back")
		return
	}

	p := d.popup
	w := min(90, c.w-2*max(2, c.w/18)-6)
	p.layout(d, w, c.h < 19)
	// Two borders, the action bar and its separator stay outside the scroll area.
	extra := 4 + len(p.fixed)
	if len(p.rows) > 0 {
		extra++ // Column labels
	}
	padding := 0
	if c.h >= 19 {
		padding = 1
		extra++
	}
	d.page = min(len(p.lines), max(1, c.h-2*max(2, c.h/10)-extra))
	d.limit = max(0, len(p.lines)-d.page)
	d.offset = min(d.offset, d.limit)
	h := extra + d.page
	x, y := (c.w-w)/2, (c.h-h)/2
	title, accent := d.title, teal
	if d.context != "" {
		title += "  /  " + tail(d.context, w-4-width(title))
	}
	if d.danger {
		accent = red
	}
	c.padding = 2
	for i := range h {
		c.fill(x-4, y+i, 1, base)
		c.fill(x+w+3, y+i, 1, base)
	}
	c.box(x-3, y, w+6, h, title, accent)
	top, bottom := y+1+padding, y+h-2
	for _, line := range p.fixed {
		c.put(x, top, w, line.text, line.style)
		top++
	}
	workspace := x + p.project + 2
	plan := workspace + p.workspace + 2
	if len(p.rows) > 0 {
		head := muted.Bold(true).Background(surface)
		c.fill(x, top, w, head)
		c.put(x, top, p.project, "PROJECT", head)
		c.put(workspace, top, p.workspace, "WORKSPACE", head)
		c.put(plan, top, x+w-plan, "PLAN", head)
		top++
	}
	for i, line := range p.lines[d.offset : d.offset+d.page] {
		c.put(x, top+i, w, line.text, line.style)
		if line.plan == "" {
			continue
		}
		c.put(workspace, top+i, p.workspace, line.workspace, bright)
		st := green
		if line.plan == "blocked" {
			st = red
		} else if line.plan != "new" {
			st = amber
		}
		c.put(plan, top+i, x+w-plan, line.plan, st)
	}

	c.rule(x, bottom-1, w, border)
	if d.error != "" {
		c.put(x, bottom-1, w, d.error, red)
	} else if d.limit > 0 {
		note := fmt.Sprintf(" ↑↓ Scroll  Lines %d–%d of %d ", d.offset+1, d.offset+d.page, len(p.lines))
		if width(note) > w-11 {
			note = fmt.Sprintf(" ↑↓ %d–%d of %d ", d.offset+1, d.offset+d.page, len(p.lines))
		}
		c.put(x+w-width(note), bottom-1, width(note), note, muted)
	}
	c.keys(x, bottom, w, "Esc", "Back")
	if len(p.rows) > 0 {
		label := "Details"
		if p.details {
			label = "Summary"
		}
		if w >= 54 || d.submit == nil {
			c.keys(x+10, bottom, 9, "i", label)
		} else if d.error == "" {
			c.keys(x, bottom-1, 9, "i", label)
			c.fill(x+9, bottom-1, 1, base)
		}
	}
	if d.submit == nil {
		return
	}
	button := "[ " + d.button + " ]"
	if d.focused {
		button = "› [ Enter " + d.button + " ]"
		accent = accent.Reverse(true).Bold(true)
	} else if w >= width(button)+21 {
		c.keys(x+w-width(button)-11, bottom, 9, "Tab", "Focus")
	} else {
		button = "Tab  " + button
	}
	c.put(x+w-width(button), bottom, width(button), button, accent)
}

package tui

import (
	"fmt"

	"github.com/gdamore/tcell/v2"
)

type projectTarget struct {
	header, workspace, plan, state, warning string
}

type projectLine struct {
	text, plan, state string
	style             tcell.Style
}

type projectPopup struct {
	root string
	rows []projectTarget

	width, workspace, plan int
	compact                bool
	fixed, lines           []projectLine
}

func projectText(lines []projectLine, text string, w int, st tcell.Style) []projectLine {
	if text != "" {
		for _, part := range wrapText(text, w, true) {
			lines = append(lines, projectLine{text: part, style: st})
		}
	}
	return lines
}

// The target list is fixed after lookup. Only reflow it on resize.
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
	// On short screens, show workspaces first and put the full root at the end.
	pinRoot := !compact && width(p.root) <= w
	if pinRoot {
		p.fixed = projectText(p.fixed, p.root, w, sky)
	}
	p.workspace, p.plan = len("WORKSPACE"), len("PLAN")
	for _, row := range p.rows {
		p.workspace = max(p.workspace, min(w/5, width(row.workspace)))
		p.plan = max(p.plan, width(row.plan))
	}

	p.lines = nil
	for _, row := range p.rows {
		p.lines = projectText(p.lines, row.header, w, sky)
		names := wrap(row.workspace, p.workspace)
		states := wrap(row.state, w-p.workspace-p.plan-4)
		for i := range max(len(names), len(states)) {
			line := projectLine{style: base}
			if i == 0 {
				line.plan = row.plan
			}
			if i < len(names) {
				line.text = names[i]
			}
			if i < len(states) {
				line.state = states[i]
			}
			p.lines = append(p.lines, line)
		}
		if row.warning != "" {
			p.lines = projectText(p.lines, "! "+row.warning, w, red)
		}
	}
	if !pinRoot {
		p.lines = projectText(p.lines, p.root, w, sky)
	}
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
	plan := x + p.workspace + 2
	state := plan + p.plan + 2
	stateWidth := x + w - state
	if len(p.rows) > 0 {
		head := muted.Bold(true).Background(surface)
		c.fill(x, top, w, head)
		c.put(x, top, p.workspace, "WORKSPACE", head)
		c.put(plan, top, p.plan, "PLAN", head)
		label := "STATE / INPUTS"
		if stateWidth < len(label) {
			label = "STATE"
		}
		c.put(state, top, stateWidth, label, head)
		top++
	}
	for i, line := range p.lines[d.offset : d.offset+d.page] {
		c.put(x, top+i, w, line.text, line.style)
		st := green
		if line.plan == "blocked" {
			st = red
		} else if line.plan != "new" {
			st = amber
		}
		c.put(plan, top+i, p.plan, line.plan, st)
		c.put(state, top+i, stateWidth, line.state, muted)
	}

	c.rule(x, bottom-1, w, border)
	if d.error != "" {
		c.put(x, bottom-1, w, d.error, red)
	} else if d.limit > 0 {
		note := fmt.Sprintf(" ↑↓ Scroll  Lines %d–%d of %d ", d.offset+1, d.offset+d.page, len(p.lines))
		c.put(x+w-width(note), bottom-1, width(note), note, muted)
	}
	c.keys(x, bottom, w, "Esc", "Back")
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

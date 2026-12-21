package tui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/tedilabs/terrafin/internal/core"
	"github.com/tedilabs/terrafin/internal/terraform"
)

func (m *model) drawGraph(c canvas) {
	g, p := m.graph, m.graph.page()
	m.graphTabs(c)
	m.graphFooter(c)
	top, h := 2, c.h-3
	if g.picker == nil && g.loading != 0 || p.problem != "" || len(p.all) == 0 {
		message, st := p.problem, amber
		if message == "" {
			st = muted
			switch {
			case g.picker != nil:
				message = p.title + "…"
			case g.loading != 0:
				message = map[core.GraphKind]string{core.GraphModules: "Following module calls…", core.GraphLinks: "Tracing workspace references…", core.GraphResources: "Preparing isolated configuration…", core.GraphPlan: "Checking saved plan…"}[g.kind]
			case g.kind == core.GraphPlan:
				message = "No resource changes · the plan may still change outputs or state"
			default:
				message = "No resource blocks in this configuration"
			}
		}
		c.pane(0, top, c.w, h, "Graph", true)
		lines := wrapText(message, c.w-6, true)
		for i, s := range lines[:min(h-2, len(lines))] {
			c.put(3, top+1+i, c.w-6, s, st)
		}
		return
	}
	if p.info {
		p.drawGraphDetails(c, top, h, true)
		return
	}
	if p.notice != "" {
		c.put(1, top, c.w-2, p.notice, amber)
		top++
		h--
	}
	if h >= 14 && g.picker == nil {
		detailHeight := min(8, max(5, h/3))
		h -= detailHeight + 1
		p.drawGraphDetails(c, top+h+1, detailHeight, false)
	}
	if p.list || c.w < 70 || h < 8 {
		p.drawGraphRows(c, top, h, g.picker != nil)
	} else {
		p.drawNeighborhood(c, top, h, g.kind)
	}
}

func (m *model) graphTabs(c canvas) {
	g := m.graph
	if g.picker != nil {
		c.put(1, 1, c.w-2, g.picker.title, teal.Bold(true))
		return
	}
	x := 1
	kinds := g.kinds()
	for _, k := range kinds {
		label := string(k)
		if k == core.GraphPlan {
			if plan := label + " #" + strconv.Itoa(g.plan); x+len(plan)+3 <= c.w {
				label = plan
			}
		}
		style := muted
		if k == g.kind {
			style = teal.Bold(true).Background(selected)
			label = "[" + label + "]"
		}
		x = c.put(x, 1, c.w-x-1, label, style) + 1
		if c.w >= 55 {
			x++
		}
	}
	target := m.label(g.target)
	if g.kind == core.GraphLinks && g.observed {
		target += " · plan #" + strconv.Itoa(g.plan)
	}
	if room := c.w - x - 2; room >= 8 {
		target = tail(target, room)
		c.put(c.w-width(target)-2, 1, width(target), target, sky)
	}
}

func (m *model) graphFooter(c canvas) {
	g, p := m.graph, m.graph.page()
	y := c.h - 1
	if p.edit != nil {
		c.fill(0, y, c.w, base.Background(surface))
		c.put(1, y, 1, "/", teal.Bold(true).Background(surface))
		p.edit.caret.draw(c, 2, y, c.w-4, p.filter, true)
		return
	}
	c.keys(c.w-7, y, 6, "?", "Help")
	var hints []string
	switch {
	case p.info:
		hints = []string{"↑↓", "Scroll", "Esc", "Back"}
	case g.picker != nil:
		hints = []string{"Enter", "Choose", "/", "Filter", "i", "Details", "Esc", "Back"}
	default:
		if len(g.kinds()) == 1 {
			hints = []string{"w", "Workspace"}
		} else {
			hints = []string{"Tab", "Graph"}
		}
		if g.loading != 0 {
			hints = append(hints, "Esc", "Cancel")
		} else if p.problem != "" || len(p.all) == 0 {
			hints = append(hints, "Ctrl+L", "Reload", "Esc", "Back")
		} else {
			view := "List"
			if p.list {
				view = "Diagram"
				if c.w < 70 || c.h-3 < 8 {
					view = "Nearby"
				}
			}
			hints = append(hints, "v", view)
			if !p.list && p.cursor == p.center {
				hints = append(hints, "j/k", "Move", "Enter", "Details", "/", "Filter")
			} else {
				hints = append(hints, "Enter", "Focus", "/", "Filter", "i", "Details")
			}
			if g.target.Workspace != "" {
				hints = append(hints, "w", "Workspace")
			}
			hints = append(hints, "Ctrl+L", "Reload")
		}
	}
	c.keys(1, y, c.w-10, hints...)
}

func (p *graphPage) drawGraphRows(c canvas, y, h int, picker bool) {
	rows := p.rows()
	title := countLabel(len(rows), "node")
	if !p.list {
		title = "Direct neighbors"
	} else if picker {
		title = countLabel(len(rows), "choice")
	}
	if p.list && p.filter != "" {
		title += "  /" + p.filter
	}
	if h >= 6 {
		c.pane(0, y, c.w, h, title, true)
		y++
		h -= 2
	} else if p.list && p.filter != "" {
		c.put(2, y, c.w-4, title, teal)
		y++
		h--
	}
	counts := p.list && !picker && c.w >= 56
	if counts {
		c.put(3, y, c.w-34, "NODE", muted)
		c.put(c.w-30, y, 28, "TYPE                IN   OUT", muted)
		y++
		h--
	}
	if len(rows) == 0 {
		c.put(2, y, c.w-4, "No matches · / to edit filter", muted)
		return
	}
	p.page = h
	start := window(max(0, slices.Index(rows, p.cursor)), len(rows), h)
	for i, id := range rows[start:min(len(rows), start+h)] {
		node := p.nodes[id]
		bg := ocean
		if id == p.cursor {
			bg = c.selectedRow(1, y+i, c.w-2, true)
		}
		x, end := 4, c.w-2
		if !p.list {
			role, st := "Focus", teal.Bold(true)
			if id != p.center {
				if slices.Contains(p.in[p.center], id) {
					role, st = "Input", sky
				} else {
					role, st = "Output", green
				}
			}
			c.put(x, y+i, 6, role, st.Background(bg))
			x += 7
		} else if counts {
			end = c.w - 31
			c.put(end+1, y+i, 16, node.Kind, graphStyle(node.Kind).Background(bg))
			c.put(c.w-13, y+i, 11, fmt.Sprintf("%5d %5d", len(p.in[id]), len(p.out[id])), muted.Background(bg))
		}
		label := node.Label
		if picker {
			label = clip(label, end-x)
		} else if !p.list {
			label = p.labels[id]
		} else if p.filter == "" && (node.Kind == "IMPLICIT" || node.Kind == "EXPLICIT") {
			depth := strings.Count(id, ".module.")
			call := id[strings.LastIndex(id, ".module.")+1:]
			label = strings.Repeat("  ", depth) + "└─ " + call
		}
		c.put(x, y+i, end-x, tail(label, end-x), base.Background(bg))
	}
}

func graphStyle(kind string) tcell.Style {
	switch kind {
	case "create", "Observed":
		return green
	case "delete", "forget":
		return red
	case "update", "create/delete", "delete/create", "Unresolved":
		return amber
	case "EXPLICIT", "Declared":
		return sky
	case "IMPLICIT":
		return teal
	}
	return muted
}

func (p *graphPage) drawGraphDetails(c canvas, y, h int, full bool) {
	n, ok := p.nodes[p.cursor]
	if !ok {
		return
	}
	title := "Details"
	if n.Kind != "" {
		title += " · " + n.Kind
	}
	c.pane(0, y, c.w, h, title, full)
	var lines []string
	add := func(label, value string) {
		if value == "" {
			return
		}
		label = fmt.Sprintf("%-11s", label)
		for _, line := range wrap(value, c.w-17) {
			lines = append(lines, label+line)
			label = "           "
		}
	}
	if p.title != "" {
		add("Selection", n.Label)
	} else {
		add("Node", n.Label)
	}
	if full {
		add("Scope", p.notice)
	}
	if n.Detail != "" && !strings.HasSuffix(n.Label, "/"+n.Detail) {
		add("Source", n.Detail)
	}
	for _, pair := range [][2]string{{p.cursor, p.center}, {p.center, p.cursor}} {
		if full || pair[0] == pair[1] {
			break
		}
		for _, e := range p.evidence[pair] {
			add("Via", e)
		}
	}
	for i, neighbors := range [][]string{p.in[n.ID], p.out[n.ID]} {
		if len(neighbors) == 0 {
			continue
		}
		label := []string{"Inputs", "Consumers"}[i]
		if n.Kind == "Root" || n.Kind == "EXPLICIT" || n.Kind == "IMPLICIT" {
			label = []string{"Parent", "Children"}[i]
		}
		if full {
			for _, id := range neighbors {
				add(label, p.nodes[id].Label)
				from, to := id, n.ID
				if i == 1 {
					from, to = to, from
				}
				for _, e := range p.evidence[[2]string{from, to}] {
					add("Via", e)
				}
				label = ""
			}
		} else {
			names := make([]string, 0, 3)
			for _, id := range neighbors[:min(3, len(neighbors))] {
				names = append(names, p.labels[id])
			}
			text := strings.Join(names, ", ")
			if len(neighbors) > 3 {
				text += fmt.Sprintf("  +%d", len(neighbors)-3)
			}
			add(label, text)
		}
	}
	if p.title == "" && len(p.in[n.ID])+len(p.out[n.ID]) == 0 {
		add("Links", "No direct connections in this scope")
	}
	offset := 0
	if full {
		p.page = h - 2
		p.limit = max(0, len(lines)-p.page)
		p.scroll = min(p.scroll, p.limit)
		offset = p.scroll
	}
	for i, s := range lines[offset:min(len(lines), offset+h-2)] {
		c.put(3, y+i+1, 11, s[:11], muted)
		c.put(14, y+i+1, c.w-17, s[11:], base)
	}
	if len(lines) > h-2 {
		hint := " i All details "
		if full {
			hint = fmt.Sprintf(" %d–%d / %d ", offset+1, offset+h-2, len(lines))
		}
		c.put(c.w-width(hint)-3, y+h-1, width(hint), hint, sky)
	}
}

// Resource instances keep a compact label in the drawing and the full
// address in the details pane. Repeated module calls retain their path.
func graphLabel(n terraform.GraphNode) (string, string) {
	if n.Label != n.ID {
		return n.Kind, n.Label
	}
	if n.Kind == "EXPLICIT" || n.Kind == "IMPLICIT" {
		return n.Kind, "module." + strings.TrimPrefix(strings.ReplaceAll(n.ID, ".module.", "."), "module.")
	}
	// Parse only the module prefix. A for_each key can itself contain periods.
	var path []string
	rest := n.ID
	for {
		part := modulePrefix.FindStringSubmatch(rest)
		if part == nil {
			break
		}
		path = append(path, part[1])
		rest = rest[len(part[0]):]
	}
	kind, name, ok := strings.Cut(rest, ".")
	if kind == "data" || kind == "ephemeral" {
		var typ string
		typ, name, ok = strings.Cut(name, ".")
		kind += "." + typ
	}
	if !ok {
		return n.Kind, n.Label
	}
	return kind, strings.Join(append(path, name), ".")
}

func (p *graphPage) drawNeighborhood(c canvas, y, h int, kind core.GraphKind) {
	title := "Configuration"
	left, right := "Needs", "Used by"
	switch kind {
	case core.GraphModules:
		title = "Module calls"
		left, right = "Parent", "Children"
	case core.GraphLinks:
		title = "Workspace links"
		left, right = "Inputs", "Consumers"
	case core.GraphPlan:
		title = "Saved changes"
		left, right = "Before", "After"
	}
	title += " · " + countLabel(len(p.all), "node") + " · " + countLabel(len(p.evidence), "link")
	c.pane(0, y, c.w, h, title, true)
	const gap = 6
	w := (c.w - 4 - 2*gap) / 3
	xs := [3]int{2, 2 + w + gap, c.w - w - 2}
	centerWidth := xs[2] - xs[1] - gap
	mid := y + 2 + (h-3)/2
	p.page = (h - 2) / 4
	p.nodeBox(c, xs[1], mid, centerWidth, p.center)
	centered(c, xs[1], y+1, centerWidth, "Focus", teal.Bold(true))
	for side, neighbors := range [][]string{p.in[p.center], p.out[p.center]} {
		x, st := xs[0], sky
		if side == 1 {
			x, st = xs[2], green
		}
		n := min(len(neighbors), p.page)
		start := window(max(0, slices.Index(neighbors, p.cursor)), len(neighbors), p.page)
		label := []string{left, right}[side]
		if n < len(neighbors) {
			label += fmt.Sprintf(" %d–%d/%d", start+1, start+n, len(neighbors))
		} else {
			label += fmt.Sprintf(" · %d", n)
		}
		centered(c, x, y+1, w, label, st)
		if n == 0 {
			centered(c, x, mid, w, "—", muted)
			continue
		}
		first := mid - 2*(n-1)
		for i, id := range neighbors[start : start+n] {
			p.nodeBox(c, x, first+4*i, w, id)
		}
		branch := xs[0] + w
		if side == 1 {
			branch = xs[2] - gap
		}
		drawBranch(c, branch, first, mid, gap, n, side == 1, st)
	}
	if len(p.near) == 1 && len(p.all) > 1 {
		centered(c, 2, mid+2, c.w-4, "Independent node · v shows all nodes", muted)
	}
}

func centered(c canvas, x, y, w int, label string, st tcell.Style) {
	c.put(x+max(0, (w-width(label))/2), y, w, label, st)
}

func (p *graphPage) nodeBox(c canvas, x, y, w int, id string) {
	n := p.nodes[id]
	st, bg := border, ocean
	style := base
	if id == p.center {
		st = sky
		style = bright
	}
	if id == p.cursor {
		st, bg, style = teal, selected, teal.Bold(true)
	}
	c.put(x, y-1, w, "╭"+strings.Repeat("─", w-2)+"╮", st)
	c.put(x, y+1, w, "╰"+strings.Repeat("─", w-2)+"╯", st)
	c.put(x, y, 1, "│", st)
	c.put(x+w-1, y, 1, "│", st)
	c.fill(x+1, y, w-2, base.Background(bg))
	kind := n.Kind
	if id != p.center && kind != "External" && kind != "Unresolved" {
		for _, pair := range [][2]string{{id, p.center}, {p.center, id}} {
			for _, evidence := range p.evidence[pair] {
				if strings.HasPrefix(evidence, "Observed · ") {
					kind = "Observed"
				} else if kind != "Observed" && strings.HasPrefix(evidence, "Declared · ") {
					kind = "Declared"
				}
			}
		}
	}
	if kind != "" {
		c.put(x+2, y-1, w-4, " "+kind+" ", graphStyle(kind).Bold(true))
	}
	if id == p.cursor {
		c.put(x+1, y, 1, "›", style.Background(bg))
	}
	value := p.labels[id]
	for n.ID == n.Label && width(value) > w-4 {
		prefix := modulePrefix.FindString(n.ID)
		if prefix == "" {
			break
		}
		n.ID = n.ID[len(prefix):]
		n.Label = n.ID
		_, value = graphLabel(n)
	}
	centered(c, x+2, y, w-4, tail(value, w-4), style.Background(bg))
}

// Route a left-to-right fan through a single spine between columns.
func drawBranch(c canvas, x, first, mid, gap, count int, outgoing bool, st tcell.Style) {
	if count == 1 {
		c.rule(x, mid, gap-1, st)
		c.put(x+gap-1, mid, 1, "▶", st)
		return
	}
	joint := x + gap/2 - 1
	last := first + 4*(count-1)
	for y := first; y <= last; y++ {
		glyph := "│"
		branch := (y-first)%4 == 0
		if branch && !outgoing || y == mid && outgoing {
			c.rule(x, y, joint-x, st)
		}
		if branch && outgoing || y == mid && !outgoing {
			c.rule(joint+1, y, x+gap-joint-2, st)
			c.put(x+gap-1, y, 1, "▶", st)
		}
		switch {
		case branch && y == mid:
			glyph = "┼"
		case y == first:
			glyph = "╮"
			if outgoing {
				glyph = "╭"
			}
		case y == last:
			glyph = "╯"
			if outgoing {
				glyph = "╰"
			}
		case branch || y == mid:
			glyph = "┤"
			if branch == outgoing {
				glyph = "├"
			}
		}
		c.put(joint, y, 1, glyph, st)
	}
}

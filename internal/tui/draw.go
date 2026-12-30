package tui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/gdamore/tcell/v2"
)

var titles = map[string]string{projects: "Projects", modules: "Modules", providers: "Providers", workspaces: "Workspaces", runs: "Runs", stateView: "State", configView: "Config"}

func (m *model) draw(s tcell.Screen) {
	c := surfaceFor(s)
	defer c.Show()
	// Keep the displayed text stable while the model and run counts advance.
	if m.mouse.active() {
		c.fill(0, 0, c.w, base)
		m.header(c)
		c.fill(0, c.h-2, c.w, base)
		c.keys(1, c.h-2, c.w-2, "y", "Copy", "Esc", "Clear selection")
		m.statusBar(c)
		return
	}
	m.mouse.panes = m.mouse.panes[:0]
	if m.mouse.enabled && m.upgrade == nil && m.picker == nil && !m.editing() {
		c.mouse = &m.mouse
	}
	c.bindings = m.bindings()
	m.w, m.h = c.w, c.h
	c.SetStyle(c.style(base))
	c.Clear()
	c.HideCursor()
	if c.w < 38 || c.h < 9 {
		c.put(0, 0, c.w, "terrafin · enlarge to 38 × 9", teal)
		c.put(0, 1, c.w, "q Detach", base)
		return
	}
	if m.upgrade != nil {
		m.drawUpgrade(c)
		return
	}
	defer m.statusBar(c)
	c.h--
	m.header(c)
	switch {
	case m.output != nil && !m.help:
		m.drawOutput(c)
	case m.graph != nil:
		if m.help {
			m.helpPanel(c)
		} else {
			m.drawGraph(c)
		}
	case m.dialog != nil:
		m.drawDialog(c)
	case m.boot:
		c.put(2, c.h/2, c.w-4, "Connecting to terrafin…", teal)
	case m.help:
		m.helpPanel(c)
	case m.runGraph != nil:
		m.drawProgress(c)
	default:
		m.drawPanes(c)
	}
}

func (m *model) drawPanes(c canvas) {
	const minHeight = 6 // Header, shortcut row and a four-line table.
	command := m.input != nil && m.input.prefix == ':'
	if command {
		n := m.commandBar(c)
		c.top += n
		c.h -= n - 1 // Reuse the shortcut row while editing a command.
		if c.h < minHeight {
			return
		}
	}
	if m.view == runs && m.focus == list && c.h >= minHeight+2 {
		n := m.quickBar(c)
		c.top += n
		c.h -= n
	} else if command && c.h > minHeight {
		c.top++ // Separate the command box from the pane below it.
		c.h--
	}
	if m.focus == preview && c.h < 15 {
		r, _ := m.current(false)
		m.details(c, 0, 1, c.w, c.h-2, r, nil)
		m.footer(c, r, nil)
		return
	}

	timeline := m.view == runs && m.timeline
	left, drawer := m.drawExplorer(c, timeline)
	w := c.w - left
	if drawer {
		if w > 0 {
			r, _ := m.current(true)
			m.details(c, left, 1, w, c.h-2, r, nil)
		}
		m.footer(c, row{}, nil)
		return
	}

	rows := m.listRows(false)
	var selected []row
	if len(m.marked) > 0 {
		selected = m.markedRows(rows, m.rowScratch)
		defer m.releaseRows(selected)
	}
	var current row
	if m.pinnedLog() > 0 {
		current, _ = m.current(false)
		if rows.len() == 0 || rows.runs[rows.index] != current.run {
			rows.index = -1
		}
	} else if rows.len() > 0 {
		current = m.rowAt(rows, rows.index)
		m.cursor[m.view] = current.id
	}
	h := m.listHeight(c.h, rows.len(), timeline)
	title := m.listTitle(w, rows.len(), len(selected))
	var project, action string
	if timeline && h < 6 && current.run != nil {
		title += " / " + laneIdentity(current.run)
	} else if timeline {
		project, action = m.sharedLabels(m.runList.summary)
		title += "  /  " + m.timelineTitle(project, action)
	}
	c.pane(left, 1, w, h, title, m.focus == list)
	if m.focus == list && current.run != nil && m.view == runs {
		m.runTitleKeys(c, current.run, w-width(title)-7)
	}
	if timeline && len(m.runList.summary) > 0 && h >= 6 {
		m.drawTimeline(c, h, rows.runs, rows.index, project, action)
	} else {
		m.table(c, left+1, 3, w-2, h-3, rows)
	}
	if h < c.h-2 {
		r := current
		if m.focus == explorer {
			r, _ = m.current(true)
		}
		top := h + 2
		m.details(c, left, top, w, c.h-1-top, r, selected)
	}
	m.footer(c, current, selected)
}

func (m *model) drawExplorer(c canvas, timeline bool) (left int, drawer bool) {
	projectCount := len(m.snap.Catalog.Projects)
	compact := c.w < 100 || timeline || isDependencyView(m.view) || m.view == configView || m.view == projects || m.view == workspaces && projectCount == 1
	w := 0
	switch {
	case compact && m.focus == explorer:
		drawer = true
		w = c.w
		if c.w >= 76 {
			w = min(40, c.w*2/5)
		}
	case !compact && projectCount > 0:
		w = min(34, max(25, c.w*23/100))
	default:
		return 0, false
	}
	c.pane(0, 1, w, c.h-2, "1 Explorer", m.focus == explorer)
	m.tree(c, w-1)
	return w + 1, drawer // Leave one blank cell between pane borders.
}

func (m *model) listHeight(h, n int, timeline bool) int {
	switch {
	case h < 15 || n == 0 && m.focus == list:
		return h - 2
	case m.focus == preview:
		return 4 + (h-6)/4
	case m.view == configView:
		return min(h-9, max(6, n+3))
	case m.view == stateView:
		return 4 + (h-6)*45/100
	case timeline:
		// Keep the legend and at least six lanes before splitting the
		// timeline. The operator can still open the log with 3.
		height := min(h-8, max(8, n+5))
		if height < min(6, n)+5 {
			return h - 2
		}
		return height
	default:
		return min(h-8, max(6, n+3))
	}
}

func (m *model) listTitle(w, n, selected int) string {
	label := "2 " + titles[m.view]
	if len(m.marked) != selected {
		label += " · Selection changed"
	} else if selected > 0 {
		label += fmt.Sprintf(" · %d selected", selected)
	}
	count := " · " + strconv.Itoa(n)
	filter := func(total int) string {
		if m.filter == "" {
			return ""
		}
		return fmt.Sprintf("/%d  /%s", total, m.filter)
	}
	switch m.view {
	case modules, providers:
		if m.dependencies.choosing {
			label = "2 Scope"
		}
		return m.dependencyTitle(w, label+count)
	case configView:
		count += filter(len(m.settings))
		const path = "  /  ~/.config/terrafin/config.yaml"
		if m.filter == "" && width(label+count+path) <= w-6 {
			count += path
		}
	case projects:
		count += filter(len(m.snap.Catalog.Projects))
	case workspaces:
		return m.workspaceTitle(w, label, count+filter(len(m.snap.Workspaces[m.root])))
	case stateView:
		label += "  /  " + m.label(m.state.target)
		count += filter(len(m.state.resources))
		if !m.state.stale && m.state.cache != "" {
			count += " · " + m.state.cache
		}
	case runs:
		if m.quick.includesArchive() && m.snap.MoreArchives {
			count += "+"
		}
		if !m.timeline && m.sortColumn == 0 {
			count += filter(max(m.snap.Total, len(m.snap.Runs)))
		} else if m.filter != "" {
			count += "  /" + m.filter
		}
		if m.sortColumn != 0 {
			sortName := map[rune]string{'I': "Run", 'G': "Group", 'T': "Target", 'A': "Action", 'S': "Status"}[m.sortColumn]
			count += " · " + sortName + sortArrow(m.descending)
		}
	}
	return label + count
}

func (m *model) dependencyTitle(w int, title string) string {
	if m.dependencies.directOnly {
		title += " · ! direct only"
	} else if n := len(m.dependencies.issues); n > 0 {
		title += fmt.Sprintf(" · !%d partial", n)
	}
	scope, query := m.dependencyScopeName(), ""
	if m.filter != "" {
		query = "  /" + m.filter
	}
	room := w - 6 - width(title)
	if width("  /  "+scope+query) <= room {
		return title + "  /  " + scope + query
	}
	query = clip(strings.TrimPrefix(query, " "), max(4, room-8))
	return title + " " + tail(scope, room-width(query)-1) + query
}

func (m *model) workspaceTitle(w int, label, count string) string {
	if m.filter == "" {
		if m.blockedRoot() {
			count = " · blocked"
		}
		count += m.inventoryTotal(m.root, false)
	}
	p, ok := m.snap.Project(m.root)
	if m.root == "" || !ok {
		return label + count
	}
	project := m.projectName(p.Path)
	if room := w - 11 - width(label+count); room >= min(12, width(project)) {
		return label + "  /  " + middle(project, room) + count
	}
	// Keep the project and marks ahead of optional inventory totals.
	if width(label)+width(project)+3 > w-6 {
		label = strings.Replace(label, "Workspaces", "WS", 1)
	}
	room := w - 9 - width(label)
	query := ""
	if m.filter != "" {
		query = clip("  /"+m.filter, room-min(8, width(project)))
	}
	return label + " / " + middle(project, room-width(query)) + query
}

func countLabel(n int, noun string) string {
	if n != 1 {
		noun += "s"
	}
	return fmt.Sprintf("%d %s", n, noun)
}

func window(index, count, height int) int {
	return max(0, min(count-height, index-height/2))
}

func (m *model) followTarget() {
	r, ok := m.current(false)
	if !ok {
		return
	}
	root := r.target.Root
	if r.kind == projects {
		root = r.project.Path
	}
	if root != "" {
		m.cursor["tree"] = root
		if r.target.Workspace != "" && m.expanded[root] {
			m.cursor["tree"] += "\x00" + r.target.Workspace
		}
	}
}

func (m *model) tree(c canvas, w int) {
	if m.focus != explorer {
		m.followTarget()
	}
	rows := m.treeRows(m.rowScratch)
	defer m.releaseRows(rows)
	idx := m.index(rows, true)
	if len(rows) > 0 {
		if id := m.cursor["tree"]; m.focus == explorer && id != "" && id != rows[idx].id {
			idx = -1 // Wait for a new selection after a target disappears.
		} else {
			m.cursor["tree"] = rows[idx].id
		}
	}
	height, top := c.h-4, 2
	start := window(idx, len(rows), height)
	filtering := m.focus == explorer && m.treeFilter != ""
	if m.focus == explorer {
		root, _, child := strings.Cut(m.cursor["tree"], "\x00")
		// Keep the actionable parent in sight after scrolling or filtering.
		if child && (filtering || len(rows) > 0 && rows[start].kind == workspaces && rows[start].project.Path == root) {
			c.put(3, top, w-5, "▾ "+middle(m.projectName(root), w-7), sky.Bold(true))
			top++
			height--
			start = window(idx, len(rows), height)
		}
		m.page = height
	}
	showManaged := false
	for i := start; i < min(len(rows), start+height); i++ {
		r := rows[i]
		y := top + i - start
		st := base
		marker := "  ▸ "
		if m.nerdFont {
			marker = "  \uf07b "
			if m.expanded[r.project.Path] {
				marker = "  \uf07c "
			}
		} else if m.expanded[r.project.Path] {
			marker = "  ▾ "
		}
		if r.kind == workspaces {
			marker = "    " + workspaceMarker(r.status) + " "
			st = muted
		}
		if m.loading[r.project.Path] && r.kind == projects {
			marker = "  … "
		}
		if r.status == "blocked" {
			st = red
		}
		if i == idx {
			bg := surface
			if m.focus == explorer {
				bg = selected
				marker = "›" + marker[1:]
			}
			st = bright.Background(bg)
			c.fill(1, y, w-1, st)
		}
		n := width(marker)
		markStyle := st
		if r.kind == workspaces {
			_, bg, _ := st.Decompose()
			markStyle = color(r.status).Background(bg)
		}
		c.put(1, y, n, marker, markStyle)
		labelW := w - 2 - n
		label := r.name
		if r.target.Current {
			label += " *"
		}
		if r.kind == workspaces && r.inventory.Ready {
			count := strconv.Itoa(r.inventory.Managed)
			if width(label)+width(count)+2 <= labelW {
				_, bg, _ := st.Decompose()
				c.put(w-width(count)-1, y, width(count), count, muted.Background(bg))
				showManaged = true
				labelW -= width(count) + 1
			}
		}
		c.put(1+n, y, labelW, middle(label, labelW), st)
	}
	if filtering {
		c.put(15, 1, w-16, " /"+m.treeFilter+" ", sky.Bold(true))
	} else if showManaged {
		c.put(w-9, 1, 9, " MANAGED ", muted.Bold(true))
	}
	if len(rows) == 0 {
		message := "No projects"
		if filtering {
			message = "No matches"
		}
		c.put(2, 3, w-3, message, muted)
	}
}

func workspaceMarker(status string) string {
	switch status {
	case "check", "blocked", "interrupted", "failed":
		return "!"
	case "review":
		return "○"
	case "queued", "canceling", "running":
		return "●"
	case "clean", "succeeded":
		return "✓"
	default:
		return "·"
	}
}

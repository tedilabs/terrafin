package tui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/tedilabs/terrafin/internal/core"
	tf "github.com/tedilabs/terrafin/internal/terraform"
)

var titles = map[string]string{projects: "Projects", modules: "Modules", providers: "Providers", workspaces: "Workspaces", runs: "Runs", stateView: "State"}

func (m *model) draw(s tcell.Screen) {
	c := surfaceFor(s)
	c.bindings = m.bindings()
	m.w, m.h = c.w, c.h
	c.SetStyle(c.style(base))
	c.Clear()
	c.HideCursor()
	defer c.Show()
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
	if m.graph != nil {
		if m.help {
			m.helpPanel(c)
		} else {
			m.drawGraph(c)
		}
		return
	}
	if m.dialog != nil {
		m.drawDialog(c)
		return
	}
	if m.boot {
		c.put(2, c.h/2, c.w-4, "Connecting to terrafin…", teal)
		return
	}
	if m.help {
		m.helpPanel(c)
		return
	}
	if m.runGraph != nil {
		m.drawProgress(c)
		return
	}
	if m.view == runs && m.focus == list {
		n := m.quickBar(c)
		c.top += n
		c.h -= n
	}
	if m.focus == preview && c.h < 15 {
		r, _ := m.current(false)
		m.details(c, 0, 1, c.w, c.h-2, r, nil)
		m.footer(c, r, nil)
		return
	}
	timeline := m.view == runs && m.timeline
	compact := c.w < 100 || timeline || isDependencyView(m.view) || m.view == projects || m.view == workspaces && len(m.snap.Catalog.Projects) == 1
	drawer := m.focus == explorer && compact
	tree := len(m.snap.Catalog.Projects) > 0
	treeWidth := 0
	if tree && !compact {
		treeWidth = min(34, max(25, c.w*23/100))
	}
	if drawer {
		treeWidth = c.w
		if c.w >= 76 {
			treeWidth = min(40, c.w*2/5)
		}
	}
	mid := c.h - 2
	if c.h >= 15 {
		mid = 4 + (c.h-6)*45/100
		if m.focus == preview {
			mid = 4 + (c.h-6)/4
		}
	}
	// Keep a blank cell between complete pane borders in both directions.
	split := 0
	if treeWidth > 0 {
		c.pane(0, 1, treeWidth, c.h-2, "1 Explorer", m.focus == explorer)
		m.tree(c, treeWidth-1)
		split = treeWidth + 1
	}
	if drawer && split < c.w {
		r, _ := m.current(true)
		m.details(c, split, 1, c.w-split, c.h-2, r, nil)
	}
	var current row
	var selected []row
	if !drawer {
		rows := m.listRows(false)
		n := rows.len()
		selected = m.marked.targets(rows.items)
		changed := len(m.marked) != len(selected)
		if m.focus != preview && c.h >= 15 && m.view != stateView {
			mid = min(c.h-8, max(6, n+3))
			if timeline {
				mid = min(c.h-8, max(8, n+5))
				// Keep the legend and at least six lanes before splitting
				// the timeline. The operator can still open the log with 3.
				if mid < min(6, n)+5 {
					mid = c.h - 2
				}
			}
		}
		idx := rows.index
		if m.pinnedLog() > 0 {
			current, _ = m.current(false)
			if n == 0 || rows.runs[idx] != current.run {
				idx = -1
			}
		} else if n > 0 {
			current = m.rowAt(rows, idx)
			m.cursor[m.view] = current.id
		} else if m.focus == list {
			mid = c.h - 2
		}
		title := "2 " + titles[m.view]
		if changed {
			title += " · Selection changed"
		} else if len(m.marked) > 0 {
			title += fmt.Sprintf(" · %d selected", len(m.marked))
		}
		contextAt := len(title)
		if m.view == stateView {
			title += "  /  " + m.label(m.state.target)
		}
		if m.view == workspaces && m.blockedRoot() && m.filter == "" {
			title += " · blocked"
		} else {
			title += fmt.Sprintf(" · %d", n)
		}
		if isDependencyView(m.view) {
			if m.dependencies.choosing {
				title = "2 Scope · " + strconv.Itoa(n)
			}
			if m.dependencies.directOnly {
				title += " · ! direct only"
			} else if n := len(m.dependencies.issues); n > 0 {
				title += fmt.Sprintf(" · !%d partial", n)
			}
			scope, query := m.dependencyScopeName(), ""
			if m.filter != "" {
				query = "  /" + m.filter
			}
			room := c.w - split - 6 - width(title)
			if width("  /  "+scope+query) <= room {
				title += "  /  " + scope + query
			} else {
				query = clip(strings.TrimPrefix(query, " "), max(4, room-8))
				title += " " + tail(scope, room-width(query)-1) + query
			}
		}
		if m.view == runs && m.quick.includesArchive() && m.snap.MoreArchives {
			title += "+"
		}
		if m.filter != "" && !isDependencyView(m.view) {
			total := map[string]int{projects: len(m.snap.Catalog.Projects), workspaces: len(m.snap.Workspaces[m.root]), runs: max(m.snap.Total, len(m.snap.Runs)), stateView: len(m.state.resources)}
			if timeline || m.view == runs && m.sortColumn != 0 {
				title += "  /" + m.filter
			} else {
				title += fmt.Sprintf("/%d  /%s", total[m.view], m.filter)
			}
		}
		if m.view == runs && m.sortColumn != 0 {
			sortName := map[rune]string{'I': "Run", 'G': "Group", 'T': "Target", 'A': "Action", 'S': "Status"}[m.sortColumn]
			title += " · " + sortName + sortArrow(m.descending)
		}
		var project, action string
		if timeline && mid < 6 && current.run != nil {
			title += " / " + laneIdentity(current.run)
		} else if timeline {
			project, action = m.sharedLabels(rows.runs)
			title += "  /  " + m.timelineTitle(project, action)
		}
		if m.view == workspaces && m.filter == "" {
			title += m.inventoryTotal(m.root, false)
		}
		if m.view == stateView && !m.state.stale && m.state.cache != "" {
			title += " · " + m.state.cache
		}
		if m.view == workspaces && m.root != "" {
			if p, ok := m.snap.Project(m.root); ok {
				project := m.projectName(p.Path)
				if room := c.w - split - 11 - width(title); room >= min(12, width(project)) {
					title = title[:contextAt] + "  /  " + tail(project, room) + title[contextAt:]
				} else {
					// Keep the project and marks ahead of optional inventory totals.
					label := title[:contextAt]
					if width(label)+width(project)+3 > c.w-split-6 {
						label = strings.Replace(label, "Workspaces", "WS", 1)
					}
					room := c.w - split - 9 - width(label)
					query := ""
					if m.filter != "" {
						query = clip("  /"+m.filter, room-min(8, width(project)))
					}
					title = label + " / " + tail(project, room-width(query)) + query
				}
			}
		}
		c.pane(split, 1, c.w-split, mid, title, m.focus == list)
		if m.focus == list && current.run != nil && current.run.HasRunGraph() && m.view == runs {
			hint := " " + c.bindings.Label("v") + " Run graph "
			if width(title)+width(hint)+7 <= c.w-split {
				c.put(c.w-width(hint)-2, 1, width(hint), hint, sky.Bold(true))
			}
		}
		if timeline && n > 0 && mid >= 6 {
			m.drawTimeline(c, mid, rows.runs, idx, project, action)
		} else {
			m.table(c, split+1, 3, c.w-split-2, mid-3, rows, idx)
		}
		if mid < c.h-2 {
			r := current
			if m.focus == explorer {
				r, _ = m.current(true)
			}
			top := mid + 2
			m.details(c, split, top, c.w-split, c.h-1-top, r, selected)
		}
	}
	m.footer(c, current, selected)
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
	height := c.h - 4
	if m.focus == explorer {
		m.page = height
	}
	start := window(idx, len(rows), height)
	showManaged := false
	for i := start; i < min(len(rows), start+height); i++ {
		r := rows[i]
		y := 2 + i - start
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
		c.put(1+n, y, labelW, tail(label, labelW), st)
	}
	if showManaged {
		c.put(w-9, 1, 9, " MANAGED ", muted.Bold(true))
	}
	if len(rows) == 0 {
		c.put(2, 3, w-3, "No projects", muted)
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

type column struct {
	title  string
	size   int
	format func(row) string
}

func (m *model) columns(w int, rows []row) []column {
	var before, after []column
	title := "PROJECT"
	short := w < 60
	status := column{"STATUS", 11, func(r row) string { return r.status }}
	switch m.view {
	case modules, providers:
		return m.dependencyColumns(w)
	case projects:
		if !short {
			after = append(after, column{"WORKSPACES", 11, func(r row) string {
				if n := m.workspaceCount(r); n >= 0 {
					return strconv.Itoa(n)
				}
				return "—"
			}})
		}
		if w >= 68 {
			after = append(after, column{"MANAGED", 10, func(r row) string {
				return m.inventoryTotal(r.project.Path, true)
			}})
		}
		if w >= 42 {
			after = append(after, column{"BACKEND", 10, func(r row) string { return r.project.Kind }})
		}
	case workspaces:
		return workspaceColumns(w, rows)
	case stateView:
		n := w - 4 - status.size
		return []column{{"RESOURCE ADDRESS", n, func(r row) string { return tail(r.name, n-1) }}, status}
	case runs:
		title = "TARGET"
		before = append(before, column{"RUN", 7, func(r row) string { return "#" + r.id }})
		if w >= 87 {
			before = append(before, column{"GROUP", 7, func(r row) string { return "G" + strconv.Itoa(r.run.Group) }})
		}
		if w >= 47 {
			after = append(after, column{"ACTION", 9, func(r row) string { return string(r.run.Action) }})
		}
		if w >= 68 {
			after = append(after, column{"CHANGES", 15, func(r row) string { return counts(r.run) }})
		}
		if w >= 82 {
			after = append(after, column{"TIME", 8, func(r row) string { return elapsed(r.run, m.now) }})
		}
	}
	after = append(after, status)
	n := w - 4
	for _, col := range before {
		n -= col.size
	}
	for _, col := range after {
		n -= col.size
	}
	cols := append(before, column{title, n, func(r row) string {
		if r.kind == runs {
			if r.run.Job.Targeted() {
				label := " · " + countLabel(len(r.run.Job.Addresses), "target")
				if n-width(label) < 12 {
					label = fmt.Sprintf(" [%d]", len(r.run.Job.Addresses))
				}
				return runTarget(r, n-1-width(label)) + label
			}
			return runTarget(r, n-1)
		}
		return tail(r.name, n-1)
	}})
	return append(cols, after...)
}

func counts(r *core.Run) string {
	if r.Status == core.Pending && !r.Job.Action.IsState() {
		return planImpact(r.Counts)
	}
	if r.Status == core.Clean {
		return "no changes"
	}
	if r.Counts == (tf.Counts{}) {
		return "—"
	}
	return r.Counts.String()
}
func elapsed(r *core.Run, now time.Time) string {
	if r.Started.IsZero() {
		return "—"
	}
	if !r.Ended.IsZero() {
		now = r.Ended
	}
	d := now.Sub(r.Started)
	if d < time.Second {
		return "<1s"
	}
	return d.Round(time.Second).String()
}

func (m *model) table(c canvas, x, y, w, h int, rows rowList, idx int) {
	if m.focus == list {
		m.page = h
	}
	start := window(idx, rows.len(), h)
	offset := 3
	if len(m.marked) > 0 {
		offset += 4
	}
	cols := m.columns(w-offset+3, rows.items)
	pos := x + offset
	for _, col := range cols {
		label, st := col.title, muted.Bold(true)
		if arrow := m.columnArrow(col.title); arrow != "" {
			label += arrow
			st = teal.Bold(true)
		}
		c.put(pos, y-1, col.size-1, label, st)
		pos += col.size
	}
	if rows.len() == 0 {
		msg := m.empty()
		for i, line := range wrap(msg, w-5) {
			if i >= h {
				break
			}
			c.put(x+2, y+i, w-4, line, muted)
		}
	}
	for k := start; k < min(rows.len(), start+h); k++ {
		r := m.rowAt(rows, k)
		ty := y + k - start
		bg := ocean
		if idx == k && m.focus != explorer {
			bg = c.selectedRow(x, ty, w, m.focus == list)
		}
		if r.kind == runs && m.quick == allRuns && !r.run.Open() {
			c.put(x+2, ty, 1, "A", muted.Bold(true).Background(bg))
		}
		if len(m.marked) > 0 {
			if m.marked.contains(r) {
				c.put(x+3, ty, 3, "[x]", teal.Bold(true).Background(bg))
			} else {
				c.put(x+3, ty, 3, "[ ]", muted.Background(bg))
			}
		}
		pos = x + offset
		for _, col := range cols {
			value := col.format(r)
			st := base
			switch col.title {
			case "STATUS", "RESULT":
				st = color(r.status)
			case "MANAGED":
				st = bright
				if value == "0" || value == "—" {
					st = muted
				}
			case "STATE":
				st = inventoryColor(value)
			case "PROJECT", "WORKSPACE", "ROOT", "TARGET", "MODULE", "PROVIDER", "SCOPE":
				st = st.Bold(idx == k)
			case "KIND":
				if r.project.Problem != "" {
					st = amber
				}
			case "TYPE":
				if r.dependency.implicit {
					st = teal
				}
			case "VERSION":
				st = sky
			case "LOCKED":
				if value == "mixed" {
					st = amber
				} else if value == "—" {
					st = muted
				}
			case "LATEST":
				switch value {
				case "—", "…":
					st = muted
				case "!":
					st = amber
				default:
					st = teal
				}
			case "WS", "WORKSPACES":
				if isDependencyView(r.kind) {
					st = teal
				}
			case "RUN":
				st = sky
			case "CHANGES":
				c.changes(pos, ty, col.size-1, value, bg)
				pos += col.size
				continue
			case "ACTION":
				if value == "destroy" {
					st = red
				}
			default:
				st = muted
			}
			c.put(pos, ty, col.size-1, value, st.Background(bg))
			pos += col.size
		}
	}
}

func (m *model) blockedRoot() bool {
	p, ok := m.snap.Project(m.root)
	return ok && p.Problem != ""
}

// A resumed client has no directory to rescan until it opens a run.
func (m *model) resumeHint() string {
	if m.snap.Total == 0 && len(m.snap.Runs) == 0 {
		return "No runs · q then terrafin -a"
	}
	return "Select a run in :runs · Ctrl+L"
}

const scanHint = "q then run terrafin -a"

func (m *model) empty() string {
	if isDependencyView(m.view) && !m.dependencies.choosing && m.missingDependencyScope() {
		return "Scope missing · " + m.keybindings[m.view].Label("s") + " Scope"
	}
	if m.view == runs {
		message, _ := m.emptyRuns()
		return message
	}
	if m.filter != "" {
		return "No matches · Esc clears the filter"
	}
	if m.snap.Catalog.Root == "" {
		return m.resumeHint()
	}
	switch m.view {
	case modules, providers:
		switch {
		case m.dependencies.loading:
			return "Reading " + dependencyName(m.view) + " declarations…"
		case m.dependencies.err != "":
			return m.dependencies.err
		case len(m.snap.Catalog.Projects) == 0:
			return "No projects · Ctrl+R to rescan"
		case len(m.dependencies.issues) > 0:
			return "Incomplete scan · " + strings.Join(m.dependencies.issues, "\n")
		}
		return "No " + dependencyName(m.view) + " declarations in this scope · " + m.keybindings[m.view].Label("s") + " Scope"
	case projects:
		return "No Terraform projects found\n" + m.snap.Catalog.Root + "\n\nCtrl+R to rescan"
	case stateView:
		if m.state.stale {
			return "State changed · " + m.keybindings[stateView].Label("s") + " to reload"
		}
		return "No resource instances · state may still contain outputs"
	case workspaces:
		if m.loading[m.root] {
			return "Loading workspaces…"
		}
		if p, ok := m.snap.Project(m.root); !ok {
			return "No project selected · :projects to browse"
		} else if p.MissingConfig() {
			return "No Terraform files here\n" + scanHint + "\n" + p.Path
		} else if p.Problem != "" {
			return "Blocked · " + p.Problem + "\n" + p.Path + "\n\nFix the configuration, then press Ctrl+R to rescan"
		}
		if issue := m.issues[m.root]; issue != "" {
			return issue + "\nCtrl+L to retry"
		}
		return "No workspaces · Ctrl+L to reload"
	}
	return ""
}

package tui

import (
	"fmt"
	"path/filepath"
	"strconv"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/tedilabs/terrafin/internal/core"
	tf "github.com/tedilabs/terrafin/internal/terraform"
)

var titles = map[string]string{projects: "Projects", workspaces: "Workspaces", runs: "Runs", sessions: "Sessions", stateView: "State"}

func (m *model) draw(s tcell.Screen) {
	c := surfaceFor(s)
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
	m.header(c)
	if m.dialog != nil {
		m.drawDialog(c)
		return
	}
	if m.boot {
		c.put(2, c.h/2, c.w-4, "Opening session…", teal)
		return
	}
	if c.h >= 19 && c.w >= 64 && !m.picker && m.history == "" {
		m.viewBar(c)
		c.top++
		c.h--
	}
	if m.focus == preview && c.h < 15 {
		r, _ := m.current(false)
		m.details(c, 0, 1, c.w, c.h-2, r, nil)
		if m.help {
			m.helpPanel(c)
		}
		m.footer(c, r, false)
		return
	}
	timeline := m.view == runs && m.timeline
	compact := c.w < 100 || timeline || m.view == projects || m.view == workspaces && len(m.snap.Session.Catalog.Projects) == 1
	drawer := m.focus == explorer && compact
	tree := !m.picker && m.history == "" && m.view != sessions
	split := 0
	if tree && !compact {
		split = min(34, max(25, c.w*23/100))
	}
	if drawer {
		split = c.w - 1
		if c.w >= 76 {
			split = min(40, c.w*2/5)
		}
	}
	mid := c.h - 2
	if c.h >= 15 {
		mid = 4 + (c.h-6)*45/100
		if m.focus == preview {
			mid = 4 + (c.h-6)/4
		}
	}
	if split > 0 {
		st := border
		if m.focus == explorer {
			st = teal
		}
		c.box(0, 1, split+1, c.h-2, "1 Explorer", st)
		m.tree(c, split)
	}
	if drawer && split < c.w-1 {
		r, _ := m.current(true)
		m.details(c, split, 1, c.w-split, c.h-2, r, nil)
		c.put(split, 1, 1, "┬", teal)
		c.put(split, c.h-2, 1, "┴", border)
	}
	var current row
	changed := false
	if !drawer {
		rows := m.rows(false)
		selected := m.marked.targets(rows)
		changed = len(m.marked) != len(selected)
		if m.focus != preview && c.h >= 15 && m.view != stateView {
			mid = min(c.h-8, max(6, len(rows)+3))
			if timeline {
				mid = min(c.h-8, max(8, len(rows)+5))
			}
		}
		idx := m.index(rows, false)
		if len(rows) > 0 {
			m.cursor[m.view] = rows[idx].id
			current = rows[idx]
		} else if m.focus == list {
			mid = c.h - 2
		}
		title := "2 " + titles[m.view]
		if changed {
			title += " · Selection changed"
		} else if len(m.marked) > 0 {
			title += fmt.Sprintf(" · %d selected", len(m.marked))
		}
		if m.picker {
			title = "Resume a session"
		}
		contextAt := len(title)
		if m.view == stateView {
			title += "  /  " + m.label(m.state.target)
		}
		if m.history != "" {
			title += "  /  history"
		}
		if m.view == workspaces && m.blockedRoot() && m.filter == "" {
			title += " · blocked"
		} else {
			title += fmt.Sprintf(" · %d", len(rows))
		}
		if timeline {
			title += "  /  " + m.timelineTitle(rows)
		}
		if m.view == workspaces && m.filter == "" {
			title += m.inventoryTotal(m.root, false)
		}
		if m.filter != "" {
			total := map[string]int{projects: len(m.snap.Session.Catalog.Projects), workspaces: len(m.snap.Session.Workspaces[m.root]), runs: len(m.snap.Session.Runs), sessions: len(m.recent), stateView: len(m.state.resources)}
			if timeline {
				title += "  /" + m.filter
			} else {
				title += fmt.Sprintf("/%d  /%s", total[m.view], m.filter)
			}
		}
		if m.view == stateView && !m.state.stale && m.state.cache != "" {
			title += " · " + m.state.cache
		}
		st := border
		if m.view == workspaces && m.root != "" {
			if p, ok := m.snap.Session.Project(m.root); ok {
				if room := c.w - split - 11 - width(title); room > 3 {
					title = title[:contextAt] + "  /  " + tail(name(p), room) + title[contextAt:]
				}
			}
		}
		if m.focus == list {
			st = teal
		}
		c.box(split, 1, c.w-split, mid, title, st)
		if split > 0 {
			c.put(split, 1, 1, "┬", st)
		}
		if timeline && len(rows) > 0 {
			m.drawTimeline(c, mid, rows, idx)
		} else {
			m.table(c, split+1, 3, c.w-split-2, mid-3, rows, idx)
		}
		if mid < c.h-2 {
			r := current
			if m.focus == explorer {
				r, _ = m.current(true)
			}
			m.details(c, split, mid, c.w-split, c.h-1-mid, r, selected)
		}
		if split > 0 {
			c.put(split, c.h-2, 1, "┴", border)
		}
	}
	if m.help {
		m.helpPanel(c)
	}
	m.footer(c, current, changed)
}

func countLabel(n int, noun string) string {
	if n != 1 {
		noun += "s"
	}
	return fmt.Sprintf("%d %s", n, noun)
}

func (m *model) viewBar(c canvas) {
	x := 1
	for _, view := range views {
		label := ":" + view
		st := muted
		if view == m.view || view == workspaces && m.view == stateView {
			label = "[" + label + "]"
			st = teal.Bold(true).Background(surface)
		} else if c.w >= 86 {
			label = " " + label + " "
		}
		x = c.put(x, 1, width(label), label, st) + 1
	}
	links := []string{"?", "Keys", "q", "Detach"}
	if c.w >= 76 {
		links = append([]string{"/", "Filter"}, links...)
	}
	if c.w >= 80 && m.view != sessions {
		links = append([]string{"1", "Explorer"}, links...)
	}
	length := 0
	for i := 0; i < len(links); i += 2 {
		length += width(links[i]+links[i+1]) + 3
	}
	c.keys(max(x, c.w-length+1), 1, length-2, links...)
}

func (m *model) header(c canvas) {
	s := m.snap.Session
	x := c.put(1, 0, 12, " terrafin ", teal.Bold(true).Reverse(true)) + 2
	if m.picker {
		c.put(x, 0, c.w-x-1, "Resume  /  Choose a previous session", bright)
		return
	}
	if s.ID == "" {
		return
	}
	var active, queued, review, failed int
	for i := range s.Runs {
		r := &s.Runs[i]
		switch {
		case r.Status == core.Queued:
			queued++
		case r.Status.Active():
			active++
		case r.Status == core.Pending:
			review++
		case r.Status == core.Failed || r.Unresolved:
			failed++
		}
	}
	id := shortID(s.ID)
	right := c.w - 2
	badge := func(label string, style tcell.Style) {
		start := right - width(label) + 1
		if start < x+len(id)+2 {
			return
		}
		c.put(start, 0, width(label), label, style)
		right = start - 3
	}
	if m.snap.ReadOnly {
		label := "READ ONLY"
		if c.w >= 49 && m.canClaim() {
			label += " · C Take control"
		}
		badge(label, amber.Bold(true))
	}
	if m.snap.Warning != "" {
		badge("LOG ERROR", red.Bold(true))
	}
	if !m.snap.SupportsInventory {
		badge("OLD DAEMON", amber.Bold(true))
	}
	if m.view == runs {
		label := ":parallel "
		if m.snap.ReadOnly || m.history != "" || !m.snap.SupportsLiveLimit {
			label = "Limit "
		}
		badge(label+strconv.Itoa(s.Settings.MaxParallel), sky)
	}
	if m.view == runs && m.timeline {
		badge("Session · "+countLabel(len(s.Runs), "run"), muted)
	} else {
		if failed > 0 {
			badge(fmt.Sprintf("%d failed", failed), red)
		}
		if queued > 0 {
			badge(fmt.Sprintf("%d queued", queued), amber)
		}
		if active > 0 {
			badge(fmt.Sprintf("%d running", active), teal)
		}
		if review > 0 {
			badge(fmt.Sprintf("%d in review", review), amber)
		}
		if !m.snap.ReadOnly {
			if m.scan {
				badge("Rescanning…", teal)
			} else {
				badge(countLabel(len(s.Runs), "run"), muted)
			}
		}
	}
	if m.view == workspaces && m.focus != explorer {
		for _, t := range s.Workspaces[m.root] {
			if t.Current {
				badge("Terraform current · "+t.Workspace, sky)
				break
			}
		}
	}
	maxName := max(0, right-x-len(id)-3)
	if maxName > 1 {
		x = c.put(x, 0, maxName, filepath.Base(s.Catalog.Root), bright)
		x = c.put(x, 0, 3, " / ", border)
	}
	c.put(x, 0, right-x+1, id, sky)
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
	rows := m.rows(true)
	idx := m.index(rows, true)
	if len(rows) > 0 {
		m.cursor["tree"] = rows[idx].id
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
		if m.expanded[r.project.Path] {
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
	case projects:
		if !short {
			after = append(after, column{"WORKSPACES", 11, func(r row) string {
				if n := m.workspaceCount(r); n >= 0 {
					return strconv.Itoa(n)
				}
				return "—"
			}})
		}
		if w >= 68 && m.snap.SupportsInventory {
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
		return []column{{"RESOURCE ADDRESS", w - 4, func(r row) string { return tail(r.name, w-5) }}}
	case runs:
		title = "TARGET"
		if w >= 47 {
			before = append(before, column{"RUN", 7, func(r row) string { return "#" + r.id }})
		}
		if w >= 87 {
			before = append(before, column{"GROUP", 7, func(r row) string { return "G" + strconv.Itoa(r.run.Group) }})
		}
		after = append(after, column{"ACTION", 9, func(r row) string { return string(r.run.Action) }})
		if w >= 68 {
			after = append(after, column{"CHANGES", 15, func(r row) string { return counts(r.run) }})
		}
		if w >= 82 {
			after = append(after, column{"TIME", 8, func(r row) string { return elapsed(r.run, m.now) }})
		}
	case sessions:
		title = "ROOT"
		if w >= 44 {
			before = append(before, column{"SESSION", 10, func(r row) string { return shortID(r.id) }})
		}
		if !short {
			after = append(after, column{"RUNS", 6, func(r row) string { return strconv.Itoa(r.summary.Runs) }})
		}
		if w >= 75 {
			after = append(after, column{"LAST ACTIVE", 15, func(r row) string { return r.summary.Updated.Local().Format("Jan 02 15:04") }})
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
			return runTarget(r, n-1)
		}
		if r.kind == sessions && width(r.name) >= n && n >= 10 {
			head, _ := cut(r.name, (n-1)/2)
			return head + tail(r.name, n-1-width(head))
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

func (m *model) table(c canvas, x, y, w, h int, rows []row, idx int) {
	if m.focus == list {
		m.page = h
	}
	start := window(idx, len(rows), h)
	offset := 3
	if len(m.marked) > 0 {
		offset += 4
	}
	cols := m.columns(w-offset+3, rows)
	pos := x + offset
	for _, col := range cols {
		c.put(pos, y-1, col.size-1, col.title, muted.Bold(true))
		pos += col.size
	}
	if len(rows) == 0 {
		msg := m.empty()
		for i, line := range wrap(msg, w-5) {
			if i >= h {
				break
			}
			c.put(x+2, y+i, w-4, line, muted)
		}
	}
	for k := start; k < min(len(rows), start+h); k++ {
		r := rows[k]
		ty := y + k - start
		bg := ocean
		if idx == k && m.focus != explorer {
			bg = surface
			if m.focus == list {
				bg = selected
			}
			c.fill(x, ty, w, base.Background(bg))
			c.put(x+1, ty, 1, "›", teal.Background(bg).Bold(true))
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
			case "PROJECT", "WORKSPACE", "ROOT", "TARGET":
				st = st.Bold(idx == k)
			case "RUN", "SESSION":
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
	p, ok := m.snap.Session.Project(m.root)
	return ok && p.Problem != ""
}

func (m *model) empty() string {
	if m.filter != "" {
		return "No matches · Esc clears the filter"
	}
	switch m.view {
	case sessions:
		return "No sessions yet. Run terrafin in a Terraform project to begin."
	case runs:
		return "No runs yet · :workspaces to choose a target, then p to plan."
	case projects:
		return "No Terraform projects found\n" + m.snap.Session.Catalog.Root + "\n\nCtrl+R to rescan"
	case stateView:
		if m.state.stale {
			return "State changed · s to reload"
		}
		return "No resource instances · state may still contain outputs"
	case workspaces:
		if m.loading[m.root] {
			return "Loading workspaces…"
		}
		if p, ok := m.snap.Session.Project(m.root); !ok {
			return "No project selected · :projects to browse"
		} else if p.Problem != "" {
			return "Blocked · " + p.Problem + "\n" + p.Path + "\n\nFix the configuration, then press Ctrl+R to rescan"
		}
		if issue := m.issues[m.root]; issue != "" {
			return issue + "\nCtrl+W to retry"
		}
		return "No workspaces · Ctrl+W to reload"
	}
	return ""
}

package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/tedilabs/terrafin/internal/core"
	tf "github.com/tedilabs/terrafin/internal/terraform"
)

func (m *model) workspaceCount(r row) int {
	if ts, ok := m.snap.Session.Workspaces[r.project.Path]; ok {
		return len(ts)
	}
	if r.project.Preview != nil {
		return len(r.project.Preview)
	}
	return -1
}

func (m *model) body(r row, w int, stacked bool) (string, string) {
	s := &m.snap.Session
	field := func(label, value string) string {
		if stacked {
			return label + "\n" + value + "\n"
		}
		return fmt.Sprintf("%-13s%s", label, strings.Join(wrapText(value, w-13, true), "\n             "))
	}
	switch r.kind {
	case projects:
		p := r.project
		title := "Project  /  " + name(p)
		var lines []string
		if n := m.workspaceCount(r); n >= 0 {
			label := "Workspaces"
			summary := countLabel(n, "workspace") + m.inventoryTotal(p.Path, false)
			if stacked {
				label = summary
			} else {
				title += " · " + summary
			}
			names := p.Preview
			if targets, ok := s.Workspaces[p.Path]; ok {
				names = make([]string, len(targets))
				for i, t := range targets {
					names[i] = t.Workspace
				}
			}
			lines = append(lines, field(label, strings.Join(names, ", ")))
		}
		lines = append(lines, field("Backend", p.Kind), field("Directory", p.Path))
		if p.Candidate {
			lines = append(lines, "Local root or reusable module. Confirm before running.")
		}
		if p.Problem != "" {
			lines = append(lines, field("Blocked", p.Problem))
			if !m.snap.ReadOnly {
				lines = append(lines, "Fix the configuration, then press Ctrl+R to rescan")
			}
		}
		if m.issues[p.Path] != "" {
			lines = append(lines, m.issues[p.Path])
		}
		if p.Problem == "" && m.issues[p.Path] == "" && !m.snap.ReadOnly {
			enter := "Enter  Browse workspaces"
			if _, opened := s.Workspaces[p.Path]; !opened && m.snap.SupportsInventory {
				enter = "Enter  Load workspaces and check state"
			}
			lines = append(lines, "", enter, "p      Check the scope and plan all workspaces")
		}
		if s.Catalog.Warning != "" {
			lines = append(lines, s.Catalog.Warning)
		}
		return title, strings.Join(lines, "\n")
	case workspaces:
		t := r.target
		location := location(t)
		if m.focus == preview {
			location = t.Location
		}
		var lines []string
		if r.run != nil {
			result := r.run.Result
			if r.run.ReloadInputs && t.VarFile != r.run.Job.Target.VarFile {
				result = "Inputs reloaded · verify before planning"
			} else if r.run.Status == core.Pending {
				result = "Review · " + counts(r.run)
			} else if result == "" {
				result = r.status
			}
			lines = append(lines, field(fmt.Sprintf("Run #%d", r.run.ID), string(r.run.Action)+" · "+result))
		}
		switch {
		case t.Problem != "":
			lines = append(lines, field("Blocked", t.Problem))
		case r.legacy:
			lines = append(lines, field("Old daemon", "Finish runs and reviews, detach all terminals, wait 30s and reopen for counts."))
		case r.inventory.Problem != "":
			lines = append(lines, field("State", r.inventory.Problem+" · Ctrl+W to retry"))
		case r.inventory.Ready:
			status := "No state yet"
			if !r.inventory.Empty {
				status = fmt.Sprintf("%d managed · serial %d", r.inventory.Managed, r.inventory.Serial)
			}
			if !r.inventory.Checked.IsZero() {
				status += " · " + inventoryLabel(r) + " " + r.inventory.Checked.Local().Format("15:04:05")
			}
			lines = append(lines, field("State", status))
		}
		if t.Current {
			lines = append(lines, field("Selection", "* Current Terraform workspace"))
		}
		if stacked {
			lines = append(lines, field("Backend · "+t.Backend, location))
		} else {
			lines = append(lines, field("Backend", t.Backend+" · "+location))
		}
		if m.focus == preview {
			lines = append(lines, field("Directory", r.project.Path))
		}
		variables := t.VarFile
		if variables == "" {
			variables = "No workspace file"
		}
		lines = append(lines, field("Variables", variables))
		if t.ServerID != "" {
			lines = append(lines, field("Server ID", t.ServerID))
		}
		return "Workspace  /  " + t.Workspace, strings.Join(lines, "\n")
	case stateView:
		return "Instance · " + r.name, r.name + "\n\n" + r.details
	case sessions:
		rec := r.summary
		action := "Enter  Inspect history"
		if m.picker {
			action = "Enter  Resume this session"
			if rec.Controlled {
				action = "Enter  View read-only · controlled in another terminal"
			}
		} else if rec.ID == m.snap.Session.ID {
			action = "Enter  Open runs · this terminal controls the session"
			if m.snap.ControlAvailable {
				action = "C  Take control · available now"
			} else if m.snap.ReadOnly {
				action = "Enter  Open runs · controlled in another terminal"
			}
		}
		path := rec.Root
		var dirs []string
		for w > 1 && width(path) > w {
			left, _ := cut(path, w)
			if i := strings.LastIndexByte(left, '/'); i > 0 {
				left = left[:i+1]
			}
			dirs, path = append(dirs, left), path[len(left):]
		}
		fullPath := strings.Join(append(dirs, path), "\n")
		return "Session  /  " + shortID(rec.ID), fmt.Sprintf("%s\n\n%s\nStarted      %s\nActivity     %d active · %d in review · %d need attention", action, fullPath, rec.Created.Local().Format(time.RFC1123), rec.Active, rec.Pending, rec.Unresolved)
	}
	return "Details", m.empty()
}

func (m *model) selectionDetails(cursor row, selected []row) (string, string) {
	if len(selected) == 0 {
		return "Selection changed", "A marked target changed or disappeared. Press Esc to clear and select again."
	}
	browsing := cursor.name + " · outside selection"
	if m.marked.contains(cursor) {
		browsing = cursor.name + " · selected"
	}
	lines := []string{"Browsing     " + browsing}
	for i, r := range selected {
		label := "             "
		if i == 0 {
			label = "Targets      "
		}
		target := r.name
		if r.kind == projects {
			target += " · all workspaces"
		} else if r.kind == workspaces && r.target.VarFile != "" {
			target += " · " + r.target.VarFile
		}
		lines = append(lines, label+target)
	}
	return "Selection  /  " + countLabel(len(selected), "target"), strings.Join(lines, "\n")
}

func (m *model) details(c canvas, x, y, w, h int, r row, selected []row) {
	st := border
	if m.focus == preview {
		st = teal
		m.page = h - 2
	}
	var title string
	var lines []string
	stacked := m.focus == explorer && w-6 < 55
	if r.kind == runs {
		title, lines = m.logPreview(r, w-6)
	} else {
		var content string
		if m.focus == list && len(m.marked) != 0 {
			title, content = m.selectionDetails(r, selected)
		} else {
			title, content = m.body(r, w-6, stacked)
		}
		lines = wrapText(content, w-6, r.kind == workspaces || r.kind == projects)
	}
	c.box(x, y, w, h, "3 "+title, st)
	if y > 1 {
		c.put(x, y, 1, "├", st)
		c.put(x+w-1, y, 1, "┤", st)
	}
	m.limit = max(0, len(lines)-(h-2))
	if r.kind == runs && m.follow {
		m.scroll = m.limit
	}
	m.scroll = min(m.limit, m.scroll)
	for i, line := range lines[m.scroll:] {
		if i >= h-2 {
			break
		}
		style := base
		if strings.HasPrefix(line, "Blocked") || strings.Contains(line, "failed") {
			style = red
		}
		py := y + i + 1
		if r.kind == runs && len(line) >= 10 && line[2] == ':' && line[5] == ':' {
			c.put(x+3, py, 8, line[:8], muted)
			c.put(x+13, py, w-16, line[10:], eventStyle(line[10:]))
		} else {
			c.put(x+3, py, w-6, line, style)
			if r.kind == projects || r.kind == workspaces {
				if stacked && (m.scroll+i == 0 || lines[m.scroll+i-1] == "") {
					c.put(x+3, py, w-6, line, sky.Bold(true))
				} else if label, _, ok := strings.Cut(line, "  "); ok && width(label) <= 12 {
					c.put(x+3, py, 12, label, muted)
				}
			}
		}
	}
	if m.limit > 0 {
		note := fmt.Sprintf(" %d / %d ", m.scroll+1, m.limit+1)
		c.put(x+w-width(note)-3, y+h-1, width(note), note, muted)
	}
}

func (m *model) footer(c canvas, r row, changed bool) {
	y := c.h - 1
	if m.input != nil {
		in := m.input
		c.fill(0, y, c.w, base.Background(surface))
		x := c.put(1, y, 1, string(in.prefix), teal.Bold(true).Background(surface))
		x = c.put(x, y, c.w-4, tail(in.value, c.w-4), bright.Background(surface))
		c.ShowCursor(x, y+c.top)
		if in.prefix == '/' && in.previous != "" {
			c.put(x+3, y, c.w-x-4, "Ctrl+U Clear · Enter Keep · Esc Cancel", muted.Background(surface))
		}
		if in.prefix == ':' {
			if n, ok := parallelLimit(in.value); ok {
				current := m.snap.Session.Settings.MaxParallel
				action := "Type a positive integer"
				switch {
				case m.snap.ReadOnly || m.history != "":
					action = "Read only"
				case !m.snap.SupportsLiveLimit:
					action = "Older daemon · live changes unavailable"
				case !strings.Contains(in.value, " "):
					action = "Enter Edit · Esc Cancel"
				case n > current:
					action = "Enter may start queued runs immediately"
				case n > 0 && n < current:
					action = "Enter lowers limit · running jobs continue"
				case n == current:
					action = "Unchanged · Enter Close"
				}
				hint := fmt.Sprintf("Current %d · %s", current, action)
				c.put(x+3, y, c.w-x-4, hint, muted.Background(surface))
				return
			}
			options := matches(in.value)
			if in.matches != nil {
				options = in.matches
			}
			x += 3
			if len(options) == 0 {
				c.put(x, y, c.w-x-1, "Unknown command", red.Background(surface))
			}
			if len(options) == 1 && in.value == options[0] {
				c.put(x, y, c.w-x-1, "Enter Open · Esc Cancel", muted.Background(surface))
			} else {
				for _, option := range options {
					st := muted
					if option == in.value {
						st = teal.Bold(true)
					}
					x = c.put(x, y, c.w-x-1, option, st.Background(surface)) + 3
				}
			}
		}
		return
	}
	if m.banner != "" && m.now.Before(m.until) {
		style := teal
		if m.alert {
			style = red
		}
		c.put(1, y, c.w-2, m.banner, style)
		return
	}
	if m.help {
		c.keys(1, y, c.w-2, "↑↓", "Scroll", "Esc", "Close")
		return
	}
	if m.picker {
		switch {
		case m.focus == preview:
			c.keys(1, y, c.w-2, "↑↓", "Scroll", "Esc", "List", "q", "Quit")
		case r.kind == "" && m.filter != "":
			c.keys(1, y, c.w-2, "Esc", "Clear filter", "/", "Edit filter", "q", "Quit")
		case r.kind == "":
			c.keys(1, y, c.w-2, "q", "Quit")
		default:
			action := "Resume"
			if r.summary.Controlled {
				action = "View read-only"
			}
			c.keys(1, y, c.w-2, "Enter", action, "/", "Filter", "↑↓", "Move", "3", "Details", "q", "Quit")
		}
		return
	}
	if m.focus == preview && m.view == runs && m.logFilter != "" {
		c.keys(1, y, c.w-2, "Esc", "Clear filter", "/", "Edit filter", "↑↓", "Scroll", "G", "Follow")
		return
	}
	if m.history != "" {
		if m.timeline {
			c.keys(1, y, c.w-2, "t", "Table", "[ ]", "Group", "*", "Scope", "3", "Log", "/", "Filter", "q", "Detach")
		} else {
			c.keys(1, y, c.w-2, "Esc", "Sessions", "t", "Timeline", "3", "Log", "/", "Filter", "q", "Detach")
		}
		return
	}
	keys := func(pairs ...string) {
		if c.top == 0 {
			pairs = append(pairs, "?", "Keys", "q", "Detach")
		}
		c.keys(1, y, c.w-2, pairs...)
	}
	if m.focus == preview {
		if m.view == runs {
			keys("↑↓", "Scroll", "G", "Follow", "/", "Find", "Esc", "List")
		} else {
			keys("↑↓", "Scroll", "Esc", "List")
		}
		return
	}
	if m.focus == list && r.kind == "" && m.filter != "" {
		keys("Esc", "Clear filter", "/", "Edit filter")
		return
	}
	if changed {
		keys("Esc", "Clear changed selection", "Ctrl+A", "Select visible again")
		return
	}
	if m.focus == list && !m.snap.ReadOnly && len(m.marked) == 0 {
		switch {
		case m.view == projects && (r.kind == "" || r.project.Problem != ""), m.view == workspaces && m.blockedRoot():
			keys("Ctrl+R", "Rescan", ":", "Views")
			return
		case m.view == workspaces && r.kind == "":
			keys("Ctrl+W", "Reload", "Ctrl+R", "Rescan", ":", "Views")
			return
		case m.view == runs && r.kind == "":
			keys(":workspaces", "Choose a target", ":projects", "Browse")
			return
		}
	}
	if m.view == sessions {
		if r.id == m.snap.Session.ID {
			if m.canClaim() {
				keys("C", "Take control", "Enter", "Runs", "/", "Filter", "Esc", "Back")
			} else {
				keys("Enter", "Runs", "/", "Filter", "3", "Details", "Esc", "Back")
			}
		} else if c.top == 0 {
			keys("Enter", "History", "/", "Filter", ":", "Views", "3", "Details")
		} else {
			keys("Enter", "History", "3", "Details", "Esc", "Back")
		}
		return
	}
	action := "Open"
	if m.focus == explorer {
		keys("Enter", "Browse", "←→", "Expand", "Esc", "List")
		return
	}
	if m.view == runs {
		pairs := []string{"t", "Timeline", "3", "Log"}
		if m.timeline {
			scope := "Session"
			if m.runGroup == 0 {
				scope = "Group"
			}
			pairs = []string{"t", "Table", "[ ]", "Group", "*", scope, "3", "Log"}
		}
		if _, ok := m.nextFailure(); ok {
			pairs = append(pairs, "F", "Next failure")
		}
		if r.run != nil {
			if retry := m.runList.retries[r.run.ID]; retry != nil {
				pairs = append(pairs, ">", fmt.Sprintf("View #%d", retry.ID))
			}
			if r.run.Parent > 0 && !r.run.Commit {
				pairs = append(pairs, "<", fmt.Sprintf("From #%d", r.run.Parent))
			}
		}
		if r.kind == runs && !m.snap.ReadOnly {
			switch {
			case r.run.Unresolved:
				pairs = append(pairs, "!", "Check")
			case r.run.Status == core.Pending:
				review := "Review"
				if !r.run.Job.Action.IsState() {
					n := 0
					for i := range m.snap.Session.Runs {
						if m.snap.Session.Runs[i].Group == r.run.Group {
							n++
						}
					}
					if n > 1 {
						review = fmt.Sprintf("Review group (%d)", n)
						if m.timeline && c.w < 88 {
							review = fmt.Sprintf("Review G%d", r.run.Group)
						}
					}
				}
				pairs = append(pairs, "Enter", "Inspect", "a", review, "c", "Discard #"+r.id)
			case r.run.Status == core.Queued || r.run.Status == core.Running:
				if c.w < 68 {
					pairs = append([]string{"c", "Cancel #" + r.id}, pairs...)
				} else {
					pairs = append(pairs, "c", "Cancel #"+r.id)
				}
			case r.run.LockID != "":
				pairs = append(pairs, "U", "Review lock", "r", "Retry")
			case r.run.ReloadInputs:
				pairs = append(pairs, "Ctrl+W", "Reload inputs")
			case r.run.Job.Action != tf.Unlock && (r.run.Status == core.Failed || r.run.Status == core.Canceled):
				pairs = append(pairs, "r", "Retry")
			}
			if !r.run.Status.Active() && r.run.Status != core.Pending && m.filter == "" {
				n := 0
				for i := range m.snap.Session.Runs {
					if m.snap.Session.Runs[i].Status == core.Pending {
						n++
					}
				}
				if n > 0 {
					pairs = append(pairs, "/review", fmt.Sprintf("%d pending", n))
				}
			}
			if !r.run.ReloadInputs {
				pairs = append(pairs, "Ctrl+W", "Workspaces")
			}
		}
		if c.top == 0 {
			pairs = append(pairs, ":", "Views", "/", "Filter")
		}
		keys(pairs...)
		return
	}
	if m.view == stateView {
		if r.kind == "" {
			keys("Esc", "Workspaces", "s", "Reload")
		} else {
			keys("Enter", "Inspect", "m", "Move", "D", "Forget", "p", "Target", "R", "Replace", "Esc", "Back", "s", "Reload")
		}
		return
	}
	if !m.snap.ReadOnly && (m.view == projects || m.view == workspaces) {
		if n := len(m.marked); n > 0 {
			scope := fmt.Sprint(n)
			if m.view == projects {
				scope = countLabel(n, "project")
			}
			keys("p", "Plan "+scope, "a", fmt.Sprintf("Review %d", n), "Esc", "Clear", "Space", "Toggle", "Ctrl+A", "All visible", "P", "Destroy plans")
			return
		}
		action = "State"
		plan := "Plan"
		if m.view == projects {
			plan = "Plan all"
			action = "Browse"
			if n := m.workspaceCount(r); n > 0 {
				plan += fmt.Sprintf(" %d", n)
			}
		}
		pairs := []string{"Enter", action, "Space", "Select", "p", plan, "a", "Review", "Ctrl+W", "Reload"}
		if c.top == 0 || c.w < 80 {
			pairs = append(pairs, "1", "Explorer")
		}
		keys(append(pairs, "Ctrl+A", "All visible", "d", "Destroy", "r", "Refresh")...)
		return
	}
	c.keys(1, y, c.w-2, ":", "Views", "/", "Filter", "Enter", action, "?", "Keys", "q", "Detach", "1", "Explorer", "Tab", "Focus", "^R", "Rescan", "^W", "Reload")
}

func (m *model) helpPanel(c canvas) {
	w, h := min(76, c.w-4), min(23, c.h-4)
	x, y := (c.w-w)/2, (c.h-h)/2
	c.box(x, y, w, h, "Keyboard guide  /  "+titles[m.view], teal)
	text := `Actions · on projects, include all workspaces
  p  a           Plan / review and apply
  d  P  r        Destroy / destroy plan only / refresh
  Space  Ctrl+A  Select row / select visible
  i  u  f  v     Init / upgrade / format / validate
  a  c  r  !     Runs · review / cancel / retry / check
  t              Runs · toggle table and timeline
  :parallel N    Set the run limit for this session
  [  ]  *        Timeline · previous / next group / session
  U              Runs · review the reported S3 lock
  3  /           Focus log, then filter entries
  s  X  U        Inspect state / delete empty / unlock
  m  D           State · move / forget one binding
  p  P  a  d  R   State · target / destroy plan / review / destroy / replace

Browse
  1  2  3        Explorer, list, details
  Tab  Shift+Tab Cycle panels
  j/k  ↑↓        Move up or down
  h/l  ←→        Collapse or expand
  g/G  PgUp/Dn   Jump, page or resume log follow
  Enter          Open the focused item
  Tree markers   ● active   ○ review   ✓ done   ! check
  Ctrl+R / W     Rescan projects / reload workspaces

Find
  :              projects, workspaces, runs, sessions
  Tab            Complete or cycle commands
  /              Filter the visible list
  Esc            Back, close or clear a filter

Session
  q  Ctrl+C      Detach and let submitted runs finish
  --resume       Choose a session at startup`
	lines := wrap(text, w-6)
	m.helpMax = max(0, len(lines)-(h-2))
	m.helpPos = min(m.helpPos, m.helpMax)
	m.page = h - 2
	if m.helpMax > 0 {
		c.put(x+w-13, y+h-1, 11, fmt.Sprintf(" %d / %d ", m.helpPos+1, m.helpMax+1), muted)
	}
	for i, line := range lines[m.helpPos:] {
		if i >= h-2 {
			break
		}
		style := base
		if !strings.HasPrefix(line, " ") {
			style = teal.Bold(true)
		}
		c.put(x+3, y+1+i, w-6, line, style)
	}
}

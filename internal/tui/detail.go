package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/tedilabs/terrafin/internal/core"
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

func (m *model) body(r row) (string, string) {
	s := &m.snap.Session
	switch r.kind {
	case projects:
		p := r.project
		title := "Project  /  " + name(p)
		var lines []string
		if n := m.workspaceCount(r); n >= 0 {
			title += fmt.Sprintf(" · %d workspace", n)
			if n != 1 {
				title += "s"
			}
			names := p.Preview
			if targets, ok := s.Workspaces[p.Path]; ok {
				names = make([]string, len(targets))
				for i, t := range targets {
					names[i] = t.Workspace
				}
			}
			lines = append(lines, "Workspaces   "+strings.Join(names, "  ·  "))
		}
		lines = append(lines, "Backend      "+p.Kind, "Directory    "+p.Path)
		if p.Candidate {
			lines = append(lines, "Local root or reusable module. Confirm before running.")
		}
		if p.Problem != "" {
			lines = append(lines, "Blocked     "+p.Problem)
		}
		if m.issues[p.Path] != "" {
			lines = append(lines, m.issues[p.Path])
		}
		if p.Problem == "" && m.issues[p.Path] == "" && !m.snap.ReadOnly {
			lines = append(lines, "", "Enter  Browse workspaces", "p      Check the scope and plan all workspaces")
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
		lines := []string{"Target       " + m.label(t), "Backend      " + t.Backend, "State        " + location}
		if m.focus == preview {
			lines = append(lines, "Directory    "+r.project.Path)
		}
		if t.VarFile != "" {
			lines = append(lines, "Variables    "+t.VarFile)
		}
		if t.Current {
			lines = append(lines, "Selection    Current Terraform workspace")
		}
		if t.ServerID != "" {
			lines = append(lines, "Server ID    "+t.ServerID)
		}
		if t.Problem != "" {
			lines = append(lines, "Blocked      "+t.Problem)
		}
		if r.run != nil {
			lines = append(lines, "", fmt.Sprintf("Run #%d       %s · %s", r.run.ID, r.run.Action, r.run.Result))
		}
		return "Workspace  /  " + t.Workspace, strings.Join(lines, "\n")
	case stateView:
		return "Instance · " + r.name, r.name + "\n\n" + r.details
	case runs:
		run := r.run
		title := fmt.Sprintf("Log  #%d  /  %s", run.ID, r.name)
		if !m.follow && len(m.events) > m.pausedAt {
			title = fmt.Sprintf("%d new · G follow  /  ", len(m.events)-m.pausedAt) + title
		}
		if m.logID != s.ID+"/"+r.id {
			return title, "Loading events…"
		}
		var lines []string
		if run.Status == core.Failed || run.Unresolved {
			lines = append(lines, run.Result)
		}
		for _, e := range m.events {
			if m.logFilter == "" || strings.Contains(strings.ToLower(e.Line), strings.ToLower(m.logFilter)) {
				lines = append(lines, e.Time.Local().Format("15:04:05")+"  "+e.Line)
			}
		}
		if m.logFilter != "" {
			title += "/" + m.logFilter
			if len(lines) == 0 {
				lines = append(lines, "No matching log entries · Esc clears the filter")
			}
		}
		return title, strings.Join(lines, "\n")
	case sessions:
		rec := r.summary
		action := "Enter  Inspect history"
		if m.picker {
			action = "Enter  Resume this session"
			if rec.Controlled {
				action = "Enter  View read-only · controlled in another terminal"
			}
		}
		return "Session  /  " + shortID(rec.ID), fmt.Sprintf("%s\n\nStarted      %s\nActivity     %d active · %d in review · %d need attention\n\n%s", rec.Root, rec.Created.Local().Format(time.RFC1123), rec.Active, rec.Pending, rec.Unresolved, action)
	}
	return "Details", m.empty()
}

func (m *model) details(c canvas, x, y, w, h int, r row) {
	st := border
	if m.focus == preview {
		st = teal
		m.page = h - 2
	}
	title, content := m.body(r)
	c.box(x, y, w, h, "3 "+title, st)
	c.put(x, y, 1, "├", st)
	c.put(x+w-1, y, 1, "┤", st)
	lines := wrap(content, w-6)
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
			c.put(x+13, py, w-16, line[10:], style)
		} else {
			c.put(x+3, py, w-6, line, style)
		}
	}
	if m.limit > 0 {
		note := fmt.Sprintf(" %d / %d ", m.scroll+1, m.limit+1)
		c.put(x+w-width(note)-3, y+h-1, width(note), note, muted)
	}
}

func (m *model) footer(c canvas) {
	y := c.h - 1
	if m.input != nil {
		in := m.input
		c.fill(0, y, c.w, base.Background(surface))
		x := c.put(1, y, 1, string(in.prefix), teal.Bold(true).Background(surface))
		x = c.put(x, y, c.w-4, tail(in.value, c.w-4), bright.Background(surface))
		c.ShowCursor(x, y)
		if in.prefix == ':' {
			options := matches(in.value)
			if in.matches != nil {
				options = in.matches
			}
			x += 3
			if len(options) == 0 {
				c.put(x, y, c.w-x-1, "Unknown view", red.Background(surface))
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
		c.keys(1, y, c.w-2, "Enter", "Resume", "/", "Filter", "↑↓", "Move", "q", "Quit")
		return
	}
	if m.history != "" {
		c.keys(1, y, c.w-2, "Esc", "Sessions", "3", "Log", "/", "Filter", "q", "Detach")
		return
	}
	if m.focus == preview {
		if m.view == runs {
			c.keys(1, y, c.w-2, "↑↓", "Scroll", "G", "Follow", "/", "Find", "Esc", "List", "?", "Keys", "q", "Detach")
		} else {
			c.keys(1, y, c.w-2, "↑↓", "Scroll", "Esc", "List", "?", "Keys", "q", "Detach")
		}
		return
	}
	action := "Open"
	if m.focus == explorer {
		c.keys(1, y, c.w-2, "Enter", "Browse", "←→", "Expand", "Esc", "List", "?", "Keys", "q", "Detach")
		return
	}
	if m.view == runs {
		pairs := []string{"3", "Log"}
		if r, ok := m.current(false); ok && !m.snap.ReadOnly {
			switch {
			case r.run.Unresolved:
				pairs = append(pairs, "!", "Check")
			case r.run.Status == core.Pending:
				pairs = append(pairs, "Enter", "Inspect", "a", "Review", "c", "Discard")
			case r.run.Status.Active():
				pairs = append(pairs, "c", "Cancel")
			case r.run.Status == core.Failed || r.run.Status == core.Canceled:
				pairs = append(pairs, "r", "Retry")
			}
		}
		c.keys(1, y, c.w-2, append(pairs, ":", "Views", "/", "Filter", "?", "Keys", "q", "Detach", "1", "Explorer")...)
		return
	}
	if m.view == stateView {
		c.keys(1, y, c.w-2, "Enter", "Inspect", "m", "Move", "D", "Forget", "p", "Target", "R", "Replace", "?", "Keys", "Esc", "Back", "s", "Reload")
		return
	}
	if !m.snap.ReadOnly && (m.view == projects || m.view == workspaces) {
		action = "State"
		plan := "Plan"
		if m.view == projects {
			plan = "Plan all"
			action = "Browse"
			if r, ok := m.current(false); ok && len(m.marked) == 0 {
				if n := m.workspaceCount(r); n > 0 {
					plan += fmt.Sprintf(" %d", n)
				}
			}
		}
		c.keys(1, y, c.w-2, "Enter", action, "p", plan, "a", "Review", ":", "Views", "/", "Filter", "?", "Keys", "q", "Detach", "1", "Explorer", "d", "Destroy", "r", "Refresh")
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
  Ctrl+R / W     Rescan projects / reload workspaces

Find
  :              projects, workspaces, runs, sessions
  Tab            Complete or cycle views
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

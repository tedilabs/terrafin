package tui

import "fmt"

type shortcut struct {
	key, action string
}

func (m *model) keyGuide() (string, []shortcut) {
	title := titles[m.view]
	var items []shortcut
	add := func(key, action string) { items = append(items, shortcut{key, action}) }
	readOnly := m.snap.ReadOnly || m.history != ""
	r, hasRow := m.current(m.focus == explorer)
	browse := m.focus == list && (m.view == projects || m.view == workspaces)
	blocked := r.project.Problem != "" || m.view == workspaces && m.blockedRoot()
	if readOnly && !m.picker {
		switch {
		case m.history != "":
			add("Esc", "Back to Sessions after filters and timeline")
		case m.canClaim():
			add("C", "Take control with Tab then Enter")
		case m.snap.ControlAvailable:
			add("", "Select your session for control")
		default:
			add("", "Another terminal has control")
		}
	}
	switch {
	case m.focus == preview:
		title = "Details"
		if m.view == runs {
			title = "Run log"
			add("/", "Filter log entries in this run")
			add("Ctrl+U", "Clear the query while typing")
			add("↑ ↓", "Scroll and pause live updates")
			add("G", "Follow new events")
			add("Esc", "Clear the log filter, then return to the list")
		} else {
			add("↑ ↓", "Scroll through details")
			add("Esc", "Return to the list")
		}
		add("PgUp PgDn", "Move one page")
		add("g G", "Jump to the start or end")
	case m.focus == list && m.filter != "" && !hasRow:
		add("Esc", "Clear the list filter")
		add("/", "Edit the current query")
	case m.picker:
		title = "Resume"
		add("/", "Find a path, session ID or status")
		add("Enter", "Resume or open an attached session read-only")
		add("3", "Inspect the full path and activity")
		add("Esc", "Clear the filter or quit")
	case m.view == sessions:
		add("Enter", "Open current runs or inspect another history")
		add("/", "Find a path, session ID or status")
		add("3", "Inspect session details")
		add("Esc", "Clear the filter or go back")
	case m.focus == explorer:
		title = "Explorer"
		add("Enter", "Browse this project or workspace")
		add("→ l", "Expand a project or open a workspace")
		add("← h", "Collapse a project or move to its parent")
		add("Esc", "Return to the list")
		if !readOnly {
			add("p", "Plan a workspace or every workspace in a project")
			add("Ctrl+W", "Reload workspaces for this project")
		}
	case m.view == runs:
		if !hasRow {
			add("", "No runs yet")
			break
		}
		if m.timeline {
			title = "Runs · Timeline"
			add("t", "Return to the run table")
			add("[ ]", "Previous or next matching group")
			add("*", "Switch between group and session")
		} else {
			add("t", "Compare parallel runs on a timeline")
		}
		add("F", "Next failure in the current group")
		add("<", "Previous attempt")
		add(">", "Latest retry")
		if !readOnly {
			add("Enter", "Inspect one plan or open its log")
			add("a", "Compare the original plan group")
			add("c", "Cancel one run or discard one review")
			add("r", "Retry a failed or canceled run")
		}
		add("3", "Open the selected log")
		add("/", "Filter by target, action, status, #3 or G1")
		if !readOnly {
			add("!", "Acknowledge a reconciled write")
			if r.run.LockID != "" {
				add("U", "Review the reported S3 lock")
			}
			add("Ctrl+W", "Reload this run's workspaces")
			if m.snap.SupportsLiveLimit {
				add(":parallel N", "Set the session run limit")
			}
		}
	case m.view == stateView:
		if len(m.state.resources) > 0 && !m.state.stale {
			add("Enter", "Inspect instance attributes")
			if !readOnly {
				add("d", "Destroy targeted objects after review")
				add("D", "Forget one binding and keep the object")
				add("m", "Move one binding to a new address")
				add("R", "Replace selected instances after review")
				add("P", "Destroy plan only for selected instances")
				add("p", "Plan selected instances and dependencies")
				add("a", "Review targeted changes")
				add("Space", "Toggle a target")
				add("Ctrl+A", "Select all visible instances")
			}
		}
		if !readOnly {
			add("s", "Reload state")
		}
		add("Esc", "Clear selection or return to Workspaces")
	case browse && (blocked || !hasRow):
		if !readOnly {
			if blocked {
				add("Ctrl+R", "Rescan after correcting the project")
			} else if m.view == workspaces {
				add("Ctrl+W", "Reload workspaces")
				add("Ctrl+R", "Rescan projects")
			} else {
				add("Ctrl+R", "Look for Terraform projects again")
			}
		}
	default:
		if m.view == projects {
			add("Enter", "Browse workspaces")
			if !readOnly {
				add("", "All workspaces in each project")
			}
		} else if readOnly {
			add("Enter", "Open workspace details")
		} else {
			add("Enter / s", "Inspect state for one workspace")
		}
		if !readOnly {
			add("Space", "Toggle a target")
			add("Ctrl+A", "Select all visible rows")
			add("p", "Plan changes")
			add("a", "Review plans and apply a selection")
			add("d", "Review infrastructure destruction")
			add("P", "Destroy plan only")
			add("r", "Review a refresh-only plan")
			if m.view == workspaces {
				if rows := m.selection(); len(rows) == 1 {
					t := rows[0].target
					if m.snap.ChecksOutputs && !t.Current && t.Workspace != "default" {
						add("X", "Delete one empty workspace")
					}
					if t.Hosted() || t.Backend == "s3" {
						add("U", "Inspect a remote state lock")
					}
				}
			}
			add("Ctrl+W", "Reload workspaces")
			add("Ctrl+R", "Rescan projects")
		}
		add("Esc", "Clear marks or filter, then go back")
	}
	if !m.picker && m.history == "" {
		add("", "Navigation")
		if hasRow && m.focus != preview && m.view != runs && m.view != sessions {
			add("/", "Filter the list")
		}
		add(":runs", "Follow runs and logs")
		add(":sessions", "Browse session history")
		add(":projects", "Browse Terraform roots")
		add(":workspaces", "Open the workspace list")
		add("Tab", "Cycle panels or complete a command")
		if m.view != sessions {
			add("1 2 3", "Explorer, list and details")
		}
	}
	if m.focus != preview && hasRow {
		add("Ctrl+U", "Clear the query while typing")
		add("↑ ↓  j k", "Move one row")
		add("g G", "First or last row")
	}
	if browse && !blocked && hasRow && !readOnly {
		add("", "Project maintenance")
		add("i", "Initialize dependencies")
		add("u", "Upgrade dependencies")
		add("f", "Format files in place")
		add("v", "Validate an isolated copy")
	}
	if m.picker {
		add("q", "Quit the picker")
	} else {
		add("q", "Detach and return with terrafin --resume")
	}
	if m.history != "" {
		title = "History · " + title
	}
	if readOnly && !m.picker {
		title += " · Read only"
	}
	return title, items
}

func (m *model) helpPanel(c canvas) {
	title, items := m.keyGuide()
	w := min(76, c.w)
	const keys = 13
	var lines []shortcut
	for _, item := range items {
		if item.key == "" {
			lines = append(lines, item)
			continue
		}
		for _, part := range wrapText(item.action, w-keys-6, true) {
			lines = append(lines, shortcut{item.key, part})
			item.key = " "
		}
	}
	h := min(c.h-2, len(lines)+2)
	x, y := (c.w-w)/2, (c.h-h)/2
	c.box(x, y, w, h, "Keys  /  "+title, teal)
	m.page = h - 2
	m.helpMax = len(lines) - m.page
	m.helpPos = min(m.helpPos, m.helpMax)
	for i, line := range lines[m.helpPos : m.helpPos+m.page] {
		row := y + i + 1
		if line.key == "" {
			c.put(x+3, row, w-6, line.action, sky.Bold(true))
			c.rule(x+4+width(line.action), row, w-7-width(line.action), border)
			continue
		}
		c.put(x+3, row, keys-1, line.key, teal.Bold(true))
		c.put(x+3+keys, row, w-keys-6, line.action, base)
	}
	footer := []string{"Esc", "Close"}
	if m.helpMax > 0 {
		note := fmt.Sprintf(" %d–%d of %d ", m.helpPos+1, m.helpPos+m.page, len(lines))
		c.put(x+w-width(note)-3, y+h-1, width(note), note, muted)
		if m.helpPos == m.helpMax {
			footer = append(footer, "PgUp", "Back")
		} else {
			footer = append(footer, "PgDn", "More")
		}
		footer = append(footer, "↑↓", "Scroll", "g G", "Top / end")
	}
	c.keys(1, c.h-1, c.w-2, footer...)
}

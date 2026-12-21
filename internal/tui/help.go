package tui

import "fmt"

type shortcut struct {
	key, action string
}

func (m *model) keyGuide() (string, []shortcut) {
	if m.runGraph != nil {
		return "Run graph", []shortcut{
			{"↑ ↓  k j", "Select a resource and pause follow"},
			{"f", "Follow active work or pause"},
			{"/", "Filter addresses, changes, status or fields"},
			{"Enter  i", "Inspect one instance and its block references"},
			{"h  Esc", "Close details, clear a filter or go back"},
			{"v  q", "Return to the previous Runs view"},
			{"t", "Switch to the timeline"},
			{"", "Reading the graph"},
			{"▶  ○  ✓", "Running, waiting and finished"},
			{"?", "A declared block with no reported instance"},
			{"×", "Failed, interrupted or partial work"},
			{"±", "Replacement needs both creation and deletion"},
			{"Links", "Configuration references between blocks. Terraform can schedule changes in a different order."},
			{"Fields", "Changed top-level attributes. Values stay out of history."},
		}
	}
	if m.graph != nil {
		if m.graph.picker != nil {
			return "Graph selection", []shortcut{
				{"↑ ↓  k j", "Move through the choices"},
				{"/", "Filter by name, path or project"},
				{"i", "Read the full selection and directory"},
				{"Enter  l", "Open the selected graph"},
				{"h  Esc", "Clear filter or go back"},
				{"Ctrl+G  q", "Close the viewer"},
			}
		}
		return "Graph", []shortcut{
			{"Tab  ]", "Next graph for the same workspace"},
			{"Shift+Tab  [", "Previous graph"},
			{"v", "Switch between direct neighbors and all nodes"},
			{"/", "Find nodes by a literal substring"},
			{"↑ ↓  k j", "Select a node"},
			{"Enter  l", "Focus the selected node or inspect the center"},
			{"i", "Inspect the full address, neighbors and evidence"},
			{"h  Esc", "Clear filter, return to the previous focus or go back"},
			{"w", "Choose a workspace in this project"},
			{"Ctrl+L", "Reload the current graph"},
			{"Ctrl+G  q", "Return to the calling view"},
			{"", "Reading graphs"},
			{"Links", "State source → consumer in the loaded scope"},
			{"Resources", "Configuration blocks, including inactive declarations"},
			{"Modules", "Parent → child call, independent of apply order"},
			{"Plan", "Changed instances in a pending saved plan. Viewing a graph never approves a plan."},
		}
	}
	title := titles[m.view]
	var items []shortcut
	add := func(key, action string) { items = append(items, shortcut{key, action}) }
	r, hasRow := m.current(m.focus == explorer)
	browse := m.focus == explorer || m.focus == list && (m.view == projects || m.view == workspaces)
	blocked := r.project.Problem != "" || m.focus == list && m.view == workspaces && m.blockedRoot()
	switch {
	case m.focus == preview:
		title = "Details"
		if m.view == stateView {
			add("Ctrl+L", "Reload state")
		}
		if m.view == runs {
			title = "Run log"
			add("/", "Filter log entries in this run")
			add("2", "Return to Runs and quick filters")
			add("↑ ↓", "Scroll and pause live updates")
			add("End", "Follow new events")
			add("Esc", "Clear the log filter, then return to the list")
		} else {
			add("↑ ↓", "Scroll through details")
			add("Esc", "Return to the list")
		}
		add("PgUp PgDn", "Move one page")
		add("g End", "Jump to the start or end")
	case m.focus == list && m.filter != "" && !hasRow && m.view != runs && (!isDependencyView(m.view) || m.dependencies.choosing):
		add("Esc", "Clear the list filter")
		add("/", "Edit the current query")
	case m.focus == explorer:
		title = "Explorer"
		add("Enter", "Browse this project or workspace")
		add("→ l", "Expand a project or open a workspace")
		add("← h", "Collapse a project or move to its parent")
		add("Esc", "Return to the list")
		add("2", "Restore the previous list selection")
		add("Ctrl+L", "Reload workspaces for this project")
		if hasRow && !blocked {
			if r.kind == projects {
				add("", "All workspaces in this project")
			} else {
				add("", "This workspace only")
				add("s", "Inspect state")
			}
		}
	case m.view != runs && m.snap.Catalog.Root == "":
		if m.snap.Total == 0 {
			add("q", "Run terrafin -a to scan a repository")
		} else {
			add(":runs", "Choose a run and use Ctrl+L to load its project")
		}
	case isDependencyView(m.view):
		if m.dependencies.choosing {
			add("Enter", "Choose a project or directory")
			add("Esc", "Return to "+titles[m.view])
			break
		}
		if hasRow {
			add("Enter / 3", "Consumers and call paths")
		} else if m.filter != "" {
			add("Esc", "Clear the list filter")
			add("/", "Edit the current query")
		}
		add("s", "Choose scope")
		if m.view == providers {
			add("m", "Show modules in this scope")
		} else {
			add("o", "Show providers in this scope")
		}
		if hasRow {
			add("Ctrl+L", "Reload workspace names")
		}
		add("Ctrl+R", "Rescan and refresh versions")
		if len(m.dependencies.issues) > 0 {
			add("!", "Inspect scan issues")
		}
		if m.filter == "" {
			add("Esc", "Previous view")
		}
		add("", "Sort · repeat to reverse")
		if m.view == providers {
			add("Shift+N", "Provider name")
			add("Shift+V", "Version constraint")
			add("Shift+K", "Locked version")
		} else {
			add("Shift+M", "Module")
			add("Shift+V", "Version (Shift+D)")
		}
		add("Shift+T", "Type")
		add("Shift+L", "Latest")
		add("Shift+P", "Projects")
		add("Shift+W", "Workspaces")
	case m.view == runs:
		if m.snap.Catalog.Root == "" && m.snap.Total == 0 {
			add("q", "Run terrafin -a to scan a repository")
		}
		if m.timeline {
			title = "Runs · Timeline"
		}
		if hasRow {
			add("f", "Next failure in the current group")
			add("<", "Parent plan or run")
			add(">", "Latest retry/apply")
			if r.run.Open() {
				add("Enter", "Inspect one plan or open its log")
				add("a", "Compare the original plan group")
				add("c", "Cancel one run or discard one review")
				add("r", "Retry a failed or canceled run")
			}
		}
		add("", "Sort · repeat to reverse")
		add("Shift+I", "Run ID")
		add("Shift+G", "Group")
		add("Shift+T", "Target")
		add("Shift+A", "Action")
		add("Shift+S", "Status")
		add("", "Quick filters")
		add("4 5 6", "All, open or archived runs")
		if m.quick == allRuns {
			add("A#12", "Archived run · read-only")
		}
		add("7 8 9", "Toggle active jobs, reviews and issues")
		add("w", "Choose a window by recent activity")
		add("x", "Toggle plan, apply and destroy, then Enter")
		add("0", "Reset quick filters and keep text and sort")
		if !hasRow {
			if m.timeline {
				add("t", "Return to the run table")
				add("*", "Switch between one group and all groups")
			} else {
				add("t", "Switch to the timeline")
			}
			add("/", "Search within these quick filters")
			if m.filter != "" {
				add("Esc", "Clear the list filter")
			}
			break
		}
		add("/", "Filter by target, action, status, #3 or G1")
		add("", "Run list")
		add("v", "Open the resource graph for a plan or apply")
		if m.timeline {
			add("t", "Return to the run table")
			add("[ ]", "Previous or next matching group")
			add("*", "Switch between one group and all groups")
		} else {
			add("t", "Compare parallel runs on a timeline")
		}
		add("3", "Open the selected log")
		add(":parallel N", "Confirm a new limit for all terminals")
		add("Ctrl+L", "Open this run’s project and reload workspaces")
		if r.run.Open() {
			add("!", "Acknowledge a reconciled write")
			if r.run.LockID != "" {
				add(":unlock", "Review the reported S3 lock")
			}
		}
	case m.view == stateView:
		if len(m.state.resources) > 0 && !m.state.stale {
			add("Enter", "Inspect instance attributes")
			add("d", "Destroy targeted objects after review")
			if len(m.selection()) == 1 {
				add(":forget", "Forget one binding and keep the object")
				add("m", "Move one binding to a new address")
			}
			add("e", "Replace selected instances after review")
			add(":destroy-plan", "Destroy plan only for selected instances")
			add("p", "Plan selected instances and dependencies")
			add("a", "Review targeted changes")
			add("Space", "Toggle a target")
			add("Ctrl+A", "Select all visible instances")
		}
		add("s / Ctrl+L", "Reload state")
		add("Esc", "Clear selection or return to Workspaces")
	case browse && (blocked || !hasRow):
		p, _ := m.snap.Project(m.root)
		if r.project.MissingConfig() || m.view == workspaces && p.MissingConfig() {
			add("q", "Run terrafin -a to scan a repository")
		}
		if blocked {
			add("Ctrl+R", "Rescan after correcting the project")
		} else if m.view == workspaces {
			add("Ctrl+L", "Reload workspaces")
			add("Ctrl+R", "Rescan projects")
		} else {
			add("Ctrl+R", "Look for Terraform projects again")
		}
	default:
		if m.view == projects {
			add("Enter", "Browse workspaces")
			add("", "All workspaces in each project")
		} else {
			add("Enter / s", "Inspect state for one workspace")
		}
		add("Space", "Toggle a target")
		add("Ctrl+A", "Select all visible rows")
	}
	if browse && !blocked && hasRow {
		add("p", "Plan changes")
		add("a", "Review plans and apply a selection")
		add("d", "Review infrastructure destruction")
		add(":destroy-plan", "Destroy plan only")
		add("r", "Review a refresh-only plan")
		if r.kind == workspaces {
			if rows := m.selection(); len(rows) == 1 {
				t := rows[0].target
				if !t.Current && t.Workspace != "default" {
					add(":delete-workspace", "Delete one empty workspace")
				}
				if t.Hosted() || t.Backend == "s3" {
					add(":unlock", "Inspect a remote state lock")
				}
			}
		}
		if m.focus == list {
			add("Ctrl+L", "Reload workspaces")
			add("Esc", "Clear marks or filter, then go back")
		}
		add("Ctrl+R", "Rescan projects")
	}
	add("", "Navigation")
	if hasRow && r.kind != providers && (r.kind != modules || r.dependency != nil) {
		add("Ctrl+G", "Graph of the highlighted target · Tab switches graphs")
	}
	if hasRow && m.focus != preview && m.view != runs {
		add("/", "Filter the list")
	}
	add(":runs", "Follow runs and logs")
	add(":runs #12", "Go directly to run 12")
	add(":modules", "Browse module versions and consumers")
	add(":providers", "Browse provider versions and consumers")
	add(":projects", "Browse Terraform roots")
	add(":workspaces", "Open the workspace list")
	add("Tab ⇧Tab", "Next or previous pane or command match")
	add("1 2 3", "Explorer, list and details")
	add("Ctrl+D/U", "Move half a page down or up")
	add("Esc Ctrl+C", "Dismiss the innermost prompt or overlay")
	if m.focus != preview && hasRow {
		add("↑ ↓  j k", "Move one row")
		add("g End", "First or last row")
	}
	if browse && !blocked && hasRow {
		add("m", "Browse modules declared in this project")
		add("o", "Browse providers used by this project")
		add("", "Project maintenance")
		add("i", "Initialize dependencies")
		add("u", "Upgrade dependencies")
		add(":fmt", "Format files in place")
		add("v", "Validate an isolated copy")
	}
	add("", "While typing")
	add("← → Home End", "Move within text")
	add("Ctrl+W", "Delete the previous word")
	add("Ctrl+U", "Clear the field")
	add("↑ ↓ Tab", "Cycle command completions")
	if m.nerdFont || m.w < 80 {
		add("", "Status bar")
		symbols := "Σ…○×!●"
		if m.nerdFont {
			symbols = "\uf03a\uf017\uf06e\uf00d\uf071\uf04b"
		}
		icons := []rune(symbols)
		for i, label := range []string{"Runs", "Queued", "Review", "Failed", "Needs check", "Running/limit"} {
			add(string(icons[i]), label)
		}
	}
	add("", "Detach")
	add("q Ctrl+C", "Leave the main view · terrafin --resume")
	return title, items
}

func (m *model) helpPanel(c canvas) {
	title, items := m.keyGuide()
	w := min(76, c.w)
	keys := 13
	for _, item := range items {
		keys = max(keys, width(item.key)+1)
	}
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
		footer = append(footer, "↑↓", "Scroll", "g End", "Top / end")
	}
	c.keys(1, c.h-1, c.w-2, footer...)
}

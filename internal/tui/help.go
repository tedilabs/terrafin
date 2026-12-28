package tui

import (
	"fmt"

	"github.com/tedilabs/terrafin/internal/core"
)

type shortcut struct {
	key, action string
}

type shortcuts []shortcut

func (g *shortcuts) add(key, action string) {
	*g = append(*g, shortcut{key, action})
}

func (g *shortcuts) clearFilter() {
	g.add("Esc", "Clear the list filter")
	g.add("/", "Edit the current query")
}

func (g *shortcuts) sortKeys(view string) {
	g.add("", "Sort · repeat to reverse")
	for _, binding := range sortBindings[view] {
		label := binding.label
		if len(binding.keys) > 1 {
			label += " (Shift+" + binding.keys[1:] + ")"
		}
		g.add("Shift+"+binding.keys[:1], label)
	}
}

func (m *model) keyGuide() (string, []shortcut) {
	title, items := m.defaultGuide()
	if len(m.keybindings) > 0 {
		keys := m.bindings()
		for i := range items {
			items[i].key = shortcutLabel(keys, items[i].key)
		}
	}
	if m.mouse.enabled {
		items = append(items, shortcut{"", "Copy visible text"}, shortcut{"Drag", "Select in a pane · y copy · Esc clear"})
	}
	return title, items
}

func (m *model) defaultGuide() (string, []shortcut) {
	if m.dialog != nil && m.dialog.targets != nil {
		return "Targets", shortcuts{
			{"Space", "Toggle one address, even across filters"},
			{"Ctrl+A", "Add every visible address to the selection"},
			{"Enter", "Inspect the complete resource address"},
			{"0", "Clear the entire selection"},
			{"/", "Filter by address, status or change"},
			{"p", "Plan for marked addresses and dependencies"},
			{"a", "Review a targeted plan before applying"},
			{"d", "Review a targeted destruction plan"},
			{"↑ ↓  k j", "Move between instances"},
			{"Esc", "Clear the filter, then close Targets"},
		}
	}
	if m.output != nil {
		return "Terraform output", shortcuts{
			{"o", "Switch between Terraform text and Raw stdout/stderr"},
			{"/", "Find text in this output"},
			{"↑ ↓  k j", "Scroll and pause follow"},
			{"PgUp PgDn", "Scroll by one page"},
			{"g  End", "Go to the start or follow new output"},
			{"Esc", "Clear the filter or go back"},
			{"q", "Close Terraform output"},
			{"", "Scroll past a page edge to load more output"},
			{"", "May contain secrets · encrypted or memory only"},
		}
	}
	if m.runGraph != nil || m.graph != nil {
		return m.graphGuide()
	}
	if m.dialog != nil && m.dialog.review != nil {
		return "Review", m.reviewGuide(m.dialog.review)
	}
	title := titles[m.view]
	var g shortcuts
	r, hasRow := m.current(m.focus == explorer)
	browse := m.focus == explorer || m.focus == list && (m.view == projects || m.view == workspaces)
	blocked := r.project.Problem != "" || m.focus == list && m.view == workspaces && m.blockedRoot()
	actionable := browse && !blocked && hasRow
	switch {
	case m.focus == preview:
		title = "Details"
		if m.view == stateView {
			g.add("Ctrl+L", "Reload state")
		}
		if m.view == runs {
			title = "Run log"
			g.add("o", "Terraform output and raw stdout/stderr")
			g.add("/", "Filter log entries in this run")
			g.add("2", "Return to Runs and quick filters")
			g.add("↑ ↓", "Scroll and pause live updates")
			g.add("End", "Follow new events")
			g.add("Esc", "Clear the log filter, then return to the list")
		} else {
			g.add("↑ ↓", "Scroll through details")
			g.add("Esc", "Return to the list")
		}
		g.add("PgUp PgDn", "Move one page")
		g.add("g End", "Jump to the start or end")
	case m.focus == list && m.filter != "" && !hasRow && m.view != runs && (!isDependencyView(m.view) || m.dependencies.choosing):
		g.clearFilter()
	case m.focus == explorer:
		title = "Explorer"
		g.add("Enter", "Browse this project or workspace")
		g.add("→ l", "Expand a project or open a workspace")
		g.add("← h", "Collapse a project or move to its parent")
		g.add("/", "Filter projects or this project's workspaces")
		g.add("Esc", "Clear the explorer filter or return to the list")
		g.add("2", "Restore the previous list selection")
		g.add("Ctrl+L", "Reload workspaces for this project")
		if actionable {
			if r.kind == projects {
				g.add("", "All workspaces in this project")
			} else {
				g.add("", "This workspace only")
				g.add("s", "Inspect state")
			}
		}
	case m.view == configView:
		g.add("Enter / 3", "Inspect the selected setting and its source")
		g.add("/", "Find a key, value, source or description")
		g.add("Esc", "Clear the filter or leave Config")
		g.add(":parallel N", "Confirm a new limit for all terminals")
	case m.view != runs && m.snap.Catalog.Root == "":
		if m.snap.Total == 0 {
			g.add("q", "Run terrafin -a to scan a repository")
		} else {
			g.add(":runs", "Choose a run and use Ctrl+L to load its project")
		}
	case isDependencyView(m.view):
		m.dependencyGuide(&g, hasRow)
	case m.view == runs:
		if m.timeline {
			title = "Runs · Timeline"
		}
		m.runGuide(&g, r)
	case m.view == stateView:
		m.stateGuide(&g)
	case browse && !actionable:
		p, _ := m.snap.Project(m.root)
		if r.project.MissingConfig() || m.view == workspaces && p.MissingConfig() {
			g.add("q", "Run terrafin -a to scan a repository")
		}
		if blocked {
			g.add("Ctrl+R", "Rescan after correcting the project")
		} else if m.view == workspaces {
			g.add("Ctrl+L", "Reload workspaces")
			g.add("Ctrl+R", "Rescan projects")
		} else {
			g.add("Ctrl+R", "Look for Terraform projects again")
		}
	default:
		if m.view == projects {
			g.add("Enter", "Browse workspaces")
			g.add("", "All workspaces in each project")
		} else {
			g.add("Enter / s", "Inspect state for one workspace")
		}
		g.add("Space", "Toggle a target")
		g.add("Ctrl+A", "Select all visible rows")
	}
	if m.view == configView && m.focus == list {
		g.sortKeys(m.view)
	}
	if actionable {
		m.targetGuide(&g, r)
	}
	m.navigationGuide(&g, r, hasRow, actionable)
	return title, g
}

func (m *model) graphGuide() (string, []shortcut) {
	if m.runGraph != nil {
		return "Run graph", []shortcut{
			{"↑ ↓  k j", "Select a resource and pause follow"},
			{"o", "Open Terraform output for this run"},
			{"f", "Follow active work or pause"},
			{"/", "Filter addresses, changes, status or fields"},
			{"Enter  i", "Inspect one instance and its block references"},
			{"h  Esc", "Close details, clear a filter or go back"},
			{"v  q", "Return to the previous Runs view"},
			{"t", "Switch to the timeline"},
			{"", "Reading the graph"},
			{"▶  ○  ✓", "Running, waiting and finished"},
			{"?", "No instance reported yet or an unconfirmed apply result"},
			{"×", "Failed, interrupted or partial work"},
			{"±", "Replacement needs both creation and deletion"},
			{"Links", "Configuration references between blocks. Terraform can schedule changes in a different order."},
			{"Fields", "Changed top-level attributes. Values stay out of history."},
		}
	}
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

func (m *model) dependencyGuide(g *shortcuts, hasRow bool) {
	if m.dependencies.choosing {
		g.add("Enter", "Choose a project or directory")
		g.add("Esc", "Return to "+titles[m.view])
		return
	}
	if hasRow {
		g.add("Enter / 3", "Consumers and call paths")
	} else if m.filter != "" {
		g.clearFilter()
	}
	g.add("s", "Choose scope")
	key, other := m.otherDependency()
	g.add(string(key), "Show "+other+" in this scope")
	if hasRow {
		g.add("Ctrl+L", "Reload workspace names")
	}
	g.add("Ctrl+R", "Rescan and refresh versions")
	if len(m.dependencies.issues) > 0 {
		g.add("!", "Inspect scan issues")
	}
	if m.filter == "" {
		g.add("Esc", "Previous view")
	}
	g.sortKeys(m.view)
}

func (m *model) reviewGuide(c *comparison) shortcuts {
	item := &c.items[c.cursor]
	g := shortcuts{
		{"Enter", "Inspect the saved plan"},
		{"Space", "Include or exclude an inspected plan"},
		{"Tab", "Review the selection before applying"},
		{"[ ]", "Previous or next pending plan"},
		{"↑ ↓  k j", "Move between workspaces"},
	}
	if r := m.snap.Run(item.id); r != nil && r.Status == core.Failed {
		g.add("o", "Diagnose this failure without leaving review")
	}
	if m.ready(item) && canPickPlan(m.snap.Run(item.id)) {
		g.add("b", "Choose targets from this plan")
	}
	if m.reviewGraphRun() != nil {
		g.add("Ctrl+G", "Open the dependency graph")
	}
	if m.pendingRetry(item.id) != nil {
		g.add(">", "Inspect the latest retry")
	}
	g.add("Esc", "Close and keep pending plans")
	return g
}

func (m *model) runGuide(g *shortcuts, r row) {
	if m.timeline {
		g.add("t", "Show run table")
		if r.run != nil {
			g.add("[ ]", "Previous or next matching group")
		}
		g.add("*", "All ↔ one group")
	} else {
		g.add("t", "Compare parallel runs on a timeline")
	}
	if m.snap.Catalog.Root == "" && m.snap.Total == 0 {
		g.add("q", "Run terrafin -a to scan a repository")
	}
	if r.run != nil {
		g.add("f", "Next failure in the current group")
		g.add("<", "Parent plan or run")
		g.add(">", "Latest retry/apply")
		if r.run.Open() {
			if canPickPlan(r.run) {
				g.add("Enter", "Inspect one plan")
				g.add("b", "Pick plan targets")
			} else {
				g.add("Enter", "Inspect one plan or open its log")
			}
			g.add("a", "Compare plan group")
			if m.canQuickApply(r.run) {
				g.add("Ctrl+Y", "Apply this plan now without review")
			}
			g.add("c", "Cancel or discard")
			if r.run.Job.Action.EditsInstance() {
				g.add("r", "Reload state")
			} else {
				g.add("r", "Retry run")
			}
		}
	}
	g.sortKeys(runs)
	g.add("", "Quick filters")
	g.add("4 5 6", "All, open or archived runs")
	if m.quick == allRuns {
		g.add("A#12", "Archived run · read-only")
	}
	g.add("7 8 9", "Toggle active jobs, reviews and issues")
	g.add("w", "Choose a window by recent activity")
	g.add("x", "Toggle plan, apply and destroy, then Enter")
	g.add("0", "Reset quick filters and keep text and sort")
	if r.run == nil {
		g.add("/", "Search within these quick filters")
		if m.filter != "" {
			g.add("Esc", "Clear the list filter")
		}
		return
	}
	g.add("/", "Filter by target, action, status, #3 or G1")
	g.add("", "Run list")
	g.add("v", "Open the resource graph for a plan or apply")
	g.add("3", "Open the selected log")
	g.add("o", "Terraform output and raw stdout/stderr")
	g.add(":parallel N", "Confirm a new limit for all terminals")
	g.add("Ctrl+L", "Open this run’s project and reload workspaces")
	if r.run.Open() {
		g.add("!", "Acknowledge a reconciled write")
		if r.run.LockID != "" {
			g.add(":unlock", "Review the reported S3 lock")
		}
	}
}

func (m *model) stateGuide(g *shortcuts) {
	rows := m.selection()
	if len(rows) > 0 && !m.state.stale {
		g.add("Enter", "Inspect instance attributes")
		g.add("d", "Destroy targeted objects after review")
		if targetIssue("forget", rows) == "" {
			g.add(":forget", "Forget one binding and keep the object")
			g.add("m", "Move one binding to a new address")
		}
		g.add("b", "Choose targets across multiple filters")
		if targetIssue("taint", rows) == "" {
			g.add("t  :taint", "Mark one managed instance for future replacement")
		}
		if targetIssue("untaint", rows) == "" {
			g.add("u  :untaint", "Clear its taint after verifying the object")
		}
		if targetIssue("replace", rows) == "" {
			g.add("e", "Replace selected instances · full workspace")
		}
		g.add(":destroy-plan", "Destroy plan only for selected instances")
		g.add("p", "Plan selected instances and dependencies")
		g.add("a", "Review targeted changes")
		g.add("Space", "Toggle a target")
		g.add("Ctrl+A", "Select all visible instances")
	}
	g.add("s / Ctrl+L", "Reload state")
	g.add("Esc", "Clear selection or return to Workspaces")
}

func (m *model) targetGuide(g *shortcuts, r row) {
	g.add("p", "Plan changes")
	g.add("a", "Review plans and apply a selection")
	g.add("d", "Review infrastructure destruction")
	g.add(":destroy-plan", "Destroy plan only")
	g.add("r", "Review a refresh-only plan")
	if r.kind == workspaces {
		g.add("b", "Choose targets from workspace state")
		rows := m.selection()
		if targetIssue("delete-workspace", rows) == "" {
			g.add(":delete-workspace", "Delete one empty workspace")
		}
		if targetIssue("unlock", rows) == "" {
			g.add(":unlock", "Inspect a remote state lock")
		}
	}
	if m.focus == list {
		g.add("Ctrl+L", "Reload workspaces")
		g.add("Esc", "Clear marks or filter, then go back")
	}
	g.add("Ctrl+R", "Rescan projects")
}

func (m *model) navigationGuide(g *shortcuts, r row, hasRow, actionable bool) {
	g.add("", "Navigation")
	if hasRow && r.kind != configView && r.kind != providers && (r.kind != modules || r.dependency != nil) {
		g.add("Ctrl+G", "Graph of the highlighted target · Tab switches graphs")
	}
	if hasRow && m.focus == list && m.view != runs && m.view != configView {
		g.add("/", "Filter the list")
	}
	g.add(":runs", "Follow runs and logs")
	g.add(":runs #12", "Go directly to run 12")
	g.add(":modules", "Browse module versions and consumers")
	g.add(":providers", "Browse provider versions and consumers")
	g.add(":projects", "Browse Terraform roots")
	g.add(":workspaces", "Open the workspace list")
	g.add(":config", "Inspect runtime settings and keyboard shortcuts")
	g.add("Tab ⇧Tab", "Next or previous pane or command match")
	g.add("1 2 3", "Explorer, list and details")
	g.add("Ctrl+D/U", "Move half a page down or up")
	g.add("Esc Ctrl+C", "Dismiss the innermost prompt or overlay")
	if m.focus != preview && hasRow {
		g.add("↑ ↓  j k", "Move one row")
		g.add("g End", "First or last row")
	}
	if actionable {
		g.add("m", "Browse modules declared in this project")
		g.add("o", "Browse providers used by this project")
		g.add("", "Project maintenance")
		g.add("i", "Initialize dependencies")
		g.add("u", "Upgrade dependencies")
		g.add(":fmt", "Format files in place")
		g.add("v", "Validate an isolated copy")
	}
	g.add("", "While typing")
	g.add("← → Home End", "Move within text")
	g.add("Ctrl+W", "Delete the previous word")
	g.add("Ctrl+U", "Clear the field")
	g.add("↑ ↓ Tab", "Cycle command completions")
	if m.nerdFont || m.w < 80 {
		g.add("", "Status bar")
		symbols := "Σ…○×!●"
		if m.nerdFont {
			symbols = "\uf03a\uf017\uf06e\uf00d\uf071\uf04b"
		}
		icons := []rune(symbols)
		for i, label := range []string{"Runs", "Queued", "Review", "Failed", "Needs check", "Running/limit"} {
			g.add(string(icons[i]), label)
		}
	}
	g.add("", "Detach")
	g.add("q Ctrl+C", "Leave the main view · terrafin --resume")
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

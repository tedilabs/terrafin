package tui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/gdamore/tcell/v2"
	d "github.com/tedilabs/terrafin/internal/daemon"
)

var views = []string{projects, workspaces, modules, providers, runs, configView}

// Actions require a full command name. View names may be abbreviated.
func (m *model) commands() []string {
	if m.focus == preview {
		return nil
	}
	switch m.actionView() {
	case projects:
		return []string{"destroy-plan", "fmt"}
	case workspaces:
		return []string{"destroy-plan", "fmt", "delete-workspace", "unlock"}
	case stateView:
		return []string{"destroy-plan", "forget", "taint", "untaint"}
	case runs:
		if r, ok := m.current(false); ok && r.run.Open() && r.run.LockID != "" {
			return []string{"unlock"}
		}
	}
	return nil
}

// Advise before Enter while preserving all live checks in the action handlers.
func (m *model) commandIssue(cmd string) string {
	if m.focus == list && m.view == runs {
		return ""
	}
	return targetIssue(cmd, m.selection())
}

func targetIssue(cmd string, rows []row) string {
	if len(rows) == 0 {
		return "Select a target first"
	}
	switch cmd {
	case "delete-workspace", "unlock":
		if len(rows) != 1 {
			return "Select one workspace"
		}
		t := rows[0].target
		if cmd == "delete-workspace" && (t.Current || t.Workspace == "default") {
			return "Current or default workspace"
		}
		if cmd == "unlock" && !t.Hosted() && t.Backend != "s3" {
			return "Remote state only"
		}
	case "replace":
		for _, r := range rows {
			if r.status == "data" {
				return "Only managed instances can be replaced"
			}
		}
	case "taint", "untaint":
		if len(rows) != 1 {
			return "Choose one managed instance"
		}
		switch rows[0].status {
		case "managed":
			if cmd == "untaint" {
				return "Instance is not tainted"
			}
		case "tainted":
			if cmd == "taint" {
				return "Already tainted"
			}
		case "data":
			return "Data sources cannot be tainted"
		default:
			return "Reload state with the current daemon"
		}
	case "forget":
		if len(rows) != 1 {
			return "Select one binding"
		}
	}
	return ""
}

func (m *model) matches(value string) []string {
	var result []string
	value = strings.ToLower(value)
	// Keep the original :p shortcut. :proj and :prov are unique prefixes.
	if value == "p" {
		return []string{projects}
	}
	for _, cmd := range views {
		if strings.HasPrefix(cmd, value) {
			result = append(result, cmd)
		}
	}
	if strings.HasPrefix("parallel", value) {
		result = append(result, "parallel")
	}
	for _, cmd := range m.commands() {
		if strings.HasPrefix(cmd, value) && m.commandIssue(cmd) == "" {
			result = append(result, cmd)
		}
	}
	return result
}

func runLookup(value string) (int, bool) {
	cmd, arg, ok := strings.Cut(value, " ")
	if !ok || !strings.EqualFold(cmd, runs) {
		return 0, false
	}
	digits, ok := strings.CutPrefix(strings.TrimSpace(arg), "#")
	n, err := strconv.Atoi(digits)
	if !ok || err != nil || n < 1 || strconv.Itoa(n) != digits {
		return 0, true
	}
	return n, true
}

func parallelLimit(value string) (int, bool) {
	cmd, arg, _ := strings.Cut(value, " ")
	if !strings.EqualFold(cmd, "parallel") {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimSpace(arg))
	if err != nil || n < 1 {
		return 0, true
	}
	return n, true
}

func (m *model) setLimit(n int) {
	old := m.snap.Settings.MaxParallel
	if old == n {
		return
	}
	body := fmt.Sprintf("All terminals · %d → %d concurrent runs\n\nRaising the limit may start queued jobs immediately. Lowering it leaves running jobs alone. The limit lasts until the daemon exits.", old, n)
	m.confirm("Change run limit", body, "Set limit", false, func(string) {
		m.dialog = nil
		req := d.Request{Op: d.SetLimit, ExpectedLimit: old}
		req.Settings.MaxParallel = n
		m.send(req, func(_ d.Response, err error) {
			if err != nil {
				m.warn(err)
			} else {
				m.notice(fmt.Sprintf("Run limit set to %d", n))
			}
			m.refresh()
		})
	})
}

func (m *model) cycleCommand(back bool) {
	i := m.input
	if i.matches == nil {
		i.matches = m.matches(i.value)
		i.choice = -1
	}
	n := len(i.matches)
	if n == 0 {
		return
	}
	if back {
		i.choice = (max(0, i.choice) + n - 1) % n
	} else {
		i.choice = (i.choice + 1) % n
	}
	i.value, i.caret = i.matches[i.choice], 0
	if i.value == "parallel" {
		i.value += " "
	}
}

func (m *model) executeCommand() {
	i := m.input
	if id, ok := runLookup(i.value); ok {
		if id > 0 {
			m.input = nil
			m.findRun(id)
		}
		return
	}
	if n, ok := parallelLimit(i.value); ok && strings.Contains(i.value, " ") {
		if n > 0 {
			m.input = nil
			m.setLimit(n)
		}
		return
	}
	if strings.EqualFold(i.value, "sessions") {
		m.input = nil
		m.switchTo(runs)
		return
	}
	choices := m.matches(i.value)
	if len(choices) != 1 {
		if cmd := strings.ToLower(i.value); slices.Contains(m.commands(), cmd) {
			m.notice(m.commandIssue(cmd))
			m.input = nil
		}
		return
	}
	cmd := choices[0]
	if cmd == "parallel" {
		i.value, i.caret, i.matches = "parallel ", 0, nil
		return
	}
	if slices.Contains(m.commands(), cmd) {
		if !strings.EqualFold(i.value, cmd) {
			i.value, i.caret, i.matches = cmd, 0, nil
			return
		}
		m.input = nil
		m.targetAction(cmd)
		return
	}
	m.input = nil
	if cmd == workspaces && m.workspacesFromDependency() {
		if p, ok := m.dependencyWorkspaceProject(); ok {
			m.open(p)
		} else {
			m.switchTo(projects)
			m.notice("Choose a project · Enter Workspaces")
		}
	} else if cmd == m.view && (m.view == projects || m.view == workspaces && m.focus != explorer) {
		m.setFocus(list)
	} else {
		m.switchTo(cmd)
	}
}

func (m *model) workspacesFromDependency() bool {
	return isDependencyView(m.view) && m.focus != explorer && len(m.snap.Catalog.Projects) > 0
}

func (m *model) commandBar(c canvas) (height int) {
	const y = 2
	title := "Command"
	height = 3
	defer func() { c.frame(0, 1, c.w, height, title, teal) }()

	in := m.input
	x := in.draw(c, 2, y) + 3
	if strings.TrimSpace(in.value) == "" {
		return
	}
	room := c.w - x - 2
	hint := func(label string, st tcell.Style) {
		if width(label) > room {
			label, _, _ = strings.Cut(label, " · ")
		}
		if width(label) > room {
			c.put(2, height, c.w-4, label, st)
			height++
			return
		}
		c.put(x, y, room, label, st.Background(surface))
	}
	if id, ok := runLookup(in.value); ok {
		if id > 0 {
			hint(fmt.Sprintf("Enter Open #%d", id), muted)
		} else {
			hint("Use :runs #12", amber)
		}
		return
	}
	if n, ok := parallelLimit(in.value); ok {
		current := m.snap.Settings.MaxParallel
		action := "Type a positive integer"
		short := "Enter integer ≥1"
		switch {
		case !strings.Contains(in.value, " "):
			action, short = "Enter Edit · Esc Cancel", "Enter Edit"
		case n > current:
			action, short = "Enter Review increase", "Enter Raise limit"
		case n > 0 && n < current:
			action, short = "Enter Review decrease", "Enter Lower limit"
		case n == current:
			action, short = "Unchanged · Enter Close", "Enter Close"
		}
		label := fmt.Sprintf("Current %d · %s", current, action)
		if width(label) > room {
			label = short
		}
		hint(label, muted)
		return
	}
	value := strings.ToLower(in.value)
	if value == "sessions" {
		hint("Enter Open Runs", muted)
		return
	}
	options := in.matches
	choice := -1
	if options == nil {
		options = m.matches(value)
	} else {
		choice = in.choice
	}
	if len(options) == 0 {
		for _, cmd := range m.commands() {
			if strings.HasPrefix(cmd, value) {
				hint(m.commandIssue(cmd), amber)
				return
			}
		}
		hint("Unknown command", red)
		return
	}
	exact := slices.Contains(options, value)
	switch {
	case exact && slices.Contains(m.commands(), value):
		if issue := m.commandIssue(value); issue != "" {
			hint(issue, amber)
			return
		}
		hint("Enter Review · Esc Cancel", muted)
	case exact:
		hint("Enter Open · Esc Cancel", muted)
	default:
		hint("Tab Complete · ↑↓ Cycle", muted)
	}
	shown := min(len(options), c.h-height-2)
	start := window(max(0, choice), len(options), shown)
	if choice >= 0 {
		title += fmt.Sprintf(" · %d/%d", choice+1, len(options))
	} else if shown < len(options) {
		title += fmt.Sprintf(" · %d more", len(options)-shown)
	}
	c.rule(2, height, c.w-4, border)
	height++
	for i, cmd := range options[start : start+shown] {
		row := height + i
		text, name := muted, bright
		if start+i == choice || value == cmd {
			c.fill(1, row, c.w-2, base.Background(selected))
			text, name = bright.Background(selected), teal.Background(selected)
			c.put(1, row, 1, "›", name)
		}
		c.put(3, row, 18, ":"+cmd, name)
		c.put(22, row, c.w-24, m.commandDescription(cmd), text)
	}
	return height + shown
}

func (m *model) commandDescription(cmd string) string {
	switch cmd {
	case projects:
		return "Project roots"
	case workspaces:
		if m.workspacesFromDependency() {
			p, ok := m.dependencyWorkspaceProject()
			if !ok {
				return "Choose project"
			}
			prefix := "Open "
			if p.project.Path == m.root {
				prefix = "Return to "
			}
			if width(prefix+p.name) > m.w-24 {
				prefix = "→ "
			}
			return prefix + tail(p.name, m.w-24-width(prefix))
		}
		return "Workspaces"
	case modules:
		return "Module usage"
	case providers:
		return "Provider usage"
	case runs:
		return "Runs or #ID"
	case configView:
		return "Runtime settings"
	case "parallel":
		return fmt.Sprintf("Run limit · %d", m.snap.Settings.MaxParallel)
	case "fmt":
		return "Rewrite files"
	case "destroy-plan":
		return "Plan only"
	}
	if rows := m.selection(); len(rows) == 1 {
		return rows[0].name
	}
	return ""
}

package tui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/gdamore/tcell/v2"
	"github.com/tedilabs/terrafin/internal/core"
	d "github.com/tedilabs/terrafin/internal/daemon"
	tf "github.com/tedilabs/terrafin/internal/terraform"
)

var views = []string{projects, workspaces, modules, providers, runs}

type input struct {
	prefix                    rune
	value, previous, original string
	log                       bool
	marked                    marks
	matches                   []string
	choice                    int
	caret                     caret
}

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
		return []string{"destroy-plan", "forget"}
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
	rows := m.selection()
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
	m.confirm("Change shared run limit", body, "Set limit", false, func(string) {
		m.dialog = nil
		req := d.Request{Op: d.SetLimit, ExpectedLimit: old}
		req.Settings.MaxParallel = n
		m.send(req, func(_ d.Response, err error) {
			if err != nil {
				m.warn(err)
			} else {
				m.notice(fmt.Sprintf("Shared run limit set to %d", n))
			}
			m.refresh()
		})
	})
}

func (m *model) edit(e *tcell.EventKey) {
	i := m.input
	switch e.Key() {
	case tcell.KeyEsc, tcell.KeyCtrlC:
		if i.log {
			m.logFilter = i.previous
		} else if i.prefix == '/' {
			m.filter = i.previous
			m.marked = i.marked
			m.cursor[m.view] = i.original
			if m.view == runs {
				m.readLog()
			}
		}
		m.input = nil
		return
	case tcell.KeyEnter:
		if i.prefix == ':' {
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
			if choices[0] == "parallel" {
				i.value, i.caret, i.matches = "parallel ", 0, nil
				return
			}
			if slices.Contains(m.commands(), choices[0]) {
				if !strings.EqualFold(i.value, choices[0]) {
					i.value, i.caret, i.matches = choices[0], 0, nil
					return
				}
				m.input = nil
				m.targetAction(choices[0])
				return
			}
			if choices[0] == workspaces && isDependencyView(m.view) && m.focus != explorer && len(m.snap.Catalog.Projects) > 0 {
				if p, ok := m.dependencyWorkspaceProject(); ok {
					m.open(p)
				} else {
					m.switchTo(projects)
					m.notice("Choose a project · Enter Workspaces")
				}
			} else if choices[0] == m.view && (m.view == projects || m.view == workspaces && m.focus != explorer) {
				m.setFocus(list)
			} else {
				m.switchTo(choices[0])
			}
		} else if len(i.marked) > 0 && !strings.EqualFold(i.previous, i.value) {
			m.notice("Filter applied · " + countLabel(len(i.marked), "mark") + " cleared")
		}
		m.input = nil
		return
	case tcell.KeyTab, tcell.KeyBacktab, tcell.KeyDown, tcell.KeyUp:
		if i.prefix != ':' {
			return
		}
		if i.matches == nil {
			i.matches = m.matches(i.value)
			i.choice = -1
		}
		n := len(i.matches)
		if n == 0 {
			return
		}
		if e.Key() == tcell.KeyBacktab || e.Key() == tcell.KeyUp {
			i.choice = (max(0, i.choice) + n - 1) % n
		} else {
			i.choice = (i.choice + 1) % n
		}
		i.value, i.caret = i.matches[i.choice], 0
		if i.value == "parallel" {
			i.value += " "
		}
		return
	}
	before := i.value
	if !i.caret.edit(&i.value, e) || before == i.value {
		return
	}
	i.matches = nil
	if i.log {
		m.logFilter = i.value
		m.scroll = 0
	} else if i.prefix == '/' {
		m.marked = nil
		if strings.EqualFold(i.previous, i.value) {
			m.marked, m.cursor[m.view] = i.marked, i.original
		}
		m.filter = i.value
		m.scroll = 0
		if m.view == runs {
			m.readLog()
		}
	}
}
func (m *model) switchTo(view string) {
	m.switchToScope(view, dependencyScope{})
}

func (m *model) switchToScope(view string, scope dependencyScope) {
	if view == workspaces {
		if p, ok := m.current(m.focus == explorer); ok && (m.view == projects || m.view == runs || m.focus == explorer) {
			root := p.project.Path
			if p.kind == runs {
				root = p.target.Root
				if _, found := m.snap.Project(root); !found {
					m.openRecorded(p.run, func() { m.showWorkspaces(p.target) })
					return
				}
			}
			if m.root != root {
				delete(m.cursor, workspaces)
			}
			m.root = root
			m.cursor[projects] = root
			m.cursor["tree"] = root
			if p.target.Workspace != "" {
				m.cursor[workspaces] = p.target.Workspace
				m.cursor["tree"] = root + "\x00" + p.target.Workspace
			}
		}
		if m.root == "" && len(m.snap.Catalog.Projects) > 0 {
			m.root = m.snap.Catalog.Projects[0].Path
		}
	}
	m.marked = nil
	if m.view == stateView && view != stateView {
		m.state = stateTable{}
	}
	back := m.view
	m.view = view
	m.filter = ""
	if isDependencyView(view) {
		if isDependencyView(back) {
			sameView := back == view
			back = m.dependencies.back
			if !sameView {
				m.closeDependencies()
			}
		}
		if back == stateView {
			back = workspaces
		}
		m.loadDependencies(scope, back)
	} else {
		m.closeDependencies()
	}
	if view != runs {
		m.jumpRun = 0
	}
	m.focus = list
	m.scroll = 0
	m.follow = true
	if view == workspaces {
		m.expanded[m.root] = true
		if _, loaded := m.snap.Workspaces[m.root]; !loaded {
			m.load(m.root)
		}
	}
	m.refresh()
}

func (m *model) showWorkspaces(t tf.Target) {
	m.root = t.Root
	m.cursor[projects] = t.Root
	m.cursor[workspaces] = t.Workspace
	m.cursor["tree"] = t.Root + "\x00" + t.Workspace
	m.view = workspaces
	m.switchTo(workspaces)
}

func (m *model) needsLoad(r *core.Run) bool {
	root := r.Job.Target.Root
	if _, ok := m.snap.Project(root); !ok {
		return true
	}
	_, loaded := m.snap.Workspaces[root]
	return !loaded && !r.Job.Action.Project()
}

// Opening a log never reads a checkout. Bind a separate choice to the
// recorded directory and reload it with this connection's credentials.
func (m *model) openRecorded(r *core.Run, next func()) {
	parent := m.dialog
	body := fmt.Sprintf("#%d · %s\n%s\n\nRead this checkout and load its workspaces.", r.ID, r.Action, m.target(r.Job))
	m.confirm("Open recorded project", body, "Load project", false, func(string) {
		m.dialog = parent
		wait := m.progress("Loading project")
		m.send(d.Request{Op: d.OpenTarget, Run: r.ID, RunRevision: r.Revision}, func(_ d.Response, err error) {
			if m.dialog != wait {
				return
			}
			if err != nil {
				m.dialog = parent
				m.message("Could not open project", err.Error())
				return
			}
			m.send(d.Request{Op: d.Snapshot, Archive: m.archiveQuery()}, func(out d.Response, err error) {
				if m.dialog != wait {
					return
				}
				m.dialog = parent
				if err != nil {
					m.message("Could not read project", err.Error())
					return
				}
				m.setSnapshot(out.Snapshot)
				if latest := m.snap.Run(r.ID); latest == nil || latest.Revision != r.Revision {
					m.message("Run changed", "Select the run again.")
					return
				}
				next()
			})
		})
	})
	m.dialog.scope = "Uses this terminal's credentials"
}

func (m *model) open(r row) {
	switch r.kind {
	case modules, providers:
		if m.dependencies.choosing {
			m.dependencies.scope = dependencyScope{r.status, r.details}
			m.dependencies.choosing = false
			m.filter, m.cursor[m.view] = "", ""
			m.groupDependencies()
			return
		}
		m.setFocus(preview)
	case projects:
		if m.root != r.project.Path {
			delete(m.cursor, workspaces)
		}
		m.root = r.project.Path
		m.cursor[projects] = m.root
		m.cursor["tree"] = m.root
		m.switchTo(workspaces)
	case workspaces:
		if m.focus == explorer {
			m.root = r.project.Path
			m.cursor[workspaces] = r.target.Workspace
			m.switchTo(workspaces)
		} else {
			if len(m.marked) > 0 {
				m.stateAction("s")
			} else {
				m.startState(tf.Job{Target: r.target, Action: tf.State})
			}
		}
	case stateView:
		m.setFocus(preview)
	case runs:
		if !r.run.Open() {
			m.setFocus(preview)
			return
		}
		if r.run.Job.Action.IsState() && (r.run.Status == core.Pending || r.run.Job.Action == tf.State && r.run.Status == core.Succeeded && slices.Contains(m.snap.StateReads, r.run.ID)) {
			m.inspectState(r.run)
			return
		}
		if r.run.Status == "review" && !r.run.Job.Action.IsState() {
			m.runAction(r.run, "a")
			if p := m.dialog; p != nil && p.review != nil {
				m.inspectPlan(p, &p.review.items[p.review.cursor], false)
			}
		} else {
			m.setFocus(preview)
		}
	}
}

func (m *model) setFocus(next pane) {
	if next == explorer && len(m.snap.Catalog.Projects) == 0 {
		next = list
	}
	if next == explorer && next != m.focus {
		m.followTarget()
	}
	if next == preview && m.view == runs {
		if r, ok := m.current(false); ok {
			m.cursor[runs] = r.id
		}
	}
	m.focus = next
	if isDependencyView(m.view) && next == preview {
		m.dependencyWorkspaces(false)
	}
	m.scroll = 0
	m.follow = true
}
func (m *model) escape() {
	switch {
	case m.help:
		m.help = false
	case m.view == runs && m.focus == preview && m.logFilter != "":
		m.logFilter = ""
	case m.focus != list:
		m.setFocus(list)
	case len(m.marked) > 0:
		m.marked = nil
	case m.filter != "":
		m.filter = ""
	case isDependencyView(m.view) && m.dependencies.choosing:
		m.dependencies.choosing = false
		m.cursor[m.view], m.filter = m.dependencies.savedID, m.dependencies.savedFilter
	case isDependencyView(m.view):
		m.switchTo(m.dependencies.back)
	case m.view == runs && m.timeline:
		m.timelineKey('t')
	case m.view == workspaces && m.snap.All:
		m.switchTo(projects)
	case m.view == runs && m.root == "" && len(m.snap.Catalog.Projects) == 0:
		return
	case m.view != projects && m.view != workspaces:
		if m.root != "" {
			// Esc returns to this terminal's project, even on a foreign run.
			if m.view == runs {
				m.view = workspaces
			}
			m.switchTo(workspaces)
		} else {
			m.switchTo(projects)
		}
	}
}

// Follow the inspected run even when the explorer still points elsewhere.
func (m *model) reloadRun() {
	r, ok := m.current(false)
	if !ok {
		return
	}
	_, loaded := m.snap.Workspaces[r.target.Root]
	m.switchTo(workspaces)
	if m.view == workspaces && loaded {
		m.load(m.root)
	}
}

// Use the same motions in lists, help, read-only text and plan reviews.
func motion(e *tcell.EventKey, page int) int {
	k, ch := e.Key(), e.Rune()
	switch {
	case k == tcell.KeyUp || k == tcell.KeyRune && ch == 'k':
		return -1
	case k == tcell.KeyDown || k == tcell.KeyRune && ch == 'j':
		return 1
	case k == tcell.KeyCtrlU:
		return -max(1, page/2)
	case k == tcell.KeyCtrlD:
		return max(1, page/2)
	case k == tcell.KeyPgUp:
		return -max(1, page)
	case k == tcell.KeyPgDn:
		return max(1, page)
	case k == tcell.KeyHome || k == tcell.KeyRune && ch == 'g':
		return -1 << 24
	case k == tcell.KeyEnd:
		return 1 << 24
	}
	return 0
}

func (m *model) key(e *tcell.EventKey) {
	// Many terminals encode Alt as Escape followed by another keystroke.
	// Never treat such a sequence as an unmodified command or approval.
	if e.Modifiers()&(tcell.ModAlt|tcell.ModMeta|tcell.ModHyper) != 0 {
		return
	}
	k, ch := e.Key(), e.Rune()
	// Keep dedicated Ctrl shortcuts and Backtab, but never turn a modified
	// character, Tab or Enter into a plain command or approval.
	if k == tcell.KeyRune && e.Modifiers()&tcell.ModCtrl != 0 ||
		(k == tcell.KeyEnter || k == tcell.KeyTab) && e.Modifiers() != 0 {
		return
	}
	if m.w < 38 || m.h < 9 {
		if m.paste || !(k == tcell.KeyEsc || k == tcell.KeyCtrlC || k == tcell.KeyRune && ch == 'q') {
			return
		}
		if m.input != nil && k == tcell.KeyRune {
			return
		}
	}
	if m.upgrade != nil {
		if !m.paste {
			m.upgradeKey(e)
		}
		return
	}
	if m.graph != nil {
		m.graphKey(e)
		return
	}
	if m.runGraph != nil {
		m.progressKey(e)
		return
	}
	if m.dialog != nil {
		if !m.paste && k == tcell.KeyCtrlG {
			if r := m.reviewGraphRun(); r != nil {
				m.openRunGraph(r)
			}
			return
		}
		if !m.paste || k == tcell.KeyRune && m.dialog.typing() {
			m.dialogKey(e)
		}
		return
	}
	if m.paste && (m.input == nil || k != tcell.KeyRune) {
		return
	}
	if m.input != nil {
		m.edit(e)
		return
	}
	if m.boot {
		if k == tcell.KeyCtrlC || k == tcell.KeyRune && ch == 'q' {
			m.quit = true
		}
		return
	}
	m.banner = ""
	if m.picker != nil {
		m.pickerKey(e)
		return
	}
	switch {
	case k == tcell.KeyEscape:
		m.escape()
		return
	case k == tcell.KeyRune && ch == '?':
		m.help = !m.help
		m.helpPos = 0
		return
	case k == tcell.KeyCtrlC || k == tcell.KeyRune && ch == 'q':
		if m.help {
			m.escape()
		} else {
			m.quit = true
		}
		return
	}
	if delta := motion(e, m.page); delta != 0 {
		m.move(delta)
		return
	}
	if m.help {
		return
	}
	if k == tcell.KeyCtrlG {
		m.openGraph()
		return
	}
	if k == tcell.KeyRune && m.view == runs && m.focus == list && (e.Modifiers() == 0 || e.Modifiers() == tcell.ModShift && unicode.IsUpper(ch)) && m.runKey(ch) {
		return
	}
	if k == tcell.KeyRune && (ch == '<' || ch == '>') && m.view == runs && m.focus == list {
		m.followAttempt(ch)
		return
	}
	if k == tcell.KeyRune && ch == 'f' && m.view == runs && m.focus == list {
		if next, ok := m.nextFailure(); ok {
			m.cursor[runs] = next.id
			m.readLog()
		} else {
			m.notice("No other matching failures in this group")
		}
		return
	}
	if k == tcell.KeyRune && m.view == runs && m.focus == list && m.timelineKey(ch) {
		return
	}
	if m.action(e) {
		return
	}
	switch k {
	case tcell.KeyTab, tcell.KeyBacktab:
		panes := []pane{list, preview}
		if len(m.snap.Catalog.Projects) > 0 {
			panes = append(panes, explorer)
		}
		for n, p := range panes {
			if m.focus != p {
				continue
			}
			delta := 1
			if k == tcell.KeyBacktab {
				delta = len(panes) - 1
			}
			m.setFocus(panes[(n+delta)%len(panes)])
			return
		}
	case tcell.KeyEnter:
		if m.focus == preview {
			m.setFocus(list)
			return
		}
		if r, ok := m.current(m.focus == explorer); ok {
			m.open(r)
		}
	case tcell.KeyCtrlR:
		m.rescan()
	case tcell.KeyCtrlL, tcell.KeyCtrlW:
		if isDependencyView(m.view) && m.focus != explorer {
			m.dependencyWorkspaces(true)
			return
		}
		if m.view == runs && m.focus != explorer {
			m.reloadRun()
			return
		}
		if m.view == stateView && m.focus != explorer {
			m.targetAction("s")
			return
		}
		if r, ok := m.current(m.focus == explorer); ok && r.project.Path != "" {
			m.load(r.project.Path)
		} else {
			m.load(m.root)
		}
	case tcell.KeyRight:
		m.expand(true)
	case tcell.KeyLeft:
		m.expand(false)
	case tcell.KeyRune:
		switch ch {
		case '1', '2', '3':
			m.setFocus(pane(ch - '0'))
		case 'h':
			m.expand(false)
		case 'l':
			m.expand(true)
		case ':':
			m.input = &input{prefix: ch}
		case '/':
			if m.view == runs && m.focus == preview {
				m.input = &input{prefix: ch, log: true, value: m.logFilter, previous: m.logFilter}
				return
			}
			m.setFocus(list)
			m.input = &input{prefix: ch, previous: m.filter, value: m.filter, original: m.cursor[m.view], marked: m.marked}
		}
	}
}

func (m *model) linkedID(r *core.Run, ch rune) int {
	if ch == '>' {
		if apply, ok := m.snap.Applies[r.ID]; ok {
			return apply.ID
		}
		return m.snap.Retries[r.ID]
	}
	if !r.Commit || r.Action == tf.Apply {
		return r.Parent
	}
	return 0
}

func (m *model) followAttempt(ch rune) {
	r, ok := m.current(false)
	if !ok {
		return
	}
	id := m.linkedID(r.run, ch)
	if id == 0 {
		m.notice("No linked attempt in this direction")
		return
	}
	m.goToRun(id)
}

// Check IDs outside the current page before leaving the user's selection.
func (m *model) findRun(id int) {
	if m.snap.Run(id) != nil {
		m.goToRun(id)
		return
	}
	wait := m.progress(fmt.Sprintf("Finding run #%d", id))
	query := m.archiveQuery()
	query.Focus = id
	m.send(d.Request{Op: d.Snapshot, Archive: query}, func(out d.Response, err error) {
		if m.dialog != wait {
			return
		}
		m.dialog = wait.parent
		if err != nil {
			m.warn(err)
			return
		}
		if out.Snapshot.Run(id) == nil {
			m.notice(fmt.Sprintf("Run #%d not found", id))
			return
		}
		m.setSnapshot(out.Snapshot)
		m.goToRun(id)
	})
}

func (m *model) goToRun(id int) {
	m.jumpRun = id
	if m.view != runs {
		// Select before the next key, even if a poll is still in flight.
		m.filter = ""
		m.showJump()
		m.switchTo(runs)
		return
	}
	m.setFocus(list)
	if m.snap.Run(id) != nil {
		m.showJump()
		m.readLog()
	} else {
		m.refresh()
	}
}

func (m *model) showJump() {
	next := m.snap.Run(m.jumpRun)
	if next == nil {
		if m.snap.Revision.Archive.Focus == m.jumpRun {
			m.notice("This run is no longer retained")
			m.jumpRun = 0
		}
		return
	}
	if m.timeline && m.runGroup != 0 {
		m.runGroup = next.Group
	}
	var cleared []string
	if !m.quick.matches(next) {
		m.quick = allRuns
		cleared = append(cleared, "scope")
	}
	before := m.filters
	m.filters = m.filters.Reveal(next, m.now)
	if before.Active && !m.filters.Active {
		cleared = append(cleared, "ACTIVE")
	}
	if before.Review && !m.filters.Review {
		cleared = append(cleared, "REVIEW")
	}
	if before.Issues && !m.filters.Issues {
		cleared = append(cleared, "ISSUES")
	}
	if before.Window != m.filters.Window {
		cleared = append(cleared, "time")
	}
	if before.Plan != m.filters.Plan || before.Apply != m.filters.Apply || before.Destroy != m.filters.Destroy {
		cleared = append(cleared, "action")
	}
	if !next.Matches(m.filter) {
		m.filter = ""
		cleared = append(cleared, "text")
	}
	if len(cleared) > 0 {
		m.notice(fmt.Sprintf("Cleared %s for #%d", strings.Join(cleared, ", "), next.ID))
	}
	m.cursor[runs] = strconv.Itoa(next.ID)
	m.jumpRun = 0
}

func (m *model) expand(open bool) {
	if m.focus != explorer {
		if open && m.focus == preview {
			return
		}
		if open {
			if r, ok := m.current(false); ok {
				m.open(r)
			}
		} else {
			m.escape()
		}
		return
	}
	r, ok := m.current(true)
	if !ok {
		return
	}
	root := r.project.Path
	if r.kind == workspaces {
		if open {
			m.open(r)
		} else {
			m.cursor["tree"] = root
		}
		return
	}
	if open && m.expanded[root] {
		if ws := m.snap.Workspaces[root]; len(ws) > 0 {
			m.cursor["tree"] = root + "\x00" + ws[0].Workspace
		}
		return
	}
	m.expanded[root] = open
	if open {
		if _, ok := m.snap.Workspaces[root]; !ok {
			m.load(root)
		}
	}
}

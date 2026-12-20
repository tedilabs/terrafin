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

var views = []string{projects, workspaces, modules, runs}

type input struct {
	prefix                    rune
	value, previous, original string
	log                       bool
	marked                    marks
	matches                   []string
	choice                    int
}

func matches(value string) []string {
	var result []string
	value = strings.ToLower(value)
	for _, cmd := range views {
		if strings.HasPrefix(cmd, value) {
			result = append(result, cmd)
		}
	}
	// Preserve :p for Projects. :pa completes the limit command.
	if value != "p" && strings.HasPrefix("parallel", value) {
		result = append(result, "parallel")
	}
	return result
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
			choices := matches(i.value)
			if len(choices) != 1 {
				return
			}
			if choices[0] == "parallel" {
				i.value = "parallel "
				i.matches = nil
				return
			}
			m.switchTo(choices[0])
		}
		m.input = nil
		return
	case tcell.KeyTab, tcell.KeyBacktab:
		if i.prefix != ':' {
			return
		}
		if i.matches == nil {
			i.matches = matches(i.value)
			i.choice = -1
		}
		n := len(i.matches)
		if n == 0 {
			return
		}
		if e.Key() == tcell.KeyBacktab {
			i.choice = (max(0, i.choice) + n - 1) % n
		} else {
			i.choice = (i.choice + 1) % n
		}
		i.value = i.matches[i.choice]
		if i.value == "parallel" {
			i.value += " "
		}
		return
	case tcell.KeyCtrlU:
		i.value = ""
	case tcell.KeyBackspace, tcell.KeyBackspace2:
		chars := []rune(i.value)
		if len(chars) > 0 {
			i.value = string(chars[:len(chars)-1])
		}
	case tcell.KeyRune:
		if unicode.IsPrint(e.Rune()) {
			i.value += string(e.Rune())
		}
	default:
		return
	}
	i.matches = nil
	if i.log {
		m.logFilter = i.value
		m.scroll = 0
	} else if i.prefix == '/' {
		m.marked = nil
		m.filter = i.value
		m.scroll = 0
		if m.view == runs {
			m.readLog()
		}
	}
}
func (m *model) switchTo(view string) {
	m.switchToScope(view, moduleScope{})
}

func (m *model) switchToScope(view string, scope moduleScope) {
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
	if view == modules {
		if back == modules {
			back = m.modules.back
		}
		if back == stateView {
			back = workspaces
		}
		m.loadModules(scope, back)
	} else {
		m.closeModules()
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
	body := fmt.Sprintf("#%d · %s\n%s\n\nRead this checkout and load workspaces with this terminal's credentials.", r.ID, r.Action, m.target(r.Job))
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
}

func (m *model) open(r row) {
	switch r.kind {
	case modules:
		if m.modules.choosing {
			m.modules.scope = moduleScope{r.status, r.details}
			m.modules.choosing = false
			m.filter, m.cursor[modules] = "", ""
			m.groupModules()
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
				m.stateAction('s')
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
			m.runAction(r.run, 'a')
			if p := m.dialog; p != nil && p.review != nil {
				m.inspectPlan(p, &p.review.items[p.review.cursor])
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
	if m.view == modules && next == preview {
		m.moduleWorkspaces(false)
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
	case m.view == modules && m.modules.choosing:
		m.modules.choosing = false
		m.cursor[modules], m.filter = m.modules.savedID, m.modules.savedFilter
	case m.view == modules:
		m.switchTo(m.modules.back)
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
		if !m.paste && (k == tcell.KeyCtrlC || k == tcell.KeyRune && ch == 'q') {
			m.quit = true
		}
		if !m.paste && k == tcell.KeyEsc {
			if m.input != nil {
				m.edit(e)
			}
			m.dialog = nil
			m.picker = nil
			m.help = false
		}
		return
	}
	if m.dialog != nil {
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
	if k == tcell.KeyCtrlC {
		m.quit = true
		return
	}
	if m.boot {
		if k == tcell.KeyRune && ch == 'q' {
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
	case k == tcell.KeyRune && ch == 'q':
		if m.help {
			m.escape()
		} else {
			m.quit = true
		}
		return
	case k == tcell.KeyUp || k == tcell.KeyRune && ch == 'k':
		m.move(-1)
		return
	case k == tcell.KeyDown || k == tcell.KeyRune && ch == 'j':
		m.move(1)
		return
	case k == tcell.KeyPgUp:
		m.move(-max(1, m.page))
		return
	case k == tcell.KeyPgDn:
		m.move(max(1, m.page))
		return
	case k == tcell.KeyHome || k == tcell.KeyRune && ch == 'g':
		m.move(-1 << 24)
		return
	case k == tcell.KeyEnd:
		m.move(1 << 24)
		return
	}
	if m.help {
		return
	}
	if k == tcell.KeyRune && m.view == runs && m.focus == list && (e.Modifiers() == 0 || e.Modifiers() == tcell.ModShift && unicode.IsUpper(ch)) && m.runKey(ch) {
		return
	}
	if k == tcell.KeyRune && (ch == '<' || ch == '>') && m.view == runs && m.focus == list {
		m.followRetry(ch)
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
	case tcell.KeyCtrlW:
		if m.view == modules && m.focus != explorer {
			m.moduleWorkspaces(true)
			return
		}
		if m.view == runs && m.focus != explorer {
			m.reloadRun()
			return
		}
		if m.view == stateView && m.focus != explorer {
			m.stateAction('s')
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

func (m *model) followRetry(ch rune) {
	r, ok := m.current(false)
	if !ok {
		return
	}
	id := 0
	if ch == '>' {
		id = m.snap.Retries[r.run.ID]
	} else if !r.run.Commit {
		id = r.run.Parent
	}
	if id == 0 {
		m.notice("No linked attempt in this direction")
		return
	}
	m.jumpRun = id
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
	if !m.quick.matches(next) {
		m.quick = allRuns
	}
	m.filters = m.filters.Reveal(next, m.now)
	if !next.Matches(m.filter) {
		m.filter = ""
		m.notice("Cleared filter to show the linked attempt")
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

package tui

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"

	"github.com/gdamore/tcell/v2"
	"github.com/tedilabs/terrafin/internal/core"
	d "github.com/tedilabs/terrafin/internal/daemon"
	tf "github.com/tedilabs/terrafin/internal/terraform"
)

var views = []string{projects, workspaces, runs, sessions}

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
	if !m.writable() {
		return
	}
	if !m.snap.SupportsLiveLimit {
		m.notice("Older daemon · finish work and reviews, detach all clients and resume after 30s")
		return
	}
	req := d.Request{Op: d.SetLimit}
	req.Settings.MaxParallel = n
	m.send(req, func(_ d.Response, err error) {
		if err != nil {
			m.warn(err)
			return
		}
		m.notice(fmt.Sprintf("Session run limit set to %d", n))
		m.refresh()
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
	if m.picker {
		return
	}
	if m.history != "" {
		if view != runs {
			m.visit("")
		}
		return
	}
	if view == workspaces {
		if p, ok := m.current(m.focus == explorer); ok && (m.view == projects || m.view == runs || m.focus == explorer) {
			root := p.project.Path
			if p.kind == runs {
				root = p.target.Root
				if _, found := m.snap.Session.Project(root); !found {
					m.notice("The project is no longer in this session. Rescan with Ctrl+R")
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
		if m.root == "" && len(m.snap.Session.Catalog.Projects) > 0 {
			m.root = m.snap.Session.Catalog.Projects[0].Path
		}
	}
	m.marked = nil
	if m.view == stateView && view != stateView {
		m.state = stateTable{}
	}
	m.view = view
	m.filter = ""
	m.focus = list
	m.scroll = 0
	m.follow = true
	if view == workspaces {
		m.expanded[m.root] = true
		if _, loaded := m.snap.Session.Workspaces[m.root]; !loaded && !m.snap.ReadOnly {
			m.load(m.root)
		}
	}
	m.refresh()
}

func (m *model) visit(id string) {
	m.boot = true
	m.send(d.Request{Op: d.Snapshot, Session: id}, func(res d.Response, err error) {
		m.boot = false
		if err != nil {
			m.warn(err)
			return
		}
		m.history = id
		m.timeline, m.runGroup = false, 0
		m.setSnapshot(res.Snapshot)
		m.filter = ""
		m.focus = list
		m.view = runs
		if id == "" {
			m.view = sessions
		}
		m.refresh()
	})
}

func (m *model) open(r row) {
	switch r.kind {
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
		} else if !m.snap.ReadOnly {
			if len(m.marked) > 0 {
				m.stateAction('s')
			} else {
				m.startState(tf.Job{Target: r.target, Action: tf.State})
			}
		} else {
			m.focus = preview
		}
	case stateView:
		m.setFocus(preview)
	case runs:
		if r.run.Job.Action.IsState() && (r.run.Status == "review" || r.run.Job.Action == tf.State && r.run.Status == "succeeded") && m.history == "" {
			m.inspectState(r.run)
			return
		}
		if r.run.Status == "review" && !m.snap.ReadOnly && !r.run.Job.Action.IsState() {
			m.runAction(r.run, 'a')
			m.inspectPlan(m.dialog, &m.dialog.review.items[m.dialog.review.cursor])
		} else {
			m.setFocus(preview)
		}
	case sessions:
		if m.picker {
			m.begin(d.Request{Op: d.Attach, Session: r.id, ViewOnly: r.summary.Controlled})
		} else if r.id == m.snap.Session.ID {
			m.switchTo(runs)
		} else {
			m.visit(r.id)
		}
	}
}

func (m *model) setFocus(next pane) {
	if next == explorer && (m.picker || m.history != "" || m.view == sessions) {
		next = list
	}
	if next != m.focus {
		if next == explorer {
			m.followTarget()
		}
		m.marked = nil
	}
	m.focus = next
	m.scroll = 0
	m.follow = true
}
func (m *model) escape() {
	switch {
	case m.help:
		m.help = false
	case m.focus == preview && m.logFilter != "":
		m.logFilter = ""
	case len(m.marked) > 0:
		m.marked = nil
	case m.focus != list:
		m.setFocus(list)
	case m.filter != "":
		m.filter = ""
	case m.view == runs && m.timeline:
		m.timelineKey('t')
	case m.picker:
		m.quit = true
	case m.history != "":
		m.visit("")
	case m.view == workspaces && m.snap.Session.All:
		m.switchTo(projects)
	case m.view != projects && m.view != workspaces:
		if m.root != "" {
			m.switchTo(workspaces)
		} else {
			m.switchTo(projects)
		}
	}
}

// Follow the inspected run even when the explorer still points elsewhere.
func (m *model) reloadRun() {
	r, ok := m.current(false)
	if !ok || !m.writable() {
		return
	}
	_, loaded := m.snap.Session.Workspaces[r.target.Root]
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
	if m.w < 38 || m.h < 9 {
		if !m.paste && (k == tcell.KeyCtrlC || k == tcell.KeyRune && ch == 'q') {
			m.quit = true
		}
		if !m.paste && k == tcell.KeyEsc {
			if m.input != nil {
				m.edit(e)
			}
			m.dialog = nil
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
	case k == tcell.KeyEnd || k == tcell.KeyRune && ch == 'G':
		m.move(1 << 24)
		return
	}
	if m.help {
		return
	}
	if k == tcell.KeyRune && ch == 'C' && m.canClaim() {
		m.claim()
		return
	}
	if k == tcell.KeyRune && (ch == '<' || ch == '>') && m.view == runs && m.focus == list {
		m.followRetry(ch)
		return
	}
	if k == tcell.KeyRune && ch == 'F' && m.view == runs && m.focus == list {
		if next, ok := m.nextFailure(); ok {
			m.cursor[runs] = next.id
			m.readLog()
		} else {
			m.notice("No other matching failures in this group")
		}
		return
	}
	if k == tcell.KeyRune && m.view == runs && m.focus != explorer && m.timelineKey(ch) {
		return
	}
	if m.action(e) {
		return
	}
	switch k {
	case tcell.KeyTab, tcell.KeyBacktab:
		panes := []pane{list, preview}
		if !m.picker && m.history == "" && m.view != sessions {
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
			if !m.picker {
				m.input = &input{prefix: ch}
			}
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
	var next *core.Run
	if ch == '>' {
		next = m.runList.retries[r.run.ID]
	} else if !r.run.Commit {
		next = m.snap.Session.Run(r.run.Parent)
	}
	if next == nil {
		m.notice("No linked attempt in this direction")
		return
	}
	if m.timeline && m.runGroup != 0 {
		m.runGroup = next.Group
	}
	m.cursor[runs] = strconv.Itoa(next.ID)
	if visible, ok := m.current(false); !ok || visible.run.ID != next.ID {
		m.filter = ""
		m.notice("Cleared filter to show the linked attempt")
	}
	m.readLog()
}

func (m *model) expand(open bool) {
	if m.focus != explorer {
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
		if ws := m.snap.Session.Workspaces[root]; len(ws) > 0 {
			m.cursor["tree"] = root + "\x00" + ws[0].Workspace
		}
		return
	}
	m.expanded[root] = open
	if open {
		if _, ok := m.snap.Session.Workspaces[root]; !ok && !m.snap.ReadOnly {
			m.load(root)
		}
	}
}

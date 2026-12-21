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

func (m *model) runListKey(e *tcell.EventKey) bool {
	ch := e.Rune()
	if (e.Modifiers() == 0 || e.Modifiers() == tcell.ModShift && unicode.IsUpper(ch)) && m.quickKey(ch) {
		return true
	}
	switch ch {
	case '<', '>':
		m.followAttempt(ch)
	case 'f':
		if next, ok := m.nextFailure(); ok {
			m.cursor[runs] = next.id
			m.readLog()
		} else {
			m.notice("No other matching failures in this group")
		}
	default:
		return m.timelineKey(ch)
	}
	return true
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

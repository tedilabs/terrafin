// Package tui renders the terminal from immutable snapshots. RPC callbacks
// and terminal events both update the model on the main goroutine.
package tui

import (
	"errors"
	"fmt"
	"net/rpc"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/tedilabs/terrafin/internal/core"
	d "github.com/tedilabs/terrafin/internal/daemon"
)

type caller interface {
	Call(d.Request) (d.Response, error)
}
type sendFunc func(d.Request, func(d.Response, error))
type pane int

const (
	explorer pane = iota + 1
	list
	preview
)
const (
	projects   = "projects"
	workspaces = "workspaces"
	runs       = "runs"
	sessions   = "sessions"
	stateView  = "state"
)

type model struct {
	send                sendFunc
	quit                bool
	fatal               error
	boot, picker        bool
	snap                core.Snapshot
	recent              []core.Summary
	history             string
	polling, pollRecent bool
	scan                bool
	scanID              uint64
	loading             map[string]bool
	issues              map[string]string

	view, root       string
	state            stateTable
	focus            pane
	cursor           map[string]string
	expanded         map[string]bool
	filter           string
	input            *input
	marked           marks
	dialog           *dialog
	paste            bool
	help             bool
	helpPos, helpMax int
	banner           string
	alert            bool
	until            time.Time
	now              time.Time
	w, h             int
	page             int

	jumpRun          int
	timeline         bool
	runGroup         int
	runList          runList
	workspaceRuns    map[string]*core.Run
	logID, logFilter string
	events           []core.Event
	formatted        formattedLog
	readVersion      core.Revision
	reading          bool
	scroll, limit    int
	follow           bool
	pausedAt         int
}

func newModel() *model {
	return &model{focus: list, view: projects, boot: true, cursor: map[string]string{}, expanded: map[string]bool{}, loading: map[string]bool{}, issues: map[string]string{}, now: time.Now(), follow: true}
}

func Run(client caller, start d.Request) error {
	screen, err := tcell.NewScreen()
	if err != nil {
		return err
	}
	if err = screen.Init(); err != nil {
		return err
	}
	defer screen.Fini()
	screen.EnablePaste()
	events := make(chan tcell.Event, 32)
	stop := make(chan struct{})
	defer close(stop)
	go screen.ChannelEvents(events, stop)
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGHUP, syscall.SIGTERM)
	defer signal.Stop(signals)
	m := newModel()
	answers := make(chan func(), 16)
	m.send = func(req d.Request, accept func(d.Response, error)) {
		go func() {
			result, err := client.Call(req)
			receive := func() {
				var serverErr rpc.ServerError
				if err != nil && !errors.As(err, &serverErr) {
					m.fatal = fmt.Errorf("lost connection to the local core. Check active runs with terrafin --resume: %w", err)
					return
				}
				accept(result, err)
			}
			select {
			case answers <- receive:
			case <-stop:
			}
		}()
	}
	m.begin(start)
	clock := time.NewTicker(300 * time.Millisecond)
	defer clock.Stop()
	m.w, m.h = screen.Size()
	for !m.quit && m.fatal == nil {
		m.now = time.Now()
		m.draw(screen)
		select {
		case <-signals:
			m.quit = true
		case ev, ok := <-events:
			if !ok {
				m.quit = true
				break
			}
			switch x := ev.(type) {
			case *tcell.EventResize:
				m.w, m.h = x.Size()
				screen.Sync()
			case *tcell.EventPaste:
				m.paste = x.Start()
			case *tcell.EventKey:
				m.key(x)
			case *tcell.EventError:
				m.fatal = x
			}
		case answer := <-answers:
			answer()
		case <-clock.C:
			if !m.boot {
				m.refresh()
			}
		}
	}
	if !m.boot && !m.picker && !m.snap.ReadOnly && m.fatal == nil {
		_, err = client.Call(d.Request{Op: d.Navigate, Navigation: m.navigation()})
		if err != nil {
			return fmt.Errorf("could not save view: %w", err)
		}
	}
	return m.fatal
}

func (m *model) begin(req d.Request) {
	m.boot = true
	m.send(req, func(out d.Response, err error) {
		if err != nil {
			if m.picker {
				m.boot = false
				m.warn(err)
				return
			}
			m.fatal = err
			return
		}
		if req.Op == d.Recent {
			m.picker = true
			m.view = sessions
			m.recent = out.Sessions
			m.boot = false
			return
		}
		m.picker = false
		m.send(d.Request{Op: d.Snapshot}, func(out d.Response, err error) {
			if err != nil {
				m.fatal = err
				return
			}
			m.setSnapshot(out.Snapshot)
			m.filter = ""
			m.setFocus(list)
			m.boot = false
			nav := m.snap.Session.Navigation
			if req.Op == d.Start && req.All {
				nav.Project = m.launchProject()
			}
			m.view, m.root = nav.View, nav.Project
			m.timeline, m.runGroup = nav.Timeline, nav.RunGroup
			m.cursor[workspaces] = nav.Workspace
			if nav.Run > 0 {
				m.cursor[runs] = strconv.Itoa(nav.Run)
			}
			if m.root != "" {
				m.cursor[projects] = m.root
				m.cursor["tree"] = m.root
				_, loaded := m.snap.Session.Workspaces[m.root]
				m.expanded[m.root] = loaded || m.view == workspaces
			}
			if m.view == workspaces && !m.snap.ReadOnly {
				m.load(m.root)
			}
			m.refresh()
		})
	})
}

func (m *model) launchProject() string {
	cwd, err := os.Getwd()
	if err != nil {
		return ""
	}
	dir, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return ""
	}
	for {
		if _, ok := m.snap.Session.Project(dir); ok {
			return dir
		}
		if dir == m.snap.Session.Catalog.Root || dir == filepath.Dir(dir) {
			break
		}
		dir = filepath.Dir(dir)
	}
	return ""
}

func (m *model) navigation() core.Navigation {
	id, _ := strconv.Atoi(m.cursor[runs])
	view := m.view
	if view == stateView {
		view = workspaces
	}
	root, workspace := m.root, m.cursor[workspaces]
	if view == projects && m.cursor[projects] != "" && m.cursor[projects] != root {
		root, workspace = m.cursor[projects], ""
	}
	return core.Navigation{View: view, Project: root, Workspace: workspace, Run: id, Timeline: m.timeline, RunGroup: m.runGroup}
}

func (m *model) setSnapshot(s core.Snapshot) {
	current := m.snap.Revision
	if s.Unchanged || s.Revision.Session == current.Session && s.Revision.Generation < current.Generation {
		return
	}
	m.snap = s
	m.runList = runList{}
	m.workspaceRuns = nil
	if p := m.dialog; p != nil && p.cancelRun != nil {
		if r := s.Session.Run(p.cancelRun.ID); r != nil && r.Status != p.cancelRun.Status {
			m.dialog = p.parent
			m.message(fmt.Sprintf("Status changed · #%d %s", r.ID, r.Status), "No cancellation was sent. Press Esc to return to Runs.")
		}
	}
}

func (m *model) refresh() {
	if m.view == sessions && !m.pollRecent {
		m.pollRecent = true
		m.send(d.Request{Op: d.Recent}, func(out d.Response, err error) {
			m.pollRecent = false
			if err != nil {
				m.warn(err)
				return
			}
			m.recent = out.Sessions
		})
	}
	if m.picker || m.polling {
		return
	}
	m.polling = true
	history := m.history
	m.send(d.Request{Op: d.Snapshot, Session: history, Known: m.snap.Revision}, func(out d.Response, err error) {
		m.polling = false
		if m.history != history {
			m.refresh()
			return
		}
		if err != nil {
			m.warn(err)
			return
		}
		m.setSnapshot(out.Snapshot)
		if m.jumpRun > 0 && m.snap.Session.Run(m.jumpRun) != nil {
			if m.timeline && m.runGroup != 0 {
				m.runGroup = m.snap.Session.Run(m.jumpRun).Group
			}
			m.cursor[runs] = strconv.Itoa(m.jumpRun)
			m.jumpRun = 0
		}
		m.observeState()
		m.readLog()
	})
}

func (m *model) readLog() {
	if m.view != runs {
		return
	}
	row, ok := m.current(false)
	if !ok {
		return
	}
	key := m.snap.Session.ID + "/" + row.id
	if m.logID != key {
		m.logID = key
		m.logFilter = ""
		m.events = nil
		m.formatted = formattedLog{}
		m.readVersion = core.Revision{}
		m.scroll = 0
		m.follow = true
	}
	revision := m.snap.Revision
	if m.reading || !row.run.Status.Active() && revision.Session != "" && revision == m.readVersion {
		return
	}
	after := int64(0)
	if len(m.events) > 0 {
		after = m.events[len(m.events)-1].Sequence
	}
	m.reading = true
	m.send(d.Request{Op: d.Events, Session: m.history, Run: row.run.ID, After: after}, func(out d.Response, err error) {
		m.reading = false
		if m.logID != key {
			m.readLog()
			return
		}
		if err != nil {
			m.warn(err)
			return
		}
		m.events = append(m.events, out.Events...)
		if len(out.Events) == 500 {
			m.readLog()
		} else {
			m.readVersion = revision
		}
	})
}

func (m *model) notice(msg string) {
	m.banner = msg
	m.until = time.Now().Add(4 * time.Second)
	m.alert = false
}
func (m *model) warn(err error) {
	m.notice(err.Error())
	m.alert = true
	m.until = time.Now().Add(8 * time.Second)
}
func (m *model) canClaim() bool {
	if m.picker || m.history != "" || !m.snap.ReadOnly || !m.snap.ControlAvailable {
		return false
	}
	if m.view == sessions {
		r, ok := m.current(false)
		return ok && r.id == m.snap.Session.ID
	}
	return true
}

func (m *model) claim() {
	id := m.snap.Session.ID
	body := fmt.Sprintf("Session %s\n%s\n\nNew runs will use this terminal's environment.\nInspect pending plans again before applying. Existing runs continue.", shortID(id), m.snap.Session.Catalog.Root)
	m.confirm("Take control", body, "Take control", false, func(string) {
		m.dialog = nil
		m.send(d.Request{Op: d.Claim, Session: id}, func(out d.Response, err error) {
			if err != nil {
				m.warn(err)
				m.refresh()
				return
			}
			if m.history == "" {
				m.setSnapshot(out.Snapshot)
				m.notice("This terminal now controls session " + shortID(id))
			}
		})
	})
}

func (m *model) writable() bool {
	switch {
	case m.picker || m.history != "":
		m.notice("Read only · attach with terrafin --resume to control this session")
		return false
	case m.canClaim():
		m.notice("Read only · C Take control")
		return false
	case m.snap.ReadOnly:
		m.notice("Read only · after the controller detaches, use C or terrafin --resume")
		return false
	}
	return true
}

func (m *model) load(root string) {
	if root == "" || m.loading[root] || !m.writable() {
		return
	}
	p, ok := m.snap.Session.Project(root)
	if !ok {
		return
	}
	if p.Problem != "" {
		m.notice("Fix the configuration, then press Ctrl+R to rescan")
		return
	}
	m.loading[root] = true
	scanID := m.scanID
	delete(m.issues, root)
	m.send(d.Request{Op: d.Load, Root: root}, func(_ d.Response, err error) {
		if scanID != m.scanID {
			return
		}
		delete(m.loading, root)
		if err != nil {
			m.issues[root] = err.Error()
			m.warn(err)
		}
		m.refresh()
	})
}

func (m *model) rescan() {
	if m.scan || !m.writable() {
		return
	}
	m.scan = true
	m.send(d.Request{Op: d.Rescan}, func(_ d.Response, err error) {
		if err != nil {
			m.scan = false
			m.warn(err)
			return
		}
		// A periodic poll may still carry the pre-scan catalog.
		m.send(d.Request{Op: d.Snapshot}, m.scanned)
	})
}

func (m *model) scanned(out d.Response, err error) {
	m.scan = false
	if err != nil {
		m.warn(err)
		return
	}
	m.scanID++
	clear(m.loading)
	clear(m.issues)
	clear(m.expanded)
	if m.history != "" {
		return
	}
	m.setSnapshot(out.Snapshot)
	m.marked = nil
	if m.input != nil {
		m.input.marked = nil
	}
	m.notice("Projects reloaded")
	if m.view != workspaces {
		return
	}
	_, found := m.snap.Session.Project(m.root)
	if !found {
		m.notice("Project no longer found · returned to Projects")
		m.root = ""
		delete(m.cursor, workspaces)
		m.switchTo(projects)
		return
	}
	m.expanded[m.root] = true
	m.load(m.root)
}

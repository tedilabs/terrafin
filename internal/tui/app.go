// Package tui renders the terminal from immutable snapshots. RPC callbacks
// and terminal events both update the model on the main goroutine.
package tui

import (
	"context"
	"errors"
	"fmt"
	"net/rpc"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/tedilabs/terrafin/internal/config"
	"github.com/tedilabs/terrafin/internal/core"
	d "github.com/tedilabs/terrafin/internal/daemon"
	tf "github.com/tedilabs/terrafin/internal/terraform"
)

type sendFunc func(d.Request, func(d.Response, error))
type pane int

const (
	explorer pane = iota + 1
	list
	preview
)
const (
	projects   = "projects"
	modules    = "modules"
	providers  = "providers"
	workspaces = "workspaces"
	runs       = "runs"
	stateView  = "state"
	configView = "config"
)

type model struct {
	version      string
	nerdFont     bool
	mouse        mouseCopy
	keybindings  config.Keybindings
	settings     []config.Entry
	configBack   string
	configSort   rune
	configDesc   bool
	send         sendFunc
	quit         bool
	fatal        error
	boot         bool
	upgrade      *upgrade
	snap         core.Snapshot
	polling      bool
	quick        quickFilter
	filters      core.RunFilter
	picker       *filterPicker
	archiveLimit int
	sortColumn   rune
	descending   bool
	scan         bool
	scanID       uint64
	loading      map[string]bool
	issues       map[string]string

	view, root       string
	state            stateTable
	dependencies     *dependencyPage
	graph            *graphViewer
	runGraph         *progressView
	output           *outputView
	graphID          uint64
	lookupVersions   func(context.Context, []string, func(string, string, error))
	focus            pane
	cursor           map[string]string
	expanded         map[string]bool
	treeFilter       string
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

	jumpRun               int
	timeline              bool
	runGroup, groupSource int
	projectNames          map[string]string
	runList               runList
	rowScratch            []row
	workspaceRuns         map[string]*core.Run
	logID, logFilter      string
	events                []core.Event
	formatted             formattedLog
	readVersion           core.Revision
	reading               bool
	scroll, limit         int
	follow                bool
	pausedAt              int
}

func newModel(version string, options config.Options) *model {
	return &model{
		version: version, nerdFont: options.NerdFont, keybindings: options.Keybindings, settings: options.Entries(),
		mouse: mouseCopy{enabled: options.MouseCopy},
		focus: list, view: projects, boot: true, now: time.Now(), follow: true,
		cursor: map[string]string{}, expanded: map[string]bool{}, loading: map[string]bool{}, issues: map[string]string{},
	}
}

// Some tmux builds advertise screen, whose tcell entry omits OSC 52.
// Use tmux capabilities locally without changing TERM for Terraform.
func newScreen(mouse bool) (tcell.Screen, error) {
	term := os.Getenv("TERM")
	if mouse && os.Getenv("TMUX") != "" && (term == "screen" || term == "screen-256color") {
		if info, err := tcell.LookupTerminfo("tmux" + strings.TrimPrefix(term, "screen")); err == nil {
			return tcell.NewTerminfoScreenFromTtyTerminfo(nil, info)
		}
	}
	return tcell.NewScreen()
}

func Run(dial func() (*d.Client, error), start d.Request, build d.Build, options config.Options) (result error) {
	client, err := dial()
	if err != nil {
		return err
	}
	defer func() {
		if client != nil {
			result = errors.Join(result, client.Close())
		}
	}()
	screen, err := newScreen(options.MouseCopy)
	if err != nil {
		return err
	}
	if err = screen.Init(); err != nil {
		return err
	}
	defer screen.Fini()
	screen.EnablePaste()
	if options.MouseCopy {
		screen.EnableMouse(tcell.MouseDragEvents)
	}
	events := make(chan tcell.Event, 32)
	stop := make(chan struct{})
	defer close(stop)
	go screen.ChannelEvents(events, stop)
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGHUP, syscall.SIGTERM)
	defer signal.Stop(signals)
	m := newModel(build.Version, options)
	answers := make(chan func(), 16)
	m.send = func(req d.Request, accept func(d.Response, error)) {
		go func() {
			result, err := client.Call(req)
			receive := func() {
				var serverErr rpc.ServerError
				var blocked *core.Blocked
				if err != nil && !errors.As(err, &serverErr) && !errors.As(err, &blocked) {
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
	// Registry metadata lives only while browsing dependencies. Use this
	// terminal's environment and cancel helper processes before detaching.
	var lookups sync.WaitGroup
	defer lookups.Wait()
	defer m.closeDependencies()
	m.lookupVersions = func(ctx context.Context, packages []string, apply func(string, string, error)) {
		runner := tf.Runner{Env: os.Environ()}
		lookup := runner.LatestModules
		if m.view == providers {
			lookup = runner.LatestProviders
		}
		lookups.Go(func() {
			lookup(ctx, packages, func(pkg, version string, err error) {
				select {
				case answers <- func() { apply(pkg, version, err) }:
				case <-ctx.Done():
				}
			})
		})
	}
	// Decide before Start so no discovery, polling or submissions are in
	// flight when the startup connection is handed to Shutdown.
	var stopped <-chan struct{}
	if client.Build.OlderThan(build) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		old := client
		// A force confirmation can complete while a graceful wait is active.
		done := make(chan struct{}, 2)
		stopped = done
		u := &upgrade{version: old.Build.Version, reconnect: cancel}
		m.upgrade = u
		go u.watch(ctx, old, answers)
		u.choose = func(restart bool) {
			if !restart {
				cancel()
				m.upgrade = nil
				m.begin(start)
				return
			}
			client = nil
			go func() {
				if err := old.Shutdown(ctx); err != nil && ctx.Err() == nil {
					select {
					case answers <- func() { u.problem = "Restart failed. Reconnect or force." }:
					case <-ctx.Done():
					}
					// Keep Esc and Force available after an RPC timeout.
					<-ctx.Done()
				}
				done <- struct{}{}
			}()
		}
		u.force = func(expected core.RestartStatus) {
			go func() {
				err := old.ForceStop(ctx, expected)
				if err == nil {
					done <- struct{}{}
					return
				}
				select {
				case answers <- func() { u.forcing, u.problem = false, err.Error() }:
				case <-ctx.Done():
				}
			}()
		}
	} else {
		m.begin(start)
	}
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
			m.terminalEvent(screen, ev)
		case answer := <-answers:
			answer()
		case <-stopped:
			m.upgrade.reconnect()
			stopped = nil
			if client != nil {
				_ = client.Close()
				client = nil
			}
			client, err = dial()
			if err != nil {
				return fmt.Errorf("reconnecting to the local daemon: %w", err)
			}
			m.upgrade = nil
			m.begin(start)
		case <-clock.C:
			if !m.boot {
				m.refresh()
			}
		}
	}
	return m.fatal
}

func (m *model) terminalEvent(screen tcell.Screen, ev tcell.Event) {
	switch x := ev.(type) {
	case *tcell.EventResize:
		m.mouse.reset()
		m.w, m.h = x.Size()
		screen.Sync()
	case *tcell.EventPaste:
		m.paste = x.Start()
	case *tcell.EventMouse:
		if m.mouse.enabled && !m.paste {
			m.mouse.move(screen, x)
		}
	case *tcell.EventKey:
		if !m.mouse.active() {
			m.key(x)
		} else if !m.paste {
			m.mouse.key(screen, x, m.now)
		}
	case *tcell.EventError:
		m.fatal = x
	}
}

func (m *model) begin(req d.Request) {
	m.boot = true
	m.send(req, func(_ d.Response, err error) {
		if err != nil {
			m.fatal = err
			return
		}
		m.send(d.Request{Op: d.Snapshot}, func(out d.Response, err error) {
			if err != nil {
				m.fatal = err
				return
			}
			m.setSnapshot(out.Snapshot)
			m.boot = false
			m.root = req.Root
			m.view = workspaces
			if req.All {
				m.view = projects
				m.root = m.launchProject()
			}
			if req.Root == "" || slices.ContainsFunc(m.snap.Runs, core.Run.NeedsAttention) {
				m.view = runs
			}
			if m.root != "" {
				m.cursor[projects] = m.root
				m.cursor["tree"] = m.root
				m.expanded[m.root] = m.view == workspaces
			}
			if m.view == workspaces {
				m.load(m.root)
			}
			if m.snap.RequestedLimit != 0 && m.snap.RequestedLimit != m.snap.Settings.MaxParallel {
				m.notice(fmt.Sprintf("Run limit %d · requested %d · :parallel to change", m.snap.Settings.MaxParallel, m.snap.RequestedLimit))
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
		if _, ok := m.snap.Project(dir); ok {
			return dir
		}
		if dir == m.snap.Catalog.Root || dir == filepath.Dir(dir) {
			break
		}
		dir = filepath.Dir(dir)
	}
	return ""
}

func (m *model) setSnapshot(s core.Snapshot) {
	current := m.snap.Revision
	if s.Unchanged || s.Revision.Generation < current.Generation {
		return
	}
	previous := m.snap.Run(m.groupSource)
	if s.Applies == nil {
		// A daemon started before apply links were added can still
		// supply both ends of a link in its current page.
		_, s.Applies = core.RunLinks(s.Runs)
	}
	m.snap = s
	m.checkGraph()
	m.syncProgress()
	m.rememberReview()
	m.runList = runList{}
	m.workspaceRuns = nil
	m.projectNames = nil
	m.groupSource = 0
	if previous != nil && m.timeline && m.runGroup != 0 && s.Revision.Archive.Group == m.runGroup {
		m.selectWorkspace(previous)
	}
	if p := m.dialog; p != nil && p.cancelRun != nil {
		if r := s.Run(p.cancelRun.ID); r == nil || r.Revision != p.cancelRun.Revision || r.Status != p.cancelRun.Status {
			m.dialog = p.parent
			status := "unavailable"
			if r != nil {
				status = string(r.Status)
			}
			m.message(fmt.Sprintf("Status changed · #%d %s", p.cancelRun.ID, status), "No cancellation was sent. Press Esc to return to Runs.")
		}
	}
}

func (m *model) refresh() {
	if m.polling || m.boot {
		return
	}
	m.polling = true
	query := m.archiveQuery()
	m.send(d.Request{Op: d.Snapshot, Known: m.snap.Revision, Archive: query}, func(out d.Response, err error) {
		m.polling = false
		if query != m.archiveQuery() {
			m.refresh()
			return
		}
		if err != nil {
			m.warn(err)
			return
		}
		m.setSnapshot(out.Snapshot)
		if m.jumpRun > 0 {
			m.showJump()
		}
		m.observeState()
		m.readLog()
	})
}

func (m *model) readLog() {
	if m.output != nil {
		m.readOutput()
		return
	}
	if m.view != runs {
		return
	}
	row, ok := m.current(false)
	if !ok {
		return
	}
	key := row.id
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
	if m.reading || !row.run.Status.Active() && revision.Generation != 0 && revision == m.readVersion {
		return
	}
	after := int64(0)
	if len(m.events) > 0 {
		after = m.events[len(m.events)-1].Sequence
	}
	m.reading = true
	m.send(d.Request{Op: d.Events, Run: row.run.ID, After: after}, func(out d.Response, err error) {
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
		if m.runGraph != nil {
			m.runGraph.observe(out.Events)
		}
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
func (m *model) load(root string) {
	if root == "" || m.loading[root] {
		return
	}
	p, ok := m.snap.Project(root)
	if !ok {
		return
	}
	if p.Problem != "" {
		if !p.MissingConfig() {
			m.notice("Fix the configuration, then press Ctrl+R to rescan")
		}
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
	if m.snap.Catalog.Root == "" {
		m.notice(m.resumeHint())
		return
	}
	if m.scan {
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
	m.setSnapshot(out.Snapshot)
	// Keep marked identities. A missing or rebound target blocks the batch
	// until the operator clears the selection or selects the visible set.
	m.notice("Projects reloaded")
	if isDependencyView(m.view) {
		m.focus = list
		if m.dependencies.choosing {
			m.filter, m.cursor[m.view] = m.dependencies.savedFilter, m.dependencies.savedID
		}
		m.loadDependencies(m.dependencies.scope, m.dependencies.back)
		if m.missingDependencyScope() {
			m.notice("Scope missing · " + m.keybindings[m.view].Label("s") + " Scope")
		}
		return
	}
	if m.view != workspaces {
		return
	}
	_, found := m.snap.Project(m.root)
	if !found {
		m.notice("Project no longer found · returned to Projects")
		m.root = ""
		if m.input != nil {
			// Keep text entry active, without carrying a workspace selection over.
			m.input = &input{prefix: m.input.prefix}
		}
		delete(m.cursor, workspaces)
		m.switchTo(projects)
		return
	}
	m.expanded[m.root] = true
	m.load(m.root)
}

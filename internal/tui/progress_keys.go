package tui

import (
	"slices"

	"github.com/gdamore/tcell/v2"
	"github.com/tedilabs/terrafin/internal/core"
	d "github.com/tedilabs/terrafin/internal/daemon"
	tf "github.com/tedilabs/terrafin/internal/terraform"
	"github.com/tedilabs/terrafin/internal/tui/key"
)

func (m *model) openProgress() {
	row, ok := m.current(false)
	if !ok || row.run == nil || !row.run.HasRunGraph() {
		m.notice("Select a plan or apply run")
		return
	}
	m.cursor[runs] = row.id
	p := &progressView{id: row.run.ID, steps: map[string]*resourceStep{}, follow: row.run.Status.Active(), dirty: true}
	m.runGraph = p
	if m.logID == row.id {
		p.observe(m.events)
	}
	m.syncProgress()
	m.readLog()
}

func (m *model) stopProgressRead() {
	p := m.runGraph
	if p.loading != 0 {
		id := p.loading
		p.loading = 0
		m.send(d.Request{Op: d.StopGraph, GraphID: id}, func(d.Response, error) {})
	}
}

func (m *model) closeProgress() {
	m.stopProgressRead()
	m.runGraph = nil
	m.help = false
	m.readLog()
}

// An active plan may have no resource events yet. Obtain a provisional
// graph only in the original loaded workspace, with the revision pinned.
// Historical reads never run Terraform or replace old code with today's.
func (m *model) syncProgress() {
	p := m.runGraph
	if p == nil {
		return
	}
	r := m.snap.Run(p.id)
	if r == nil {
		m.stopProgressRead()
		return
	}
	if p.status == r.Status {
		return
	}
	p.status, p.dirty = r.Status, true
	if r.Action != tf.Apply && r.Status.Active() {
		t := r.Job.Target
		if r.Status != core.Running || !slices.Contains(m.snap.Workspaces[t.Root], t) || len(r.Job.Addresses) > 0 {
			return
		}
		m.graphID++
		id := m.graphID
		p.loading = id
		q := core.GraphQuery{Kind: core.GraphResources, Target: t, Run: r.ID, Revision: r.Revision}
		m.send(d.Request{Op: d.Graph, GraphID: id, Graph: q}, func(out d.Response, err error) {
			if m.runGraph != p || p.loading != id {
				return
			}
			p.loading = 0
			if err != nil {
				p.notice = "Preview unavailable · live events only"
				return
			}
			p.preview, p.dirty = out.Graph, true
			if out.Graph.Notice != "" {
				p.notice = out.Graph.Notice
			}
		})
		return
	}
	m.stopProgressRead()
	p.preview = tf.Graph{}
	if p.requested {
		return
	}
	p.requested, p.notice = true, ""
	m.send(d.Request{Op: d.RunGraph, Run: p.id}, func(out d.Response, err error) {
		if m.runGraph != p {
			return
		}
		if err != nil {
			p.notice = "Change details unavailable · events only"
			if err.Error() == "unknown request" {
				p.notice = "Events only · Restart the daemon to record change details for new plans"
			}
		}
		p.manifest(out.RunGraph)
	})
}

func (m *model) progressKey(e *tcell.EventKey) {
	p := m.runGraph
	k, ch := e.Key(), e.Rune()
	if p.edit != nil {
		p.editFilter(e)
		p.dirty = true
		return
	}
	if m.helpKey(e) || p.detailsKey(e) {
		return
	}
	delta := key.Motion(e, p.page)
	switch {
	case key.Quit(e) || ch == 'v':
		m.closeProgress()
	case k == tcell.KeyEsc || k == tcell.KeyLeft || ch == 'h':
		if p.filter != "" {
			p.filter, p.dirty = "", true
		} else {
			m.closeProgress()
		}
	case ch == 'o':
		m.openOutput()
	case ch == 't':
		m.closeProgress()
		if !m.timeline {
			m.timelineKey('t')
		}
	case ch == '/':
		p.startFilter()
		p.follow = false
	case ch == 'f':
		p.follow, p.dirty = !p.follow, true
	case delta != 0:
		p.follow = false
		p.move(delta)
	case k == tcell.KeyEnter || k == tcell.KeyRight || ch == 'l' || ch == 'i':
		if p.cursor != "" {
			p.follow, p.info, p.scroll = false, true, 0
		}
	}
}

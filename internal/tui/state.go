package tui

import (
	"crypto/rand"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/tedilabs/terrafin/internal/core"
	d "github.com/tedilabs/terrafin/internal/daemon"
	tf "github.com/tedilabs/terrafin/internal/terraform"
)

type stateTable struct {
	target    tf.Target
	run       int
	resources []tf.Resource
	cache     string
	version   string
	stale     bool

	// Indexes and wrapped line counts belong to this read.
	filter    string
	visible   []int
	keys      instanceKeys
	lineWidth int
	heights   []int
}

func stateStatus(res tf.Resource) string {
	if res.Tainted {
		return "tainted"
	}
	return res.Mode
}

func (s *stateTable) invalidate() {
	s.stale = true
	s.resources = nil
	s.keys = instanceKeys{}
	s.filter, s.visible = "", nil
	s.lineWidth, s.heights = 0, nil
}

func (s *stateTable) matching(filter string) []int {
	if s.visible != nil && s.filter == filter {
		return s.visible
	}
	s.filter = filter
	s.keys = instanceKeys{}
	s.visible = slices.Grow(s.visible[:0], len(s.resources))
	query := strings.ToLower(filter)
	for i, r := range s.resources {
		if query == "" || strings.Contains(strings.ToLower(r.Address+" "+stateStatus(r)), query) {
			s.visible = append(s.visible, i)
			s.keys.add(r.Address)
		}
	}
	return s.visible
}

func (m *model) stateAction(key string) bool {
	if m.focus == list && m.view == stateView {
		switch key {
		case "t":
			key = "taint"
		case "u":
			key = "untaint"
		case "p", "a", "e", "d", "m", "forget", "destroy-plan", "taint", "untaint":
		default:
			return false
		}
		if m.state.stale {
			m.notice("State changed · " + m.keybindings[stateView].Label("s") + " to reload")
			return true
		}
		rows := m.selection()
		if len(rows) == 0 {
			m.notice("Select an instance first")
			return true
		}
		if key == "e" {
			if issue := targetIssue("replace", rows); issue != "" {
				m.notice(issue)
				return true
			}
		}
		j := tf.Job{Target: m.state.target}
		for _, r := range rows {
			j.Addresses = append(j.Addresses, r.name)
		}
		slices.Sort(j.Addresses)
		switch key {
		case "taint", "untaint":
			if issue := targetIssue(key, rows); issue != "" {
				m.notice(issue)
				return true
			}
			j.Action = tf.Action(key)
			m.startState(j)
		case "m", "forget":
			if len(rows) != 1 {
				m.notice("Choose one resource instance")
				return true
			}
			if key == "forget" {
				j.Action = tf.Forget
				m.startState(j)
			} else {
				j.Action = tf.Move
				m.confirm("Move a state binding", m.target(j)+"\n\nThe destination must be an address in this workspace.", "Preview move", false, func(dst string) {
					j.Destination = dst
					m.startState(j)
				})
				m.dialog.prompt = "Destination address"
				m.dialog.source = j.Addresses[0]
			}
		default:
			j.Action = actions[key]
			if key == "e" {
				j.Action = tf.Replace
			}
			m.plan([]tf.Job{j}, key == "a" || key == "d" || key == "e", false)
		}
		return true
	}
	if key != "s" && key != "b" && key != "delete-workspace" && key != "unlock" {
		return false
	}
	rows := m.selection()
	if len(rows) != 1 || rows[0].kind != workspaces {
		m.notice("Select exactly one workspace")
		return true
	}
	t := rows[0].target
	j := tf.Job{Target: t, Action: tf.State}
	switch key {
	case "s", "b":
		m.stateRun(j, key == "b")
	case "delete-workspace":
		if t.Workspace == "default" || t.Current {
			m.notice("Cannot delete the default, current or fixed workspace")
			return true
		}
		j.Action = tf.Delete
		m.startState(j)
	case "unlock":
		m.unlock(t, nil)
	}
	return true
}

func (m *model) unlock(t tf.Target, from *core.Run) {
	if !t.Hosted() && t.Backend != "s3" {
		m.notice("Unlock is available only for remote state")
		return
	}
	if t.Problem != "" {
		m.message("Cannot unlock", t.Problem)
		return
	}
	j := tf.Job{Target: t, Action: tf.Unlock}
	prompt := "Enter the exact lock ID from Terraform"
	if t.Hosted() {
		prompt = "Enter organization/workspace (reusable lock ID)"
	}
	m.confirm("Recover a stale lock", m.target(j)+"\n\nVerify that the writer stopped and check the latest backend state.\nThis action never retries the run.", "Inspect lock", true, func(id string) {
		j.Destination = id
		m.startState(j)
	})
	if from != nil {
		prompt = fmt.Sprintf("Verify the lock ID reported by run #%d", from.ID)
		m.dialog.answer = from.LockID
	}
	m.dialog.prompt = prompt
}

func (m *model) startState(j tf.Job) {
	m.stateRun(j, false)
}

func (m *model) stateRun(j tf.Job, pick bool) {
	p, _ := m.snap.Project(j.Target.Root)
	batch := core.Batch{Jobs: []tf.Job{j}, Confirmed: true}
	if j.Action.EditsInstance() {
		if m.state.version == "" {
			m.message("State version unavailable", "Restart the daemon with this build and reload state before editing an instance.")
			return
		}
		batch.StateRead = m.state.run
	}
	submit := func(string) {
		m.submit(batch, func(ids []int) { m.watch(ids[0], pick) })
	}
	if p.Candidate {
		m.dialog = nil
		m.confirm("Confirm local root", m.target(j)+"\n\nThis could be a reusable module. Continue only if it is a root module.", "Use as root", false, submit)
	} else {
		submit("")
	}
}

func (m *model) watch(id int, pick bool) {
	p := m.progress(fmt.Sprintf("State  /  #%d", id))
	p.monitor = id
	p.pickAfterRead = pick
	p.body = "Waiting for Terraform…\n\nEsc returns to Runs without canceling."
	if m.view == stateView {
		p.body = "Reading state…\n\nEsc closes this dialog. The read continues in Runs."
	}
	m.observeState()
}

func (m *model) observeState() {
	if p := m.dialog; p != nil && p.plan != nil && !m.ready(p.plan) {
		m.dialog = p.parent
		m.dialog.error = fmt.Sprintf("Plan #%d changed · check its status", p.plan.id)
	}
	if m.state.run > 0 && !slices.Contains(m.snap.StateReads, m.state.run) {
		m.state.invalidate()
	}
	if p := m.dialog; p != nil && p.pending != 0 {
		r := m.snap.Run(p.pending)
		if r == nil || r.Status != core.Pending || !m.now.Before(p.deadline) {
			m.dialog = nil
			m.notice(fmt.Sprintf("Review #%d is no longer pending · check Runs", p.pending))
		}
		return
	}
	if m.dialog == nil || m.dialog.monitor == 0 {
		return
	}
	r := m.snap.Run(m.dialog.monitor)
	if r == nil || r.Status.Active() {
		return
	}
	pick := m.dialog.pickAfterRead
	m.dialog = nil
	if r.Status == core.Failed || r.Status == core.Interrupted || r.Status == core.Canceled {
		if m.view == stateView && r.Job.Action == tf.State {
			m.state.invalidate()
		}
		m.message(fmt.Sprintf("%s · %s", r.Action, r.Status), r.Result+"\n\n"+m.target(r.Job))
		return
	}
	if r.Commit {
		t := r.Job.Target
		switch r.Job.Action {
		case tf.Move, tf.Forget, tf.Taint, tf.Untaint:
			from := r.Job.Addresses[0]
			receipt := "Forgot " + from
			switch r.Job.Action {
			case tf.Taint:
				receipt = "Marked " + from + " as tainted"
			case tf.Untaint:
				receipt = "Cleared taint on " + from
			case tf.Move:
				receipt = "Moved " + from + " → " + r.Job.Destination
				m.cursor[stateView] = r.Job.Destination
			}
			m.notice(fmt.Sprintf("%s · run #%d", receipt, r.ID))
			m.startState(tf.Job{Target: t, Action: tf.State})
		case tf.Delete:
			m.root = t.Root
			delete(m.cursor, workspaces)
			m.switchTo(workspaces)
			m.notice("Empty workspace deleted")
		case tf.Unlock:
			m.notice("Lock released · verify state before starting a new plan")
		}
		return
	}
	m.inspectState(r, pick)
}

func (m *model) inspectState(r *core.Run, pick bool) {
	wait := m.progress("Inspecting state")
	m.send(d.Request{Op: d.Inspect, Run: r.ID}, func(out d.Response, err error) {
		if m.dialog != wait {
			return
		}
		m.dialog = nil
		if err != nil {
			if m.view == stateView && r.Job.Action == tf.State {
				m.state.invalidate()
			}
			m.warn(err)
			return
		}
		j := r.Job
		t := j.Target
		if j.Action == tf.State {
			m.root = t.Root
			m.cursor[workspaces] = t.Workspace
			next := stateTable{target: t, run: r.ID, resources: out.Details.Resources, cache: r.StateCache, version: out.Details.StateVersion}
			if m.view == stateView && m.state.target == t {
				if len(m.marked) > 0 && (m.state.stale || m.state.version != next.version || !slices.Equal(m.state.resources, next.resources)) {
					m.marked = nil
					m.message("Selection cleared", "State changed while you were browsing. Check the new state and select instances again.")
				}
				m.state, m.scroll = next, 0
				return
			}
			m.state = next
			m.switchTo(stateView)
			if pick {
				m.stateTargets()
			}
			return
		}
		if m.needsLoad(r) {
			m.openRecorded(r, func() { m.stateConfirmation(r, out.Details) })
			return
		}
		m.stateConfirmation(r, out.Details)
	})
}

func (m *model) stateConfirmation(r *core.Run, info core.Details) {
	j := r.Job
	title := map[tf.Action]string{tf.Move: "Move binding", tf.Forget: "Forget binding", tf.Delete: "Delete empty workspace", tf.Unlock: "Unlock remote state", tf.Taint: "Taint instance", tf.Untaint: "Untaint instance"}[j.Action]
	body := m.target(j) + "\n\n" + info.Body
	m.confirm(title, body, title, true, func(answer string) {
		if !time.Now().Before(r.Expires) {
			m.dialog.error = "Expired · start another check"
			return
		}
		choice := core.Choice{ID: r.ID, Revision: info.Revision, Challenge: answer, WriterStopped: m.dialog.checked}
		req := d.Request{Op: d.Approve, Approval: core.Approval{Request: rand.Text(), Confirmed: true, Items: []core.Choice{choice}}}
		m.dispatch(req, func(ids []int) { m.watch(ids[0], false) })
	})
	p := m.dialog
	p.challenge = info.Challenge
	p.deadline = r.Expires
	p.pending = r.ID
	if len(j.Addresses) == 1 {
		p.source, p.destination = j.Addresses[0], j.Destination
	}
	if j.Action == tf.Unlock {
		p.ownerCheck = true
		p.warning = "A live writer can corrupt state"
		p.button = "Unlock " + m.label(j.Target)
	}
	if j.Action == tf.Taint {
		p.warning = "The next plan may replace this object"
	}
	if j.Action == tf.Untaint {
		p.warning = "Check that this object is healthy first"
	}
	if j.Action == tf.Delete {
		p.warning = "Permanent workspace history loss"
	}
	if j.Action == tf.Forget {
		p.warning = "Future plans can recreate this object"
	}
}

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
	stale     bool
}

func (m *model) stateAction(ch rune) bool {
	if m.focus == list && m.view == stateView {
		if !strings.ContainsRune("pPaRdDms", ch) {
			return false
		}
		if !m.writable() {
			return true
		}
		if ch == 's' {
			m.startState(tf.Job{Target: m.state.target, Action: tf.State})
			return true
		}
		if m.state.stale {
			m.notice("State changed · s to reload")
			return true
		}
		rows := m.selection()
		if len(rows) == 0 {
			m.notice("Select an instance first")
			return true
		}
		j := tf.Job{Target: m.state.target}
		for _, r := range rows {
			j.Addresses = append(j.Addresses, r.name)
		}
		switch ch {
		case 'm', 'D':
			if len(rows) != 1 {
				m.notice("Choose one resource instance")
				return true
			}
			if ch == 'D' {
				j.Action = tf.Forget
				m.startState(j)
			} else {
				j.Action = tf.Move
				m.confirm("Move a state binding", m.target(j)+"\n\nThe destination must be an address in this workspace.", "Preview move", false, func(dst string) {
					j.Destination = dst
					m.startState(j)
				})
				m.dialog.prompt = "Destination address"
			}
		default:
			j.Action = actions[ch]
			if ch == 'R' {
				j.Action = tf.Replace
			}
			m.plan([]tf.Job{j}, ch == 'a' || ch == 'd' || ch == 'R', false)
		}
		return true
	}
	if !strings.ContainsRune("sXU", ch) {
		return false
	}
	if !m.writable() {
		return true
	}
	rows := m.selection()
	if len(rows) != 1 || rows[0].kind != workspaces {
		m.notice("Select exactly one workspace")
		return true
	}
	t := rows[0].target
	j := tf.Job{Target: t, Action: tf.State}
	switch ch {
	case 's':
		m.startState(j)
	case 'X':
		if t.Workspace == "default" || t.Current {
			m.notice("Cannot delete the default, current or fixed workspace")
			return true
		}
		j.Action = tf.Delete
		m.startState(j)
	case 'U':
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
	if !m.writable() {
		return
	}
	p, _ := m.snap.Session.Project(j.Target.Root)
	submit := func(string) {
		m.submit(core.Batch{Jobs: []tf.Job{j}, Confirmed: true}, func(ids []int) { m.watch(ids[0]) })
	}
	if p.Candidate {
		m.dialog = nil
		m.confirm("Confirm local root", m.target(j)+"\n\nThis could be a reusable module. Continue only if it is a root module.", "Use as root", false, submit)
	} else {
		submit("")
	}
}

func (m *model) watch(id int) {
	p := m.progress(fmt.Sprintf("State  /  #%d", id))
	p.monitor = id
	p.body = "Waiting for Terraform…\n\nEsc returns to Runs without canceling."
	m.observeState()
}

func (m *model) observeState() {
	if m.state.run > 0 && !slices.Contains(m.snap.StateReads, m.state.run) {
		m.state.stale = true
		m.state.resources = nil
	}
	if p := m.dialog; p != nil && p.pending != 0 {
		r := m.snap.Session.Run(p.pending)
		if r == nil || r.Status != core.Pending || !m.now.Before(p.deadline) {
			m.dialog = nil
			m.notice(fmt.Sprintf("Review #%d is no longer pending · check Runs", p.pending))
		}
		return
	}
	if m.dialog == nil || m.dialog.monitor == 0 {
		return
	}
	r := m.snap.Session.Run(m.dialog.monitor)
	if r == nil || r.Status.Active() {
		return
	}
	m.dialog = nil
	if r.Status == core.Failed || r.Status == core.Interrupted || r.Status == core.Canceled {
		m.message(fmt.Sprintf("%s · %s", r.Action, r.Status), m.target(r.Job)+"\n\n"+r.Result)
		return
	}
	if r.Commit {
		t := r.Job.Target
		switch r.Job.Action {
		case tf.Move, tf.Forget:
			from := r.Job.Addresses[0]
			receipt := "Forgot " + from
			if r.Job.Action == tf.Move {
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
	m.inspectState(r)
}

func (m *model) inspectState(r *core.Run) {
	wait := m.progress("Inspecting state")
	m.send(d.Request{Op: d.Inspect, Run: r.ID}, func(out d.Response, err error) {
		if m.dialog != wait {
			return
		}
		m.dialog = nil
		if err != nil {
			m.warn(err)
			return
		}
		j := r.Job
		t := j.Target
		if j.Action == tf.State {
			m.root = t.Root
			m.cursor[workspaces] = t.Workspace
			m.state = stateTable{target: t, run: r.ID, resources: out.Details.Resources, cache: r.StateCache}
			m.switchTo(stateView)
			return
		}
		m.stateConfirmation(r, out.Details)
	})
}

func (m *model) stateConfirmation(r *core.Run, info core.Details) {
	j := r.Job
	if j.Action == tf.Delete && !m.snap.ChecksOutputs {
		m.message("Deletion unavailable", "Older daemon cannot check outputs. Discard this review with c and restart the daemon before trying again.")
		return
	}
	title := map[tf.Action]string{tf.Move: "Move binding", tf.Forget: "Forget binding", tf.Delete: "Delete empty workspace", tf.Unlock: "Unlock remote state"}[j.Action]
	body := m.target(j) + "\n\n" + info.Body
	if m.snap.ReadOnly {
		m.message(title, body)
		return
	}
	m.confirm(title, body, title, true, func(answer string) {
		if !time.Now().Before(r.Expires) {
			m.dialog.error = "Expired · start another check"
			return
		}
		choice := core.Choice{ID: r.ID, Challenge: answer, WriterStopped: m.dialog.checked}
		req := d.Request{Op: d.Approve, Approval: core.Approval{Request: rand.Text(), Confirmed: true, Items: []core.Choice{choice}}}
		m.dispatch(req, func(ids []int) { m.watch(ids[0]) })
	})
	p := m.dialog
	p.challenge = info.Challenge
	p.deadline = r.Expires
	p.pending = r.ID
	if j.Action == tf.Unlock {
		p.ownerCheck = true
		p.warning = "A live writer can corrupt state"
		p.button = "Unlock " + m.label(j.Target)
	}
	if j.Action == tf.Delete {
		p.warning = "Permanent workspace history loss"
	}
	if j.Action == tf.Forget {
		p.warning = "Future plans can recreate this object"
	}
}

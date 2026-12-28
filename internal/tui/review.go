package tui

import (
	"crypto/rand"
	"fmt"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/tedilabs/terrafin/internal/core"
	d "github.com/tedilabs/terrafin/internal/daemon"
	tf "github.com/tedilabs/terrafin/internal/terraform"
	"github.com/tedilabs/terrafin/internal/tui/key"
)

type reviewItem struct {
	job              tf.Job
	id               int
	revision         uint64
	skip             string
	final, result    string
	seen, included   bool
	challenge, typed string
}

func (item reviewItem) toggleLabel() string {
	if item.included {
		return "Exclude"
	}
	return "Include"
}

type comparison struct {
	items  []reviewItem
	cursor int
}

func (m *model) compare(items []reviewItem) {
	if len(items) == 0 {
		return
	}
	p := &dialog{title: "Review  /  " + string(items[0].job.Action), review: &comparison{items: items}}
	for i := range items {
		if m.ready(&items[i]) {
			p.review.cursor = i
			break
		}
	}
	m.dialog = p
	m.rememberReview()
	if m.focus != explorer {
		m.marked = nil
	}
}

// An archived plan may leave the live snapshot while another terminal
// has its comparison open. Remember only outcomes, never approval data.
func (m *model) rememberReview() {
	p := m.dialog
	for p != nil && p.review == nil {
		p = p.parent
	}
	if p == nil {
		return
	}
	for i := range p.review.items {
		item := &p.review.items[i]
		if r := m.snap.Run(item.id); r != nil && !r.NeedsAttention() && item.final == "" {
			item.final, item.result = r.DisplayStatus(), r.Result
		}
		if apply, ok := m.snap.Applies[item.id]; ok && !core.Status(apply.Status).Active() {
			item.final = string(core.Used)
			item.result = fmt.Sprintf("Apply #%d · %s", apply.ID, apply.Status)
		}
	}
}

// Keep the snapshot run for display even when it is no longer eligible for approval.
func (m *model) reviewRun(item *reviewItem) (*core.Run, bool) {
	r := m.snap.Run(item.id)
	ready := r != nil && r.Status == core.Pending && (!item.seen || item.revision == r.Revision) &&
		r.Expires.After(m.now) && r.Job.Target == item.job.Target
	return r, ready
}

func (m *model) ready(item *reviewItem) bool {
	_, ready := m.reviewRun(item)
	return ready
}

// A pending plan can update outputs or state without any resource actions.
func planImpact(n tf.Counts) string {
	if n == (tf.Counts{}) {
		return "state change"
	}
	return n.String()
}

func selectedRisks(n tf.Counts) string {
	var actions []string
	if n.Remove > 0 {
		actions = append(actions, fmt.Sprintf("Destroy %d", n.Remove))
	}
	if n.Forget > 0 {
		actions = append(actions, fmt.Sprintf("Forget %d", n.Forget))
	}
	return strings.Join(actions, "  ·  ")
}

func (m *model) include(p *dialog, item *reviewItem) {
	if item.included {
		item.included = false
		item.typed = ""
		return
	}
	if !m.ready(item) {
		p.error = "Only pending plans can be included"
		return
	}
	if !item.seen {
		p.error = "Press Enter to inspect this plan first"
		return
	}
	if r := m.snap.Run(item.id); m.needsLoad(r) {
		m.openRecorded(r, func() { m.include(p, item) })
		return
	}
	if item.challenge == "" {
		item.included = true
		return
	}
	r := m.snap.Run(item.id)
	message := m.target(item.job) + "\n\n" + planImpact(r.Counts)
	if r.Counts.Remove > 0 || item.job.Action == tf.Destroy {
		message += "\n\nThis plan may permanently destroy objects."
	}
	if r.Counts.Forget > 0 {
		message += "\n\nForgotten objects remain in place. Terraform will stop managing them."
	}
	m.confirm(fmt.Sprintf("Include plan #%d", item.id), message, "Include", true, func(input string) {
		m.dialog = p
		if !m.ready(item) {
			p.error = "Plan no longer available"
			return
		}
		item.included = true
		item.typed = input
	})
	m.dialog.plan = item
	m.dialog.challenge = item.challenge
	risk := selectedRisks(r.Counts)
	if risk == "" {
		risk = "Check changes"
	}
	m.dialog.warning = risk + " · " + m.label(item.job.Target)
}

// A new submission pins the entire project, including sibling tfvars.
// This compares snapshots. Commit still checks the live files.
func (m *model) inputWarning(r *core.Run) string {
	if r.Job.SourceHash == "" {
		return ""
	}
	for i := len(m.snap.Runs) - 1; i >= 0; i-- {
		next := &m.snap.Runs[i]
		if next.ID <= r.ID {
			break
		}
		if next.Commit || next.Job.Target.Root != r.Job.Target.Root || next.Job.SourceHash == "" {
			continue
		}
		if next.Job.SourceHash != r.Job.SourceHash {
			return fmt.Sprintf("#%d used different inputs · check files", next.ID)
		}
		break
	}
	return ""
}

func (m *model) canQuickApply(r *core.Run) bool {
	return m.jumpRun == 0 && canPickPlan(r) && r.Job.Action == tf.Plan && r.Expires.After(m.now)
}

func (m *model) quickApply() {
	row, ok := m.current(false)
	if !ok || row.id != m.cursor[runs] || !m.canQuickApply(row.run) {
		m.notice("Quick apply requires a Plan in review")
		return
	}
	// Pin the highlighted revision before any asynchronous load or inspection.
	// Only skip the review UI. The same connection must still inspect the file.
	r := row.run
	choice := core.Choice{ID: r.ID, Revision: r.Revision}
	inspect := func() {
		wait := m.progress(fmt.Sprintf("Checking plan #%d", choice.ID))
		m.send(d.Request{Op: d.Inspect, Run: choice.ID}, func(out d.Response, err error) {
			if m.dialog != wait {
				return
			}
			m.dialog = nil
			current := m.snap.Run(choice.ID)
			switch {
			case err != nil:
				m.message("Could not open plan", err.Error())
			case !m.canQuickApply(current) || current.Revision != choice.Revision || out.Details.Revision != choice.Revision:
				m.notice("Plan changed or expired · select it again")
			case out.Details.Challenge != "":
				m.notice("This plan requires confirmation · open review")
			default:
				m.approve([]core.Choice{choice})
			}
		})
	}
	if m.needsLoad(r) {
		m.openRecorded(r, inspect)
		m.dialog.title = fmt.Sprintf("Quick apply #%d", choice.ID)
		m.dialog.scope = planImpact(r.Counts) + " · " + m.dialog.scope
		m.dialog.button = fmt.Sprintf("Load & apply #%d now", choice.ID)
		m.dialog.danger = true
		return
	}
	inspect()
}

func (m *model) approve(choices []core.Choice) {
	m.dispatch(d.Request{Op: d.Approve, Approval: core.Approval{Request: rand.Text(), Confirmed: true, Items: choices}}, nil)
}

func (m *model) inspectPlan(p *dialog, item *reviewItem, readOnly bool) {
	if !m.ready(item) {
		if item.skip != "" {
			p.error = item.skip
		} else {
			p.error = "No pending changes to inspect"
		}
		return
	}
	wait := m.progress("Opening saved plan")
	m.send(d.Request{Op: d.Inspect, Run: item.id}, func(out d.Response, err error) {
		if m.dialog != wait {
			return
		}
		m.dialog = p
		if err != nil {
			p.error = err.Error()
			return
		}
		if !m.ready(item) || m.snap.Run(item.id).Revision != out.Details.Revision {
			p.error = "Plan no longer available"
			return
		}
		r := m.snap.Run(item.id)
		item.seen = true
		item.revision = out.Details.Revision
		item.challenge = out.Details.Challenge
		title := fmt.Sprintf("#%d  /  %s", item.id, item.job.Action)
		body := m.target(item.job) + "\n\n" + strings.TrimSpace(out.Details.Body)
		if warning := m.inputWarning(r); warning != "" {
			body = "Warning · " + warning + "\n\n" + body
		}
		m.message(title, body)
		if r.Counts.RemovesBindings() || item.job.Action == tf.Destroy || item.job.Action == tf.Replace {
			m.dialog.danger = true
			m.dialog.warning = "Check deletions   " + r.Counts.String()
			if r.Counts.Forget > 0 {
				m.dialog.warning = "Check state removals   " + r.Counts.String()
			}
		} else {
			m.dialog.scope = "This plan  " + planImpact(r.Counts)
		}
		m.dialog.plan = item
		m.dialog.deadline = r.Expires
		if readOnly {
			m.dialog.title = "Read only · " + title
			return
		}
		m.dialog.button = item.toggleLabel()
		m.dialog.inspect = func() {
			m.dialog = p
			m.include(p, item)
		}
	})
}

func (m *model) choices(c *comparison) ([]core.Choice, tf.Counts, bool) {
	var choices []core.Choice
	var total tf.Counts
	unavailable := false
	for i := range c.items {
		item := &c.items[i]
		if !item.included {
			continue
		}
		choices = append(choices, core.Choice{ID: item.id, Revision: item.revision, Challenge: item.typed})
		if run, ready := m.reviewRun(item); ready {
			n := run.Counts
			total.Add += n.Add
			total.Change += n.Change
			total.Remove += n.Remove
			total.Import += n.Import
			total.Forget += n.Forget
		} else {
			unavailable = true
		}
	}
	return choices, total, unavailable
}

const staleSelection = "Remove unavailable plans before approval"

func (m *model) pendingRetry(id int) *core.Run {
	retry := m.snap.Run(m.snap.Retries[id])
	if retry == nil || retry.Status != core.Pending {
		return nil
	}
	return retry
}

func (m *model) nextPending(c *comparison, step int) int {
	n := len(c.items)
	for i := 1; i < n; i++ {
		next := (c.cursor + i*step + n) % n
		if m.ready(&c.items[next]) {
			return next
		}
	}
	return -1
}

func (m *model) reviewKey(p *dialog, e *tcell.EventKey) {
	c := p.review
	k, ch := e.Key(), e.Rune()
	item := &c.items[c.cursor]
	switch {
	case k == tcell.KeyTab || k == tcell.KeyBacktab:
		chosen, _, stale := m.choices(c)
		if len(chosen) == 0 {
			p.error = "Inspect a plan and use Space to include it"
			return
		}
		if stale {
			p.focused = false
			p.error = staleSelection
			return
		}
		p.focused = !p.focused
		p.offset = 0
	case k == tcell.KeyEnter:
		if !p.focused {
			m.inspectPlan(p, item, false)
			return
		}
		choices, _, stale := m.choices(c)
		if len(choices) == 0 {
			return
		}
		if stale {
			p.error = staleSelection
			p.focused = false
			return
		}
		m.approve(choices)
	case p.focused:
		p.scroll(e)
	case k == tcell.KeyRune && ch == 'o':
		if r := m.snap.Run(item.id); r != nil && r.Status == core.Failed {
			m.showOutput(r.ID)
		}
	case k == tcell.KeyRune && ch == 'b' && m.ready(item):
		m.planTargets(m.snap.Run(item.id))
	case k == tcell.KeyRune && ch == '>':
		if retry := m.pendingRetry(item.id); retry != nil {
			m.inspectPlan(p, &reviewItem{id: retry.ID, job: retry.Job}, true)
		}
	case k == tcell.KeyRune && (ch == '[' || ch == ']'):
		step := 1
		if ch == '[' {
			step = -1
		}
		if next := m.nextPending(c, step); next >= 0 {
			c.cursor = next
		} else {
			p.error = "No other pending plans"
		}
	case k == tcell.KeyRune && ch == ' ':
		p.focused = false
		m.include(p, item)
	default:
		c.cursor = max(0, min(c.cursor+key.Motion(e, p.page), len(c.items)-1))
	}
}

package tui

import (
	"crypto/rand"
	"fmt"
	"slices"
	"strings"
	"time"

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

func (m *model) ready(item *reviewItem) bool {
	r := m.snap.Run(item.id)
	return r != nil && r.Status == core.Pending && (!item.seen || item.revision == r.Revision) && r.Expires.After(m.now) && r.Job.Target == item.job.Target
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
		title := fmt.Sprintf("#%d  /  %s  /  %s", item.id, item.job.Action, m.label(item.job.Target))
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
		if m.ready(item) {
			n := m.snap.Run(item.id).Counts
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
		m.dispatch(d.Request{Op: d.Approve, Approval: core.Approval{Request: rand.Text(), Confirmed: true, Items: choices}}, nil)
	case p.focused:
		p.scroll(e)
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
		n := len(c.items)
		for i := 1; i < n; i++ {
			next := (c.cursor + i*step + n) % n
			if m.ready(&c.items[next]) {
				c.cursor = next
				return
			}
		}
		p.error = "No other pending plans"
	case k == tcell.KeyRune && ch == ' ':
		p.focused = false
		m.include(p, item)
	default:
		c.cursor = max(0, min(c.cursor+key.Motion(e, p.page), len(c.items)-1))
	}
}

func (c canvas) reviewFrame(height int) canvas {
	if height < c.h {
		c.top += (c.h - height) / 2
		c.h = height
	}
	return c
}

func (m *model) drawReview(c canvas, p *dialog) {
	state := p.review
	choices, total, stale := m.choices(state)
	risks := selectedRisks(total)
	st := teal
	if risks != "" || stale {
		st = red
	}
	if stale {
		p.focused = false
	}
	if p.focused {
		m.drawApproval(c, p, st, total)
		return
	}
	title := fmt.Sprintf("%s  ·  %s  ·  %d included", p.title, countLabel(len(state.items), "workspace"), len(choices))
	if len(choices) > 0 && !stale {
		title += "  ·  " + planImpact(total)
	}
	if width(title) > c.w-6 {
		title = fmt.Sprintf("%s · %d included of %d", p.title, len(choices), len(state.items))
	}
	c = c.reviewFrame(len(state.items) + 11)
	c.box(0, 1, c.w, c.h-2, title, st)
	wide := c.w >= 76
	inputs := 0
	if c.w >= 100 {
		inputs = min(25, c.w/5)
	}
	labelW := c.w - 40 - inputs
	if wide {
		labelW -= 14
	}
	x := 3
	for _, hdr := range []string{"PLAN", "TARGET", "INPUTS", "CHANGES", "STATUS", "EXPIRES"} {
		n := map[string]int{"PLAN": 9, "TARGET": labelW, "INPUTS": inputs, "CHANGES": 14, "STATUS": 12, "EXPIRES": 12}[hdr]
		if hdr == "EXPIRES" && !wide {
			break
		}
		c.put(x, 2, n-1, hdr, muted.Bold(true))
		x += n
	}
	height := c.h - 11
	p.page = height
	start := window(state.cursor, len(state.items), height)
	sameRoot := !slices.ContainsFunc(state.items, func(item reviewItem) bool {
		return item.job.Target.Root != state.items[0].job.Target.Root
	})
	for i := start; i < min(len(state.items), start+height); i++ {
		item := &state.items[i]
		y := 3 + i - start
		bg := ocean
		if i == state.cursor {
			bg = selected
			c.fill(1, y, c.w-2, base.Background(bg))
		}
		mark := "   "
		if item.included {
			mark = "[x]"
		} else if m.ready(item) {
			mark = "[ ]"
		}
		run := m.snap.Run(item.id)
		id, changes, status, expiry := "—", "—", "queued", "—"
		if item.skip != "" {
			status = "blocked"
		}
		if item.id > 0 {
			id = fmt.Sprintf("#%d", item.id)
			status = item.final
			if status == "" {
				status = "unavailable"
			}
		}
		if run != nil {
			status = run.DisplayStatus()
			if run.Status == core.Pending {
				if item.seen {
					status = "inspected"
				}
				if m.ready(item) {
					expiry = run.Expires.Sub(m.now).Round(time.Second).String()
				} else if !run.Expires.After(m.now) {
					status = "expired"
				} else {
					status = "changed"
				}
				changes = planImpact(run.Counts)
			}
		}
		if i == state.cursor {
			c.put(1, y, 1, "›", teal.Background(bg))
		}
		c.put(3, y, 9, mark+" "+id, base.Background(bg))
		label := m.label(item.job.Target)
		if sameRoot && item.job.Target.Workspace != "" && width(label) >= labelW {
			label = item.job.Target.Workspace
		}
		c.put(12, y, labelW-1, tail(label, labelW-1), bright.Background(bg))
		pos := 12 + labelW
		if inputs > 0 {
			file := item.job.Target.VarFile
			if file == "" {
				file = "—"
			}
			c.put(pos, y, inputs-1, tail(file, inputs-1), muted.Background(bg))
			pos += inputs
		}
		c.changes(pos, y, 13, changes, bg)
		c.put(pos+14, y, 11, status, color(status).Background(bg))
		if wide {
			c.put(pos+26, y, 11, expiry, muted.Background(bg))
		}
	}
	chosen := &state.items[state.cursor]
	y := 3 + height
	c.rule(2, y, c.w-4, border)
	if height < len(state.items) {
		note := fmt.Sprintf(" %d–%d of %d ", start+1, start+height, len(state.items))
		c.put(c.w-width(note)-3, y, width(note), note, muted)
	}
	t := chosen.job.Target
	target := m.label(t)
	if chosen.job.Targeted() {
		target = countLabel(len(chosen.job.Addresses), "target") + "  ·  " + target
	} else if chosen.job.Action == tf.Replace {
		target = "Full workspace  ·  " + target
	}
	if t.ServerName != "" && t.ServerName != t.Workspace {
		target += " → " + t.ServerName
	}
	run := m.snap.Run(chosen.id)
	ready := m.ready(chosen)
	targetW := c.w - 6
	if ready && !wide {
		expiry := "Expires in " + run.Expires.Sub(m.now).Round(time.Second).String()
		targetW -= width(expiry) + 2
		c.put(c.w-width(expiry)-3, y+1, width(expiry), expiry, muted)
	}
	c.put(3, y+1, targetW, tail(target, targetW), bright)
	c.put(3, y+2, 10, "State", muted)
	c.put(13, y+2, c.w-16, tail(t.Backend+" · "+location(t), c.w-16), base)
	input := t.VarFile
	if input == "" {
		input = "No workspace file"
	}
	c.put(3, y+3, 10, "Inputs", muted)
	c.put(13, y+3, c.w-16, tail(input, c.w-16), base)
	switch {
	case chosen.skip != "":
		c.put(3, y+4, c.w-6, chosen.skip, red)
	case ready:
		if warning := m.inputWarning(run); warning != "" {
			c.put(3, y+4, c.w-6, warning, amber.Bold(true))
		} else {
			c.put(3, y+4, 10, "This plan", muted)
			c.changes(13, y+4, c.w-16, planImpact(run.Counts), ocean)
		}
	case run != nil && run.Status == core.Pending:
		c.put(3, y+4, c.w-6, "Plan unavailable · plan again", red)
	case chosen.result != "":
		c.put(3, y+4, c.w-6, chosen.result, color(chosen.final))
	case run != nil:
		c.put(3, y+4, c.w-6, run.Result, color(string(run.Status)))
	case chosen.id > 0:
		c.put(3, y+4, c.w-6, "Check history in Runs · "+m.keybindings[runs].Label("4")+" ALL", muted)
	}
	switch {
	case stale:
		c.put(3, y+5, c.w-6, staleSelection, red.Bold(true))
	case len(choices) != 0:
		summary := planImpact(total)
		if risks != "" {
			summary = risks
		}
		c.put(3, y+5, c.w-6, fmt.Sprintf("Selection (%d)  %s", len(choices), summary), st.Bold(true))
	case ready && !chosen.seen:
		c.put(3, y+5, c.w-6, "Inspect each plan before including it", muted)
	case m.snap.Retries[chosen.id] != 0:
		c.put(3, y+5, c.w-6, "Latest "+m.retryLabel(chosen.id), sky)
	}
	if p.error != "" {
		c.put(1, c.h-1, c.w-2, p.error, red)
		return
	}
	var keys []string
	if ready {
		label := "Inspect"
		if c.w < 64 {
			label = "View"
		}
		keys = append(keys, "Enter", label)
	}
	if chosen.included || chosen.seen && ready {
		keys = append(keys, "Space", chosen.toggleLabel())
	}
	if len(choices) > 0 && !stale {
		label := "Review selection"
		if c.w < 90 {
			label = "Review"
		}
		keys = append(keys, "Tab", label)
	}
	for i := range state.items {
		if i != state.cursor && m.ready(&state.items[i]) {
			keys = append(keys, "[ ]", "Pending")
			break
		}
	}
	if retry := m.pendingRetry(chosen.id); retry != nil {
		keys = append(keys, ">", fmt.Sprintf("Inspect #%d", retry.ID))
	}
	if ready && canPickPlan(run) {
		keys = append(keys, "b", "Targets")
	}
	if m.reviewGraphRun() != nil {
		keys = append(keys, "Ctrl+G", "Graph")
	}
	c.keys(c.w-7, c.h-1, 6, "?", "Help")
	c.keys(1, c.h-1, c.w-10, append(keys, "Esc", "Close")...)
}

func (m *model) drawApproval(c canvas, p *dialog, st tcell.Style, total tf.Counts) {
	type line struct {
		text, target string
	}
	var overview, details []line
	var warning string
	for _, item := range p.review.items {
		if !item.included {
			continue
		}
		t := item.job.Target
		run := m.snap.Run(item.id)
		target := fmt.Sprintf("#%d  %s", item.id, m.label(t))
		impact := planImpact(run.Counts)
		note := m.inputWarning(run)
		if note != "" {
			if warning == "" {
				warning = fmt.Sprintf("#%d · %s", item.id, note)
			}
			impact = "! " + impact
		}
		overview = append(overview, line{text: target + "   " + impact})
		add := func(text string) {
			for _, part := range wrapText(text, c.w-6, true) {
				details = append(details, line{part, target})
			}
		}
		add(target + "  ·  " + t.Backend + "  ·  " + planImpact(run.Counts))
		if note != "" {
			add("Warning · " + note)
		}
		if t.ServerName != "" && t.ServerName != t.Workspace {
			add("Server  " + t.ServerName)
		}
		add(t.Root)
		if t.VarFile != "" {
			add("Inputs  " + t.VarFile)
		}
		add("State   " + location(t))
		if item.job.Targeted() {
			add(fmt.Sprintf("Target addresses (%d)", len(item.job.Addresses)))
		} else if item.job.Action == tf.Replace {
			add(fmt.Sprintf("Forced replacements (%d)", len(item.job.Addresses)))
		}
		for _, address := range item.job.Addresses {
			add(address)
		}
	}
	count := len(overview)
	lines := append(overview, details...)
	c = c.reviewFrame(len(lines) + 10)
	action := p.review.items[0].job.Action
	title := "Confirm apply  /  " + string(action)
	if action == tf.Replace {
		title += " · Full workspace"
		if warning == "" {
			warning = "Applies all changes in the reviewed plan"
		}
	}
	c.box(0, 1, c.w, c.h-2, title, st)
	c.put(3, 2, c.w-6, warning, amber.Bold(true))
	c.put(3, 3, c.w-6, fmt.Sprintf("%d selected   ·   %s", count, planImpact(total)), st.Bold(true))
	c.rule(3, 4, c.w-6, border)
	p.page = c.h - 10
	p.limit = max(0, len(lines)-p.page)
	p.offset = min(p.limit, p.offset)
	if current := lines[p.offset]; current.target != "" && !strings.HasPrefix(current.text, "#") {
		c.put(3, 4, c.w-6, " "+current.target+" ", sky.Bold(true))
	}
	for i, line := range lines[p.offset:] {
		if i >= p.page {
			break
		}
		style := muted
		switch {
		case strings.HasPrefix(line.text, "Warning"):
			style = amber
		case strings.HasPrefix(line.text, "#"):
			style = bright
		}
		c.put(3, i+5, c.w-6, line.text, style)
	}
	if p.limit > 0 {
		c.put(3, c.h-2, 24, fmt.Sprintf(" %d–%d of %d ", p.offset+1, p.offset+p.page, len(lines)), muted)
	}
	btn := fmt.Sprintf("› [ Apply %d ]", count)
	if total.RemovesBindings() {
		c.put(3, c.h-4, c.w-width(btn)-7, selectedRisks(total), red.Bold(true))
	}
	c.put(c.w-width(btn)-3, c.h-4, width(btn), btn, st.Bold(true).Reverse(true))
	keys := []string{"Enter", "Apply selected", "Esc", "Back"}
	if p.limit > 0 {
		keys = append(keys, "↑↓", "Scroll")
	}
	c.keys(1, c.h-1, c.w-2, append(keys, "Tab", "Return")...)
}

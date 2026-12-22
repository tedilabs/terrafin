package tui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/tedilabs/terrafin/internal/core"
	d "github.com/tedilabs/terrafin/internal/daemon"
	tf "github.com/tedilabs/terrafin/internal/terraform"
	"github.com/tedilabs/terrafin/internal/tui/key"
)

type targetChoice struct {
	address, status string
}

// Explicit marks survive a filter change. An empty set must never turn a
// targeted operation into an unscoped plan or destruction.
type targetPicker struct {
	listControls
	target           tf.Target
	state, plan      int
	revision         uint64
	choices, visible []targetChoice
	keys             instanceKeys
	marked           map[string]bool
	previous         map[string]string
}

func (m *model) stateTargets() {
	if m.state.stale {
		m.notice("State changed · " + m.keybindings[stateView].Label("s") + " to reload")
		return
	}
	p := &targetPicker{target: m.state.target, state: m.state.run, marked: make(map[string]bool, len(m.marked))}
	if len(m.marked) > 0 {
		selected := m.markedRows(m.listRows(false), m.rowScratch)
		defer m.releaseRows(selected)
		if len(selected) == 0 {
			m.notice("Selection changed · Esc to clear and select again")
			return
		}
		for _, r := range selected {
			p.marked[r.id] = true
		}
	}
	p.filter, p.cursor = m.filter, m.cursor[stateView]
	p.choices = make([]targetChoice, len(m.state.resources))
	for i, res := range m.state.resources {
		p.choices[i] = targetChoice{res.Address, stateStatus(res)}
	}
	m.openTargets(p)
}

func canPickPlan(r *core.Run) bool {
	return r != nil && r.Open() && r.Status == core.Pending && !r.Commit && (r.Job.Action == tf.Plan || r.Job.Action == tf.Destroy)
}

func (m *model) planTargets(r *core.Run) {
	if !canPickPlan(r) || !r.Expires.After(m.now) {
		m.notice("Choose a pending plan or destroy plan")
		return
	}
	if m.needsLoad(r) {
		m.openRecorded(r, func() { m.planTargets(r) })
		return
	}
	p := &targetPicker{target: r.Job.Target, plan: r.ID, revision: r.Revision, marked: map[string]bool{}}
	wait := m.progress("Reading planned changes")
	// Reading the value-free projection never counts as inspecting a plan.
	m.send(d.Request{Op: d.RunGraph, Run: r.ID}, func(out d.Response, err error) {
		if m.dialog != wait {
			return
		}
		m.dialog = wait.parent
		if err != nil {
			m.message("Cannot read planned changes", err.Error())
			return
		}
		if !m.validTargets(p) {
			m.message("Plan changed", "Reload workspaces and select a pending plan.")
			return
		}
		p.choices = make([]targetChoice, 0, len(out.RunGraph.Changes))
		seen := make(map[string]bool, len(out.RunGraph.Changes))
		p.previous = map[string]string{}
		for _, change := range out.RunGraph.Changes {
			if change.Address != "" && !seen[change.Address] {
				seen[change.Address] = true
				old := change.PreviousAddress
				if old == "" && r.Job.Action == tf.Destroy {
					old = r.Job.MovedFrom[change.Address]
				}
				if old != "" && old != change.Address {
					p.previous[change.Address] = old
				}
				p.choices = append(p.choices, targetChoice{change.Address, change.Action})
			}
		}
		m.openTargets(p)
	})
}

func (m *model) validTargets(p *targetPicker) bool {
	if !slices.Contains(m.snap.Workspaces[p.target.Root], p.target) {
		return false
	}
	if p.plan == 0 {
		return !m.state.stale && m.state.run == p.state && m.state.target == p.target
	}
	r := m.snap.Run(p.plan)
	return canPickPlan(r) && r.Revision == p.revision && r.Expires.After(m.now) && r.Job.Target == p.target
}

func (m *model) openTargets(p *targetPicker) {
	if len(p.choices) == 0 {
		m.message("No resource addresses", "Open State for existing instances or press "+m.keybindings[runs].Label("b")+" on a pending plan with resource changes.")
		return
	}
	p.refilter()
	m.dialog = &dialog{targets: p, parent: m.dialog}
}

func (p *targetPicker) refilter() {
	p.visible = slices.Grow(p.visible[:0], len(p.choices))
	p.keys = instanceKeys{}
	query := strings.ToLower(p.filter)
	for _, choice := range p.choices {
		previous := p.previous[choice.address]
		if query == "" || strings.Contains(strings.ToLower(choice.address), query) || strings.Contains(changeLabel(choice.status), query) ||
			previous != "" && strings.Contains("move from "+strings.ToLower(previous), query) {
			p.visible = append(p.visible, choice)
			p.keys.add(choice.address)
		}
	}
	p.move(0)
}

func (p *targetPicker) hidden() int {
	if p.filter == "" || len(p.marked) == 0 {
		return 0
	}
	hidden := len(p.marked)
	for _, v := range p.visible {
		if p.marked[v.address] {
			hidden--
		}
	}
	return hidden
}

// Separate off-screen marks in the confirmation without changing job order.
// The change belongs to the source plan, not to the requested operation.
func (p *targetPicker) selection() (hidden, visible []string) {
	shown := make(map[string]bool, len(p.marked))
	for _, v := range p.visible {
		if p.marked[v.address] {
			shown[v.address] = true
		}
	}
	for _, v := range p.choices {
		if !p.marked[v.address] {
			continue
		}
		origin := "From State"
		if p.plan != 0 {
			origin = fmt.Sprintf("From plan #%d · %s", p.plan, changeLabel(v.status))
		}
		entry := origin + "\n    " + v.address
		if old := p.previous[v.address]; old != "" {
			entry += "\n    From  " + old
		}
		if shown[v.address] {
			visible = append(visible, entry)
		} else {
			hidden = append(hidden, "Hidden by filter · "+entry)
		}
	}
	return hidden, visible
}

func (p *targetPicker) backLabel() string {
	if p.edit != nil {
		return "Cancel"
	}
	if p.filter != "" {
		return "Clear filter"
	}
	return "Back"
}

func (p *targetPicker) index() int {
	return max(0, slices.IndexFunc(p.visible, func(v targetChoice) bool { return v.address == p.cursor }))
}

func (p *targetPicker) move(delta int) {
	if len(p.visible) == 0 {
		p.cursor = ""
		return
	}
	p.cursor = p.visible[max(0, min(len(p.visible)-1, p.index()+delta))].address
}

func (m *model) targetKey(e *tcell.EventKey) {
	panel := m.dialog
	p := panel.targets
	panel.error = ""
	if p.edit != nil {
		p.editFilter(e)
		p.refilter()
		return
	}
	if m.helpKey(e) {
		return
	}
	k, ch := e.Key(), e.Rune()
	switch {
	case k == tcell.KeyEsc && p.filter != "":
		p.filter = ""
		p.refilter()
	case k == tcell.KeyEsc || key.Quit(e):
		m.closeDialog()
	case m.w < 48 || m.h-1 < panel.minHeight(m.w):
		return
	case k == tcell.KeyEnter && p.cursor != "":
		if old := p.previous[p.cursor]; old != "" {
			m.message("Moved instance", "From  "+old+"\nTo    "+p.cursor+"\n\nTerraform needs both addresses for a targeted plan.")
		} else {
			m.message("Resource address", p.cursor)
		}
	case k == tcell.KeyRune && ch == '/':
		p.startFilter()
	case k == tcell.KeyRune && ch == '0':
		clear(p.marked)
	case k == tcell.KeyCtrlA:
		for _, v := range p.visible {
			p.marked[v.address] = true
		}
	case k == tcell.KeyRune && ch == ' ' && p.cursor != "":
		if p.marked[p.cursor] {
			delete(p.marked, p.cursor)
		} else {
			p.marked[p.cursor] = true
		}
	case k == tcell.KeyRune && (ch == 'p' || ch == 'a' || ch == 'd'):
		if len(p.marked) == 0 {
			panel.error = "Select at least one address with " + m.bindings().Label("Space")
			return
		}
		if !m.validTargets(p) {
			panel.error = "Source changed · reopen Targets"
			return
		}
		job := tf.Job{Target: p.target, Action: actions[string(ch)], Addresses: make([]string, 0, len(p.marked))}
		for addr := range p.marked {
			job.Addresses = append(job.Addresses, addr)
			if old := p.previous[addr]; old != "" {
				job.Addresses = append(job.Addresses, old)
				if job.Action == tf.Destroy {
					if job.MovedFrom == nil {
						job.MovedFrom = map[string]string{}
					}
					job.MovedFrom[addr] = old
				}
			}
		}
		slices.Sort(job.Addresses)
		job.Addresses = slices.Compact(job.Addresses)
		m.plan([]tf.Job{job}, ch != 'p', false)
	default:
		p.move(key.Motion(e, p.page))
	}
}

func (m *model) drawTargets(c canvas, panel *dialog) {
	p := panel.targets
	source := "State"
	if p.plan != 0 {
		source = fmt.Sprintf("Plan #%d", p.plan)
	}
	title := "Targets  /  " + source + "  ·  "
	c.pane(0, 1, c.w, c.h-2, title+m.targetLabel(p.target, c.w-6-width(title)), true)
	counts := fmt.Sprintf("%d selected", len(p.marked))
	if hidden := p.hidden(); hidden > 0 {
		counts += fmt.Sprintf(" · %d hidden", hidden)
	}
	counts += fmt.Sprintf("  /  %d visible", len(p.visible))
	x := c.put(3, 2, c.w-6, counts, teal.Bold(true))
	if p.filter != "" {
		c.put(x+2, 2, c.w-x-5, "/"+p.filter, sky)
	}
	c.put(3, 3, c.w-6, "     RESOURCE ADDRESS", muted.Bold(true))
	column := c.w - 14
	label := "STATUS"
	if p.plan != 0 {
		label = "CHANGE"
	}
	c.put(column, 3, 11, label, muted.Bold(true))
	var preview []string
	if width(p.cursor) > column-9 {
		preview = wrap(p.cursor, c.w-6)
		if len(preview) > min(c.h-12, 4) {
			preview = nil
		}
	}
	p.page = c.h - 9 - len(preview)
	start := window(p.index(), len(p.visible), p.page)
	if len(p.visible) == 0 {
		c.put(3, 5, c.w-6, "No matches · Esc clears the filter", muted)
	}
	for i, v := range p.visible[start:min(len(p.visible), start+p.page)] {
		y, bg := 4+i, ocean
		if v.address == p.cursor {
			bg = c.selectedRow(1, y, c.w-2, true)
		}
		marker, style := "[ ]", muted
		if p.marked[v.address] {
			marker, style = "[x]", teal.Bold(true)
		}
		c.put(4, y, 3, marker, style.Background(bg))
		x := 8
		if p.previous[v.address] != "" {
			x = c.put(x, y, 2, "→ ", sky.Background(bg))
		}
		c.put(x, y, column-x-1, p.keys.label(v.address, column-x-1), bright.Background(bg))
		text, style := v.status, color(v.status)
		if p.plan != 0 {
			text, style = changeLabel(v.status), graphStyle(v.status)
		}
		c.put(column, y, 11, text, style.Background(bg))
	}
	c.rule(2, c.h-5-len(preview), c.w-4, border)
	for i, line := range preview {
		c.put(3, c.h-4-len(preview)+i, c.w-6, line, bright)
	}
	if old := p.previous[p.cursor]; old != "" {
		c.put(3, c.h-4, c.w-6, "Move from  "+tail(old, c.w-17), sky)
	} else if p.cursor == "" {
		c.keys(3, c.h-4, c.w-6, "0", "Clear all", "Esc", "Clear filter")
	} else {
		c.keys(3, c.h-4, c.w-6, "Enter", "Address", "0", "Clear all", "Ctrl+A", "Add visible")
	}
	hint := "Terraform may add dependencies. Review the entire plan."
	if p.previous[p.cursor] != "" {
		hint = "Enter shows both addresses. Both will be targeted."
	} else if p.plan != 0 {
		hint = "Plans use current inputs. The original stays in Runs."
	}
	issue := panel.error
	if !m.validTargets(p) {
		issue = "Source changed · reopen Targets"
	}
	if issue != "" {
		c.put(3, c.h-3, c.w-6, issue, red)
	} else {
		c.put(3, c.h-3, c.w-6, hint, muted)
	}
	if !p.overlayFooter(c, teal) {
		mark := "Mark"
		if p.marked[p.cursor] {
			mark = "Unmark"
		}
		c.keys(1, c.h-1, c.w-10, "Space", mark, "/", "Filter", "p", "Plan", "a", "Review", "d", "Destroy", "Esc", p.backLabel())
	}
}

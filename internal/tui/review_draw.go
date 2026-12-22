package tui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/tedilabs/terrafin/internal/core"
	tf "github.com/tedilabs/terrafin/internal/terraform"
)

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
	canReview := len(choices) > 0 && !stale
	if canReview {
		title += "  ·  " + planImpact(total)
	}
	if width(title) > c.w-6 {
		title = fmt.Sprintf("%s · %d included of %d", p.title, len(choices), len(state.items))
	}
	c = c.reviewFrame(len(state.items) + 11)
	c.box(0, 1, c.w, c.h-2, title, st)
	wide := c.w >= 76
	p.page = c.h - 11
	chosen := m.drawReviewTable(c, state, p.page, wide)
	y := 3 + p.page
	m.drawReviewDetails(c, y, chosen, wide)
	switch {
	case stale:
		c.put(3, y+5, c.w-6, staleSelection, red.Bold(true))
	case len(choices) != 0:
		summary := risks
		if summary == "" {
			summary = planImpact(total)
		}
		c.put(3, y+5, c.w-6, fmt.Sprintf("Selection (%d)  %s", len(choices), summary), st.Bold(true))
	case chosen.ready && !chosen.seen:
		c.put(3, y+5, c.w-6, "Inspect each plan before including it", muted)
	case m.snap.Retries[chosen.id] != 0:
		c.put(3, y+5, c.w-6, "Latest "+m.retryLabel(chosen.id), sky)
	}
	if p.error != "" {
		c.put(1, c.h-1, c.w-2, p.error, red)
		return
	}
	m.drawReviewKeys(c, state, chosen, canReview)
}

func (m *model) drawReviewTable(c canvas, state *comparison, height int, wide bool) reviewRow {
	inputs := 0
	if c.w >= 100 {
		inputs = min(25, c.w/5)
	}
	labelW := c.w - 40 - inputs
	if wide {
		labelW -= 14
	}
	x := 3
	column := func(title string, size int) int {
		left := x
		c.put(left, 2, size-1, title, muted.Bold(true))
		x += size
		return left
	}
	planX := column("PLAN", 9)
	targetX := column("TARGET", labelW)
	inputX := column("INPUTS", inputs)
	changesX := column("CHANGES", 14)
	statusX := column("STATUS", 12)
	expiryX := 0
	if wide {
		expiryX = column("EXPIRES", 12)
	}

	start := window(state.cursor, len(state.items), height)
	sameRoot := !slices.ContainsFunc(state.items, func(item reviewItem) bool {
		return item.job.Target.Root != state.items[0].job.Target.Root
	})
	var chosen reviewRow
	for i := start; i < min(len(state.items), start+height); i++ {
		r := m.reviewRow(&state.items[i])
		y := 3 + i - start
		bg := ocean
		if i == state.cursor {
			chosen = r
			bg = selected
			c.fill(1, y, c.w-2, base.Background(bg))
			c.put(1, y, 1, "›", teal.Background(bg))
		}
		c.put(planX, y, 9, r.plan, base.Background(bg))
		t := r.job.Target
		label := m.targetLabel(t, labelW-1)
		if sameRoot && t.Workspace != "" && width(m.label(t)) >= labelW {
			label = compactWorkspace(t.Workspace, labelW-1)
		}
		c.put(targetX, y, labelW-1, label, bright.Background(bg))
		if inputs > 0 {
			file := r.job.Target.VarFile
			if file == "" {
				file = "—"
			}
			c.put(inputX, y, inputs-1, tail(file, inputs-1), muted.Background(bg))
		}
		c.changes(changesX, y, 13, r.changes, bg)
		c.put(statusX, y, 11, r.status, color(r.status).Background(bg))
		if wide {
			c.put(expiryX, y, 11, r.expiry, muted.Background(bg))
		}
	}
	y := 3 + height
	c.rule(2, y, c.w-4, border)
	if height < len(state.items) {
		note := fmt.Sprintf(" %d–%d of %d ", start+1, start+height, len(state.items))
		c.put(c.w-width(note)-3, y, width(note), note, muted)
	}
	return chosen
}

type reviewRow struct {
	*reviewItem
	run                           *core.Run
	ready                         bool
	plan, changes, status, expiry string
}

func (m *model) reviewRow(item *reviewItem) reviewRow {
	run, ready := m.reviewRun(item)
	r := reviewRow{reviewItem: item, run: run, ready: ready, changes: "—", expiry: "—"}
	mark := "   "
	if item.included {
		mark = "[x]"
	} else if ready {
		mark = "[ ]"
	}
	id := "—"
	if item.id > 0 {
		id = fmt.Sprintf("#%d", item.id)
	}
	r.plan = mark + " " + id
	switch {
	case run != nil:
		r.status = run.DisplayStatus()
	case item.id > 0:
		r.status = item.final
		if r.status == "" {
			r.status = "unavailable"
		}
	case item.skip != "":
		r.status = "blocked"
	default:
		r.status = "queued"
	}
	if run == nil || run.Status != core.Pending {
		return r
	}
	r.changes = planImpact(run.Counts)
	switch {
	case ready:
		r.expiry = run.Expires.Sub(m.now).Round(time.Second).String()
		if item.seen {
			r.status = "inspected"
		}
	case !run.Expires.After(m.now):
		r.status = "expired"
	default:
		r.status = "changed"
	}
	return r
}

func (m *model) drawReviewDetails(c canvas, y int, chosen reviewRow, wide bool) {
	t := chosen.job.Target
	prefix := ""
	if chosen.job.Targeted() {
		prefix = countLabel(len(chosen.job.Addresses), "target") + "  ·  "
	} else if chosen.job.Action == tf.Replace {
		prefix = "Full workspace  ·  "
	}
	targetW := c.w - 6
	if chosen.ready && !wide {
		expiry := "Expires in " + chosen.expiry
		targetW -= width(expiry) + 2
		c.put(c.w-width(expiry)-3, y+1, width(expiry), expiry, muted)
	}
	targetW -= width(prefix)
	label := m.targetLabel(t, targetW)
	if t.ServerName != "" && t.ServerName != t.Workspace {
		if width(label+" → "+t.ServerName) <= targetW {
			label += " → " + t.ServerName
		} else {
			label = compactWorkspace(t.ServerName, targetW)
		}
	}
	c.put(3, y+1, targetW+width(prefix), prefix+label, bright)
	c.put(3, y+2, 10, "State", muted)
	c.put(13, y+2, c.w-16, tail(t.Backend+" · "+location(t), c.w-16), base)
	input := t.VarFile
	if input == "" {
		input = "No workspace file"
	}
	c.put(3, y+3, 10, "Inputs", muted)
	c.put(13, y+3, c.w-16, tail(input, c.w-16), base)
	run := chosen.run
	switch {
	case chosen.skip != "":
		c.put(3, y+4, c.w-6, chosen.skip, red)
	case chosen.ready:
		if warning := m.inputWarning(run); warning != "" {
			c.put(3, y+4, c.w-6, warning, amber.Bold(true))
		} else {
			c.put(3, y+4, 10, "This plan", muted)
			c.changes(13, y+4, c.w-16, chosen.changes, ocean)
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
}

func (m *model) drawReviewKeys(c canvas, state *comparison, chosen reviewRow, canReview bool) {
	var keys []string
	if chosen.run != nil && chosen.run.Status == core.Failed {
		keys = append(keys, "o", "Diagnose")
	}
	if chosen.ready {
		label := "Inspect"
		if c.w < 64 {
			label = "View"
		}
		keys = append(keys, "Enter", label)
	}
	if chosen.included || chosen.seen && chosen.ready {
		keys = append(keys, "Space", chosen.toggleLabel())
	}
	if canReview {
		label := "Review selection"
		if c.w < 90 {
			label = "Review"
		}
		keys = append(keys, "Tab", label)
	}
	if m.nextPending(state, 1) >= 0 {
		keys = append(keys, "[ ]", "Pending")
	}
	if retry := m.pendingRetry(chosen.id); retry != nil {
		keys = append(keys, ">", fmt.Sprintf("Inspect #%d", retry.ID))
	}
	if chosen.ready && canPickPlan(chosen.run) {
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
	count := 0
	var warning string
	for _, item := range p.review.items {
		if !item.included {
			continue
		}
		t := item.job.Target
		run := m.snap.Run(item.id)
		id := fmt.Sprintf("#%d  ", item.id)
		target := id + m.label(t)
		impact := planImpact(run.Counts)
		note := m.inputWarning(run)
		if note != "" {
			if warning == "" {
				warning = fmt.Sprintf("#%d · %s", item.id, note)
			}
			impact = "! " + impact
		}
		room := c.w - 6 - width(id) - width(impact) - 3
		if room >= 10 {
			overview = append(overview, line{text: id + m.targetLabel(t, room) + "   " + impact})
		} else {
			overview = append(overview, line{text: id + m.targetLabel(t, c.w-6-width(id))})
			for _, part := range wrapText(impact, c.w-6, true) {
				overview = append(overview, line{text: part})
			}
		}
		count++
		context := id + m.targetLabel(t, c.w-8-width(id))
		add := func(text string) {
			for _, part := range wrapText(text, c.w-6, true) {
				details = append(details, line{part, context})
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

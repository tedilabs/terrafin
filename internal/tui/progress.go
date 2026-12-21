package tui

import (
	"slices"
	"strings"
	"time"

	"github.com/tedilabs/terrafin/internal/core"
	tf "github.com/tedilabs/terrafin/internal/terraform"
)

// Events describe individual instances. Edges are block references and must
// never be expanded to imply an execution order between for_each instances.
type resourceStep struct {
	address, block, action, phase     string
	fields                            []string
	started, ended                    time.Time
	running, failed, created, deleted bool
	complete                          int
}

func (s *resourceStep) observe(e tf.ResourceEvent, at time.Time) {
	switch e.Kind {
	case "planned_change":
		if s.action == "" || s.action == "drift" {
			s.action = e.Action
		}
	case "resource_drift":
		if s.action == "" {
			s.action = "drift"
		}
	case "refresh_start", "apply_start", "apply_progress":
		if s.started.IsZero() {
			s.started = at
		}
		s.running, s.phase = true, e.Action
		if e.Kind == "refresh_start" {
			s.phase = "refresh"
		} else if s.action == "" {
			s.action = e.Action
		}
	case "refresh_complete", "apply_complete", "apply_errored":
		s.running, s.ended = false, at
		switch e.Kind {
		case "apply_errored":
			s.failed = true
		case "apply_complete":
			if s.action == "" {
				s.action = e.Action
			}
			s.complete++
			s.created = s.created || e.Action == "create"
			s.deleted = s.deleted || e.Action == "delete"
		}
	}
}

func (s *resourceStep) replacement() bool {
	return s.action == "replace" || s.action == "delete/create" || s.action == "create/delete"
}

func (s *resourceStep) state(r *core.Run) string {
	switch {
	case s.failed:
		return "failed"
	case s.running:
		if !r.Status.Active() {
			return "stopped"
		}
		return "running"
	case r.Action != tf.Apply:
		if s.action != "" && s.action != "drift" {
			return "planned"
		}
		return "checked"
	case s.replacement():
		if s.created && s.deleted || s.complete >= 2 && !s.created && !s.deleted {
			return "done"
		}
	case s.complete > 0:
		return "done"
	case r.Status == core.Succeeded && (s.action == "move" || s.action == "import" || s.action == "forget" || s.action == "remove"):
		return "recorded"
	}
	if !r.Status.Active() {
		if s.complete > 0 {
			return "partial"
		}
		return "unconfirmed"
	}
	return "waiting"
}

// Older logs contain only the label and address. Keep spaces inside index
// keys and never use a diagnostic as a source of resource events.
func legacyResource(line string) tf.ResourceEvent {
	label, address, ok := strings.Cut(line, "  ")
	if ok && strings.Contains(address, ".") {
		switch label {
		case "create", "update", "delete", "replace", "read", "move", "import", "remove", "forget":
			return tf.ResourceEvent{Kind: "planned_change", Address: address, Action: label}
		case "apply start", "apply complete", "apply errored", "refresh start", "refresh complete", "resource drift":
			return tf.ResourceEvent{Kind: strings.ReplaceAll(label, " ", "_"), Address: address}
		}
	}
	return tf.ResourceEvent{}
}

type progressView struct {
	id               int
	status           core.Status
	steps            map[string]*resourceStep
	sequence         int64
	edges            []tf.GraphEdge
	preview          tf.Graph
	loading          uint64
	requested, ready bool
	notice           string

	rows                []progressRow
	in, out             map[string][]string
	dirty               bool
	cursor, filter      string
	edit                *input
	follow, info        bool
	scroll, limit, page int
}

func (p *progressView) step(addr string) *resourceStep {
	s := p.steps[addr]
	if s == nil {
		s = &resourceStep{address: addr, block: tf.BlockAddress(addr)}
		p.steps[addr] = s
	}
	return s
}

func (p *progressView) observe(events []core.Event) {
	for _, e := range events {
		if e.Run != p.id || e.Sequence <= p.sequence {
			continue
		}
		p.sequence = e.Sequence
		var update tf.ResourceEvent
		if e.Resource != nil {
			update = *e.Resource
		} else {
			update = legacyResource(e.Line)
		}
		if update.Address != "" {
			p.step(update.Address).observe(update, e.Time)
			p.dirty = true
		}
	}
}

func (p *progressView) manifest(g tf.RunGraph) {
	p.edges = g.Edges
	for _, change := range g.Changes {
		s := p.step(change.Address)
		s.action, s.fields = change.Action, change.Fields
	}
	p.ready, p.dirty = true, true
}

type progressRow struct {
	step        *resourceStep
	state, rail string
}

// The active preview lists unobserved declarations separately. Once a block
// produces an instance, replace its placeholder instead of counting both.
func (p *progressView) layout(r *core.Run) {
	if !p.dirty {
		return
	}
	p.dirty = false
	p.rows = nil
	blocks := map[string][]progressRow{}
	needle := strings.ToLower(p.filter)
	add := func(s *resourceStep, state string) {
		if needle != "" && !strings.Contains(strings.ToLower(s.address+" "+state+" "+s.action+" "+strings.Join(s.fields, " ")), needle) {
			return
		}
		blocks[s.block] = append(blocks[s.block], progressRow{step: s, state: state})
	}
	seen := map[string]bool{}
	for _, s := range p.steps {
		add(s, s.state(r))
		seen[s.block] = true
	}
	for _, n := range p.preview.Nodes {
		if !seen[n.ID] {
			add(&resourceStep{address: n.ID, block: n.ID}, "unseen")
		}
	}
	p.in, p.out = map[string][]string{}, map[string][]string{}
	edges := p.edges
	if len(p.preview.Nodes) > 0 {
		edges = p.preview.Edges
	}
	for _, e := range edges {
		p.in[e.To] = append(p.in[e.To], e.From)
		p.out[e.From] = append(p.out[e.From], e.To)
	}
	p.connect(blocks)
	if p.follow && !p.info {
		for _, state := range []string{"failed", "running", "partial", "waiting"} {
			for _, row := range p.rows {
				if row.state == state {
					p.cursor = row.step.address
					return
				}
			}
		}
	}
	if p.index() < 0 {
		p.move(0)
	}
}

func (p *progressView) index() int {
	return slices.IndexFunc(p.rows, func(row progressRow) bool { return row.step.address == p.cursor })
}

func (p *progressView) move(delta int) {
	p.scroll = 0
	if len(p.rows) == 0 {
		p.cursor = ""
		return
	}
	i := min(len(p.rows)-1, max(0, max(0, p.index())+delta))
	p.cursor = p.rows[i].step.address
}

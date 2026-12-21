package tui

import (
	"slices"
	"strconv"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/tedilabs/terrafin/internal/core"
	tf "github.com/tedilabs/terrafin/internal/terraform"
)

type graphPosition struct {
	center, cursor string
	list           bool
}

type graphPage struct {
	graphPosition
	title, problem, notice string
	fallback               string
	nodes                  map[string]tf.GraphNode
	labels                 map[string]string
	all, near              []string
	in, out                map[string][]string
	evidence               map[[2]string][]string
	trail                  []graphPosition
	filter                 string
	edit                   *input
	wasList                bool
	info                   bool
	scroll, limit, page    int
}

func newGraphPage(data tf.Graph, seed string) *graphPage {
	p := &graphPage{
		notice: data.Notice, nodes: map[string]tf.GraphNode{}, labels: map[string]string{},
		in: map[string][]string{}, out: map[string][]string{}, evidence: map[[2]string][]string{},
	}
	for _, n := range data.Nodes {
		kind, short := graphLabel(n)
		if n.Kind == "" {
			n.Kind = kind
		}
		p.labels[n.ID] = short
		p.nodes[n.ID] = n
		p.all = append(p.all, n.ID)
	}
	for _, e := range data.Edges {
		pair := [2]string{e.From, e.To}
		if _, seen := p.evidence[pair]; !seen {
			p.in[e.To] = append(p.in[e.To], e.From)
			p.out[e.From] = append(p.out[e.From], e.To)
			p.evidence[pair] = nil
		}
		if e.Detail != "" {
			p.evidence[pair] = append(p.evidence[pair], e.Detail)
		}
	}
	// When there is no explicit starting point, prefer the most connected
	// node so a disconnected resource cannot hide an otherwise useful graph.
	if _, ok := p.nodes[seed]; !ok {
		degree := -1
		for _, id := range p.all {
			if d := len(p.in[id]) + len(p.out[id]); d > degree {
				seed, degree = id, d
			}
		}
	}
	p.focus(seed)
	return p
}

func (p *graphPage) focus(id string) {
	p.center, p.cursor, p.list = id, id, false
	p.near = nil
	if id == "" {
		return
	}
	seen := map[string]bool{id: true}
	for _, neighbor := range p.in[id] {
		if neighbor != id {
			p.near = append(p.near, neighbor)
			seen[neighbor] = true
		}
	}
	p.near = append(p.near, id)
	for _, neighbor := range p.out[id] {
		if !seen[neighbor] {
			p.near = append(p.near, neighbor)
		}
	}
}

func (p *graphPage) rows() []string {
	if !p.list {
		return p.near
	}
	if p.filter == "" {
		return p.all
	}
	needle := strings.ToLower(p.filter)
	var result []string
	for _, id := range p.all {
		node := p.nodes[id]
		if strings.Contains(strings.ToLower(node.Label+" "+p.labels[id]+" "+node.Kind+" "+node.Detail), needle) {
			result = append(result, id)
		}
	}
	return result
}

func (p *graphPage) selectRow(delta int) {
	rows := p.rows()
	if len(rows) == 0 {
		p.cursor = ""
		return
	}
	i := max(0, slices.Index(rows, p.cursor))
	p.cursor = rows[max(0, min(len(rows)-1, i+delta))]
}

func (p *graphPage) enter() {
	if p.cursor == "" {
		return
	}
	if !p.list && p.cursor == p.center {
		p.info = true
		p.scroll = 0
		return
	}
	p.trail = append(p.trail, p.graphPosition)
	p.focus(p.cursor)
}

func (p *graphPage) editFilter(e *tcell.EventKey) {
	switch e.Key() {
	case tcell.KeyEsc, tcell.KeyCtrlC:
		p.filter, p.cursor, p.list = p.edit.previous, p.edit.original, p.wasList
		p.edit = nil
	case tcell.KeyEnter:
		p.edit = nil
	default:
		if p.edit.caret.edit(&p.filter, e) {
			p.selectRow(0)
		}
	}
}

func (m *model) backGraph() {
	g := m.graph
	p := g.page()
	switch {
	case p.list && p.filter != "":
		p.filter = ""
		p.selectRow(0)
	case g.picker != nil && g.kind != "":
		g.picker = nil
		if g.pages[g.kind] == nil {
			m.showGraph(g.kind)
		}
	case len(p.trail) > 0:
		last := len(p.trail) - 1
		pos := p.trail[last]
		p.trail = p.trail[:last]
		p.focus(pos.center)
		p.cursor, p.list = pos.cursor, pos.list
	case p.list && g.picker == nil:
		p.focus(p.center)
	default:
		m.closeGraph()
	}
}

func (m *model) graphKey(e *tcell.EventKey) {
	g := m.graph
	p := g.page()
	k, ch := e.Key(), e.Rune()
	if m.paste && (p.edit == nil || k != tcell.KeyRune) {
		return
	}
	if p.edit != nil {
		p.editFilter(e)
		return
	}
	if k == tcell.KeyCtrlG {
		m.closeGraph()
		return
	}
	quit := k == tcell.KeyCtrlC || k == tcell.KeyRune && ch == 'q'
	if m.help {
		if quit || k == tcell.KeyEsc || ch == '?' {
			m.help = false
		} else if delta := motion(e, m.page); delta != 0 {
			m.move(delta)
		}
		return
	}
	if k == tcell.KeyRune && ch == '?' {
		m.help = true
		m.helpPos = 0
		return
	}
	if p.info {
		if quit || k == tcell.KeyEsc || k == tcell.KeyEnter || ch == 'i' || ch == 'h' {
			p.info = false
			return
		}
		p.scroll = max(0, min(p.limit, p.scroll+motion(e, p.page)))
		return
	}
	if quit {
		m.closeGraph()
		return
	}
	if k == tcell.KeyEsc || k == tcell.KeyLeft || ch == 'h' {
		m.backGraph()
		return
	}
	if delta := motion(e, p.page); delta != 0 {
		p.selectRow(delta)
		return
	}
	if k == tcell.KeyRune && ch == '/' && len(p.all) != 0 {
		p.edit = &input{previous: p.filter, original: p.cursor}
		p.wasList, p.list = p.list, true
		p.selectRow(0)
		return
	}
	if k == tcell.KeyRune && ch == 'i' && p.cursor != "" {
		p.info = true
		p.scroll = 0
		return
	}
	if g.picker != nil {
		if k == tcell.KeyEnter || k == tcell.KeyRight || ch == 'l' {
			if idx, err := strconv.Atoi(p.cursor); err == nil && idx < len(g.options) {
				opt := g.options[idx]
				kind := core.GraphLinks
				if opt.target.Workspace == "" {
					kind = core.GraphModules
				} else if opt.call != "" {
					kind = core.GraphResources
				}
				m.beginGraph(&graphViewer{target: opt.target, kind: kind, call: opt.call})
			}
		}
		return
	}
	switch {
	case k == tcell.KeyTab || k == tcell.KeyBacktab || ch == '[' || ch == ']':
		kinds := g.kinds()
		if len(kinds) == 1 {
			return
		}
		g.rememberNode()
		step := 1
		if k == tcell.KeyBacktab || ch == '[' {
			step = -1
		}
		m.showGraph(kinds[(slices.Index(kinds, g.kind)+step+len(kinds))%len(kinds)])
	case k == tcell.KeyCtrlL || k == tcell.KeyCtrlR:
		g.rememberNode()
		delete(g.pages, g.kind)
		m.showGraph(g.kind)
	case k == tcell.KeyRune && ch == 'w':
		g.rememberNode()
		m.chooseGraphWorkspace()
	case k == tcell.KeyEnter || k == tcell.KeyRight || ch == 'l':
		p.enter()
	case k == tcell.KeyRune && ch == 'v':
		if p.list {
			if p.cursor == "" {
				p.cursor = p.center
			}
			p.focus(p.cursor)
		} else {
			p.list = true
			p.selectRow(0)
		}
	}
}

func (g *graphViewer) rememberNode() {
	p := g.page()
	id := p.cursor
	// A suggested alternative is not a selection. Keep the original call
	// when its configuration contains no matching resources or changes.
	if id == "" || id == p.fallback && !p.list && len(p.trail) == 0 {
		return
	}
	switch g.kind {
	case core.GraphResources, core.GraphPlan:
		g.address, g.call = id, resourceCall(id)
	case core.GraphModules:
		if id == "root" {
			id = ""
		}
		if id != g.call {
			g.call, g.address = id, ""
		}
	}
}

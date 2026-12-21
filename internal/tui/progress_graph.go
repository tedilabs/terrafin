package tui

import (
	"maps"
	"slices"
	"strings"
)

// Order whole blocks together. An edge is a reference between declarations,
// not evidence that one specific instance is holding up another.
func (p *progressView) connect(blocks map[string][]progressRow) {
	pending := map[string]int{}
	var order []string
	for _, b := range slices.Sorted(maps.Keys(blocks)) {
		for _, from := range p.in[b] {
			if len(blocks[from]) > 0 {
				pending[b]++
			}
		}
		if pending[b] == 0 {
			order = append(order, b)
		}
	}
	for i := 0; i < len(order); i++ {
		next := p.out[order[i]]
		slices.Sort(next)
		for _, to := range next {
			pending[to]--
			if pending[to] == 0 && len(blocks[to]) > 0 {
				order = append(order, to)
			}
		}
	}
	// A collapsed or cyclic reference must never hide the affected rows.
	for _, b := range slices.Sorted(maps.Keys(pending)) {
		if pending[b] > 0 {
			order = append(order, b)
		}
	}
	index := map[string]int{}
	for i, b := range order {
		index[b] = i
	}
	// A rail starts at its source and ends at its last visible consumer.
	// Limit the gutter so a large fan-in leaves room for the address.
	var lanes []string
	ends := map[string]int{}
	for i, b := range order {
		for _, to := range p.out[b] {
			if index[to] > i {
				ends[b] = max(ends[b], index[to])
			}
		}
		if ends[b] > i {
			if j := slices.Index(lanes, ""); j >= 0 {
				lanes[j] = b
			} else if len(lanes) < 6 {
				lanes = append(lanes, b)
			}
		}
		rows := blocks[b]
		slices.SortFunc(rows, func(a, b progressRow) int { return strings.Compare(a.step.address, b.step.address) })
		for n, row := range rows {
			var rail strings.Builder
			cross := false
			for j, from := range lanes {
				glyph := " "
				switch {
				case from == b || from != "" && slices.Contains(p.in[b], from):
					glyph = "├"
					if from == b && n == 0 {
						glyph = "╭"
						if cross {
							glyph = "┬"
						}
					} else if ends[from] == i && n == len(rows)-1 {
						glyph, lanes[j] = "╰", ""
						if cross {
							glyph = "┴"
						}
					} else if cross {
						glyph = "┼"
					}
					cross = true
				case from != "" && cross:
					glyph = "┼"
				case from != "":
					glyph = "│"
				case cross:
					glyph = "─"
				}
				rail.WriteString(glyph)
				if cross {
					rail.WriteString("─")
				} else {
					rail.WriteString(" ")
				}
			}
			row.rail = rail.String()
			p.rows = append(p.rows, row)
		}
	}
}

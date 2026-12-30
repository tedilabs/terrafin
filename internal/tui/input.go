package tui

import (
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/tedilabs/terrafin/internal/tui/key"
)

type input struct {
	prefix                    rune
	value, previous, original string
	log, tree                 bool
	marked                    marks
	matches                   []string
	choice                    int
	caret                     key.Caret
}

func (m *model) startFilter() {
	if m.focus == explorer {
		m.input = &input{prefix: '/', tree: true, value: m.treeFilter, previous: m.treeFilter, original: m.cursor["tree"]}
		return
	}
	if m.view == runs && m.focus == preview {
		m.input = &input{prefix: '/', log: true, value: m.logFilter, previous: m.logFilter}
		return
	}
	m.setFocus(list)
	m.input = &input{prefix: '/', previous: m.filter, value: m.filter, original: m.cursor[m.view], marked: m.marked}
}

func (m *model) edit(e *tcell.EventKey) {
	i := m.input
	switch e.Key() {
	case tcell.KeyEsc, tcell.KeyCtrlC:
		if i.tree {
			m.treeFilter, m.cursor["tree"] = i.previous, i.original
		} else if i.log {
			m.logFilter = i.previous
		} else if i.prefix == '/' {
			m.filter = i.previous
			m.marked = i.marked
			m.cursor[m.view] = i.original
			if m.view == runs {
				m.readLog()
			}
		}
		m.input = nil
		return
	case tcell.KeyEnter:
		if i.prefix == ':' {
			m.executeCommand()
			return
		}
		if len(i.marked) > 0 && !strings.EqualFold(i.previous, i.value) {
			m.notice("Filter applied · " + countLabel(len(i.marked), "mark") + " cleared")
		}
		m.input = nil
		return
	case tcell.KeyTab, tcell.KeyBacktab, tcell.KeyDown, tcell.KeyUp:
		if i.prefix == ':' && i.value != "" {
			m.cycleCommand(e.Key() == tcell.KeyBacktab || e.Key() == tcell.KeyUp)
		}
		return
	}
	before := i.value
	if !i.caret.Edit(&i.value, e) || before == i.value {
		return
	}
	i.matches = nil
	if i.tree {
		m.treeFilter, m.cursor["tree"] = i.value, i.original
		rows := m.treeRows(m.rowScratch)
		if len(rows) > 0 && i.value != "" {
			m.cursor["tree"] = rows[m.index(rows, true)].id
		}
		m.releaseRows(rows)
	} else if i.log {
		m.logFilter = i.value
		m.scroll = 0
	} else if i.prefix == '/' {
		m.marked = nil
		if strings.EqualFold(i.previous, i.value) {
			m.marked, m.cursor[m.view] = i.marked, i.original
		}
		m.filter = i.value
		m.scroll = 0
		if m.view == runs {
			m.readLog()
		}
	}
}

func (i *input) draw(c canvas, x, y int) int {
	c.fill(0, y, c.w, base.Background(surface))
	c.put(x, y, 1, string(i.prefix), teal.Bold(true).Background(surface))
	return c.drawInput(i.caret, x+1, y, c.w-2*x-1, i.value, true)
}

// Leave a cell for the cursor at the end and show the text being edited.
func (c canvas) drawInput(pos key.Caret, x, y, n int, value string, active bool) int {
	before, after := pos.Split(value)
	room := n - 1
	if width(value) > room {
		before = tail(before, room-min(width(after), room/3))
	}
	if active {
		c.ShowCursor(x+width(before), y+c.top)
	}
	return c.put(x, y, room, before+after, bright.Background(surface))
}

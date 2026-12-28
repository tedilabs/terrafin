package tui

import (
	"bytes"
	"image"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/tedilabs/terrafin/internal/tui/key"
)

type copyArea struct {
	image.Rectangle
	padding int
}

type mouseCopy struct {
	enabled, down bool
	panes         []copyArea
	body          copyArea
	start, end    image.Point
	sentUntil     time.Time
}

func (m *mouseCopy) active() bool { return !m.body.Empty() }

// Keep tracking a held button after Esc so motion cannot restart the drag.
func (m *mouseCopy) reset() { m.body = copyArea{} }

func (m *mouseCopy) move(s tcell.Screen, e *tcell.EventMouse) {
	p := image.Pt(e.Position())
	switch e.Buttons() {
	case tcell.Button1:
		if !m.down {
			// A press outside a pane must stay ignored until release, even
			// when subsequent drag events report the same button inside it.
			m.down = true
			if m.active() {
				m.extend(s, m.start)
				m.reset()
			}
			for _, body := range m.panes {
				if p.In(body.Rectangle) {
					m.body, m.start, m.end = body, p, p
					break
				}
			}
			return
		}
	case tcell.ButtonNone:
		if !m.down {
			return
		}
		m.down = false
	default:
		return
	}
	if !m.active() {
		return
	}
	p.X = min(max(p.X, m.body.Min.X), m.body.Max.X-1)
	p.Y = min(max(p.Y, m.body.Min.Y), m.body.Max.Y-1)
	m.extend(s, p)
	if !m.down && m.start == m.end {
		m.reset()
	}
}

// Walk from the text margin so either endpoint can land in the second
// cell of a wide character without splitting it.
func (m *mouseCopy) visit(s tcell.Screen, top, bottom int, fn func(int, int, string, tcell.Style)) {
	first, last := m.start, m.end
	if first == last {
		return
	}
	if first.Y > last.Y || first.Y == last.Y && first.X > last.X {
		first, last = last, first
	}
	for y := max(first.Y, top); y <= min(last.Y, bottom); y++ {
		for x := m.body.Min.X + m.body.padding; x < m.body.Max.X && (y != last.Y || x <= last.X); {
			text, style, width := s.Get(x, y)
			width = max(width, 1)
			if y != first.Y || x+width > first.X {
				fn(x, y, text, style)
			}
			x += width
		}
	}
}

func (m *mouseCopy) extend(s tcell.Screen, p image.Point) {
	if p == m.end {
		return
	}
	// Only rows crossed by the moving endpoint can change.
	top, bottom := min(m.end.Y, p.Y), max(m.end.Y, p.Y)
	invert := func(x, y int, text string, style tcell.Style) {
		_, _, attrs := style.Decompose()
		s.Put(x, y, text, style.Reverse(attrs&tcell.AttrReverse == 0))
	}
	m.visit(s, top, bottom, invert)
	m.end = p
	m.visit(s, top, bottom, invert)
}

func (m *mouseCopy) key(s tcell.Screen, e *tcell.EventKey, now time.Time) {
	if !key.Allowed(e) {
		return
	}
	switch {
	case e.Key() == tcell.KeyEsc || key.Quit(e):
		m.reset()
	case e.Key() == tcell.KeyRune && e.Rune() == 'y':
		var data []byte
		row := min(m.start.Y, m.end.Y)
		m.visit(s, m.body.Min.Y, m.body.Max.Y-1, func(_, y int, text string, _ tcell.Style) {
			if y != row {
				data = append(bytes.TrimRight(data, " "), '\n')
				row = y
			}
			data = append(data, text...)
		})
		data = bytes.Trim(bytes.TrimRight(data, " "), "\n")
		if len(data) > 0 {
			s.SetClipboard(data)
			m.sentUntil = now.Add(2 * time.Second)
		}
		m.reset()
	}
}

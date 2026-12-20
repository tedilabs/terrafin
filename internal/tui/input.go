package tui

import (
	"strings"
	"unicode"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/uniseg"
)

// The zero value is at the end, including for prefilled text. Store the
// number of bytes to the right and move by complete grapheme clusters.
type caret int

func (pos *caret) edit(value *string, e *tcell.EventKey) bool {
	at := len(*value) - int(*pos)
	left, right := (*value)[:at], (*value)[at:]
	switch e.Key() {
	case tcell.KeyRune:
		if unicode.IsPrint(e.Rune()) {
			left += string(e.Rune())
		}
	case tcell.KeyCtrlU:
		left, right = "", ""
	case tcell.KeyCtrlW:
		left = strings.TrimRightFunc(left, unicode.IsSpace)
		left = strings.TrimRightFunc(left, func(r rune) bool { return !unicode.IsSpace(r) })
	case tcell.KeyHome:
		left, right = "", *value
	case tcell.KeyEnd:
		left, right = *value, ""
	case tcell.KeyLeft, tcell.KeyBackspace, tcell.KeyBackspace2:
		start := 0
		g := uniseg.NewGraphemes(left)
		for g.Next() {
			start, _ = g.Positions()
		}
		if e.Key() == tcell.KeyLeft {
			right = left[start:] + right
		}
		left = left[:start]
	case tcell.KeyRight, tcell.KeyDelete:
		g := uniseg.NewGraphemes(right)
		if g.Next() {
			_, end := g.Positions()
			if e.Key() == tcell.KeyRight {
				left += right[:end]
			}
			right = right[end:]
		}
	default:
		return false
	}
	*pos = caret(len(right))
	*value = left + right
	return true
}

// Leave a cell for the cursor at the end and show the text being edited.
func (pos caret) draw(c canvas, x, y, n int, value string, active bool) int {
	at := len(value) - int(pos)
	before, after := value[:at], value[at:]
	room := n - 1
	if width(value) > room {
		before = tail(before, room-min(width(after), room/3))
	}
	if active {
		c.ShowCursor(x+width(before), y+c.top)
	}
	return c.put(x, y, room, before+after, bright.Background(surface))
}

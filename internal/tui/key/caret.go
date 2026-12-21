package key

import (
	"strings"
	"unicode"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/uniseg"
)

// Caret stores the number of bytes to the right of a text cursor.
// Its zero value starts at the end, including for prefilled text.
type Caret int

func (pos Caret) Split(value string) (string, string) {
	at := len(value) - int(pos)
	return value[:at], value[at:]
}

// Edit moves by complete grapheme clusters and reports whether it handled e.
func (pos *Caret) Edit(value *string, e *tcell.EventKey) bool {
	left, right := pos.Split(*value)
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
	*pos = Caret(len(right))
	*value = left + right
	return true
}

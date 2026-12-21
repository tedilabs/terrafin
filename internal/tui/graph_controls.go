package tui

import (
	"github.com/gdamore/tcell/v2"
	"github.com/tedilabs/terrafin/internal/tui/key"
)

// Both graph viewers use a live filter and a scrollable details pane.
// Each viewer decides how to select a row when the filter changes.
type graphControls struct {
	cursor, filter      string
	edit                *input
	info                bool
	scroll, limit, page int
}

func (p *graphControls) startFilter() {
	p.edit = &input{previous: p.filter, original: p.cursor}
}

func (p *graphControls) editFilter(e *tcell.EventKey) (canceled bool) {
	switch e.Key() {
	case tcell.KeyEsc, tcell.KeyCtrlC:
		p.filter, p.cursor = p.edit.previous, p.edit.original
		p.edit = nil
		return true
	case tcell.KeyEnter:
		p.edit = nil
	default:
		p.edit.caret.Edit(&p.filter, e)
	}
	return false
}

func (p *graphControls) detailsKey(e *tcell.EventKey) bool {
	if !p.info {
		return false
	}
	k, ch := e.Key(), e.Rune()
	if key.Quit(e) || k == tcell.KeyEsc || k == tcell.KeyEnter || ch == 'i' || ch == 'h' {
		p.info = false
	} else {
		p.scroll = max(0, min(p.limit, p.scroll+key.Motion(e, p.page)))
	}
	return true
}

func (p *graphControls) overlayFooter(c canvas, prefix tcell.Style) bool {
	y := c.h - 1
	if p.edit != nil {
		c.fill(0, y, c.w, base.Background(surface))
		c.put(1, y, 1, "/", prefix.Background(surface))
		c.drawInput(p.edit.caret, 2, y, c.w-4, p.filter, true)
		return true
	}
	c.keys(c.w-7, y, 6, "?", "Help")
	if p.info {
		c.keys(1, y, c.w-10, "↑↓", "Scroll", "Esc", "Back")
		return true
	}
	return false
}

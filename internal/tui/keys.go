package tui

import (
	"github.com/gdamore/tcell/v2"
	"github.com/tedilabs/terrafin/internal/tui/key"
)

// Route each event to the topmost layer only. Paste can insert characters
// into its text field, but must never open, confirm or dismiss anything.
func (m *model) key(e *tcell.EventKey) {
	k := e.Key()
	if !key.Allowed(e) || m.paste && k != tcell.KeyRune {
		return
	}
	e = m.mappedEvent(e)
	if e == nil {
		return
	}
	k = e.Key()
	if m.w < 38 || m.h < 9 {
		if m.paste || m.input != nil && k == tcell.KeyRune {
			return
		}
		if k != tcell.KeyEsc && !key.Quit(e) {
			return
		}
	}
	switch {
	case m.upgrade != nil:
		if !m.paste {
			m.upgradeKey(e)
		}
	case m.graph != nil:
		if !m.paste || m.graph.page().edit != nil {
			m.graphKey(e)
		}
	case m.output != nil:
		if !m.paste || m.output.edit != nil {
			m.outputKey(e)
		}
	case m.runGraph != nil:
		if !m.paste || m.runGraph.edit != nil {
			m.progressKey(e)
		}
	case m.dialog != nil && m.dialog.targets != nil:
		if !m.paste || m.dialog.targets.edit != nil {
			m.targetKey(e)
		}
	case m.dialog != nil:
		if m.dialog.review != nil && !m.dialog.focused && !m.paste && m.helpKey(e) {
			return
		}
		if k == tcell.KeyCtrlG {
			if r := m.reviewGraphRun(); r != nil {
				m.openRunGraph(r)
			}
		} else if !m.paste || m.dialog.typing() {
			m.dialogKey(e)
		}
	case m.input != nil:
		m.edit(e)
	case m.paste:
		return
	case m.boot:
		if key.Quit(e) {
			m.quit = true
		}
	default:
		m.banner = ""
		if m.picker != nil {
			m.pickerKey(e)
		} else if !m.helpKey(e) {
			m.mainKey(e)
		}
	}
}

func (m *model) helpKey(e *tcell.EventKey) bool {
	if e.Key() == tcell.KeyRune && e.Rune() == '?' {
		m.help = !m.help
		m.helpPos = 0
		return true
	}
	if !m.help {
		return false
	}
	if e.Key() == tcell.KeyEsc || key.Quit(e) {
		m.help = false
	} else if delta := key.Motion(e, m.page); delta != 0 {
		m.helpPos = min(m.helpMax, max(0, m.helpPos+delta))
	}
	return true
}

func (m *model) mainKey(e *tcell.EventKey) {
	k, ch := e.Key(), e.Rune()
	if key.Quit(e) {
		m.quit = true
		return
	}
	if delta := key.Motion(e, m.page); delta != 0 {
		m.move(delta)
		return
	}
	if k == tcell.KeyRune && m.view == runs && m.focus != explorer && ch == 'o' {
		m.openOutput()
		return
	}
	if m.view == runs && m.focus == list {
		if k == tcell.KeyCtrlY && e.Modifiers()&^tcell.ModCtrl == 0 {
			m.quickApply()
			return
		}
		if k == tcell.KeyRune && m.runListKey(e) {
			return
		}
	}
	if m.view == configView && m.focus != explorer {
		switch k {
		case tcell.KeyRune:
			if column := sortKey(configView, ch); m.focus == list && column != 0 {
				m.configDesc = m.configSort == column && !m.configDesc
				m.configSort = column
				return
			}
		case tcell.KeyCtrlG:
			return
		case tcell.KeyCtrlL, tcell.KeyCtrlW, tcell.KeyCtrlR:
			m.notice("Reopen Terrafin to reload startup settings")
			return
		}
	} else if m.action(e) {
		return
	}
	switch k {
	case tcell.KeyEsc:
		m.escape()
	case tcell.KeyCtrlG:
		m.openGraph()
	case tcell.KeyTab, tcell.KeyBacktab:
		m.cycleFocus(k == tcell.KeyBacktab)
	case tcell.KeyEnter:
		if m.focus == preview {
			m.setFocus(list)
		} else if r, ok := m.current(m.focus == explorer); ok {
			m.open(r)
		}
	case tcell.KeyCtrlR:
		m.rescan()
	case tcell.KeyCtrlL, tcell.KeyCtrlW:
		m.reload()
	case tcell.KeyRight, tcell.KeyLeft:
		m.expand(k == tcell.KeyRight)
	case tcell.KeyRune:
		switch ch {
		case '1', '2', '3':
			m.setFocus(pane(ch - '0'))
		case 'h', 'l':
			m.expand(ch == 'l')
		case ':':
			m.input = &input{prefix: ch}
		case '/':
			m.startFilter()
		}
	}
}

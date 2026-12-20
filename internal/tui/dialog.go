package tui

import (
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/gdamore/tcell/v2"
	"github.com/tedilabs/terrafin/internal/core"
)

type dialog struct {
	title, body, button      string
	context, scope           string
	monitor, pending         int
	cancelRun                *core.Run
	deadline                 time.Time
	danger, focused, waiting bool
	warning                  string
	parent                   *dialog
	offset, limit, page      int
	challenge, answer        string
	prompt                   string
	ownerCheck, checked      bool
	error                    string
	submit                   func(string)
	review                   *comparison
	inspect                  func()
}

func (p *dialog) typing() bool { return !p.focused && (p.challenge != "" || p.prompt != "") }

func (m *model) message(title, body string) {
	m.dialog = &dialog{title: title, body: body, parent: m.dialog}
}

func (m *model) confirm(title, body, button string, danger bool, submit func(string)) {
	m.dialog = &dialog{title: title, body: body, button: button, parent: m.dialog, danger: danger, submit: submit}
}

func (m *model) progress(title string) *dialog {
	p := &dialog{title: title, waiting: true, body: "Working…", parent: m.dialog}
	m.dialog = p
	return p
}

func (p *dialog) label() string {
	if p.challenge != "" {
		return "Type " + p.challenge
	}
	return p.prompt
}

func (p *dialog) ownerLabel() string {
	mark := "[ ]"
	if p.checked {
		mark = "[x]"
	}
	return "^Y " + mark + " Writer stopped and latest state checked"
}

// Reserve two lines of scrollable context above a wrapped challenge,
// its input, the optional writer check and the confirmation button.
func (p *dialog) minHeight(w int) int {
	n := 11
	if p.ownerCheck {
		n += len(wrap(p.ownerLabel(), w-6))
	}
	if label := p.label(); label != "" {
		n += len(wrap(label, w-6))
	}
	return max(14, n)
}

func (m *model) closeDialog() {
	p := m.dialog
	m.dialog = p.parent
	if p.pending != 0 && m.now.Before(p.deadline) {
		m.notice(fmt.Sprintf("#%d pending · Enter Inspect · c Discard", p.pending))
	}
}

func (m *model) dialogKey(e *tcell.EventKey) {
	p := m.dialog
	k, ch := e.Key(), e.Rune()
	if k == tcell.KeyCtrlC {
		m.quit = true
		return
	}
	if k == tcell.KeyEscape {
		if p.review != nil && p.focused {
			p.focused = false
			p.offset = 0
			p.error = ""
			return
		}
		m.closeDialog()
		return
	}
	if m.w < 48 || m.h < p.minHeight(m.w) || p.waiting {
		return
	}
	p.error = ""
	if p.review != nil {
		m.reviewKey(p, e)
		return
	}
	if k == tcell.KeyTab || k == tcell.KeyBacktab {
		if p.submit != nil {
			p.focused = !p.focused
		}
		return
	}
	if k == tcell.KeyEnter {
		if p.focused && p.submit != nil {
			if p.ownerCheck && !p.checked {
				p.error = "Verify the writer stopped first"
				p.focused = false
				return
			}
			if p.challenge != "" && p.challenge != p.answer {
				p.error = "Confirmation does not match"
				p.focused = false
				return
			}
			if p.prompt != "" && strings.TrimSpace(p.answer) == "" {
				p.error = "Enter a value"
				p.focused = false
				return
			}
			p.focused = false
			p.submit(p.answer)
		} else if p.submit != nil {
			p.error = "Use Tab to focus the action first"
		}
		return
	}
	if p.ownerCheck && k == tcell.KeyCtrlY {
		p.checked = !p.checked
		p.focused = false
		return
	}
	if p.typing() {
		switch k {
		case tcell.KeyRune:
			if unicode.IsPrint(ch) {
				p.answer += string(ch)
			}
			return
		case tcell.KeyCtrlU:
			p.answer = ""
			return
		case tcell.KeyBackspace, tcell.KeyBackspace2:
			if s := []rune(p.answer); len(s) > 0 {
				p.answer = string(s[:len(s)-1])
			}
			return
		}
	}
	switch {
	case k == tcell.KeyRune && ch == ' ' && p.inspect != nil:
		p.inspect()
	case k == tcell.KeyRune && ch == 'q':
		m.closeDialog()
	default:
		p.scroll(e)
	}
}

func (p *dialog) scroll(e *tcell.EventKey) {
	k, ch := e.Key(), e.Rune()
	switch {
	case k == tcell.KeyDown || k == tcell.KeyRune && ch == 'j':
		p.offset++
	case k == tcell.KeyUp || k == tcell.KeyRune && ch == 'k':
		p.offset--
	case k == tcell.KeyPgDn:
		p.offset += p.page
	case k == tcell.KeyPgUp:
		p.offset -= p.page
	case k == tcell.KeyHome || k == tcell.KeyRune && ch == 'g':
		p.offset = 0
	case k == tcell.KeyEnd || k == tcell.KeyRune && ch == 'G':
		p.offset = p.limit
	}
	p.offset = max(0, min(p.offset, p.limit))
}

func (m *model) drawDialog(c canvas) {
	p := m.dialog
	if need := p.minHeight(max(c.w, 48)); c.w < 48 || c.h < need {
		c.put(1, 2, c.w-2, fmt.Sprintf("Resize to %d × %d for review", max(48, c.w), need), amber)
		c.keys(1, c.h-1, c.w-2, "Esc", "Back")
		return
	}
	if p.review != nil {
		m.drawReview(c, p)
		return
	}
	st := teal
	if p.danger {
		st = red
	}
	title := p.title
	if p.context != "" {
		title += "  /  " + tail(p.context, c.w-11-width(title))
	}
	if !p.deadline.IsZero() {
		remaining := p.deadline.Sub(m.now)
		if remaining <= 0 {
			title += " · expired"
		} else {
			title += " · " + remaining.Round(time.Second).String() + " left"
		}
	}
	c.box(0, 1, c.w, c.h-2, title, st)
	top, bottom := 3, c.h-4
	if p.submit != nil {
		btn := "[ " + p.button + " ]"
		style := st
		if p.focused {
			btn = "› " + btn
			style = st.Reverse(true).Bold(true)
		}
		if width(btn) > c.w-6 {
			btn = clip(btn, c.w-6)
		}
		c.put(c.w-3-width(btn), bottom, width(btn), btn, style)
		bottom -= 2
	}
	if p.ownerCheck {
		lines := wrap(p.ownerLabel(), c.w-6)
		for i, line := range lines {
			c.put(3, bottom-len(lines)+1+i, c.w-6, line, amber)
		}
		bottom -= len(lines)
	}
	if label := p.label(); label != "" {
		c.fill(3, bottom, c.w-6, base.Background(surface))
		x := c.put(3, bottom, c.w-7, tail(p.answer, c.w-7), bright.Background(surface))
		if p.typing() {
			c.ShowCursor(x, bottom)
		}
		bottom--
		lines := wrap(label, c.w-6)
		for i, line := range lines {
			c.put(3, bottom-len(lines)+1+i, c.w-6, line, amber)
		}
		bottom -= len(lines)
	}
	if p.warning != "" {
		c.put(3, top-1, c.w-6, p.warning, red.Bold(true))
	}
	if p.scope != "" {
		top--
		for _, line := range wrapText(p.scope, c.w-6, true) {
			c.put(3, top, c.w-6, line, sky.Bold(true))
			top++
		}
	}
	lines := wrapText(p.body, c.w-6, p.scope != "")
	p.page = max(1, bottom-top+1)
	p.limit = max(0, len(lines)-p.page)
	p.offset = min(p.limit, p.offset)
	for i, line := range lines[p.offset:] {
		if i >= p.page {
			break
		}
		style := base
		trim := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(trim, "-"), strings.HasPrefix(trim, "Warning"), strings.HasPrefix(trim, "Blocked"):
			style = red
		case strings.HasPrefix(trim, "+"):
			style = green
		case strings.HasPrefix(trim, "~"), strings.HasPrefix(trim, "Note"):
			style = amber
		case strings.HasPrefix(trim, "#"), strings.HasPrefix(trim, "Plan:"):
			style = sky.Bold(true)
		}
		c.put(3, top+i, c.w-6, line, style)
	}
	if p.limit > 0 {
		note := fmt.Sprintf(" %d–%d of %d ", p.offset+1, p.offset+p.page, len(lines))
		c.put(3, c.h-2, width(note), note, muted)
	}
	y := c.h - 1
	switch {
	case p.error != "":
		c.put(1, y, c.w-2, p.error, red)
	case p.submit != nil:
		back := "Back"
		if p.pending != 0 && m.now.Before(p.deadline) {
			back = "Keep pending"
		}
		key, action := "Tab", "Focus "+p.button
		if p.focused {
			key, action = "Enter", p.button
		}
		pairs := []string{key, clip(action, c.w-width(back)-width(key)-11), "Esc", back}
		if p.limit > 0 {
			pairs = append(pairs, "↑↓", "Scroll", "PgDn", "More")
		}
		c.keys(1, y, c.w-2, pairs...)
	case p.inspect != nil:
		c.keys(1, y, c.w-2, "Space", p.button, "Esc", "Compare", "↑↓", "Scroll", "PgDn", "More")
	case p.waiting:
		c.keys(1, y, c.w-2, "Esc", "Dismiss")
	default:
		c.keys(1, y, c.w-2, "Esc", "Back", "↑↓", "Scroll", "PgDn", "More")
	}
}

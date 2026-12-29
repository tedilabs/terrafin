package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/tedilabs/terrafin/internal/core"
	"github.com/tedilabs/terrafin/internal/tui/key"
)

type dialog struct {
	title, body, button      string
	context, scope           string
	source, destination      string
	monitor, pending         int
	pickAfterRead            bool
	cancelRun                *core.Run
	plan                     *reviewItem
	deadline                 time.Time
	danger, focused, waiting bool
	warning                  string
	parent                   *dialog
	offset, limit, page      int
	challenge, answer        string
	caret                    key.Caret
	prompt                   string
	ownerCheck, checked      bool
	error                    string
	submit                   func(string)
	review                   *comparison
	targets                  *targetPicker
	popup                    *projectPopup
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
	return max(13, n)
}

func (m *model) closeDialog() {
	p := m.dialog
	m.dialog = p.parent
	if p.pending != 0 && m.now.Before(p.deadline) {
		m.notice(fmt.Sprintf("#%d pending · Enter Inspect · %s Discard", p.pending, m.keybindings[runs].Label("c")))
	}
}

func (m *model) dialogKey(e *tcell.EventKey) {
	p := m.dialog
	k, ch := e.Key(), e.Rune()
	if k == tcell.KeyEscape || k == tcell.KeyCtrlC || k == tcell.KeyRune && ch == 'q' && !p.typing() {
		if p.review != nil && p.focused {
			p.focused = false
			p.offset = 0
			p.error = ""
			return
		}
		m.closeDialog()
		return
	}
	if m.w < 48 || m.h-1 < p.minHeight(m.w) || p.waiting {
		return
	}
	p.error = ""
	if p.review != nil {
		m.reviewKey(p, e)
		return
	}
	if k == tcell.KeyRune && ch == 'i' && p.popup != nil && len(p.popup.rows) > 0 {
		p.popup.details = !p.popup.details
		p.popup.width = 0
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
	if p.typing() && p.caret.Edit(&p.answer, e) {
		return
	}
	switch {
	case k == tcell.KeyRune && ch == ' ' && p.inspect != nil:
		p.inspect()
	default:
		p.scroll(e)
	}
}

func (p *dialog) scroll(e *tcell.EventKey) {
	p.offset = max(0, min(p.offset+key.Motion(e, p.page), p.limit))
}

func (m *model) drawDialog(c canvas) {
	p := m.dialog
	if p.popup != nil {
		m.drawProjectPopup(c, p)
		return
	}
	if need := p.minHeight(max(c.w, 48)); c.w < 48 || c.h < need {
		c.put(1, 2, c.w-2, fmt.Sprintf("Resize to %d × %d for review", max(48, c.w), need+1), amber)
		c.keys(1, c.h-1, c.w-2, "Esc", "Back")
		return
	}
	if m.help {
		m.helpPanel(c)
		return
	}
	if p.targets != nil {
		m.drawTargets(c, p)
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
		expiry := " · expired"
		if remaining > 0 {
			expiry = " · " + remaining.Round(time.Second).String() + " left"
		}
		if p.plan != nil {
			title += "  /  "
			title += m.targetLabel(p.plan.job.Target, c.w-6-width(title+expiry))
		}
		title += expiry
	}
	c.padding = 2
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
		c.drawInput(p.caret, 3, bottom, c.w-6, p.answer, p.typing())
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
	if p.source != "" {
		if p.warning == "" {
			top--
		}
		label := "From  "
		if p.destination == "" && p.challenge != "" {
			label = "Target  "
		}
		c.put(3, top, c.w-6, label+tail(p.source, c.w-6-width(label)), sky.Bold(true))
		top++
		if p.destination != "" {
			c.put(3, top, c.w-6, "To    "+tail(p.destination, c.w-12), sky.Bold(true))
			top++
		}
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
		c.put(3, top+i, c.w-6, line, planLineStyle(line))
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
	case p.waiting:
		c.keys(1, y, c.w-2, "Esc", "Dismiss")
	default:
		pairs := []string{"Esc", "Back"}
		if p.inspect != nil {
			pairs = []string{"Space", p.button, "Esc", "Compare"}
		}
		if m.reviewGraphRun() != nil {
			pairs = append(pairs, "Ctrl+G", "Graph")
		}
		c.keys(1, y, c.w-2, append(pairs, "↑↓", "Scroll", "PgDn", "More")...)
	}
}

func planLineStyle(line string) tcell.Style {
	trim := strings.TrimSpace(line)
	switch {
	case strings.HasPrefix(trim, "-"), strings.HasPrefix(trim, "Warning"), strings.HasPrefix(trim, "Blocked"):
		return red
	case strings.HasPrefix(trim, "+"):
		return green
	case strings.HasPrefix(trim, "~"), strings.HasPrefix(trim, "Note"):
		return amber
	case strings.HasPrefix(trim, "#"), strings.HasPrefix(trim, "Plan:"):
		return sky.Bold(true)
	}
	return base
}

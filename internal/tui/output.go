package tui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/tedilabs/terrafin/internal/core"
	d "github.com/tedilabs/terrafin/internal/daemon"
	"github.com/tedilabs/terrafin/internal/tui/key"
)

// The viewer owns its own filter and scroll position. Close it to drop all
// output and return to the view that opened it.
type outputView struct {
	listControls
	id, growth, request        int
	raw, follow, reading, done bool
	problem                    string
	data                       core.Output
	layout                     outputLayout
}

func (m *model) openOutput() {
	r, ok := m.current(false)
	if !ok || r.run == nil {
		m.notice("Select a run to see Terraform output")
		return
	}
	m.cursor[runs] = r.id
	m.showOutput(r.run.ID)
}

func (m *model) showOutput(id int) {
	m.output = &outputView{id: id, follow: true}
	m.readOutput()
}

func (m *model) readOutput() {
	p := m.output
	r := m.snap.Run(p.id)
	if r == nil || p.reading || p.done || p.data.Next != 0 {
		return
	}
	after := p.data.Skipped + int64(len(p.data.Lines))
	// Rebase a growing tail instead of retaining the entire stream in the TUI.
	if p.growth >= 256<<10 && p.data.Encrypted {
		if !p.follow {
			return
		}
		after = 0
	}
	m.fetchOutput(core.OutputPage{}, after)
}

func (m *model) fetchOutput(page core.OutputPage, after int64) {
	p := m.output
	r := m.snap.Run(p.id)
	if r == nil {
		return
	}
	page.Raw = p.raw
	p.reading = true
	p.request++
	request := p.request
	// If the run settles during the request, fetch the final tail once more.
	settled := !r.Status.Active()
	m.send(d.Request{Op: d.Output, Run: p.id, After: after, OutputPage: page}, func(out d.Response, err error) {
		if m.output != p || request != p.request {
			return
		}
		p.reading, p.done = false, settled && !out.Output.Saving
		if err != nil {
			p.done = true
			p.problem = "Cannot read Terraform output"
			if err.Error() == "unknown request" {
				p.problem = "Restart the daemon to capture output for new runs"
			}
			return
		}
		delta := out.Output
		if delta.PagedDiff && p.raw != page.Raw {
			m.fetchOutput(core.OutputPage{}, 0)
			return
		}
		p.problem = delta.Problem
		if after == 0 || delta.Skipped >= after || delta.Problem != "" {
			p.data = delta
			p.layout = outputLayout{}
			p.growth = 0
			if page.Forward {
				p.scroll = 0
			} else if page.Offset != 0 {
				p.scroll = 1 << 24
			}
			return
		}
		p.data.Encrypted, p.data.PagedDiff, p.data.Saving = delta.Encrypted, delta.PagedDiff, delta.Saving
		for _, line := range delta.Lines {
			p.growth += len(line.Text) + 64
		}
		if delta.Skipped > p.data.Skipped {
			n := min(delta.Skipped-p.data.Skipped, int64(len(p.data.Lines)))
			p.data.Lines = slices.Delete(p.data.Lines, 0, int(n))
			p.data.Skipped = delta.Skipped
			p.layout = outputLayout{}
		}
		p.data.Lines = append(p.data.Lines, delta.Lines...)
	})
}

func (m *model) outputKey(e *tcell.EventKey) {
	p := m.output
	if p.edit != nil {
		p.editFilter(e)
		return
	}
	if m.helpKey(e) {
		return
	}
	delta := key.Motion(e, p.page)
	switch {
	case e.Key() == tcell.KeyEsc && p.filter != "":
		p.filter = ""
	case key.Quit(e) || e.Key() == tcell.KeyEsc:
		m.output = nil
		m.readLog()
	case e.Rune() == 'o':
		p.raw = !p.raw
		if p.data.PagedDiff {
			p.follow = true
			m.fetchOutput(core.OutputPage{}, 0)
		}
	case e.Rune() == '/':
		p.startFilter()
	case delta != 0:
		p.follow = e.Key() == tcell.KeyEnd
		switch {
		case p.follow && (p.data.Next != 0 || p.growth >= 256<<10):
			m.fetchOutput(core.OutputPage{}, 0)
		case (e.Key() == tcell.KeyHome || e.Rune() == 'g') && p.data.Before != 0:
			m.fetchOutput(core.OutputPage{Forward: true}, 0)
		case delta < 0 && p.scroll == 0 && p.data.Before != 0:
			m.fetchOutput(core.OutputPage{Offset: p.data.Before}, 0)
		case delta > 0 && p.scroll == p.limit && p.data.Next != 0:
			m.fetchOutput(core.OutputPage{Offset: p.data.Next, Forward: true}, 0)
		default:
			p.scroll = min(p.limit, max(0, p.scroll+delta))
		}
	}
}

func (p *outputView) empty(r *core.Run) string {
	switch {
	case r == nil:
		return "Run no longer available"
	case p.problem != "":
		return p.problem
	case p.filter != "" && (p.data.Before != 0 || p.data.Next != 0):
		return "No matches on this page · scroll to search adjacent pages"
	case p.filter != "":
		return "No matches · Esc clears the filter"
	case p.raw && len(p.data.Lines) > 0:
		return "Command stream no longer retained · o Text for the saved plan"
	case r.Status == core.Queued:
		return "Queued · waiting for a run slot"
	case !p.done:
		return "Waiting for Terraform output…"
	case p.data.Skipped > 0:
		return "Output evicted · Esc returns to the run log"
	default:
		return "No output retained for this run. Use 3 for the journal."
	}
}

func (p *outputView) title() string {
	if p.raw {
		return "Raw output"
	}
	return "Terraform output"
}

func (m *model) drawOutput(c canvas) {
	p := m.output
	r := m.snap.Run(p.id)
	filter := filterFor(c.w, p.filter)
	title := p.title() + " #" + strconv.Itoa(p.id)
	if r != nil {
		title += " · " + string(r.Action) + " · " + r.DisplayStatus() + " · "
		title += runTarget(m.runRow(r), filter.room-6-width(title))
	}
	c.padding = 2
	c.filteredPane(0, 1, c.w, c.h-2, title, true, filter)
	p.page = c.h - 4
	w := c.w - 6
	p.layout.update(p.data.Lines, w, p.raw, strings.ToLower(p.filter))
	rows := p.layout.rows
	if r == nil || len(rows) == 0 {
		rows = nil
		for _, line := range wrapText(p.empty(r), w, true) {
			rows = append(rows, outputRow{line, muted})
		}
	}
	p.limit = max(0, len(rows)-p.page)
	if p.follow {
		p.scroll = p.limit
	}
	p.scroll = min(p.scroll, p.limit)
	for i, row := range rows[p.scroll:min(p.scroll+p.page, len(rows))] {
		c.put(3, 2+i, w, row.text, row.style)
	}
	note := "May contain secrets"
	switch {
	case p.data.Encrypted:
		note += " · encrypted"
	case p.data.Saving:
		note += " · opening keyring"
	case len(p.data.Lines) > 0:
		note += " · memory only"
	}
	if p.data.Skipped > 0 && p.data.Before == 0 {
		note += " · earlier output evicted"
	}
	if p.data.Before != 0 {
		note = "↑ Older · " + note
	}
	if p.data.Next != 0 {
		note = "↓ Newer · " + note
	}
	position := fmt.Sprintf(" %d/%d ", p.scroll+1, p.limit+1)
	if !p.follow {
		position = " Paused" + position
	} else if r != nil && r.Status.Active() {
		position = " Live" + position
	}
	c.put(2, c.h-2, c.w-5-width(position), " "+note+" ", amber)
	c.put(c.w-width(position)-2, c.h-2, width(position), position, muted)
	if !p.overlayFooter(c, teal) {
		next := "Raw"
		if p.raw {
			next = "Text"
		}
		if p.filter != "" {
			c.keys(1, c.h-1, c.w-10, "Esc", "Clear filter", "/", "Edit filter", "o", next, "End", "Live", "↑↓", "Scroll")
		} else {
			c.keys(1, c.h-1, c.w-10, "o", next, "/", "Find", "End", "Live", "↑↓", "Scroll", "Esc", "Back")
		}
	}
}

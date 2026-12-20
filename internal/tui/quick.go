package tui

import (
	"strconv"
	"strings"

	"github.com/tedilabs/terrafin/internal/core"
)

type quickFilter int

const (
	openRuns quickFilter = iota
	allRuns
	archivedRuns
	activeRuns
	reviewRuns
	issueRuns
	archivePage = 200
)

var filters = [...]struct {
	key   rune
	name  string
	scope quickFilter
}{
	{'4', "ALL", allRuns},
	{'5', "OPEN", openRuns},
	{'6', "ARCHIVED", archivedRuns},
	{'7', "ACTIVE", activeRuns},
	{'8', "REVIEW", reviewRuns},
	{'9', "ISSUES", issueRuns},
}

func (f quickFilter) includesArchive() bool { return f == allRuns || f == archivedRuns }

func (f quickFilter) matches(r *core.Run) bool {
	if !r.Open() {
		return f.includesArchive()
	}
	switch f {
	case archivedRuns:
		return false
	case activeRuns:
		return r.Status.Active()
	case reviewRuns:
		return r.Status == core.Pending
	case issueRuns:
		return r.Unresolved || r.Status == core.Failed
	}
	return true
}

func (m *model) pinnedLog() int {
	if m.view == runs && m.focus == preview {
		id, _ := strconv.Atoi(m.cursor[runs])
		return id
	}
	return 0
}

func (m *model) archiveQuery() core.ArchiveQuery {
	if m.view != runs {
		return core.ArchiveQuery{}
	}
	query := core.ArchiveQuery{Focus: m.pinnedLog()}
	if m.jumpRun > 0 {
		query.Focus = m.jumpRun
	}
	if m.quick.includesArchive() {
		query.Limit = max(archivePage, m.archiveLimit)
		query.Search = m.filter
		query.Column, query.Descending = m.sortColumn, m.descending
		if m.timeline {
			query.Timeline = true
			query.Group = m.runGroup
		}
		// A retry jump or sort change can land outside the first archive page.
		if id, _ := strconv.Atoi(m.cursor[runs]); query.Focus == 0 && id > 0 && (m.snap.MoreArchives || m.snap.Revision.Archive.Focus == id) {
			if selected := m.snap.Run(id); selected != nil && !selected.Open() && selected.Matches(m.filter) && (query.Group == 0 || query.Group == selected.Group) {
				query.Focus = id
			}
		}
	}
	return query
}

func (m *model) runKey(ch rune) bool {
	if ch >= '4' && ch <= '9' {
		m.quick = filters[ch-'4'].scope
		m.archiveLimit = 0
		m.setFocus(list)
	} else if strings.ContainsRune("IGTAS", ch) {
		m.descending = m.sortColumn == ch && !m.descending
		m.sortColumn = ch
		m.archiveLimit = 0
	} else {
		return false
	}
	m.refresh()
	return true
}

// Reserve a stable width for the brackets so adjacent keys never jump.
func (m *model) quickBar(c canvas) int {
	y, x := 1, 1
	compact := c.w >= 52 && c.w < 60
	if compact {
		x = 0
	}
	if c.w >= 74 {
		x = c.put(x, y, 12, "Quick Filter", muted.Bold(true)) + 2
	}
	for i, f := range filters {
		if i == 3 && c.w < 52 {
			x, y = 1, 2
		}
		value := string(f.key) + " " + f.name
		if m.quick == f.scope {
			x = c.put(x, y, len(value)+2, "["+value+"]", teal.Background(selected).Bold(true))
		} else if compact {
			x = c.put(x, y, len(value), value, base)
		} else {
			x = c.put(x+1, y, 1, string(f.key), sky.Bold(true))
			x = c.put(x, y, len(f.name)+1, " "+f.name, base) + 1
		}
		if c.w >= 80 || c.w < 60 {
			x++
		}
	}
	return y
}

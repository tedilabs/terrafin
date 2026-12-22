package tui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/tedilabs/terrafin/internal/config"
)

const daemonSource = "DAEMON"

// The terminal owns the requested settings. The daemon owns the current
// limit, even when another terminal requested exactly the same number.
func (m *model) configRows() []row {
	query := strings.ToLower(m.filter)
	rows := make([]row, 0, len(m.settings))
	for i := range m.settings {
		e := &m.settings[i]
		r := row{id: e.Key, name: e.Key, kind: configView, setting: e, status: string(e.Source), details: e.Effective}
		if e.Key == "max-parallel" && m.snap.Settings.MaxParallel > 0 {
			r.details = strconv.Itoa(m.snap.Settings.MaxParallel)
			r.status = string(m.snap.Settings.LimitSource)
			if r.status == "" {
				// Older daemons report only the effective number.
				r.status = daemonSource
			}
		}
		if query != "" {
			text := strings.Join([]string{e.Key, e.Default, r.details, r.status, e.Description, e.Env, e.Views}, " ")
			if e.Env != "" {
				text += " --" + e.Key
			}
			if !strings.Contains(strings.ToLower(text), query) {
				continue
			}
		}
		rows = append(rows, r)
	}
	if m.configSort != 0 {
		slices.SortFunc(rows, func(a, b row) int {
			order := strings.Compare(a.name, b.name)
			if m.configSort == 'S' {
				if a.status == b.status {
					return order
				}
				order = strings.Compare(a.status, b.status)
			}
			if m.configDesc {
				return -order
			}
			return order
		})
	}
	return rows
}

func (m *model) configColumns(w int) []column {
	key := func(n int) column { return column{"KEY", n, func(r row) string { return tail(r.name, n-1) }} }
	def := column{"DEFAULT", 9, func(r row) string { return r.setting.Default }}
	actual := column{"EFFECTIVE", 11, func(r row) string { return r.details }}
	source := column{"SOURCE", 12, func(r row) string { return r.status }}
	room := w - 4 - actual.size
	if room < 19+source.size {
		if m.configSort == 'S' {
			return []column{key(w - 4 - source.size), source}
		}
		return []column{key(room), actual}
	}
	room -= source.size
	if room < 19+def.size {
		return []column{key(room), actual, source}
	}
	room -= def.size
	name := key(min(28, room))
	cols := []column{name, def, actual, source}
	if n := room - name.size; n >= 12 {
		cols = append(cols, column{"DESCRIPTION", n, func(r row) string { return r.setting.Description }})
	}
	return cols
}

func configDetails(r row) string {
	e := r.setting
	source := r.status
	switch config.Source(source) {
	case config.SourceRuntime:
		source += " (:parallel)"
	case daemonSource:
		source += " (origin unavailable)"
	}
	lines := []string{e.Description, fmt.Sprintf("Default  %s    Effective  %s    Source  %s", e.Default, r.details, source)}
	if r.details != e.Effective || r.status != string(e.Source) {
		lines = append(lines, fmt.Sprintf("This terminal requested %s (%s)", e.Effective, e.Source))
	}
	if e.Views != "" {
		lines = append(lines, "Views  "+strings.ReplaceAll(e.Views, " ", ", "), "File only  ~/.config/terrafin/config.yaml")
	} else {
		lines = append(lines, "--"+e.Key+"  ·  "+e.Env)
	}
	return strings.Join(lines, "\n")
}

package tui

import (
	"slices"
	"strings"
)

// The first key names the sort column. The second, when present, is a
// compatibility shortcut. Keep help in the same order as these bindings.
type sortBinding struct {
	keys, label string
}

var dependencySorts = []sortBinding{{"T", "Type"}, {"L", "Latest"}, {"P", "Projects"}, {"W", "Workspaces"}}

var sortBindings = map[string][]sortBinding{
	configView: {{"K", "Key"}, {"S", "Source"}},
	runs:       {{"I", "Run ID"}, {"G", "Group"}, {"T", "Target"}, {"A", "Action"}, {"S", "Status"}},
	modules:    slices.Concat([]sortBinding{{"M", "Module"}, {"VD", "Version"}}, dependencySorts),
	providers:  slices.Concat([]sortBinding{{"N", "Provider name"}, {"V", "Version constraint"}, {"K", "Locked version"}}, dependencySorts),
}

func sortKey(view string, ch rune) rune {
	for _, binding := range sortBindings[view] {
		if strings.ContainsRune(binding.keys, ch) {
			return rune(binding.keys[0])
		}
	}
	return 0
}

func sortArrow(descending bool) string {
	if descending {
		return "↓"
	}
	return "↑"
}

func (m *model) columnArrow(title string) string {
	if m.view == configView && rune(title[0]) == m.configSort {
		return sortArrow(m.configDesc)
	}
	if m.view == runs && m.sortColumn != 0 {
		if title == "RUN" && m.sortColumn == 'I' || title != "TIME" && rune(title[0]) == m.sortColumn {
			return sortArrow(m.descending)
		}
	}
	if isDependencyView(m.view) && !m.dependencies.choosing && m.dependencies.column == dependencySortKey(title) {
		return sortArrow(m.dependencies.descending)
	}
	return ""
}

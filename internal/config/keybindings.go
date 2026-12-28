package config

import (
	"fmt"
	"strconv"
	"strings"
)

// Bindings describe one terminal. Only actions that can be used together
// compete for a key. The daemon never receives keyboard settings.
type Keybindings map[string]Bindings

type Bindings struct {
	input, labels map[string]string
}

// Input translates a physical key into the default key used by the view.
// An empty result suppresses a displaced default. Swaps are simultaneous.
func (b Bindings) Input(pressed string) string {
	if mapped, ok := b.input[pressed]; ok {
		return mapped
	}
	if _, moved := b.labels[pressed]; moved {
		return ""
	}
	return pressed
}

func (b Bindings) Label(original string) string {
	if mapped, ok := b.labels[original]; ok {
		return mapped
	}
	return original
}

var shortcuts = []struct{ name, key, views, description string }{
	{"plan", "p", "projects workspaces state targets", "Plan changes for the selection"},
	{"apply", "a", "projects workspaces state targets runs", "Review changes before applying"},
	{"quick-apply", "Ctrl+Y", "runs", "Apply the highlighted plan immediately without review"},
	{"destroy", "d", "projects workspaces state targets", "Review a plan to destroy resources"},
	{"refresh", "r", "projects workspaces", "Review a refresh-only plan"},
	{"init", "i", "projects workspaces", "Initialize project dependencies"},
	{"upgrade", "u", "projects workspaces", "Upgrade project dependencies"},
	{"validate", "v", "projects workspaces", "Validate Terraform configuration"},
	{"state", "s", "workspaces state", "Inspect or reload workspace state"},
	{"targets", "b", "workspaces state runs review", "Choose resource addresses to target"},
	{"taint", "t", "state", "Mark an instance for replacement"},
	{"untaint", "u", "state", "Clear the selected instance's taint"},
	{"move", "m", "state", "Move a state binding to a new address"},
	{"replace", "e", "state", "Plan replacements in the full workspace"},
	{"mark", "Space", "projects workspaces state targets", "Toggle selection of the current row"},
	{"select-visible", "Ctrl+A", "projects workspaces state targets", "Select all visible rows"},
	{"clear-targets", "0", "targets", "Clear all selected addresses"},
	{"modules", "m", "projects workspaces providers", "Browse modules and their consumers"},
	{"providers", "o", "projects workspaces modules", "Browse providers and their consumers"},
	{"scope", "s", "modules providers", "Choose a project or directory scope"},
	{"scan-issues", "!", "modules providers", "Inspect dependency scan issues"},
	{"cancel", "c", "runs", "Cancel a run or discard a pending plan"},
	{"retry", "r", "runs", "Retry a run or reload state"},
	{"resolve", "!", "runs", "Acknowledge a reconciled state write"},
	{"timeline", "t", "runs progress", "Switch to or from the runs timeline"},
	{"run-graph", "v", "runs progress", "Toggle the run's resource graph"},
	{"run-output", "o", "runs preview progress review", "Open Terraform output and toggle raw lines"},
	{"next-failure", "f", "runs", "Jump to the next failure in this group"},
	{"parent-run", "<", "runs", "Jump to the parent plan or run"},
	{"next-run", ">", "runs review", "Jump to the latest retry or apply"},
	{"all-groups", "*", "runs", "Toggle one group or all groups"},
	{"previous-group", "[", "runs", "Show the previous matching group"},
	{"next-group", "]", "runs", "Show the next matching group"},
	{"graph", "Ctrl+G", "projects workspaces modules providers state runs preview review graph", "Open or close a dependency graph"},
	{"graph-view", "v", "graph", "Toggle neighbors or the full graph"},
	{"graph-info", "i", "graph progress", "Inspect the selected graph node"},
	{"graph-workspace", "w", "graph", "Choose a workspace for this graph"},
	{"follow", "f", "progress", "Follow live resource activity"},
	{"filter-all", "4", "runs", "Include open and archived runs"},
	{"filter-open", "5", "runs", "Show open runs"},
	{"filter-archived", "6", "runs", "Show archived runs"},
	{"filter-active", "7", "runs", "Toggle the active jobs filter"},
	{"filter-review", "8", "runs", "Toggle the pending reviews filter"},
	{"filter-issues", "9", "runs", "Toggle the issues filter"},
	{"filter-time", "w", "runs", "Filter runs by recent activity"},
	{"filter-action", "x", "runs", "Filter runs by Terraform action"},
	{"filter-reset", "0", "runs", "Reset quick filters and keep text and sort"},
	{"sort-id", "Shift+I", "runs", "Sort by run ID"},
	{"sort-group", "Shift+G", "runs", "Sort by run group"},
	{"sort-target", "Shift+T", "runs", "Sort by target"},
	{"sort-action", "Shift+A", "runs", "Sort by Terraform action"},
	{"sort-status", "Shift+S", "runs", "Sort by run status"},
	{"sort-module", "Shift+M", "modules", "Sort by module source"},
	{"sort-provider", "Shift+N", "providers", "Sort by provider name"},
	{"sort-version", "Shift+V", "modules providers", "Sort by declared version constraint"},
	{"sort-locked", "Shift+K", "providers", "Sort by locked provider version"},
	{"sort-type", "Shift+T", "modules providers", "Sort by explicit or implicit use"},
	{"sort-latest", "Shift+L", "modules providers", "Sort by latest registry version"},
	{"sort-projects", "Shift+P", "modules providers", "Sort by project count"},
	{"sort-workspaces", "Shift+W", "modules providers", "Sort by workspace count"},
	{"sort-key", "Shift+K", "config", "Sort settings by key"},
	{"sort-source", "Shift+S", "config", "Sort settings by source"},
}

func bind(overrides map[string]string) (Keybindings, error) {
	if len(overrides) == 0 {
		return nil, nil
	}
	out := Keybindings{}
	used := map[string]string{}
	for _, s := range shortcuts {
		actual := s.key
		if value, ok := overrides[s.name]; ok {
			if value != s.key {
				actual = keyName(s.name, value)
				if actual == "" {
					return nil, fmt.Errorf("invalid or reserved key for %s (default %s)", s.name, s.key)
				}
			}
			delete(overrides, s.name)
		}
		for _, view := range strings.Fields(s.views) {
			id := view + " " + actual
			if view == "modules" && actual == "Shift+D" {
				return nil, fmt.Errorf("Shift+D is reserved for version sorting in modules")
			}
			if (view == "review" || view == "graph") && (actual == "[" || actual == "]") {
				return nil, fmt.Errorf("%s is reserved for navigation in %s", actual, view)
			}
			if other := used[id]; other != "" {
				return nil, fmt.Errorf("%s and %s both use %s in %s", other, s.name, actual, view)
			}
			used[id] = s.name
			if actual == s.key {
				continue
			}
			b, ok := out[view]
			if !ok {
				b = Bindings{map[string]string{}, map[string]string{}}
				out[view] = b
			}
			b.input[actual] = s.key
			b.labels[s.key] = actual
		}
	}
	for name := range overrides {
		return nil, fmt.Errorf("unknown action %q", name)
	}
	return out, nil
}

func keyName(action, s string) string {
	if strings.HasPrefix(action, "sort-") {
		if len(s) == 7 && strings.EqualFold(s[:6], "Shift+") && isLetter(s[6]) {
			return "Shift+" + strings.ToUpper(s[6:])
		}
		return ""
	}
	// Navigation, text entry, confirmation and cancellation stay available.
	if len(s) == 1 && strings.Contains("abcdefimnoprstuvwxyz0456789[]<>!*-_=.,;", s) {
		return s
	}
	if strings.HasPrefix(action, "filter-") {
		return ""
	}
	if len(s) == 6 && strings.EqualFold(s[:5], "Ctrl+") && isLetter(s[5]) && strings.Contains("ABEFGKNOPTVXY", strings.ToUpper(s[5:])) {
		return "Ctrl+" + strings.ToUpper(s[5:])
	}
	if len(s) >= 2 && (s[0] == 'F' || s[0] == 'f') {
		if n, err := strconv.Atoi(s[1:]); err == nil && n >= 1 && n <= 12 && strconv.Itoa(n) == s[1:] {
			return "F" + s[1:]
		}
	}
	return ""
}

func isLetter(b byte) bool { return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' }

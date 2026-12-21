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

var shortcuts = []struct{ name, key, views string }{
	{"plan", "p", "projects workspaces state targets"},
	{"apply", "a", "projects workspaces state targets runs"},
	{"destroy", "d", "projects workspaces state targets"},
	{"refresh", "r", "projects workspaces"},
	{"init", "i", "projects workspaces"},
	{"upgrade", "u", "projects workspaces"},
	{"validate", "v", "projects workspaces"},
	{"state", "s", "workspaces state"},
	{"targets", "b", "workspaces state runs review"},
	{"taint", "t", "state"},
	{"untaint", "u", "state"},
	{"move", "m", "state"},
	{"replace", "e", "state"},
	{"mark", "Space", "projects workspaces state targets"},
	{"select-visible", "Ctrl+A", "projects workspaces state targets"},
	{"clear-targets", "0", "targets"},
	{"modules", "m", "projects workspaces providers"},
	{"providers", "o", "projects workspaces modules"},
	{"scope", "s", "modules providers"},
	{"scan-issues", "!", "modules providers"},
	{"cancel", "c", "runs"},
	{"retry", "r", "runs"},
	{"resolve", "!", "runs"},
	{"timeline", "t", "runs progress"},
	{"run-graph", "v", "runs progress"},
	{"next-failure", "f", "runs"},
	{"parent-run", "<", "runs"},
	{"next-run", ">", "runs review"},
	{"all-groups", "*", "runs"},
	{"previous-group", "[", "runs"},
	{"next-group", "]", "runs"},
	{"graph", "Ctrl+G", "projects workspaces modules providers state runs preview review graph"},
	{"graph-view", "v", "graph"},
	{"graph-info", "i", "graph progress"},
	{"graph-workspace", "w", "graph"},
	{"follow", "f", "progress"},
	{"filter-all", "4", "runs"},
	{"filter-open", "5", "runs"},
	{"filter-archived", "6", "runs"},
	{"filter-active", "7", "runs"},
	{"filter-review", "8", "runs"},
	{"filter-issues", "9", "runs"},
	{"filter-time", "w", "runs"},
	{"filter-action", "x", "runs"},
	{"filter-reset", "0", "runs"},
	{"sort-id", "Shift+I", "runs"},
	{"sort-group", "Shift+G", "runs"},
	{"sort-target", "Shift+T", "runs"},
	{"sort-action", "Shift+A", "runs"},
	{"sort-status", "Shift+S", "runs"},
	{"sort-module", "Shift+M", "modules"},
	{"sort-provider", "Shift+N", "providers"},
	{"sort-version", "Shift+V", "modules providers"},
	{"sort-locked", "Shift+K", "providers"},
	{"sort-type", "Shift+T", "modules providers"},
	{"sort-latest", "Shift+L", "modules providers"},
	{"sort-projects", "Shift+P", "modules providers"},
	{"sort-workspaces", "Shift+W", "modules providers"},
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

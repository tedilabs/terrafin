package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTerminalKeybindings(t *testing.T) {
	home := t.TempDir()
	d := filepath.Join(home, ".config", "terrafin")
	if err := os.MkdirAll(d, 0700); err != nil {
		t.Fatal(err)
	}
	parse := func(yaml string) (Options, error) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(d, "config.yaml"), []byte("max-parallel: 7\nkeybindings:\n"+yaml+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		return Parse(nil, home, func(string) (string, bool) { return "", false })
	}
	o, err := parse(`  plan: a
  apply: p
  destroy: ctrl+e
  taint: z
  timeline: z
  targets: F4
  sort-status: Shift+B`)
	if err != nil || o.MaxParallel != 7 {
		t.Fatal(o, err)
	}
	for _, scope := range []string{"projects", "workspaces", "state", "targets"} {
		b := o.Keybindings[scope]
		if b.Input("a") != "p" || b.Input("p") != "a" || b.Label("d") != "Ctrl+E" || b.Input("d") != "" || b.Input("j") != "j" {
			t.Fatal(scope, b)
		}
	}
	if b := o.Keybindings["runs"]; b.Label("t") != "z" || b.Input("F4") != "b" || b.Input("Shift+B") != "Shift+S" {
		t.Fatal(b)
	}
	for _, bad := range []string{
		"  plan: d", "  plan: q", "  plan: Ctrl+C", "  plan: Shift+A", "  plan: A", "  plan: Enter",
		"  plan: /", "  plan: ':'", "  plan: Ctrl+I", "  plan: F13", "  plan: ~", "  plan: [z]",
		"  plan: z\n  plan: f", "  plan: z\n  apply: z", "  apply: c", "  targets: t", "  targets: Ctrl+G",
		"  sort-status: Shift+T", "  sort-status: z", "  sort-version: Shift+K", "  filter-time: F1",
		"  plan: SECRET", "  typo: f", "  - plan: z", "  plan: {key: p}", "  plan: j", "  plan: 1",
	} {
		if _, err := parse(bad); err == nil || strings.Contains(err.Error(), "SECRET") {
			t.Errorf("invalid setting %q: %v", bad, err)
		}
	}
	if _, err := parse("  plan: d"); err == nil || !strings.Contains(err.Error(), "plan") || !strings.Contains(err.Error(), "destroy") {
		t.Error("collision should identify both actions", err)
	}
}

func TestBindingTable(t *testing.T) {
	seen := map[string]bool{}
	for _, s := range shortcuts {
		if seen[s.name] {
			t.Errorf("duplicate action %s", s.name)
		}
		seen[s.name] = true
		override := "F12"
		switch {
		case strings.HasPrefix(s.name, "sort-"):
			override = "Shift+Z"
		case strings.HasPrefix(s.name, "filter-"):
			override = "z"
		}
		bindings, err := bind(map[string]string{s.name: override})
		if err != nil {
			t.Fatal(s.name, err)
		}
		for _, view := range strings.Fields(s.views) {
			b := bindings[view]
			if b.Label(s.key) != override || b.Input(s.key) != "" || b.Input(override) != s.key {
				t.Error("missing binding", view, s.name)
			}
		}
	}
}

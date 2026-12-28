package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestOptions(t *testing.T) {
	home := t.TempDir()
	empty := func(string) (string, bool) { return "", false }
	o, err := Parse(nil, home, empty)
	defaults := Settings{MaxParallel: 10, LimitSource: SourceDefault, LockTimeout: 30 * time.Second, RetentionDays: 30, ArchiveAfter: 12 * time.Hour}
	if err != nil || o.All || o.Resume || o.NerdFont || !o.MouseCopy || o.Settings != defaults {
		t.Fatal(o, err)
	}
	file := filepath.Join(home, ".config", "terrafin", "config.yaml")
	if err = os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		t.Fatal(err)
	}
	write := func(s string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("max-parallel: 7\nlock-timeout: 3s\nlog-retention-days: 5\n")
	env := func(k string) (string, bool) { return "2", k == "TERRAFIN_MAX_PARALLEL" }
	for _, c := range []struct {
		args   string
		max    int
		source Source
		all    bool
	}{
		{"-a --max-parallel 3", 3, SourceCLI, true}, {"--all", 2, SourceEnv, true}, {"", 2, SourceEnv, false},
	} {
		o, err = Parse(strings.Fields(c.args), home, env)
		want := defaults
		want.MaxParallel, want.LimitSource = c.max, c.source
		want.LockTimeout, want.RetentionDays = 3*time.Second, 5
		if err != nil || o.Settings != want || o.All != c.all {
			t.Errorf("%v: %+v %v", c, o, err)
		}
	}
	o, err = Parse(nil, home, empty)
	if err != nil || o.MaxParallel != 7 || o.LimitSource != SourceFile {
		t.Fatal(o, err)
	}
	for _, s := range []string{"--mouse-copy=unknown", "--nerd-font=unknown", "-a --resume", "--archive-after -1s", "--archive-after=5", "--archive-after 120h", "--max-parallel=0", "--lock-timeout=0", "--log-retention-days=-1", "unexpected", "--other"} {
		if _, err = Parse(strings.Fields(s), home, empty); err == nil {
			t.Error(s)
		}
	}
	for _, data := range []string{"mouse-copy: SECRET", "nerd-font: SECRET", "bad: SECRET", "max-parallel: SECRET", "lock-timeout: 77", "max-parallel: 1\nmax-parallel: 2", "log-retention-days: 0", "---\nmax-parallel: 2\n---\nmax-parallel: 3"} {
		write(data)
		if _, err = Parse(nil, home, empty); err == nil || strings.Contains(err.Error(), "SECRET") {
			t.Fatalf("invalid config: %v", err)
		}
	}
	for _, s := range []string{"--help", "--version"} {
		if _, err = Parse([]string{s}, home, empty); err != nil {
			t.Fatal(err)
		}
	}
}

func TestTerminalOptions(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".config/terrafin")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte("nerd-font: true\nmouse-copy: false\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args, env    string
		icons, mouse bool
		source       Source
	}{
		{"", "", true, false, SourceFile},
		{"--resume", "true", true, true, SourceEnv},
		{"--nerd-font --mouse-copy", "false", true, true, SourceCLI},
		{"--nerd-font=false --mouse-copy=false -a", "true", false, false, SourceCLI},
	} {
		o, err := Parse(strings.Fields(tc.args), home, func(k string) (string, bool) {
			return tc.env, (k == "TERRAFIN_NERD_FONT" || k == "TERRAFIN_MOUSE_COPY") && tc.env != ""
		})
		if err != nil || o.NerdFont != tc.icons || o.MouseCopy != tc.mouse || o.source("mouse-copy") != tc.source || o.Settings != Defaults() {
			t.Error(tc, o, err)
		}
	}
}

func TestArchiveAfter(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".config/terrafin")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte("archive-after: 90m\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args, env string
		want      time.Duration
	}{
		{"", "", 90 * time.Minute}, {"--resume", "30m", 30 * time.Minute}, {"--archive-after 0s", "20m", 0},
		{"--resume --archive-after 2h", "1h", 2 * time.Hour},
	} {
		o, err := Parse(strings.Fields(tc.args), home, func(k string) (string, bool) { return tc.env, k == "TERRAFIN_ARCHIVE_AFTER" && tc.env != "" })
		if err != nil || o.ArchiveAfter != tc.want {
			t.Error(tc, o, err)
		}
	}
}

func TestRuntimeEntries(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".config", "terrafin")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	data := "max-parallel: 3\nlock-timeout: 9s\narchive-after: 12h\nnerd-font: true\nkeybindings:\n  plan: p\n  apply: ctrl+e\n"
	if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"TERRAFIN_MAX_PARALLEL": "8", "TERRAFIN_LOCK_TIMEOUT": "90s", "TERRAFIN_NERD_FONT": "true"}
	o, err := Parse([]string{"--max-parallel=10", "--nerd-font=false", "--resume"}, home, func(k string) (string, bool) { v, ok := env[k]; return v, ok })
	if err != nil {
		t.Fatal(err)
	}
	if o.LimitSource != SourceCLI {
		t.Fatal(o.LimitSource)
	}
	entries := map[string]Entry{}
	for _, e := range o.Entries() {
		if e.Key == "" || e.Default == "" || e.Effective == "" || e.Source == "" || e.Description == "" || entries[e.Key].Key != "" {
			t.Fatalf("invalid or duplicate entry %+v", e)
		}
		entries[e.Key] = e
	}
	if len(entries) != 6+len(shortcuts) {
		t.Fatalf("got %d options", len(entries))
	}
	for _, s := range shortcuts {
		e := entries["keybindings."+s.name]
		if e.Default != s.key || e.Views != s.views || e.Env != "" {
			t.Errorf("binding %+v", e)
		}
	}
	for _, tc := range []struct{ key, def, value, source, env string }{
		{"max-parallel", "10", "10", "CLI_OPT", "TERRAFIN_MAX_PARALLEL"},
		{"nerd-font", "false", "false", "CLI_OPT", "TERRAFIN_NERD_FONT"},
		{"mouse-copy", "true", "true", "DEFAULT", "TERRAFIN_MOUSE_COPY"},
		{"archive-after", "12h", "12h", "CONFIG_FILE", "TERRAFIN_ARCHIVE_AFTER"},
		{"lock-timeout", "30s", "1m30s", "ENV_VAR", "TERRAFIN_LOCK_TIMEOUT"},
		{"log-retention-days", "30", "30", "DEFAULT", "TERRAFIN_LOG_RETENTION_DAYS"},
		{"keybindings.plan", "p", "p", "CONFIG_FILE", ""},
		{"keybindings.apply", "a", "Ctrl+E", "CONFIG_FILE", ""},
		{"keybindings.graph", "Ctrl+G", "Ctrl+G", "DEFAULT", ""},
	} {
		got := entries[tc.key]
		if got.Default != tc.def || got.Effective != tc.value || string(got.Source) != tc.source || got.Env != tc.env {
			t.Errorf("%s: got %+v", tc.key, got)
		}
	}
}

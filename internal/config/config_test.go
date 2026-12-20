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
	if err != nil || o.All || o.Resume || o.NerdFont || o.Settings != (Settings{10, 30 * time.Second, 30, 12 * time.Hour}) {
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
		args string
		max  int
		all  bool
	}{
		{"-a --max-parallel 3", 3, true}, {"--all", 2, true}, {"", 2, false},
	} {
		o, err = Parse(strings.Fields(c.args), home, env)
		if err != nil || o.Settings != (Settings{c.max, 3 * time.Second, 5, 12 * time.Hour}) || o.All != c.all {
			t.Errorf("%v: %+v %v", c, o, err)
		}
	}
	o, err = Parse(nil, home, empty)
	if err != nil || o.MaxParallel != 7 {
		t.Fatal(o, err)
	}
	for _, s := range []string{"--nerd-font=unknown", "-a --resume", "--archive-after -1s", "--archive-after=5", "--archive-after 120h", "--max-parallel=0", "--lock-timeout=0", "--log-retention-days=-1", "unexpected", "--other"} {
		if _, err = Parse(strings.Fields(s), home, empty); err == nil {
			t.Error(s)
		}
	}
	for _, data := range []string{"nerd-font: SECRET", "bad: SECRET", "max-parallel: SECRET", "lock-timeout: 77", "max-parallel: 1\nmax-parallel: 2", "log-retention-days: 0", "---\nmax-parallel: 2\n---\nmax-parallel: 3"} {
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

func TestTerminalIcons(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".config/terrafin")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte("nerd-font: true\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args, env string
		want      bool
	}{
		{"", "", true}, {"--resume", "false", false}, {"--nerd-font", "false", true},
		{"--nerd-font=false -a", "true", false},
	} {
		o, err := Parse(strings.Fields(tc.args), home, func(k string) (string, bool) { return tc.env, k == "TERRAFIN_NERD_FONT" && tc.env != "" })
		if err != nil || o.NerdFont != tc.want || o.Settings != Defaults() {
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

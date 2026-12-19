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
	if err != nil || o.All || o.Resume || o.Settings != (Settings{10, 30 * time.Second, 30}) {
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
		if err != nil || o.Settings != (Settings{c.max, 3 * time.Second, 5}) || o.All != c.all {
			t.Errorf("%v: %+v %v", c, o, err)
		}
	}
	o, err = Parse(nil, home, empty)
	if err != nil || o.MaxParallel != 7 {
		t.Fatal(o, err)
	}
	for _, s := range []string{"-a --resume", "--resume --lock-timeout 2s", "--max-parallel=0", "--lock-timeout=0", "--log-retention-days=-1", "unexpected", "--other"} {
		if _, err = Parse(strings.Fields(s), home, empty); err == nil {
			t.Error(s)
		}
	}
	for _, data := range []string{"bad: SECRET", "max-parallel: SECRET", "lock-timeout: 77", "max-parallel: 1\nmax-parallel: 2", "log-retention-days: 0", "---\nmax-parallel: 2\n---\nmax-parallel: 3"} {
		write(data)
		if _, err = Parse(nil, home, empty); err == nil || strings.Contains(err.Error(), "SECRET") {
			t.Fatalf("invalid config: %v", err)
		}
	}
	for _, s := range []string{"--help", "--version", "--resume"} {
		if _, err = Parse([]string{s}, home, empty); err != nil {
			t.Fatal(err)
		}
	}
}

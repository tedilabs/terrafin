package main

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// Run the real entry point in a child so the test sees the exit status,
// help text and non-terminal behavior exactly as a shell would.
func TestMain(m *testing.M) {
	if os.Getenv("TERRAFIN_TEST_CLI") == "1" {
		main()
		return
	}
	os.Exit(m.Run())
}

func TestNonInteractiveCLI(t *testing.T) {
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args string
		want string
		code int
	}{
		{"-h", "Open Runs without scanning projects", 0},
		{"--help", "terrafin -a, --all", 0},
		{"--version", "terrafin " + version, 0},
		{"--missing", "flag provided but not defined", 1},
		{"--resume -a", "cannot be combined with --all", 1},
		{"--lock-timeout=0s", "positive duration", 1},
		{"", "interactive terminal is required", 1},
		{"--all", "interactive terminal is required", 1},
		{"--resume", "interactive terminal is required", 1},
	} {
		t.Run(tc.args, func(t *testing.T) {
			home := t.TempDir()
			cmd := exec.CommandContext(t.Context(), bin, strings.Fields(tc.args)...)
			cmd.Env = []string{"HOME=" + home, "TERRAFIN_TEST_CLI=1", "GORACE=atexit_sleep_ms=0"}
			cmd.Dir = home
			out, err := cmd.CombinedOutput()
			if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != tc.code || !strings.Contains(string(out), tc.want) {
				t.Fatalf("terrafin %s returned %v, output %q", tc.args, err, out)
			}
			files, err := os.ReadDir(home)
			if err != nil || len(files) != 0 {
				t.Fatalf("unexpected files in user home %v, %v", files, err)
			}
		})
	}
}

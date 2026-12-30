package main

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tedilabs/terrafin/internal/daemon"
)

// Exercise the packaged binary and real Terraform through a private PTY.
// This is opt-in because it requires tmux and waits for normal daemon shutdown.
func TestTerminalWorkflow(t *testing.T) {
	if os.Getenv("TERRAFIN_SMOKE") != "1" {
		t.Skip("run make smoke")
	}
	for _, tool := range []string{"git", "tmux", "terraform"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Fatal(err)
		}
	}
	bin, err := filepath.Abs("../../bin/terrafin")
	if err != nil {
		t.Fatal(err)
	}
	fixture, err := os.ReadFile("../../examples/demo/main.tf")
	if err != nil {
		t.Fatal(err)
	}
	// Use short Unix socket paths even on systems with long TMPDIR values.
	dir, err := os.MkdirTemp("/tmp", "terrafin-pty-")
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(dir, "home")
	socket := filepath.Join(dir, "tmux")
	repo := filepath.Join(dir, "harbor")
	root := filepath.Join(repo, "api")
	t.Cleanup(func() {
		if _, err := os.Lstat(filepath.Join(daemon.Dir(home), "core.sock")); !os.IsNotExist(err) {
			t.Errorf("daemon still active, keeping isolated files in %s", dir)
			return
		}
		if err := os.RemoveAll(dir); err != nil {
			t.Error(err)
		}
	})
	for _, path := range []string{home, filepath.Join(repo, "gateway"), filepath.Join(root, "terraform.tfstate.d/dev"), filepath.Join(root, "terraform.tfstate.d/prod")} {
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	write := func(file string, data []byte) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(repo, filepath.Dir(file)), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(repo, file), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("api/main.tf", fixture)
	write("gateway/main.tf", fixture)
	write("gateway/providers.tf", []byte(`terraform {
  required_providers {
    cloud = { source = "example/cloud", version = "~> 1.2" }
  }
}
provider "cloud" { alias = "west" }
`))
	write("gateway/.terraform.lock.hcl", []byte(`provider "registry.terraform.io/example/cloud" { version = "1.2.3" }`))
	write("gateway/modules.tf", []byte(`module "web" {
  source = "example/network/aws"
  version = "1.2.3"
}
module "worker" {
  source = "registry.terraform.io/example/network/aws"
  version = "1.2.3"
  count = 0
}
`))
	write("gateway/.terraform/modules/modules.json", []byte(`{"Modules":[
  {"Key":"web","Source":"registry.terraform.io/example/network/aws","Version":"1.2.3","Dir":".terraform/modules/web"},
  {"Key":"worker","Source":"registry.terraform.io/example/network/aws","Version":"1.2.3","Dir":".terraform/modules/worker"}
]}`))
	for _, name := range []string{"web", "worker"} {
		pkg := "gateway/.terraform/modules/" + name
		write(pkg+"/main.tf", []byte(`module "labels" { source = "./labels" }`))
		write(pkg+"/labels/main.tf", []byte(`provider "random" {}`))
	}
	write("api/terraform.tfvars", []byte("service = \"api\"\n"))
	write("api/dev.tfvars", []byte("zones = [\"west\"]\n"))

	// Exercise the offline registry indication without calling a public service.
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer proxy.Close()
	command := func(name string, args ...string) *exec.Cmd {
		cmd := exec.CommandContext(t.Context(), name, args...)
		cmd.Env = []string{"HOME=" + home, "PATH=" + os.Getenv("PATH"), "LANG=en_US.UTF-8", "TERM=xterm-256color", "CHECKPOINT_DISABLE=1", "HTTPS_PROXY=" + proxy.URL}
		return cmd
	}
	if out, err := command("git", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	tmux := func(args ...string) (string, error) {
		out, err := command("tmux", append([]string{"-S", socket, "-f", "/dev/null"}, args...)...).CombinedOutput()
		return string(out), err
	}
	must := func(args ...string) {
		t.Helper()
		if out, err := tmux(args...); err != nil {
			t.Fatal(args, err, out)
		}
	}
	defer func() { _, _ = tmux("kill-server") }()
	wait := func(check func() bool, issue func() string) {
		t.Helper()
		deadline := time.Now().Add(45 * time.Second)
		for !check() {
			if time.Now().After(deadline) {
				t.Fatal(issue())
			}
			time.Sleep(60 * time.Millisecond)
		}
	}
	show := func(keys, want string) {
		t.Helper()
		if keys != "" {
			must(append([]string{"send-keys", "-t", "ui"}, strings.Fields(keys)...)...)
		}
		var pane string
		wait(func() bool {
			pane, _ = tmux("capture-pane", "-t", "ui", "-p")
			return strings.Contains(pane, want)
		}, func() string { return "expected " + want + " after " + keys + "\n" + pane })
	}
	detach := func() {
		t.Helper()
		must("send-keys", "-t", "ui", "q")
		wait(func() bool { _, err := tmux("has-session", "-t", "ui"); return err != nil }, func() string { return "UI did not detach" })
	}

	// Some tmux builds advertise screen-256color even with OSC 52 enabled.
	must("new-session", "-d", "-s", "ui", "-x", "80", "-y", "24", "-c", root, "env", "TERM=screen-256color", bin, "-a", "--max-parallel=10")
	show("", "gateway")
	out, err := command(bin, "--version").Output()
	if err != nil {
		t.Fatal(err)
	}
	show("", "terrafin  "+strings.TrimPrefix(strings.TrimSpace(string(out)), "terrafin "))
	show("", "PROJECTS ▶ harbor ▶")
	show("", "? Help")
	show(": co Tab", "› :config")
	show("Enter", "Source  CLI_OPT")
	show("", "TERRAFIN_MAX_PARALLEL")
	// Capture OSC 52 in this detached server. Drag over the first key at 80×24.
	must("set-option", "-s", "set-clipboard", "on")
	must("send-keys", "-t", "ui", "-l", "\x1b[<0;5;4M\x1b[<32;16;4M\x1b[<0;16;4m")
	show("", "y Copy  Esc Clear selection")
	if buffers, err := tmux("list-buffers"); err != nil || buffers != "" {
		t.Fatal("drag changed the clipboard", buffers, err)
	}
	show("y", "Copy sent to terminal")
	if copied, err := tmux("save-buffer", "-"); err != nil || copied != "max-parallel" {
		t.Fatal("unexpected selection", copied, err)
	}
	show("K", "KEY↑")
	show("K", "KEY↓")
	show("S", "SOURCE↑")
	show("S", "SOURCE↓")
	show("Escape", "2 Projects")
	show(":", "╭─ Command ")
	show("m", "Tab Complete")
	show("o Tab", "› :modules")
	show("Enter", "Modules · 2")
	show("", "example/network/aws")
	show("", "TYPE")
	show("", "EXPLICIT")
	show("", "IMPLICIT")
	show("", "VERSION")
	show("", "LATEST")
	show("", "Latest unavailable")
	show("", "Ctrl+R to retry")
	show("?", "Shift+T")
	show("", "Shift+L")
	show("", "Shift+W")
	show("Escape", "Enter Consumers")
	show("Enter", "module.web, module.worker")
	show("", "1 project · 1 workspace")
	show("Escape", "Enter Consumers")
	show("s", "Choose scope")
	show("Escape", "Enter Consumers")
	show("o", "Providers · 3")
	show("", "LOCKED")
	show("", "example/cloud")
	show("", "~> 1.2")
	show("", "1.2.3")
	show("", "built-in")
	show("", "Latest unavailable")
	show("Enter", "provider.cloud.west")
	show("", "Locked 1.2.3")
	show("Escape", "Enter Consumers")
	show("/ implicit Enter", "Providers · 1")
	show("Enter", "module.web.module.labels.provider.random")
	show("", "module.worker.module.labels.provider.random")
	show("Escape", "Esc Clear")
	show("Escape", "Providers · 3")
	show("m", "Modules · 2")
	show("Escape", "2 Projects")
	show("Enter", "0 managed")
	show("C-g", "Workspace links · 1 node")
	show("Tab", "Configuration · 1 node")
	show("", "terraform_data.replica")
	show("v", "v Diagram")
	show("Tab", "Module calls · 1 node")
	show("BTab", "v Diagram")
	show("C-g", "0 managed")
	show("j Space j 3 2 / BSpace Enter :wo Enter C-r", "Projects reloaded")
	show("", "outside selection")
	show("p", "Start 1 plan")
	show("", "dev.tfvars")
	if screen, err := tmux("capture-pane", "-t", "ui", "-p"); err != nil || strings.Contains(screen, "prod") {
		t.Fatal("details changed the marked plan target", err, screen)
	}
	show("C-c", "outside selection")
	show("1 h p", "All 3 workspaces")
	show("Escape", "p Plan all")
	show("2", "outside selection")
	show("Escape", "Space Select")
	show("Escape", "2 Projects")
	show("p", "All 3 workspaces")
	show("", "2 Projects")
	show("", "i Details")
	show("i", "dev.tfvars")
	show("i", "i Details")
	show("Tab Enter", "3 review")
	show("", "o Output")
	show("o", "Terraform output")
	show("", "Plan:")
	show("o", "Raw output")
	show("/ planned_change Enter", "/planned_change ─╮")
	show("", "─ May contain secrets")
	show("", "Esc Clear filter")
	show("Escape", "/ Find")
	show("Escape", "[5 OPEN]")
	show("v", "Run graph")
	show("", "planned")
	show("", "Fields")
	show("v", "[5 OPEN]")
	show("", ":parallel 10")
	show(":pa Tab 2 0 Left DC", ":parallel 2 ")
	show("Enter", "Change run limit")
	show("Tab Enter", ":parallel 2")
	show("a", "0 included")
	show("C-g", "Saved changes ·")
	show("", "terraform_data.replica[")
	show("Tab", "Workspace links ·")
	show("", "· plan #")
	show("q", "0 included")
	show("Escape", "[5 OPEN]")
	show("1 h", "Review plans before applying")
	// The explorer hint already mentions "Review plans" before lookup finishes.
	show("a", "[ Review plans ]")
	show("", "1 Explorer")
	show("Tab", "› [ Enter Review plans ]")
	show("Enter", "0 included")
	show("j Enter", "dev.tfvars")
	show("Space", "1 included")
	show("Enter", "Space Exclude")
	// Sending another key before the terminal decodes Escape produces Alt.
	show("Escape", "1 included")
	show("Tab", "1 selected")
	show("Enter", "Succeeded")
	state, err := os.ReadFile(filepath.Join(root, "terraform.tfstate.d/dev/terraform.tfstate"))
	if err != nil || !bytes.Contains(state, []byte("west")) || !bytes.Contains(state, []byte("dev")) {
		t.Fatal("missing workspace-specific state", err)
	}
	for _, file := range []string{"terraform.tfstate", "terraform.tfstate.d/prod/terraform.tfstate", ".terraform/environment"} {
		if _, err := os.Lstat(filepath.Join(root, file)); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("unexpected write", file, err)
		}
	}
	detach()
	// The new terminal can use its own bindings against the running daemon.
	dirConfig := filepath.Join(home, ".config", "terrafin")
	if err := os.MkdirAll(dirConfig, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dirConfig, "config.yaml"), []byte(`keybindings:
  plan: Ctrl+P
  apply: y
  state: n
  targets: F5
  taint: z
  untaint: Ctrl+T
  filter-review: e
  sort-status: Shift+B
`), 0600); err != nil {
		t.Fatal(err)
	}
	must("new-session", "-d", "-s", "ui", "-x", "118", "-y", "29", "-c", home, bin, "--resume")
	show("", "apply #2")
	show("", "[5 OPEN]")
	show("", ":parallel 2")
	show(":config Enter", "Source  RUNTIME")
	show("", "This terminal requested 10 (DEFAULT)")
	show("/ keybindings.plan Enter", "Effective  Ctrl+P")
	show("", "Source  CONFIG_FILE")
	show("Escape", "log-retention-days")
	show("Escape", "[5 OPEN]")
	show("3 o", "Apply complete!")
	show("o", "Raw output")
	show("/ apply_complete Enter", "/apply_complete ─╮")
	show("q", "3 Log")
	show("2", "[5 OPEN]")
	show("v", "Run graph")
	show("", "done")
	show("Enter", "Resource · Esc back")
	show("Escape", "Enter Details")
	show("v", "[5 OPEN]")
	show("3 / Succeeded Enter", "/Succeeded")
	show("Escape", "Applying the reviewed plan")
	show("Escape", "e Reviews (2)")
	show("e", "[e REVIEW]")
	show("", "2 Runs · 2")
	show("c", "Discard review")
	show("Tab Enter", "2 Runs · 1")
	show("c", "Discard review")
	show("Tab Enter", "No pending reviews")
	show("0", "2 Runs · 4")
	show("w", "1 15m")
	show("3", "[w 1h]")
	show("x 1 2", "[2 Apply]")
	show("1 Enter", "2 Runs · 1")
	show("", "[x Apply]")
	show("x 0", "[0 Any]")
	show("q", "[x Apply]")
	show("0", "2 Runs · 4")
	show("g", "apply #2")
	show("t", "Timeline · G4")
	show("?", "Next failure in the current group")
	show("", "Shift+G")
	show("", "Shift+B")
	show("Escape", "Timeline · G4")
	show("[", "Timeline · G1")
	show("]", "apply #2")
	show("*", "Timeline · All groups")
	show("t", "2 Runs · 4")
	show("C-l", "Open recorded project")
	show("Tab Enter", "Workspace  /  dev")
	show("", "1 managed")
	show("C-w", "cached")
	show("1", "Esc List")
	show("", "Ctrl+P Plan")
	show("n", "terraform_data.replica")
	show("", "memory only")
	show("z", "Type taint api/dev")
	show("taint Space api/dev Tab Enter", "Ctrl+T Untaint")
	show("", "tainted")
	show("C-t", "Type untaint api/dev")
	show("untaint Space api/dev Tab Enter", "z Taint")
	state, err = os.ReadFile(filepath.Join(root, "terraform.tfstate.d/dev/terraform.tfstate"))
	if err != nil || bytes.Contains(state, []byte("tainted")) || !bytes.Contains(state, []byte("west")) {
		t.Fatal("untaint did not restore the managed instance", err)
	}
	show("?", "Forget one binding and keep the object")
	show("Escape", "terraform_data.replica")
	show("r", "return to Workspaces first")
	show(":for Tab", "Enter Review · Esc Cancel")
	show("Enter", "Esc Keep pending")
	show("Escape", "pending · Enter Inspect · c Discard")
	show("c", "Discard review")
	show("Tab Enter", "Review discarded")
	after, err := os.ReadFile(filepath.Join(root, "terraform.tfstate.d/dev/terraform.tfstate"))
	if err != nil || !bytes.Equal(state, after) {
		t.Fatal("dismissing a forget preview changed the state", err)
	}

	show("C-l", "Workspace  /  dev")
	show("F5", "Targets  /  State")
	show("Space d", "1 target · 1 new")
	show("Tab Enter", "Enter Inspect")
	show("Enter", "Additional changes (0)")
	show("Space", "Type api/dev")
	show("api/dev Tab Enter", "1 included")
	show("Tab", "Target addresses (1)")
	show("Enter", "Succeeded")
	write("api/dev.tfvars", []byte("zones = [\"east\", \"west\"]\n"))
	show("C-l", "Workspace  /  dev")
	show("C-p", "1 review")
	show("F5", "Targets  /  Plan #")
	show("/ east Enter Space y", "1 target · 1 new")
	show("Tab Enter", "Enter Inspect")
	show("Enter", "Additional changes (0)")
	show("Space Tab", "Target addresses (1)")
	show("Enter", "Succeeded")
	after, err = os.ReadFile(filepath.Join(root, "terraform.tfstate.d/dev/terraform.tfstate"))
	if err != nil || bytes.Contains(after, []byte("west")) || !bytes.Contains(after, []byte("east")) {
		t.Fatal("targeted apply did not limit creation to east", err)
	}
	show("", "stale")
	detach()
	wait(func() bool {
		_, err := os.Lstat(filepath.Join(daemon.Dir(home), "core.sock"))
		return os.IsNotExist(err)
	}, func() string { return "daemon did not exit after the last review was discarded" })
}

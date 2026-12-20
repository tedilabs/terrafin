package terraform

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

const testHelper = ".terraform.d/plugins/terraform-credentials-tfvault"

func installHelper(t *testing.T, home, name, script string) {
	t.Helper()
	write(t, home, name, "#!/bin/sh\n"+script)
	if err := os.Chmod(filepath.Join(home, name), 0700); err != nil {
		t.Fatal(err)
	}
}

func TestHostedCredentialsHelper(t *testing.T) {
	r, root, server := hostedFixture(t, "cloud", `tags=["network"]`)
	home := r.get("HOME")
	cfg, err := os.ReadFile(r.cliFiles()[0])
	if err != nil {
		t.Fatal(err)
	}
	write(t, home, ".terraformrc", strings.Replace(string(cfg),
		`credentials "example.invalid" { token="mock" }`,
		`credentials_helper "tfvault" { args=["--profile", "ops team"] }`, 1))
	r.Env = slices.DeleteFunc(r.Env, func(s string) bool { return strings.HasPrefix(s, "TF_CLI_CONFIG_FILE=") })
	r.Env = append(r.Env, "TFVAULT_CONFIG="+filepath.Join(home, "settings"))
	installHelper(t, home, testHelper, `
[ "$#" = 4 ] && [ "$1" = --profile ] && [ "$2" = "ops team" ] && [ "$3" = get ] && [ "$4" = example.invalid ] || exit 2
[ "$TFVAULT_CONFIG" = "$HOME/settings" ] || exit 3
cat "$HOME/reply"
`)
	write(t, home, "reply", `{"token":"mock"}`)
	ctx := t.Context()
	targets, err := r.List(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	if len(targets) != 2 {
		t.Fatalf("expected two hosted workspaces, got %d", len(targets))
	}
	// Require the same credentials in both our API client and the real CLI.
	log := func(string) {}
	plan, err := r.Prepare(ctx, Job{Target: targets[0], Action: Plan}, log)
	if err != nil || plan.Review == nil {
		t.Fatal("plan", err)
	}
	write(t, home, "reply", `{"token":"different-profile"}`)
	if err = r.CheckReviews(ctx, []*Review{plan.Review}); err == nil || !strings.Contains(err.Error(), "credentials changed") || strings.Contains(err.Error(), "different-profile") {
		t.Fatal("accepted a different helper identity", err)
	}
	write(t, home, "reply", `{"token":"mock"}`)
	if err = r.CheckReviews(ctx, []*Review{plan.Review}); err != nil {
		t.Fatal("matching credentials should retain their review", err)
	}
	if _, err := r.Commit(ctx, plan.Review, "", log); err != nil {
		t.Fatal("apply", err)
	}

	server.Lock()
	server.owner = "holder"
	server.Unlock()
	unlock := Job{Target: targets[0], Action: Unlock, Destination: "example/network-dev"}
	preview, err := r.Prepare(ctx, unlock, log)
	if err != nil {
		t.Fatal(err)
	}
	write(t, home, "reply", `{"token":"rotated"}`)
	_, err = r.Commit(ctx, preview.Review, preview.Review.Challenge, log)
	if err == nil || !strings.Contains(err.Error(), "credentials changed") {
		t.Fatalf("expected to reject a changed helper credential, got %v", err)
	}
	server.Lock()
	defer server.Unlock()
	if server.unlocks > 0 || len(server.states) != 1 {
		t.Fatal("unexpected backend changes")
	}
}

func TestCredentialsHelperPrecedence(t *testing.T) {
	home := t.TempDir()
	r := Runner{Env: []string{"HOME=" + home}}
	write(t, home, ".terraformrc", `credentials_helper "tfvault" {}`)
	write(t, home, ".terraform.d/credentials.tfrc.json", `{"credentials":{"example.invalid":{"token":"login"}}}`)
	installHelper(t, home, testHelper, `
echo called > "$HOME/called"
echo '{"token":"wrong"}'
`)
	check := func(want string) {
		t.Helper()
		token, err := r.token(t.Context(), "example.invalid")
		if err != nil || token != want {
			t.Fatal("wrong credential source", err)
		}
	}
	check("login")
	r.Env = append(r.Env, "TF_TOKEN_example_invalid=terminal")
	check("terminal")
	if _, err := os.Stat(filepath.Join(home, "called")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("helper called despite explicit credentials")
	}

	// tfvault exec supplies its own config and skips default login files.
	r.Env = []string{"HOME=" + home, "PWD=" + home, "TF_CLI_CONFIG_FILE=custom.tfrc.json"}
	write(t, home, "custom.tfrc.json", `{"credentials_helper":{"tfvault":{"args":["--profile","prod"]}}}`)
	installHelper(t, home, testHelper, `
[ "$*" = "--profile prod get example.invalid" ] || exit 1
echo '{"token":"profile"}'
`)
	check("profile")
}

func TestCredentialsHelperFailures(t *testing.T) {
	home := t.TempDir()
	r := Runner{Env: []string{"HOME=" + home, "PATH=" + home}}
	write(t, home, ".terraformrc", `credentials_helper "tfvault" {}`)
	expect := func(want string) {
		t.Helper()
		token, err := r.token(t.Context(), "example.invalid")
		if token != "" || err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "PRIVATE") {
			t.Fatalf("expected a redacted %q error", want)
		}
	}
	installHelper(t, home, filepath.Base(testHelper), `echo '{"token":"untrusted"}'`)
	expect("not found")
	plugin := filepath.Join(".terraform.d/plugins", runtime.GOOS+"_"+runtime.GOARCH, filepath.Base(testHelper))
	installHelper(t, home, plugin, `[ "$*" = "get example.invalid" ] && echo '{}'`)
	expect("no credentials")
	installHelper(t, home, plugin, `echo PRIVATE >&2; echo '{"token":"PRIVATE"}'; exit 1`)
	expect("failed")
	installHelper(t, home, plugin, `echo PRIVATE`)
	expect("invalid")
	installHelper(t, home, plugin, `printf '%080000d' 1`)
	expect("too large")
	// A helper may report a broken pipe after the reader enforces its limit.
	installHelper(t, home, plugin, `printf '%080000d' 1; exit 1`)
	expect("too large")
	write(t, home, ".terraformrc", `credentials_helper "tfvault" { args = [null] }`)
	expect("args")
	write(t, home, ".terraformrc", `credentials_helper "../PRIVATE" {}`)
	expect("name")
}

func TestCredentialsHelperCancellation(t *testing.T) {
	home := t.TempDir()
	r := Runner{Env: []string{"HOME=" + home}}
	write(t, home, ".terraformrc", `credentials_helper "tfvault" {}`)
	// An installed helper can start a password manager of its own.
	installHelper(t, home, testHelper, `
(echo ready > "$HOME/child-ready"; /bin/sleep 0.5; echo done > "$HOME/child-finished") &
wait
`)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	go func() {
		for ctx.Err() == nil {
			if _, err := os.Stat(filepath.Join(home, "child-ready")); err == nil {
				cancel()
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()
	_, err := r.token(ctx, "example.invalid")
	if !errors.Is(err, context.Canceled) {
		t.Fatal("helper did not stop on cancellation", err)
	}
	if _, err := os.Stat(filepath.Join(home, "child-finished")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the password manager kept running after the helper was canceled")
	}
}

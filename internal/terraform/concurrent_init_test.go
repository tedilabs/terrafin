package terraform

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestConcurrentWorkspaceInit(t *testing.T) {
	r, root, _ := hostedFixture(t, "remote", `prefix="network-"`)
	file := r.cliFiles()[0]
	cfg, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Dir(file), filepath.Base(file), strings.Replace(string(cfg),
		`credentials "example.invalid" { token="mock" }`, `credentials_helper "tfvault" {}`, 1))
	installHelper(t, r.get("HOME"), testHelper, `echo '{"token":"mock"}'`)
	targets, err := r.List(t.Context(), root)
	if err != nil || len(targets) != 2 {
		t.Fatal("workspace discovery", err)
	}
	tf, err := r.binary()
	if err != nil {
		t.Fatal(err)
	}
	// Neither real init may finish until the other workspace has entered
	// init. A credentials-only CLI configuration must allow both to run.
	bin := t.TempDir()
	installHelper(t, bin, "terraform", `
if [ "$2" = init ]; then
  : > "$HOME/entered-$TF_WORKSPACE"
  n=0
  while [ ! -f "$HOME/entered-dev" ] || [ ! -f "$HOME/entered-prod" ]; do
    n=$((n+1))
    [ "$n" -lt 150 ] || exit 1
    sleep .02
  done
fi
exec "$TEST_TERRAFORM" "$@"
`)
	r.Env = append(r.Env, "PATH="+bin+":/usr/bin:/bin", "TEST_TERRAFORM="+tf)
	var wg sync.WaitGroup
	for _, target := range targets {
		wg.Go(func() {
			out, err := r.Prepare(t.Context(), Job{Target: target, Action: Plan}, func(string) {})
			if err != nil || out.Review == nil {
				t.Error(target.Workspace, err)
				return
			}
			if err := out.Review.Discard(); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	for _, target := range targets {
		if _, err := os.Stat(filepath.Join(r.get("HOME"), "entered-"+target.Workspace)); err != nil {
			t.Error(err)
		}
	}
}

// Use an inert package in an offline mirror. Terraform computes and verifies
// the package hash but never starts the provider.
func TestSharedProviderInit(t *testing.T) {
	r, root := cli(t)
	home := r.get("HOME")
	pkg := filepath.Join("registry.terraform.io/example/demo/1.0.0", runtime.GOOS+"_"+runtime.GOARCH)
	const exe = "terraform-provider-demo_v1.0.0"
	mirror := filepath.Join(home, "mirror")
	write(t, mirror, filepath.Join(pkg, exe), "inert test package")
	write(t, root, "main.tf", `terraform {
 required_providers {
   demo = { source = "example/demo", version = "1.0.0" }
 }
}`)
	write(t, home, ".terraformrc", `plugin_cache_dir = "$HOME/cache"
provider_installation {
 filesystem_mirror { path = "`+mirror+`" }
}`)
	cache := filepath.Join(home, "cache")
	if err := os.Mkdir(cache, 0700); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	w := work{root: root, source: root}
	if _, err := r.capture(ctx, w, "", "providers", "lock", "-fs-mirror="+mirror); err != nil {
		t.Fatal(err)
	}

	// Only one init can populate the cold cache. All nine waiters must
	// recheck it and reach init together, each with a private write path.
	tf, err := r.binary()
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	installHelper(t, bin, "terraform", `
set -e
if [ -z "$TF_PLUGIN_CACHE_DIR" ]; then
  mkdir "$HOME/writer"
else
  test "$TF_PLUGIN_CACHE_DIR" = "${TF_DATA_DIR%/data}/plugin-cache"
  : > "$HOME/ready-$TF_WORKSPACE"
  n=0
  ready() { set -- "$HOME"/ready-*; [ "$#" -eq 9 ]; }
  until ready; do
    n=$((n+1))
    [ "$n" -lt 150 ] || exit 1
    sleep .02
  done
fi
exec "$TEST_TERRAFORM" "$@"
`)
	probe := r
	probe.Env = append(probe.Env, "PATH="+bin+":/usr/bin:/bin", "TEST_TERRAFORM="+tf)
	var wg sync.WaitGroup
	for i := range 10 {
		run := w
		run.dir = t.TempDir()
		wg.Go(func() {
			if err := probe.install(ctx, run, strconv.Itoa(i), nil, "-backend=false", "-lockfile=readonly"); err != nil {
				t.Error(err)
			}
			link, err := os.Readlink(filepath.Join(run.dir, "data/providers", pkg))
			if err != nil || link != filepath.Join(cache, pkg) {
				t.Error("expected the selected package from the shared cache", link, err)
			}
		})
	}
	wg.Wait()
	if t.Failed() {
		return
	}
	// A bad cached package must fail checksum validation and be replaced
	// in the private directory only.
	if err := os.Remove(filepath.Join(cache, pkg)); err != nil {
		t.Fatal(err)
	}
	write(t, cache, filepath.Join(pkg, exe), "wrong package")
	w.dir = t.TempDir()
	if err := r.install(ctx, w, "", nil, "-backend=false", "-lockfile=readonly"); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{
		filepath.Join(cache, pkg, exe):                   "wrong package",
		filepath.Join(w.dir, "data/providers", pkg, exe): "inert test package",
	} {
		if data, err := os.ReadFile(path); err != nil || string(data) != want {
			t.Errorf("wrong provider contents in %s: %v", path, err)
		}
	}
}

func TestProviderCacheSettings(t *testing.T) {
	home := t.TempDir()
	write(t, home, ".terraformrc", `credentials_helper "tfvault" {}`)
	r := Runner{Env: []string{"HOME=" + home}}
	if _, shared := r.pluginCache(); shared {
		t.Error("credentials alone should not serialize init")
	}
	write(t, home, ".terraform.d/settings.tfrc.json", `{"plugin_cache_dir":"$HOME/cache"}`)
	if cache, shared := r.pluginCache(); !shared || cache != filepath.Join(home, "cache") {
		t.Error("missing cache from CLI settings", cache)
	}
	r.Env = append(r.Env, "TF_CLI_CONFIG_FILE="+filepath.Join(home, "missing"))
	if cache, shared := r.pluginCache(); !shared || cache != "" {
		t.Error("an unreadable configuration must use exclusive init")
	}
	override := filepath.Join(home, "override")
	r.Env = append(r.Env, "TF_PLUGIN_CACHE_DIR="+override)
	if cache, shared := r.pluginCache(); !shared || cache != override {
		t.Error("missing explicit provider cache", cache)
	}
}

func TestCancelProviderCacheWait(t *testing.T) {
	installing <- struct{}{}
	defer func() { <-installing }()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	r := Runner{Env: []string{"TF_PLUGIN_CACHE_DIR=/shared"}}
	err := r.install(ctx, work{}, "", func(line string) {
		if !strings.Contains(line, "Waiting for the shared provider cache") {
			t.Errorf("unexpected cache message %q", line)
		}
		cancel()
	})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("cache wait: %v", err)
	}
}

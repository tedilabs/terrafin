package terraform

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func cli(t *testing.T) (Runner, string) {
	t.Helper()
	tf, err := exec.LookPath("terraform")
	if err != nil {
		t.Skip("Terraform CLI is not installed")
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "repo", "net")
	r := Runner{Data: filepath.Join(base, "history"), Timeout: time.Second,
		Env: []string{"PATH=" + filepath.Dir(tf) + ":/usr/bin:/bin", "HOME=" + base, "CHECKPOINT_DISABLE=1", "TF_WORKSPACE=wrong", "TF_CLI_ARGS_plan=-destroy", "TF_VAR_secret=DO-NOT-LOG"}}
	write(t, root, "main.tf", `
variable "label" { type = string }
variable "secret" {
 type = string
 sensitive = true
}
module "child" { source = "../shared" }
resource "terraform_data" "first" {
 input = "${terraform.workspace}/${var.label}/${module.child.name}"
}
output "result" { value = terraform_data.first.output }
output "token" {
 value = var.secret
 sensitive = true
}
`)
	write(t, filepath.Join(base, "repo", "shared"), "main.tf", `output "name" { value = "shared" }`)
	write(t, root, ".terraform/environment", "prod")
	for _, ws := range []string{"dev", "prod", "default"} {
		write(t, root, ws+".tfvars", `label = "label-`+ws+`"`)
		if ws != "default" {
			if err := os.MkdirAll(filepath.Join(root, "terraform.tfstate.d", ws), 0700); err != nil {
				t.Fatal(err)
			}
		}
	}
	return r, root
}

func write(t *testing.T, dir, file, body string) {
	t.Helper()
	p := filepath.Join(dir, file)
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestParallelSavedPlans(t *testing.T) {
	r, root := cli(t)
	ctx := context.Background()
	targets, err := r.List(ctx, root)
	if err != nil || len(targets) != 3 {
		t.Fatal(targets, err)
	}
	var wg sync.WaitGroup
	for _, target := range targets {
		wg.Go(func() {
			var lines []string
			emit := func(s string) { lines = append(lines, s) }
			job := Job{Target: target, Action: Plan}
			out, err := r.Prepare(ctx, job, emit)
			if err != nil || out.Review == nil || out.Counts.Add != 1 {
				t.Error(target, out, err, lines)
				return
			}
			if strings.Contains(out.Review.Body, "DO-NOT-LOG") {
				t.Error("secret in review")
			}
			if _, err := r.Commit(ctx, out.Review, "", emit); err != nil {
				t.Error(target, err, lines)
				return
			}
			if _, err := r.Commit(ctx, out.Review, "", emit); err == nil {
				t.Error("replayed")
			}
			state := filepath.Join(root, "terraform.tfstate")
			if target.Workspace != "default" {
				state = filepath.Join(root, "terraform.tfstate.d", target.Workspace, "terraform.tfstate")
			}
			data, err := os.ReadFile(state)
			if err != nil || !strings.Contains(string(data), target.Workspace+"/label-"+target.Workspace+"/shared") {
				t.Error(target, err)
			}
			clean, err := r.Prepare(ctx, job, emit)
			if err != nil || clean.Review != nil || !clean.Clean {
				t.Error("expected clean", err, clean)
			}
			if strings.Contains(strings.Join(lines, " "), "DO-NOT-LOG") {
				t.Error("secret in logs")
			}
		})
	}
	wg.Wait()
	b, _ := os.ReadFile(filepath.Join(root, ".terraform/environment"))
	if string(b) != "prod" {
		t.Fatal("source selection changed")
	}
}

func TestRejectChangedPlans(t *testing.T) {
	r, root := cli(t)
	ctx := context.Background()
	targets, err := r.List(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	job := Job{Target: targets[0], Action: Plan}
	log := func(s string) { t.Log(s) }
	for _, change := range []string{"file", "environment", "tamper", "expiry"} {
		out, err := r.Prepare(ctx, job, log)
		if err != nil || out.Review == nil {
			t.Fatal(err)
		}
		runner := r
		switch change {
		case "file":
			write(t, root, "default.tfvars", `label = "edited"`)
		case "environment":
			runner.Env = append(slices.Clone(r.Env), "AWS_PROFILE=another-account")
		case "tamper":
			write(t, out.Review.work.dir, "plan.tfplan", "tampered")
		case "expiry":
			out.Review.Expires = time.Now().Add(-time.Second)
		}
		if _, err = runner.Commit(ctx, out.Review, "", log); err == nil {
			t.Fatal("approved", change)
		}
		if _, err = os.Stat(filepath.Join(root, "terraform.tfstate")); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("state written")
		}
	}
}
func TestTerminalPreferencesStayOutOfExecution(t *testing.T) {
	r := Runner{Env: []string{"HOME=" + t.TempDir(), "TF_VAR_color=blue", "TFVAULT_CONFIG=profile"}}
	other := r
	other.Env = append(slices.Clone(r.Env), "TERRAFIN_NERD_FONT=true", "NO_COLOR=1", "COLORTERM=truecolor")
	for _, hosted := range []bool{false, true} {
		if !slices.Equal(r.environment("dev", "job", hosted), other.environment("dev", "job", hosted)) {
			t.Fatal("terminal display settings leaked to an execution")
		}
		if r.fingerprint(hosted) != other.fingerprint(hosted) {
			t.Fatal("terminal display settings changed review identity")
		}
		for _, name := range []string{"TF_VAR_color", "TFVAULT_CONFIG", "AWS_PROFILE", "TF_TOKEN_example_com"} {
			changed := r
			changed.Env = append(slices.Clone(r.Env), name+"=other")
			if r.fingerprint(hosted) == changed.fingerprint(hosted) {
				t.Fatal("ignored input", name)
			}
		}
	}
}

func TestBatchPreflightLeavesReviewsIntact(t *testing.T) {
	r, root := cli(t)
	ctx := t.Context()
	targets, err := r.List(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	var reviews []*Review
	for _, target := range targets[:2] {
		out, err := r.Prepare(ctx, Job{Target: target, Action: Plan}, func(string) {})
		if err != nil || out.Review == nil {
			t.Fatal(err)
		}
		defer out.Review.Discard()
		reviews = append(reviews, out.Review)
	}
	other := r
	other.Env = append(slices.Clone(r.Env), "TERM_SESSION_ID=other", "TERRAFIN_ARCHIVE_AFTER=0s",
		"NO_COLOR=1", "COLORTERM=24bit", "TERRAFIN_NERD_FONT=true")
	if err := other.CheckReviews(ctx, reviews); err != nil {
		t.Fatal("terminal metadata invalidated a plan", err)
	}
	different := other
	different.Env = append(slices.Clone(other.Env), "TF_VAR_label=other-input")
	if err := different.CheckReviews(ctx, reviews); err == nil || !strings.Contains(err.Error(), "Review kept") || strings.Contains(err.Error(), "other-input") {
		t.Fatal("expected a redacted input mismatch", err)
	}
	if err := other.CheckReviews(ctx, reviews); err != nil {
		t.Fatal("original inputs should still work", err)
	}
	// Plans without a recorded revision still have Terraform's single-plan
	// protections, but cannot participate in a multi-workspace approval.
	revision := reviews[0].stateHash
	reviews[0].stateHash = ""
	if err := other.CheckReviews(ctx, reviews); err == nil || !strings.Contains(err.Error(), "group approval") {
		t.Fatal("accepted an unverified group", err)
	}
	if err := other.CheckReviews(ctx, reviews[:1]); err != nil {
		t.Fatal(err)
	}
	reviews[0].stateHash = revision
	// An empty workspace has no state file yet. Its directory must still exist.
	devDir := filepath.Dir(reviews[1].Job.Target.Location)
	if err := os.Rename(devDir, devDir+"-renamed"); err != nil {
		t.Fatal(err)
	}
	if err := other.CheckReviews(ctx, reviews); err == nil || !strings.Contains(err.Error(), "workspace unavailable") {
		t.Fatal("accepted missing workspace", err)
	}
	if err := os.Rename(devDir+"-renamed", devDir); err != nil {
		t.Fatal(err)
	}
	write(t, root, "dev.tfvars", `label="changed"`)
	if err := other.CheckReviews(ctx, reviews); err == nil || !strings.Contains(err.Error(), "inputs changed") {
		t.Fatal("accepted changed inputs", err)
	}
	write(t, root, "dev.tfvars", `label = "label-dev"`)
	write(t, reviews[1].work.dir, "plan.tfplan", "changed")
	if err := other.CheckReviews(ctx, reviews); err == nil || !strings.Contains(err.Error(), "saved plan") {
		t.Fatal("accepted modified second plan", err)
	}
	if reviews[0].consumed.Load() || reviews[1].consumed.Load() {
		t.Fatal("preflight consumed a plan")
	}
}

func TestReviewModes(t *testing.T) {
	r, root := cli(t)
	ctx := context.Background()
	targets, err := r.List(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	target := targets[0]
	log := func(s string) { t.Log(s) }
	run := func(a Action, addresses ...string) *Review {
		t.Helper()
		out, err := r.Prepare(ctx, Job{Action: a, Target: target, Addresses: addresses}, log)
		if err != nil || out.Review == nil {
			t.Fatal(a, out, err)
		}
		return out.Review
	}
	apply := func(v *Review) {
		t.Helper()
		if _, err := r.Commit(ctx, v, v.Challenge, log); err != nil {
			t.Fatal(err)
		}
	}
	apply(run(Plan))
	write(t, root, "output.tf", `output "new_output" { value = "only output" }`)
	v := run(Refresh)
	if v.Counts != (Counts{}) {
		t.Fatalf("unexpected changes %v", v.Counts)
	}
	apply(v)
	v = run(Replace, "terraform_data.first")
	if v.Counts.Remove != 1 || v.Challenge != "" {
		t.Fatal("unexpected replacement review", v.Counts, v.Challenge)
	}
	if err := v.Discard(); err != nil {
		t.Fatal(err)
	}
	v = run(Destroy, "terraform_data.first")
	if v.Counts.Remove != 1 || v.Challenge != target.Label() {
		t.Fatal("unexpected destroy review", v.Counts, v.Challenge)
	}
	for _, wrong := range []string{"", "apply " + target.Label(), target.Workspace} {
		if _, err := r.Commit(ctx, v, wrong, log); err == nil {
			t.Fatalf("accepted destroy confirmation %q", wrong)
		}
	}
	apply(v)
	if out, err := r.Prepare(ctx, Job{Target: target, Action: Plan}, log); err != nil || out.Counts.Add != 1 {
		t.Fatal(err, out)
	} else {
		if err := out.Review.Discard(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCustomLocalBackend(t *testing.T) {
	r, root := cli(t)
	write(t, root, "backend.tf", `terraform {
 backend "local" {
  path = "custom.state"
  workspace_dir = "named"
 }
}`)
	ctx := context.Background()
	targets, err := r.List(ctx, root)
	if err != nil || len(targets) != 1 {
		t.Fatal(targets, err)
	}
	out, err := r.Prepare(ctx, Job{Target: targets[0], Action: Plan}, func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.Commit(ctx, out.Review, "", func(string) {}); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(root, "custom.state")); err != nil {
		t.Fatal(err)
	}
}
func TestPrivateCopyCleanupFailure(t *testing.T) {
	dir := t.TempDir()
	// RemoveAll rejects a path ending in "." even when the test runs as root.
	w := work{dir: dir + "/.", source: dir}
	var out Outcome
	var runErr error
	Runner{}.finish(w, &out, &runErr)
	if runErr != nil || out.CleanupErr == nil || !strings.Contains(out.CleanupErr.Error(), dir) {
		t.Fatalf("successful mutation must stay successful with a cleanup warning: %v, %+v", runErr, out)
	}
	v := &Review{work: w}
	if err := v.Discard(); err == nil || !strings.Contains(err.Error(), dir) {
		t.Fatalf("missing cleanup warning for discarded review: %v", err)
	}
	if err := v.Discard(); err != nil {
		t.Fatalf("already consumed review should not be deleted twice: %v", err)
	}
}
func TestPlanReportsDeletesAndForgetsWithoutTyping(t *testing.T) {
	r, root := cli(t)
	ts, err := r.List(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	plan := func() *Review {
		t.Helper()
		out, err := r.Prepare(t.Context(), Job{Action: Plan, Target: ts[0]}, func(string) {})
		if err != nil || out.Review == nil {
			t.Fatal(out, err)
		}
		return out.Review
	}
	if _, err = r.Commit(t.Context(), plan(), "", func(string) {}); err != nil {
		t.Fatal(err)
	}
	write(t, root, "main.tf", `variable "label" { type = string }`)
	deletion := plan()
	if deletion.Counts.Remove != 1 || deletion.Challenge != "" {
		t.Fatal("unexpected delete review", deletion.Counts, deletion.Challenge)
	}
	if err := deletion.Discard(); err != nil {
		t.Fatal(err)
	}
	write(t, root, "main.tf", `variable "label" { type = string }
removed {
 from = terraform_data.first
 lifecycle { destroy = false }
}
`)
	v := plan()
	if v.Challenge != "" || !strings.Contains(v.Counts.String(), "forget 1") || v.Counts.Remove != 0 {
		t.Fatalf("state removal was hidden or misclassified: %s, challenge %q", v.Counts, v.Challenge)
	}
	out, err := r.Commit(t.Context(), v, "", func(string) {})
	if err != nil || out.Counts != v.Counts {
		t.Fatal(out, err)
	}
}

func TestInputFailureIsUsefulWithoutEchoingValues(t *testing.T) {
	for summary, label := range map[string]string{
		"Invalid value for input variable":          "invalid input variable value",
		"Invalid value for variable":                "invalid input variable value",
		"Resource precondition failed":              "resource precondition failed",
		"Resource postcondition failed":             "resource postcondition failed",
		"Module output value precondition failed":   "output precondition failed",
		"Invalid count argument":                    "invalid count argument",
		"Unterminated tuple constructor expression": "invalid expression",
		"Missing expression":                        "invalid expression",
	} {
		raw := `{"type":"version","ui":"1.2"}
{"type":"change_summary","changes":{"add":0,"change":0,"remove":0}}
{"type":"diagnostic","diagnostic":{"severity":"error","summary":"` + summary + `","detail":"DO-NOT-LOG","range":{"filename":"private/prod.tfvars","start":{"line":3}}}}`
		var lines []string
		_, err := readEvents(strings.NewReader(raw), func(line string) { lines = append(lines, line) }, &Outcome{}, nil)
		log := strings.Join(lines, "\n")
		if err == nil || !strings.Contains(err.Error(), label) || !strings.Contains(log, "prod.tfvars:3") || strings.Contains(log, "DO-NOT-LOG") || strings.Contains(log, "private/") || strings.Contains(log, "+0") {
			t.Fatalf("wrong input failure for %q", summary)
		}
	}
}

func TestIncompletePlanStreamCannotAuthorizeApply(t *testing.T) {
	version := `{"type":"version","ui":"1.3"}` + "\n"
	summary := `{"type":"change_summary","changes":{"add":1,"change":0,"remove":0,"operation":"plan"}}`
	for _, raw := range []string{
		summary, version, version + `{"type":"change_summary","changes":{"add":1}}`,
		version + "not json\n" + summary,
		version + summary + "\n" + summary,
		strings.Replace(version, "1.3", "2.0", 1) + summary,
	} {
		if verified, _ := readEvents(strings.NewReader(raw), func(string) {}, &Outcome{}, nil); verified {
			t.Errorf("accepted unverified summary %s", raw)
		}
	}
	if valid, err := readEvents(strings.NewReader(version+summary), func(string) {}, &Outcome{}, nil); !valid || err != nil {
		t.Fatalf("rejected valid stream %v", err)
	}
}

func TestWorkspaceInputsMatchListing(t *testing.T) {
	for _, op := range []string{"remove", "add"} {
		t.Run(op, func(t *testing.T) {
			r, root := cli(t)
			r.Env = append(r.Env, "TF_VAR_label=environment")
			ctx := t.Context()
			file := filepath.Join(root, "default.tfvars")
			remove := func() {
				if err := os.Remove(file); err != nil {
					t.Fatal(err)
				}
			}
			if op == "add" {
				remove()
			}
			targets, err := r.List(ctx, root)
			if err != nil {
				t.Fatal(err)
			}
			want := "environment"
			if op == "remove" {
				remove()
			} else {
				want = "workspace"
				write(t, root, "default.tfvars", `label = "workspace"`)
			}
			job := Job{Action: Plan, Target: targets[0]}
			out, err := r.Prepare(ctx, job, func(string) {})
			if out.Review != nil {
				_ = out.Review.Discard()
			}
			if out.Review != nil || err == nil || !strings.Contains(err.Error(), "Ctrl+L") {
				t.Fatalf("plan used a different input file than %q: %v", job.Target.VarFile, err)
			}

			targets, err = r.List(ctx, root)
			if err != nil {
				t.Fatal(err)
			}
			job.Target = targets[0]
			out, err = r.Prepare(ctx, job, func(string) {})
			if err != nil || out.Review == nil {
				t.Fatalf("plan after reloading: %v", err)
			}
			defer func() { _ = out.Review.Discard() }()
			if !strings.Contains(out.Review.Body, "default/"+want+"/shared") {
				t.Fatalf("wrong value after %s", op)
			}
		})
	}
}

func TestRepeatedConditionFailures(t *testing.T) {
	event := `{"type":"diagnostic","diagnostic":{"severity":"error","summary":"Resource precondition failed","detail":"DO-NOT-LOG","range":{"filename":"private/main.tf","start":{"line":17}}}}` + "\n"
	var lines []string
	_, err := readEvents(strings.NewReader(event+event+strings.Replace(event, "17", "24", 1)), func(line string) {
		lines = append(lines, line)
	}, &Outcome{}, nil)
	const reason = "terraform: resource precondition failed"
	if err == nil || err.Error() != reason || strings.Join(lines, "\n") != "See main.tf:17\n"+reason+"\nSee main.tf:24\n"+reason {
		t.Fatalf("unexpected journal %q, error %v", lines, err)
	}
}

package terraform

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestDeleteRefusesOutputsAtPreviewAndCommit(t *testing.T) {
	r, root := cli(t)
	write(t, root, "main.tf", `
variable "label" { type = string }
output "private_output" {
  sensitive = true
  value = "DO-NOT-LOG"
}
`)
	ts, err := r.List(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	job := Job{Action: Delete, Target: ts[1]}
	log := func(line string) {
		if strings.Contains(line, "DO-NOT-LOG") || strings.Contains(line, "private_output") {
			t.Fatal("leaked output in a run log")
		}
	}
	empty, err := r.Prepare(t.Context(), job, log)
	if err != nil || empty.Review == nil {
		t.Fatal("unused workspace should be eligible for review", err)
	}
	defer func() { _ = empty.Review.Discard() }()
	plan, err := r.Prepare(t.Context(), Job{Action: Plan, Target: ts[1]}, log)
	if err != nil || plan.Review == nil {
		t.Fatal(err)
	}
	if _, err := r.Commit(t.Context(), plan.Review, plan.Review.Challenge, log); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(ts[1].Location)
	if err != nil || !strings.Contains(string(before), "private_output") {
		t.Fatal("expected output-only state", err)
	}
	if out, err := r.Prepare(t.Context(), job, log); err == nil || !strings.Contains(err.Error(), "still has outputs") || out.Review != nil {
		t.Fatal("accepted output-only state at preview", err)
	}
	if _, err := r.Commit(t.Context(), empty.Review, empty.Review.Challenge, log); err == nil || !strings.Contains(err.Error(), "still has outputs") {
		t.Fatal("missed outputs added after preview", err)
	}
	after, err := os.ReadFile(ts[1].Location)
	if err != nil || string(after) != string(before) {
		t.Fatal("changed output-only state", err)
	}
}

func TestStateEditPreviewAndBackup(t *testing.T) {
	r, root := cli(t)
	ctx := context.Background()
	ts, err := r.List(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	target := ts[1]
	log := func(s string) { t.Log(s) }
	var read StateRead
	prepare := func(a Action, from, to string) Outcome {
		t.Helper()
		j := Job{Target: target, Action: a, Destination: to}
		if from != "" {
			j.Addresses = []string{from}
			j, err = read.Bind(j)
			if err != nil {
				t.Fatal(err)
			}
		}
		o, e := r.Prepare(ctx, j, log)
		if a == State {
			read = o.StateRead
		}
		if e != nil {
			t.Fatal(e)
		}
		return o
	}
	commit := func(v *Review) Outcome {
		t.Helper()
		o, e := r.Commit(ctx, v, v.Challenge, log)
		if e != nil {
			t.Fatal(e)
		}
		return o
	}
	commit(prepare(Plan, "", "").Review)
	resources := prepare(State, "", "").Resources
	if len(resources) != 1 || resources[0].Address != "terraform_data.first" {
		t.Fatal(resources)
	}
	for _, j := range []Job{
		{Action: Delete, Target: target},
		{Action: Delete, Target: ts[0]},
		{Action: Delete, Target: ts[2]},
		{Action: Unlock, Target: target, Destination: "bad"},
		{Action: Forget, Target: target, Addresses: []string{"terraform_data"}},
		{Action: Move, Target: target, Addresses: []string{"terraform_data.first"}, Destination: "-lock=false"},
	} {
		if _, err = r.Prepare(ctx, j, log); err == nil {
			t.Fatalf("accepted %#v", j)
		}
	}
	change := prepare(Move, "terraform_data.first", "terraform_data.new").Review
	if change.Challenge == "" || !strings.Contains(change.Body, "terraform_data.new") {
		t.Fatal(change)
	}
	pending := prepare(Forget, "terraform_data.first", "").Review
	out := commit(change)
	backup, err := os.Stat(out.Backup)
	if err != nil || backup.Mode().Perm() != 0600 {
		t.Fatal(out, err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(out.Backup), "terraform.tfstate.backup")); err != nil {
		t.Fatal(err)
	}
	if _, err = r.Commit(ctx, pending, pending.Challenge, log); err == nil {
		t.Fatal("stale state edit accepted")
	}
	if got := prepare(State, "", "").Resources[0].Address; got != "terraform_data.new" {
		t.Fatal(got)
	}
	commit(prepare(Forget, "terraform_data.new", "").Review)
	if len(prepare(State, "", "").Resources) != 0 {
		t.Fatal("address still present")
	}
	if _, err := r.Prepare(ctx, Job{Action: Delete, Target: target}, log); err == nil || !strings.Contains(err.Error(), "still has outputs") {
		t.Fatal("expected output protection after forgetting the last binding", err)
	}
	// An ordinary reviewed plan removes the remaining outputs in the fixture.
	write(t, root, "main.tf", `variable "label" { type = string }`)
	commit(prepare(Plan, "", "").Review)
	commit(prepare(Delete, "", "").Review)
	if _, err = os.Stat(filepath.Join(root, "terraform.tfstate.d", target.Workspace)); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(root, ".terraform/environment"))
	if string(b) != "prod" {
		t.Fatal("original selection changed")
	}
}

func TestSensitiveState(t *testing.T) {
	rs, err := resources([]byte(`{"values":{"root_module":{"resources":[{"address":"x.y","values":{"enabled":true,"token":"SECRET","nested":[{"password":"SECRET"}]},"sensitive_values":{"token":true,"nested":[{"password":true}]}}]}}}`))
	if err != nil || len(rs) != 1 || strings.Contains(rs[0].Details, "SECRET") || !strings.Contains(rs[0].Details, "enabled") {
		t.Fatal(rs, err)
	}
}
func TestExactStateValuesAndPartialMasks(t *testing.T) {
	data := `{"values":{"root_module":{"resources":[{"address":"example.large","values":{"id":9007199254740993,"price":12.300000000000000002,"user":{"secret":"masked!"}},"sensitive_values":{"user":{"secret":true}}}]}}}`
	rows, err := resources([]byte(data))
	if err != nil || len(rows) != 1 {
		t.Fatalf("expected one resource: %v", err)
	}
	body := rows[0].Details
	if !strings.Contains(body, "9007199254740993") || !strings.Contains(body, "12.300000000000000002") || strings.Contains(body, "masked!") {
		t.Error("lost numeric precision or exposed a nested sensitive value")
	}
	if _, err = resources([]byte(data + "{}")); err == nil {
		t.Error("accepted multiple JSON documents")
	}
	partial := `{"values":{"root_module":{"resources":[{"address":"example.partial","sensitive_values":{"missing":true}}]}}}`
	rows, err = resources([]byte(partial))
	if err != nil || len(rows) != 1 || rows[0].Address != "example.partial" {
		t.Error("could not read address with incomplete attributes")
	}
}

func TestDiagnosticsOnlyKeepStateLockNonces(t *testing.T) {
	for _, msg := range []string{
		"invalid index\nID: sensitive-resource-id",
		"missing required argument\nID: 12345678-1234-1234-1234-123456789abc",
		"state lock\nID: confidential",
		"state lock\nID: 12345678-1234-1234-1234-123456789abc",
		"unrelated failure\nLock Info:\n  ID: 12345678-1234-1234-1234-123456789abc",
	} {
		if strings.Contains(diagnostic("test", msg).Error(), "lock ID") {
			t.Error("unexpected identifier copied into a diagnostic")
		}
	}
}

func TestCustomDataDirectorySelection(t *testing.T) {
	for _, form := range []string{"absolute", "relative"} {
		t.Run(form, func(t *testing.T) {
			r, root := cli(t)
			dir := filepath.Join(filepath.Dir(root), "cli-data")
			write(t, dir, "environment", "dev")
			data := dir
			if form == "relative" {
				data = "../cli-data"
			}
			r.Env = append(r.Env, "TF_WORKSPACE=", "TF_DATA_DIR="+data)
			cmd := exec.CommandContext(t.Context(), "terraform", "workspace", "show")
			cmd.Dir, cmd.Env = root, r.Env
			if out, err := cmd.Output(); err != nil || strings.TrimSpace(string(out)) != "dev" {
				t.Fatalf("unexpected CLI selection %q: %v", out, err)
			}
			ts, err := r.List(t.Context(), root)
			if err != nil || len(ts) < 3 {
				t.Fatal(ts, err)
			}
			if !ts[1].Current || ts[2].Current {
				t.Error("list does not match terraform workspace show")
			}
			// A different terminal can change the selected workspace after
			// preview. The default data directory must also remain protected.
			write(t, dir, "environment", "default")
			ts, err = r.List(t.Context(), root)
			if err != nil {
				t.Fatal(err)
			}
			log := func(string) {}
			if _, err := r.Prepare(t.Context(), Job{Action: Delete, Target: ts[2]}, log); err == nil {
				t.Fatal("ignored selection in .terraform")
			}
			pre, err := r.Prepare(t.Context(), Job{Action: Delete, Target: ts[1]}, log)
			if err != nil {
				t.Fatal(err)
			}
			write(t, dir, "environment", "dev")
			if _, err := r.Commit(t.Context(), pre.Review, pre.Review.Challenge, log); err == nil {
				t.Fatal("deleted the newly selected workspace")
			}
			if _, err := os.Stat(filepath.Join(root, "terraform.tfstate.d", "dev")); err != nil {
				t.Fatal("lost dev workspace", err)
			}
		})
	}
}

func TestCustomDataIsNotAPlanInput(t *testing.T) {
	r, root := cli(t)
	r.Env = append(r.Env, "TF_WORKSPACE=", "TF_DATA_DIR=.cli-data")
	write(t, root, ".cli-data/environment", "dev")
	ts, err := r.List(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	out, err := r.Prepare(t.Context(), Job{Action: Plan, Target: ts[1]}, func(string) {})
	if err != nil || out.Review == nil {
		t.Fatal(err)
	}
	defer func() { _ = out.Review.Discard() }()
	if _, err := os.Stat(filepath.Join(out.Review.work.source, ".cli-data")); !os.IsNotExist(err) {
		t.Fatal("copied the caller's Terraform data")
	}
	write(t, root, ".cli-data/environment", "prod")
	if _, err := r.Commit(t.Context(), out.Review, "", func(string) {}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(ts[1].Location); err != nil {
		t.Fatal("planned workspace changed", err)
	}
	if b, _ := os.ReadFile(filepath.Join(root, ".cli-data/environment")); string(b) != "prod" {
		t.Fatal("worker switched the original workspace")
	}
}

func TestTaintAndUntaintReviewedInstances(t *testing.T) {
	r, root := cli(t)
	ctx := t.Context()
	targets, err := r.List(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	target := targets[1]
	log := func(line string) {
		if strings.Contains(line, "DO-NOT-LOG") {
			t.Fatal("secret in log")
		}
	}
	const address = "terraform_data.first"
	var read StateRead
	prepare := func(a Action, addresses ...string) Outcome {
		t.Helper()
		j := Job{Target: target, Action: a, Addresses: addresses}
		if a.EditsInstance() {
			j, err = read.Bind(j)
			if err != nil {
				t.Fatal(err)
			}
		}
		o, err := r.Prepare(ctx, j, log)
		if a == State {
			read = o.StateRead
		}
		if err != nil {
			t.Fatal(err)
		}
		if o.Review != nil {
			t.Cleanup(func() { _ = o.Review.Discard() })
		}
		return o
	}
	commit := func(v *Review) Outcome {
		t.Helper()
		if v == nil {
			t.Fatal("missing review")
		}
		o, err := r.Commit(ctx, v, v.Challenge, log)
		if err != nil {
			t.Fatal(err)
		}
		return o
	}
	reject := func(a Action, addresses ...string) {
		t.Helper()
		if out, err := r.Prepare(ctx, Job{Target: target, Action: a, Addresses: addresses, stateVersion: read.Version}, log); err == nil || out.Review != nil {
			t.Fatalf("accepted %s %v", a, addresses)
		}
	}
	commit(prepare(Plan).Review)
	before, err := os.ReadFile(target.Location)
	if err != nil {
		t.Fatal(err)
	}
	prepare(State)
	reject(Taint)
	reject(Taint, address, address)
	reject(Taint, "terraform_data.unknown")
	reject(Untaint, address)
	mark := prepare(Taint, address).Review
	other := prepare(Taint, address).Review
	// Exercise a backend with a working CLI and no metadata probe.
	live, err := r.readState(ctx, other, StateSource{}, "")
	if err != nil || live.Version == "" {
		t.Fatal("live read", err)
	}
	other.Job.stateVersion = live.Version
	if !r.matchesStateRead(ctx, other) {
		t.Fatal("unchanged live read rejected")
	}
	if mark == nil || mark.Challenge != "taint "+target.Label() || mark.Job.Addresses[0] != address || !strings.Contains(mark.Body, "backup") {
		t.Fatal("missing addressed preview")
	}
	if _, err := r.Commit(ctx, mark, "", log); err == nil {
		t.Fatal("unconfirmed taint")
	}
	if after, err := os.ReadFile(target.Location); err != nil || string(before) != string(after) {
		t.Fatal("preview changed state")
	}
	out := commit(mark)
	if r.matchesStateRead(ctx, other) {
		t.Fatal("CLI-only read did not detect changed state")
	}
	if info, err := os.Stat(out.Backup); err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("missing private state backup", err)
	}
	if _, err := r.Commit(ctx, other, other.Challenge, log); err == nil || !strings.Contains(err.Error(), "state changed") {
		t.Fatal("allowed stale taint", err)
	}
	rows := prepare(State).Resources
	if len(rows) != 1 || rows[0].Mode != "managed" || !rows[0].Tainted {
		t.Fatal("taint missing")
	}
	reject(Taint, address)
	replace := prepare(Plan)
	if replace.Counts.Add != 1 || replace.Counts.Remove != 1 {
		t.Fatal("taint did not plan replacement")
	}
	clearMark := prepare(Untaint, address).Review
	if clearMark == nil || clearMark.Challenge != "untaint "+target.Label() {
		t.Fatal("missing untaint confirmation")
	}
	if out := commit(clearMark); out.Backup == "" {
		t.Fatal("missing untaint backup")
	}
	if rows := prepare(State).Resources; len(rows) != 1 || rows[0].Tainted {
		t.Fatal("untaint failed")
	}
	if !prepare(Plan).Clean {
		t.Fatal("untaint changed the object")
	}
	if b, err := os.ReadFile(filepath.Join(root, ".terraform/environment")); err != nil || string(b) != "prod" {
		t.Fatal("workspace selection changed")
	}
}

func TestTaintPreviewRequiresCurrentManagedInstance(t *testing.T) {
	for _, tc := range []struct {
		addr  string
		valid bool
	}{
		{`module.child["east"].example.app[0]`, true},
		{`module.child["east"].example.app`, false},
		{`data.example.lookup`, false},
		{`module.child["east"].example.app[1]`, false},
		{`example.named["a\"b"]`, true},
	} {
		_, err := taintPreview([]byte(stateExample), Taint, tc.addr)
		if (err == nil) != tc.valid {
			t.Errorf("address %s: %v", tc.addr, err)
		}
	}
}

package terraform

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStateEditPreviewAndBackup(t *testing.T) {
	r, root := cli(t)
	ctx := context.Background()
	ts, err := r.List(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	target := ts[1]
	log := func(s string) { t.Log(s) }
	prepare := func(a Action, from, to string) Outcome {
		t.Helper()
		j := Job{Target: target, Action: a, Destination: to}
		if from != "" {
			j.Addresses = []string{from}
		}
		o, e := r.Prepare(ctx, j, log)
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
	} {
		if strings.Contains(diagnostic("test", msg).Error(), "lock ID") {
			t.Error("unexpected identifier copied into a diagnostic")
		}
	}
}

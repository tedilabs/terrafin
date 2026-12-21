package terraform

import (
	"slices"
	"strings"
	"testing"
)

func TestSelectedInstancePlans(t *testing.T) {
	r, root := cli(t)
	write(t, root, "replicas.tf", `
resource "terraform_data" "replica" {
  for_each = toset(["east", "west", "other"])
  input = terraform_data.first.output
}
resource "terraform_data" "unrelated" {}
`)
	ctx := t.Context()
	targets, err := r.List(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	inputs, err := r.InputDigest(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	target := targets[1]
	log := func(string) {}
	prepare := func(action Action, addresses ...string) Outcome {
		t.Helper()
		out, err := r.Prepare(ctx, Job{Action: action, Target: target, Addresses: addresses, SourceHash: inputs}, log)
		if err != nil {
			t.Fatal(err)
		}
		if v := out.Review; v != nil {
			t.Cleanup(func() { _ = v.Discard() })
		}
		return out
	}
	apply := func(v *Review) {
		t.Helper()
		if _, err := r.Commit(ctx, v, v.Challenge, log); err != nil {
			t.Fatal(err)
		}
	}
	assertState := func(want ...string) {
		t.Helper()
		var got []string
		for _, res := range prepare(State).Resources {
			got = append(got, res.Address)
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
	const east = `terraform_data.replica["east"]`
	const west = `terraform_data.replica["west"]`
	full := prepare(Plan)
	if full.RunGraph == nil || len(full.RunGraph.Changes) != 5 {
		t.Fatal("missing create candidates")
	}
	selected := prepare(Plan, east, west)
	if selected.Review == nil || selected.Counts.Add != 3 || !strings.Contains(selected.Review.Body, "Additional changes (1)") || !strings.Contains(selected.Review.Body, "create  terraform_data.first") {
		t.Fatal("review must distinguish the dependency from selected instances")
	}
	if strings.Contains(selected.Review.Body, "DO-NOT-LOG") {
		t.Fatal("secret in review")
	}
	v := selected.Review
	record := v.Record()
	if record == nil {
		t.Fatal("missing saved plan record")
	}
	reopened, err := r.Reopen(ctx, record.Restore(v.work.dir, v.Job, v.Counts, v.Expires), record)
	if err != nil || !strings.Contains(reopened.Body, "Additional changes (1)") {
		t.Fatal("missing dependency after reopen", err)
	}
	apply(reopened)
	assertState("terraform_data.first", east, west)
	if !prepare(Plan, east, west).Clean || prepare(Plan).Counts.Add != 2 {
		t.Fatal("target scope leaked")
	}
	destroy := prepare(Destroy, east)
	if destroy.Review == nil || destroy.Review.Challenge == "" || destroy.Counts.Remove != 1 {
		t.Fatal("expected one reviewed destruction")
	}
	if _, err := r.Commit(ctx, destroy.Review, "", log); err == nil {
		t.Fatal("accepted missing challenge")
	}
	apply(destroy.Review)
	assertState("terraform_data.first", west)
}

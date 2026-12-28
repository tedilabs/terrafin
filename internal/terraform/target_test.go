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
	// Force one replacement while two unrelated creates are still pending.
	replacement := prepare(Replace, east)
	v = replacement.Review
	if v == nil || v.Job.Targeted() || v.Challenge != "" || replacement.Counts != (Counts{Add: 3, Remove: 1}) {
		t.Fatal("replacement did not produce a full workspace plan", replacement.Counts)
	}
	record = v.Record()
	reopened, err = r.Reopen(ctx, record.Restore(v.work.dir, v.Job, v.Counts, v.Expires), record)
	if err != nil {
		t.Fatal(err)
	}
	if reopened.Challenge != "" {
		t.Fatal("reopened replacement requires typing")
	}
	for _, body := range []string{v.Body, reopened.Body} {
		if !strings.Contains(body, "all changes in this workspace plan") || !strings.Contains(body, "Additional changes (2)") ||
			!strings.Contains(body, "create  terraform_data.unrelated") || strings.Contains(body, "Run a full plan afterwards") {
			t.Fatal("missing full workspace replacement scope")
		}
	}
	// Model a saved plan produced when the CLI ignored one -replace flag.
	v.Job.Addresses = []string{east, west}
	record = v.Record()
	if _, err := r.Reopen(ctx, record.Restore(v.work.dir, v.Job, v.Counts, v.Expires), record); err == nil || !strings.Contains(err.Error(), west) {
		t.Fatal("reopened plan omitted a replacement", err)
	}
	destroy := prepare(Destroy, east)
	if destroy.Review == nil || destroy.Review.Challenge != destroy.Review.Job.Target.Label() || destroy.Counts.Remove != 1 {
		t.Fatal("expected one reviewed destruction")
	}
	if _, err := r.Commit(ctx, destroy.Review, "", log); err == nil {
		t.Fatal("accepted missing challenge")
	}
	apply(destroy.Review)
	assertState("terraform_data.first", west)
}

func TestMovedInstanceTargets(t *testing.T) {
	r, root := cli(t)
	ctx := t.Context()
	targets, err := r.List(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	target := targets[1]
	const old = `terraform_data.replica["west"]`
	const next = `terraform_data.replica["west.renamed"]`
	const unchanged = `terraform_data.replica["east"]`
	write(t, root, "replicas.tf", `
resource "terraform_data" "replica" {
  for_each = toset(["west", "east"])
  input = each.key
}
`)
	log := func(string) {}
	prepare := func(a Action, addrs ...string) Outcome {
		t.Helper()
		out, err := r.Prepare(ctx, Job{Action: a, Target: target, Addresses: addrs}, log)
		if err != nil {
			t.Fatal(err)
		}
		if out.Review != nil {
			t.Cleanup(func() { _ = out.Review.Discard() })
		}
		return out
	}
	if _, err := r.Commit(ctx, prepare(Plan).Review, "", log); err != nil {
		t.Fatal(err)
	}
	write(t, root, "replicas.tf", `
resource "terraform_data" "replica" {
  for_each = toset(["west.renamed", "east", "south"])
  input = each.key
}
moved {
  from = terraform_data.replica["west"]
  to   = terraform_data.replica["west.renamed"]
}
`)
	for _, addresses := range [][]string{{old}, {unchanged, old}} {
		out, err := r.Prepare(ctx, Job{Target: target, Action: Replace, Addresses: addresses}, log)
		if out.Review != nil {
			_ = out.Review.Discard()
		}
		if err == nil || out.Review != nil || !strings.Contains(err.Error(), old) {
			t.Fatal("accepted a replacement omitted by Terraform", addresses, err)
		}
	}
	full := prepare(Plan)
	if full.RunGraph == nil || len(full.RunGraph.Changes) != 2 {
		t.Fatal("missing moved instance and create")
	}
	if !slices.ContainsFunc(full.RunGraph.Changes, func(c ResourceChange) bool {
		return c.Address == next && c.PreviousAddress == old && c.Action == "update"
	}) {
		t.Fatal("missing source of moved update")
	}
	if _, err := r.Prepare(ctx, Job{Target: target, Action: Plan, Addresses: []string{next}}, log); err == nil || !strings.Contains(err.Error(), "full plan") {
		t.Fatal("missing move guidance", err)
	}
	destroy := prepare(Destroy, old, next)
	if destroy.Review == nil || destroy.Counts.Remove != 1 || destroy.Review.Challenge == "" {
		t.Fatal("expected an isolated destructive review", destroy.Counts)
	}
	pair := prepare(Plan, old, next)
	if pair.Review == nil || pair.Counts != (Counts{Change: 1}) {
		t.Fatal("expected only the moved instance update", pair.Counts)
	}
	if _, err := r.Commit(ctx, pair.Review, "", log); err != nil {
		t.Fatal(err)
	}
	var addresses []string
	for _, resource := range prepare(State).Resources {
		addresses = append(addresses, resource.Address)
	}
	slices.Sort(addresses)
	if !slices.Equal(addresses, []string{"terraform_data.first", unchanged, next}) || prepare(Plan).Counts.Add != 1 {
		t.Fatal("move scope leaked", addresses)
	}
}

func TestVerifyEveryRequestedReplacement(t *testing.T) {
	const a, b = "a.one", "a.two"
	job := Job{Action: Replace, Addresses: []string{a, b}}
	for _, actions := range [][]string{{"delete/create", "create/delete"}, {"create/delete", "delete/create"}} {
		g := &RunGraph{Changes: []ResourceChange{
			{Address: a, Action: actions[0]},
			{Address: b, Action: actions[1]},
			{Address: "a.other", Action: "delete/create"},
		}}
		v := &Review{Job: job}
		if err := v.checkSelection(g); err != nil || !strings.Contains(v.Body, "Additional changes (1)") {
			t.Fatal("both replacement orders must be accepted", err)
		}
		for _, action := range []string{"move", "read", "update", "create", "delete", "create/forget", "unknown"} {
			g.Changes[1].Action = action
			if err := v.checkSelection(g); err == nil || !strings.Contains(err.Error(), b) {
				t.Fatal("unrelated replacement masked", action)
			}
		}
	}
	v := &Review{Job: job}
	if v.checkSelection(nil) == nil {
		t.Fatal("unverified replacement")
	}
	v.Job.Action = Plan
	if err := v.checkSelection(nil); err != nil || !strings.Contains(v.Body, "unavailable") {
		t.Fatal("ordinary targeted plan lost fallback", err)
	}
}

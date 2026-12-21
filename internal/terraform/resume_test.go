package terraform

import (
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestReopenPlan(t *testing.T) {
	r, root := cli(t)
	ctx := t.Context()
	targets, err := r.List(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	inputs, err := r.InputDigest(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	job := Job{Target: targets[0], Action: Plan, SourceHash: inputs}
	out, err := r.Prepare(ctx, job, func(string) {})
	if err != nil || out.Review == nil {
		t.Fatal(err)
	}
	v := out.Review
	p := v.Record()
	data, err := json.Marshal(p)
	if err != nil || p == nil || strings.Contains(string(data), "DO-NOT-LOG") || strings.Contains(string(data), root) {
		t.Fatal("unsafe or absent verification record")
	}
	restore := func() *Review { return p.Restore(v.work.dir, job, v.Counts, v.Expires) }
	altered := *p
	altered.LocalState = "changed"
	if _, err := r.Reopen(ctx, restore(), &altered); err == nil {
		t.Fatal("local state digest was not bound to the plan")
	}
	saved := restore()
	if saved == nil || saved.Body != "" {
		t.Fatal("expected a saved plan without rendered output")
	}
	changed := r
	changed.Env = append(slices.Clone(r.Env), "AWS_PROFILE=another-account")
	if _, err := changed.Reopen(ctx, saved, p); err == nil || errors.Is(err, ErrPlanInvalid) {
		t.Fatal("the wrong terminal should be refused without expiring another terminal's review")
	}
	saved.Expires = v.Expires.Add(time.Second)
	if _, err := r.Reopen(ctx, saved, p); err == nil {
		t.Fatal("extended a plan deadline")
	}
	saved = restore()
	review, err := r.Reopen(ctx, saved, p)
	if err != nil || review.Body != v.Body || review.work.source != v.work.source {
		t.Fatal("could not render plan with relative modules", err)
	}
	// Simulate opening a plan made by another Terraform version.
	v.version = "different"
	if _, err := r.Reopen(ctx, saved, v.Record()); !errors.Is(err, ErrPlanInvalid) {
		t.Fatal("different Terraform version", err)
	}
	write(t, root, "default.tfvars", "label = \"edited\"")
	if _, err := r.Reopen(ctx, saved, p); !errors.Is(err, ErrPlanInvalid) {
		t.Fatal("changed inputs", err)
	}
	write(t, root, "default.tfvars", "label = \"label-default\"")
	write(t, v.work.dir, "plan.tfplan", "tampered")
	if restore() != nil {
		t.Fatal("restored modified plan file")
	}
	if _, err := r.Reopen(ctx, saved, p); !errors.Is(err, ErrPlanInvalid) {
		t.Fatal("changed plan after startup", err)
	}
	if err := saved.Discard(); err != nil || restore() != nil {
		t.Fatal("discarded review still available", err)
	}
}

func TestReopenDestructivePlan(t *testing.T) {
	r, root := cli(t)
	ctx := t.Context()
	targets, err := r.List(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	log := func(string) {}
	out, err := r.Prepare(ctx, Job{Target: targets[0], Action: Plan}, log)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.Commit(ctx, out.Review, "", log); err != nil {
		t.Fatal(err)
	}
	inputs, err := r.InputDigest(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	job := Job{Target: targets[0], Action: Destroy, SourceHash: inputs}
	out, err = r.Prepare(ctx, job, log)
	if err != nil || out.Review == nil {
		t.Fatal(err)
	}
	v := out.Review
	p := v.Record()
	review, err := r.Reopen(ctx, p.Restore(v.work.dir, job, v.Counts, v.Expires), p)
	if err != nil || review.Challenge != "apply "+job.Target.Label() {
		t.Fatal("missing destructive confirmation", err)
	}
	if _, err = r.Commit(ctx, review, "", log); err == nil {
		t.Fatal("destroyed without typing the challenge")
	}
	if err := r.CheckReviews(ctx, []*Review{review}); err != nil {
		t.Fatal("unchanged restored plan", err)
	}
	// The lineage and serial still match. A changed state file must
	// stop both approval and a worker already past its group preflight.
	data, err := os.ReadFile(job.Target.Location)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(job.Target.Location, append(data, '\n'), 0600); err != nil {
		t.Fatal(err)
	}
	if err := r.CheckReviews(ctx, []*Review{review}); err == nil || !strings.Contains(err.Error(), "Reviews kept") {
		t.Fatal("restored plan accepted changed state", err)
	}
	if _, err := r.Commit(ctx, review, review.Challenge, log); err == nil || !strings.Contains(err.Error(), "local state changed") {
		t.Fatal("worker missed changed state", err)
	}
}

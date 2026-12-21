package terraform

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/tedilabs/terrafin/internal/project"
)

// PlanRecord accompanies a pending run in the private journal. Neither the
// rendered plan nor the environment or a standalone token digest goes to disk.
type PlanRecord struct {
	File, Version, Binding string
	LocalState             string `json:",omitempty"`
}

func (v *Review) Record() *PlanRecord {
	if v.planHash == "" || v.Job.SourceHash == "" || v.work.hash != v.Job.SourceHash {
		return nil
	}
	fields := []any{"plan-v1", v.Job, v.Counts, v.Expires.UnixNano(), v.planHash, v.version, v.envHash, v.credentialHash}
	if v.stateHash != "" {
		fields = append(fields, v.stateHash)
	}
	b, _ := json.Marshal(fields)
	return &PlanRecord{File: v.planHash, Version: v.version, LocalState: v.stateHash, Binding: fmt.Sprintf("%x", sha256.Sum256(b))}
}

var ErrPlanInvalid = errors.New("saved plan or inputs changed. Plan again")

func (p *PlanRecord) matches(dir string) bool {
	path := filepath.Join(dir, "plan.tfplan")
	if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() {
		return false
	}
	sum, err := digest(path)
	return err == nil && sum == p.File
}

// Restore only the lifetime and cleanup handle. No credentials, CLI calls
// or access to the original checkout are needed during daemon startup.
func (p *PlanRecord) Restore(dir string, job Job, counts Counts, expires time.Time) *Review {
	switch job.Action {
	case Plan, Destroy, Refresh, Replace:
	default:
		return nil
	}
	if p == nil || p.Version == "" || p.Binding == "" || job.SourceHash == "" || !p.matches(dir) {
		return nil
	}
	return &Review{Job: job, Counts: counts, Expires: expires, work: work{dir: dir}}
}

// Reopen uses the inspecting terminal, never the daemon's environment. Build
// a fresh immutable review so a simultaneous discard cannot grant approval.
func (r Runner) Reopen(ctx context.Context, saved *Review, p *PlanRecord) (*Review, error) {
	v, err := r.checkedPlan(ctx, saved, p)
	if err != nil {
		return nil, err
	}
	if err = r.renderPlan(ctx, v); err != nil {
		return nil, err
	}
	if len(v.Job.Addresses) > 0 {
		if err := v.checkSelection(r.runGraph(ctx, v, filepath.Join(v.work.dir, "plan.tfplan"))); err != nil {
			return nil, err
		}
	}
	return v, nil
}

func (r Runner) checkedPlan(ctx context.Context, saved *Review, p *PlanRecord) (*Review, error) {
	t := saved.Job.Target
	conf, err := project.Inspect(t.Root)
	if err != nil {
		return nil, err
	}
	source, hash, err := r.snapshot(ctx, t.Root, "", conf)
	if err != nil {
		return nil, err
	}
	if hash != saved.Job.SourceHash || conf.Kind != t.Backend || !p.matches(saved.work.dir) {
		return nil, ErrPlanInvalid
	}
	w := work{dir: saved.work.dir, root: t.Root, source: filepath.Join(saved.work.dir, source), hash: hash, conf: conf}
	dir, err := filepath.EvalSymlinks(w.dir)
	if err != nil {
		return nil, ErrPlanInvalid
	}
	if real, err := filepath.EvalSymlinks(w.source); err != nil || real != filepath.Join(dir, source) {
		return nil, ErrPlanInvalid
	}
	v := &Review{Job: saved.Job, Counts: saved.Counts, Expires: saved.Expires,
		work: w, envHash: r.fingerprint(t.Hosted()), planHash: p.File, stateHash: p.LocalState, version: p.Version}
	if t.Hosted() {
		if _, err := r.reviewHost(ctx, conf, v); err != nil {
			return nil, err
		}
	}
	if *v.Record() != *p {
		return nil, errors.New("saved review does not match this execution environment or credentials. Use the original environment or plan again")
	}
	version, err := r.version(ctx, w)
	if err != nil {
		return nil, err
	}
	if version != p.Version {
		return nil, fmt.Errorf("%w (Terraform version changed)", ErrPlanInvalid)
	}
	if err = r.verify(ctx, v); err != nil {
		return nil, err
	}
	return v, nil
}

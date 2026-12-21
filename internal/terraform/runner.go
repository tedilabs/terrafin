package terraform

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/tedilabs/terrafin/internal/project"
)

var ErrWorkspaceFileChanged = errors.New("workspace .tfvars changed. Press Ctrl+L to reload inputs")

type Log func(string)
type Action string

const (
	Plan    Action = "plan"
	Destroy Action = "destroy"
	Refresh Action = "refresh"
	Replace Action = "replace"
	Apply   Action = "apply"
)

type Job struct {
	Target      Target
	Action      Action
	Addresses   []string
	Destination string
	SourceHash  string
	// A destroy plan can omit previous_address. Preserve only moves the
	// operator explicitly selected, separately from the CLI arguments.
	MovedFrom    map[string]string `json:",omitempty"`
	stateVersion string            // Bound by the daemon. Never serialized with a run.
}

func (j Job) Targeted() bool {
	return len(j.Addresses) > 0 && (j.Action == Plan || j.Action == Destroy)
}

// A moved address can make Terraform ignore -replace while still planning
// unrelated work. Require evidence for every requested replacement.
func (v *Review) checkSelection(graph *RunGraph) error {
	if len(v.Job.Addresses) == 0 {
		return nil
	}
	if graph == nil && v.Job.Action == Replace {
		return errors.New("cannot verify replacements in the saved plan. Plan again")
	}
	summary := "Additional changes unavailable. Check the complete plan below."
	if graph != nil {
		selected := make(map[string]bool, len(v.Job.Addresses))
		for _, addr := range v.Job.Addresses {
			selected[addr] = false
		}
		var extra []string
		for _, change := range graph.Changes {
			if _, requested := selected[change.Address]; !requested {
				extra = append(extra, "  "+change.Action+"  "+change.Address)
			} else if change.Action == "delete/create" || change.Action == "create/delete" {
				selected[change.Address] = true
			}
		}
		if v.Job.Action == Replace {
			for _, addr := range v.Job.Addresses {
				if !selected[addr] {
					return fmt.Errorf("no replacement for %s. Check moves and reload State", addr)
				}
			}
		}
		summary = fmt.Sprintf("Additional changes (%d) outside your selection", len(extra))
		if len(extra) > 0 {
			summary += "\n" + strings.Join(extra, "\n")
		}
	}
	if v.Job.Action == Replace {
		summary = "Apply includes all changes in this workspace plan.\n" + summary
	} else {
		summary += "\nRun a full plan afterwards to check for omitted changes."
	}
	v.Body = text(summary) + "\n\n" + v.Body
	return nil
}

type Counts struct{ Add, Change, Remove, Import, Forget int }

func (c Counts) RemovesBindings() bool { return c.Remove > 0 || c.Forget > 0 }

func (c Counts) String() string {
	s := fmt.Sprintf("+%d  ~%d  -%d", c.Add, c.Change, c.Remove)
	if c.Forget > 0 {
		if c.Add+c.Change+c.Remove == 0 {
			s = fmt.Sprintf("forget %d", c.Forget)
		} else {
			s += fmt.Sprintf("  forget %d", c.Forget)
		}
	}
	if c.Import != 0 {
		s += fmt.Sprintf("  import %d", c.Import)
	}
	return s
}

type Outcome struct {
	Counts     Counts
	Clean      bool
	Review     *Review
	RunGraph   *RunGraph
	CleanupErr error
	Recovery   string
	Backup     string
	StateRead
	StateCache string
}

// The core owns review lifetimes. Only a PlanRecord can survive a restart.
type Review struct {
	Job                        Job
	Body, Challenge            string
	Expires                    time.Time
	Counts                     Counts
	work                       work
	planHash, envHash, version string
	stateHash                  string
	credentialHash             [32]byte
	lock                       Lock
	consumed                   atomic.Bool
}

func (v *Review) Discard() error {
	if v.consumed.CompareAndSwap(false, true) {
		return v.work.remove()
	}
	return nil
}

func (r Runner) version(ctx context.Context, w work) (string, error) {
	out, err := r.capture(ctx, w, "", "version", "-json")
	if err != nil {
		return "", err
	}
	var v struct {
		Version string `json:"terraform_version"`
	}
	if json.Unmarshal(out, &v) != nil || v.Version == "" {
		return "", errors.New("cannot identify Terraform CLI")
	}
	return v.Version, nil
}

func (r Runner) Prepare(ctx context.Context, j Job, log Log) (result Outcome, err error) {
	t := j.Target
	if j.Action.Project() {
		return result, r.maintain(ctx, j, log)
	}
	if t.Problem != "" {
		return result, errors.New(t.Problem)
	}
	if !project.ValidName(t.Workspace) || t.Key == "" {
		return result, errors.New("workspace required")
	}
	c, err := project.Inspect(t.Root)
	if err != nil {
		return result, err
	}
	if c.Kind != t.Backend {
		return result, errors.New("backend changed. Reload the project")
	}
	w, err := r.stage(ctx, t.Root, c)
	if err != nil {
		return result, err
	}
	defer func() {
		if result.Review == nil {
			r.finish(w, &result, &err)
		}
	}()
	if j.SourceHash != "" && w.hash != j.SourceHash {
		return result, errors.New("project inputs changed in the queue. Plan again")
	}
	if !j.Action.IsState() && varFile(w.source, t.Workspace) != t.VarFile {
		return result, ErrWorkspaceFileChanged
	}
	version, err := r.version(ctx, w)
	if err != nil {
		return result, err
	}
	log("Terraform " + version + " · " + t.Backend + " · " + t.Workspace)
	v := &Review{Job: j, work: w, envHash: r.fingerprint(t.Hosted()), version: version}
	if t.Hosted() {
		if j.Action == Unlock {
			return r.prepareHostedUnlock(ctx, v)
		}
		if version != "1.16.3" {
			return result, errors.New("use Terraform 1.16.3 for HCP and TFE Local mode")
		}
	}
	if c.Kind == "local" || t.Hosted() {
		if err = r.verify(ctx, v); err != nil {
			return result, err
		}
	}
	var source StateSource
	var binding string
	if j.Action == State {
		source, _ = (&Discovery{Runner: r}).StateSource(ctx, t)
		if source.Version != "" && r.Details != nil {
			binding = "state-v2/" + version + "/" + w.hash + "/" + v.envHash
			rows, readErr := r.Details.ReadDetails(ctx, source, binding)
			if readErr != nil {
				// Do not repeat a denied or timed-out key request after the live read.
				binding = ""
			} else if rows != nil {
				return Outcome{StateRead: StateRead{Resources: rows, Version: source.revision()}, StateCache: "verified cache"}, nil
			}
		}
	}
	log("Initializing isolated working directory")
	if err = r.init(ctx, w, t.Workspace, log); err != nil {
		return result, err
	}
	if err = r.verify(ctx, v); err != nil {
		return result, err
	}
	if j.Action == State {
		return r.readState(ctx, v, source, binding)
	}
	if j.Action.IsState() {
		return r.prepareState(ctx, v)
	}
	file := filepath.Join(w.dir, "plan.tfplan")
	args := []string{"plan", "-json", "-input=false", "-detailed-exitcode", "-lock-timeout=" + r.Timeout.String(), "-out=" + file}
	flag := "-target="
	switch j.Action {
	case Destroy:
		args = append(args, "-destroy")
	case Refresh:
		if len(j.Addresses) > 0 {
			return result, errors.New("refresh-only cannot be targeted")
		}
		args = append(args, "-refresh-only")
	case Replace:
		if len(j.Addresses) == 0 {
			return result, errors.New("select a resource to replace")
		}
		flag = "-replace="
	case Plan:
	default:
		return result, errors.New("unknown action")
	}
	for _, addr := range j.Addresses {
		if addr == "" || strings.ContainsAny(addr, "\n\r\x00") {
			return result, errors.New("invalid address")
		}
		args = append(args, flag+addr)
	}
	if t.VarFile != "" {
		log("Using " + t.VarFile)
		args = append(args, "-var-file="+t.VarFile)
	}
	if j.Action == Plan {
		log("Planning changes")
	} else {
		log("Planning " + string(j.Action))
	}
	if t.Backend == "local" {
		if v.stateHash, err = localStateHash(t.Location); err != nil {
			return result, err
		}
	}
	code, err := r.stream(ctx, w, t.Workspace, log, &result, args...)
	if err != nil {
		return result, err
	}
	if code == 0 {
		if j.Action == Replace {
			return result, errors.New("no replacement planned. Reload State and select again")
		}
		result.Clean = true
		return result, nil
	}
	if err = v.checkLocalState(); err != nil {
		return result, err
	}
	v.planHash, err = digest(file)
	if err != nil {
		return result, err
	}
	v.Counts = result.Counts
	if err = r.renderPlan(ctx, v); err != nil {
		return result, err
	}
	result.RunGraph = r.runGraph(ctx, v, file)
	if err = v.checkSelection(result.RunGraph); err != nil {
		return result, err
	}
	v.Expires = time.Now().Add(time.Hour)
	result.Review = v
	return result, nil
}

func (r Runner) renderPlan(ctx context.Context, v *Review) error {
	t := v.Job.Target
	body, err := r.capture(ctx, v.work, t.Workspace, "show", "-no-color", filepath.Join(v.work.dir, "plan.tfplan"))
	if err != nil {
		return err
	}
	v.Body = text(string(body))
	if strings.TrimSpace(v.Body) == "" {
		return errors.New("empty saved plan output. Plan again")
	}
	if v.Job.Action == Destroy || v.Counts.RemovesBindings() {
		v.Challenge = "apply " + t.Label()
	}
	return nil
}

func (v *Review) checkLocalState() error {
	t := v.Job.Target
	if t.Backend != "local" || v.stateHash == "" {
		return nil
	}
	if t.Workspace != "default" {
		_, dir := v.work.conf.LocalPaths(t.Root)
		if info, err := os.Lstat(filepath.Join(dir, t.Workspace)); err != nil || !info.IsDir() {
			return fmt.Errorf("%s local workspace unavailable. Reload and plan again", t.Label())
		}
	}
	if localStatePath(t.Root, v.work.conf, t.Workspace) != t.Location {
		return fmt.Errorf("%s local state path changed. Reload and plan again", t.Label())
	}
	current, err := localStateHash(t.Location)
	if err != nil || current != v.stateHash {
		return fmt.Errorf("%s local state changed or could not be verified. Plan again", t.Label())
	}
	return nil
}

// PlanCheckError identifies the failed entry in the submitted approval order.
type PlanCheckError struct {
	Index   int
	Message string
}

func (e *PlanCheckError) Error() string { return e.Message }

// CheckReviews verifies the acting terminal before consuming any member of
// a batch. Each worker still rechecks its inputs and backend before writing.
func (r Runner) CheckReviews(ctx context.Context, reviews []*Review) error {
	type input struct {
		source, env string
		credential  [32]byte
	}
	roots := map[string]input{}
	for i, v := range reviews {
		t := v.Job.Target
		current, ok := roots[t.Root]
		if !ok {
			current.env = r.fingerprint(t.Hosted())
			source, err := r.InputDigest(ctx, t.Root)
			if err != nil {
				return err
			}
			current.source = source
			if t.Hosted() {
				host, err := r.hosted(ctx, v.work.conf)
				if err != nil {
					return err
				}
				current.credential = sha256.Sum256([]byte(host.token))
			}
			roots[t.Root] = current
		}
		if current.env != v.envHash || current.credential != v.credentialHash {
			return fmt.Errorf("%s execution environment or credentials changed.\nReview kept. Use the original environment or prepare a new review.", t.Label())
		}
		if current.source != v.work.hash {
			return fmt.Errorf("%s project inputs changed. Plan and review again", t.Label())
		}
		if !v.Job.Action.IsState() {
			if len(reviews) > 1 && t.Backend == "local" && v.stateHash == "" {
				return &PlanCheckError{i, t.Label() + " missing local state check. Plan again before group approval"}
			}
			if err := v.checkLocalState(); err != nil {
				return &PlanCheckError{i, err.Error() + ".\nNo apply started. Reviews kept"}
			}
			sum, err := digest(filepath.Join(v.work.dir, "plan.tfplan"))
			if err != nil || sum != v.planHash {
				return &PlanCheckError{i, t.Label() + " saved plan missing or changed"}
			}
		}
	}
	return ctx.Err()
}

func (r Runner) Commit(ctx context.Context, v *Review, challenge string, log Log) (out Outcome, err error) {
	if v == nil || challenge != v.Challenge {
		return out, errors.New("confirmation does not match")
	}
	if !v.consumed.CompareAndSwap(false, true) {
		return out, errors.New("review has already been consumed")
	}
	w := v.work
	t := v.Job.Target
	defer r.finish(w, &out, &err)
	if !time.Now().Before(v.Expires) {
		return out, errors.New("review expired. Plan again")
	}
	if r.fingerprint(t.Hosted()) != v.envHash {
		return out, errors.New("execution environment changed. Plan again")
	}
	if err = r.verify(ctx, v); err != nil {
		return out, err
	}
	version, err := r.version(ctx, w)
	if err != nil || version != v.version {
		return out, errors.New("the Terraform version changed. Plan again")
	}
	_, hash, err := r.snapshot(ctx, t.Root, "", w.conf)
	if err != nil {
		return out, err
	}
	if hash != w.hash {
		return out, errors.New("source or inputs changed. Plan again")
	}
	if v.Job.Action.IsState() {
		return r.commitState(ctx, v, log)
	}
	file := filepath.Join(w.dir, "plan.tfplan")
	sum, err := digest(file)
	if err != nil || sum != v.planHash {
		return out, errors.New("saved plan missing or changed")
	}
	if err := v.checkLocalState(); err != nil {
		return out, err
	}
	log("Applying the reviewed plan")
	_, err = r.stream(ctx, w, t.Workspace, log, &out, "apply", "-input=false", "-json", "-lock-timeout="+r.Timeout.String(), file)
	return out, err
}

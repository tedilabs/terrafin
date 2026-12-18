package core

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	tf "github.com/tedilabs/terrafin/internal/terraform"
)

// Request is generated once per user intent and reused only on delivery retry.
type Batch struct {
	Request   string
	Jobs      []tf.Job
	Confirmed bool
	Retry     int
}
type Choice struct {
	ID            int
	Challenge     string
	WriterStopped bool
}
type Approval struct {
	Request   string
	Items     []Choice
	Confirmed bool
}

type Details struct {
	Body, Challenge string
	Resources       []tf.Resource
}

func (a *Client) Inspect(id int) (Details, error) {
	c := a.core
	c.mu.Lock()
	defer c.mu.Unlock()
	if a.session == nil {
		return Details{}, errors.New("attach a session first")
	}
	k := key{a.session.ID, id}
	if v, ok := c.reviews[k]; ok && time.Now().Before(v.Expires) {
		a.seen[id] = true
		return Details{Body: v.Body, Challenge: v.Challenge}, nil
	}
	if rows, ok := c.resources[k]; ok {
		return Details{Resources: rows}, nil
	}
	return Details{}, errors.New("details unavailable. Reload state or prepare a new plan")
}

func (s *Session) submitted(request string) []int {
	var ids []int
	for _, r := range s.Runs {
		if r.Request == request {
			ids = append(ids, r.ID)
		}
	}
	return ids
}

func (s *Session) validate(j tf.Job, confirmed bool) error {
	t := j.Target
	p, ok := s.Project(t.Root)
	if !ok || p.Problem != "" {
		return errors.New("project unavailable. Rescan first")
	}
	if p.Candidate && !confirmed {
		return errors.New("confirm this directory is a root module")
	}
	if j.Action.Project() {
		if t != (tf.Target{Root: p.Path}) || len(j.Addresses) != 0 || j.Destination != "" {
			return errors.New("invalid project action")
		}
		if j.Action != tf.Validate && !confirmed {
			return errors.New("confirm project changes first")
		}
		return nil
	}
	if t.Key == "" || t.Backend != p.Kind || !slices.Contains(s.Workspaces[t.Root], t) {
		return errors.New("workspace changed. Reload before running")
	}
	if t.Problem != "" {
		return errors.New(t.Problem)
	}
	if j.Action != tf.Move && j.Action != tf.Unlock && j.Destination != "" {
		return errors.New("unexpected destination")
	}
	switch j.Action {
	case tf.Unlock:
		if (t.Backend != "s3" && !t.Hosted()) || j.Destination == "" || len(j.Addresses) > 0 {
			return errors.New("one remote workspace and its lock ID are required")
		}
	case tf.State, tf.Refresh, tf.Delete:
		if len(j.Addresses) > 0 {
			return errors.New("unexpected resource selection")
		}
	case tf.Plan, tf.Destroy, tf.Move, tf.Forget, tf.Replace:
	default:
		return errors.New("invalid action. Apply a reviewed plan instead")
	}
	return nil
}

func (a *Client) Submit(ctx context.Context, b Batch) ([]int, error) {
	c := a.core
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := a.control(); err != nil {
		return nil, err
	}
	s := a.session
	if b.Request == "" || len(b.Jobs) == 0 {
		return nil, errors.New("select a target")
	}
	if prev := s.submitted(b.Request); len(prev) != 0 {
		return prev, nil
	}
	if len(b.Jobs) > 1 && (!b.Confirmed || b.Jobs[0].Action.IsState()) {
		return nil, errors.New("confirm a valid batch first")
	}
	if b.Retry != 0 {
		old := s.Run(b.Retry)
		if old == nil || len(b.Jobs) != 1 || old.Status != Failed && old.Status != Canceled && old.Status != Interrupted || old.Job.Action == tf.Unlock || old.Job.Target.Key != b.Jobs[0].Target.Key || old.Job.Target.Root != b.Jobs[0].Target.Root || old.Job.Action != b.Jobs[0].Action {
			return nil, errors.New("cannot retry this run")
		}
	}
	targets := map[string]bool{}
	var tasks []*task
	for _, j := range b.Jobs {
		if err := s.validate(j, b.Confirmed); err != nil {
			return nil, err
		}
		id := j.Target.Key
		if j.Action.Project() {
			id = j.Target.Root
		}
		if targets[id] || j.Action != b.Jobs[0].Action {
			return nil, errors.New("duplicate target or mixed actions")
		}
		targets[id] = true
		if err := c.allowed(j); err != nil {
			return nil, err
		}
		if j.Action == tf.Unlock || j.Action == tf.Delete {
			if !c.available(s, j) {
				return nil, errors.New("workspace or session busy. Check running jobs")
			}
		}
		j.SourceHash = ""
		j.Addresses = slices.Clone(j.Addresses)
		tasks = append(tasks, &task{job: j, parent: b.Retry})
	}
	if action := tasks[0].job.Action; !action.IsState() && !action.Project() {
		// Hash once per root, outside the scheduler lock. Recheck ownership,
		// submission identity and the catalog after filesystem I/O.
		runner := tf.Runner{Data: c.dir, Env: a.env}
		c.mu.Unlock()
		err := pin(ctx, runner, tasks)
		c.mu.Lock()
		if err != nil {
			return nil, err
		}
		if err = a.control(); err != nil {
			return nil, err
		}
		if a.session != s {
			return nil, errors.New("session changed")
		}
		if prev := s.submitted(b.Request); len(prev) > 0 {
			return prev, nil
		}
		for _, t := range tasks {
			if err = s.validate(t.job, b.Confirmed); err != nil {
				return nil, err
			}
			if err = c.allowed(t.job); err != nil {
				return nil, err
			}
		}
	}
	return a.enqueue(b.Request, tasks)
}

func pin(ctx context.Context, runner tf.Runner, tasks []*task) error {
	digests := map[string]string{}
	for _, t := range tasks {
		root := t.job.Target.Root
		if digests[root] == "" {
			digest, err := runner.InputDigest(ctx, root)
			if err != nil {
				return err
			}
			digests[root] = digest
		}
		t.job.SourceHash = digests[root]
	}
	return nil
}

func (a *Client) Approve(b Approval) ([]int, error) {
	c := a.core
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := a.control(); err != nil {
		return nil, err
	}
	s := a.session
	if b.Request == "" || !b.Confirmed || len(b.Items) == 0 {
		return nil, errors.New("confirm at least one reviewed plan")
	}
	if prev := s.submitted(b.Request); len(prev) != 0 {
		return prev, nil
	}
	seen := map[string]bool{}
	var tasks []*task
	for _, item := range b.Items {
		v := c.reviews[key{s.ID, item.ID}]
		if v == nil || !time.Now().Before(v.Expires) {
			return nil, errors.New("review no longer valid")
		}
		j := v.Job
		if len(tasks) > 0 && tasks[0].job.Action != j.Action || len(b.Items) > 1 && j.Action.IsState() {
			return nil, errors.New("cannot combine these approvals")
		}
		if !a.seen[item.ID] || item.Challenge != v.Challenge {
			return nil, fmt.Errorf("inspect and confirm #%d first", item.ID)
		}
		if j.Action == tf.Unlock && !item.WriterStopped {
			return nil, errors.New("verify the writer stopped and state is safe")
		}
		if err := s.validate(j, true); err != nil {
			return nil, err
		}
		if err := c.allowed(j); err != nil {
			return nil, err
		}
		if seen[j.Target.Key] || c.busy(j) {
			return nil, fmt.Errorf("%s is busy or selected twice", j.Target.Label())
		}
		if (j.Action == tf.Unlock || j.Action == tf.Delete) && !c.available(s, j) {
			return nil, errors.New("no free slot. Review again when idle")
		}
		seen[j.Target.Key] = true
		tasks = append(tasks, &task{job: j, parent: item.ID, review: v, challenge: item.Challenge})
	}
	return a.enqueue(b.Request, tasks)
}

func (a *Client) enqueue(request string, tasks []*task) ([]int, error) {
	c, s := a.core, a.session
	group := len(s.Runs) + 1
	now := time.Now()
	var ids []int
	var changes []Run
	var events []Event
	var newRuns []Run
	for _, t := range tasks {
		id := group + len(newRuns)
		t.key = key{s.ID, id}
		t.executor = c.makeExecutor(a.env, s.Settings.LockTimeout, t.slot())
		run := Run{ID: id, Group: group, Parent: t.parent, Request: request, Job: t.job, Action: t.job.Action, Status: Queued, Submitted: now}
		if t.review != nil {
			run.Commit = true
			if !run.Action.IsState() {
				run.Action = tf.Apply
			}
			r := *s.Run(t.parent)
			r.Status = Used
			changes = append(changes, r)
		}
		changes = append(changes, run)
		newRuns = append(newRuns, run)
		ids = append(ids, id)
		line := "Queued " + string(run.Action) + " · " + t.job.Target.Label()
		if run.Commit {
			line = fmt.Sprintf("Confirmed #%d · %s", t.parent, t.job.Target.Location)
		}
		if len(t.job.Addresses) > 0 {
			line += " · " + strings.Join(t.job.Addresses, ", ")
		}
		events = append(events, Event{Run: id, Time: now, Line: line})
	}
	next := *s
	next.Updated = now
	if err := c.save(&next, changes, events...); err != nil {
		return nil, err
	}
	s.Runs = append(s.Runs, newRuns...)
	s.Updated = now
	for _, t := range tasks {
		if t.review != nil {
			s.Run(t.parent).Status = Used
			delete(c.reviews, key{s.ID, t.parent})
			delete(a.seen, t.parent)
		}
	}
	c.tasks = append(c.tasks, tasks...)
	c.schedule()
	return ids, nil
}

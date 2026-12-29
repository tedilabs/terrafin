package tui

import (
	"crypto/rand"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/tedilabs/terrafin/internal/core"
	d "github.com/tedilabs/terrafin/internal/daemon"
	tf "github.com/tedilabs/terrafin/internal/terraform"
)

var actions = map[string]tf.Action{
	"p": tf.Plan, "a": tf.Plan, "d": tf.Destroy, "destroy-plan": tf.Destroy, "r": tf.Refresh,
	"i": tf.Init, "u": tf.Upgrade, "fmt": tf.Format, "v": tf.Validate,
}

// A reload can remove a workspace or rebind its name to a different state.
// Never silently submit the surviving subset of an explicit selection.
type marks map[string]tf.Target

func (s marks) contains(r row) bool {
	target, ok := s[r.id]
	return ok && target == r.target
}

func (m *model) markedRows(rows rowList, selected []row) []row {
	selected = slices.Grow(selected, len(m.marked))
	for i := range rows.len() {
		r := m.rowAt(rows, i)
		if m.marked.contains(r) {
			selected = append(selected, r)
		}
	}
	if len(selected) != len(m.marked) {
		clear(selected)
		return selected[:0]
	}
	return selected
}

func (m *model) selection() []row {
	if m.focus == list && len(m.marked) != 0 {
		return m.markedRows(m.listRows(false), nil)
	}
	if r, ok := m.current(m.focus == explorer); ok {
		return []row{r}
	}
	return nil
}

// The tree has its own cursor, independent of the list behind it. A Run's
// retry key, for example, means refresh when a tree node has focus.
func (m *model) actionView() string {
	if m.focus == explorer {
		r, _ := m.current(true)
		return r.kind
	}
	return m.view
}

func (m *model) action(e *tcell.EventKey) bool {
	if m.focus == preview {
		return false
	}
	k, ch := e.Key(), e.Rune()
	if m.focus == list && isDependencyView(m.view) {
		return k == tcell.KeyRune && m.dependencyKey(ch)
	}
	if m.focus == list && (k == tcell.KeyCtrlA || k == tcell.KeyRune && ch == ' ') {
		if m.view == runs {
			return false
		}
		if m.marked == nil {
			m.marked = marks{}
		}
		if k == tcell.KeyCtrlA {
			clear(m.marked)
			rows := m.listRows(false)
			for i := range rows.len() {
				r := m.rowAt(rows, i)
				m.marked[r.id] = r.target
			}
		} else if r, ok := m.current(false); ok {
			if m.marked.contains(r) {
				delete(m.marked, r.id)
			} else {
				m.marked[r.id] = r.target
			}
		}
		return true
	}
	return k == tcell.KeyRune && m.targetAction(string(ch))
}

func (m *model) targetAction(key string) bool {
	view := m.actionView()
	if key == "x" && view == stateView {
		m.notice("Use :forget to review removing one binding")
		return true
	}
	if view == workspaces || view == projects {
		switch key {
		case "m", "o":
			if r, ok := m.current(m.focus == explorer); ok {
				m.switchToScope(dependencyView(key), dependencyScope{"Project", r.project.Path})
			}
			return true
		case "x":
			m.notice("Use :delete-workspace on one empty workspace")
			return true
		case "f":
			m.notice("Use :fmt to review formatting files in place")
			return true
		}
	}
	if view == runs {
		if r, ok := m.current(false); ok {
			return m.runAction(r.run, key)
		}
		return false
	}
	if key == "b" && view == stateView {
		m.stateTargets()
		return true
	}
	if view == stateView && key == "s" {
		m.startState(tf.Job{Target: m.state.target, Action: tf.State})
		return true
	}
	if m.focus == list && len(m.marked) > 0 && (actions[key] != "" || key == "s" || key == "m" || key == "e" || key == "forget" || key == "delete-workspace" || key == "unlock") && len(m.selection()) == 0 {
		m.notice("Selection changed · Esc to clear and select again")
		return true
	}
	if m.stateAction(key) {
		return true
	}
	action, ok := actions[key]
	if !ok {
		return false
	}
	if view == stateView {
		m.notice("Whole-project or workspace action · return to Workspaces first")
		return true
	}
	rows := m.selection()
	if len(rows) == 0 {
		m.notice("Select a target first")
		return true
	}
	if action.Project() {
		seen := map[string]bool{}
		var jobs []tf.Job
		for _, r := range rows {
			path := r.project.Path
			if seen[path] {
				continue
			}
			seen[path] = true
			jobs = append(jobs, tf.Job{Target: tf.Target{Root: path}, Action: action})
		}
		m.maintenance(jobs)
		return true
	}
	review := key == "a" || key == "d" || key == "r"
	if rows[0].kind == projects {
		m.expandProjects(rows, action, review)
	} else {
		jobs := make([]tf.Job, 0, len(rows))
		for _, r := range rows {
			jobs = append(jobs, tf.Job{Target: r.target, Action: action})
		}
		m.plan(jobs, review, false)
	}
	return true
}

func (m *model) expandProjects(projects []row, action tf.Action, review bool) {
	// Look up every target before displaying a fixed scope. Canceling this
	// dialog or a partial lookup must never start a subset of the batch.
	wait := m.progress("Loading all workspaces")
	wait.popup = &projectPopup{}
	var next func(int)
	next = func(i int) {
		if m.dialog != wait {
			return
		}
		req := d.Request{Op: d.Snapshot}
		if i < len(projects) {
			req = d.Request{Op: d.Load, Root: projects[i].project.Path}
			wait.body = fmt.Sprintf("%d / %d   %s", i+1, len(projects), req.Root)
		}
		m.send(req, func(out d.Response, err error) {
			if m.dialog != wait {
				return
			}
			if err != nil {
				m.dialog = nil
				m.message("Workspace lookup failed", req.Root+"\n\n"+err.Error()+"\n\nNo runs started.")
				m.dialog.popup = wait.popup
				return
			}
			if i < len(projects) {
				next(i + 1)
				return
			}
			m.dialog = nil
			m.setSnapshot(out.Snapshot)
			var jobs []tf.Job
			for _, r := range projects {
				items := m.snap.Workspaces[r.project.Path]
				if len(items) == 0 {
					m.message("No workspaces", r.project.Path+"\nNo runs started.")
					m.dialog.popup = wait.popup
					return
				}
				for _, t := range items {
					jobs = append(jobs, tf.Job{Target: t, Action: action})
				}
			}
			m.plan(jobs, review, true)
		})
	}
	next(0)
}

func location(t tf.Target) string {
	if t.Backend == "local" {
		if relative, err := filepath.Rel(t.Root, t.Location); err == nil && filepath.IsLocal(relative) {
			return relative
		}
	}
	return t.Location
}

func (m *model) target(j tf.Job) string {
	t := j.Target
	s := m.label(t)
	if t.ServerName != "" && t.ServerName != t.Workspace {
		s += " → " + t.ServerName
	}
	if t.VarFile != "" {
		s += "  ·  " + t.VarFile
	}
	if p, ok := m.snap.Project(t.Root); ok && p.Candidate {
		s += "  ·  confirm local root"
	}
	s += "\n    " + t.Root
	if t.Location != "" {
		s += "\n    " + t.Location
	}
	if j.Action == tf.Replace {
		s += "\nFull workspace · Forced replacements"
	}
	if len(j.Addresses) != 0 {
		s += "\n    " + strings.Join(j.Addresses, ", ")
	}
	return s
}

func (m *model) plan(jobs []tf.Job, review, all bool) {
	if len(jobs) == 0 {
		return
	}
	action := jobs[0].Action
	var source *targetPicker
	if m.dialog != nil {
		source = m.dialog.targets
	}
	items := make([]reviewItem, len(jobs))
	var create []tf.Job
	var lines []string
	var popup *projectPopup
	if all {
		popup = &projectPopup{rows: make([]projectTarget, 0, len(jobs))}
	} else {
		lines = make([]string, 0, len(jobs)+1)
	}
	lastRoot := ""
	skipped := 0
	verifyInputs := false
	multi := slices.ContainsFunc(jobs, func(j tf.Job) bool { return j.Target.Root != jobs[0].Target.Root })
	roots := 0
	candidate := false
	for i, j := range jobs {
		r := &items[i]
		r.job, r.skip = j, j.Target.Problem
		if review && r.skip == "" {
			r.id = m.match(j)
		}
		note, warning := "new plan", ""
		switch {
		case r.skip != "":
			note = "Blocked · " + r.skip
			skipped++
		case r.id != 0:
			note = fmt.Sprintf("saved #%d", r.id)
			warning = m.inputWarning(m.snap.Run(r.id))
			verifyInputs = verifyInputs || warning != ""
		default:
			if create == nil {
				create = make([]tf.Job, 0, len(jobs)-i)
			}
			create = append(create, j)
		}
		t := j.Target
		var header string
		confirmRoot := false
		if t.Root != lastRoot {
			lastRoot = t.Root
			roots++
			header = t.Root + "  ·  " + t.Backend
			if p, ok := m.snap.Project(lastRoot); ok && p.Candidate {
				candidate, confirmRoot = true, true
				header += "  ·  confirm local root"
			}
		}
		if all {
			if !multi && header != "" {
				popup.root, header = header, ""
			}
			if r.skip != "" {
				note, warning = "blocked", r.skip
			} else if r.id == 0 {
				note = "new"
			}
			popup.rows = append(popup.rows, projectTarget{
				header: header, confirmRoot: confirmRoot, project: m.projectName(t.Root), workspace: t.Workspace, plan: note,
				state: location(t), varFile: t.VarFile, warning: warning,
			})
			continue
		}
		if header != "" {
			lines = append(lines, header)
		}
		line := t.Workspace
		if multi {
			line = m.label(t)
		}
		if t.ServerName != "" && t.ServerName != t.Workspace {
			line += " → " + t.ServerName
		}
		if t.VarFile != "" {
			line += "  ·  " + t.VarFile
		}
		line = fmt.Sprintf("%d.  %s  ·  %s\n    %s", i+1, note, line, location(t))
		if len(j.Addresses) > 0 && (source == nil || !j.Targeted()) {
			line += "\n    " + strings.Join(j.Addresses, "\n    ")
		}
		if warning != "" {
			line += "\n    Warning · " + warning
		}
		lines = append(lines, line)
	}
	if skipped == len(items) {
		m.message("No eligible targets", strings.Join(lines, "\n\n"))
		if all {
			m.dialog.popup = popup
			m.dialog.scope = countLabel(skipped, "blocked workspace") + " · No runs started"
		}
		return
	}
	proceed := func(string) {
		if source != nil && !m.validTargets(source) {
			m.dialog.error = "Source changed · reopen Targets"
			return
		}
		if all {
			for _, j := range jobs {
				m.expanded[j.Target.Root] = true
			}
		}
		if all && m.focus != explorer {
			m.root = jobs[0].Target.Root
			m.cursor[projects] = m.root
			m.cursor["tree"] = m.root
		}
		if len(create) == 0 {
			m.compare(items)
			return
		}
		m.submit(core.Batch{Jobs: create, Confirmed: true}, func(ids []int) {
			if review {
				index := 0
				for i := range items {
					if items[i].id == 0 && items[i].skip == "" {
						items[i].id = ids[index]
						index++
					}
				}
				m.compare(items)
			}
		})
	}
	if len(jobs) == 1 && (m.focus == explorer || len(m.marked) == 0) && !all && !candidate && len(jobs[0].Addresses) == 0 && action == tf.Plan {
		proceed("")
		return
	}
	scope := fmt.Sprintf("%d selected", len(jobs))
	if all {
		scope = "All " + countLabel(len(jobs), "workspace")
		if len(jobs) == 1 {
			scope = "Only workspace"
		}
		if m.focus == explorer && m.view == workspaces && m.filter != "" && m.root == lastRoot {
			if hidden := len(jobs) - len(m.rows(false)); hidden > 0 {
				scope += fmt.Sprintf(" · %d hidden by filter", hidden)
			}
		}
	}
	if skipped > 0 {
		scope += fmt.Sprintf(" · %d blocked", skipped)
	}
	title := "Plan changes"
	note := "Review each saved plan before applying."
	switch action {
	case tf.Plan:
		if all {
			note = "No changes will be applied."
			if review {
				title = "Review plans"
			}
		}
	case tf.Destroy:
		title = "Plan destruction"
		note = "No objects will be removed during planning."
		if all {
			note = "Planning won't delete any resources."
		}
	case tf.Refresh:
		title = "Refresh-only plan"
		note = "Review state updates before applying."
	case tf.Replace:
		title = "Plan replacement"
		scope = "Full workspace · " + countLabel(len(jobs[0].Addresses), "replacement")
		note = "Replacement can destroy objects. Apply includes other changes too."
	}
	if candidate {
		note += " Confirm each candidate is a Terraform root module."
	}
	if jobs[0].Targeted() {
		scope = countLabel(len(jobs[0].Addresses), "target")
		if source != nil {
			if len(jobs[0].Addresses) > len(source.marked) {
				scope = fmt.Sprintf("%d addresses", len(jobs[0].Addresses))
				note += "\nMoves require both addresses. Verify each source and destination."
			}
			hidden, visible := source.selection()
			if len(hidden) > 0 {
				scope += " · " + countLabel(len(hidden), "hidden mark")
				note = strings.Join(hidden, "\n") + "\n\n" + note
			}
			lines = append(lines, visible...)
		}
		note += "\nTerraform may include dependencies. Follow with a full plan."
	}
	button := "Start " + countLabel(len(create), "plan")
	if len(create) == 0 {
		button = "Review plans"
	}
	if !all {
		note += "\n\n" + strings.Join(lines, "\n")
	}
	m.confirm(title, note, button, action == tf.Destroy || action == tf.Replace, proceed)
	m.dialog.popup = popup
	m.dialog.scope = fmt.Sprintf("%s · %d new · %d saved", scope, len(create), len(items)-len(create)-skipped)
	if verifyInputs {
		m.dialog.scope += " · Check inputs"
	}
	m.dialog.context = m.label(tf.Target{Root: lastRoot})
	if multi {
		m.dialog.context = countLabel(roots, "project")
	}
}

func (m *model) match(j tf.Job) int {
	runs := m.snap.Runs
	for i := len(runs) - 1; i >= 0; i-- {
		r := &runs[i]
		if r.Job.Target == j.Target && r.Job.Action == j.Action && slices.Equal(r.Job.Addresses, j.Addresses) && !r.Commit {
			if r.Status == core.Pending && r.Expires.After(m.now) {
				return r.ID
			}
			break
		}
	}
	return 0
}

func (m *model) maintenance(jobs []tf.Job) {
	a := jobs[0].Action
	intro := map[tf.Action]string{
		tf.Init:     "Install dependencies. May write .terraform and .terraform.lock.hcl. Backend initialization is disabled.",
		tf.Upgrade:  "Upgrade dependencies within version constraints. May change .terraform.lock.hcl.",
		tf.Format:   "Format Terraform files in place in these directories.",
		tf.Validate: "Validate an isolated copy of each root.",
	}
	paths := make([]string, len(jobs))
	for i, j := range jobs {
		paths[i] = j.Target.Root
	}
	m.confirm("Project · "+string(a), intro[a]+"\n\n"+strings.Join(paths, "\n"), string(a), a != tf.Validate, func(string) { m.submit(core.Batch{Jobs: jobs, Confirmed: true}, nil) })
}

func (m *model) submit(b core.Batch, done func([]int)) {
	b.Request = rand.Text()
	m.dispatch(d.Request{Op: d.Submit, Batch: b}, done)
}

func (m *model) dispatch(req d.Request, done func([]int)) {
	previous := m.dialog
	wait := m.progress("Submitting runs")
	wait.parent = nil
	if previous != nil && previous.popup != nil {
		wait.popup = &projectPopup{}
	}
	m.send(req, func(out d.Response, err error) {
		if m.dialog != wait {
			return
		}
		m.dialog = nil
		if err != nil {
			var blocked *core.Blocked
			errors.As(err, &blocked)
			if req.Op == d.Approve && previous != nil && previous.review != nil {
				m.dialog = previous
				previous.focused, previous.offset = false, 0
				for i, item := range previous.review.items {
					if blocked != nil && blocked.ID == item.id && item.included {
						previous.review.cursor = i
						blocked = nil // The plan is already in this comparison.
						break
					}
					if blocked == nil && item.included && (!m.ready(&item) || m.inputWarning(m.snap.Run(item.id)) != "") {
						previous.review.cursor = i
						break
					}
				}
			}
			if blocked != nil {
				m.confirm("Run blocked", blocked.Error(), fmt.Sprintf("Inspect #%d", blocked.ID), false, func(string) {
					m.dialog = nil
					m.jumpRun = blocked.ID
					m.switchTo(runs)
				})
				m.dialog.focused = true
			} else {
				m.message("Could not start", err.Error())
			}
			m.refresh()
			return
		}
		if len(out.IDs) == 0 {
			return
		}
		// A read in State refreshes the open table in place. Switching to Runs
		// would discard the filter and marks before the response arrives.
		if done != nil && m.focus != explorer && m.view == stateView && len(req.Batch.Jobs) == 1 && req.Batch.Jobs[0].Action == tf.State {
			done(out.IDs)
			m.refresh()
			return
		}
		if req.Batch.Retry != 0 {
			m.jumpRun = out.IDs[0]
			m.refresh()
			return
		}
		m.quick = openRuns
		m.jumpRun = out.IDs[0]
		m.cursor[runs] = strconv.Itoa(m.jumpRun)
		m.switchTo(runs)
		if done != nil {
			done(out.IDs)
		}
	})
}

func (m *model) retryNeedsReload(r *core.Run) bool {
	if r.ReloadInputs {
		return true
	}
	if r.Job.Action.Project() || r.Status != core.Failed && r.Status != core.Canceled && r.Status != core.Interrupted {
		return false
	}
	t := r.Job.Target
	current, loaded := m.snap.Workspaces[t.Root]
	return loaded && !slices.Contains(current, t)
}

func (m *model) runAction(r *core.Run, key string) bool {
	if key == "b" {
		m.planTargets(r)
		return true
	}
	if key != "c" && key != "a" && key != "r" && key != "!" && key != "unlock" {
		return false
	}
	if !r.Open() {
		m.notice("Archived runs are read-only · 3 Log")
		return true
	}
	if (key == "r" || key == "unlock") && !r.Unresolved && (r.Status == core.Failed || r.Status == core.Canceled || r.Status == core.Interrupted) && m.needsLoad(r) {
		m.openRecorded(r, func() { m.runAction(r, key) })
		return true
	}
	switch key {
	case "unlock":
		t := r.Job.Target
		if r.Status != core.Failed || r.LockID == "" || t.Backend != "s3" {
			m.notice("Select a failed S3 lock attempt or use :unlock on one workspace")
			return true
		}
		if !slices.Contains(m.snap.Workspaces[t.Root], t) {
			m.notice("Workspace changed · Ctrl+L to reload before reviewing a lock")
			return true
		}
		m.unlock(t, r)
	case "a":
		if r.Job.Action.IsState() && r.Status == core.Pending {
			m.inspectState(r, false)
			return true
		}
		if r.Job.Action.IsState() || r.Job.Action.Project() || r.Commit {
			m.notice("Select the original plan")
			return true
		}
		var items []reviewItem
		for _, other := range m.snap.Runs {
			if other.Group == r.Group {
				items = append(items, reviewItem{id: other.ID, job: other.Job})
			}
		}
		m.compare(items)
		focusRequested := r.Status == core.Pending || !m.ready(&items[m.dialog.review.cursor])
		for i, entry := range items {
			if entry.id == r.ID && focusRequested {
				m.dialog.review.cursor = i
				break
			}
		}
	case "c":
		var title, body string
		switch r.Status {
		case core.Queued:
			title, body = "Remove from queue", "Terraform has not started. Remove this attempt from the queue."
		case core.Running:
			title, body = "Interrupt run", "Wait for Terraform to exit. Changes already made may persist."
		case core.Pending:
			title, body = "Discard review", "The saved review will be removed."
		case core.Canceling:
			m.notice("Cancellation already requested · waiting for Terraform")
			return true
		default:
			m.notice("This run has finished")
			return true
		}
		m.confirm(title, fmt.Sprintf("#%d  %s  ·  %s\n%s\n\n%s", r.ID, r.Action, r.Status, body, m.target(r.Job)), title, true, func(string) {
			m.dialog = nil
			m.send(d.Request{Op: d.Cancel, Run: r.ID, ExpectedStatus: r.Status, RunRevision: r.Revision}, func(_ d.Response, err error) {
				if err != nil {
					m.warn(err)
					return
				}
				m.refresh()
			})
		})
		m.dialog.cancelRun = r
	case "!":
		if !r.Unresolved {
			m.notice("No recovery acknowledgement needed")
			return true
		}
		m.confirm("Resolve interrupted work", m.target(r.Job)+"\n\n"+r.Result+"\n"+r.Recovery+"\n\nCheck Terraform processes, backend locks and the latest state. Confirm only after reconciling any failed upload. No command will run.", "Mark checked", true, func(answer string) {
			m.dialog = nil
			m.send(d.Request{Op: d.Resolve, Run: r.ID, RunRevision: r.Revision, Confirmation: answer}, func(_ d.Response, err error) {
				if err != nil {
					m.warn(err)
					return
				}
				m.refresh()
			})
		})
		m.dialog.challenge = fmt.Sprintf("checked %d", r.ID)
	case "r":
		if m.retryNeedsReload(r) {
			m.reloadRun()
			return true
		}
		if r.Unresolved {
			m.notice("Use ! to check recovery first")
			return true
		}
		if r.Job.Action == tf.Unlock {
			m.notice("Use :unlock on the workspace to inspect its current lock")
			return true
		}
		if r.Status != core.Failed && r.Status != core.Canceled && r.Status != core.Interrupted {
			m.notice("Retry a failed or canceled run")
			return true
		}
		if r.Job.Action.EditsInstance() {
			m.startState(tf.Job{Action: tf.State, Target: r.Job.Target})
			return true
		}
		if next := m.snap.Run(m.snap.Retries[r.ID]); next != nil && next.NeedsAttention() {
			m.goToRun(next.ID)
			return true
		}
		title, button := "Retry run", "Retry"
		body := fmt.Sprintf("#%d  %s · %s", r.ID, r.Action, r.DisplayStatus())
		if r.Commit && r.Action == tf.Apply {
			title, button = "Prepare a new plan", "Replan"
			mode := "New plan"
			if r.Job.Action != tf.Plan {
				mode = "New " + string(r.Job.Action) + " plan"
			}
			body += "\n" + mode + " · Review again before applying."
		}
		if retry := m.retryLabel(r.ID); retry != "" {
			body += "\nLatest " + retry
		}
		pending := 0
		for _, run := range m.snap.Runs {
			if run.Status == core.Pending && !run.Job.Action.IsState() && run.Job.Target.Root == r.Job.Target.Root {
				pending++
			}
		}
		if pending > 0 {
			body += "\nNote · editing any .tfvars here can invalidate " + countLabel(pending, "pending plan") + "."
		}
		body += "\n\n" + m.target(r.Job)
		if !r.Commit || r.Action != tf.Apply {
			body += "\n\nA new attempt will be recorded. Writes to state require a new review."
		}
		m.confirm(title, body, button, r.Job.Action.Project(), func(string) {
			m.submit(core.Batch{Confirmed: true, Retry: r.ID, RetryRevision: r.Revision, Jobs: []tf.Job{r.Job}}, nil)
		})
	}
	return true
}

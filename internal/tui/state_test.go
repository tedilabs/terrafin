package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/tedilabs/terrafin/internal/core"
	d "github.com/tedilabs/terrafin/internal/daemon"
	tf "github.com/tedilabs/terrafin/internal/terraform"
)

func TestUnlockIsExplicitSingleTargetAndTimeLimited(t *testing.T) {
	m := sample()
	command(m, "unlock")
	if m.dialog != nil {
		t.Fatal("local unlock")
	}
	for i := range m.snap.Workspaces[m.root] {
		target := &m.snap.Workspaces[m.root][i]
		target.Backend = "s3"
		target.Location = "s3://example/env:/" + target.Workspace + "/network"
	}
	typeText(m, " j ")
	command(m, "unlock")
	if m.dialog != nil {
		t.Fatal("bulk unlock")
	}
	press(m, tcell.KeyEsc)
	command(m, "unlock")
	if m.dialog == nil || !m.dialog.typing() {
		t.Fatal("missing identifier prompt")
	}
	press(m, tcell.KeyTab)
	press(m, tcell.KeyEnter)
	if m.dialog.error == "" {
		t.Fatal("empty identifier accepted")
	}
	press(m, tcell.KeyEsc)
	r := &core.Run{ID: 42, Job: tf.Job{Target: m.snap.Workspaces[m.root][1], Action: tf.Unlock, Destination: "test-lock"}, Status: core.Pending, Expires: time.Now().Add(time.Minute)}
	info := core.Details{Challenge: "unlock network/dev", Body: "Lock ID: test-lock"}
	m.stateConfirmation(r, info)
	if got := render(t, m, 80, 24); !strings.Contains(got, "test-lock") || !strings.Contains(got, "Unlock network/dev") || !strings.Contains(got, "Writer stopped") {
		t.Fatal(got)
	}
	typeText(m, info.Challenge)
	press(m, tcell.KeyTab)
	press(m, tcell.KeyEnter)
	if m.dialog.error == "" {
		t.Fatal("confirmation without an owner check")
	}
	press(m, tcell.KeyCtrlY)
	press(m, tcell.KeyTab)
	var choice core.Choice
	m.send = func(r d.Request, reply func(d.Response, error)) {
		if r.Op != d.Approve || len(r.Approval.Items) != 1 {
			t.Fatal(r)
		}
		choice = r.Approval.Items[0]
	}
	press(m, tcell.KeyEnter)
	if choice.ID != 42 || choice.Challenge != info.Challenge || !choice.WriterStopped {
		t.Fatal(choice)
	}
	r.Expires = time.Now().Add(-time.Second)
	m.dialog = nil
	m.stateConfirmation(r, info)
	typeText(m, info.Challenge)
	press(m, tcell.KeyCtrlY)
	press(m, tcell.KeyTab)
	press(m, tcell.KeyEnter)
	if m.dialog.error == "" {
		t.Fatal("expired request accepted")
	}
}

func TestNoStaleStateActions(t *testing.T) {
	m := sample()
	m.state = stateTable{run: 4, target: m.snap.Workspaces[m.root][1], resources: []tf.Resource{{Address: "terraform_data.example", Details: "safe"}}}
	m.snap.StateReads = []int{4}
	m.switchTo(stateView)
	typeText(m, "m")
	if m.dialog == nil || !m.dialog.typing() {
		t.Fatal("expected destination input")
	}
	press(m, tcell.KeyEscape)
	typeText(m, "e")
	if m.dialog == nil || !strings.Contains(m.dialog.body, "terraform_data.example") || !strings.Contains(m.dialog.title, "replacement") ||
		!strings.Contains(m.dialog.scope, "Full workspace") || !strings.Contains(m.dialog.body, "other changes") {
		t.Fatal("missing full workspace replacement scope")
	}
	press(m, tcell.KeyEscape)
	m.snap.StateReads = nil
	m.observeState()
	command(m, "forget")
	if m.dialog != nil || !m.state.stale || len(m.state.resources) != 0 {
		t.Fatal("stale edit allowed")
	}
}

func TestEmptyStateShowsRecoveryKeys(t *testing.T) {
	m := sample()
	m.view = stateView
	m.state.target = m.snap.Workspaces[m.root][1]
	v := render(t, m, 80, 24)
	if !strings.Contains(v, "outputs") || !strings.Contains(v, "Esc Workspaces") || strings.Contains(v, ":forget") || strings.Contains(v, "m Move") {
		t.Fatal(v)
	}
	m.state.cache = "memory only"
	m.state.resources = []tf.Resource{{Address: "terraform_data.demo"}}
	m.filter = "absent"
	if v := render(t, m, 80, 24); !strings.Contains(v, "0/1") || strings.Contains(v, "memory only/1") {
		t.Fatal("state count separated from total")
	}
}

func TestWorkspaceDeletionControls(t *testing.T) {
	m := sample()
	render(t, m, 80, 24)
	command(m, "delete-workspace")
	if m.dialog != nil {
		t.Fatal("default deletion prompt")
	}
	m.snap.Workspaces[m.root][1].Current = true
	typeText(m, "j")
	command(m, "delete-workspace")
	if m.dialog != nil {
		t.Fatal("current deletion prompt")
	}
}

func TestBackFromStateReviewKeepsItPending(t *testing.T) {
	for _, size := range [][2]int{{80, 24}, {112, 27}} {
		m := sample()
		addPlans(m, tf.Forget, 2)
		m.view = runs
		m.cursor[runs] = "1"
		run := m.snap.Run(1)
		m.stateConfirmation(run, core.Details{Challenge: "forget network/default"})
		m.send = func(r d.Request, _ func(d.Response, error)) {
			t.Fatalf("unexpected request %s", r.Op)
		}
		if view := render(t, m, size[0], size[1]); !strings.Contains(view, "Esc Keep pending") {
			t.Error("missing escape outcome")
		}
		typeText(m, "forget network/default")
		press(m, tcell.KeyTab)
		press(m, tcell.KeyEsc)
		row, ok := m.current(false)
		view := render(t, m, size[0], size[1])
		if m.dialog != nil || !ok || row.run != run || run.Status != core.Pending || !strings.Contains(view, "#1 pending") || !strings.Contains(view, "c Discard") {
			t.Fatal("Escape should leave the selected review available with a discard hint")
		}
	}
}

func TestInvalidatedStateReviewClosesPrompt(t *testing.T) {
	m := sample()
	addPlans(m, tf.Move, 1)
	m.view = runs
	r := m.snap.Run(1)
	m.stateConfirmation(r, core.Details{Challenge: "move network/default"})
	r.Status = core.Stale
	m.observeState()
	if m.dialog != nil || !strings.Contains(m.banner, "#1") || !strings.Contains(m.banner, "no longer pending") {
		t.Fatal("stale confirmation still visible")
	}
}

func TestReviewReportedLockFromFailedRun(t *testing.T) {
	m := sample()
	m.view = runs
	target := &m.snap.Workspaces[m.root][1]
	target.Backend, target.Location = "s3", "s3://bucket/env:/dev/state"
	const id = "12345678-1234-1234-1234-123456789abc"
	run := core.Run{ID: 1, Job: tf.Job{Target: *target, Action: tf.Plan}, Status: core.Failed, LockID: id}
	m.snap.Runs = []core.Run{run}
	if view := render(t, m, 80, 24); !strings.Contains(view, ":unlock Review lock") {
		t.Fatal("no recovery path on the failed run")
	}
	var sent []d.Request
	m.send = func(req d.Request, _ func(d.Response, error)) { sent = append(sent, req) }
	command(m, "unlock")
	view := render(t, m, 80, 24)
	for _, want := range []string{"run #1", id, target.Location} {
		if !strings.Contains(view, want) {
			t.Error("missing recovery context", want)
		}
	}
	press(m, tcell.KeyEnter)
	if len(sent) != 0 {
		t.Fatal("pressing Enter began recovery")
	}
	press(m, tcell.KeyTab)
	press(m, tcell.KeyEnter)
	if len(sent) != 1 || sent[0].Op != d.Submit || len(sent[0].Batch.Jobs) != 1 {
		t.Fatal("expected one preview request")
	}
	j := sent[0].Batch.Jobs[0]
	if j.Action != tf.Unlock || j.Target != *target || j.Destination != id {
		t.Fatal("wrong lock target")
	}
	m.dialog = nil
	target.Location = "s3://new-bucket/test"
	command(m, "unlock")
	if m.dialog != nil || len(sent) != 1 {
		t.Fatal("old lock offered for a changed target")
	}
}

const east = `terraform_data.replica["east"]`
const west = `terraform_data.replica["west"]`

func stateSample() *model {
	m := sample()
	m.state = stateTable{run: 4, version: "v1", target: m.snap.Workspaces[m.root][2], resources: []tf.Resource{{Address: east, Details: "id 1"}, {Address: west, Details: "id 2"}}}
	m.snap.StateReads = []int{4}
	m.switchTo(stateView)
	return m
}

func TestStateRowsFollowFilterAndRead(t *testing.T) {
	m := stateSample()
	m.state.resources[0].Mode = "managed"
	m.state.resources[1].Tainted = true
	typeText(m, " j/TAINTED")
	check := func(address string, count int) {
		t.Helper()
		render(t, m, 118, 29)
		rows := m.listRows(false)
		current, ok := m.current(false)
		if rows.len() != count || ok != (count > 0) || current.id != address {
			t.Fatalf("filter %q: %d rows, current %q", m.filter, rows.len(), current.id)
		}
	}
	check(west, 1)
	press(m, tcell.KeyCtrlU)
	check(west, 2)
	typeText(m, "east")
	check(east, 1)
	press(m, tcell.KeyEsc)
	check(west, 2)
	if rows := m.selection(); len(rows) != 1 || rows[0].id != east {
		t.Fatal("canceling the filter lost the marked instance")
	}
	press(m, tcell.KeyEsc)
	typeText(m, `/"] tainted`)
	press(m, tcell.KeyEnter)
	check(west, 1)
	m.send = func(req d.Request, reply func(d.Response, error)) {
		if req.Op != d.Inspect {
			t.Fatal(req.Op)
		}
		reply(d.Response{Details: core.Details{Resources: []tf.Resource{{Address: east, Tainted: true, Details: "new read"}}}}, nil)
	}
	m.inspectState(&core.Run{ID: 5, Job: tf.Job{Target: m.state.target, Action: tf.State}}, false)
	check(east, 1)
	if current, _ := m.current(false); current.details != "new read" {
		t.Fatal("kept previous details across a read")
	}
	m.observeState()
	check("", 0)
}

func TestMarkedStateWrapsAllAddresses(t *testing.T) {
	m := stateSample()
	for _, zone := range []string{"west", "north", "south", "central", "東京", "서울", "e\u0301e\u0301", "👩‍💻", "last"} {
		address := `module.cluster["` + zone + `"].terraform_data.replica["` + zone + `"]`
		m.state.resources = append(m.state.resources, tf.Resource{Address: address})
	}
	press(m, tcell.KeyCtrlA)
	lines := []string{"Browsing     " + east + " · selected", "Targets      " + east}
	for _, r := range m.state.resources[1:] {
		lines = append(lines, "             "+r.Address)
	}
	for _, cols := range []int{80, 38, 80} {
		wrapped := wrap(strings.Join(lines, "\n"), cols-6)
		m.scroll = 0
		render(t, m, cols, 24)
		height := 23 - m.listHeight(23, len(m.state.resources), false) - 5
		if m.limit != len(wrapped)-height {
			t.Fatalf("%d columns: got %d scroll steps for %d lines in %d rows", cols, m.limit, len(wrapped), height)
		}
		m.scroll = m.limit
		if view := render(t, m, cols, 24); !strings.Contains(view, wrapped[len(wrapped)-1]) {
			t.Fatalf("missing final wrapped address at %d columns: %s", cols, view)
		}
	}
	m.filter = "east"
	if view := render(t, m, 80, 24); !strings.Contains(view, "Selection changed") || len(m.selection()) != 0 {
		t.Fatal("accepted a partial selection", view)
	}
	for _, r := range m.rowScratch[:cap(m.rowScratch)] {
		if r.id != "" || r.details != "" || r.target.Root != "" {
			t.Fatal("render buffer retained resource details")
		}
	}
}

func TestStateReloadProtectsMarkedInstances(t *testing.T) {
	for _, scenario := range []string{"same", "filtered", "changed", "stale", "new revision"} {
		t.Run(scenario, func(t *testing.T) {
			m := stateSample()
			target := m.state.target
			next := []tf.Resource{{Address: east, Details: "id 1"}, {Address: west, Details: "id 2"}}
			typeText(m, "/replica")
			press(m, tcell.KeyEnter)
			typeText(m, " j")
			if scenario == "changed" {
				next[0].Details = "id 3"
			}
			if scenario == "stale" {
				m.snap.StateReads = nil
				m.observeState()
			}
			reads := 0
			m.send = func(req d.Request, reply func(d.Response, error)) {
				switch req.Op {
				case d.Submit:
					if len(req.Batch.Jobs) != 1 || req.Batch.Jobs[0].Action != tf.State || req.Batch.Jobs[0].Target != target {
						t.Fatal(req)
					}
					reads++
					m.snap.StateReads = append(m.snap.StateReads, 5)
					m.snap.Runs = []core.Run{{ID: 5, Job: req.Batch.Jobs[0], Status: core.Succeeded}}
					reply(d.Response{IDs: []int{5}}, nil)
				case d.Inspect:
					revision := "v1"
					if scenario == "new revision" {
						revision = "v2"
					}
					reply(d.Response{Details: core.Details{Resources: next, StateVersion: revision}}, nil)
				case d.Snapshot:
					reply(d.Response{Snapshot: m.snap}, nil)
				case d.Events:
					reply(d.Response{}, nil)
				default:
					t.Fatal(req.Op)
				}
			}
			if scenario == "filtered" {
				typeText(m, "3")
				press(m, tcell.KeyCtrlL)
				typeText(m, "2")
			} else {
				typeText(m, "s")
			}
			m.refresh()
			if reads != 1 || m.view != stateView || m.state.run != 5 || m.filter != "replica" {
				t.Fatalf("reads %d, view %s, run %d, filter %q", reads, m.view, m.state.run, m.filter)
			}
			if scenario == "changed" || scenario == "stale" || scenario == "new revision" {
				typeText(m, "m")
				if len(m.marked) != 0 || m.dialog == nil || m.dialog.title != "Selection cleared" {
					t.Fatal("changed state permitted a silent retarget")
				}
				return
			}
			typeText(m, "m")
			if m.dialog == nil || !strings.Contains(m.dialog.body, east) || !strings.Contains(render(t, m, 48, 14), "From  "+east) {
				t.Fatal("move no longer targets the marked instance")
			}
		})
	}
}

func TestStateReviewKeepsAddressesVisible(t *testing.T) {
	for _, op := range []tf.Action{tf.Move, tf.Forget} {
		m := stateSample()
		job := tf.Job{Target: m.state.target, Action: op, Addresses: []string{"module.very_long_module_name." + east}}
		if op == tf.Move {
			job.Destination = "module.other_long_module_name." + west
		}
		r := &core.Run{ID: 5, Job: job, Expires: time.Now().Add(time.Minute)}
		m.stateConfirmation(r, core.Details{Challenge: string(op) + " network/prod", Body: strings.Repeat("preview\n", 20)})
		for range 2 {
			got := render(t, m, 48, 14)
			if !strings.Contains(got, east) || !strings.Contains(got, "Type "+string(op)+" network/prod") || op == tf.Move && !strings.Contains(got, west) || op == tf.Forget && !strings.Contains(got, "recreate") {
				t.Fatal(got)
			}
			press(m, tcell.KeyPgDn)
		}
	}
	m := stateSample()
	typeText(m, "j3")
	if got := render(t, m, 38, 9); !strings.Contains(got, "network/prod") || !strings.Contains(got, `["west"]`) {
		t.Fatal(got)
	}
}

func TestStateRefusalLeadsWithReason(t *testing.T) {
	m := stateSample()
	job := tf.Job{Target: m.state.target, Action: tf.Delete}
	job.Target.Root = strings.Repeat("/long", 85) + "/network"
	m.snap.Runs = []core.Run{{ID: 5, Job: job, Action: job.Action, Status: core.Failed, Result: "workspace still has resources"}}
	m.watch(5, false)
	if got := render(t, m, 48, 14); !strings.Contains(got, "workspace still has resources") || !strings.Contains(got, "network/prod") {
		t.Fatal(got)
	}
}

func TestFailedReloadHidesPreviousState(t *testing.T) {
	m := stateSample()
	typeText(m, " ")
	job := tf.Job{Target: m.state.target, Action: tf.State}
	m.snap.Runs = []core.Run{{ID: 5, Job: job, Action: job.Action, Status: core.Failed, Result: "read failed"}}
	m.watch(5, false)
	press(m, tcell.KeyEsc)
	typeText(m, "m")
	if m.dialog != nil || !m.state.stale || len(m.state.resources) != 0 {
		t.Fatal("previous read still actionable")
	}
}

func TestTaintShortcutsCheckStatusAndUseOneAddress(t *testing.T) {
	for _, tc := range []struct {
		key     string
		tainted bool
		want    tf.Action
	}{
		{"t", false, tf.Taint}, {":taint", false, tf.Taint},
		{"u", true, tf.Untaint}, {":untaint", true, tf.Untaint},
		{"t", true, ""}, {"u", false, ""},
	} {
		m := stateSample()
		m.state.resources[1].Mode = "managed"
		m.state.resources[1].Tainted = tc.tainted
		m.cursor[stateView] = m.state.resources[1].Address
		want := "t Taint"
		if tc.tainted {
			want = "u Untaint"
		}
		if view := render(t, m, 80, 24); !strings.Contains(view, want) || (tc.tainted && !strings.Contains(view, "tainted")) {
			t.Fatal(view)
		}
		var sent tf.Job
		m.send = func(req d.Request, _ func(d.Response, error)) {
			if req.Op != d.Submit || len(req.Batch.Jobs) != 1 || req.Batch.StateRead != 4 {
				t.Fatalf("unexpected send %s", req.Op)
			}
			sent = req.Batch.Jobs[0]
		}
		if strings.HasPrefix(tc.key, ":") {
			command(m, tc.key[1:])
		} else {
			typeText(m, tc.key)
		}
		if sent.Action != tc.want || tc.want != "" && (len(sent.Addresses) != 1 || sent.Addresses[0] != m.state.resources[1].Address || sent.Target != m.state.target) {
			t.Errorf("%s on tainted=%t: %#v", tc.key, tc.tainted, sent)
		}
	}
	m := stateSample()
	m.state.resources[0].Mode = "data"
	m.state.resources[1].Mode = "managed"
	m.send = func(req d.Request, _ func(d.Response, error)) { t.Fatalf("invalid taint sent %s", req.Op) }
	typeText(m, "tu")
	press(m, tcell.KeyCtrlA)
	typeText(m, "tu")
	command(m, "taint")
}

func TestTaintConfirmationPinsAddressAndReview(t *testing.T) {
	m := stateSample()
	j := tf.Job{Target: m.state.target, Action: tf.Taint, Addresses: []string{east}}
	r := &core.Run{ID: 7, Job: j, Status: core.Pending, Expires: time.Now().Add(time.Minute)}
	m.stateConfirmation(r, core.Details{Challenge: "taint network/prod", Revision: 4})
	if v := render(t, m, 80, 24); !strings.Contains(v, "Target  "+east) || !strings.Contains(v, "next plan may replace") || strings.Contains(v, "Forget") {
		t.Fatal(v)
	}
	calls := 0
	m.send = func(req d.Request, _ func(d.Response, error)) {
		calls++
		if req.Op != d.Approve || len(req.Approval.Items) != 1 {
			t.Fatal(req.Op)
		}
		c := req.Approval.Items[0]
		if c.ID != 7 || c.Revision != 4 || c.Challenge != "taint network/prod" {
			t.Fatal(c)
		}
	}
	press(m, tcell.KeyTab)
	press(m, tcell.KeyEnter)
	if calls != 0 {
		t.Fatal("approved without challenge")
	}
	if m.dialog.focused {
		press(m, tcell.KeyTab)
	}
	typeText(m, "taint network/prod")
	press(m, tcell.KeyTab)
	press(m, tcell.KeyEnter)
	if calls != 1 {
		t.Fatal("confirmation failed")
	}
}

func TestStateHintsFollowSelectionAndStatus(t *testing.T) {
	for _, custom := range []bool{false, true} {
		m := stateSample()
		m.state.resources[0].Mode = "managed"
		m.state.resources[1].Mode = "managed"
		m.state.resources[1].Tainted = true
		mark, all, plan, apply, targets, taint, untaint := "Space", "Ctrl+A", "p", "a", "b", "t", "u"
		if custom {
			m.keybindings = customBindings(t)
			mark, all, plan, apply, targets, taint = "=", "F7", "Ctrl+P", "y", "F5", "z"
		}
		check := func(want, avoid []string) {
			t.Helper()
			for _, size := range []int{80, 146} {
				v := render(t, m, size, 32)
				for _, s := range want {
					if !strings.Contains(v, s) {
						t.Errorf("missing %q at %d: %s", s, size, v)
					}
				}
				for _, s := range avoid {
					if strings.Contains(v, s) {
						t.Errorf("unexpected %q at %d: %s", s, size, v)
					}
				}
			}
		}
		check([]string{mark + " Mark", plan + " Plan", apply + " Review", targets + " Targets", taint + " Taint"}, []string{untaint + " Untaint"})
		typeText(m, "?")
		check([]string{":taint", ":forget", all}, []string{":untaint"})
		press(m, tcell.KeyEsc)
		if custom {
			typeText(m, "=")
		} else {
			typeText(m, " ")
		}
		typeText(m, "j")
		check([]string{taint + " Taint", "outside selection"}, []string{untaint + " Untaint"})
		if custom {
			press(m, tcell.KeyF7)
		} else {
			press(m, tcell.KeyCtrlA)
		}
		invalid := []string{":forget", "m Move", "t Taint", "u Untaint", "z Taint", ":taint", ":untaint"}
		check([]string{plan + " Plan", apply + " Review", targets + " Targets", mark + " Toggle", "Esc Clear"}, invalid)
		typeText(m, "?")
		check([]string{"Plan selected", "Review targeted"}, invalid)
		press(m, tcell.KeyEsc)
		press(m, tcell.KeyEsc)
		typeText(m, "?")
		check([]string{":untaint"}, []string{":taint"})
	}
}

func TestDataSourceDoesNotOfferReplacement(t *testing.T) {
	m := stateSample()
	m.state.resources[0].Mode = "data"
	typeText(m, "?")
	v := render(t, m, 132, 40)
	if strings.Contains(v, "Replace selected") || strings.Contains(v, ":taint") || strings.Contains(v, ":untaint") {
		t.Fatal(v)
	}
	press(m, tcell.KeyEsc)
	typeText(m, "e")
	if m.dialog != nil || !strings.Contains(m.banner, "managed") {
		t.Fatal("offered replacement for a data source")
	}
}

func TestStateEditRequiresVersionAndRetryReloads(t *testing.T) {
	m := stateSample()
	m.state.resources[0].Mode = "managed"
	m.state.version = ""
	m.send = func(d.Request, func(d.Response, error)) { t.Fatal("unverified edit") }
	typeText(m, "t")
	if m.dialog == nil || m.dialog.title != "State version unavailable" {
		t.Fatal("did not explain how to update an older daemon")
	}
	m = targetRunSample(t)
	r := &m.snap.Runs[0]
	r.Status, r.Action, r.Job.Action = core.Failed, tf.Taint, tf.Taint
	r.Job.Addresses = []string{east}
	if v := render(t, m, 80, 24); !strings.Contains(v, "r Reload state") {
		t.Fatal(v)
	}
	var batch core.Batch
	m.send = func(req d.Request, _ func(d.Response, error)) {
		if req.Op != d.Submit {
			t.Fatal(req.Op)
		}
		batch = req.Batch
	}
	typeText(m, "r")
	if batch.Retry != 0 || len(batch.Jobs) != 1 || batch.Jobs[0].Action != tf.State ||
		batch.Jobs[0].Target != r.Job.Target || len(batch.Jobs[0].Addresses) != 0 {
		t.Fatal("reused an old selection", batch)
	}
}

func TestReplacementReviewRetainsFullWorkspaceScope(t *testing.T) {
	m := sample()
	addPlans(m, tf.Replace, 1)
	m.view = runs
	m.cursor[runs] = "1"
	r := &m.snap.Runs[0]
	r.Counts = tf.Counts{Add: 2, Remove: 1}
	r.Job.Addresses = []string{east}
	m.send = func(req d.Request, reply func(d.Response, error)) {
		if req.Op != d.Inspect {
			t.Fatal(req.Op)
		}
		reply(d.Response{Details: core.Details{Challenge: "apply network/default", Body: "Additional changes (1)\n  create  terraform_data.extra"}}, nil)
	}
	typeText(m, "a")
	if v := render(t, m, 80, 24); !strings.Contains(v, "Full workspace") {
		t.Fatal(v)
	}
	press(m, tcell.KeyEnter)
	if v := render(t, m, 80, 24); !strings.Contains(v, "Full workspace") || !strings.Contains(v, "terraform_data.extra") {
		t.Fatal(v)
	}
	typeText(m, " apply network/default")
	press(m, tcell.KeyTab)
	press(m, tcell.KeyEnter)
	press(m, tcell.KeyTab)
	for _, cols := range []int{60, 80, 124} {
		v := render(t, m, cols, 24)
		if !strings.Contains(v, "Full workspace") || !strings.Contains(v, "Forced replacements (1)") || !strings.Contains(v, east) || strings.Contains(v, "Target addresses") {
			t.Fatal(v)
		}
	}
}

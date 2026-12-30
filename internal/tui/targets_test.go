package tui

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/tedilabs/terrafin/internal/core"
	d "github.com/tedilabs/terrafin/internal/daemon"
	tf "github.com/tedilabs/terrafin/internal/terraform"
)

func TestTargetPickerKeepsExplicitMarksAcrossFilters(t *testing.T) {
	for _, op := range []string{"p", "a", "d"} {
		m := stateSample()
		typeText(m, "b")
		if view := render(t, m, 80, 24); !strings.Contains(view, "0 selected") || !strings.Contains(view, "Targets") || !strings.Contains(view, west) {
			t.Fatal(view)
		}
		typeText(m, op)
		if view := render(t, m, 80, 24); !strings.Contains(view, "Select at least one") {
			t.Fatal(view)
		}
		typeText(m, "j /east")
		press(m, tcell.KeyEnter)
		if view := render(t, m, 80, 24); !strings.Contains(view, "1 hidden") || strings.Contains(view, west) {
			t.Fatal(view)
		}
		press(m, tcell.KeyCtrlA)
		typeText(m, op)
		if m.dialog == nil || !strings.Contains(m.dialog.scope, "2 targets") || !strings.Contains(m.dialog.body, east) || !strings.Contains(m.dialog.body, west) {
			t.Fatal("scope must include hidden marks")
		}
		press(m, tcell.KeyEscape)
		if view := render(t, m, 80, 24); !strings.Contains(view, "2 selected") {
			t.Fatal(view)
		}
		typeText(m, op)
		var sent []tf.Job
		m.send = func(req d.Request, _ func(d.Response, error)) {
			if req.Op != d.Submit {
				t.Fatal("unexpected request", req.Op)
			}
			sent = req.Batch.Jobs
		}
		press(m, tcell.KeyTab)
		press(m, tcell.KeyEnter)
		if len(sent) != 1 || sent[0].Action != actions[op] || sent[0].Target != m.state.target || !slices.Equal(sent[0].Addresses, []string{east, west}) {
			t.Fatal("incorrect job", sent)
		}
	}
}

func targetRunSample(t *testing.T) *model {
	t.Helper()
	m := parallelSample()
	m.snap.Runs = m.snap.Runs[:1]
	m.snap.Runs[0].Expires = m.now.Add(time.Hour)
	m.cursor[runs] = "1"
	m.send = func(req d.Request, reply func(d.Response, error)) {
		if req.Op != d.RunGraph || req.Run != 1 {
			t.Fatalf("expected a read-only list of plan changes, got %s", req.Op)
		}
		reply(d.Response{RunGraph: tf.RunGraph{Changes: []tf.ResourceChange{
			{Address: west, Action: "create"}, {Address: east, Action: "update"}, {Address: west, Action: "create"},
		}}}, nil)
	}
	return m
}

func TestPlanTargetsCanSelectNewInstances(t *testing.T) {
	m := targetRunSample(t)
	typeText(m, "b")
	if v := render(t, m, 80, 24); !strings.Contains(v, "Plan #1") || !strings.Contains(v, "+ create") || strings.Count(v, west) != 1 {
		t.Fatal(v)
	}
	typeText(m, "/create")
	press(m, tcell.KeyEnter)
	typeText(m, " a")
	if m.dialog == nil || !strings.Contains(m.dialog.body, west) || strings.Contains(m.dialog.body, east) || !strings.Contains(m.dialog.scope, "1 new") || strings.Contains(m.dialog.body, "saved #1") {
		t.Fatal("reused the full plan")
	}
	press(m, tcell.KeyEsc)
	typeText(m, "0")
	press(m, tcell.KeyEsc)
	press(m, tcell.KeyEsc)
	if m.dialog != nil || m.view != runs {
		t.Fatal("back to Runs")
	}
}

func TestTargetPickerGuardsStaleAndPastedSelections(t *testing.T) {
	for _, m := range []*model{targetRunSample(t), stateSample()} {
		typeText(m, "b")
		m.paste = true
		typeText(m, " dp")
		m.paste = false
		if v := render(t, m, 80, 24); !strings.Contains(v, "0 selected") {
			t.Fatal(v)
		}
		typeText(m, " p")
		if m.view == runs {
			m.snap.Runs[0].Revision++
		} else {
			m.state.invalidate()
		}
		press(m, tcell.KeyTab)
		press(m, tcell.KeyEnter)
		if m.dialog == nil || !strings.Contains(m.dialog.error, "changed") {
			t.Fatal("stale selection accepted")
		}
	}
}

func TestPlanTargetSourceMustStillBeOpen(t *testing.T) {
	for _, status := range []core.Status{core.Failed, core.Expired, core.Running} {
		m := targetRunSample(t)
		m.snap.Runs[0].Status = status
		typeText(m, "b")
		if m.dialog != nil || !strings.Contains(m.banner, "pending") {
			t.Fatal(m.banner)
		}
	}
}

func TestTargetAndGraphFiltersMatchShownChanges(t *testing.T) {
	changes := tf.RunGraph{Changes: []tf.ResourceChange{
		{Address: "test.north", Action: "delete/create"},
		{Address: "test.south", Action: "create/delete"},
		{Address: "test.east", Action: "create"},
		{Address: "test.west", Action: "create/forget"},
	}}
	for filter, want := range map[string][]string{
		"create": {"test.east"}, "+ create": {"test.east"}, "REPLACE": {"test.north", "test.south"}, "rebind": {"test.west"}, "test.south": {"test.south"},
	} {
		t.Run(filter, func(t *testing.T) {
			m := targetRunSample(t)
			m.send = func(req d.Request, reply func(d.Response, error)) {
				if req.Op != d.RunGraph {
					t.Fatal(req.Op)
				}
				reply(d.Response{RunGraph: changes}, nil)
			}
			typeText(m, "b/"+filter)
			press(m, tcell.KeyEnter)
			press(m, tcell.KeyCtrlA)
			p := m.dialog.targets
			if len(p.marked) != len(want) {
				t.Errorf("picker selected %v, want %v", p.marked, want)
			}
			graph := progressView{steps: map[string]*resourceStep{}}
			graph.manifest(changes)
			graph.filter = filter
			graph.layout(m.snap.Run(1))
			if len(graph.rows) != len(want) {
				t.Errorf("graph returned %d rows, want %d", len(graph.rows), len(want))
			}
			for _, addr := range want {
				if !p.marked[addr] || !slices.ContainsFunc(graph.rows, func(r progressRow) bool { return r.step.address == addr }) {
					t.Errorf("missing %s", addr)
				}
			}
		})
	}
}

func TestStateStatusFilterSelectsOnlyTainted(t *testing.T) {
	m := stateSample()
	for i := range m.state.resources {
		m.state.resources[i].Mode = "managed"
	}
	m.state.resources[1].Tainted = true
	typeText(m, "/TAINTED")
	press(m, tcell.KeyEnter)
	if v := render(t, m, 80, 24); !strings.Contains(v, west) || strings.Contains(v, east) {
		t.Fatal(v)
	}
	press(m, tcell.KeyCtrlA)
	typeText(m, "b")
	if len(m.dialog.targets.visible) != 1 || !m.dialog.targets.marked[west] {
		t.Fatal("picker changed the visible scope")
	}
	typeText(m, "q")
	var job tf.Job
	m.send = func(req d.Request, _ func(d.Response, error)) { job = req.Batch.Jobs[0] }
	typeText(m, "u")
	if job.Action != tf.Untaint || !slices.Equal(job.Addresses, []string{west}) {
		t.Fatal(job)
	}
}

func TestTargetFilterEscapePreservesHiddenMarks(t *testing.T) {
	m := stateSample()
	typeText(m, "b /west")
	if v := render(t, m, 80, 24); !strings.Contains(v, "Esc Cancel") {
		t.Fatal(v)
	}
	press(m, tcell.KeyEnter)
	v := render(t, m, 80, 24)
	if !strings.HasSuffix(strings.Split(v, "\n")[1], "─ /west ─╮") || strings.Contains(v, "Esc Back") ||
		!strings.Contains(v, "Esc Clear filter") || !strings.Contains(v, "1 hidden") {
		t.Fatal(v)
	}
	typeText(m, "d")
	if !strings.Contains(m.dialog.scope, "1 hidden") || !strings.Contains(m.dialog.body, east) || strings.Contains(m.dialog.body, west) {
		t.Fatal("confirmation hid scope")
	}
	press(m, tcell.KeyEsc)
	press(m, tcell.KeyEsc)
	if p := m.dialog.targets; p.filter != "" || len(p.visible) != 2 || len(p.marked) != 1 || !p.marked[east] {
		t.Fatal("filter clear lost marks")
	}
	press(m, tcell.KeyEsc)
	if m.dialog != nil || m.view != stateView {
		t.Fatal("did not return to state")
	}
}

func TestMovedTargetsIncludeBothExactAddresses(t *testing.T) {
	const previous = `terraform_data.replica["older.name"]`
	for _, action := range []string{"move", "update"} {
		for _, op := range []string{"p", "a", "d"} {
			m := targetRunSample(t)
			var sent tf.Job
			m.send = func(req d.Request, reply func(d.Response, error)) {
				switch req.Op {
				case d.RunGraph:
					reply(d.Response{RunGraph: tf.RunGraph{Changes: []tf.ResourceChange{
						{Address: west, PreviousAddress: previous, Action: action},
						{Address: east, Action: "create"},
					}}}, nil)
				case d.Submit:
					sent = req.Batch.Jobs[0]
				default:
					t.Fatal(req.Op)
				}
			}
			typeText(m, "b/older.name")
			press(m, tcell.KeyEnter)
			if v := render(t, m, 80, 24); !strings.Contains(v, previous) || !strings.Contains(v, west) || strings.Contains(v, east) {
				t.Fatal(v)
			}
			press(m, tcell.KeyEnter)
			if v := render(t, m, 80, 24); !strings.Contains(v, previous) || !strings.Contains(v, west) {
				t.Fatal(v)
			}
			press(m, tcell.KeyEsc)
			press(m, tcell.KeyCtrlA)
			typeText(m, op)
			if !strings.Contains(m.dialog.scope, "2 addresses") || !strings.Contains(m.dialog.body, "both addresses") || !strings.Contains(m.dialog.body, previous) || !strings.Contains(m.dialog.body, west) {
				t.Fatal("missing move scope")
			}
			press(m, tcell.KeyTab)
			press(m, tcell.KeyEnter)
			if sent.Action != actions[op] || !slices.Equal(sent.Addresses, []string{previous, west}) {
				t.Fatal("unexpected selection", sent)
			}
		}
	}
}

func TestTargetedDestroyKeepsMovesWhenTerraformOmitsPreviousAddress(t *testing.T) {
	const old = `terraform_data.replica["before"]`
	pick := func(m *model, change tf.ResourceChange, op string) tf.Job {
		t.Helper()
		var job tf.Job
		m.send = func(req d.Request, reply func(d.Response, error)) {
			switch req.Op {
			case d.RunGraph:
				reply(d.Response{RunGraph: tf.RunGraph{Changes: []tf.ResourceChange{change}}}, nil)
			case d.Submit:
				job = req.Batch.Jobs[0]
			default:
				t.Fatal(req.Op)
			}
		}
		typeText(m, "b "+op)
		press(m, tcell.KeyTab)
		press(m, tcell.KeyEnter)
		return job
	}
	destroy := pick(targetRunSample(t), tf.ResourceChange{Address: west, Action: "move", PreviousAddress: old}, "d")
	if destroy.Action != tf.Destroy || !slices.Equal(destroy.Addresses, []string{old, west}) {
		t.Fatal(destroy)
	}
	m := targetRunSample(t)
	m.snap.Runs[0].Job = destroy
	next := pick(m, tf.ResourceChange{Address: west, Action: "delete"}, "p")
	if !slices.Equal(next.Addresses, destroy.Addresses) {
		t.Fatal("retargeting dropped a moved address", next.Addresses)
	}
	// A pair of targets by itself never implies a move.
	m = targetRunSample(t)
	m.snap.Runs[0].Job = tf.Job{Target: destroy.Target, Action: tf.Destroy, Addresses: destroy.Addresses}
	if got := pick(m, tf.ResourceChange{Address: west, Action: "delete"}, "p"); !slices.Equal(got.Addresses, []string{west}) {
		t.Fatal("expanded selection", got.Addresses)
	}
}

func TestStateTargetsRequireEveryMarkedInstance(t *testing.T) {
	m := stateSample()
	press(m, tcell.KeyCtrlA)
	render(t, m, 80, 24)
	typeText(m, "b")
	if m.dialog == nil || m.dialog.targets == nil || !m.dialog.targets.marked[east] || !m.dialog.targets.marked[west] {
		t.Fatal("missing marks in Targets")
	}
	typeText(m, "0")
	press(m, tcell.KeyEsc)
	if len(m.marked) != 2 {
		t.Fatal("editing Targets mutated the State selection")
	}
	changed := m.marked[west]
	changed.Key = "different-state"
	m.marked[west] = changed
	typeText(m, "b")
	if m.dialog != nil || !strings.Contains(m.banner, "Selection changed") {
		t.Fatal("opened Targets for a partial selection")
	}
	for _, r := range m.rowScratch[:cap(m.rowScratch)] {
		if r.id != "" || r.details != "" {
			t.Fatal("retained state details after opening Targets")
		}
	}
}

func TestLongInstanceKeysStayDistinct(t *testing.T) {
	m := stateSample()
	m.state.resources = nil
	for _, name := range []string{"ingress", "egress"} {
		for _, env := range []string{"dev", "prod", "stage"} {
			addr := "terraform_data." + name + `_application_public_runtime_profile["` + env + `-platform-private-service-network-management-ap-northeast-2-availability-zone-blue"]`
			m.state.resources = append(m.state.resources, tf.Resource{Address: addr, Mode: "managed"})
		}
	}
	m.state.visible = nil
	for _, keys := range []string{"", "b"} {
		typeText(m, keys)
		v := render(t, m, 80, 24)
		for _, name := range []string{"ingress", "egress"} {
			for _, env := range []string{"dev", "prod", "stage"} {
				if !slices.ContainsFunc(strings.Split(v, "\n"), func(line string) bool {
					return strings.Contains(line, name) && strings.Contains(line, env)
				}) {
					t.Fatalf("cannot identify %s/%s\n%s", name, env, v)
				}
			}
		}
	}
	typeText(m, " ")
	if v := render(t, m, 80, 24); !strings.Contains(v, "Space Unmark") || !strings.Contains(v, "Enter Address") || !strings.Contains(v, "0 Clear all") {
		t.Fatal(v)
	}
	want := m.dialog.targets.cursor
	press(m, tcell.KeyEnter)
	if m.dialog.body != want {
		t.Fatal("full address was changed")
	}
}

func TestLongAddressMiddleStaysVisible(t *testing.T) {
	m := stateSample()
	m.state.resources = nil
	for _, key := range []string{"billing-edge-primary", "billing-edge-secondary", "payments-edge-primary", "payments-edge-secondary"} {
		address := `module.foo["a.b"].terraform_data.firewall_rule_production_to_shared_services_internal["platform-` + key + `-europe-north-1-high-availability-egress"]`
		m.state.resources = append(m.state.resources, tf.Resource{Address: address, Mode: "managed"})
	}
	m.state.visible = nil
	typeText(m, "b")
	for _, w := range []int{56, 80, 142} {
		v := render(t, m, w, 18)
		for _, k := range []string{"billing-edge-primary", "billing-edge-secondary", "payments-edge-primary", "payments-edge-secondary"} {
			if !strings.Contains(v, k) {
				t.Fatalf("lost %s at %d\n%s", k, w, v)
			}
		}
	}
}

func TestHiddenTargetProvenance(t *testing.T) {
	m := targetRunSample(t)
	typeText(m, "bj /create")
	press(m, tcell.KeyEnter)
	press(m, tcell.KeyCtrlA)
	typeText(m, "d")
	body := m.dialog.body
	if !strings.Contains(body, "Hidden") || !strings.Contains(body, "~ update") || !strings.Contains(body, "+ create") || strings.Index(body, east) >= strings.Index(body, west) {
		t.Fatal(body)
	}
	if v := render(t, m, 56, 16); !strings.Contains(v, "Hidden") || !strings.Contains(v, "east") {
		t.Fatal("hidden address not visible on entry", v)
	}
	press(m, tcell.KeyEsc)
	typeText(m, "0")
	if len(m.dialog.targets.marked) > 0 {
		t.Fatal("hidden marks survived clear")
	}
}

func TestInstanceLabelRespectsAddressSyntax(t *testing.T) {
	addr := `module.network["us.east"].terraform_data.gateway["서울-서쪽[\"live\"]-network-0123456789012345"]`
	base, key := splitKey(addr)
	if base != `module.network["us.east"].terraform_data.gateway` || key != `서울-서쪽[\"live\"]-network-0123456789012345` {
		t.Fatal(base, key)
	}
	var keys instanceKeys
	keys.add(addr)
	keys.add(strings.Replace(addr, "서쪽", "서편", 1))
	for n := 1; n <= width(addr); n++ {
		label := keys.label(addr, n)
		if width(label) > n || strings.ToValidUTF8(label, "") != label || (n == width(addr) && label != addr) {
			t.Fatalf("%d cells: %q", n, label)
		}
	}
	for _, a := range []string{base, base + "[12]"} {
		if keys.label(a, 23) != tail(a, 23) {
			t.Fatalf("unexpected label for %s", a)
		}
	}
}

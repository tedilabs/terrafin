package tui

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
	"github.com/tedilabs/terrafin/internal/core"
	d "github.com/tedilabs/terrafin/internal/daemon"
	tf "github.com/tedilabs/terrafin/internal/terraform"
)

func TestExplorerPlanAndApply(t *testing.T) {
	for _, node := range []string{"project", "workspace"} {
		for _, key := range []string{"p", "a"} {
			t.Run(node+"/"+key, func(t *testing.T) {
				m := sample()
				if key == "a" {
					addPlans(m, tf.Plan, 4)
				}
				// The list marks dev and points at prod. The tree targets the
				// entire project or just stage, even under a list filter.
				typeText(m, "j j1g")
				targets := m.snap.Workspaces[m.root]
				if node == "workspace" {
					typeText(m, "jjjj")
					targets = targets[3:]
				}
				m.filter = "dev"
				var jobs []tf.Job
				var approved []core.Choice
				loads := 0
				helper := m.send
				m.send = func(req d.Request, reply func(d.Response, error)) {
					switch req.Op {
					case d.Load:
						if req.Root != m.root {
							t.Fatal(req.Root)
						}
						loads++
						reply(d.Response{}, nil)
					case d.Submit:
						jobs = req.Batch.Jobs
					case d.Inspect:
						reply(d.Response{Details: core.Details{Body: "verified plan"}}, nil)
					case d.Approve:
						approved = req.Approval.Items
					default:
						helper(req, reply)
					}
				}
				typeText(m, key)
				if node == "project" {
					if loads != 1 || m.dialog == nil || !strings.Contains(m.dialog.scope, "All 4 workspaces · 3 hidden by filter") || len(jobs) != 0 {
						t.Fatal("expected a fresh project scope before submission")
					}
					press(m, tcell.KeyTab)
					press(m, tcell.KeyEnter)
				} else if loads != 0 {
					t.Fatal("workspace action expanded the project")
				}
				if key == "p" {
					if len(jobs) != len(targets) {
						t.Fatal("wrong plan scope", jobs)
					}
					for i, j := range jobs {
						if j.Action != tf.Plan || j.Target != targets[i] {
							t.Fatal(j)
						}
					}
					return
				}
				if len(jobs) != 0 || m.dialog == nil || m.dialog.review == nil || len(m.dialog.review.items) != len(targets) {
					t.Fatal("expected a scoped comparison of saved plans")
				}
				for i, item := range m.dialog.review.items {
					if item.job.Target != targets[i] || item.included {
						t.Fatal("wrong review target", item)
					}
				}
				press(m, tcell.KeyEnter)
				typeText(m, " ")
				press(m, tcell.KeyTab)
				if len(approved) != 0 || !m.dialog.focused {
					t.Fatal("missing final approval")
				}
				press(m, tcell.KeyEnter)
				if len(approved) != 1 || m.snap.Run(approved[0].ID).Job.Target != targets[0] {
					t.Fatal(approved)
				}
			})
		}
	}
}

func TestExplorerScopeAndCancellation(t *testing.T) {
	m := sample()
	addPlans(m, tf.Plan, 4)
	typeText(m, "j j1h")
	for _, size := range [][2]int{{38, 9}, {80, 24}, {118, 29}} {
		v := render(t, m, size[0], size[1])
		if !strings.Contains(v, "p Plan all") || !strings.Contains(v, "a Review all") {
			t.Fatal(v)
		}
	}
	typeText(m, "jj")
	v := render(t, m, 80, 24)
	if !strings.Contains(v, "p Plan") || !strings.Contains(v, "a Review") || strings.Contains(v, "Plan all") {
		t.Fatal(v)
	}
	typeText(m, "a")
	if m.dialog == nil || m.dialog.review == nil {
		t.Fatal("missing comparison")
	}
	press(m, tcell.KeyEsc)
	typeText(m, "2")
	if rows := m.selection(); len(rows) != 1 || rows[0].target.Workspace != "dev" || m.cursor[workspaces] != "prod" {
		t.Fatal("lost original list selection", rows)
	}
}

func TestExplorerMissingTargetDoesNotPlanAnotherProject(t *testing.T) {
	m := sample()
	typeText(m, "1")
	m.cursor["tree"] = m.root + "\x00gone"
	render(t, m, 80, 24)
	typeText(m, "p")
	if m.dialog != nil {
		t.Fatal("a missing workspace fell back to another target")
	}
}

func TestExplorerActionsIgnoreBackgroundView(t *testing.T) {
	for _, view := range []string{projects, workspaces, runs, modules, providers, stateView} {
		t.Run(view, func(t *testing.T) {
			m := sample()
			m.view = view
			m.dependencies = &dependencyPage{}
			m.state.target = m.snap.Workspaces[m.root][0]
			m.state.resources = []tf.Resource{{Address: "terraform_data.old"}}
			m.snap.Runs = []core.Run{{ID: 1, Status: core.Failed, Action: tf.Plan, Job: tf.Job{Target: m.state.target, Action: tf.Plan}}}
			other := m.snap.Catalog.Projects[1].Path
			target := tf.Target{Root: other, Workspace: "dev", Key: "s3://example/dev", Backend: "s3"}
			m.snap.Workspaces[other] = []tf.Target{target}
			m.expanded[other] = true
			typeText(m, "1")
			press(m, tcell.KeyEnd)
			for _, tc := range []struct{ key, title string }{
				{"r", "Refresh-only plan"}, {"d", "Plan destruction"}, {"v", "Project · validate"},
				{"i", "Project · init"}, {"u", "Project · upgrade"}, {":fmt", "Project · fmt"},
				{":destroy-plan", "Plan destruction"}, {":unlock", "Recover a stale lock"},
			} {
				if strings.HasPrefix(tc.key, ":") {
					command(m, tc.key[1:])
				} else {
					typeText(m, tc.key)
				}
				if m.dialog == nil || m.dialog.title != tc.title || !strings.Contains(m.dialog.body, other) || strings.Contains(m.dialog.body, m.root) {
					t.Fatalf("%s targeted the wrong view: %+v", tc.key, m.dialog)
				}
				press(m, tcell.KeyEsc)
			}
			if slices.Contains(m.matches(""), "forget") {
				t.Fatal("state command leaked into tree")
			}
			var job tf.Job
			m.send = func(req d.Request, _ func(d.Response, error)) {
				if req.Op != d.Submit || len(req.Batch.Jobs) != 1 {
					t.Fatal(req.Op)
				}
				job = req.Batch.Jobs[0]
			}
			typeText(m, "s")
			if job.Target != target || job.Action != tf.State {
				t.Fatal(job)
			}
		})
	}
}

func TestExplorerFilterKeepsActionInHighlightedProject(t *testing.T) {
	for _, tc := range []struct {
		query string
		key   tcell.Key
		want  string
	}{
		{"prod", tcell.KeyEnter, "prod"},
		{"prod", tcell.KeyEsc, "stage"},
		{"prod", tcell.KeyCtrlC, "stage"},
		{"missing", tcell.KeyEnter, ""},
	} {
		m := sample()
		other := m.snap.Catalog.Projects[1].Path
		for _, target := range m.snap.Workspaces[m.root] {
			target.Root = other
			target.Key = other + "/" + target.Workspace
			m.snap.Workspaces[other] = append(m.snap.Workspaces[other], target)
		}
		m.cursor[workspaces] = "dev"
		if tc.key != tcell.KeyEsc {
			m.filter = "dev"
			m.marked = marks{"dev": m.snap.Workspaces[m.root][1]}
		}
		filter, marksBefore := m.filter, len(m.marked)
		m.expanded[other] = true
		m.focus = explorer
		m.cursor["tree"] = other + "\x00stage"
		var jobs []tf.Job
		m.send = func(req d.Request, reply func(d.Response, error)) {
			if req.Op != d.Submit {
				t.Fatal(req.Op)
			}
			jobs = req.Batch.Jobs
		}
		typeText(m, "/"+tc.query)
		render(t, m, 80, 24)
		press(m, tc.key)
		if m.focus != explorer || m.filter != filter || len(m.marked) != marksBefore || m.cursor[workspaces] != "dev" {
			t.Errorf("filter %s (%v) leaked to list focus=%v query=%q marks=%d", tc.query, tc.key, m.focus, m.filter, len(m.marked))
		}
		if tc.want == "" {
			if v := render(t, m, 80, 24); strings.Contains(v, "Workspace  /  stage") || !strings.Contains(v, "No matches") || !strings.Contains(v, "서울") {
				t.Error("empty filter showed a stale selection or lost the project", v)
			}
		}
		typeText(m, "p")
		if tc.want == "" {
			if len(jobs) != 0 || m.dialog != nil {
				t.Fatal("planned a hidden row")
			}
		} else if len(jobs) != 1 || jobs[0].Target.Root != other || jobs[0].Target.Workspace != tc.want {
			t.Errorf("%s (%v) wanted %s/%s, got %v", tc.query, tc.key, other, tc.want, jobs)
		}
	}
}

func TestExplorerParentSurvivesScrolling(t *testing.T) {
	m := sample()
	for i := range 35 {
		m.snap.Workspaces[m.root] = append(m.snap.Workspaces[m.root], tf.Target{Root: m.root, Workspace: "team-" + strconv.Itoa(i)})
	}
	typeText(m, "1")
	m.cursor["tree"] = m.root + "\x00team-34"
	if v := render(t, m, 56, 16); !strings.Contains(v, "team-34") || !strings.Contains(v, "network") {
		t.Fatal(v)
	}
}

func TestExplorerProjectFilterAndNames(t *testing.T) {
	m := sample()
	for i, env := range []string{"dev", "prod"} {
		p := &m.snap.Catalog.Projects[i]
		p.Name = env + "-platform-private-network-management-ap-northeast-2-blue/api"
		p.Path = "/infra/" + p.Name
	}
	m.view = projects
	for _, keys := range []string{"", "1"} {
		typeText(m, keys)
		if v := render(t, m, 80, 24); !strings.Contains(v, "dev-") || !strings.Contains(v, "prod-") {
			t.Fatal(v)
		}
	}
	typeText(m, "/prod")
	press(m, tcell.KeyEnter)
	r, ok := m.current(true)
	if !ok || r.kind != projects || r.project.Path != m.snap.Catalog.Projects[1].Path || m.focus != explorer {
		t.Fatal("incorrect filtered project", r.id)
	}
	press(m, tcell.KeyEsc)
	r, ok = m.current(true)
	if !ok || r.project.Path != m.snap.Catalog.Projects[1].Path || m.focus != explorer {
		t.Fatal("clear did not keep highlighted project")
	}
}

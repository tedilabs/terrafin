package tui

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
	d "github.com/tedilabs/terrafin/internal/daemon"
	tf "github.com/tedilabs/terrafin/internal/terraform"
)

func TestProjectPopupRemoteSummary(t *testing.T) {
	m := sample()
	m.view = projects
	var jobs []tf.Job
	for i := range 22 {
		name := fmt.Sprintf("message-delivery-prod-%02d", i)
		server := "apps-network-" + name
		target := tf.Target{Root: m.root, Workspace: name, ServerName: server, Backend: "remote",
			Location: "app.terraform.io/example/" + server, VarFile: name + ".tfvars"}
		jobs = append(jobs, tf.Job{Action: tf.Plan, Target: target})
	}
	m.plan(jobs, false, true)
	v := render(t, m, 118, 50)
	if m.dialog.limit != 0 || strings.Contains(v, "apps-network-") || strings.Contains(v, "→") ||
		strings.Contains(v, ".tfvars") || strings.Contains(v, "STATE / INPUTS") || !strings.Contains(v, "i Details") {
		t.Fatal(v)
	}
	fields := strings.Join(strings.Fields(v), " ")
	if !strings.Contains(fields, "PROJECT WORKSPACE PLAN") {
		t.Fatal(v)
	}
	for _, j := range jobs {
		if !strings.Contains(fields, "network "+j.Target.Workspace+" new") {
			t.Fatal(j.Target.Workspace, v)
		}
	}
	typeText(m, "i")
	v = render(t, m, 118, 50)
	if !strings.Contains(v, "i Summary") || !strings.Contains(v, jobs[0].Target.Location) || !strings.Contains(v, jobs[0].Target.VarFile) || strings.Contains(v, "→") {
		t.Fatal(v)
	}
	typeText(m, "i")
	if v = render(t, m, 118, 50); strings.Contains(v, "app.terraform.io") || m.dialog.limit != 0 {
		t.Fatal(v)
	}

	render(t, m, 80, 24)
	typeText(m, "jjj")
	for range 2 {
		typeText(m, "i")
		v = render(t, m, 80, 24)
		if strings.Contains(v, jobs[2].Target.Workspace) || !strings.Contains(v, jobs[3].Target.Workspace) {
			t.Fatalf("lost the top workspace when toggling details\n%s", v)
		}
	}
	typeText(m, "i")
	v = render(t, m, 48, 14)
	if !strings.Contains(strings.Join(strings.Fields(v), " "), "Workspace "+jobs[3].Target.Workspace) {
		t.Fatal(v)
	}
}

func TestProjectPopupNamedRemote(t *testing.T) {
	m := sample()
	target := tf.Target{Root: m.root, Workspace: "default", ServerName: "network-prod", Backend: "remote",
		Location: "app.terraform.io/example/network-prod", Key: "tfe:app.terraform.io/ws-prod"}
	m.plan([]tf.Job{{Action: tf.Plan, Target: target}}, false, true)
	if v := render(t, m, 100, 24); !strings.Contains(strings.Join(strings.Fields(v), " "), "network default new") || strings.Contains(v, target.ServerName) {
		t.Fatal(v)
	}
	typeText(m, "i")
	if v := render(t, m, 100, 24); !strings.Contains(v, target.Location) || strings.Count(v, target.ServerName) != 1 {
		t.Fatal(v)
	}
	var sent d.Request
	m.send = func(req d.Request, _ func(d.Response, error)) { sent = req }
	press(m, tcell.KeyTab)
	press(m, tcell.KeyEnter)
	if sent.Op != d.Submit || len(sent.Batch.Jobs) != 1 || sent.Batch.Jobs[0].Target != target {
		t.Fatal("confirmation changed the remote target", sent)
	}
}

func TestProjectPopupKeepsListAndScope(t *testing.T) {
	for _, action := range []string{"p", "a", "d", "r", ":destroy-plan"} {
		t.Run(action, func(t *testing.T) {
			m := sample()
			m.switchTo(projects)
			m.filter, m.cursor[projects] = "network", m.root
			m.expanded[m.root] = false
			m.mouse.enabled = true
			m.snap.Workspaces[m.root][1].VarFile = "env/dev.tfvars"
			m.snap.Workspaces[m.root][2].Problem = "missing backend"
			var loaded func(d.Response, error)
			send := m.send
			m.send = func(req d.Request, reply func(d.Response, error)) {
				if req.Op == d.Load {
					loaded = reply
					return
				}
				send(req, reply)
			}
			typeText(m, action)
			if action[0] == ':' {
				press(m, tcell.KeyEnter)
			}
			if v := render(t, m, 80, 24); !strings.Contains(v, "2 Projects") || !strings.Contains(v, "Loading all workspaces") {
				t.Fatal(v)
			}
			loaded(d.Response{}, nil)
			v := render(t, m, 112, 30)
			for _, want := range []string{"2 Projects", "All 4 workspaces", "3 new", "1 blocked", "PROJECT", "WORKSPACE", "PLAN", "i Details", "missing backend", "Start 3 plans"} {
				if !strings.Contains(v, want) {
					t.Fatalf("missing %q\n%s", want, v)
				}
			}
			if strings.Contains(v, "env/dev.tfvars") {
				t.Fatal(v)
			}
			typeText(m, "i")
			if details := render(t, m, 112, 30); !strings.Contains(details, "env/dev.tfvars") || !strings.Contains(details, "missing backend") {
				t.Fatal(details)
			}
			if len(m.mouse.panes) != 1 || m.mouse.panes[0].Min.X <= 1 || m.mouse.panes[0].Max.X >= 111 {
				t.Fatal("background captured the popup selection", m.mouse.panes)
			}
			press(m, tcell.KeyEnter)
			press(m, tcell.KeyTab)
			press(m, tcell.KeyEsc)
			if m.dialog != nil || m.view != projects || m.filter != "network" || m.cursor[projects] != m.root || m.expanded[m.root] {
				t.Fatal("cancel changed the project list")
			}
		})
	}
}

func TestProjectPopupLookupFailureAndDismissal(t *testing.T) {
	for _, dismiss := range []bool{true, false} {
		m := sample()
		m.switchTo(projects)
		var loaded func(d.Response, error)
		m.send = func(r d.Request, reply func(d.Response, error)) {
			if r.Op != d.Load {
				t.Fatalf("unexpected %s", r.Op)
			}
			loaded = reply
		}
		typeText(m, "p")
		if dismiss {
			press(m, tcell.KeyEsc)
		}
		loaded(d.Response{}, errors.New("backend unavailable"))
		v := render(t, m, 80, 24)
		if !strings.Contains(v, "2 Projects") || strings.Contains(v, "backend unavailable") == dismiss || strings.Contains(v, "Start 1 plan") {
			t.Fatal(v)
		}
	}
}

func TestProjectPopupNoEligibleWorkspace(t *testing.T) {
	m := sample()
	m.view = projects
	target := m.snap.Workspaces[m.root][0]
	target.Problem = "invalid state path"
	m.plan([]tf.Job{{Action: tf.Plan, Target: target}}, false, true)
	v := render(t, m, 80, 24)
	if !strings.Contains(v, "2 Projects") || !strings.Contains(v, "No eligible targets") || !strings.Contains(v, "invalid state path") || m.dialog.submit != nil {
		t.Fatal(v)
	}
}

func TestProjectPopupNarrowAndScrollable(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	m := sample()
	m.view = projects
	var jobs []tf.Job
	for _, target := range m.snap.Workspaces[m.root] {
		jobs = append(jobs, tf.Job{Action: tf.Plan, Target: target})
	}
	jobs[3].Target.Location = strings.Repeat("서울/", 15) + "state-end"
	m.plan(jobs, false, true)
	if v := render(t, m, 38, 9); !strings.Contains(v, "Resize to 48 × 14") {
		t.Fatal(v)
	}
	press(m, tcell.KeyTab)
	press(m, tcell.KeyEnter)
	render(t, m, 48, 14)
	typeText(m, "i")
	for _, size := range [][2]int{{48, 14}, {64, 19}, {80, 24}, {132, 36}} {
		w, h := size[0], size[1]
		press(m, tcell.KeyHome)
		if v := render(t, m, w, h); !strings.Contains(v, "default") {
			t.Fatal(v)
		}
		press(m, tcell.KeyEnd)
		v := render(t, m, w, h)
		for _, want := range []string{"All 4 workspaces", "end", "Start 4 plans", "Tab", "Esc"} {
			if !strings.Contains(v, want) {
				t.Fatalf("missing %s at %d×%d\n%s", want, w, h, v)
			}
		}
		press(m, tcell.KeyTab)
		if focused := render(t, m, w, h); !strings.Contains(focused, "Enter Start 4 plans") || !strings.Contains(focused, "Esc Back") {
			t.Fatal(focused)
		}
		press(m, tcell.KeyTab)
		for _, line := range strings.Split(v, "\n") {
			if width(line) > w {
				t.Fatal(line)
			}
		}
	}
}

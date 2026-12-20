package tui

import (
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
	"github.com/tedilabs/terrafin/internal/core"
	d "github.com/tedilabs/terrafin/internal/daemon"
)

func TestResumeRootNamesAndActions(t *testing.T) {
	m := sample()
	m.snap = core.Snapshot{}
	m.view, m.picker = sessions, true
	m.recent = []core.Summary{
		{ID: "10000000", Root: "/tmp/org/acme-ap/infrastructure/network", Controlled: true},
		{ID: "20000000", Root: "/tmp/org/acme-us/infrastructure/network"},
		{ID: "30000000", Root: "/tmp/org/acme-us/infrastructure/network"},
		{ID: "40000000", Root: "/tmp/org/acme-ap/services/api"},
	}
	rows := m.rows(false)
	if rows[0].name != "acme-ap/infrastructure/network" || rows[1].name != "acme-us/infrastructure/network" || rows[2].name != rows[1].name || rows[3].name != "api" {
		t.Errorf("session labels %q %q %q %q", rows[0].name, rows[1].name, rows[2].name, rows[3].name)
	}
	for _, w := range []int{64, 80, 120} {
		v := render(t, m, w, 24)
		if !strings.Contains(v, "Enter View read-only") || strings.Contains(v, "Enter Resume") || !strings.Contains(v, "acme-ap/") || !strings.Contains(v, "acme-us/") {
			t.Error(v)
		}
	}
	typeText(m, "/org/acme-us")
	press(m, tcell.KeyEnter)
	if v := render(t, m, 80, 24); len(m.rows(false)) != 2 || !strings.Contains(v, "Enter Resume") {
		t.Error(v)
	}
	typeText(m, "/xxxx")
	press(m, tcell.KeyEnter)
	if v := render(t, m, 80, 24); !strings.Contains(v, "Esc Clear filter") || strings.Contains(v, "Enter Resume") {
		t.Error(v)
	}
}

func TestPickerPreservesViewOnlyIntent(t *testing.T) {
	m := sample()
	m.snap = core.Snapshot{}
	m.picker, m.view = true, sessions
	m.recent = []core.Summary{{ID: "occupied", Root: "/tmp/서울/infrastructure/network", Controlled: true}}
	r, _ := m.current(false)
	_, body := m.body(r, 24, false)
	if !strings.Contains(body, "/tmp/서울/\ninfrastructure/network") {
		t.Fatal(body)
	}
	var req d.Request
	m.send = func(in d.Request, _ func(d.Response, error)) { req = in }
	press(m, tcell.KeyEnter)
	if req.Op != d.Attach || !req.ViewOnly || req.Session != "occupied" {
		t.Fatal(req)
	}
}

func TestViewerRemainsReadOnlyUntilExplicitConfirmation(t *testing.T) {
	m := sample()
	m.snap.ReadOnly = true
	m.view = sessions
	m.recent = []core.Summary{{ID: m.snap.Session.ID, Root: "/tmp/network", Controlled: true}}
	if v := render(t, m, 80, 24); !strings.Contains(v, "viewing") || !strings.Contains(v, "controlled in another terminal") || strings.Contains(v, "Take control") {
		t.Fatal(v)
	}
	typeText(m, "C")
	if m.dialog != nil {
		t.Fatal("offered control while occupied")
	}
	m.recent[0].Controlled = false
	m.snap.ControlAvailable = true
	if v := render(t, m, 80, 24); !strings.Contains(v, "available") || !strings.Contains(v, "C Take control") {
		t.Fatal(v)
	}
	claims := 0
	orig := m.send
	m.send = func(req d.Request, reply func(d.Response, error)) {
		if req.Op == d.Claim && req.Session == m.snap.Session.ID {
			claims++
			claimed := m.snap
			claimed.ReadOnly, claimed.ControlAvailable = false, false
			reply(d.Response{Snapshot: claimed}, nil)
			return
		}
		orig(req, reply)
	}
	typeText(m, "C")
	press(m, tcell.KeyEnter)
	if m.dialog == nil || claims != 0 || !strings.Contains(render(t, m, 80, 24), "Take control") {
		t.Fatal("skipped confirmation")
	}
	press(m, tcell.KeyTab)
	press(m, tcell.KeyEnter)
	if claims != 1 || m.snap.ReadOnly {
		t.Fatal("failed to request control")
	}
}

package tui

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/tedilabs/terrafin/internal/config"
	"github.com/tedilabs/terrafin/internal/core"
	tf "github.com/tedilabs/terrafin/internal/terraform"
)

func TestUpgradeForceRequiresCurrentTypedConfirmation(t *testing.T) {
	for _, waiting := range []bool{false, true} {
		m := newModel("v2.0.0", config.Options{})
		var forced int
		u := &upgrade{version: "v1.0.0", choose: func(bool) { t.Fatal("unexpected regular choice") }}
		m.upgrade = u
		if waiting {
			u.since = m.now.Add(-time.Minute)
		}
		status := core.RestartStatus{Saved: 2}
		for i := 1; i <= 9; i++ {
			status.Blocking = append(status.Blocking, core.RestartRun{ID: i, Action: tf.Plan, Status: core.Pending,
				Target: "network/dev", Expires: m.now.Add(5 * time.Minute)})
		}
		u.force = func(got core.RestartStatus) {
			if !got.Equal(u.status) {
				t.Fatal("wrong confirmation")
			}
			forced++
		}
		u.update(status, nil)
		screen := render(t, m, 80, 24)
		for _, s := range []string{"9 blocking runs", "2 saved", "#1 ", "review", "plan", "network/dev", "5m0s left", "f Force"} {
			if !strings.Contains(screen, s) {
				t.Fatalf("missing %q\n%s", s, screen)
			}
		}
		press(m, tcell.KeyPgDn)
		if !strings.Contains(render(t, m, 80, 24), "#9 ") {
			t.Fatal("last blocker unreachable")
		}
		typeText(m, "f")
		screen = render(t, m, 38, 9)
		for _, s := range []string{"Force daemon restart?", "9 reviews will expire.", "Terraform may still write.", "Type force", "Esc Back"} {
			if !strings.Contains(screen, s) {
				t.Fatalf("missing %q\n%s", s, screen)
			}
		}
		m.paste = true
		typeText(m, "force")
		m.paste = false
		press(m, tcell.KeyEnter)
		typeText(m, "forc")
		press(m, tcell.KeyEnter)
		press(m, tcell.KeyEsc)
		if forced != 0 || u.confirming || !u.since.IsZero() != waiting {
			t.Fatal("paste, incomplete input or Escape escaped confirmation")
		}
		typeText(m, "fforce")
		changed := status
		changed.Blocking = status.Blocking[1:]
		u.update(changed, nil)
		press(m, tcell.KeyEnter)
		if forced != 0 || u.typed != "" || !strings.Contains(render(t, m, 38, 9), "Runs changed") {
			t.Fatal("did not invalidate confirmation")
		}
		u.update(core.RestartStatus{}, errors.New("read failed"))
		typeText(m, "force")
		press(m, tcell.KeyEnter)
		if forced != 0 {
			t.Fatal("forced without run status")
		}
		u.update(changed, nil)
		typeText(m, "force")
		m.key(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModAlt))
		if forced != 0 {
			t.Fatal("modified Enter accepted")
		}
		press(m, tcell.KeyEnter)
		press(m, tcell.KeyEnter)
		if forced != 1 || !u.forcing {
			t.Fatal("expected exactly one force request")
		}
	}
}

func TestUpgradeChoice(t *testing.T) {
	for _, version := range []string{"v1.9.9", ""} {
		m := newModel("v1.10.0", config.Options{})
		var choices []bool
		reconnect := false
		m.upgrade = &upgrade{
			version:   version,
			choose:    func(restart bool) { choices = append(choices, restart) },
			reconnect: func() { reconnect = true },
		}
		for _, size := range [][2]int{{38, 9}, {80, 24}, {120, 32}} {
			screen := render(t, m, size[0], size[1])
			for _, text := range []string{"Restart the local daemon?", "v1.10.0", version, "› [ Keep running ]", "[ Restart ]", "Tab", "Enter", "Esc"} {
				if !strings.Contains(screen, text) {
					t.Fatalf("missing %q\n%s", text, screen)
				}
			}
			if strings.Contains(screen, "30 idle seconds") != (version == "") {
				t.Fatal(screen)
			}
		}
		m.paste = true
		press(m, tcell.KeyTab)
		press(m, tcell.KeyEnter)
		m.paste = false
		typeText(m, "ypa")
		press(m, tcell.KeyTab)
		m.key(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModAlt))
		render(t, m, 37, 8)
		press(m, tcell.KeyEnter)
		if len(choices) != 0 || !m.upgrade.restart {
			t.Fatal("unexpected confirmation", choices)
		}
		if screen := render(t, m, 38, 9); !strings.Contains(screen, "› [ Restart ]") {
			t.Fatal(screen)
		}
		press(m, tcell.KeyEnter)
		press(m, tcell.KeyEnter)
		m.now = m.now.Add(3 * time.Second)
		screen := render(t, m, 38, 9)
		if !slices.Equal(choices, []bool{true}) || !strings.Contains(screen, "3s") || !strings.Contains(screen, "Esc Reconnect") {
			t.Fatal(choices, screen)
		}
		press(m, tcell.KeyEsc)
		if !reconnect || m.quit {
			t.Fatal("Esc should leave the wait and reconnect")
		}
	}
}

func TestUpgradeKeepsDaemonByDefault(t *testing.T) {
	for _, key := range []tcell.Key{tcell.KeyEsc, tcell.KeyEnter, tcell.KeyCtrlC} {
		m := newModel("v2.0.0", config.Options{})
		var keep bool
		m.upgrade = &upgrade{version: "v1.0.0", choose: func(restart bool) {
			if restart {
				t.Fatal("unconfirmed restart")
			}
			keep = true
		}}
		render(t, m, 80, 24)
		if key == tcell.KeyEsc {
			press(m, tcell.KeyTab)
		}
		press(m, key)
		if m.quit != (key == tcell.KeyCtrlC) || keep == m.quit {
			t.Fatalf("%v keep=%t quit=%t", key, keep, m.quit)
		}
	}
}

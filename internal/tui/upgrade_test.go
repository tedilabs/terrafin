package tui

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
)

func TestUpgradeChoice(t *testing.T) {
	for _, version := range []string{"v1.9.9", ""} {
		m := newModel("v1.10.0", false)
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
		m := newModel("v2.0.0", false)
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

package tui

import (
	"strconv"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/tedilabs/terrafin/internal/config"
)

// Pick the focused layer rather than the view behind it. Confirmation and
// editor controls are deliberately independent of resource actions.
func (m *model) bindings() config.Bindings {
	if len(m.keybindings) == 0 || m.boot || m.upgrade != nil || m.picker != nil {
		return config.Bindings{}
	}
	switch {
	case m.graph != nil:
		return m.keybindings["graph"]
	case m.runGraph != nil:
		return m.keybindings["progress"]
	case m.dialog != nil:
		if m.dialog.targets != nil {
			return m.keybindings["targets"]
		}
		if m.dialog.review != nil || m.dialog.plan != nil {
			return m.keybindings["review"]
		}
		return config.Bindings{}
	case m.focus == preview:
		return m.keybindings["preview"]
	default:
		return m.keybindings[m.actionView()]
	}
}

func (m *model) editing() bool {
	switch {
	case m.graph != nil:
		return m.graph.page().edit != nil
	case m.output != nil:
		return m.output.edit != nil
	case m.runGraph != nil:
		return m.runGraph.edit != nil
	case m.dialog != nil:
		return m.dialog.typing() || m.dialog.targets != nil && m.dialog.targets.edit != nil
	default:
		return m.input != nil
	}
}

func keyLabel(e *tcell.EventKey) string {
	k, ch := e.Key(), e.Rune()
	switch {
	case k == tcell.KeyRune:
		if ch == ' ' {
			return "Space"
		}
		if ch >= 'A' && ch <= 'Z' {
			return "Shift+" + string(ch)
		}
		return string(ch)
	case k >= tcell.KeyF1 && k <= tcell.KeyF12 && e.Modifiers() == 0:
		return "F" + strconv.Itoa(int(k-tcell.KeyF1)+1)
	case k >= tcell.KeyCtrlA && k <= tcell.KeyCtrlZ && e.Modifiers()&^tcell.ModCtrl == 0:
		return "Ctrl+" + string('A'+rune(k-tcell.KeyCtrlA))
	}
	return ""
}

func (m *model) mappedEvent(e *tcell.EventKey) *tcell.EventKey {
	if len(m.keybindings) == 0 || m.paste || m.editing() {
		return e
	}
	physical := keyLabel(e)
	if physical == "" {
		return e
	}
	logical := m.bindings().Input(physical)
	switch {
	case logical == physical:
		return e
	case logical == "":
		return nil
	case logical == "Space":
		return tcell.NewEventKey(tcell.KeyRune, ' ', 0)
	case strings.HasPrefix(logical, "Ctrl+"):
		return tcell.NewEventKey(tcell.KeyCtrlA+tcell.Key(logical[5]-'A'), 0, tcell.ModCtrl)
	default:
		return tcell.NewEventKey(tcell.KeyRune, rune(logical[len(logical)-1]), 0)
	}
}

// Translate shortcut tokens only. Never rewrite a resource name, prompt,
// user-supplied string or Terraform output that happens to contain a key.
func shortcutLabel(b config.Bindings, s string) string {
	if s == "[]" {
		if b.Label("[") == "[" && b.Label("]") == "]" {
			return s
		}
		s = "[ ]"
	}
	if !strings.Contains(s, " ") {
		return b.Label(s)
	}
	parts := strings.Split(s, " ")
	for i, part := range parts {
		parts[i] = b.Label(part)
	}
	return strings.Join(parts, " ")
}

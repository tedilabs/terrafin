package key

import (
	"testing"

	"github.com/gdamore/tcell/v2"
)

func TestAllowedModifiers(t *testing.T) {
	for _, tc := range []struct {
		key  tcell.Key
		ch   rune
		mods tcell.ModMask
		want bool
	}{
		{tcell.KeyRune, 'A', tcell.ModShift, true},
		{tcell.KeyRune, '1', tcell.ModCtrl, false},
		{tcell.KeyRune, 'q', tcell.ModMeta, false},
		{tcell.KeyEnter, 0, tcell.ModHyper, false},
		{tcell.KeyEnter, 0, tcell.ModShift, false},
		{tcell.KeyTab, 0, tcell.ModCtrl, false},
		{tcell.KeyBacktab, 0, tcell.ModShift, true},
		{tcell.KeyCtrlG, 0, tcell.ModCtrl, true},
		{tcell.KeyCtrlG, 0, tcell.ModCtrl | tcell.ModAlt, false},
	} {
		if got := Allowed(tcell.NewEventKey(tc.key, tc.ch, tc.mods)); got != tc.want {
			t.Errorf("key %d, rune %q, modifiers %d: got %t", tc.key, tc.ch, tc.mods, got)
		}
	}
}

func TestCaretKeepsGraphemesIntact(t *testing.T) {
	value := "e\u0301👩‍💻끝"
	var pos Caret
	for _, k := range []tcell.Key{tcell.KeyLeft, tcell.KeyBackspace2} {
		pos.Edit(&value, tcell.NewEventKey(k, 0, 0))
	}
	if left, right := pos.Split(value); left != "e\u0301" || right != "끝" {
		t.Fatalf("cursor split %q / %q", left, right)
	}
	if pos.Edit(&value, tcell.NewEventKey(tcell.KeyEnter, 0, 0)) {
		t.Fatal("editor consumed a submission")
	}
}

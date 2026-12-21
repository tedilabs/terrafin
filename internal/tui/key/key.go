// Package key handles terminal input independently of application state.
package key

import "github.com/gdamore/tcell/v2"

// Allowed keeps dedicated Ctrl shortcuts and Backtab, but prevents modified
// characters, Enter and Tab from becoming commands or approvals. Many
// terminals encode Alt as Escape followed by another keystroke.
func Allowed(e *tcell.EventKey) bool {
	mods := e.Modifiers()
	if mods&(tcell.ModAlt|tcell.ModMeta|tcell.ModHyper) != 0 {
		return false
	}
	switch e.Key() {
	case tcell.KeyRune:
		return mods&tcell.ModCtrl == 0
	case tcell.KeyEnter, tcell.KeyTab:
		return mods == 0
	}
	return true
}

// Quit closes the active overlay or detaches from the main screen.
func Quit(e *tcell.EventKey) bool {
	return e.Key() == tcell.KeyCtrlC || e.Key() == tcell.KeyRune && e.Rune() == 'q'
}

// Motion returns the signed scroll distance for a list, text pane or review.
func Motion(e *tcell.EventKey, page int) int {
	k, ch := e.Key(), e.Rune()
	switch {
	case k == tcell.KeyUp || k == tcell.KeyRune && ch == 'k':
		return -1
	case k == tcell.KeyDown || k == tcell.KeyRune && ch == 'j':
		return 1
	case k == tcell.KeyCtrlU:
		return -max(1, page/2)
	case k == tcell.KeyCtrlD:
		return max(1, page/2)
	case k == tcell.KeyPgUp:
		return -max(1, page)
	case k == tcell.KeyPgDn:
		return max(1, page)
	case k == tcell.KeyHome || k == tcell.KeyRune && ch == 'g':
		return -1 << 24
	case k == tcell.KeyEnd:
		return 1 << 24
	}
	return 0
}

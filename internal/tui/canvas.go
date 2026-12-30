package tui

import (
	"image"
	"os"
	"strings"
	"unicode"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/uniseg"
	"github.com/tedilabs/terrafin/internal/config"
)

var (
	ocean    = tcell.NewHexColor(0x0c161f)
	surface  = tcell.NewHexColor(0x13232e)
	selected = tcell.NewHexColor(0x16413f)
	base     = tcell.StyleDefault.Background(ocean).Foreground(tcell.NewHexColor(0xddebf0))
	muted    = base.Foreground(tcell.NewHexColor(0x90a9b9))
	border   = base.Foreground(tcell.NewHexColor(0x416070))
	teal     = base.Foreground(tcell.NewHexColor(0x53dfbd))
	sky      = base.Foreground(tcell.NewHexColor(0x86c5ff))
	amber    = base.Foreground(tcell.NewHexColor(0xffcb74))
	red      = base.Foreground(tcell.NewHexColor(0xff8589))
	green    = base.Foreground(tcell.NewHexColor(0x8adfb2))
	bright   = base.Bold(true)
)

func color(status string) tcell.Style {
	switch status {
	case "blocked", "failed", "interrupted", "check":
		return red
	case "review", "candidate", "canceling", "queued", "expired", "stale", "tainted":
		return amber
	case "clean", "succeeded", "ready":
		return green
	case "running", "loading", "current", "loaded":
		return teal
	default:
		return muted
	}
}

type canvas struct {
	tcell.Screen
	w, h     int
	plain    bool
	dim      bool
	top      int
	bindings config.Bindings
	mouse    *mouseCopy
	padding  int
}

func surfaceFor(s tcell.Screen) canvas {
	w, h := s.Size()
	return canvas{Screen: s, w: w, h: h, plain: os.Getenv("NO_COLOR") != "" || s.Colors() == 0}
}
func (c canvas) style(st tcell.Style) tcell.Style {
	if c.dim {
		st = muted.Dim(true)
	}
	if !c.plain {
		return st
	}
	_, bg, attrs := st.Decompose()
	plain := tcell.StyleDefault.Attributes(attrs)
	if bg == selected {
		return plain.Reverse(true)
	}
	return plain
}

func safe(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) && r != '\u200d' {
			return ' '
		}
		return r
	}, s)
}
func width(s string) int { return uniseg.StringWidth(s) }

func cut(s string, n int) (string, string) {
	if n <= 0 {
		return "", s
	}
	g := uniseg.NewGraphemes(s)
	i := 0
	for g.Next() {
		n -= g.Width()
		if n < 0 {
			break
		}
		_, i = g.Positions()
	}
	return s[:i], s[i:]
}
func clip(s string, n int) string {
	if n < 1 {
		return ""
	}
	if width(s) <= n {
		return s
	}
	prefix, _ := cut(s, n-1)
	return prefix + "…"
}
func tail(s string, n int) string {
	if n < 1 {
		return ""
	}
	extra := width(s) - n
	if extra <= 0 {
		return s
	}
	_, rest := cut(s, extra+1)
	if width(rest) >= n {
		_, rest = cut(s, extra+2)
	}
	return "…" + rest
}

func wrap(s string, n int) []string { return wrapText(s, n, false) }

func wrapText(s string, n int, words bool) []string {
	var out []string
	if n < 2 {
		return nil
	}
	for line := range strings.SplitSeq(s, "\n") {
		line = safe(strings.ReplaceAll(line, "\t", "  "))
		for {
			part, rest := cut(line, n)
			if words && rest != "" {
				if i := strings.LastIndexByte(part, ' '); i > 0 && strings.TrimSpace(part[:i]) != "" && !strings.HasPrefix(rest, " ") {
					part, rest = part[:i], line[i+1:]
				}
			}
			out = append(out, part)
			if rest == "" || part == "" {
				break
			}
			line = rest
		}
	}
	return out
}

func (c canvas) put(x, y, n int, text string, st tcell.Style) int {
	if x < 0 || x >= c.w || y < 0 || y >= c.h || n < 1 {
		return x
	}
	s := clip(safe(text), min(n, c.w-x))
	if s != "" {
		c.PutStrStyled(x, y+c.top, s, c.style(st))
	}
	return x + width(s)
}
func (c canvas) fill(x, y, n int, st tcell.Style) {
	if n > 0 {
		c.put(x, y, n, strings.Repeat(" ", n), st)
	}
}
func (c canvas) rule(x, y, n int, st tcell.Style) {
	if n > 0 {
		c.put(x, y, n, strings.Repeat("─", n), st)
	}
}
func (c canvas) selectedRow(x, y, w int, focused bool) tcell.Color {
	bg, mark, style := surface, "·", muted
	if focused {
		bg, mark, style = selected, "›", teal.Bold(true)
	}
	c.fill(x, y, w, base.Background(bg))
	c.put(x+1, y, 1, mark, style.Background(bg))
	return bg
}

// Reserve the filter's cells and one divider before fitting the title and keys.
type paneFilter struct {
	text string
	room int
}

func filterFor(w int, query string) paneFilter {
	if query == "" {
		return paneFilter{room: w}
	}
	text := " /" + clip(query, w/3-3) + " "
	return paneFilter{text: text, room: w - width(text) - 1}
}

func (f paneFilter) draw(c canvas, x, y int) {
	if f.text != "" {
		c.put(x+f.room-1, y, width(f.text), f.text, sky.Bold(true).Background(selected))
	}
}

func (c canvas) filteredPane(x, y, w, h int, title string, focused bool, f paneFilter) {
	if f.text != "" {
		title = clip(title, f.room-6)
	}
	c.pane(x, y, w, h, title, focused)
	f.draw(c, x, y)
}

func (c canvas) pane(x, y, w, h int, title string, focused bool) {
	st := border
	if focused {
		st = teal
	}
	c.frame(x, y, w, h, title, st)
	if c.plain && focused {
		c.put(x+1, y, 1, "▶", bright)
	}
}

// Panes start on a cleared screen. Only overlays need to erase content
// inside their frame.
func (c canvas) box(x, y, w, h int, title string, st tcell.Style) {
	for row := 1; row < h-1; row++ {
		c.fill(x+1, y+row, w-2, base)
	}
	c.frame(x, y, w, h, title, st)
}

func (c canvas) frame(x, y, w, h int, title string, st tcell.Style) {
	if w < 3 || h < 2 {
		return
	}
	if c.mouse != nil {
		body := image.Rect(x+1, c.top+y+1, x+w-1, c.top+y+h-1)
		c.mouse.panes = append(c.mouse.panes, copyArea{body, c.padding})
	}
	for row := 1; row < h-1; row++ {
		c.put(x, y+row, 1, "│", st)
		c.put(x+w-1, y+row, 1, "│", st)
	}
	for _, row := range []int{0, h - 1} {
		left, right := "╭", "╮"
		if row > 0 {
			left, right = "╰", "╯"
		}
		c.put(x, y+row, 1, left, st)
		c.rule(x+1, y+row, w-2, st)
		c.put(x+w-1, y+row, 1, right, st)
	}
	if st == border {
		st = muted
	}
	c.put(x+2, y, w-4, " "+title+" ", st.Bold(!c.plain || st != muted))
}
func (c canvas) keys(x, y, n int, pairs ...string) {
	right := x + n
	for i := 0; i+1 < len(pairs); i += 2 {
		key, label := shortcutLabel(c.bindings, pairs[i]), pairs[i+1]
		if width(key+label)+1 > right-x {
			break
		}
		x = c.put(x, y, right-x, key, teal.Bold(true))
		x = c.put(x, y, right-x, " "+label, base) + 2
	}
}

// Preserve the signed counts in monochrome. In color, emphasize nonzero
// changes so the rows that need attention stand out in a batch.
func (c canvas) changes(x, y, n int, value string, bg tcell.Color) {
	end := x + n
	for part := range strings.SplitSeq(value, "  ") {
		st := muted
		switch {
		case part == "—" || part == "+0" || part == "~0" || part == "-0":
		case strings.HasPrefix(part, "-"), strings.HasPrefix(part, "forget"):
			st = red.Bold(true)
		case strings.HasPrefix(part, "~"):
			st = amber
		case strings.HasPrefix(part, "import"):
			st = sky
		default:
			st = green
		}
		x = c.put(x, y, end-x, part, st.Background(bg)) + 2
		if x >= end {
			return
		}
	}
}

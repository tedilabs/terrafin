package tui

import (
	"fmt"
	"slices"
	"strconv"

	"github.com/gdamore/tcell/v2"
)

func (m *model) inventoryTotal(root string, compact bool) string {
	var known, total int
	targets := m.snap.Session.Workspaces[root]
	for _, t := range targets {
		if s := m.snap.Inventory[root][t.Workspace]; s.Ready {
			known++
			total += s.Managed
		}
	}
	if compact {
		switch {
		case known == 0:
			return "—"
		case known < len(targets):
			return "≥" + strconv.Itoa(total)
		default:
			return strconv.Itoa(total)
		}
	}
	if known == 0 {
		return ""
	}
	if known < len(targets) {
		return fmt.Sprintf(" · %d managed (%d/%d checked)", total, known, len(targets))
	}
	return fmt.Sprintf(" · %d managed", total)
}

func inventoryLabel(r row) string {
	switch {
	case r.target.Problem != "":
		return "blocked"
	case r.legacy:
		return "old daemon"
	case r.run != nil && r.run.Commit && r.run.Status.Active():
		return "busy"
	case r.inventory.Problem != "":
		return "error"
	case !r.inventory.Ready:
		return "checking"
	case r.inventory.Empty:
		return "empty"
	case r.inventory.Cached:
		return "cached"
	default:
		return "checked"
	}
}

func inventoryColor(label string) tcell.Style {
	switch label {
	case "error", "blocked":
		return red
	case "checking", "busy", "old daemon":
		return amber
	case "cached", "checked":
		return green
	default:
		return muted
	}
}

func workspaceColumns(w int, rows []row) []column {
	hasRuns := slices.ContainsFunc(rows, func(r row) bool { return r.run != nil })
	// Reserve the name, count and active result before optional columns.
	space := w - 4 - 10 - 10
	if hasRuns {
		space -= 12
	}
	cols := []column{{"MANAGED", 10, func(r row) string {
		if r.inventory.Ready {
			return strconv.Itoa(r.inventory.Managed)
		}
		return "—"
	}}}
	if space >= 21 {
		cols = append(cols, column{"SERIAL", 10, func(r row) string {
			if r.inventory.Ready && !r.inventory.Empty {
				return strconv.FormatInt(r.inventory.Serial, 10)
			}
			return "—"
		}})
	}
	if space >= 11 {
		cols = append(cols, column{"STATE", 11, inventoryLabel})
	}
	inputs := (!hasRuns && w >= 68 || w >= 96) && slices.ContainsFunc(rows, func(r row) bool { return r.target.VarFile != "" })
	if inputs {
		cols = append(cols, column{"INPUTS", 18, func(r row) string { return r.target.VarFile }})
	}
	if hasRuns {
		if space >= 35 {
			cols = append(cols, column{"RUN", 14, func(r row) string {
				if r.run == nil {
					return ""
				}
				return fmt.Sprintf("#%d %s", r.run.ID, r.run.Action)
			}})
		}
		if w >= 114 || w >= 96 && !inputs {
			cols = append(cols, column{"CHANGES", 16, func(r row) string {
				if r.run == nil {
					return ""
				}
				return counts(r.run)
			}})
		}
		cols = append(cols, column{"RESULT", 12, func(r row) string {
			if r.run == nil {
				return ""
			}
			return r.status
		}})
	}
	n := w - 4
	for _, col := range cols {
		n -= col.size
	}
	return append([]column{{"WORKSPACE", n, func(r row) string {
		if r.target.Current {
			return tail(r.name, n-3) + " *"
		}
		return tail(r.name, n-1)
	}}}, cols...)
}

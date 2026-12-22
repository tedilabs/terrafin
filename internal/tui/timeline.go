package tui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/tedilabs/terrafin/internal/core"
)

func (m *model) timelineKey(ch rune) bool {
	if ch != 't' && (!m.timeline || !strings.ContainsRune("[]*", ch)) {
		return false
	}
	current, ok := m.current(false)
	if ok {
		m.cursor[runs] = current.id
	}
	switch ch {
	case 't':
		m.timeline = !m.timeline
		m.runGroup = 0
		if m.timeline && ok {
			m.runGroup = current.run.Group
		}
	case '*':
		if m.runGroup == 0 && ok {
			m.runGroup = current.run.Group
		} else {
			m.runGroup = 0
		}
	case '[', ']':
		original := m.runGroup
		from := m.runGroup
		if ok {
			from = current.run.Group
		}
		m.runGroup = 0
		var next int
		// Group navigation follows submission order independently of sorting.
		consider := func(group int) {
			if ch == ']' && group > from && (next == 0 || group < next) || ch == '[' && group < from && group > next {
				next = group
			}
		}
		for _, r := range m.runRows() {
			consider(r.Group)
		}
		if m.quick.includesArchive() && m.snap.Revision.Archive.Search == m.filter && m.snap.Revision.Archive.Filters == m.filters {
			for _, group := range m.snap.ArchiveGroups {
				consider(group)
			}
		}
		if next == 0 {
			m.notice("No more matching groups")
			m.runGroup = original
			return true
		}
		m.runGroup = next
		m.cursor[runs] = strconv.Itoa(next)
		if ok && current.target.Workspace != "" {
			if m.quick.includesArchive() {
				// The destination group may be outside the current archive page.
				m.groupSource = current.run.ID
			}
			m.selectWorkspace(current.run)
		}
	}
	if m.quick.includesArchive() {
		m.refresh()
	} else {
		m.readLog()
	}
	return true
}

func (m *model) selectWorkspace(from *core.Run) {
	t := from.Job.Target
	for _, r := range m.runRows() {
		if r.Job.Target.Root == t.Root && r.Job.Target.Workspace == t.Workspace {
			m.cursor[runs] = strconv.Itoa(r.ID)
			break
		}
	}
}

func (m *model) sharedLabels(rows []*core.Run) (project, action string) {
	if len(rows) == 0 {
		return "", ""
	}
	first := rows[0]
	if first.Job.Target.Workspace != "" {
		project = m.projectName(first.Job.Target.Root)
	}
	action = string(first.Action)
	for _, r := range rows[1:] {
		if r.Job.Target.Root != first.Job.Target.Root || r.Job.Target.Workspace == "" {
			project = ""
		}
		if r.Action != first.Action {
			action = ""
		}
		if project == "" && action == "" {
			break
		}
	}
	return project, action
}

func (m *model) timelineTitle(project, action string) string {
	scope := "All groups"
	if m.runGroup != 0 {
		scope = "G" + strconv.Itoa(m.runGroup)
	}
	title := "Timeline · " + scope
	if project != "" {
		title += " · " + middle(project, max(10, m.w/3))
	}
	if action != "" {
		title += " · " + action
	}
	return title
}

func (c canvas) timelineCounts(rows []*core.Run, x, end int) {
	counts := map[string]int{}
	for _, r := range rows {
		counts[r.DisplayStatus()]++
	}
	start := x
	for _, status := range []string{"check", "failed", "running", "queued", "canceling", "review", "succeeded", "clean", "canceled", "used", "expired", "stale", "interrupted"} {
		if n := counts[status]; n > 0 {
			label := fmt.Sprintf("%d %s", n, status)
			if status == "running" && counts["queued"] > 0 && width(fmt.Sprintf("%s · %d queued", label, counts["queued"])) > end-x {
				label = fmt.Sprintf("%d run", n)
			}
			sep := ""
			if x > start {
				sep = " · "
			}
			if width(sep+label) > end-x {
				return
			}
			x = c.put(x, 2, end-x, sep, muted)
			x = c.put(x, 2, end-x, label, color(status))
		}
	}
}

type axis struct {
	origin, now time.Time
	span        time.Duration
}

func interval(r *core.Run, now time.Time) (time.Time, time.Time) {
	begin, end := r.Submitted, r.Ended
	if begin.IsZero() {
		begin = r.Started
	}
	if begin.IsZero() {
		begin = now
	}
	if end.IsZero() {
		if r.Status.Active() {
			end = now
		} else {
			end = r.Started
		}
	}
	if end.Before(begin) {
		end = begin
	}
	return begin, end
}

func timeAxis(rows []*core.Run, now time.Time) axis {
	var first, last time.Time
	for _, row := range rows {
		start, end := interval(row, now)
		if first.IsZero() || start.Before(first) {
			first = start
		}
		if end.After(last) {
			last = end
		}
	}
	return axis{first, now, max(time.Millisecond, last.Sub(first))}
}

// All lanes share the same origin and cell width. A run that never
// started has only a waiting interval, even after cancellation.
func (a axis) cells(r *core.Run, w int) (int, int, int) {
	pos := func(t time.Time) int {
		return min(w, max(0, int(float64(t.Sub(a.origin))/float64(a.span)*float64(w))))
	}
	begin, end := interval(r, a.now)
	left := min(w-1, pos(begin))
	right := max(left+1, pos(end))
	if r.Started.IsZero() {
		return left, right, right
	}
	middle := min(right-1, max(left, pos(r.Started)))
	return left, middle, right
}

func timelineTime(d time.Duration) string {
	switch {
	case d <= 0:
		return "0s"
	case d < time.Millisecond:
		return "<1ms"
	case d < time.Second:
		return d.Round(time.Millisecond).String()
	case d < time.Minute:
		return d.Round(time.Second / 10).String()
	case d < time.Hour:
		return d.Round(time.Second).String()
	default:
		return d.Round(time.Minute).String()
	}
}

func peakRuns(rows []*core.Run, now time.Time) int {
	type event struct {
		at    time.Time
		delta int
	}
	events := make([]event, 0, len(rows)*2)
	peak := 0
	for _, r := range rows {
		if r.Started.IsZero() {
			continue
		}
		peak = 1
		_, end := interval(r, now)
		if end.After(r.Started) {
			events = append(events, event{r.Started, 1}, event{end, -1})
		}
	}
	slices.SortFunc(events, func(a, b event) int {
		if n := a.at.Compare(b.at); n != 0 {
			return n
		}
		return a.delta - b.delta
	})
	active := 0
	for _, e := range events {
		active += e.delta
		peak = max(peak, active)
	}
	return peak
}

// If visible lanes collapse to the same label, show the part of the
// workspace after their common prefix (e.g. shared-payments vs shared-api).
func laneLabels(rows []row, n int, shared bool) func(row) string {
	labels := make(map[int]string, len(rows))
	common := make(map[string]string, len(rows))
	for _, r := range rows {
		ws := r.target.Workspace
		var label string
		if shared {
			label = middle(ws, n)
		} else {
			label = runTarget(r, n)
		}
		labels[r.run.ID] = label
		prefix, seen := common[label]
		if !seen {
			prefix = ws
		}
		for prefix != "" && !strings.HasPrefix(ws, prefix) {
			last := strings.LastIndexAny(strings.TrimRight(prefix, "-_."), "-_.")
			prefix = prefix[:last+1]
		}
		common[label] = prefix
	}
	return func(r row) string {
		label := labels[r.run.ID]
		ws := r.target.Workspace
		if prefix := common[label]; prefix != ws {
			project := ""
			if !shared {
				project = label[:strings.LastIndexByte(label, '/')+1]
			}
			if prefix == "" { // The first words differ, e.g. prod and production.
				return project + clip(ws, n-width(project))
			}
			return project + "…" + clip(ws[len(prefix):], n-width(project)-1)
		}
		return label
	}
}

func laneIdentity(run *core.Run) string {
	return fmt.Sprintf("#%d G%d %s", run.ID, run.Group, run.Action)
}

func (m *model) drawTimeline(c canvas, mid int, rows []*core.Run, idx int, project, action string) {
	summary := m.runList.summary
	axis := timeAxis(summary, m.now)
	w := c.w - 2
	peak := fmt.Sprintf("%s · Peak %d", timelineTime(axis.span), m.runList.peak)
	left := 3
	if len(summary) > len(rows) {
		left = c.put(left, 2, w, "Group │ ", muted.Bold(true))
	}
	end, peakLine := w-width(peak)-2, 2
	if len(rows) == 0 && w < 52 {
		// Reuse the vacant column header so both success and failure counts fit.
		end, peakLine = w-1, 3
	}
	c.timelineCounts(summary, left, end)
	c.put(w-width(peak)-1, peakLine, width(peak), peak, sky.Bold(true))
	if len(rows) == 0 {
		m.drawEmpty(c, 1, 4, w, mid-4)
		return
	}

	showGroup := m.runGroup == 0 && w >= 76 && slices.ContainsFunc(rows[1:], func(r *core.Run) bool {
		return r.Group != rows[0].Group
	})
	height := mid - 4
	if mid >= 8 {
		height--
	}
	start := window(idx, len(rows), height)
	stop := min(start+height, len(rows))
	if mid >= 8 || mid == c.h-2 {
		y := mid - 1
		if mid < 8 {
			y = mid // borrow the bottom border when only two or three lanes fit
		}
		space := w - 4
		if len(rows) > height {
			label := fmt.Sprintf(" %d–%d of %d ", start+1, stop, len(rows))
			c.put(w-width(label), y, width(label), label, muted)
			space -= width(label)
		}
		caption := "· wait   ━ execute"
		if (w < 46 || w < 71 && action == "" || m.runGroup == 0 && !showGroup) && idx >= 0 {
			caption = laneIdentity(rows[idx])
		} else if space >= 47 {
			caption = "Started " + axis.origin.Local().Format("15:04:05") + "    " + caption
		}
		c.put(2, y, space+2, " "+caption+" ", muted)
	}
	var cols []column
	if w >= 46 {
		cols = append(cols, column{"RUN", 6, func(r row) string { return "#" + r.id }})
	}
	if showGroup {
		cols = append(cols, column{"GROUP", 7, func(r row) string { return "G" + strconv.Itoa(r.run.Group) }})
	}
	target := min(30, max(10, w/4))
	header := "TARGET"
	if project != "" {
		longest := 10
		for _, r := range rows {
			longest = max(longest, width(r.Job.Target.Workspace))
		}
		target = min(target, longest+2)
		header = "WORKSPACE"
	}
	visible := slices.Grow(m.rowScratch, stop-start)
	for _, r := range rows[start:stop] {
		visible = append(visible, m.runRow(r))
	}
	defer m.releaseRows(visible)
	cols = append(cols, column{header, target, laneLabels(visible, target-1, project != "")})
	if action == "" && w >= 71 {
		cols = append(cols, column{"ACTION", 9, func(r row) string { return string(r.run.Action) }})
	}
	cols = append(cols, column{"STATUS", 12, func(r row) string { return r.status }})
	if w >= 98 || w >= 73 && !showGroup && project != "" && action != "" {
		cols = append(cols, column{"WAIT", 9, func(r row) string {
			begin, end := interval(r.run, m.now)
			if !r.run.Started.IsZero() {
				end = r.run.Started
			}
			return timelineTime(end.Sub(begin))
		}})
	}
	if w >= 64 {
		cols = append(cols, column{"EXEC", 9, func(r row) string {
			if r.run.Started.IsZero() {
				return "—"
			}
			_, end := interval(r.run, m.now)
			return timelineTime(end.Sub(r.run.Started))
		}})
	}
	x := 4
	for _, col := range cols {
		c.put(x, 3, col.size-1, col.title, muted.Bold(true))
		x += col.size
	}
	chart := w - x
	right := timelineTime(axis.span)
	c.put(x, 3, 2, "0s", muted)
	c.put(w-width(right), 3, width(right), right, muted)
	middle := timelineTime(axis.span / 2)
	if chart >= width(right)+width(middle)+10 {
		c.put(x+(chart-width(middle))/2, 3, width(middle), middle, muted)
	}
	if m.focus == list {
		m.page = height
	}
	for i := start; i < stop; i++ {
		r := visible[i-start]
		y := 4 + i - start
		bg := ocean
		if i == idx {
			bg = c.selectedRow(1, y, w, m.focus == list)
		}
		if m.quick == allRuns && !r.run.Open() {
			c.put(3, y, 1, "A", muted.Bold(true).Background(bg))
		}
		pos := 4
		for _, col := range cols {
			style := muted
			switch col.title {
			case "RUN":
				style = sky
			case "TARGET", "WORKSPACE":
				style = base.Bold(i == idx)
			case "STATUS":
				style = color(r.status)
			case "ACTION":
				if r.run.Action == "destroy" {
					style = red
				}
			case "EXEC":
				style = base
			}
			c.put(pos, y, col.size-1, col.format(r), style.Background(bg))
			pos += col.size
		}
		left, run, end := axis.cells(r.run, chart)
		c.put(x+left, y, run-left, strings.Repeat("·", run-left), muted.Background(bg))
		style := color(r.status).Background(bg)
		c.put(x+run, y, end-run, strings.Repeat("━", end-run), style)
		if r.run.Status.Active() && end > run {
			c.put(x+end-1, y, 1, "▶", style.Bold(true))
		}
	}
}

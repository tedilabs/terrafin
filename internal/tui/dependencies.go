package tui

import (
	"cmp"
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/tedilabs/terrafin/internal/core"
	d "github.com/tedilabs/terrafin/internal/daemon"
	tf "github.com/tedilabs/terrafin/internal/terraform"
	"golang.org/x/mod/semver"
)

func isDependencyView(view string) bool {
	return view == modules || view == providers
}

func dependencyName(view string) string {
	return strings.TrimSuffix(view, "s")
}

func dependencyView(key string) string {
	if key == "o" {
		return providers
	}
	return modules
}

func (m *model) otherDependency() (rune, string) {
	if m.view == providers {
		return 'm', modules
	}
	return 'o', providers
}

type dependencyScope struct{ kind, path string }

func (s dependencyScope) includes(root string) bool {
	switch s.kind {
	case "Project":
		return root == s.path
	case "Directory":
		rel, err := filepath.Rel(s.path, root)
		return err == nil && filepath.IsLocal(rel)
	}
	return true
}

type dependencyProject struct {
	core.DependencyProject
	loading bool
	err     string
}

type dependencyUse struct {
	project   *dependencyProject
	calls     []string
	nested    []string
	installed []string
	locked    string
}

type dependencyRelease struct{ version, problem string }

func (release *dependencyRelease) label() string {
	switch {
	case release == nil:
		return "—"
	case release.problem != "":
		return "!"
	case release.version == "":
		return "…"
	}
	return release.version
}

type dependencyGroup struct {
	latest                  *dependencyRelease
	source, version, locked string
	explicit, implicit      bool
	uses                    []dependencyUse
}

func (g *dependencyGroup) kind() string {
	if g.explicit && g.implicit {
		return "EXPLICIT+IMPLICIT"
	}
	if g.implicit {
		return "IMPLICIT"
	}
	return "EXPLICIT"
}

type dependencyPage struct {
	ctx                        context.Context
	cancel                     context.CancelFunc
	releases                   map[string]*dependencyRelease
	projects                   []*dependencyProject
	scope                      dependencyScope
	back, savedFilter, savedID string
	loading, choosing          bool
	directOnly                 bool
	column                     rune
	descending                 bool
	rows                       []row
	issues                     []string
	err                        string
}

func (m *model) closeDependencies() {
	if m.dependencies != nil {
		m.dependencies.cancel()
		m.dependencies = nil
	}
}

func (m *model) loadDependencies(scope dependencyScope, back string) {
	ctx, cancel := context.WithCancel(context.Background())
	page := &dependencyPage{scope: scope, back: back, ctx: ctx, cancel: cancel, releases: map[string]*dependencyRelease{}}
	if old := m.dependencies; old != nil {
		page.column, page.descending = old.column, old.descending
		m.closeDependencies()
	}
	m.dependencies = page
	if len(m.snap.Catalog.Projects) == 0 {
		return
	}
	page.loading = true
	op := d.Modules
	if m.view == providers {
		op = d.Providers
	}
	m.send(d.Request{Op: op, Nested: true}, func(out d.Response, err error) {
		if m.dependencies != page {
			return
		}
		page.loading = false
		if err != nil {
			page.err = err.Error()
			if op == d.Providers && page.err == "unknown request" {
				page.err = "Restart the daemon to enable Providers"
			}
			return
		}
		page.directOnly = !out.Nested
		entries := out.Modules
		if op == d.Providers {
			entries = out.Providers
		}
		for _, p := range entries {
			if targets, ok := m.snap.Workspaces[p.Root]; ok && !p.Listed {
				p.Listed = true
				for _, t := range targets {
					p.Workspaces = append(p.Workspaces, t.WorkspaceLabel())
				}
			}
			page.projects = append(page.projects, &dependencyProject{DependencyProject: p})
		}
		m.groupDependencies()
	})
}

// A project can call the same source several times. Count its workspace
// list once and preserve all of its call names in the expanded detail.
func (m *model) groupDependencies() {
	page := m.dependencies
	page.rows = nil
	page.issues = nil
	if page.directOnly {
		page.issues = append(page.issues, "Direct declarations only · Restart the daemon to include child modules.")
	}
	index := map[string]*dependencyGroup{}
	packageFor := tf.RegistryPackage
	if m.view == providers {
		packageFor = tf.ProviderPackage
	}
	var missing []string
	for _, p := range page.projects {
		if !page.scope.includes(p.Root) {
			continue
		}
		if p.Problem != "" {
			page.issues = append(page.issues, m.projectName(p.Root)+" · "+p.Problem)
		}
		for _, call := range p.Calls {
			id := call.Source + "\x00" + call.Version
			g := index[id]
			if g == nil {
				g = &dependencyGroup{source: call.Source, version: call.Version, locked: call.Locked}
				index[id] = g
				if pkg := packageFor(call.Source); pkg != "" {
					if page.releases[pkg] == nil {
						page.releases[pkg] = &dependencyRelease{}
						missing = append(missing, pkg)
					}
					g.latest = page.releases[pkg]
				}
				label := call.Source
				if filepath.IsAbs(label) {
					if rel, err := filepath.Rel(m.snap.Catalog.Root, label); err == nil {
						label = rel
						if filepath.IsLocal(rel) {
							label = "./" + rel
						}
					}
				}
				page.rows = append(page.rows, row{id: id, kind: m.view, name: label, dependency: g})
			}
			n := len(g.uses)
			if n == 0 || g.uses[n-1].project != p {
				g.uses = append(g.uses, dependencyUse{project: p, locked: call.Locked})
				if call.Locked != g.locked {
					g.locked = "mixed"
				}
			}
			last := &g.uses[len(g.uses)-1]
			address := dependencyName(m.view) + "." + call.Name
			if call.Parent == "" {
				g.explicit = true
				last.calls = append(last.calls, address)
			} else {
				g.implicit = true
				last.nested = append(last.nested, call.Parent+"."+address)
			}
			if call.Installed != "" && !slices.Contains(last.installed, call.Installed) {
				last.installed = append(last.installed, call.Installed)
			}
		}
	}
	for i, r := range page.rows {
		parts := []string{r.name, r.dependency.source, r.dependency.version, r.dependency.locked, r.dependency.kind()}
		for _, use := range r.dependency.uses {
			parts = append(parts, use.project.Root, use.locked)
			parts = append(parts, use.calls...)
			parts = append(parts, use.nested...)
			parts = append(parts, use.installed...)
		}
		page.rows[i].details = strings.ToLower(strings.Join(parts, " "))
	}
	page.sortRows()
	if len(missing) > 0 {
		m.lookupVersions(page.ctx, missing, func(pkg, version string, err error) {
			if m.dependencies != page {
				return
			}
			release := page.releases[pkg]
			release.version = version
			if err != nil {
				release.problem = err.Error()
			}
			if page.column == 'L' {
				page.sortRows()
			}
		})
	}
}

// Use the first numeric bound as a sort key without rewriting the declaration.
func dependencyVersionKey(version string) string {
	first, _, _ := strings.Cut(version, ",")
	if op, bound, ok := strings.Cut(first, " "); ok && strings.ContainsAny(op, "<>=!~") {
		first = bound
	}
	return "v" + strings.TrimPrefix(first, "v")
}

func (page *dependencyPage) sortRows() {
	slices.SortFunc(page.rows, func(a, b row) int {
		x, y := a.dependency, b.dependency
		var order int
		switch page.column {
		case 'T':
			order = cmp.Compare(x.kind(), y.kind())
		case 'V':
			order = cmp.Or(semver.Compare(dependencyVersionKey(x.version), dependencyVersionKey(y.version)), cmp.Compare(x.version, y.version))
		case 'K', 'L':
			vx, vy := x.latest.label(), y.latest.label()
			if page.column == 'K' {
				vx, vy = x.locked, y.locked
			}
			validX, validY := semver.IsValid("v"+vx), semver.IsValid("v"+vy)
			if validX != validY {
				if validX {
					return -1
				}
				return 1
			}
			order = semver.Compare("v"+vx, "v"+vy)
		case 'P':
			order = cmp.Compare(len(x.uses), len(y.uses))
		case 'W':
			xCount, _ := x.counts()
			yCount, _ := y.counts()
			order = cmp.Compare(xCount, yCount)
		}
		order = cmp.Or(order, cmp.Compare(a.name, b.name), cmp.Compare(x.version, y.version))
		if page.descending {
			return -order
		}
		return order
	})
}

func (g *dependencyGroup) matches(needle string) bool {
	if g.latest != nil && strings.Contains(strings.ToLower(g.latest.version), needle) {
		return true
	}
	for _, use := range g.uses {
		for _, name := range use.project.Workspaces {
			if strings.Contains(strings.ToLower(name), needle) {
				return true
			}
		}
	}
	return false
}

func (m *model) dependencyRows() []row {
	page := m.dependencies
	rows := page.rows
	if page.choosing {
		rows = []row{{kind: m.view, id: "all", name: "All projects", status: "All", details: m.snap.Catalog.Root}}
		problems := map[string]string{}
		for _, p := range page.projects {
			if p.Problem != "" {
				problems[p.Root] = p.Problem
			}
		}
		folders := map[string]bool{}
		var dirs, projects []row
		for _, p := range m.snap.Catalog.Projects {
			p.Problem = problems[p.Path]
			projects = append(projects, row{kind: m.view, id: "project:" + p.Path, name: m.projectName(p.Path), status: "Project", details: p.Path, project: p})
			rel, err := filepath.Rel(m.snap.Catalog.Root, p.Path)
			if err != nil || !filepath.IsLocal(rel) {
				continue
			}
			for dir := filepath.Dir(rel); dir != "." && !folders[dir]; dir = filepath.Dir(dir) {
				folders[dir] = true
				dirs = append(dirs, row{kind: m.view, id: "dir:" + dir, name: dir + "/", status: "Directory", details: filepath.Join(m.snap.Catalog.Root, dir)})
			}
		}
		slices.SortFunc(dirs, func(a, b row) int { return cmp.Compare(a.details, b.details) })
		rows = append(append(rows, dirs...), projects...)
	}
	if m.filter == "" {
		return rows
	}
	needle := strings.ToLower(m.filter)
	var matches []row
	for _, r := range rows {
		text := r.details
		if page.choosing {
			text = strings.ToLower(r.name + " " + r.status + " " + r.details)
		}
		if strings.Contains(text, needle) || r.dependency != nil && r.dependency.matches(needle) {
			matches = append(matches, r)
		}
	}
	return matches
}

// Resolve the command preview and Enter against the same project. A
// directory can lead back to a previous project only within its scope.
func (m *model) dependencyWorkspaceProject() (row, bool) {
	scope := m.dependencies.scope
	if m.dependencies.choosing {
		r, ok := m.current(false)
		if !ok {
			return row{}, false
		}
		scope = dependencyScope{r.status, r.details}
	}
	root := m.root
	if scope.kind == "Project" {
		root = scope.path
	}
	p, ok := m.snap.Project(root)
	if !ok || !scope.includes(root) {
		return row{}, false
	}
	return m.projectRow(p), true
}

func (m *model) missingDependencyScope() bool {
	scope := m.dependencies.scope
	if scope.kind != "Project" && scope.kind != "Directory" {
		return false
	}
	for _, p := range m.snap.Catalog.Projects {
		if scope.includes(p.Path) {
			return false
		}
	}
	return true
}

func (m *model) dependencyScopeName() string {
	scope := m.dependencies.scope
	if scope.kind == "Project" {
		if m.missingDependencyScope() {
			rel, _ := filepath.Rel(m.snap.Catalog.Root, scope.path)
			return rel
		}
		return m.projectName(scope.path)
	}
	if scope.kind == "Directory" {
		rel, _ := filepath.Rel(m.snap.Catalog.Root, scope.path)
		return rel + "/"
	}
	return "All projects"
}

func (m *model) dependencyKey(ch rune) bool {
	page := m.dependencies
	column := sortKey(m.view, ch)
	key, other := m.otherDependency()
	switch {
	case !page.choosing && ch == key:
		m.switchToScope(other, page.scope)
		return true
	case ch == '!' && len(page.issues) > 0:
		message := strings.Join(page.issues, "\n\n")
		if !page.directOnly {
			message += "\n\nCheck the source and installation. Use " + m.keybindings[projects].Label("i") + " in Projects to install missing packages in .terraform, then Ctrl+R to rescan."
		}
		m.message("Incomplete "+dependencyName(m.view)+" scan", message)
		return true
	case ch == 's' && !page.choosing:
		page.choosing = true
		page.savedID, page.savedFilter = m.cursor[m.view], m.filter
		m.cursor[m.view], m.filter = "", ""
		for _, r := range m.dependencyRows() {
			if r.status == page.scope.kind && r.details == page.scope.path {
				m.cursor[m.view] = r.id
				break
			}
		}
		m.scroll = 0
		return true
	case !page.choosing && column != 0:
		page.descending = page.column == column && !page.descending
		page.column = column
		page.sortRows()
		return true
	}
	return false
}

func (m *model) dependencyWorkspaces(refresh bool) {
	page := m.dependencies
	r, ok := m.current(false)
	if !ok || r.dependency == nil {
		return
	}
	for _, use := range r.dependency.uses {
		p := use.project
		if p.loading || p.Listed && !refresh {
			continue
		}
		p.loading = true
		m.send(d.Request{Op: d.ModuleWorkspaces, Root: p.Root}, func(out d.Response, err error) {
			if m.dependencies != page {
				return
			}
			p.loading, p.err = false, ""
			p.Listed = err == nil
			p.Workspaces = out.Names
			if err != nil {
				p.err = err.Error()
			}
			if page.column == 'W' {
				page.sortRows()
			}
		})
	}
}

func (g *dependencyGroup) counts() (n int, partial bool) {
	for _, use := range g.uses {
		n += len(use.project.Workspaces)
		partial = partial || !use.project.Listed
	}
	return
}

func (g *dependencyGroup) count() string {
	n, partial := g.counts()
	if !partial {
		return strconv.Itoa(n)
	}
	if n == 0 {
		return "?"
	}
	return "≥" + strconv.Itoa(n)
}

func dependencySortKey(title string) rune {
	switch title {
	case "PROVIDER":
		return 'N'
	case "LOCKED":
		return 'K'
	}
	return rune(title[0])
}

func (m *model) dependencyColumns(w int) []column {
	if m.dependencies.choosing {
		return []column{
			{"SCOPE", w - 17, func(r row) string { return tail(r.name, w-18) }},
			{"KIND", 13, func(r row) string {
				if r.project.Problem != "" {
					return "! " + r.status
				}
				return r.status
			}},
		}
	}
	version, latest, longest, locked := 10, 10, 0, 0
	kw := 10
	if m.view == providers && (w >= 62 || m.dependencies.column == 'K') {
		locked = 10
	}
	for _, r := range m.dependencies.rows {
		version = max(version, width(r.dependency.version)+2)
		latest = max(latest, width(r.dependency.latest.label())+2)
		if locked > 0 {
			locked = max(locked, width(r.dependency.locked)+2)
		}
		longest = max(longest, width(r.name)+1)
		if r.dependency.explicit && r.dependency.implicit && w >= 84 {
			kw = 19
		}
	}
	version = min(version, max(10, w/5))
	latest = min(latest, max(10, w/6))
	locked = min(locked, max(10, w/6))
	if w < 56 {
		kw = 6
	}
	if w < 46 {
		version, latest = 9, 8
		if m.dependencies.column == 'W' || m.dependencies.column == 'P' {
			latest = 0
		}
	}
	if locked > 0 && w < 62 {
		version = 0
	}
	// Fit the counts in the space left after versions. Keep the selected
	// sort visible even when the other count would obscure the name.
	room := w - 4 - kw - version - locked - latest
	proj, pw, ws, ww := "PROJECTS", 11, "WORKSPACES", 13
	if w < 76 || longest+pw+ww > room {
		proj, pw, ws, ww = "PROJ", 7, "WS", 6
	}
	if room < 27 {
		pw = 0
		if m.dependencies.column == 'P' {
			pw, ww = 6, 0
		} else if room < 20 && m.dependencies.column != 'W' {
			ww = 0
		}
	}
	remaining := room - pw - ww
	name := func(r row) string {
		if r.kind == providers {
			// Keep the provider type intact when shortening its namespace.
			if i := strings.LastIndexByte(r.name, '/'); i >= 0 {
				if n := remaining - 1 - width(r.name[i:]); n > 0 {
					return clip(r.name[:i], n) + r.name[i:]
				}
			}
		}
		return tail(r.name, remaining-1)
	}
	cols := []column{{strings.ToUpper(dependencyName(m.view)), remaining, name}}
	cols = append(cols, column{"TYPE", kw, func(r row) string {
		g := r.dependency
		if kw < 19 && g.explicit && g.implicit {
			return "E+I"
		}
		if kw < 10 {
			return g.kind()[:1]
		}
		return g.kind()
	}})
	if version > 0 {
		cols = append(cols, column{"VERSION", version, func(r row) string { return r.dependency.version }})
	}
	if locked > 0 {
		cols = append(cols, column{"LOCKED", locked, func(r row) string { return cmp.Or(r.dependency.locked, "—") }})
	}
	if latest > 0 {
		cols = append(cols, column{"LATEST", latest, func(r row) string { return r.dependency.latest.label() }})
	}
	if pw > 0 {
		cols = append(cols, column{proj, pw, func(r row) string { return strconv.Itoa(len(r.dependency.uses)) }})
	}
	if ww > 0 {
		cols = append(cols, column{ws, ww, func(r row) string { return r.dependency.count() }})
	}
	return cols
}

func (m *model) dependencyDetails(r row, w int) (string, []string) {
	g := r.dependency
	if g == nil {
		if r.project.Problem != "" {
			return "Incomplete scan", wrapText(r.details+"\n"+r.project.Problem+" · Ctrl+R to rescan", w, true)
		}
		return r.status, wrapText(r.details, w, true)
	}
	n, partial := g.counts()
	total := countLabel(n, "workspace")
	if partial {
		total = g.count() + " workspaces"
	}
	title := fmt.Sprintf("Consumers  /  %s · %s", countLabel(len(g.uses), "project"), total)
	if width(title) > w-2 {
		title = fmt.Sprintf("Consumers · %d proj · %s ws", len(g.uses), g.count())
	}
	lines := []string{r.name + "  ·  " + g.version + "  ·  " + g.kind()}
	if g.locked == "mixed" {
		lines[0] += "  ·  Locks vary by project"
	} else if g.locked != "" {
		lines[0] += "  ·  Locked " + g.locked
	}
	if g.latest != nil {
		if g.latest.problem != "" {
			lines = append(lines, "Latest unavailable · "+g.latest.problem+" · Ctrl+R to retry")
		} else {
			lines[0] += "  ·  Latest " + g.latest.label()
		}
	}
	if r.name != g.source && m.focus == preview {
		lines = append(lines, g.source)
	}
	lines = wrapText(strings.Join(lines, "\n"), w, true)
	owner := ""
	projectWidth := 0
	for _, use := range g.uses {
		projectWidth = max(projectWidth, width(m.projectName(use.project.Root)))
	}
	projectWidth = min(projectWidth, w/2)
	for _, use := range g.uses {
		p := use.project
		label := m.projectName(p.Root)
		names := strings.Join(p.Workspaces, ", ")
		count := strconv.Itoa(len(p.Workspaces))
		switch {
		case p.loading:
			count, names = "…", "Listing workspaces…"
		case p.err != "":
			count, names = "!", p.err+" · Ctrl+L to retry"
		case !p.Listed:
			count, names = "?", "Enter to list workspaces"
		case names == "":
			names = "No workspaces"
		}
		if m.scroll >= len(lines) {
			owner = label
		}
		room := w - projectWidth - 7
		if width(label) > projectWidth || room < 22 || slices.ContainsFunc(p.Workspaces, func(name string) bool { return width(name) > room }) {
			lines = append(lines, wrapText(label+" · "+count, w, true)...)
			lines = append(lines, wrapText(names, w, true)...)
		} else {
			prefix := fmt.Sprintf("%s%s  %3s  ", label, strings.Repeat(" ", projectWidth-width(label)), count)
			for _, line := range wrapText(names, room, true) {
				lines = append(lines, prefix+line)
				prefix = strings.Repeat(" ", w-room)
			}
		}
		if m.focus == preview {
			var paths []string
			if len(use.calls) > 0 {
				paths = append(paths, "  EXPLICIT  "+strings.Join(use.calls, ", "))
			}
			for _, path := range use.nested {
				paths = append(paths, "  IMPLICIT  "+path)
			}
			if len(use.installed) > 0 {
				paths = append(paths, "  Last init "+strings.Join(use.installed, ", "))
			}
			if r.kind == providers && g.latest != nil {
				paths = append(paths, "  Locked "+cmp.Or(use.locked, "—"))
			}
			lines = append(lines, wrapText(strings.Join(paths, "\n"), w, true)...)
		} else if g.locked == "mixed" {
			lines = append(lines, "  Locked "+cmp.Or(use.locked, "—"))
		}
	}
	if m.focus == preview && m.scroll > 0 {
		if owner != "" {
			owner = " · " + tail(owner, (w-5)/3)
		}
		title = tail(r.name+" "+g.version, w-2-width(owner)) + owner
	}
	return title, lines
}

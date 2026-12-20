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

type moduleScope struct{ kind, path string }

func (s moduleScope) includes(root string) bool {
	switch s.kind {
	case "Project":
		return root == s.path
	case "Directory":
		rel, err := filepath.Rel(s.path, root)
		return err == nil && filepath.IsLocal(rel)
	}
	return true
}

type moduleProject struct {
	core.ModuleProject
	loading bool
	err     string
}

type moduleUse struct {
	project   *moduleProject
	calls     []string
	installed []string
}

type moduleRelease struct{ version, problem string }

func (release *moduleRelease) label() string {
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

type moduleGroup struct {
	latest          *moduleRelease
	source, version string
	uses            []moduleUse
}

type modulePage struct {
	ctx                        context.Context
	cancel                     context.CancelFunc
	releases                   map[string]*moduleRelease
	projects                   []*moduleProject
	scope                      moduleScope
	back, savedFilter, savedID string
	loading, choosing          bool
	column                     rune
	descending                 bool
	rows                       []row
	issues                     []string
	err                        string
}

func (m *model) closeModules() {
	if m.modules != nil {
		m.modules.cancel()
		m.modules = nil
	}
}

func (m *model) loadModules(scope moduleScope, back string) {
	ctx, cancel := context.WithCancel(context.Background())
	page := &modulePage{scope: scope, back: back, ctx: ctx, cancel: cancel, releases: map[string]*moduleRelease{}}
	if old := m.modules; old != nil {
		page.column, page.descending = old.column, old.descending
		m.closeModules()
	}
	m.modules = page
	if len(m.snap.Catalog.Projects) == 0 {
		return
	}
	page.loading = true
	m.send(d.Request{Op: d.Modules}, func(out d.Response, err error) {
		if m.modules != page {
			return
		}
		page.loading = false
		if err != nil {
			page.err = err.Error()
			return
		}
		for _, p := range out.Modules {
			if targets, ok := m.snap.Workspaces[p.Root]; ok && !p.Listed {
				p.Listed = true
				for _, t := range targets {
					p.Workspaces = append(p.Workspaces, t.WorkspaceLabel())
				}
			}
			page.projects = append(page.projects, &moduleProject{ModuleProject: p})
		}
		m.groupModules()
	})
}

// A project can call the same source several times. Count its workspace
// list once and preserve all of its call names in the expanded detail.
func (m *model) groupModules() {
	page := m.modules
	page.rows = nil
	page.issues = nil
	index := map[string]*moduleGroup{}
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
				g = &moduleGroup{source: call.Source, version: call.Version}
				index[id] = g
				if pkg := tf.RegistryPackage(call.Source); pkg != "" {
					if page.releases[pkg] == nil {
						page.releases[pkg] = &moduleRelease{}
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
				page.rows = append(page.rows, row{id: id, kind: modules, name: label, module: g})
			}
			n := len(g.uses)
			if n == 0 || g.uses[n-1].project != p {
				g.uses = append(g.uses, moduleUse{project: p})
			}
			last := &g.uses[len(g.uses)-1]
			last.calls = append(last.calls, "module."+call.Name)
			if call.Installed != "" && !slices.Contains(last.installed, call.Installed) {
				last.installed = append(last.installed, call.Installed)
			}
		}
	}
	for i, r := range page.rows {
		parts := []string{r.name, r.module.source, r.module.version}
		for _, use := range r.module.uses {
			parts = append(parts, use.project.Root)
			parts = append(parts, use.calls...)
			parts = append(parts, use.installed...)
		}
		page.rows[i].details = strings.ToLower(strings.Join(parts, " "))
	}
	page.sortRows()
	if len(missing) > 0 {
		m.lookupVersions(page.ctx, missing, func(pkg, version string, err error) {
			if m.modules != page {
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
func moduleVersionKey(version string) string {
	first, _, _ := strings.Cut(version, ",")
	if op, bound, ok := strings.Cut(first, " "); ok && strings.ContainsAny(op, "<>=!~") {
		first = bound
	}
	return "v" + strings.TrimPrefix(first, "v")
}

func (page *modulePage) sortRows() {
	slices.SortFunc(page.rows, func(a, b row) int {
		x, y := a.module, b.module
		var order int
		switch page.column {
		case 'V':
			order = cmp.Or(semver.Compare(moduleVersionKey(x.version), moduleVersionKey(y.version)), cmp.Compare(x.version, y.version))
		case 'L':
			vx, vy := x.latest.label(), y.latest.label()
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

func (g *moduleGroup) matches(needle string) bool {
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

func (m *model) moduleRows() []row {
	page := m.modules
	rows := page.rows
	if page.choosing {
		rows = []row{{kind: modules, id: "all", name: "All projects", status: "All", details: m.snap.Catalog.Root}}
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
			projects = append(projects, row{kind: modules, id: "project:" + p.Path, name: m.projectName(p.Path), status: "Project", details: p.Path, project: p})
			rel, err := filepath.Rel(m.snap.Catalog.Root, p.Path)
			if err != nil || !filepath.IsLocal(rel) {
				continue
			}
			for dir := filepath.Dir(rel); dir != "." && !folders[dir]; dir = filepath.Dir(dir) {
				folders[dir] = true
				dirs = append(dirs, row{kind: modules, id: "dir:" + dir, name: dir + "/", status: "Directory", details: filepath.Join(m.snap.Catalog.Root, dir)})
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
		if strings.Contains(text, needle) || r.module != nil && r.module.matches(needle) {
			matches = append(matches, r)
		}
	}
	return matches
}

// Resolve the command preview and Enter against the same project. A
// directory can lead back to a previous project only within its scope.
func (m *model) moduleWorkspaceProject() (row, bool) {
	scope := m.modules.scope
	if m.modules.choosing {
		r, ok := m.current(false)
		if !ok {
			return row{}, false
		}
		scope = moduleScope{r.status, r.details}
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

func (m *model) missingModuleScope() bool {
	scope := m.modules.scope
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

func (m *model) moduleScopeName() string {
	scope := m.modules.scope
	if scope.kind == "Project" {
		if m.missingModuleScope() {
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

func (m *model) moduleKey(ch rune) bool {
	page := m.modules
	switch {
	case ch == '!' && len(page.issues) > 0:
		m.message("Incomplete module scan", strings.Join(page.issues, "\n\n")+"\n\nCheck declarations and press Ctrl+R to rescan.")
		return true
	case ch == 's' && !page.choosing:
		page.choosing = true
		page.savedID, page.savedFilter = m.cursor[modules], m.filter
		m.cursor[modules], m.filter = "", ""
		for _, r := range m.moduleRows() {
			if r.status == page.scope.kind && r.details == page.scope.path {
				m.cursor[modules] = r.id
				break
			}
		}
		m.scroll = 0
		return true
	case !page.choosing && strings.ContainsRune("MDVLPW", ch):
		if ch == 'D' {
			ch = 'V'
		}
		page.descending = page.column == ch && !page.descending
		page.column = ch
		page.sortRows()
		return true
	}
	return false
}

func (m *model) moduleWorkspaces(refresh bool) {
	page := m.modules
	r, ok := m.current(false)
	if !ok || r.module == nil {
		return
	}
	for _, use := range r.module.uses {
		p := use.project
		if p.loading || p.Listed && !refresh {
			continue
		}
		p.loading = true
		m.send(d.Request{Op: d.ModuleWorkspaces, Root: p.Root}, func(out d.Response, err error) {
			if m.modules != page {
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

func (g *moduleGroup) counts() (n int, partial bool) {
	for _, use := range g.uses {
		n += len(use.project.Workspaces)
		partial = partial || !use.project.Listed
	}
	return
}

func (g *moduleGroup) count() string {
	n, partial := g.counts()
	if !partial {
		return strconv.Itoa(n)
	}
	if n == 0 {
		return "?"
	}
	return "≥" + strconv.Itoa(n)
}

func (m *model) moduleColumns(w int) []column {
	if m.modules.choosing {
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
	version, latest, longest := 10, 10, 0
	for _, r := range m.modules.rows {
		version = max(version, width(r.module.version)+2)
		latest = max(latest, width(r.module.latest.label())+2)
		longest = max(longest, width(r.name)+1)
	}
	version = min(version, max(10, w/5))
	latest = min(latest, max(10, w/6))
	proj, pw, ws, ww := "PROJECTS", 11, "WORKSPACES", 13
	if w < 76 || longest+version+latest+pw+ww+4 > w {
		proj, pw, ws, ww = "PROJ", 7, "WS", 6
	}
	if w < 56 {
		pw = 0
	}
	if w < 56 && m.modules.column == 'P' {
		pw, ww = 6, 0
	}
	if w < 44 {
		if m.modules.column == 'W' || m.modules.column == 'P' {
			version, latest = 9, 8
		} else {
			ww = 0
		}
	}
	remaining := w - 4 - version - latest - pw - ww
	cols := []column{
		{"MODULE", remaining, func(r row) string { return tail(r.name, remaining-1) }},
		{"VERSION", version, func(r row) string { return r.module.version }},
		{"LATEST", latest, func(r row) string { return r.module.latest.label() }},
	}
	if pw > 0 {
		cols = append(cols, column{proj, pw, func(r row) string { return strconv.Itoa(len(r.module.uses)) }})
	}
	if ww > 0 {
		cols = append(cols, column{ws, ww, func(r row) string { return r.module.count() }})
	}
	return cols
}

func (m *model) moduleDetails(r row, w int) (string, []string) {
	g := r.module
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
	lines := []string{r.name + "  ·  " + g.version}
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
			calls := strings.Join(use.calls, ", ")
			if len(use.installed) > 0 {
				calls += "  ·  Last init " + strings.Join(use.installed, ", ")
			}
			lines = append(lines, wrapText("  "+calls, w, true)...)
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

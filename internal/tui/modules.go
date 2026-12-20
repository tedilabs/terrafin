package tui

import (
	"cmp"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/tedilabs/terrafin/internal/core"
	d "github.com/tedilabs/terrafin/internal/daemon"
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

type moduleGroup struct {
	source, version string
	uses            []moduleUse
}

type modulePage struct {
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

func (m *model) loadModules(scope moduleScope, back string) {
	page := &modulePage{scope: scope, back: back}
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
}

func (page *modulePage) sortRows() {
	slices.SortFunc(page.rows, func(a, b row) int {
		x, y := a.module, b.module
		var order int
		switch page.column {
		case 'D':
			order = cmp.Compare(x.version, y.version)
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
		if strings.Contains(text, needle) {
			matches = append(matches, r)
		}
	}
	return matches
}

func (m *model) moduleScopeName() string {
	scope := m.modules.scope
	if scope.kind == "Project" {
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
	case !page.choosing && strings.ContainsRune("MDPW", ch):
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
	declared, longest := 10, 0
	for _, r := range m.modules.rows {
		declared = max(declared, width(r.module.version)+2)
		longest = max(longest, width(r.name)+1)
	}
	declared = min(declared, max(10, w/4))
	proj, pw, ws, ww := "PROJECTS", 11, "WORKSPACES", 13
	if w < 68 || longest+declared+pw+ww+4 > w {
		proj, pw, ws, ww = "PROJ", 7, "WS", 6
	}
	if w < 49 {
		pw = 0
	}
	remaining := w - 4 - declared - pw - ww
	cols := []column{
		{"MODULE", remaining, func(r row) string { return tail(r.name, remaining-1) }},
		{"DECLARED", declared, func(r row) string { return r.module.version }},
	}
	if pw > 0 {
		cols = append(cols, column{proj, pw, func(r row) string { return strconv.Itoa(len(r.module.uses)) }})
	}
	return append(cols, column{ws, ww, func(r row) string { return r.module.count() }})
}

func (m *model) moduleDetails(r row, w int) (string, string) {
	g := r.module
	if g == nil {
		if r.project.Problem != "" {
			return "Incomplete scan", r.details + "\n" + r.project.Problem + " · Ctrl+R to rescan"
		}
		return r.status, r.details
	}
	n, partial := g.counts()
	total := countLabel(n, "workspace")
	if partial {
		total = g.count() + " workspaces"
	}
	title := fmt.Sprintf("Consumers  /  %s · %s", countLabel(len(g.uses), "project"), total)
	lines := []string{r.name + "  ·  " + g.version}
	if r.name != g.source && m.focus == preview {
		lines = append(lines, g.source)
	}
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
			count, names = "!", p.err+" · Ctrl+W to retry"
		case !p.Listed:
			count, names = "?", "Enter to list workspaces"
		case names == "":
			names = "No workspaces"
		}
		if width(label) > projectWidth {
			lines = append(lines, label)
			label = ""
		}
		prefix := label + strings.Repeat(" ", projectWidth-width(label)) + fmt.Sprintf("  %3s  ", count)
		indent := strings.Repeat(" ", width(prefix))
		lines = append(lines, prefix+strings.Join(wrapText(names, w-width(prefix), true), "\n"+indent))
		if m.focus == preview {
			calls := strings.Join(use.calls, ", ")
			if len(use.installed) > 0 {
				calls += "  ·  Last init " + strings.Join(use.installed, ", ")
			}
			lines = append(lines, "  "+calls)
		}
	}
	return title, strings.Join(lines, "\n")
}

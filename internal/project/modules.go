package project

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/hashicorp/hcl/v2"
)

// Dependency identifies a direct module call or provider requirement.
// Last init (modules) and the lock file (providers) never change grouping.
type Dependency struct {
	Name, Source, Version string
	Installed, Locked     string
}

func ReadModules(root, dataDir string) ([]Dependency, error) {
	blocks, err := rootBlocks(root)
	if err != nil {
		return nil, err
	}
	// Override files replace individual attributes in filename order.
	// Merge before evaluating so an override can replace an expression.
	schema := &hcl.BodySchema{Attributes: []hcl.AttributeSchema{{Name: "source"}, {Name: "version"}}}
	decls := map[string]hcl.Attributes{}
	var names []string
	for _, override := range []bool{false, true} {
		for _, b := range blocks {
			if b.Type != "module" || overrideFile(b.TypeRange.Filename) != override {
				continue
			}
			name := b.Labels[0]
			current, found := decls[name]
			if !found {
				names = append(names, name)
			}
			body, _, diag := b.Body.PartialContent(schema)
			switch {
			case diag.HasErrors() || found != override:
				decls[name] = nil
			case !override:
				decls[name] = body.Attributes
			case current != nil:
				maps.Copy(current, body.Attributes)
			}
		}
	}
	var calls []Dependency
	var unresolved []string
	for _, name := range names {
		attrs, err := attributeValues(decls[name])
		if err != nil || attrs["source"] == "" {
			unresolved = append(unresolved, "module."+name)
			continue
		}
		source, version := moduleSource(root, attrs["source"], attrs["version"])
		calls = append(calls, Dependency{Name: name, Source: source, Version: version})
	}
	if len(calls) > 0 {
		lastInstall(calls, dataDir)
	}
	if len(unresolved) > 0 {
		return calls, fmt.Errorf("cannot read source or version statically for %s", strings.Join(unresolved, ", "))
	}
	return calls, nil
}

func overrideFile(file string) bool {
	base := strings.TrimSuffix(strings.TrimSuffix(filepath.Base(file), ".json"), ".tf")
	return base == "override" || strings.HasSuffix(base, "_override")
}

var scpSource = regexp.MustCompile(`^(?:git::)?[^@/:]+@([^@/:]+):(.+)$`)

// Preserve registry subdirectories and Git refs. Omit URL credentials,
// fragments and other query parameters before returning data to a terminal.
func moduleSource(root, raw, version string) (string, string) {
	if filepath.IsAbs(raw) {
		return filepath.Clean(raw), "local"
	}
	if strings.HasPrefix(raw, "./") || strings.HasPrefix(raw, "../") {
		return filepath.Join(root, raw), "local"
	}
	source, _, _ := strings.Cut(raw, "#")
	source, query, _ := strings.Cut(source, "?")
	source = strings.TrimPrefix(source, "registry.terraform.io/")
	source = scpSource.ReplaceAllString(source, "git::ssh://$1/$2")
	start := 0
	if n := strings.Index(source, "://"); n >= 0 {
		start = n + 3
	} else if n := strings.Index(source, "::"); n >= 0 {
		start = n + 2
	}
	authority, _, _ := strings.Cut(source[start:], "/")
	if n := strings.LastIndexByte(authority, '@'); n >= 0 {
		source = source[:start] + source[start+n+1:]
	}
	if version = strings.TrimSpace(version); version != "" {
		return source, normalizeVersion(version)
	}
	if strings.HasPrefix(source, "git::") || strings.HasPrefix(source, "hg::") || strings.HasPrefix(source, "github.com/") || strings.HasPrefix(source, "bitbucket.org/") || strings.HasSuffix(source, ".git") || strings.Contains(source, ".git//") {
		values, _ := url.ParseQuery(query)
		if ref := values.Get("ref"); ref != "" {
			return source, ref
		}
		return source, "HEAD"
	}
	if start != 0 {
		return source, "—"
	}
	return source, "any"
}

var versionOperator = regexp.MustCompile(`^(~>|!=|>=|<=|>|<)\s*`)
var installedVersion = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+([-+][0-9A-Za-z.+-]+)?$`)

func normalizeVersion(version string) string {
	parts := strings.Split(version, ",")
	for i, part := range parts {
		part = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(part), "="))
		parts[i] = versionOperator.ReplaceAllString(part, "$1 ")
	}
	return strings.Join(parts, ", ")
}

// A checkout may have no module manifest, a stale one, or one created by
// another CLI. Match both the call and its registry source. Never follow Dir.
func lastInstall(calls []Dependency, dataDir string) {
	file := filepath.Join(dataDir, "modules", "modules.json")
	info, err := os.Lstat(file)
	if err != nil || !info.Mode().IsRegular() {
		return
	}
	var manifest struct {
		Modules []struct{ Key, Source, Version string }
	}
	data, err := os.ReadFile(file)
	if err != nil || json.Unmarshal(data, &manifest) != nil {
		return
	}
	byName := make(map[string]*Dependency, len(calls))
	for i := range calls {
		byName[calls[i].Name] = &calls[i]
	}
	for _, m := range manifest.Modules {
		if c := byName[m.Key]; c != nil && c.Source == strings.TrimPrefix(m.Source, "registry.terraform.io/") && installedVersion.MatchString(m.Version) {
			c.Installed = m.Version
		}
	}
}

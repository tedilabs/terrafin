package project

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	version "github.com/hashicorp/go-version"
)

type installedModule struct{ Key, Source, Version, Dir string }

// Accept links that are already part of the root path (e.g. /var on
// macOS), but never follow a link introduced by a module or its cache.
func unlinkedDirectory(root, dir string) bool {
	actual, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return false
	}
	if actual == dir {
		return true
	}
	base, err := filepath.EvalSymlinks(root)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(root, dir)
	return err == nil && filepath.Join(base, rel) == actual
}

// Only use entries reached through the configuration. A copied or stale
// manifest can still contain unrelated packages and absolute paths.
func moduleManifest(root, dataDir string) map[string]installedModule {
	dir := filepath.Join(dataDir, "modules")
	file := filepath.Join(dir, "modules.json")
	if !unlinkedDirectory(root, dir) {
		return nil
	}
	info, err := os.Lstat(file)
	if err != nil || !info.Mode().IsRegular() {
		return nil
	}
	var manifest struct{ Modules []installedModule }
	data, err := os.ReadFile(file)
	if err != nil || json.Unmarshal(data, &manifest) != nil {
		return nil
	}
	entries := make(map[string]installedModule, len(manifest.Modules))
	for _, m := range manifest.Modules {
		if _, duplicate := entries[m.Key]; duplicate {
			m = installedModule{Key: m.Key}
		}
		entries[m.Key] = m
	}
	return entries
}

func (m installedModule) matches(call Dependency) bool {
	if m.Source == "" {
		return false
	}
	source, ref := moduleSource("", m.Source, "")
	if source != call.Source {
		return false
	}
	if vcsSource(source) || ref == "—" {
		return m.Version == "" && ref == call.Version
	}
	// Registry installations need a concrete selection, even for an
	// unconstrained call. Never infer one from the presence of a directory.
	if !installedVersion.MatchString(m.Version) {
		return false
	}
	v, err := version.NewVersion(m.Version)
	if err != nil {
		return false
	}
	if call.Version == "any" {
		return true
	}
	constraints, err := version.NewConstraint(call.Version)
	return err == nil && constraints.Check(v)
}

type moduleLocation struct {
	dir, key string
	// A relative call inside an installed package inherits its source
	// and version. Never use a checkout-specific cache path as its identity.
	packageDir, packageSource, version, installed string
}

func (m installedModule) location(root, dataDir string, call Dependency) (moduleLocation, error) {
	if m.Dir == "" {
		return moduleLocation{}, errors.New("missing installation path")
	}
	dir := filepath.Clean(m.Dir)
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(root, dir)
	}
	base := filepath.Join(dataDir, "modules", m.Key)
	// Ignore the scheme separator in sources like git::https://host/repo.
	start := 0
	if i := strings.Index(call.Source, "://"); i >= 0 {
		start = i + 3
	}
	pkg, subdir, _ := strings.Cut(call.Source[start:], "//")
	if subdir != "" && !filepath.IsLocal(subdir) || dir != filepath.Join(base, subdir) {
		return moduleLocation{}, errors.New("installation path does not match source")
	}
	return moduleLocation{dir: dir, key: m.Key, packageDir: base, packageSource: call.Source[:start] + pkg, version: call.Version, installed: m.Version}, nil
}

func (loc moduleLocation) local(key string, call *Dependency) (moduleLocation, error) {
	loc.key, loc.dir = key, call.Source
	if loc.packageDir == "" {
		return loc, nil
	}
	rel, err := filepath.Rel(loc.packageDir, loc.dir)
	if err != nil || !filepath.IsLocal(rel) {
		return moduleLocation{}, errors.New("relative call leaves installed package")
	}
	call.Source, call.Version, call.Installed = loc.packageSource, loc.version, loc.installed
	if rel != "." {
		call.Source += "//" + filepath.ToSlash(rel)
	}
	return loc, nil
}

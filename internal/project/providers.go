package project

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclparse"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"
)

const BuiltinTerraform = "terraform.io/builtin/terraform"

// ReadProviders reads only the root module. A lock can contain transitive
// dependencies or stale entries, so it never introduces a new consumer.
func ReadProviders(root string) ([]Dependency, error) {
	blocks, err := configBlocks(root, []hcl.BlockHeaderSchema{
		{Type: "terraform"}, {Type: "provider", LabelNames: []string{"name"}},
		{Type: "resource", LabelNames: []string{"type", "name"}},
		{Type: "data", LabelNames: []string{"type", "name"}},
		{Type: "ephemeral", LabelNames: []string{"type", "name"}},
		{Type: "action", LabelNames: []string{"type", "name"}},
	})
	if err != nil {
		return nil, err
	}
	// Apply overrides last. A required_providers override replaces just
	// the requirement for that local name, including its source.
	required := map[string]hcl.Expression{}
	refs := map[string]string{} // local name[.alias] to legacy version
	resources := map[[3]string]string{}
	var issues []error
	for _, override := range []bool{false, true} {
		for _, b := range blocks {
			if overrideFile(b.TypeRange.Filename) != override {
				continue
			}
			switch b.Type {
			case "terraform":
				body, _, d := b.Body.PartialContent(&hcl.BodySchema{Blocks: []hcl.BlockHeaderSchema{{Type: "required_providers"}}})
				if d.HasErrors() {
					issues = append(issues, errors.New("invalid required_providers block"))
					continue
				}
				for _, block := range body.Blocks {
					attrs, diag := block.Body.JustAttributes()
					if diag.HasErrors() {
						issues = append(issues, errors.New("invalid provider requirements"))
					}
					for name, attr := range attrs {
						if _, exists := required[name]; exists && !override {
							required[name] = nil
						} else {
							required[name] = attr.Expr
						}
						if _, exists := refs[name]; !exists {
							refs[name] = ""
						}
					}
				}
			case "provider":
				attrs, e := values(b.Body, "alias", "version")
				name := b.Labels[0]
				if e != nil || attrs["alias"] != "" && !hclsyntax.ValidIdentifier(attrs["alias"]) {
					issues = append(issues, fmt.Errorf("invalid provider configuration for %s", name))
					continue
				}
				if alias := attrs["alias"]; alias != "" {
					name += "." + alias
				}
				if !override || attrs["version"] != "" {
					refs[name] = attrs["version"]
				}
			default:
				id := [3]string{b.Type, b.Labels[0], b.Labels[1]}
				resources[id] = resourceProvider(b, resources[id])
				if resources[id] == "" {
					issues = append(issues, fmt.Errorf("cannot resolve provider for %s.%s", b.Labels[0], b.Labels[1]))
				}
			}
		}
	}
	for _, ref := range resources {
		if _, exists := refs[ref]; ref != "" && !exists {
			refs[ref] = ""
		}
	}
	if len(refs) == 0 {
		return nil, errors.Join(issues...)
	}
	locked, err := providerLocks(root)
	if err != nil {
		issues = append(issues, err)
	}
	var deps []Dependency
	for _, ref := range slices.Sorted(maps.Keys(refs)) {
		name, _, _ := strings.Cut(ref, ".")
		source, version := "", refs[ref]
		if version == "" {
			version = refs[name]
		}
		if expr, exists := required[name]; exists {
			req, ok := providerRequirement(expr)
			if !ok {
				issues = append(issues, fmt.Errorf("cannot read source or version for provider %s", name))
				continue
			}
			source = req["source"]
			if req["version"] != "" {
				version = req["version"]
			}
		}
		if source == "" {
			source = "hashicorp/" + name
			if name == "terraform" {
				source = BuiltinTerraform
			}
		}
		source = ProviderSource(source)
		if source == "" {
			issues = append(issues, fmt.Errorf("invalid source for provider %s", name))
			continue
		}
		switch {
		case source == BuiltinTerraform:
			version = "built-in"
		case version == "":
			version = "any"
		default:
			version = normalizeVersion(version)
		}
		deps = append(deps, Dependency{Name: ref, Source: source, Version: version, Locked: locked[source]})
	}
	return deps, errors.Join(issues...)
}

// Read the individual expressions. configuration_aliases may legitimately
// contain traversals that prevent evaluation of the whole object.
func providerRequirement(expr hcl.Expression) (map[string]string, bool) {
	if expr == nil {
		return nil, false
	}
	items, diags := hcl.ExprMap(expr)
	if diags.HasErrors() {
		// Before Terraform 0.13, the value was a version string.
		version := providerString(expr)
		return map[string]string{"version": version}, version != ""
	}
	attrs := map[string]string{}
	for _, item := range items {
		name := providerString(item.Key)
		if name == "configuration_aliases" {
			continue
		}
		value := providerString(item.Value)
		if name != "source" && name != "version" || attrs[name] != "" || value == "" {
			return nil, false
		}
		attrs[name] = value
	}
	return attrs, true
}

func providerString(expr hcl.Expression) string {
	v, d := expr.Value(nil)
	if d.HasErrors() || !v.IsKnown() || v.IsNull() || v.Type() != cty.String {
		return ""
	}
	return v.AsString()
}

func resourceProvider(b *hcl.Block, previous string) string {
	body, _, d := b.Body.PartialContent(&hcl.BodySchema{Attributes: []hcl.AttributeSchema{{Name: "provider"}}})
	if d.HasErrors() {
		return ""
	}
	if attr := body.Attributes["provider"]; attr != nil {
		t, d := hcl.AbsTraversalForExpr(attr.Expr)
		if d.HasErrors() || len(t) == 0 {
			return ""
		}
		if len(t) == 1 {
			return t.RootName()
		}
		if alias, ok := t[1].(hcl.TraverseAttr); ok && len(t) == 2 {
			return t.RootName() + "." + alias.Name
		}
		return ""
	}
	if previous != "" {
		return previous
	}
	name, _, _ := strings.Cut(b.Labels[0], "_")
	return name
}

var providerAddress = regexp.MustCompile(`^(?:[a-z0-9][a-z0-9.-]*\.[a-z0-9-]+(?::[0-9]+)?/)?[a-z0-9][a-z0-9-]*/[a-z0-9][a-z0-9-]*$`)

// ProviderSource canonicalizes a provider address for grouping and registry lookup.
func ProviderSource(raw string) string {
	source := strings.ToLower(raw)
	if !providerAddress.MatchString(source) {
		return ""
	}
	return strings.TrimPrefix(source, "registry.terraform.io/")
}

func providerLocks(root string) (map[string]string, error) {
	path := filepath.Join(root, ".terraform.lock.hcl")
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	invalid := errors.New("cannot read provider versions from .terraform.lock.hcl")
	if err != nil || !info.Mode().IsRegular() {
		return nil, invalid
	}
	file, d := hclparse.NewParser().ParseHCLFile(path)
	if d.HasErrors() {
		return nil, invalid
	}
	body, d := file.Body.Content(&hcl.BodySchema{Blocks: []hcl.BlockHeaderSchema{{Type: "provider", LabelNames: []string{"address"}}}})
	if d.HasErrors() {
		return nil, invalid
	}
	locked := map[string]string{}
	for _, b := range body.Blocks {
		source := ProviderSource(b.Labels[0])
		attrs, err := values(b.Body, "version")
		if err != nil || source == "" || locked[source] != "" || !installedVersion.MatchString(attrs["version"]) {
			return nil, invalid
		}
		locked[source] = attrs["version"]
	}
	return locked, nil
}

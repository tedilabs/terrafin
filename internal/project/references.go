package project

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclparse"
	"github.com/zclconf/go-cty/cty"
)

// StateReference is used only for local matching. Never serialize resolved
// inputs or backend arguments to the terminal. An empty Kind means unknown.
type StateReference struct {
	Address, Workspace string
	Config             Config
}

type readerModule struct {
	address, dir string
	blocks       hcl.Blocks
	providers    map[string]string
}

type readerInputs struct {
	vars  map[string]cty.Value
	hosts map[string]string
}

// ReadReferences shares the module walk with the inventory. Parse each root
// once for the loaded workspaces, then evaluate each call in its own scope.
func ReadReferences(ctx context.Context, root, dataDir string, workspaces map[string]string, env []string) (map[string][]StateReference, error) {
	var modules []readerModule
	needed := map[string]bool{}
	_, err := (DependencyQuery{Nested: true}).read(ctx, root, dataDir, func(parent, dir string, blocks hcl.Blocks) {
		m := readerModule{parent, dir, blocks, map[string]string{}}
		for _, b := range blocks {
			if stateData(b) {
				for path := parent; !needed[path]; {
					needed[path] = true
					end := strings.LastIndex(path, ".module.")
					path = path[:max(0, end)]
				}
				providers, _ := providerDeclarations(blocks)
				for _, p := range providers {
					m.providers[p.Name] = p.Source
				}
				break
			}
		}
		modules = append(modules, m)
	})
	if len(needed) == 0 || ctx.Err() != nil {
		return nil, err
	}
	modules = slices.DeleteFunc(modules, func(m readerModule) bool { return !needed[m.address] })
	result := map[string][]StateReference{}
	base := map[string]cty.Value{}
	var host string
	for _, line := range env {
		name, value, _ := strings.Cut(line, "=")
		if name == "TFE_HOSTNAME" {
			host = value
		}
		if key, ok := strings.CutPrefix(name, "TF_VAR_"); ok {
			base[key] = cty.StringVal(value)
		}
	}
	files, e := os.ReadDir(root)
	if e != nil {
		return nil, e
	}
	// terraform.tfvars, then its JSON variant, then automatic files in name order.
	names := []string{"terraform.tfvars", "terraform.tfvars.json"}
	for _, f := range files {
		if strings.HasSuffix(f.Name(), ".auto.tfvars") || strings.HasSuffix(f.Name(), ".auto.tfvars.json") {
			names = append(names, f.Name())
		}
	}
	for _, name := range names {
		if e := readVariables(root, name, base); e != nil {
			return nil, e
		}
	}
	for ws, file := range workspaces {
		if !ValidName(ws) || file != "" && file != ws+".tfvars" {
			return nil, errors.New("invalid workspace input file")
		}
		inputs := map[string]readerInputs{"": {vars: maps.Clone(base), hosts: map[string]string{"tfe": host}}}
		if file != "" {
			if e := readVariables(root, file, inputs[""].vars); e != nil {
				err = errors.Join(err, e)
				continue
			}
		}
		for _, m := range modules {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			result[ws] = append(result[ws], m.references(root, ws, host, inputs)...)
		}
	}
	return result, err
}

func stateData(b *hcl.Block) bool {
	return b.Type == "data" && (b.Labels[0] == "terraform_remote_state" || b.Labels[0] == "tfe_outputs")
}

func readVariables(root, name string, vars map[string]cty.Value) error {
	file := filepath.Join(root, name)
	info, err := os.Lstat(file)
	if os.IsNotExist(err) && (name == "terraform.tfvars" || name == "terraform.tfvars.json") {
		return nil
	}
	invalid := errors.New("workspace inputs unavailable")
	if err != nil || !info.Mode().IsRegular() {
		return invalid
	}
	parser := hclparse.NewParser()
	parse := parser.ParseHCLFile
	if strings.HasSuffix(file, ".json") {
		parse = parser.ParseJSONFile
	}
	f, d := parse(file)
	if d.HasErrors() {
		return invalid
	}
	attrs, d := f.Body.JustAttributes()
	if d.HasErrors() {
		return invalid
	}
	for k, a := range attrs {
		vars[k] = valueOf(a, nil)
	}
	return nil
}

func valueOf(a *hcl.Attribute, ctx *hcl.EvalContext) cty.Value {
	if a != nil {
		val, diag := a.Expr.Value(ctx)
		if !diag.HasErrors() {
			return val
		}
	}
	return cty.DynamicVal
}

func (m readerModule) references(root, ws, defaultHost string, inputs map[string]readerInputs) []StateReference {
	vars := map[string]cty.Value{}
	locals := hcl.Attributes{}
	for _, b := range m.blocks {
		switch b.Type {
		case "variable":
			name := b.Labels[0]
			if val, ok := inputs[m.address].vars[name]; ok {
				vars[name] = val
				continue
			}
			body, _, _ := b.Body.PartialContent(&hcl.BodySchema{Attributes: []hcl.AttributeSchema{{Name: "default"}}})
			vars[name] = valueOf(body.Attributes["default"], nil)
		case "locals":
			attrs, _ := b.Body.JustAttributes()
			maps.Copy(locals, attrs)
		}
	}
	ctx := &hcl.EvalContext{Variables: map[string]cty.Value{
		"terraform": cty.ObjectVal(map[string]cty.Value{"workspace": cty.StringVal(ws)}),
		"var":       cty.ObjectVal(vars),
		"path":      cty.ObjectVal(map[string]cty.Value{"root": cty.StringVal(root), "module": cty.StringVal(m.dir)}),
	}}
	// Retry forward local references only while new values become known.
	values := map[string]cty.Value{}
	for {
		ctx.Variables["local"] = cty.ObjectVal(values)
		before := len(values)
		for k, a := range locals {
			if _, ok := values[k]; ok {
				continue
			}
			if v := valueOf(a, ctx); v.IsWhollyKnown() {
				values[k] = v
			}
		}
		if len(values) == before {
			break
		}
	}
	prefix := m.address
	if prefix != "" {
		prefix += "."
	}
	hosts := inputs[m.address].hosts
	children := map[string]*hcl.Attribute{}
	var readers []*hcl.Block
	for _, override := range []bool{false, true} {
		for _, b := range m.blocks {
			if overrideFile(b.TypeRange.Filename) != override {
				continue
			}
			switch {
			case b.Type == "module":
				key := prefix + "module." + b.Labels[0]
				args := inputs[key].vars
				if args == nil {
					args = map[string]cty.Value{}
					inputs[key] = readerInputs{vars: args}
					children[key] = nil
				}
				attrs, _ := b.Body.JustAttributes()
				for k, a := range attrs {
					if k == "providers" {
						children[key] = a
					} else {
						args[k] = valueOf(a, ctx)
					}
				}
			case b.Type == "provider":
				attrs, _, _ := b.Body.PartialContent(&hcl.BodySchema{Attributes: []hcl.AttributeSchema{{Name: "alias"}, {Name: "hostname"}}})
				name := b.Labels[0]
				if a := attrs.Attributes["alias"]; a != nil {
					name += "." + providerString(a.Expr)
				}
				if a := attrs.Attributes["hostname"]; a != nil {
					hosts[name] = stringValue(valueOf(a, ctx), "")
					if hosts[name] == "" {
						hosts[name] = "?"
					}
				} else if _, exists := hosts[name]; !exists {
					hosts[name] = defaultHost
				}
			case stateData(b):
				readers = append(readers, b)
			}
		}
	}
	// Process calls after all provider blocks, including overrides. The same
	// module directory can be called with different provider configurations.
	for key, attr := range children {
		inputs[key] = readerInputs{vars: inputs[key].vars, hosts: childHosts(hosts, attr)}
	}
	refs := map[string]StateReference{}
	for _, b := range readers {
		name := resourceProvider(b, "")
		source := BuiltinTerraform
		if b.Labels[0] == "tfe_outputs" {
			source = "hashicorp/tfe"
		}
		if m.providers[name] != source {
			continue
		}
		addr := prefix + "data." + b.Labels[0] + "." + b.Labels[1]
		ref := StateReference{Address: addr}
		// An override can replace just one attribute. Never reuse the original
		// destination if we cannot establish the final object.
		attrs, d := b.Body.JustAttributes()
		if _, duplicate := refs[addr]; !duplicate && !overrideFile(b.TypeRange.Filename) && !d.HasErrors() {
			host, known := hosts[name]
			if !known {
				host = "?"
			}
			ref.resolve(b.Labels[0], attrs, ctx, host)
		}
		refs[addr] = ref
	}
	var list []StateReference
	for _, addr := range slices.Sorted(maps.Keys(refs)) {
		list = append(list, refs[addr])
	}
	return list
}

func childHosts(parent map[string]string, providers *hcl.Attribute) map[string]string {
	hosts := map[string]string{}
	if providers == nil {
		for name, host := range parent {
			if !strings.Contains(name, ".") {
				hosts[name] = host
			}
		}
		return hosts
	}
	items, diag := hcl.ExprMap(providers.Expr)
	if diag.HasErrors() {
		return hosts
	}
	for _, item := range items {
		name := providerReference(item.Key)
		host, known := parent[providerReference(item.Value)]
		if name != "" && known {
			hosts[name] = host
		}
	}
	return hosts
}

func stringValue(v cty.Value, fallback string) string {
	if v == cty.NilVal || v.IsNull() {
		return fallback
	}
	if !v.IsKnown() || v.Type() != cty.String {
		return "?"
	}
	return v.AsString()
}

func fields(v cty.Value) map[string]cty.Value {
	if v != cty.NilVal && v.IsKnown() && !v.IsNull() && (v.Type().IsMapType() || v.Type().IsObjectType()) {
		return v.AsValueMap()
	}
	return nil
}

func (r *StateReference) resolve(kind string, a hcl.Attributes, ctx *hcl.EvalContext, host string) {
	if kind == "tfe_outputs" {
		org := stringValue(valueOf(a["organization"], ctx), "")
		name := stringValue(valueOf(a["workspace"], ctx), "")
		if ValidName(org) && ValidName(name) && org != "?" && name != "?" && host != "?" {
			r.Config = Config{Kind: "remote", Host: host, Org: org, Name: name}
		}
		return
	}
	backend := stringValue(valueOf(a["backend"], ctx), "")
	ws := "default"
	if a["workspace"] != nil {
		ws = stringValue(valueOf(a["workspace"], ctx), "default")
	}
	config := cty.EmptyObjectVal
	if attr := a["config"]; attr != nil {
		// Unknown authentication fields should not hide a known location.
		config, _ = attr.Expr.Value(ctx)
	}
	*r = RemoteReference(r.Address, backend, ws, config)
}

// RemoteReference keeps only the routing fields shared by declarations
// and saved observations. Unknown identity fields never imply a default.
func RemoteReference(address, backend, ws string, config cty.Value) (r StateReference) {
	r.Address = address
	r.Workspace = ws
	cfg := fields(config)
	if cfg == nil || !ValidName(ws) || ws == "?" {
		return
	}
	c := Config{Kind: backend}
	switch c.Kind {
	case "local":
		c.Path = stringValue(cfg["path"], "terraform.tfstate")
		c.WorkspaceDir = stringValue(cfg["workspace_dir"], "terraform.tfstate.d")
	case "s3":
		c.Bucket = stringValue(cfg["bucket"], "")
		c.Key = stringValue(cfg["key"], "")
		c.Prefix = stringValue(cfg["workspace_key_prefix"], "env:")
		c.S3.Endpoint = stringValue(cfg["endpoint"], "")
		if endpoints, ok := cfg["endpoints"]; ok {
			if fields(endpoints) == nil {
				return
			}
			c.S3.Endpoint = stringValue(fields(endpoints)["s3"], c.S3.Endpoint)
		}
		if c.Bucket == "" || c.Key == "" {
			return
		}
	case "remote":
		c.Host = stringValue(cfg["hostname"], "")
		c.Org = stringValue(cfg["organization"], "")
		ws := fields(cfg["workspaces"])
		c.Name = stringValue(ws["name"], "")
		if c.Name == "" && ws["prefix"] != cty.NilVal {
			prefix := stringValue(ws["prefix"], "")
			if prefix == "?" || r.Workspace == "default" {
				return
			}
			c.Name = prefix + r.Workspace
		}
		if c.Org == "" || c.Name == "" {
			return
		}
	default:
		return
	}
	for _, s := range []string{c.Host, c.Org, c.Name, c.S3.Endpoint, c.Bucket, c.Key, c.Prefix, c.Path, c.WorkspaceDir} {
		if s == "?" {
			return
		}
	}
	r.Config = c
	return r
}

package project

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclparse"
	"github.com/zclconf/go-cty/cty"
)

var errNoConfig = errors.New("no Terraform configuration in this directory")

// MissingConfig distinguishes an empty project root from a parse error
// using the diagnostic carried by the project catalog.
func (p Project) MissingConfig() bool { return p.Problem == errNoConfig.Error() }

// Config contains only the static routing information needed for a run.
// Never serialize full Terraform backend attributes or credentials.
type Config struct {
	Kind                     string
	Explicit                 bool
	Modules                  []string
	Path, WorkspaceDir       string
	Bucket, Key, Prefix      string
	S3                       S3Read `json:"-"`
	Lockfile                 bool
	LockTable                string
	Host, Org, Name, Project string
	Tags                     map[string]string
}

func rootBlocks(dir string) (hcl.Blocks, error) {
	return configBlocks(dir, []hcl.BlockHeaderSchema{
		{Type: "terraform"}, {Type: "module", LabelNames: []string{"name"}},
	})
}

// ParseFile chooses the syntax for Terraform sources, variable files and
// CLI configuration. Callers control file access and diagnostic disclosure.
func ParseFile(path string) (*hcl.File, hcl.Diagnostics) {
	parser := hclparse.NewParser()
	if strings.HasSuffix(path, ".json") {
		return parser.ParseJSONFile(path)
	}
	return parser.ParseHCLFile(path)
}

func configBlocks(dir string, blocksToRead []hcl.BlockHeaderSchema) (hcl.Blocks, error) {
	var blocks hcl.Blocks
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	found := false
	for _, e := range entries {
		if e.IsDir() || !IsConfig(e.Name()) {
			continue
		}
		if !e.Type().IsRegular() {
			return nil, fmt.Errorf("%s is not a regular file", e.Name())
		}
		found = true
		f, d := ParseFile(filepath.Join(dir, e.Name()))
		if d.HasErrors() {
			return nil, fmt.Errorf("cannot parse %s: %s", e.Name(), d[0].Summary)
		}
		root, _, d := f.Body.PartialContent(&hcl.BodySchema{Blocks: blocksToRead})
		if d.HasErrors() {
			return nil, fmt.Errorf("invalid root in %s", e.Name())
		}
		blocks = append(blocks, root.Blocks...)
	}
	if !found {
		return nil, errNoConfig
	}
	return blocks, nil
}

func Inspect(dir string) (Config, error) {
	return inspect(dir, true)
}

// InspectBackend reads workspace routing even when unrelated module sources
// cannot be evaluated. Use Inspect before preparing any executable target.
func InspectBackend(dir string) (Config, error) {
	return inspect(dir, false)
}

func inspect(dir string, includeModules bool) (Config, error) {
	c := Config{Kind: "local", Path: "terraform.tfstate", WorkspaceDir: "terraform.tfstate.d"}
	blocks, err := rootBlocks(dir)
	if err != nil {
		return c, err
	}
	for _, block := range blocks {
		if block.Type == "module" {
			if !includeModules {
				continue
			}
			attrs, err := values(block.Body, "source")
			if err != nil {
				return c, err
			}
			source := attrs["source"]
			if strings.HasPrefix(source, "../") || strings.HasPrefix(source, "./") {
				c.Modules = append(c.Modules, source)
			}
			continue
		}
		backends, _, diags := block.Body.PartialContent(&hcl.BodySchema{Blocks: []hcl.BlockHeaderSchema{
			{Type: "backend", LabelNames: []string{"kind"}}, {Type: "cloud"},
		}})
		if diags.HasErrors() {
			return c, fmt.Errorf("invalid backend in %s", filepath.Base(block.TypeRange.Filename))
		}
		for _, b := range backends.Blocks {
			if c.Explicit {
				return c, errors.New("multiple backend declarations")
			}
			c.Explicit = true
			c.Kind = b.Type
			if b.Type == "backend" {
				c.Kind = b.Labels[0]
			}
			if err := c.readBackend(b.Body); err != nil {
				return c, err
			}
		}
	}
	return c, nil
}

func values(body hcl.Body, names ...string) (map[string]string, error) {
	schema := &hcl.BodySchema{}
	for _, n := range names {
		schema.Attributes = append(schema.Attributes, hcl.AttributeSchema{Name: n})
	}
	content, _, d := body.PartialContent(schema)
	if d.HasErrors() {
		return nil, errors.New("ambiguous Terraform settings")
	}
	return attributeValues(content.Attributes)
}

func attributeValues(attrs hcl.Attributes) (map[string]string, error) {
	out := map[string]string{}
	for name, a := range attrs {
		v, diags := a.Expr.Value(nil)
		if diags.HasErrors() || !v.IsKnown() || v.IsNull() {
			return nil, fmt.Errorf("%s must be static", name)
		}
		switch v.Type() {
		case cty.String:
			out[name] = v.AsString()
		case cty.Bool:
			if v.True() {
				out[name] = "true"
			} else {
				out[name] = "false"
			}
		default:
			return nil, fmt.Errorf("invalid %s", name)
		}
	}
	return out, nil
}

func (c *Config) readBackend(body hcl.Body) error {
	switch c.Kind {
	case "local":
		a, err := values(body, "path", "workspace_dir")
		if err != nil {
			return err
		}
		if a["path"] != "" {
			c.Path = a["path"]
		}
		if a["workspace_dir"] != "" {
			c.WorkspaceDir = a["workspace_dir"]
		}
	case "s3":
		c.S3 = s3ReadOptions(body)
		a, err := values(body, "bucket", "key", "workspace_key_prefix", "use_lockfile", "dynamodb_table")
		if err != nil {
			return err
		}
		c.Bucket, c.Key = a["bucket"], a["key"]
		c.Prefix = "env:"
		if v, ok := a["workspace_key_prefix"]; ok {
			c.Prefix = v
		}
		c.Lockfile, c.LockTable = a["use_lockfile"] == "true", a["dynamodb_table"]
	case "remote", "cloud":
		a, err := values(body, "hostname", "organization")
		if err != nil {
			return err
		}
		c.Host, c.Org = a["hostname"], a["organization"]
		content, _, d := body.PartialContent(&hcl.BodySchema{Blocks: []hcl.BlockHeaderSchema{{Type: "workspaces"}}})
		if d.HasErrors() || len(content.Blocks) > 1 {
			return errors.New("invalid workspaces configuration")
		}
		if len(content.Blocks) == 0 {
			return nil
		}
		ws := content.Blocks[0].Body
		a, err = values(ws, "name", "prefix", "project")
		if err != nil {
			return err
		}
		c.Name, c.Prefix, c.Project = a["name"], a["prefix"], a["project"]
		attr, _, d := ws.PartialContent(&hcl.BodySchema{Attributes: []hcl.AttributeSchema{{Name: "tags"}}})
		if d.HasErrors() {
			return errors.New("invalid workspace tags")
		}
		if tags, ok := attr.Attributes["tags"]; ok {
			v, ds := tags.Expr.Value(nil)
			if ds.HasErrors() || v.IsNull() || !v.IsWhollyKnown() || !v.CanIterateElements() {
				return errors.New("workspace tags must be static")
			}
			c.Tags = map[string]string{}
			for it := v.ElementIterator(); it.Next(); {
				k, x := it.Element()
				if x.IsNull() || x.Type() != cty.String {
					return errors.New("invalid workspace tag")
				}
				if k.Type() == cty.String {
					c.Tags[k.AsString()] = x.AsString()
				} else {
					c.Tags[x.AsString()] = ""
				}
			}
		}
	default:
		return fmt.Errorf("unsupported backend %q", c.Kind)
	}
	return nil
}

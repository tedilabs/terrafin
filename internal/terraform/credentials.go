package terraform

import (
	"path/filepath"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclparse"
	"github.com/zclconf/go-cty/cty"
)

func (r Runner) cliFiles() []string {
	if path := r.get("TF_CLI_CONFIG_FILE"); path != "" {
		if !filepath.IsAbs(path) {
			path = filepath.Join(r.get("PWD"), path)
		}
		return []string{path}
	}
	home := r.get("HOME")
	if home == "" {
		return nil
	}
	return []string{filepath.Join(home, ".terraformrc"), filepath.Join(home, ".terraform.d", "credentials.tfrc.json")}
}

// Follow the CLI's host-specific environment convention. Resolve literal
// credentials only. Discovery must not execute a credentials helper or log
// a parser diagnostic that might contain a token.
func (r Runner) token(host string) string {
	for i := len(r.Env) - 1; i >= 0; i-- {
		name, value, _ := strings.Cut(r.Env[i], "=")
		key, ok := strings.CutPrefix(name, "TF_TOKEN_")
		if ok && strings.EqualFold(strings.ReplaceAll(strings.ReplaceAll(key, "__", "-"), "_", "."), host) {
			return value
		}
	}
	for _, path := range r.cliFiles() {
		parser := hclparse.NewParser()
		parse := parser.ParseHCLFile
		if strings.HasSuffix(path, ".json") {
			parse = parser.ParseJSONFile
		}
		f, diags := parse(path)
		if diags.HasErrors() {
			continue
		}
		content, _, diags := f.Body.PartialContent(&hcl.BodySchema{Blocks: []hcl.BlockHeaderSchema{{Type: "credentials", LabelNames: []string{"host"}}}})
		if diags.HasErrors() {
			continue
		}
		for _, block := range content.Blocks {
			if !strings.EqualFold(block.Labels[0], host) {
				continue
			}
			attrs, diags := block.Body.JustAttributes()
			if diags.HasErrors() || attrs["token"] == nil {
				return ""
			}
			v, diags := attrs["token"].Expr.Value(nil)
			if diags.HasErrors() || v.IsNull() || !v.IsKnown() || v.Type() != cty.String {
				return ""
			}
			return v.AsString()
		}
	}
	return ""
}

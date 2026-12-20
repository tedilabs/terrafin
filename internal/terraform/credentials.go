package terraform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"time"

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
	files := []string{filepath.Join(home, ".terraformrc")}
	dir := filepath.Join(home, ".terraform.d")
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".tfrc") || strings.HasSuffix(entry.Name(), ".tfrc.json") {
			files = append(files, filepath.Join(dir, entry.Name()))
		}
	}
	return files
}

func (r Runner) cliConfig() ([]hcl.Body, error) {
	var files []hcl.Body
	for _, path := range r.cliFiles() {
		parser := hclparse.NewParser()
		parse := parser.ParseHCLFile
		if strings.HasSuffix(path, ".json") {
			parse = parser.ParseJSONFile
		}
		f, diags := parse(path)
		if diags.HasErrors() {
			if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) && r.get("TF_CLI_CONFIG_FILE") == "" {
				continue
			}
			return nil, errors.New("cannot read Terraform CLI configuration")
		}
		files = append(files, f.Body)
	}
	return files, nil
}

// Look up the submitting terminal's credentials, never the daemon's.
// A host-specific setting in any CLI file takes priority over the helper.
func (r Runner) token(ctx context.Context, host string) (string, error) {
	for i := len(r.Env) - 1; i >= 0; i-- {
		name, value, _ := strings.Cut(r.Env[i], "=")
		key, ok := strings.CutPrefix(name, "TF_TOKEN_")
		if ok && strings.EqualFold(strings.ReplaceAll(strings.ReplaceAll(key, "__", "-"), "_", "."), host) {
			return value, nil
		}
	}
	var credential, helper *hcl.Block
	files, err := r.cliConfig()
	if err != nil {
		return "", err
	}
	for _, body := range files {
		content, _, diags := body.PartialContent(&hcl.BodySchema{Blocks: []hcl.BlockHeaderSchema{
			{Type: "credentials", LabelNames: []string{"host"}},
			{Type: "credentials_helper", LabelNames: []string{"name"}},
		}})
		if diags.HasErrors() {
			return "", errors.New("invalid Terraform CLI credentials configuration")
		}
		for _, block := range content.Blocks {
			if block.Type == "credentials_helper" {
				if helper != nil && helper.Labels[0] != block.Labels[0] {
					return "", errors.New("multiple Terraform credentials helpers configured")
				}
				helper = block
			} else if strings.EqualFold(block.Labels[0], host) {
				credential = block
			}
		}
	}
	if credential != nil {
		attrs, diags := credential.Body.JustAttributes()
		if diags.HasErrors() || attrs["token"] == nil {
			return "", errors.New("invalid Terraform credentials block")
		}
		return literalString(attrs["token"].Expr)
	}
	if helper == nil {
		return "", nil
	}
	return r.helperToken(ctx, host, helper)
}

func literalString(expr hcl.Expression) (string, error) {
	v, diags := expr.Value(nil)
	if diags.HasErrors() || v.IsNull() || !v.IsKnown() || v.Type() != cty.String {
		return "", errors.New("expected a literal string in Terraform CLI credentials")
	}
	return v.AsString(), nil
}

var helperName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*$`)

// Use only Terraform's user plugin directories. Never search the project or PATH.
func (r Runner) helperPath(name string) (string, error) {
	if !helperName.MatchString(name) {
		return "", errors.New("invalid Terraform credentials helper name")
	}
	home := r.get("HOME")
	if !filepath.IsAbs(home) {
		return "", errors.New("credentials helper requires an absolute HOME")
	}
	dir := filepath.Join(home, ".terraform.d", "plugins")
	for _, base := range []string{dir, filepath.Join(dir, runtime.GOOS+"_"+runtime.GOARCH)} {
		path := filepath.Join(base, "terraform-credentials-"+name)
		if s, err := os.Stat(path); err == nil && s.Mode().IsRegular() && s.Mode()&0111 != 0 {
			return path, nil
		}
	}
	return "", fmt.Errorf("terraform-credentials-%s not found or not executable in ~/.terraform.d/plugins", name)
}

type helperOutput struct {
	data     []byte
	overflow bool
}

var errHelperOutput = errors.New("credentials helper response too large")

func (b *helperOutput) Write(p []byte) (int, error) {
	if len(b.data)+len(p) > 64<<10 {
		b.overflow = true
		return 0, errHelperOutput
	}
	b.data = append(b.data, p...)
	return len(p), nil
}

func (r Runner) helperToken(ctx context.Context, host string, block *hcl.Block) (string, error) {
	name := block.Labels[0]
	path, err := r.helperPath(name)
	if err != nil {
		return "", err
	}
	attrs, diags := block.Body.JustAttributes()
	if diags.HasErrors() {
		return "", errors.New("invalid credentials helper configuration")
	}
	var args []string
	if a := attrs["args"]; a != nil {
		list, diags := hcl.ExprList(a.Expr)
		if diags.HasErrors() {
			return "", errors.New("credentials helper args must be a list")
		}
		for _, expr := range list {
			value, err := literalString(expr)
			if err != nil {
				return "", errors.New("credentials helper args must be literal strings")
			}
			args = append(args, value)
		}
	}

	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, append(args, "get", host)...)
	// A helper can be waiting on a password manager or a biometric prompt.
	// Cancel only the process group started for this read.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = time.Second
	cmd.Env = r.environment("", "", false)
	if pwd := r.get("PWD"); filepath.IsAbs(pwd) {
		cmd.Dir = pwd
		cmd.Env = append(cmd.Env, "PWD="+pwd)
	}
	// Never include stderr, parser diagnostics, arguments or raw output in errors.
	var out helperOutput
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return "", fmt.Errorf("%s credentials helper for %s: %w", name, host, ctx.Err())
		}
		// A nonzero exit (including SIGPIPE) takes precedence over the
		// copy error in Cmd.Wait. Preserve the actual reason for rejection.
		if out.overflow {
			return "", errHelperOutput
		}
		return "", fmt.Errorf("%s lookup failed for %s. Check your profile and password manager", name, host)
	}
	var result struct {
		Token string `json:"token"`
	}
	if json.Unmarshal(out.data, &result) != nil || strings.ContainsAny(result.Token, "\r\n\x00") {
		return "", fmt.Errorf("%s credentials helper returned an invalid response", name)
	}
	if result.Token == "" {
		return "", fmt.Errorf("%s has no credentials for %s. Check the profile and login", name, host)
	}
	return result.Token, nil
}

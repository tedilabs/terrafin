package terraform

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"unicode"
)

func (r Runner) get(key string) string {
	for i := len(r.Env) - 1; i >= 0; i-- {
		if v, ok := strings.CutPrefix(r.Env[i], key+"="); ok {
			return v
		}
	}
	return ""
}

func (r Runner) binary() (string, error) {
	for _, dir := range filepath.SplitList(r.get("PATH")) {
		if !filepath.IsAbs(dir) {
			continue
		}
		file := filepath.Join(dir, "terraform")
		if s, err := os.Stat(file); err == nil && s.Mode().IsRegular() && s.Mode()&0111 != 0 {
			return file, nil
		}
	}
	return "", errors.New("terraform not found in PATH")
}

func (r Runner) environment(ws, dir string, hosted bool) []string {
	var env []string
	for _, s := range r.Env {
		name, _, _ := strings.Cut(s, "=")
		if strings.HasPrefix(name, "TF_CLI_ARGS") || strings.HasPrefix(name, "TF_LOG") {
			continue
		}
		switch name {
		case "TERRAFIN_MAX_PARALLEL", "TERRAFIN_LOG_RETENTION_DAYS", "TERRAFIN_ARCHIVE_AFTER", "TERRAFIN_LOCK_TIMEOUT":
			continue
		case "TERRAFIN_NERD_FONT", "NO_COLOR", "COLORTERM":
			// Keep client display preferences out of both the child process
			// and the environment checked at approval.
			continue
		case "TF_CLI_CONFIG_FILE":
			if r.get(name) != "" {
				env = append(env, name+"="+r.cliFiles()[0])
			}
			continue
		case "TF_WORKSPACE", "TF_DATA_DIR", "TF_INPUT", "TF_IN_AUTOMATION", "TF_FORCE_LOCAL_BACKEND", "TF_REATTACH_PROVIDERS", "TFE_RUN_ID", "PWD":
			continue
		}
		env = append(env, s)
	}
	env = append(env, "TF_INPUT=0", "TF_IN_AUTOMATION=1")
	if dir != "" {
		env = append(env, "TF_DATA_DIR="+filepath.Join(dir, "data"))
	}
	if ws != "" {
		env = append(env, "TF_WORKSPACE="+ws)
	}
	if hosted {
		env = append(env, "TF_FORCE_LOCAL_BACKEND=1")
	}
	return env
}

func (r Runner) fingerprint(hosted bool) string {
	var vars []string
	for _, s := range r.environment("", "", false) {
		k, _, _ := strings.Cut(s, "=")
		switch k {
		case "_", "OLDPWD", "SHLVL", "TERM", "TERM_PROGRAM", "TERM_SESSION_ID", "COLUMNS", "LINES", "TMUX", "TMUX_PANE", "SSH_TTY", "WINDOWID":
			continue
		}
		vars = append(vars, s)
	}
	for i, file := range r.cliFiles() {
		if i == 0 || hosted {
			if hash, err := digest(file); err == nil {
				vars = append(vars, "config:"+file+"="+hash)
			}
		}
	}
	slices.Sort(vars)
	return fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(vars, "\x00"))))
}

func (r Runner) command(ctx context.Context, w work, ws string, args ...string) (*exec.Cmd, error) {
	bin, err := r.binary()
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, bin, append([]string{"-chdir=" + w.source}, args...)...)
	cmd.Dir = w.root
	cmd.Env = append(r.environment(ws, w.dir, w.conf.Kind == "cloud" || w.conf.Kind == "remote"), "PWD="+w.root)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	// A second interrupt can abandon partial state. Let Terraform stop its providers.
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	return cmd, nil
}

func (r Runner) capture(ctx context.Context, w work, ws string, args ...string) ([]byte, error) {
	cmd, err := r.command(ctx, w, ws, args...)
	if err != nil {
		return nil, err
	}
	out, err := r.output(cmd, args...)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return nil, diagnostic(args[0], string(exit.Stderr))
		}
		return nil, err
	}
	return out, nil
}

// Only a Terraform lock diagnostic may offer a nonce for a recovery preview.
type LockError struct {
	Op, ID string
}

func (e *LockError) Error() string {
	return fmt.Sprintf("%s: state lock unavailable. Verify the owner · lock ID %s", e.Op, e.ID)
}

var lockID = regexp.MustCompile(`(?mi)^\s*Lock Info:\s*\n\s*ID:\s+([a-z0-9-]+)\s*$`)

func diagnostic(op, msg string) error {
	lower := strings.ToLower(msg)
	for _, pair := range [][2]string{
		{"moved resource instances excluded by targeting", "include both addresses of every moved instance or review a full plan"},
		{"invalid value for input variable", "invalid input variable value"},
		{"invalid value for variable", "invalid input variable value"},
		{"resource precondition failed", "resource precondition failed"},
		{"resource postcondition failed", "resource postcondition failed"},
		{"module output value precondition failed", "output precondition failed"},
		{"invalid count argument", "invalid count argument"},
		{"unterminated tuple constructor expression", "invalid expression"},
		{"unterminated object constructor expression", "invalid expression"},
		{"missing expression", "invalid expression"},
		{"invalid expression", "invalid expression"},
		{"unsupported argument", "unsupported argument in configuration"},
		{"unsupported attribute", "object has no such attribute"},
		{"undeclared", "reference to an undeclared input or resource"},
		{"invalid index", "invalid collection index"},
		{"missing required argument", "missing required argument"},
		{"invalid function argument", "invalid function argument"},
		{"cycle:", "dependency cycle"},
		{"sensitive", "check sensitive values or output declarations"},
		{"does not match the existing lock", "lock changed. Inspect the lock again"},
		{"does not match existing lock", "lock changed. Inspect the lock again"},
		{"state lock", "state lock unavailable. Verify the owner before retrying"},
		{"stale", "saved plan is stale. Plan again"},
		{"does not exist", "workspace or object no longer exists"},
		{"no value for required variable", "missing input. Check workspace .tfvars or TF_VAR_*"},
		{"required variable", "missing input. Check workspace .tfvars or TF_VAR_*"},
		{"credentials", "check local credentials"},
		{"accessdenied", "access denied. Check the backend credentials"},
		{"inconsistent dependency", "initialize project dependencies before retrying"},
		{"dependency lock", "check provider versions and run init"},
		{"provider packages", "check provider installation and connectivity"},
		{"unsupported terraform core", "check the required Terraform version"},
		{"backend initialization", "initialize the project first"},
		{"error loading state", "could not load state"},
		{"failed to save state", "state upload failed. Inspect recovery files"},
	} {
		if strings.Contains(lower, pair[0]) {
			if pair[0] == "state lock" && strings.Contains(lower, "error acquiring the state lock") {
				if match := lockID.FindStringSubmatch(msg); match != nil && remoteID.MatchString(match[1]) {
					return &LockError{Op: op, ID: match[1]}
				}
			}
			return fmt.Errorf("%s: %s", op, pair[1])
		}
	}
	return fmt.Errorf("%s failed. Check configuration, permissions and Terraform version", op)
}

type event struct {
	Type    string `json:"type"`
	UI      string
	Changes struct {
		Add, Change, Remove *int
		Import              int
	}
	Change struct {
		Resource struct{ Addr string }
		Action   string
	}
	Hook struct {
		Resource struct{ Addr string }
		Action   string
	}
	Diagnostic message
}

type message struct {
	Severity, Summary, Detail string
	Range                     *struct {
		Filename string
		Start    struct{ Line int }
	}
}

func text(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, s)
}

// Only this allowlisted subset of a hook enters the run graph and journal.
type ResourceEvent struct {
	Kind, Address, Action string
}

func (e ResourceEvent) Line() string {
	label := strings.ReplaceAll(e.Kind, "_", " ")
	if e.Kind == "planned_change" {
		label = e.Action
	}
	return label + "  " + e.Address
}

func (e event) resource() ResourceEvent {
	addr, action := e.Hook.Resource.Addr, e.Hook.Action
	if e.Type == "planned_change" || e.Type == "resource_drift" {
		addr, action = e.Change.Resource.Addr, e.Change.Action
	}
	switch action {
	case "", "create", "update", "delete", "replace", "read", "move", "import", "remove", "forget", "no-op":
	default:
		action = "unknown"
	}
	return ResourceEvent{Kind: e.Type, Address: strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) {
			return ' '
		}
		return r
	}, addr), Action: action}
}

func (e event) report(out *Outcome, log Log, notify func(ResourceEvent)) error {
	switch e.Type {
	case "change_summary":
		c := e.Changes
		out.Counts.Add, out.Counts.Change, out.Counts.Remove, out.Counts.Import = *c.Add, *c.Change, *c.Remove, c.Import
		if out.Counts != (Counts{}) {
			log(out.Counts.String())
		}
	case "planned_change":
		// The UI summary counts destroys. A removed block that leaves
		// the object intact appears only in the per-resource events.
		if e.Change.Action == "remove" || e.Change.Action == "forget" {
			out.Counts.Forget++
		}
		fallthrough
	case "apply_start", "apply_progress", "apply_complete", "apply_errored", "refresh_start", "refresh_complete", "resource_drift":
		update := e.resource()
		if notify != nil && update.Address != "" {
			notify(update)
		} else {
			log(update.Line())
		}
	case "diagnostic":
		d := e.Diagnostic
		if d.Severity == "error" {
			return diagnostic("terraform", d.Summary+"\n"+d.Detail)
		}
		log("Terraform warning · inspect the plan before applying")
	case "provision_progress":
		log("Provisioner output withheld")
	}
	return nil
}

// Terraform JSON UI events can contain output values and full provider
// diagnostics. Keep a small allowlist for the permanent log.
func (r Runner) stream(ctx context.Context, w work, ws string, log Log, out *Outcome, args ...string) (int, error) {
	cmd, err := r.command(ctx, w, ws, args...)
	if err != nil {
		return -1, err
	}
	stdout, stderr := r.outputWriters(args[0])
	cmd.Stderr = stderr
	defer stderr.flush()
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return -1, err
	}
	var source io.Reader = pipe
	if r.OnOutput != nil {
		source = io.TeeReader(pipe, stdout)
		defer stdout.flush()
	}
	if err := cmd.Start(); err != nil {
		return -1, err
	}
	verified, failure := readEvents(source, log, out, r.OnResource)
	err = cmd.Wait()
	code := cmd.ProcessState.ExitCode()
	if code == 0 || (args[0] == "plan" && code == 2) {
		if !verified || failure != nil {
			if args[0] == "plan" {
				return code, errors.New("cannot verify the Terraform change summary. Check CLI compatibility and plan again")
			}
			// The write completed. A missing summary must not suggest retrying it.
			log("Incomplete Terraform output. Verify the resulting state")
		}
		return code, nil
	}
	if ctx.Err() != nil {
		return code, ctx.Err()
	}
	if failure != nil {
		return code, failure
	}
	if err != nil {
		return code, diagnostic(args[0], string(stderr.diagnostic))
	}
	return code, nil
}

// Verify the event envelope before trusting even a zero-destroy summary.
func readEvents(pipe io.Reader, log Log, out *Outcome, notify func(ResourceEvent)) (bool, error) {
	scan := bufio.NewScanner(pipe)
	scan.Buffer(nil, 8<<20)
	var failure error
	var previous, location string
	var supported, summarized, invalid bool
	for scan.Scan() {
		var e event
		if json.Unmarshal(scan.Bytes(), &e) != nil || e.Type == "" {
			invalid = true
			continue
		}
		switch e.Type {
		case "version":
			if supported || !strings.HasPrefix(e.UI, "1.") {
				invalid = true
			}
			supported = true
		case "change_summary":
			c := e.Changes
			if summarized || c.Add == nil || c.Change == nil || c.Remove == nil || *c.Add < 0 || *c.Change < 0 || *c.Remove < 0 || c.Import < 0 {
				invalid = true
				continue
			}
			summarized = true
		case "planned_change":
			if e.Change.Action == "" {
				invalid = true
			}
		}
		err := e.report(out, log, notify)
		if err == nil {
			previous = ""
			continue
		}
		if failure == nil {
			failure = err
		}
		// Terraform can repeat a condition for each instance. Collapse
		// adjacent identical journal entries, keeping every original in Output.
		at := ""
		if r := e.Diagnostic.Range; r != nil {
			at = fmt.Sprintf("See %s:%d", text(filepath.Base(r.Filename)), r.Start.Line)
		}
		if previous == err.Error() && location == at {
			continue
		}
		previous, location = err.Error(), at
		if at != "" {
			log(at)
		}
		log(previous)
	}
	if scan.Err() != nil {
		invalid = true
		_, _ = io.Copy(io.Discard, pipe)
	}
	return supported && summarized && !invalid, failure
}

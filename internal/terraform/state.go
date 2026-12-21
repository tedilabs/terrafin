package terraform

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	State   Action = "state"
	Move    Action = "move"
	Taint   Action = "taint"
	Untaint Action = "untaint"
	Forget  Action = "forget"
	Delete  Action = "delete"
	Unlock  Action = "unlock"
)

func (a Action) IsState() bool {
	switch a {
	case State, Move, Forget, Taint, Untaint, Delete, Unlock:
		return true
	}
	return false
}

func (a Action) EditsInstance() bool {
	return a == Move || a == Forget || a == Taint || a == Untaint
}

type StateRead struct {
	Resources []Resource
	Version   string
}

func (s StateRead) Bind(j Job) (Job, error) {
	if s.Version == "" || len(j.Addresses) != 1 || !slices.ContainsFunc(s.Resources, func(r Resource) bool {
		return r.Address == j.Addresses[0]
	}) {
		return Job{}, errors.New("reload state and select one instance")
	}
	j.stateVersion = s.Version
	return j, nil
}

type Resource struct {
	Address, Details, Mode string
	Tainted                bool
}

// DetailCache only sees the display projection after sensitive values have
// been masked. It is never consulted for a state edit or a plan.
type DetailCache interface {
	// A miss returns nil, nil. An error skips storage for this inspection.
	ReadDetails(context.Context, StateSource, string) ([]Resource, error)
	StoreDetails(context.Context, StateSource, string, []Resource) bool
}

type moduleState struct {
	Resources []struct {
		Address, Mode string
		Tainted       bool
		Values        map[string]any
		Sensitive     map[string]any `json:"sensitive_values"`
	}
	Children []moduleState `json:"child_modules"`
}

func resources(data []byte) ([]Resource, error) {
	var doc struct {
		Values struct {
			Root moduleState `json:"root_module"`
		}
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if decoder.Decode(&doc) != nil || decoder.Decode(new(any)) != io.EOF {
		return nil, errors.New("invalid state output")
	}
	var rows []Resource
	var visit func(moduleState)
	visit = func(m moduleState) {
		for _, res := range m.Resources {
			for key, mask := range res.Sensitive {
				if _, present := res.Values[key]; present && masked(mask) {
					res.Values[key] = "(sensitive)"
				}
			}
			details, _ := json.MarshalIndent(res.Values, "", "  ")
			rows = append(rows, Resource{Address: res.Address, Details: string(details), Mode: res.Mode, Tainted: res.Tainted})
		}
		for _, child := range m.Children {
			visit(child)
		}
	}
	visit(doc.Values.Root)
	slices.SortFunc(rows, func(a, b Resource) int { return strings.Compare(a.Address, b.Address) })
	return rows, nil
}

func masked(v any) bool {
	switch m := v.(type) {
	case bool:
		return m
	case []any:
		return slices.ContainsFunc(m, masked)
	case map[string]any:
		for _, child := range m {
			if masked(child) {
				return true
			}
		}
		return false
	}
	return true
}

var ErrStateSelection = errors.New("state changed or unverified. Reload state and select again")

func (s StateSource) revision() string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(s.Key+"\x00"+s.Version)))
}

// Some backend configurations only support reads through Terraform. Compare
// the complete unmasked CLI output in that case, never the display rows.
func showRevision(data []byte) string {
	return fmt.Sprintf("show/%x", sha256.Sum256(data))
}

func (r Runner) readState(ctx context.Context, v *Review, source StateSource, binding string) (Outcome, error) {
	t := v.Job.Target
	b, err := r.capture(ctx, v.work, t.Workspace, "show", "-json")
	defer clear(b)
	if err != nil {
		return Outcome{}, err
	}
	rows, err := resources(b)
	if err != nil || len(rows) == 0 {
		return Outcome{}, err
	}
	out := Outcome{StateRead: StateRead{Resources: rows}, StateCache: "memory only"}
	var after StateSource
	if source.Version != "" {
		after, err = (&Discovery{Runner: r}).StateSource(ctx, t)
	}
	if source.Version == "" || err != nil {
		out.Version = showRevision(b)
		return out, nil
	}
	if source.Key != after.Key || source.Version != after.Version {
		return Outcome{}, errStateChanged
	}
	out.Version = source.revision()
	if binding != "" && r.Details.StoreDetails(ctx, after, binding, rows) {
		out.StateCache = "encrypted locally"
	}
	return out, nil
}

func (r Runner) matchesStateRead(ctx context.Context, v *Review) bool {
	j := v.Job
	if strings.HasPrefix(j.stateVersion, "show/") {
		b, err := r.capture(ctx, v.work, j.Target.Workspace, "show", "-json")
		defer clear(b)
		return err == nil && j.stateVersion == showRevision(b)
	}
	s, err := (&Discovery{Runner: r}).StateSource(ctx, j.Target)
	return err == nil && s.Version != "" && j.stateVersion == s.revision()
}

var ErrUnlockUncertain = errors.New("unlock may be partial. Check both locks in S3 and DynamoDB before continuing")

var remoteID = regexp.MustCompile(`^[a-fA-F0-9]{8}-[a-fA-F0-9]{4}-[a-fA-F0-9]{4}-[a-fA-F0-9]{4}-[a-fA-F0-9]{12}$`)

func (r Runner) prepareState(ctx context.Context, v *Review) (Outcome, error) {
	j := v.Job
	t := j.Target
	w := v.work
	v.Expires = time.Now().Add(10 * time.Minute)
	if j.Action == Unlock {
		if t.Backend != "s3" || !remoteID.MatchString(j.Destination) {
			return Outcome{}, errors.New("a remote workspace and exact lock ID are required")
		}
		v.Expires = time.Now().Add(time.Minute)
		v.Body = "Unlocking while a writer is active can corrupt state.\n\n" + t.Location + "\nLock ID: " + j.Destination
		if w.conf.Lockfile {
			v.Body += "\nS3 lockfile: " + t.Location + ".tflock"
		}
		if w.conf.LockTable != "" {
			v.Body += "\nDynamoDB table: " + w.conf.LockTable
			if w.conf.Lockfile {
				v.Body += "\n\nVerify the same ID on both locks. Terraform can release one even if the other fails."
			}
		}
		v.Body += "\n\nVerify the lock owner has stopped and the latest state is safe. Terraform will verify the ID. The failed run will not restart."
		v.Challenge = "unlock " + t.Label()
		return Outcome{Review: v}, nil
	}
	if j.Action == Delete {
		if err := r.canDelete(ctx, v); err != nil {
			return Outcome{}, err
		}
		v.Challenge = t.Workspace
		v.Body = "No resource instances or root outputs found. Permanently delete this workspace and its state history?"
		return Outcome{Review: v}, nil
	}
	if len(j.Addresses) != 1 {
		return Outcome{}, errors.New("select exactly one state instance")
	}
	src := j.Addresses[0]
	if src == "" || strings.HasPrefix(src, "-") {
		return Outcome{}, errors.New("select an exact address")
	}
	if j.Action == Move && (j.Destination == "" || strings.HasPrefix(j.Destination, "-") || strings.ContainsAny(j.Destination, "\n\r\x00")) {
		return Outcome{}, errors.New("invalid destination address")
	}
	state, err := r.stateSnapshot(ctx, v)
	if err != nil {
		return Outcome{}, err
	}
	defer clear(state)
	if !r.matchesStateRead(ctx, v) {
		return Outcome{}, ErrStateSelection
	}
	v.stateHash = fmt.Sprintf("%x", sha256.Sum256(state))
	if j.Action == Taint || j.Action == Untaint {
		// Neither command offers a dry run. Read the same snapshot that
		// Commit will check instead of invoking a mutating subcommand.
		v.Body, err = taintPreview(state, j.Action, src)
		if err != nil {
			return Outcome{}, err
		}
		v.Challenge = string(j.Action) + " " + t.Label()
		return Outcome{Review: v}, nil
	}
	addrs, err := r.capture(ctx, w, t.Workspace, "state", "list", "-no-color")
	if err != nil {
		return Outcome{}, err
	}
	if !slices.Contains(strings.Split(string(addrs), "\n"), src) {
		return Outcome{}, errors.New("select an existing instance address")
	}
	dry, err := r.capture(ctx, w, t.Workspace, r.stateArgs(j, "")...)
	if err != nil {
		return Outcome{}, err
	}
	v.Body = "Forget " + src + "?\nThe object will remain. A future plan may recreate it."
	if j.Action == Move {
		v.Body = "Move " + src + "\nto " + j.Destination + "?"
	}
	v.Body += "\n\n" + text(string(dry)) + "\nA private backup will be saved before this change."
	v.Challenge = string(j.Action) + " " + t.Label()
	return Outcome{Review: v}, nil
}

func taintPreview(state []byte, action Action, addr string) (string, error) {
	inv, err := ParseInventory(state)
	if err != nil {
		return "", err
	}
	for _, item := range inv.Resources {
		if item.Address != addr {
			continue
		}
		if item.mode != "managed" {
			return "", errors.New("only managed resource instances can be tainted")
		}
		if item.status != "" && item.status != "tainted" {
			return "", errors.New("unknown instance status. Inspect state first")
		}
		if action == Taint && item.status == "tainted" {
			return "", errors.New("instance already tainted. Reload state")
		}
		if action == Untaint && item.status != "tainted" {
			return "", errors.New("instance is not tainted. Reload state")
		}
		message := "For a one-time replacement, use a replacement plan instead."
		if action == Untaint {
			message = "Clearing the mark cannot repair the object or rule out replacement."
		}
		return message + "\nOnly state changes now. Terrafin saves a private backup first.", nil
	}
	return "", errors.New("select an existing managed instance address")
}

func (r Runner) stateArgs(j Job, backupDir string) []string {
	var args []string
	switch j.Action {
	case Move:
		args = []string{"state", "mv"}
	case Forget:
		args = []string{"state", "rm"}
	case Taint, Untaint:
		args = []string{string(j.Action)}
	}
	args = append(args, "-no-color", "-lock-timeout="+r.Timeout.String())
	if backupDir == "" {
		args = append(args, "-dry-run")
	} else if j.Target.Backend == "local" {
		// Without an explicit path Terraform writes relative to the staged
		// terraform.tfstate.d, even when workspace_dir points elsewhere.
		args = append(args, "-backup="+filepath.Join(backupDir, "terraform.tfstate.backup"))
	}
	args = append(args, j.Addresses[0])
	if j.Action == Move {
		args = append(args, j.Destination)
	}
	return args
}

func (r Runner) stateSnapshot(ctx context.Context, v *Review) ([]byte, error) {
	b, err := r.capture(ctx, v.work, v.Job.Target.Workspace, "state", "pull")
	if err != nil {
		return nil, err
	}
	var state struct {
		Lineage string
		Serial  int
	}
	if json.Unmarshal(b, &state) != nil || state.Lineage == "" {
		return nil, errors.New("cannot verify state lineage")
	}
	return b, nil
}

func (r Runner) canDelete(ctx context.Context, v *Review) error {
	t := v.Job.Target
	if t.Workspace == "default" || t.Current || t.Workspace == r.get("TF_WORKSPACE") {
		return errors.New("cannot delete the default or selected workspace")
	}
	dirs := []string{filepath.Join(t.Root, ".terraform")}
	if custom := r.sourceDataDir(t.Root); custom != dirs[0] {
		dirs = append(dirs, custom)
	}
	for _, dir := range dirs {
		selected, err := selection(dir)
		if err != nil {
			return err
		}
		if t.Workspace == selected {
			return errors.New("workspace is selected in the source directory")
		}
	}
	// An unused workspace has no state file. State list fails there. Pull
	// distinguishes no state from read errors and includes deposed instances.
	b, err := r.capture(ctx, v.work, t.Workspace, "state", "pull")
	if err != nil || len(b) == 0 {
		return err
	}
	var state struct {
		Version   int
		Outputs   map[string]struct{}
		Resources []struct{ Instances []json.RawMessage }
	}
	if json.Unmarshal(b, &state) != nil || state.Version != 4 || state.Resources == nil || state.Outputs == nil {
		return errors.New("cannot verify empty state")
	}
	for _, r := range state.Resources {
		if len(r.Instances) != 0 {
			return errors.New("workspace still has resources")
		}
	}
	if len(state.Outputs) != 0 {
		return errors.New("workspace still has outputs. Check downstream consumers first")
	}
	return nil
}

func (r Runner) commitState(ctx context.Context, v *Review, log Log) (out Outcome, err error) {
	j, t := v.Job, v.Job.Target
	switch j.Action {
	case Unlock:
		log("Operator confirmed the writer stopped. Requesting remote unlock")
		if t.Hosted() {
			err = r.changeHosted(ctx, v)
		} else {
			_, err = r.capture(ctx, v.work, t.Workspace, "force-unlock", "-force", j.Destination)
			// Terraform checks and releases the two locks independently.
			if err != nil && v.work.conf.Lockfile && v.work.conf.LockTable != "" {
				return out, fmt.Errorf("%w. %w", ErrUnlockUncertain, err)
			}
		}
		if err == nil {
			log("Lock released. Verify state before planning again")
		}
	case Delete:
		if err = r.canDelete(ctx, v); err != nil {
			return out, err
		}
		if t.Hosted() {
			return out, r.changeHosted(ctx, v)
		}
		_, err = r.capture(ctx, v.work, "default", "workspace", "delete", "-no-color", "-lock-timeout="+r.Timeout.String(), t.Workspace)
	case Move, Forget, Taint, Untaint:
		b, e := r.stateSnapshot(ctx, v)
		defer clear(b)
		if e != nil {
			return out, e
		}
		if fmt.Sprintf("%x", sha256.Sum256(b)) != v.stateHash {
			return out, errors.New("state changed since preview. Reload state")
		}
		parent := filepath.Join(r.Data, "recovery")
		if err = os.MkdirAll(parent, 0700); err != nil {
			return out, err
		}
		dir, e := os.MkdirTemp(parent, "backup-")
		if e != nil {
			return out, e
		}
		backup := filepath.Join(dir, "before.tfstate")
		if err = os.WriteFile(backup, b, 0600); err != nil {
			return out, err
		}
		out.Backup = backup
		log("Backup: " + backup)
		_, err = r.capture(ctx, v.work, t.Workspace, r.stateArgs(j, dir)...)
	default:
		err = errors.New("invalid state operation")
	}
	return out, err
}

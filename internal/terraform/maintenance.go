package terraform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/tedilabs/terrafin/internal/project"
)

const (
	Init     Action = "init"
	Upgrade  Action = "upgrade"
	Format   Action = "fmt"
	Validate Action = "validate"
)

func (a Action) Project() bool { return a == Init || a == Upgrade || a == Format || a == Validate }

func (r Runner) maintain(ctx context.Context, j Job, log Log) error {
	root := j.Target.Root
	if j.Target.Workspace != "" || len(j.Addresses) != 0 || j.Destination != "" {
		return errors.New("expected one project")
	}
	c, err := project.Inspect(root)
	if err != nil {
		return err
	}
	if j.Action == Validate {
		w, err := r.stage(ctx, root, c)
		if err != nil {
			return err
		}
		log("Preparing isolated validation")
		if err = r.install(ctx, w, "", log, "-backend=false", "-lockfile=readonly"); err == nil {
			err = r.validate(ctx, w, log)
		}
		return errors.Join(err, w.remove())
	}
	// Explicit project maintenance can write source or dependencies. Never
	// change the selected workspace, migrate state or follow a linked input.
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.Type()&os.ModeSymlink != 0 && (project.IsConfig(e.Name()) || strings.HasSuffix(e.Name(), ".tfvars") || e.Name() == ".terraform" || e.Name() == ".terraform.lock.hcl") {
			return errors.New("cannot update symlinked project files")
		}
	}
	w := work{source: root, root: root, conf: c}
	if j.Action == Format {
		b, err := r.capture(ctx, w, "", "fmt", "-no-color")
		if err != nil {
			return err
		}
		if len(b) == 0 {
			log("All files formatted")
		}
		for line := range strings.Lines(string(b)) {
			log("Formatted " + text(strings.TrimSpace(line)))
		}
		return nil
	}
	args := []string{"-backend=false"}
	if j.Action == Upgrade {
		args = append(args, "-upgrade")
	}
	log("Updating modules and providers · backend disabled")
	return r.install(ctx, w, "", log, args...)
}

func (r Runner) validate(ctx context.Context, w work, log Log) error {
	cmd, err := r.command(ctx, w, "", "validate", "-json")
	if err != nil {
		return err
	}
	b, err := r.output(cmd, "validate")
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var result struct {
		Valid       bool
		Errors      int `json:"error_count"`
		Warnings    int `json:"warning_count"`
		Diagnostics []message
	}
	if json.Unmarshal(b, &result) != nil {
		return errors.New("could not read validation results")
	}
	log(fmt.Sprintf("Validation · %d errors · %d warnings", result.Errors, result.Warnings))
	for _, d := range result.Diagnostics {
		where := ""
		if d.Range != nil {
			where = fmt.Sprintf("%s:%d · ", text(filepath.Base(d.Range.Filename)), d.Range.Start.Line)
		}
		level := "error"
		if d.Severity == "warning" {
			level = "warning"
		}
		log(where + level + " · " + diagnostic("validate", d.Summary+"\n"+d.Detail).Error())
	}
	if err != nil || !result.Valid {
		return errors.New("validation failed. Inspect the reported source locations")
	}
	return nil
}

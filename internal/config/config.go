package config

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

type Settings struct {
	MaxParallel   int
	LockTimeout   time.Duration
	RetentionDays int
}

type Options struct {
	Settings
	All, Resume, Help, Version bool
}

const Usage = `terrafin — a Terraform workspace manager

Usage
  terrafin                Open the current directory
  terrafin -a, --all      Discover projects from the Git root or current directory
  terrafin --resume       Browse and resume sessions

Options
  --max-parallel N        Concurrent runs per session (default 10)
  --lock-timeout DURATION Wait for a state lock (default 30s)
  --log-retention-days N  Keep idle session history (default 30)
  -h, --help              Show help
  --version               Show version

Settings: ~/.config/terrafin/config.yaml, TERRAFIN_* variables, then explicit flags.
Use :parallel N to change the run limit in the current session.
Press ? in the terminal for shortcuts. Use q to detach without stopping runs.
`

func Parse(args []string, home string, lookup func(string) (string, bool)) (Options, error) {
	o := Options{Settings: Settings{10, 30 * time.Second, 30}}
	fs := flag.NewFlagSet("terrafin", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.BoolVar(&o.All, "a", false, "")
	fs.BoolVar(&o.All, "all", false, "")
	fs.BoolVar(&o.Resume, "resume", false, "")
	fs.BoolVar(&o.Version, "version", false, "")
	fs.BoolVar(&o.Help, "h", false, "")
	fs.BoolVar(&o.Help, "help", false, "")
	keys := []string{"max-parallel", "lock-timeout", "log-retention-days"}
	for _, key := range keys {
		fs.String(key, "", "")
	}
	if err := fs.Parse(args); err != nil {
		return o, err
	}
	if fs.NArg() > 0 {
		return o, errors.New("unexpected arguments, run terrafin --help")
	}
	if o.Help || o.Version {
		return o, nil
	}
	flags := map[string]string{}
	fs.Visit(func(f *flag.Flag) {
		if slices.Contains(keys, f.Name) {
			flags[f.Name] = f.Value.String()
		}
	})
	if o.Resume {
		if o.All || len(flags) > 0 {
			return o, errors.New("--resume uses saved scope and settings and must be used alone")
		}
		return o, nil
	}
	path := filepath.Join(home, ".config", "terrafin", "config.yaml")
	values, err := read(path)
	if err != nil {
		return o, err
	}
	for k := range values {
		if !slices.Contains(keys, k) {
			return o, fmt.Errorf("%s: unknown key %q", path, k)
		}
	}
	for _, k := range keys {
		source := path
		v, ok := values[k]
		env := "TERRAFIN_" + strings.ToUpper(strings.ReplaceAll(k, "-", "_"))
		if s, set := lookup(env); set {
			v, ok, source = s, true, env
		}
		if s, set := flags[k]; set {
			v, ok, source = s, true, "--"+k
		}
		if !ok {
			continue
		}
		if k == "lock-timeout" {
			d, e := time.ParseDuration(v)
			if e != nil || d <= 0 {
				return o, fmt.Errorf("%s: %s must be a positive duration", source, k)
			}
			o.LockTimeout = d
		} else {
			n, e := strconv.Atoi(v)
			if e != nil || n <= 0 {
				return o, fmt.Errorf("%s: %s must be a positive integer", source, k)
			}
			if k == "max-parallel" {
				o.MaxParallel = n
			} else {
				o.RetentionDays = n
			}
		}
	}
	return o, nil
}

func read(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	var m map[string]string
	d := yaml.NewDecoder(f)
	if err = d.Decode(&m); err == io.EOF {
		return nil, nil
	}
	if err != nil || d.Decode(new(any)) != io.EOF {
		return nil, fmt.Errorf("%s: expected one YAML mapping with unique keys", path)
	}
	return m, nil
}

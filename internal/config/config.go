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
	"time"

	"go.yaml.in/yaml/v3"
)

type Settings struct {
	MaxParallel   int
	LimitSource   Source
	LockTimeout   time.Duration
	RetentionDays int
	ArchiveAfter  time.Duration
}

func Defaults() Settings {
	return Settings{MaxParallel: 10, LimitSource: SourceDefault, LockTimeout: 30 * time.Second, RetentionDays: 30, ArchiveAfter: 12 * time.Hour}
}

func (s Settings) Valid() bool {
	return s.MaxParallel > 0 && s.LockTimeout > 0 && s.RetentionDays > 0 && s.ArchiveAfter >= 0 && int(s.ArchiveAfter/(24*time.Hour)) < s.RetentionDays
}

type Options struct {
	Settings
	All, Resume, Help, Version bool
	NerdFont, MouseCopy        bool
	Keybindings                Keybindings
	sources                    map[string]Source
}

const Usage = `terrafin — a Terraform workspace manager

Usage
  terrafin                Open the current directory
  terrafin -a, --all      Discover projects from the Git root or current directory
  terrafin --resume       Open Runs without scanning projects

Options
  --max-parallel N        Concurrent runs across all terminals (default 10)
  --lock-timeout DURATION Wait for a state lock (default 30s)
  --archive-after DURATION  Archive settled runs after 12h by default (0s disables)
  --log-retention-days N  Keep settled history for N days (default 30)
  --nerd-font[=false]     Use Nerd Font icons in this terminal (default off)
  --mouse-copy[=false]    Drag in a pane and press y to copy (default on)
  -h, --help              Show help
  --version               Show version

Settings: ~/.config/terrafin/config.yaml, TERRAFIN_* variables, then explicit flags.
Use :config to inspect effective settings and their sources.
Use :parallel N to change the run limit for all terminals until the daemon exits.
Press ? in the terminal for shortcuts. Use q to detach without stopping runs.
`

func defaultOptions() Options {
	return Options{Settings: Defaults(), MouseCopy: true}
}

func Parse(args []string, home string, lookup func(string) (string, bool)) (Options, error) {
	o := defaultOptions()
	o.sources = make(map[string]Source)
	booleans := map[string]*bool{"nerd-font": &o.NerdFont, "mouse-copy": &o.MouseCopy}
	fs := flag.NewFlagSet("terrafin", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.BoolVar(&o.All, "a", false, "")
	fs.BoolVar(&o.All, "all", false, "")
	fs.BoolVar(&o.Resume, "resume", false, "")
	fs.BoolVar(&o.Version, "version", false, "")
	fs.BoolVar(&o.Help, "h", false, "")
	fs.BoolVar(&o.Help, "help", false, "")
	for _, option := range scalarOptions {
		key := option.key
		if setting := booleans[key]; setting != nil {
			fs.Bool(key, *setting, "")
		} else {
			fs.String(key, "", "")
		}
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
		flags[f.Name] = f.Value.String()
	})
	if o.Resume && o.All {
		return o, errors.New("--resume skips discovery and cannot be combined with --all")
	}
	path := filepath.Join(home, ".config", "terrafin", "config.yaml")
	values, err := read(path, &o)
	if err != nil {
		return o, err
	}
	for k := range values {
		if !slices.ContainsFunc(scalarOptions, func(option scalarOption) bool { return option.key == k }) {
			return o, fmt.Errorf("%s: unknown key %q", path, k)
		}
	}
	for _, option := range scalarOptions {
		k := option.key
		source, origin := path, SourceFile
		v, ok := values[k]
		env := envName(k)
		if s, set := lookup(env); set {
			v, ok, source, origin = s, true, env, SourceEnv
		}
		if s, set := flags[k]; set {
			v, ok, source, origin = s, true, "--"+k, SourceCLI
		}
		if !ok {
			continue
		}
		o.sources[k] = origin
		if setting := booleans[k]; setting != nil {
			enabled, err := strconv.ParseBool(v)
			if err != nil {
				return o, fmt.Errorf("%s: %s must be true or false", source, k)
			}
			*setting = enabled
		} else if k == "archive-after" {
			d, e := time.ParseDuration(v)
			if e != nil || d < 0 {
				return o, fmt.Errorf("%s: archive-after must be a non-negative duration", source)
			}
			if int(d/(24*time.Hour)) >= o.RetentionDays {
				return o, fmt.Errorf("%s: archive-after must be shorter than log retention", source)
			}
			o.ArchiveAfter = d
		} else if k == "lock-timeout" {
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
	o.LimitSource = o.source("max-parallel")
	return o, nil
}

func read(path string, o *Options) (map[string]string, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	var m struct {
		Settings map[string]string    `yaml:",inline"`
		Keys     map[string]yaml.Node `yaml:"keybindings"`
	}
	d := yaml.NewDecoder(f)
	if err = d.Decode(&m); err == io.EOF {
		return nil, nil
	}
	if err != nil || d.Decode(new(any)) != io.EOF {
		return nil, fmt.Errorf("%s: expected one YAML mapping with unique keys", path)
	}
	overrides := map[string]string{}
	for action, node := range m.Keys {
		if node.Kind != yaml.ScalarNode || node.Tag != "!!str" && node.Tag != "!!int" {
			return nil, fmt.Errorf("%s: keybindings: expected a single key for %q", path, action)
		}
		overrides[action] = node.Value
		o.sources["keybindings."+action] = SourceFile
	}
	o.Keybindings, err = bind(overrides)
	if err != nil {
		return nil, fmt.Errorf("%s: keybindings: %w", path, err)
	}
	return m.Settings, nil
}

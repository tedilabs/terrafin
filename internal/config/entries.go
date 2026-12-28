package config

import (
	"strconv"
	"strings"
	"time"
)

type Source string

const (
	SourceDefault Source = "DEFAULT"
	SourceFile    Source = "CONFIG_FILE"
	SourceEnv     Source = "ENV_VAR"
	SourceCLI     Source = "CLI_OPT"
	SourceRuntime Source = "RUNTIME"
)

// Entry describes one config.yaml leaf after validation and normalization.
type Entry struct {
	Key, Default, Effective string
	Source                  Source
	Description, Env, Views string
}

type scalarOption struct {
	key, description string
	value            func(Options) string
}

// Parse retention before checking the archive delay against it.
var scalarOptions = []scalarOption{
	{"max-parallel", "Concurrent run limit across all terminals", func(o Options) string { return strconv.Itoa(o.MaxParallel) }},
	{"lock-timeout", "State lock timeout for Terraform", func(o Options) string { return duration(o.LockTimeout) }},
	{"log-retention-days", "Run and log retention in days after settlement", func(o Options) string { return strconv.Itoa(o.RetentionDays) }},
	{"archive-after", "Archive delay after settlement (0s disables)", func(o Options) string { return duration(o.ArchiveAfter) }},
	{"nerd-font", "Nerd Font icons in this terminal", func(o Options) string { return strconv.FormatBool(o.NerdFont) }},
	{"mouse-copy", "Drag in a pane and press y to copy", func(o Options) string { return strconv.FormatBool(o.MouseCopy) }},
}

func duration(d time.Duration) string {
	if d != 0 && d%time.Hour == 0 {
		return strings.TrimSuffix(d.String(), "0m0s")
	}
	if d != 0 && d%time.Minute == 0 {
		return strings.TrimSuffix(d.String(), "0s")
	}
	return d.String()
}

func envName(key string) string {
	return "TERRAFIN_" + strings.ToUpper(strings.ReplaceAll(key, "-", "_"))
}

func (o Options) source(key string) Source {
	if source, ok := o.sources[key]; ok {
		return source
	}
	return SourceDefault
}

// Entries reports the settings requested by this terminal. The running
// daemon can override the run limit.
func (o Options) Entries() []Entry {
	defaults := defaultOptions()
	entries := make([]Entry, 0, len(scalarOptions)+len(shortcuts))
	for _, s := range scalarOptions {
		entries = append(entries, Entry{
			Key: s.key, Default: s.value(defaults), Effective: s.value(o), Source: o.source(s.key),
			Description: s.description, Env: envName(s.key),
		})
	}
	for _, s := range shortcuts {
		key := "keybindings." + s.name
		view, _, _ := strings.Cut(s.views, " ")
		entries = append(entries, Entry{
			Key: key, Default: s.key, Effective: o.Keybindings[view].Label(s.key), Source: o.source(key),
			Description: s.description, Views: s.views,
		})
	}
	return entries
}

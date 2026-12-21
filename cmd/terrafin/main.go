package main

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/tedilabs/terrafin/internal/config"
	"github.com/tedilabs/terrafin/internal/daemon"
	"github.com/tedilabs/terrafin/internal/project"
	tf "github.com/tedilabs/terrafin/internal/terraform"
	"github.com/tedilabs/terrafin/internal/tui"
	"golang.org/x/term"
)

var version = "dev"
var commitTime string

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "terrafin:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 1 && args[0] == tf.S3InventoryCommand {
		return tf.RunS3Inventory(os.Stdin, os.Stdout)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	seconds, _ := strconv.ParseInt(commitTime, 10, 64)
	build := daemon.Build{Version: version, CommitTime: seconds}
	if len(args) == 1 && args[0] == daemon.HiddenCommand {
		return daemon.Background(home, 30*time.Second, build)
	}
	o, err := config.Parse(args, home, os.LookupEnv)
	if err != nil {
		return err
	}
	if o.Help {
		fmt.Print(config.Usage)
		return nil
	}
	if o.Version {
		fmt.Println("terrafin", version)
		return nil
	}
	if !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stdout.Fd())) {
		return fmt.Errorf("an interactive terminal is required. See terrafin --help")
	}
	ctx := context.Background()
	start := daemon.Request{Op: daemon.Start, Settings: o.Settings}
	if !o.Resume {
		cwd, err := os.Getwd()
		if err != nil {
			return err
		}
		root, warning, err := project.Scope(ctx, cwd, o.All)
		if err != nil {
			return err
		}
		start.Root, start.Warning, start.All = root, warning, o.All
	}
	dial := func() (*daemon.Client, error) {
		return daemon.Dial(ctx, home, os.Environ(), o.Settings)
	}
	return tui.Run(dial, start, build, o.NerdFont)
}

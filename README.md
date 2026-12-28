# terrafin

Plan changes across Terraform workspaces, compare saved plans and apply
only the ones you approve. Independent plans and applies can run in parallel.

Terrafin is a terminal app named after the terrapin. It runs the Terraform
CLI locally on macOS and Linux.

[Terminal guide](docs/tui.md) · [Configuration](#configuration) · [Architecture](docs/architecture.md) · [Decisions](docs/adr/README.md) · [Contributing](CONTRIBUTING.md)

![Timeline of six applies with two running and one queued. Dots mark time in the queue and solid lines show execution.](docs/images/timeline.png)

## Install

Choose one installation method. Terrafin uses the Terraform CLI on your
`PATH`, so your projects can keep their own Terraform versions.

**Homebrew** on macOS or Linux

```sh
brew install tedilabs/tap/terrafin
```

**mise** with the GitHub backend

```sh
mise use -g github:tedilabs/terrafin@0.2.0
```

For another version, copy the command from its [release notes](https://github.com/tedilabs/terrafin/releases).
Using `@latest` respects mise's [minimum release age](https://mise.jdx.dev/configuration/settings.html#minimum_release_age),
which defaults to 24 hours.

**Manual install** for macOS or Linux on amd64 or arm64

Download the archive for your platform and `checksums.txt` from the
[latest release](https://github.com/tedilabs/terrafin/releases/latest).
Compare the archive's `shasum -a 256` output with its entry in `checksums.txt`,
extract `terrafin` and place it on your `PATH`.

**From source** with Go 1.26 or newer, Git and Make

```sh
make build
export PATH="$PWD/bin:$PATH"
```

Run `terrafin --version` and `terraform version` in your project to check
both executables. See [backend requirements](#work-with-a-project) before
connecting to remote state.

## Try it locally

Run `make demo` from a checkout in an interactive terminal. You need
Go 1.26 or newer, Git, Make and Terraform CLI 1.16.3 on `PATH`.

The demo creates three projects and a private home under `/tmp`. It applies
the [example](examples/demo/main.tf) to `api/dev`, `api/prod` and `api/stage`
using local state. No cloud credentials are needed.

1. Press `Enter` on `api`. The four workspaces start with four managed
   instances in total. Press `Esc` to return to Projects.
2. Press `p` on `api`. Check all four names, then press `Tab` and `Enter`
   to start the plans. In Runs, `t` switches between the table and timeline.
3. When all four plans are in review, press `a`. Highlight `dev`, press
   `Enter` to inspect its plan, then `Space` to include it. Repeat for `stage`.
4. Press `Tab`. Expect only `api/dev` and `api/stage`, with one update and
   one addition. Press `Enter` to apply. After both succeed, `Ctrl+L` opens
   the workspace list with five managed instances. Two plans remain in review.
5. Press `q` to detach. Use the printed `make demo DEMO=…` command to
   reopen this sandbox with its state and history intact.

## Work with a project

Open **trusted projects only**. Listing workspaces can read backend state.
Planning can run provider code with your credentials. Protect your terminal
and [local files](docs/architecture.md#storage). Plans and backups can contain
secrets. The [state cache](docs/adr/0007-state-cache.md) stores addresses and
metadata in plaintext.

| Command | Scope |
| --- | --- |
| `terrafin` | Current directory |
| `terrafin -a` or `terrafin --all` | Projects under the Git worktree root, or the current directory outside Git |
| `terrafin --resume` | Runs without scanning a checkout |

All terminals connected to a daemon see the same runs, logs and reviews.
Each keeps its own projects, filters and credentials. [Runs](docs/tui.md#runs)
opens first for active jobs, pending reviews or unresolved writes. Use
`:projects` to return to a scanned checkout or `Ctrl+L` on a run to load its project.
Press `q` to detach while work continues.

| State location | Requirements |
| --- | --- |
| Local | Terraform's default layout or resolvable `path` and `workspace_dir` |
| S3 | Configured bucket and key with `use_lockfile` or DynamoDB locking |
| HCP Terraform or Terraform Enterprise | Existing workspace in Local execution mode, Terraform 1.16.3, [credentials](docs/adr/0006-credentials-helpers.md) with state read access and local inputs |

Terrafin uses [Terraform on your `PATH`](docs/architecture.md#terraform-cli-selection)
and adds `<CLI-workspace>.tfvars` when present. Verify the workspace, variable
file and backend location before confirming.

## Use the terminal

Press `?` for the focused pane's keys or `:` for commands.

| Task | Where to start |
| --- | --- |
| [Plan](docs/tui.md#choose-the-scope) and [approve](docs/tui.md#compare-and-apply) | On a project row, `p` plans **all workspaces**. `a` opens review |
| [Target individual instances](docs/tui.md#target-individual-instances) | `b` on a workspace or in State. Use `b` on a pending plan for new or moved instances |
| [Track a run](docs/tui.md#follow-a-run-graph) | `:runs #6` opens run 6. `3` shows the log, `o` opens [Terraform output](docs/tui.md#read-terraform-output) and `v` shows resource progress |
| [Explore dependencies](docs/tui.md#explore-graphs) | `Ctrl+G` for the highlighted target. `:modules` and `:providers` show [consumers](docs/tui.md#trace-a-dependency) |
| [Inspect state](docs/tui.md#state) | `s` on a workspace. [Reconcile interrupted writes](docs/tui.md#reconcile-an-interrupted-run) before retrying |

## Configuration

Flags override environment variables, which override the settings in
`~/.config/terrafin/config.yaml`. Open [`:config`](docs/tui.md#inspect-runtime-settings)
to compare the effective values and their sources with the defaults below.

```yaml
max-parallel: 10
lock-timeout: 30s
archive-after: 12h
log-retention-days: 30
nerd-font: false
mouse-copy: true
```

| Flag | Environment | Effect |
| --- | --- | --- |
| `--max-parallel` | `TERRAFIN_MAX_PARALLEL` | Run slots when starting a new daemon |
| `--lock-timeout` | `TERRAFIN_LOCK_TIMEOUT` | How long Terraform waits for a state lock |
| `--archive-after` | `TERRAFIN_ARCHIVE_AFTER` | Delay after settlement. `0s` disables archiving |
| `--log-retention-days` | `TERRAFIN_LOG_RETENTION_DAYS` | Days to keep settled history |
| `--nerd-font` | `TERRAFIN_NERD_FONT` | Optional icons for this terminal. `--nerd-font=false` disables them |
| `--mouse-copy` | `TERRAFIN_MOUSE_COPY` | [Drag in a pane and press `y` to copy](docs/tui.md#copy-text). `--mouse-copy=false` restores terminal selection |

Use positive limits and timeouts. The archive delay must be shorter than
[retention](docs/architecture.md#archive-and-retention). Each job uses the
submitting terminal's timeout, archive delay and retention. Set
[keybindings](docs/tui.md#customize-shortcuts) in the file only. Reopen
Terrafin to use them.

Only the first terminal sets the daemon's initial run limit. Confirm
[`:parallel 6`](docs/tui.md#change-the-run-limit) to change it for all
terminals until the daemon exits.

# terrafin

Plan Terraform changes across workspaces, compare the saved plans and apply
only the ones you approve. Independent plans and applies can run in parallel.
Terrafin runs the Terraform CLI locally on macOS and Linux. This pre-release
terminal app takes its name from the terrapin.

![Timeline of six applies with two running and one queued. Dots mark time in the queue and solid lines show execution.](docs/images/timeline.png)

## Try it locally

From a checkout, use Go 1.26 or newer, Git, Make and an interactive terminal
with Terraform CLI 1.16.3 on `PATH`. Run `make demo`.

The demo creates three projects, a private home and local state under `/tmp`.
It applies the [built-in example](examples/demo/main.tf) to `api/dev`,
`api/prod` and `api/stage`. You need no cloud credentials.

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

Build from the checkout and put the binary on this shell's `PATH`.

```sh
make build
export PATH="$PWD/bin:$PATH"
terrafin --version
```

Change to a **trusted** project. Opening a workspace list can contact a
backend and read state. Even a plan can execute provider code with your
credentials. Protect your terminal and [local files](docs/architecture.md#storage).
Plans and backups can contain secrets. The [state cache](docs/adr/0007-state-cache.md)
stores addresses and metadata in plaintext.

| Command | Scope |
| --- | --- |
| `terrafin` | Current directory |
| `terrafin -a` or `terrafin --all` | Projects under the Git worktree root, or the current directory outside Git |
| `terrafin --resume` | Shared Runs without scanning a checkout |

Terminals using the same local daemon share runs, logs and pending reviews.
Each terminal keeps its own explorer, filters and credentials. Active work,
pending reviews or unresolved writes open Runs first. `q` detaches while
submitted work continues. Use `:projects` to return to a scanned checkout.
After `--resume`, select a run and press `Ctrl+L` to load its project.

| State location | Requirements |
| --- | --- |
| Local | Terraform's default layout or resolvable `path` and `workspace_dir` |
| S3 | Configured bucket and key with `use_lockfile` or DynamoDB locking |
| HCP Terraform or Terraform Enterprise | Existing workspace in Local execution mode, Terraform 1.16.3, [local credentials](docs/adr/0006-credentials-helpers.md) and inputs |

Terrafin selects [Terraform from your PATH](docs/architecture.md#terraform-cli-selection).
It adds `<CLI-workspace>.tfvars` when present. Check the workspace name,
variable file and backend location in the confirmation.

## Use the terminal

Press `?` for the focused pane's keys or `:` for commands.

- [Choose targets](docs/tui.md#choose-the-scope) with `Space` in the list.
  On a project, `p` plans **all** workspaces. Use `a` to
  [compare and approve](docs/tui.md#compare-and-apply) individual plans.
- Press `b` to [pick resource addresses](docs/tui.md#target-individual-instances)
  from state or from a pending plan, including new instances.
- Open [Runs](docs/tui.md#runs) with `:runs` or jump to an ID with `:runs #6`.
  Press `3` to read the log or `v` on a plan or apply to
  [follow resource progress](docs/tui.md#follow-a-run-graph).
- Press `Ctrl+G` to [explore dependencies](docs/tui.md#explore-graphs)
  for a target. Use `:modules` and `:providers` to
  [find consumers](docs/tui.md#trace-a-dependency) across projects.
- Use `s` on one workspace to [inspect state](docs/tui.md#state).
  If a write needs checking, [reconcile it](docs/tui.md#reconcile-an-interrupted-run)
  before retrying.

## Configuration

For the settings below, flags take precedence over environment variables,
then `~/.config/terrafin/config.yaml`, then defaults. The optional
[`keybindings` mapping](docs/tui.md#customize-shortcuts) is file-only and
applies when you next open a terminal.

```yaml
max-parallel: 10
lock-timeout: 30s
archive-after: 12h
log-retention-days: 30
nerd-font: false
```

| Flag | Environment | Effect |
| --- | --- | --- |
| `--max-parallel` | `TERRAFIN_MAX_PARALLEL` | Run slots when starting a new daemon |
| `--lock-timeout` | `TERRAFIN_LOCK_TIMEOUT` | How long Terraform waits for a state lock |
| `--archive-after` | `TERRAFIN_ARCHIVE_AFTER` | Delay after settlement. `0s` disables archiving |
| `--log-retention-days` | `TERRAFIN_LOG_RETENTION_DAYS` | Days to keep settled history |
| `--nerd-font` | `TERRAFIN_NERD_FONT` | Optional icons for this terminal. `--nerd-font=false` disables them |

Use positive limits and timeouts. The archive delay must be shorter than
[retention](docs/architecture.md#archive-and-retention). Each submission uses
the acting terminal's timeout, archive delay and retention. To change the
running daemon's limit, confirm [`:parallel 6`](docs/tui.md#change-the-run-limit).
The change affects every terminal until the daemon exits.

[Terminal guide](docs/tui.md) · [Architecture](docs/architecture.md) · [Decisions](docs/adr/README.md) · [Contributing](CONTRIBUTING.md)

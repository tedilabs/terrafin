# Product design

[Terminal guide](tui.md) · [Architecture](architecture.md) · [Decisions](adr/README.md) · [Verification](verification.md)

Terrafin is a Go terminal application for operators who run the same Terraform
code in several workspaces. Its central unit of review is the change to one
workspace. Its unit of scheduling is the state that change would write.

## The first workflow

A repository called `infra` has projects `apps` and `network`. The latter
has workspaces `default`, `dev` and `prod`.

1. From `infra/apps`, run `terrafin -a` and expand `network` in the tree.
2. Press `p` on the project. Check all three names and variable files, then
   start the plans. The terminal's existing Terraform selection stays untouched.
3. Use `:runs` to compare results. The default workspace has no changes.
   The other two have different changes.
4. Open review with `a`. Inspect and approve the two plans you want.
   Independent applies run concurrently. There is no apply for `default`.
5. Quit with `q`. Later run `terrafin --resume` from any directory, choose
   the session and inspect both logs. If one failed, fix the problem and
   replan that workspace alone.

## Startup and project discovery

| Invocation | Search scope | Initial view |
| --- | --- | --- |
| `terrafin` | Current directory only | Workspaces |
| `terrafin -a` or `terrafin --all` | Recursively from the Git worktree root, or the current directory outside Git | Projects |
| `terrafin --resume` | Existing sessions, without scanning the caller's path | Sessions, then the saved view |

A resume request cannot include `--all`. Canceling the picker or finding no
sessions leaves history untouched. Terrafin asks Git for the worktree root
with `git rev-parse --show-toplevel`, including in linked worktrees and
submodules. If Git is unavailable, the UI shows the fallback path.

- Single-project mode keeps the current directory visible and reports
  problems even if it contains no valid configuration.
- All-project mode includes the root and keeps descending after matches.
  Each directory containing a direct `.tf` or `.tf.json` file appears once.
  The scan skips hidden and editor backup configuration files, `.git`,
  `.terraform`, `terraform.tfstate.d` and directory symlinks.
- Explicit backends and `cloud` configurations identify projects. A directory
  without either may be a reusable module or a local root. It remains
  visible as a candidate, even under `modules` or `examples`. Confirm its
  role before using it as a root.
- Relative paths are sorted. A project can report a read or syntax error
  alongside valid siblings. An empty result shows the scope and a reload hint.
- The initial scan is static. Explicit local backends with the default
  workspace directory can preview names and counts. Previews grant no
  permission to execute. Opening a project loads its workspaces, which
  can initialize an isolated backend or make API requests. A failed
  lookup stops the action.

## Sessions, groups and runs

| Record | Meaning |
| --- | --- |
| Session | One invocation's scope, projects, run history and last view |
| Workspace | A named selection within a Terraform root module |
| Group | The targets confirmed together, with a separate result for each |
| Run | One attempt on one target, with an ID, status, times, log and any parent plan or retry |

A plan and its apply are distinct runs. Project actions such as formatting
run once per project. A retry preserves the old run and creates a new one.

New terminals create independent sessions even in the same directory.
Changing views keeps the same session ID. Closing the terminal detaches the
UI while submitted work continues. Review pauses until a user approves.
A clean detach remembers the current view, project, workspace, run and
timeline scope. The run table and timeline share a selection and filter
while switching views. Moving between groups follows the same workspace
when the next group contains it.
State details reopen at the workspace list. Resuming restores the original
paths and logs. A missing directory leaves history accessible. One terminal
can submit work per session. Other attached terminals can follow along
read-only. Once the controller leaves, a viewer may explicitly
[take control](tui.md#resume-or-take-control) without losing its place.

## Execution boundaries

Terraform and providers run on this computer for every supported backend.

| State location | Precondition |
| --- | --- |
| Local file | Resolved original state path |
| [S3](https://developer.hashicorp.com/terraform/language/backend/s3) | Explicit bucket and key, native `use_lockfile` or configured DynamoDB locking |
| [HCP Terraform or Terraform Enterprise](https://developer.hashicorp.com/terraform/cloud-docs/workspaces/settings) | Verified Local execution mode, `cloud` or `remote` configuration, Terraform CLI 1.16.3 |

For a `remote` backend with `workspaces.prefix = "network-"`, the explorer
and workspace list show `prod`. The full name `network-prod` remains
searchable and appears in the backend location and action confirmations.
Fixed-name mappings stay explicit, for example `default → network-prod`.
Supply [credentials](adr/0006-credentials-helpers.md)
and inputs locally. Remote, Agent, inaccessible and unknown modes cannot
run. The UI explains exclusions before confirmation. Terrafin leaves the
server's execution mode unchanged.

The CLI still loads its normal variable files and `TF_VAR_*` inputs.
Terrafin passes `<CLI-workspace>.tfvars` explicitly if present. In the
prefix example the additional file is `prod.tfvars`. For a fixed-name
`remote` backend the CLI name is `default`. If a workspace file appears
or disappears after loading the list, reload with `Ctrl+W` before planning.
Changes to its contents after submission invalidate the original input digest.

- The same plan, apply, refresh and destroy keys work on one workspace,
  a selection or an entire project. Expand the full list for project commands,
  including any rows hidden by a filter.
- Serialize jobs that use the same state across sessions. Keep Terraform's
  native locking enabled. [Manual unlock](adr/0004-remote-unlock.md) is a
  single-target recovery operation with its own confirmation.
- [Review saved plans](adr/0005-saved-plan-review.md) for normal,
  refresh-only and destroy changes. Approval is single-use. A failed
  or canceled run does not undo completed changes.
- Support address inspection, moves, removal from state and deletion of empty
  workspaces. Keep these separate from [destroying infrastructure](tui.md#state).

## Workspace inventory

Show the managed resource count and state serial alongside each loaded
workspace. A pending or unavailable count must look different from a verified
zero. Keep state freshness separate from the latest run result. Reuse
[validated state metadata](adr/0007-state-cache.md) across sessions and
request the OS key only when inspecting resource details.

## Configuration

**Explicit flags override environment variables, which override YAML and
then built-in defaults.** Merge per key. Startup intent (`--all` and
`--resume`) belongs to the invocation.

Example `~/.config/terrafin/config.yaml`

```yaml
max-parallel: 10
lock-timeout: 30s
log-retention-days: 30
```

| YAML | Environment | Flag | Default |
| --- | --- | --- | --- |
| `max-parallel` | `TERRAFIN_MAX_PARALLEL` | `--max-parallel` | 10 simultaneous runs per session |
| `lock-timeout` | `TERRAFIN_LOCK_TIMEOUT` | `--lock-timeout` | 30s for a backend lock |
| `log-retention-days` | `TERRAFIN_LOG_RETENTION_DAYS` | `--log-retention-days` | 30 days since session activity |

For example, `TERRAFIN_MAX_PARALLEL=2 terrafin -a --max-parallel 3` runs
up to three jobs across all projects in the session. Each Terraform process
controls its own resource graph with [`-parallelism`](https://developer.hashicorp.com/terraform/cli/commands/plan).
Terrafin leaves that setting alone. Initial workspace state checks have
their own limit of four per daemon.

A missing file uses defaults. Reject unknown or duplicate keys, non-positive
limits and malformed durations. Report the source and key without printing secrets.
Resume uses the saved settings and rejects conflicting execution flags.
Use [`:parallel N`](tui.md#change-the-run-limit) to update a running or
resumed session without changing defaults for future sessions.

## What carries over from pug

[pug v0.6.5](https://github.com/leg100/pug/blob/v0.6.5/README.md) supports
multi-selection and parallel tasks. Terrafin makes the project row an entry
point for comparing **all** its workspaces.

| Area | Scope |
| --- | --- |
| Explorer | Project tree, workspace reload, counts, filtering and selection |
| Commands | Init, upgrade, fmt, validate, workspace `.tfvars`, plans and applies |
| State | Inspect, move, forget, target and [plan a replacement](https://developer.hashicorp.com/terraform/cli/commands/taint) |
| Runs | Groups, logs, follow, cancel and retry |
| Navigation | Panel focus, contextual help and keyboard-first control |
| Later decisions | Arbitrary execution, editor integration, custom panel sizes, OpenTofu, Terragrunt and Infracost |

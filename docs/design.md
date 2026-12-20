# Product design

[Terminal guide](tui.md) · [Architecture](architecture.md) · [Decisions](adr/README.md) · [Verification](verification.md)

Terrafin is a Go terminal application for operators who run the same Terraform
code in several workspaces. Its central unit of review is the change to one
workspace. Its unit of scheduling is the state that change would write.

> This guide describes the current release. The
> [shared Runs proposal](#shared-runs-and-automatic-archiving) describes
> a possible replacement for sessions.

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

## Shared Runs and automatic archiving

**Proposed in [ADR 0008](adr/0008-shared-runs.md).** The current release
still uses [sessions](#sessions-groups-and-runs). The commands and settings
in this section are design examples. The current binary rejects the new
configuration key and flag.

### Return to work from any directory

An operator starts three plans from `infra/network`, presses `q` and opens
Terrafin from `apps/api` while two plans are still running. The new
terminal shows all three runs and their logs. The explorer stays in
`apps/api`. The operator can check a failure without finding the original
terminal or remembering a session ID.

- `terrafin` and `terrafin -a` keep their existing project discovery scope.
  If anything is queued, running, canceling, awaiting review or needs
  reconciliation, open **Runs** first. Otherwise open Workspaces or Projects
  as usual. Show counts for active runs, reviews, checks and recent failures
  at the top of every view. Opening Runs never scans other checkouts.
- `terrafin --resume` opens Runs directly, even in an empty directory. It
  skips project discovery. The session picker, controller claim and session
  IDs disappear. Keep `:sessions` as a compatibility alias for `:runs`
  during the transition. The command bar offers `:runs` for both current
  and archived work. Omit the old alias from completion.
- `q` detaches this TUI. Submitted work continues. Filters, cursors,
  marks and unfinished confirmations belong to the terminal that opened them.

### Find the run that needs attention

```text
 Runs · All projects             1 running / 10    1 review    1 check
    RUN    GROUP   TARGET              ACTION    STATUS        ELAPSED
  > #106   G106    network/prod        apply     check            2m18s
    #105   G104    api/stage           plan      running            14s
    #104   G104    api/dev             plan      review              9s
    #103   G103    network/dev         state     succeeded           3s

 #106   /work/infra/network   prod   ·   State outcome uncertain
 Verify processes, state and locks before acknowledging this run.
 :runs   / Filter   /archived History   t Timeline   3 Log   ? Keys
```

**Runs** covers all projects served by the local daemon for this OS user.
Keep a short distinguishing path for duplicate names. Show the full source
path, workspace and backend location in details and before any action.
A filter changes the rows in this terminal only. Keep counts of hidden
active runs, reviews and checks visible. Clearing the filter reveals them.

If a project plan touches a state with an uncertain write, start **zero**
plans. Let the operator press `Enter` in the error dialog to jump to
the blocking run, even outside the current project. For example, show
“Plan blocked for network/prod. Enter to inspect interrupted apply #106.”
An interrupted read-only inspection with no recovery evidence leaves the
project available. See [recovery](architecture.md#cancellation-and-interrupted-work).

### Filter archived runs

Open `:runs`, focus the list with `2` and type `/archived`. Press `Enter`
to keep the filter. The same table and timeline show archived runs with
their original results. Details include the archive time. Press `Esc` on
the list to clear the filter and return to current work.

| Runs filter | Matching rows |
| --- | --- |
| Empty | All unarchived runs, including work in progress and recent results |
| `/failed` | Unarchived failures |
| `/archived` | All archived runs |
| `/archived failed` | Archived failures |
| `/archived network/prod` | Archived runs for the matching target |

The filter recognizes `archived` at the start of the query, followed by
whitespace or the end of the input. For example, `/archived-api` still
searches current work. The remaining text uses the usual case-insensitive
substring search. While editing, `Ctrl+U` clears the input and `Esc`
restores the previous filter and selection. With the log focused (`3`),
`/` searches log lines only. Logs remain readable if a checkout is missing.

- Keep the filter visible when switching between the table and timeline
  with `t`. Show the number of group members hidden by the filter.
  Press `*` to compare all matching runs across groups.
- When following a retry with `<` or `>`, adjust the archive filter to
  reveal the linked run. Keep the search text if it still matches.
- Keep the selected log open if its run is archived while being read.
  Label it **Archived**. Never move a pending action to the next row.
  Archived runs are read-only. Start fresh work from the target project.

### What moves to the archive

Keep the original result, logs and links on every run. Archiving cannot
revive a saved plan, release a lock or resolve a check.

| Run | When the default 12-hour clock starts |
| --- | --- |
| Queued, running or canceling | Wait for a final result and any required follow-up. |
| Plan or state preview awaiting review | Wait until it is consumed, discarded, invalidated or expires. |
| Uncertain write or outstanding recovery | Wait for explicit reconciliation, however old the run is. |
| Other completed work | Use the finish time, including clean, failed, canceled and interrupted outcomes. |

A failed plan completed at 09:00 enters the archive at 21:00. A write
that failed at 09:00 and was verified at 16:00 stays visible until 04:00
the next day. Both runs keep 09:00 as their finish time.

### Proposed configuration

```yaml
archive-after: 12h
```

Set `--archive-after 90m`, `TERRAFIN_ARCHIVE_AFTER=90m` or
`archive-after: 90m` in `~/.config/terrafin/config.yaml`, in descending
order of precedence. Use `0s` to disable automatic archiving. Reject
negative or malformed durations. A positive delay must be shorter than
the configured history retention period.

Each run keeps the delay in effect when it was submitted. Changing a
default affects future submissions. Opening another terminal cannot
change the archive time of an existing run. Show the scheduled time or
**Auto-archive off** in run details. The existing 30-day default for log
retention is a separate deletion policy. Disabling archiving does not
disable retention.

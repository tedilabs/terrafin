# Product design

[Terminal guide](tui.md) · [Architecture](architecture.md) · [Decisions](adr/README.md) · [Verification](verification.md)

Terrafin is a Go terminal application for operators who run the same Terraform
code in several workspaces. Its central unit of review is the change to one
workspace. Its unit of scheduling is the state that change would write.

Every terminal connected to the same local daemon can see and act on
[shared Runs](#shared-runs-and-automatic-archiving). Each terminal chooses
its own project scope and uses its own credentials.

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
5. Detach with `q`. Later run `terrafin --resume` from any directory to
   inspect both logs. If one failed, open the recorded project with
   `Ctrl+L`, fix the problem and replan that workspace alone.

## Startup and project discovery

| Invocation | Search scope | Initial view |
| --- | --- | --- |
| `terrafin` | Current directory only | Workspaces |
| `terrafin -a` or `terrafin --all` | Recursively from the Git worktree root, or the current directory outside Git | Projects |
| `terrafin --resume` | No project scan | Runs |

Before scanning, offer to [restart an older daemon](tui.md#restart-an-older-daemon).
Keep the current daemon by default. After a restart, use the original
invocation's scope, settings and credentials. Preserve [saved plans](adr/0013-recover-saved-plans.md)
across compatible restarts and require a fresh inspection before approval.
Show the active blockers and a separate count of saved plans. Offer a
[confirmed force restart](adr/0014-forced-restarts.md) both before and
during the wait. Never force an exit based on elapsed time.

Live jobs, reviews and unresolved writes take precedence over the usual
initial view. A resume request cannot include `--all`. During discovery
Terrafin asks Git for the worktree root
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

## Projects, groups and runs

| Record | Meaning |
| --- | --- |
| Project | A Terraform root module in a particular checkout |
| Workspace | A named selection within a Terraform root module |
| Group | The targets confirmed together, with a separate result for each |
| Run | One attempt on one target, with an ID, status, times, log and any parent plan or retry |

A plan and its apply are distinct runs. Project actions such as formatting
run once per project. A retry preserves the old run and creates a new one.

The daemon assigns each run a permanent number. The first run in a group
provides its group number. A confirmation that spans multiple workspaces
creates one group. Each apply points to the specific plan the operator
reviewed. A retry has a new number and points to the previous attempt.

The run table and timeline share a selection and filter in this terminal.
Press `v` to [follow a single run](tui.md#follow-a-run-graph) by resource.
The graph stays on that run even if it leaves the active filter.
Moving between groups follows the same workspace when possible. Detaching
closes the explorer and discards unfinished selections. Submitted jobs
continue. A second terminal can [open shared Runs](tui.md#open-shared-runs)
even if it cannot open the original directory.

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
or disappears after loading the list, reload with `Ctrl+L` before planning.
Changes to its contents after submission invalidate the original input digest.

- [Terminal shortcuts](adr/0011-terminal-shortcuts.md) follow the focused pane.
  [Explorer actions](adr/0015-explorer-actions.md) target its highlighted node.
  The list owns multi-selection and details remain read-only.
- The same plan, apply, refresh and destroy keys work on one workspace,
  a selection or an entire project. Expand the full list for project commands,
  including any rows hidden by a filter.
- Serialize jobs that use the same state across terminals. Keep Terraform's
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
zero. Keep state freshness separate from the latest run result. When a new
plan finishes, show its outcome alongside a link to any earlier pending
review. A warning about different snapshots is advisory. Verify live inputs
before accepting the batch. Reuse
[validated state metadata](adr/0007-state-cache.md) across terminals and
request the OS key only when inspecting resource details.

## Module inventory

[Modules](tui.md#browse-modules) shows which projects and workspaces
could use a dependency before a version change. Follow local and installed
modules recursively. Group calls by source and declared version. Count each
workspace once in that group and keep every call path in details.
Scope the result to the current checkout, a directory
subtree or an exact project. Preview the destination of `:workspaces` and
honor an explicit project scope. If a broader scope excludes the prior
project, ask the user to select a project before loading any workspace.
Keep partial counts visible while remote names are unknown. [ADR 0010](adr/0010-module-inventory.md) defines consumer identity.

## Provider inventory

[Providers](tui.md#browse-providers) uses the same scope and consumer rules.
Group requirements by provider address and declared version constraint.
Compare each group with the stable registry release and highlight differences
between projects' lock selections. Keep exact selections and aliases beside
the consuming workspaces in details. [ADR 0016](adr/0016-provider-inventory.md)
defines which references count and how missing locks appear.

Both views label references from a project root **EXPLICIT** and those
from its descendants **IMPLICIT**. A single group can carry both labels.
Search by type or call path to follow a dependency back to its consumers.
Report missing packages and stale installations while preserving readable
branches. [ADR 0017](adr/0017-transitive-dependencies.md) defines the traversal
and the limits of a static inventory.

## Dependency graphs

Press `Ctrl+G` on a target to [explore its connections](tui.md#explore-graphs).
The viewer keeps the calling pane, selection and filters. Use `Tab` and
`Shift+Tab` to move between graphs for that target. Use `v` to switch
between direct neighbors and the full node list. Graphs open by shortcut
only. They never schedule a run.

**Links** and **Resources** answer complementary questions. Links traces
which workspaces supply state and which consumers read it in the loaded
scope. Resources follows Terraform's dependency graph for the selected
configuration. One block can produce zero or many instances.
**Modules** follows declarations from parent to child. **Plan** shows
instance changes from a specific pending review. A review remains subject
to its original inspection, expiry and approval rules.

See [ADR 0018](adr/0018-dependency-graphs.md) for the data sources and
safety boundaries. Open the [graph research and mockups](graph-options.html)
locally to compare rendering options and CLI versions.

## Configuration

**Explicit flags override environment variables, which override YAML and
then built-in defaults.** Merge per key. Startup intent (`--all` and
`--resume`) belongs to the invocation.

Example `~/.config/terrafin/config.yaml`

```yaml
max-parallel: 10
lock-timeout: 30s
archive-after: 12h
log-retention-days: 30
nerd-font: false
```

| YAML | Environment | Flag | Default |
| --- | --- | --- | --- |
| `max-parallel` | `TERRAFIN_MAX_PARALLEL` | `--max-parallel` | 10 simultaneous runs across terminals |
| `lock-timeout` | `TERRAFIN_LOCK_TIMEOUT` | `--lock-timeout` | 30s for a backend lock |
| `archive-after` | `TERRAFIN_ARCHIVE_AFTER` | `--archive-after` | 12h after settlement |
| `log-retention-days` | `TERRAFIN_LOG_RETENTION_DAYS` | `--log-retention-days` | 30 days after settlement |
| `nerd-font` | `TERRAFIN_NERD_FONT` | `--nerd-font` or `--nerd-font=false` | Off for each terminal |

For example, `TERRAFIN_MAX_PARALLEL=2 terrafin -a --max-parallel 3` starts
a new daemon with three slots. An existing daemon keeps its current limit.
Confirm [`:parallel N`](tui.md#change-the-run-limit) to change it until the
daemon exits. Each Terraform process controls its own resource graph with
[`-parallelism`](https://developer.hashicorp.com/terraform/cli/commands/plan).
Terrafin leaves that setting alone. Initial workspace state checks have
their own limit of four per daemon.

[Nerd Font icons](tui.md#read-the-status-bar) apply only to the client.
They never change the daemon or another terminal.
All startup modes accept execution settings. Each submission uses the acting
terminal's lock timeout, [archive delay](#archive-delay) and retention.
A missing file uses defaults. Reject unknown or duplicate keys, non-positive
limits and malformed durations. Report the source and key without printing secrets.

## What carries over from pug

[pug v0.6.5](https://github.com/leg100/pug/blob/v0.6.5/README.md) supports
multi-selection and parallel tasks. Terrafin makes the project row an entry
point for comparing **all** its workspaces.

| Area | Scope |
| --- | --- |
| Explorer | Browse the project tree, see counts, reload names and act on a workspace or its entire project |
| Commands | Init, upgrade, fmt, validate, workspace `.tfvars`, plans and applies |
| State | Inspect, move, forget, target and [plan a replacement](https://developer.hashicorp.com/terraform/cli/commands/taint) |
| Runs | Groups, logs, follow, cancel and retry |
| Navigation | Panel focus, contextual help and keyboard-first control |
| Later decisions | Arbitrary execution, editor integration, custom panel sizes, OpenTofu, Terragrunt and Infracost |

## Shared Runs and automatic archiving

[ADR 0008](adr/0008-shared-runs.md) records the decision to share history
and the [upgrade procedure](architecture.md#upgrading-from-sessions) explains
the one-time conversion of existing databases.

### Return to work from any directory

An operator starts three plans from `infra/network`, presses `q` and opens
Terrafin from `apps/api` while two plans are still running. The new
terminal shows all three runs and their logs. The explorer stays in
`apps/api`. The operator can check a failure without finding the original
terminal or remembering a session ID.

- `terrafin` and `terrafin -a` keep their existing project discovery scope.
  If anything is queued, running, canceling, awaiting review or needs
  reconciliation, open **Runs** first. Otherwise open Workspaces or Projects
  as usual. Opening Runs never scans other checkouts.
- `terrafin --resume` opens Runs directly, even in an empty directory. It
  skips project discovery. The command bar offers `:runs` for both current
  and archived work. `:runs #12` selects a retained ID across filters,
  groups and archive pages. The old `:sessions` alias still opens Runs but
  stays out of completion.
- `q` detaches this TUI. Submitted work continues. Filters, cursors,
  marks and unfinished confirmations belong to the terminal that opened them.

### Find the run that needs attention

Keep a Powerline-style status bar at the bottom of every view, including
during search, command entry, help and confirmation. Put the view name at
the far left and the discovery scope immediately after it. Use `All projects`
for shared Runs. The right side shows the total retained run count, open
issues, reviews, queued and running jobs, and the shared limit. Show only
nonzero counts for checks, failures, reviews and the queue. Use compact
symbols as space runs out. Show the client build beside `terrafin` in the
header. Keep a blank column between the explorer and the main pane and a
blank row between the list and details. Give each pane its own border.
Place `? Help` at the right end of the shortcut row above the status bar.
Show commands on `:`.

```text
 terrafin  dev-0123456
 4 ALL [5 OPEN] 6 ARCHIVED │ 7 ACTIVE  8 REVIEW  9 ISSUES │ w Time  x Action 0 ↺

    RUN    GROUP   TARGET              ACTION    STATUS        ELAPSED
  > #106   G106    network/prod        apply     check            2m18s
    #105   G104    api/stage           plan      running            14s
    #104   G104    api/dev             plan      review              9s
    #103   G103    network/dev         state     succeeded           3s

 #106   /work/infra/network   prod   ·   State outcome uncertain
 Verify processes, state and locks before acknowledging this run.
 t Timeline    3 Log    / Filter    : Views                               ? Help
 RUNS ▶ All projects ▶ #106    4 runs 1 check 1 review 1 running  :parallel 10
```

**Runs** covers all projects served by the local daemon for this OS user.
Keep a short distinguishing path for duplicate names. Show the full source
path, workspace and backend location in details and before any action.
A filter changes the rows in this terminal only.

If a project plan touches a state with an uncertain write, start **zero**
plans. Let the operator press `Enter` in the error dialog to jump to
the blocking run, even outside the current project. For example, show
“Plan blocked for network/prod. Enter to inspect interrupted apply #106.”
An interrupted read-only inspection with no recovery evidence leaves the
project available. See [recovery](architecture.md#cancellation-and-interrupted-work).

### Quick Filter in Runs

Place a **Quick Filter** row directly below the screen header while the
Runs list has focus. Give the log or explorer those rows when focused.
Each terminal opens on **OPEN**. Keep four independent groups in the table
and timeline. A run must match every group. Within a multi-select group,
any selected value matches. An empty group places no restriction.

| Group | Keys | Behavior |
| --- | --- | --- |
| Scope | `4` ALL, `5` OPEN, `6` ARCHIVED | Select one. OPEN includes recent completions. Archived runs retain their outcome and archive time |
| Status | `7` ACTIVE, `8` REVIEW, `9` ISSUES | Toggle queued, running or canceling work, pending reviews and failed or unresolved work. ISSUES also finds archived failures |
| Activity | `w` then `1`–`6` | Choose one rolling interval of 15m, 30m, 1h, 3h, 12h or 1d. `0` in this picker removes the time limit |
| Action | `x` then `1`–`3` | Toggle Plan, Apply and Destroy by the displayed action. `0` clears this group. `Enter` accepts the draft and `Esc` cancels it |

Queued, running and canceling jobs count as active now. For other runs
use the latest review decision, recovery confirmation or finish time.
Fall back to start or submission time when necessary. A run leaves the
window exactly at the cutoff. Archiving, filtering and reading logs do
not move it back into the window.

Press `0` on the list to restore OPEN with no status, activity or action
restriction. Keep text search, sort and timeline scope. Use `1`–`3` to
focus panels outside the pickers. Reserve Shift + letter shortcuts for
column sorting. Use `I`, `G`, `T`, `A` and `S` for ID, group, target,
action and status. Repeat to reverse the order.

Use brackets and contrasting text to mark selections even without color.
Fit the controls on one row at 80 columns. Below 80, wrap between scope
and status. Let each picker use the same rows with its own shortcuts.
Show global activity counts even when the chosen filter hides those rows.

**`/` always searches literal text.** It matches a case-insensitive
substring of the run label, action, status, run ID or group ID. It has
no keywords. For example, `/archived` matches a project named `archived-api`
within the selected scope. In the log panel it searches only the selected log.

For example, press `6`, type `/network/prod` and press `Enter` to search
archived work for that target. Press `5` to see the same search in OPEN.
Press `Esc` in the list to clear the text without changing the Quick Filter.
While editing, `Esc` restores the prior query and selection. Digits in
queries, commands and confirmations remain input.

- Keep all filters and the selected run ID when switching layouts with
  `t`. Press `*` to compare matching runs across groups. Show an empty
  result with a hint to clear the text, widen the group or reset the filters.
- When following a retry with `<` or `>`, keep the current filters if the
  destination is visible. Otherwise relax only the groups or text that
  exclude the destination. Widen the scope to ALL when needed.
- Preserve the selected log if its run ages out of OPEN while being read.
  Label it **Archived**. Never move a pending action to the next row.
  Archived runs are read-only. Logs stay accessible without the checkout.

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

### Archive delay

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

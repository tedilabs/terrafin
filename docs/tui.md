# Terminal guide

[Try the demo](../README.md#try-it-locally) · [Configuration](../README.md#configuration) · [Architecture](architecture.md)

[Scope](#choose-the-scope) · [Targets](#target-individual-instances) · [Review](#compare-and-apply) · [Runs](#runs) · [Dependencies](#trace-a-dependency) · [Graphs](#explore-graphs) · [State](#state) · [Recovery](#reconcile-an-interrupted-run) · [Shortcuts](#customize-shortcuts)

## Navigate

Press `?` for keys in the focused pane. Press `:` to open the command box
below the header. Suggestions appear below the input after the first
character and disappear when you clear it. Use `↑`/`↓` to cycle, `Tab` to
complete a name and `Enter` to run it. Switch views with `:projects`,
`:workspaces`, `:runs`, `:modules`, `:providers` or `:config`. Allow 38×9 cells
for navigation and at least 48×14 for review.

| Key | Action |
| --- | --- |
| `1`, `2`, `3` | Focus the explorer, list or details. `Tab` and `Shift+Tab` cycle panes |
| Arrows or `j` / `k` | Move one row. `h` / `l` collapse and expand in the explorer |
| `g`, `End`, `PgUp`, `PgDn` | Jump to the start or end, or move a page. `Ctrl+U` / `Ctrl+D` move half a page |
| `/` | Filter by literal text, ignoring case. The filter appears at the top right of its pane. `Enter` keeps it and `Esc` cancels editing |
| `Ctrl+R` | Rescan this terminal's project scope |
| `Ctrl+L` | Reload workspaces or state. From Runs, open the recorded project |
| `Esc` | Back out one step. In a list, clear marks before the filter |
| `q` | Close an overlay or detach from the main screen. Submitted work continues |

The status bar counts runs across all terminals, including hidden rows.
On narrow screens `Σ` counts retained runs, `…` queued jobs, `○` reviews,
`×` failures, `!` unresolved writes and `●` running jobs against the limit.
Press `?` for the Nerd Font equivalents.

### Copy text

Drag with the left mouse button inside a pane. Selection stays in that
pane, even across borders. Press `y` to copy the highlighted text or
`Esc` to clear it. Releasing the button leaves the clipboard untouched.

The visible text stays still while runs and the status bar keep updating.
Copying or clearing the selection resumes the view. Resizing clears it.
Only visible lines are copied, including line wraps and indentation.
Check raw output for secrets before copying.

Copy uses OSC 52. Your terminal and any multiplexer must allow clipboard
writes. If you prefer native selection, run `terrafin --mouse-copy=false`
or set `mouse-copy: false` in [configuration](../README.md#configuration).

### Inspect runtime settings

Open `:config` to compare every `config.yaml` key, including individual
[shortcuts](#customize-shortcuts) such as `keybindings.plan`. Press `Enter`
for the full description, flag and environment variable or the views that
use a shortcut. Try `/env_var` to find environment overrides or
`/keybindings.` to browse shortcuts.

Press `Shift+K` to sort by key or `Shift+S` to sort by source. Both start
in alphabetical order. Press the same shortcut again to reverse the order.
Within each source, keys stay in alphabetical order. On narrow screens,
sorting by source shows **Source** in place of **Effective**. Press `Enter`
to see both.

**Source** shows the winning input, even if it equals the default.
Precedence is `CLI_OPT`, `ENV_VAR`, `CONFIG_FILE`, then `DEFAULT`.
This view is read-only. Reopen Terrafin to pick up file or environment changes.

`max-parallel` follows the running daemon. The details show this terminal’s
request if it differs. A confirmed [`:parallel` change](#change-the-run-limit)
appears as `RUNTIME` in every terminal. `DAEMON` means an older daemon
reports the limit without its source.

## Choose the scope

Planning or reviewing a project covers **every workspace** in that project,
including filtered rows. To plan a subset, press `Enter` on the project
and select workspaces in the list.

The project confirmation popup lists **Project**, **Workspace** and
**Plan**. Workspace uses the short Terraform CLI name. Terrafin starts
`new` plans, reuses `saved` plans by run ID and skips `blocked` workspaces.
Warnings stay visible in both views.

Press `i` to check the state location and any workspace-specific
`.tfvars` file. This shows which remote workspace `default` maps to,
which S3 bucket and key a workspace uses or where local state lives.
Press `i` again to return to the summary.

Scroll with `↑`/`↓` or `PgUp`/`PgDn`. `Esc` returns to your selection.
`Tab` focuses the button and `Enter` confirms. This step never applies a plan.

- In the **list** (`2`), actions use marked rows or, with no marks, the
  cursor. `Space` toggles one row and `Ctrl+A` selects all visible rows.
  Check marks after filtering. If a reload changes a marked target, clear
  the selection and choose again.
- In the **explorer** (`1`), actions use the highlighted node regardless
  of list marks. Press `p` on a workspace to plan just that workspace,
  or `h` then `p` to plan its parent project. `2` restores the list selection.
  Press `/` on a project to filter projects, or on a workspace to filter
  only its siblings and itself. `Enter` keeps the explorer filter. `Esc`
  while editing restores the previous filter and highlighted node. Press
  `Esc` after accepting to clear the filter. List marks stay intact.

| Action in Projects or Workspaces | Key |
| --- | --- |
| Start fresh plans | `p` |
| Review normal, destroy or refresh-only plans | `a`, `d` or `r` |
| Prepare destroy plans without opening review | `:destroy-plan` |
| Inspect one workspace's state | `s` or `Enter` on its row |
| [Pick instances](#target-individual-instances) in one workspace | `b` |
| Initialize or upgrade dependencies in the checkout with the backend disabled | `i` or `u` |
| Format files in place or validate an isolated copy | `:fmt` or `v` |

A single unmarked workspace can start planning immediately. For marked
workspaces, check the selection, then press `Tab` and `Enter`. A failed
project lookup stops the group. Check that each [candidate](architecture.md#discovery-and-credentials)
is a root module. Maintenance runs once per project. Init and upgrade can
change `.terraform` and `.terraform.lock.hcl`.

## Read the workspace list

![Workspaces after two applies. Five managed instances span four workspaces, with two plans still in review.](images/workspaces.png)

`*` marks Terraform's current workspace. For a `remote` backend prefix
such as `network-`, the list shows `prod`. Search by either `prod` or
`network-prod` and check the full server name in the confirmation.

- **Managed** counts current managed instances across modules, excluding
  data sources and deposed instances. `≥12` means at least 12 verified.
  A dash means unknown. Missing state has zero instances and no **Serial**.
- **State** shows `cached` when the backend version matches or `busy` when
  a write could change it. Reload with `Ctrl+L` after external changes.
- **Run** and **Result** show recent activity. An older plan may still
  await review. Find its ID in workspace details.

[Inventory checks](adr/0007-state-cache.md) read at most 64 MiB per state.
For S3, automatic counts support environment credentials, shared profiles
and a simple `assume_role` with `role_arn` and optional `session_name`.
Unsupported options such as inline credentials or external IDs can leave
counts unknown. Use `s` to request an explicit Terraform read.

## Target individual instances

Press **`b`** to open Targets for one workspace.

![Plan 3 for api/prod has one new instance. The central replica is selected before it exists in state.](images/targets.png)

| Start from | Available addresses |
| --- | --- |
| A workspace in the list or explorer | Existing instances from a State read |
| State | Existing instances with the current filter and marks |
| A pending plan or destroy plan in Runs or comparison | Planned changes, including new instances absent from state |

1. Search with `/` by address, status or change. Try `/+ create` for additions
   or `/replace` for either replacement order. State and Targets shorten long
   instance keys for display. `Enter` in Targets reveals the full address.
2. Mark at least one row. `Space` toggles a row and `Ctrl+A` adds visible
   rows. **Marks persist across searches.** Check the hidden count.
   `0` clears all marks. `Esc` clears the filter before closing Targets.
3. For a move (`→`), search either address and press `Enter` to see both.
   Selecting the row targets both addresses. A targeted destroy keeps
   that pair. Select every required move explicitly or review a full plan.
4. Press `p` for a fresh plan, `a` to review changes or `d` to review
   destruction. The confirmation lists hidden marks first. **From plan**
   describes the original change. A new plan can differ, especially for a
   destroy request. Check all addresses, then confirm with `Tab` and `Enter`.

Picking addresses leaves the original plan in Runs and grants no approval.
Review can reuse the latest matching attempt only if it is pending for the
same workspace, operation and address set. New plans use current inputs.

Reserve [Terraform targeting](https://developer.hashicorp.com/terraform/cli/commands/plan#resource-targeting)
for exceptional cases. Terraform can include dependencies and omit other
changes. Check **Additional changes** and review the complete saved plan.
Run a full plan after applying.

## Compare and apply

![Review with only api/dev and api/stage included for one update and one addition.](images/review.png)

1. In Projects or Workspaces, `a`, `d` and `r` reuse matching pending plans
   and prepare missing ones. In Runs, `a` on a plan opens its original
   group, including filtered rows. **No plans are preselected.**
2. Move between pending plans with `[` and `]`. Press `Enter` to inspect
   each saved plan in the approving terminal. Check warnings, outputs,
   replacements and forgotten bindings. A `state change` can have zero
   resource actions. On a failed row, press `o` to diagnose it. `Esc` returns
   to the same comparison with the inspected and included plans intact.
   Reading output never marks a plan as inspected.
3. Press `Space` to include the plan or `Esc` to return. `Space` toggles
   any inspected row. Only **Destroy** plans require typing. Enter the
   displayed `<project>/<workspace>` (for example, `api/dev`), then press
   `Tab` and `Enter`. Other plans can still delete or replace objects or
   forget bindings. Check the warnings and counts before submitting.
4. Press `Tab` to check the included IDs, state locations, inputs and
   combined changes. Long names are abbreviated beside the per-plan counts.
   Scroll down to check the full paths. `Esc` returns to comparison.
   **`Enter` submits the selected applies without another Terraform prompt.**

A [saved plan](adr/0005-saved-plan-review.md) lasts up to one hour and can
be used once. Unselected plans stay pending until discarded, invalidated
or expired.

### Quick apply

In the Runs table or timeline, highlight a **Plan** in `review` and press
**`Ctrl+Y`** to apply that saved plan immediately. The title shows the run
ID. Other plans in the group stay unselected. If this terminal hasn't
loaded the project, confirm **Load & apply** first.

**There is no review or final prompt.** This applies every change in the
file, including deletions, replacements, forgotten bindings and any extra
changes in a targeted plan. Use `Enter` to inspect first or `a` to compare.
Destroy, refresh-only, explicit `-replace` and state operations keep their
review steps. The same expiry, input, credential and state checks apply.

### If approval fails

A failed preflight starts **no applies**. Press `Esc` to return to comparison.
If a local workspace, state file or saved plan changed, check the highlighted
ID. Press `Space` to exclude that plan and review the others. Replan the
affected workspace. One edited `.tfvars` can affect every plan in its project.
For `Review kept`, restore the original environment and credentials or replan.

After approval, check each result separately. Terraform checks remote state
at apply. A concurrent write can still invalidate a plan. Failed or canceled
applies leave completed changes in place.

## Runs

![Run 6 applies plan 4 to api/stage. The log records the new replica and final outcome.](images/runs.png)

### Open Runs

Run `terrafin --resume` from any directory. Logs remain readable without
the checkout. Check the recorded path before pressing `Ctrl+L` to load
workspaces with this terminal's credentials. State inspection results
belong to the original connection.

Each plan, apply or retry has its own ID (`#6`). Targets submitted together
share a group (`G5`). `<` visits the parent and `>` follows a retry or apply.

### Find a run

Use `:runs #6` to open a retained ID, including an archived one.
`/` searches paths, workspaces, actions, statuses, run IDs and groups.
Focus the list with `2` to use quick filters in the table or timeline.

| Filter | Keys |
| --- | --- |
| Scope | `4` ALL, `5` OPEN (default), `6` ARCHIVED |
| Status | Toggle `7` ACTIVE, `8` REVIEW or `9` ISSUES for failures and unresolved writes |
| Recent activity | `w` then `1`–`6` for 15m, 30m, 1h, 3h, 12h or 1d. `w 0` clears it |
| Action | `x` then toggle `1` Plan, `2` Apply or `3` Destroy. `Enter` accepts, `Esc` cancels |
| Reset | `0` restores OPEN while keeping text, sort and timeline group |

A run must match at least one option in each active filter. To find archived
failed applies, press `6`, `9`, `x`, `2`, `Enter`. A destroy plan appears under
Destroy and its execution under Apply.

![Quick filters and a text search narrow six runs to the pending api/prod plan.](images/run-filters.png)

Active jobs always count as recent. Other runs use completion or a later
review decision or reconciliation. OPEN includes recent completions.
[Archived runs](architecture.md#archive-and-retention) are read-only and
show as `A#6` in ALL.

Sort by ID, group, target, action or status with `I`, `G`, `T`, `A` or `S`.
Repeat to reverse. `f` finds the next failure or unresolved write in the group.

For a failed plan or apply, press `o` (**Diagnose**) to read Terraform's
explanation. The journal shows a short reason and the source location
when available. Consecutive identical errors at the same location appear
once. [Terraform output](#read-terraform-output) retains the individual
diagnostics, which can include private values.

### Compare timing

Press `t` to toggle the selected group's [timeline](../README.md).
Dots show queue time, lines show execution and triangles mark running jobs.
**Peak** counts the most jobs running at once. In a single **OPEN** group,
filters narrow the lanes. When the summary says **Group**, its counts, time
axis and peak still cover all open runs in that group, even after the last
active job finishes. Other views summarize the loaded matches.

Press `[` or `]` to jump between matching groups without clearing filters.
Press `*` to compare groups. Look for **GROUP** beside the run ID, or read
the selected run's group below the chart on a narrow screen.

### Follow a run graph

Press **`v`** on a plan or apply in the table or timeline. The graph follows
that ID across filters and replays recorded events after resume.

- On a plan, `?` marks a block with no reported instance yet.
- On an apply, `○` means waiting, `▶` running, `✓` complete and `×` failed
  or incomplete. A final `?` means no conclusive result. Replacements need
  both creation and deletion. If the plan summary is missing, only recorded
  events appear.
- Lines show block references. They can omit links and cannot predict
  execution order. Use [`Ctrl+G`](#explore-graphs) for dependencies in a
  pending plan.

`j` or `k` pauses follow and selects an instance. `f` toggles follow.
`Enter` or `i` shows timing, changed field names and references. `/` filters
the graph. `o` opens output for the same run. Close it to return to the graph.
`Esc` steps back, `v` returns to Runs and `t` opens the timeline.
[Review the plan](#compare-and-apply) to inspect values.

### Read Terraform output

Press `o` in the table, timeline, log or run graph, or on a failed plan in
comparison. **Terraform output** shows Terraform's own messages, diagnostic
details and the saved plan diff when available. Press `o` again to switch
between text and **Raw output**. Raw shows stdout and stderr from the
original commands, including the
[JSON lines](https://developer.hashicorp.com/terraform/internals/machine-readable-ui)
emitted by `plan -json` and `apply -json`. Opening this view never reruns
Terraform or counts as [reviewing a plan](#compare-and-apply).

- Use `j` or `k` to scroll, `g` for the start and `End` to follow new output.
  Scroll past a page edge to load older or newer lines. `/` filters the
  loaded page and stays active across pages.
- `Esc` clears the filter, then returns to the previous view. `q` closes the viewer.
- **Output can contain secrets.** Every terminal connected to the daemon
  can request it. Check the label at the bottom of the viewer.

**Encrypted** output survives daemon restarts for up to 24 hours after the
command ends, subject to the [256 MiB storage limit](architecture.md#terraform-output).
Use `terrafin --resume` to reopen Runs. If the OS keyring is locked, restore
access and restart the daemon before reading saved files. **Memory only**
output is temporary and disappears when the daemon exits. `3` always opens
the separate run journal.

### Act on one run

| Key | Action |
| --- | --- |
| `3` | Open the log. `/` filters entries, scrolling up pauses follow and `End` resumes it. `2` returns to the list |
| `Enter` | Inspect a pending plan or state preview. `a` on a plan opens [group review](#compare-and-apply) |
| `Ctrl+Y` | [Quick apply](#quick-apply) the highlighted Plan in review immediately |
| `c` | Discard one review, remove one queued job or request cancellation. Verify the ID and status. Wait for the result and check state before retrying |
| `r` | Retry a failed, canceled or interrupted run after [reconciliation](#reconcile-an-interrupted-run), or open its active retry |

Retrying an apply prepares a fresh plan for review. For instance edits,
`r` reloads State so you can select again. Use `:unlock` for lock recovery.

### Change the run limit

Type `:parallel 6` and press `Enter`. Verify the change and press `Tab` then
`Enter` to confirm for **all terminals** until the daemon exits. The
[default limit](../README.md#configuration) is ten jobs.

Raising the limit can start queued jobs immediately, including approved
applies. Lowering it lets running jobs finish. Terraform controls parallelism
within each job. Jobs sharing a state must wait. `Waiting for the shared
provider cache` means another init holds the [cache lock](adr/0009-concurrent-provider-init.md).

### Restart an older daemon

At the restart prompt, `Enter` keeps the daemon. `Tab` then `Enter` requests
a restart. Finish active and queued jobs, resolve blocking previews and
detach other terminals. While waiting, `Esc` reconnects and `q` leaves.
Intact saved plans keep their original deadlines. Inspect each again.

**Forcing a restart disconnects terminals and can leave Terraform writing
state.** Queued jobs are canceled and in-memory previews expire. Press `f`
to see the impact. `Esc` backs out. Type `force` and press `Enter` to stop
the daemon. Changes to blockers clear the confirmation.
[Check interrupted work](#reconcile-an-interrupted-run) before another write.

## Trace a dependency

Use `:modules` or `:providers` for the checkout. On a project or workspace,
`m` opens its modules and `o` opens its providers. Press `s` to choose all
projects, a subtree or one project. Switch views with `m` and `o` to keep
the scope.

**EXPLICIT** means a root declaration. **IMPLICIT** means a child module
reference at any depth. A row can have both. Try `/implicit` or
`/module.platform`. Press `Enter` or `3` for consumers and call paths.
A workspace counts once per source and declared version, even for
conditional calls.

![The same VPC module constraint appears at root and through child modules. Its three projects have ten workspaces.](images/modules.png)

**VERSION** shows the declaration or Git ref. **Last init** comes from the
local installation manifest and can be stale. **LATEST** is the highest
stable registry release and can fall outside the constraint. Lookups can
use a [credentials helper](adr/0006-credentials-helpers.md). A `…` means
pending and `!` unavailable.

![Three projects use the same provider constraint with two different locked versions.](images/providers.png)

The Providers view reads **LOCKED** from each root's `.terraform.lock.hcl`.
Search `/mixed` for inconsistent selections, including versions locked in
only some projects. Inspect per-project locks and aliases. Sort by type
with `Shift+T` or by lock with `Shift+K`.

Consumer lookups can contact backends. `?` means an unknown workspace count
and `≥4` means at least four known. `Ctrl+L` refreshes names.
[Discovery](adr/0017-transitive-dependencies.md) follows local and installed
modules without installing packages. Press `!` for scan issues and `Ctrl+R`
to rescan and refresh versions after fixing them.

## Explore graphs

Press **`Ctrl+G`** on a target. Use `Tab` and `Shift+Tab` to cycle graphs
and `v` to switch between direct neighbors and all nodes. To follow events
for a single run, use [`v` in Runs](#follow-a-run-graph).

| Start on | First graph | Direction |
| --- | --- | --- |
| Workspace | Links | State source → consumer |
| State instance | Resources | Required block → dependent block |
| Project or module | Modules | Parent → child call |
| Pending plan in Runs, comparison or inspection | Plan | Prerequisite → dependent change |

Use `w` to choose a workspace, `/` to filter, `j` or `k` to select a node,
`Enter` to focus it and `i` for evidence. `Esc` steps back. `Ctrl+L` reloads
and `Ctrl+G` returns to the original selection.

- **Links** shows declared `terraform_remote_state` and `tfe_outputs` reads
  in the loaded scope. Return here after viewing Plan to see observed reads
  from its prior state. Load more projects to resolve external destinations.
- **Resources** uses an empty local backend in an isolated copy. It can
  download modules and providers and show inactive blocks. **Modules**
  follows calls even when a module has no resources.
- **Plan** shows changed instances. From a workspace, verify the ID of the
  newest matching review. The graph can access the original backend.
  Viewing it grants no approval and leaves the expiry unchanged.

## State

Press `s` on one workspace, then `Enter` on an instance. Terrafin masks
attributes Terraform marks sensitive. Unmarked secrets can be visible.
Search `/tainted` by status. Reload with `s` or `Ctrl+L` after changes.

`encrypted locally` means masked details were saved with a key from macOS
Keychain or Linux Secret Service. `verified cache` means access, version and
rendering inputs matched. Expect `memory only` in the demo or if key access
fails. See [cache reset](adr/0007-state-cache.md#reset-the-detail-cache)
for key loss or rotation.

| Key in State | Effect |
| --- | --- |
| `m` | Move one binding to a new address in the same workspace |
| `:forget` | Remove one binding while leaving the object in place. A later plan may recreate it |
| `p` or `:destroy-plan` | Plan changes or destruction for the selected instances and dependencies |
| `a` or `d` | Review targeted changes or destruction |
| `e` | Force replacement of selected instances in a **full workspace** plan |
| `t` or `:taint` | Mark one managed instance so a future plan proposes replacement |
| `u` or `:untaint` | Clear that mark after verifying that the object is healthy |

### Replace or edit an instance

Prefer `e` for a one-time replacement. `-replace` plans the whole workspace.
Check **Additional changes** because apply includes unrelated changes too.
Terrafin requires a verified replacement at every requested address. For a
pending move, apply the reviewed move first, reload State and select the
new address.

[Manual taint is deprecated](https://developer.hashicorp.com/terraform/cli/commands/taint).
Taint and [untaint](https://developer.hashicorp.com/terraform/cli/commands/untaint)
change state immediately after confirmation. They leave the object untouched.

Move, forget, taint and untaint require a State read from this terminal.
Check the workspace, exact addresses and any dry run, type the displayed
phrase, then press `Tab` and `Enter`. If state changed, reload and select
again. Terrafin rechecks the snapshot and saves a [backup](architecture.md#storage)
before writing. Coordinate with other writers because the checks and write
use separate lock windows.

### Delete an empty workspace

Use `:delete-workspace` in Workspaces and type its name. **Deletion can erase
history.** Default, current, fixed-name and busy workspaces are ineligible.
Terrafin checks for resource instances and root outputs before preview and
again before deletion. Zero managed resources alone is insufficient.

Instance edit and deletion previews last ten minutes. `Esc` at confirmation
leaves the preview in Runs. Press `Enter` to reopen it or `c` to discard it.

## Reconcile an interrupted run

A **check** can block the entire project plan. Press `Enter` on the block
notice or use `9` in Runs to find the run. Confirm that Terraform processes
have exited. Check locks and compare the latest backend state with any
[recovery file](architecture.md#storage). Keep failed uploads until you
have reconciled the correct version with the backend.

Only after verifying the outcome, press `!` on the run, type the displayed
phrase such as `checked 42` and press `Tab` then `Enter`. This records your
acknowledgement, invalidates conflicting reviews and clears the block.
It runs no Terraform command and leaves recovery files intact.

## Recover a remote lock

**Stop if the owner could still be writing.** Pause other users and
automation through the final request. Verify that the owner has stopped,
the latest state is safe and any failed upload is accounted for. A timeout
alone cannot establish this.

1. Use `:unlock` on one remote workspace. Check the full location. For S3,
   enter the exact lock UUID. A failed run can suggest the ID it saw.
   Verify the current lock independently. For hosted workspaces, enter
   `organization/workspace` with the full server name. Press `Tab` then `Enter`.
2. If both S3 and DynamoDB locks appear, confirm both have the same ID.
   Stop if they disagree. A failed unlock may leave one lock in place.
   Check both stores and reconcile the failure. For hosted state, check
   the user holding the lock, reason and state version. IDs can be reused.
3. Press `Ctrl+Y` to acknowledge the checks. Type the displayed `unlock …`
   phrase, then press `Tab` and `Enter`. The preview expires in one minute.
4. Verify the result in Runs and check state again before planning.
   [Unlocking](adr/0004-remote-unlock.md) never pushes state, acknowledges
   an interrupted run or retries its work.

## Customize shortcuts

Add the actions you want to change to `~/.config/terrafin/config.yaml`.
Reopen Terrafin and press `?` in the relevant pane. Running terminals keep
their own bindings. Actions in the same pane need distinct keys. To swap
two defaults, assign both in the same file.

```yaml
keybindings:
  plan: Ctrl+P
  apply: y
  targets: F5
  taint: z
  untaint: Ctrl+T
  filter-review: e
  sort-status: Shift+B
```

- **Quick filters** accept one character from `abcdefimnoprstuvwxyz0456789`
  or a quoted symbol from `[]<>!*-_=.,;`.
- **Sort actions** require `Shift` plus a letter. The Modules view reserves
  `Shift+D`.
- **Other actions** accept the quick filter characters, `F1`–`F12` or `Ctrl`
  plus one of `A B E F G K N O P T V X Y`. Review and Graph reserve `[` and `]`.

Navigation, text input, `?`, `:`, `/` and review confirmation stay fixed.
Some terminals and multiplexers intercept shortcuts.

| Area | Action names and defaults |
| --- | --- |
| Planning | `plan` p · `apply` a · `destroy` d · `refresh` r · `targets` b |
| Project | `init` i · `upgrade` u · `validate` v |
| State | `state` s · `move` m · `replace` e · `taint` t · `untaint` u |
| Selection | `mark` Space · `select-visible` Ctrl+A · `clear-targets` 0 |
| Dependencies | `modules` m · `providers` o · `scope` s · `scan-issues` ! |
| Runs | `quick-apply` Ctrl+Y · `run-output` o · `cancel` c · `retry` r · `resolve` ! · `next-failure` f · `parent-run` < · `next-run` > |
| Timeline | `timeline` t · `all-groups` * · `previous-group` [ · `next-group` ] |
| Graphs | `graph` Ctrl+G · `graph-view` v · `graph-info` i · `graph-workspace` w · `run-graph` v · `follow` f |
| Quick filters | `filter-all` 4 · `filter-open` 5 · `filter-archived` 6 · `filter-active` 7 · `filter-review` 8 · `filter-issues` 9 · `filter-time` w · `filter-action` x · `filter-reset` 0 |
| Config sort | `sort-key` K · `sort-source` S |
| Runs sort | `sort-id` I · `sort-group` G · `sort-target` T · `sort-action` A · `sort-status` S |
| Dependency sort | `sort-module` M · `sort-provider` N · `sort-version` V · `sort-locked` K · `sort-type` T · `sort-latest` L · `sort-projects` P · `sort-workspaces` W |

# Terminal guide

[Try the demo](../README.md#try-it-locally) · [Configuration](../README.md#configuration) · [Architecture](architecture.md)

[Choose targets](#choose-the-scope) · [Review](#compare-and-apply) · [Runs](#runs) · [Dependencies](#trace-a-dependency) · [Graphs](#explore-graphs) · [State](#state) · [Recovery](#reconcile-an-interrupted-run)

## Navigate

Navigation needs 38×9 cells. Review needs at least 48×14 and may request
more space for long confirmations. Press `?` for keys in the focused pane.
Type `:` to see commands, `Tab` to complete a name and `Enter` to open it.
Use `:projects`, `:workspaces`, `:runs`, `:modules` or `:providers` to switch views.

| Key | Action |
| --- | --- |
| `1`, `2`, `3` | Focus the explorer, list or details. `Tab` and `Shift+Tab` cycle panes |
| Arrows or `j` / `k` | Move one row. `h` / `l` collapse and expand in the explorer |
| `g`, `End`, `PgUp`, `PgDn` | Jump to the start or end, or move a page. `Ctrl+U` / `Ctrl+D` move half a page |
| `/` | Filter by literal text, ignoring case. `Enter` keeps it and `Esc` cancels editing |
| `Ctrl+R` | Rescan this terminal's project scope |
| `Ctrl+L` | Reload workspaces or state. From Runs, open the recorded project |
| `Esc` | Back out one step. In a list, clear marks before the filter |
| `q` | Close an overlay or detach from the main screen. Submitted work continues |

The bottom bar shows the current scope and activity across all terminals,
even when filters hide runs. On narrow screens `Σ` counts retained runs,
`…` queued jobs, `○` reviews, `×` failures, `!` unresolved writes and
`●` running jobs against the limit. Use `?` for the optional Nerd Font icons.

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

Use one lowercase letter, `0`, `4`–`9`, or a quoted symbol from
`[]<>!*-_=.,;`. Quick filters require a single character. Other actions
also accept `F1`–`F12` or `Ctrl` plus one of `A B E F G K N O P T V X Y`.
Use `Shift` plus a letter only for sorting. Navigation, text input, `?`,
`:`, `/` and review confirmation stay fixed. A terminal or multiplexer may
intercept some keys.

| Area | Action names and defaults |
| --- | --- |
| Planning | `plan` p · `apply` a · `destroy` d · `refresh` r · `targets` b |
| Project | `init` i · `upgrade` u · `validate` v |
| State | `state` s · `move` m · `replace` e · `taint` t · `untaint` u |
| Selection | `mark` Space · `select-visible` Ctrl+A · `clear-targets` 0 |
| Dependencies | `modules` m · `providers` o · `scope` s · `scan-issues` ! |
| Runs | `cancel` c · `retry` r · `resolve` ! · `next-failure` f · `parent-run` < · `next-run` > |
| Timeline | `timeline` t · `all-groups` * · `previous-group` [ · `next-group` ] |
| Graphs | `graph` Ctrl+G · `graph-view` v · `graph-info` i · `graph-workspace` w · `run-graph` v · `follow` f |
| Quick filters | `filter-all` 4 · `filter-open` 5 · `filter-archived` 6 · `filter-active` 7 · `filter-review` 8 · `filter-issues` 9 · `filter-time` w · `filter-action` x · `filter-reset` 0 |
| Runs sort | `sort-id` I · `sort-group` G · `sort-target` T · `sort-action` A · `sort-status` S |
| Dependency sort | `sort-module` M · `sort-provider` N · `sort-version` V · `sort-locked` K · `sort-type` T · `sort-latest` L · `sort-projects` P · `sort-workspaces` W |

## Choose the scope

- **List** (`2`). The cursor selects one row. `Space` marks individual rows
  and `Ctrl+A` selects all visible rows. With marks, actions use only the
  marked targets. Changing the filter can clear marks. If a reload changes
  a marked target, clear the selection and choose again.
- **Explorer** (`1`). Actions use the highlighted node independently of
  list marks. From a workspace, `p` plans that workspace. `h` then `p`
  opens the scope for its parent project. Press `2` to restore the list.
- **Project**. Planning or reviewing a project loads **all its workspaces**,
  including rows hidden by a filter. A failed lookup stops the group.
  Check the full paths, workspace names, variable files and any blocked
  targets before confirming with `Tab` and `Enter`.

| Action in Projects or Workspaces | Key |
| --- | --- |
| Start fresh plans | `p` |
| Review normal, destroy or refresh-only plans | `a`, `d` or `r` |
| Prepare destroy plans without opening review | `:destroy-plan` |
| Inspect one workspace's state | `s` or `Enter` on its row |
| [Pick instances](#target-individual-instances) in one workspace | `b` |
| Initialize or upgrade dependencies in the checkout with the backend disabled | `i` or `u` |
| Format files in place or validate an isolated copy | `:fmt` or `v` |

A single unmarked workspace can start planning immediately. Maintenance
runs once per project. Init and upgrade can change `.terraform` and
`.terraform.lock.hcl`. Check that a **candidate** directory is a Terraform
root before using it. See [discovery](architecture.md#discovery-and-credentials).

## Read the workspace list

![Workspaces after two applies. Five managed instances span four workspaces, with two plans still in review.](images/workspaces.png)

`*` marks Terraform's current workspace. For a `remote` backend prefix
such as `network-`, the list shows `prod`. Search by either `prod` or
`network-prod` and check the full server name in the confirmation.

- **Managed** counts current managed instances across modules, excluding
  data sources and deposed instances. `≥12` means at least 12 verified.
  A dash is unknown. **Serial** is the state's revision. A workspace with
  no state file has zero managed instances and no serial.
- **State** reports the background check. `cached` means the backend
  version matched. `busy` warns that a write could change the result.
  Reload with `Ctrl+L` after external changes. The list does not poll.
- **Run** and **Result** show activity separately from inventory. A newer
  plan can finish while an earlier one still awaits review. Workspace
  details link to that review by ID.

[Inventory checks](adr/0007-state-cache.md) read at most 64 MiB per state.
For S3, automatic counts support environment credentials, shared profiles
and a simple `assume_role` with `role_arn` and optional `session_name`.
Unsupported options such as inline credentials or external IDs can leave
counts unknown. Use `s` to request an explicit Terraform read.

## Target individual instances

Press **`b`** to choose exact addresses in one workspace.

- In Workspaces or Explorer, select a workspace to load its state. In State,
  the picker starts with the current filter and marks.
- In Runs or comparison, choose a pending plan or destroy plan. The picker
  lists changes, including new instances that have no state yet. Opening
  this list leaves the original plan in Runs and grants no approval.

`/` searches addresses, state statuses and displayed changes as text.
`/replace` finds both replacement orders. Use `/+ create` to narrow a
search when an address also contains `create`. Press `Space` to toggle a row
or `Ctrl+A` to add visible rows. Marks persist across searches. The header
and confirmation count hidden marks. `Esc` clears the filter before closing
the picker. `Enter` shows the full address and `0` clears every mark.

A `→` row marks a moved instance. Search for either address and press
`Enter` to see both. Selecting the row targets both the old and new addresses.
Terraform can require other moves too. Select every move explicitly or
review a full plan. A targeted destroy remembers the pairs you selected.

Press `p` for a new plan, `a` to review changes or `d` to review destruction.
Check the exact addresses. Review reuses only a pending plan with the same
workspace, operation and address set. A new plan uses current inputs.
The [approval process](#compare-and-apply) covers the complete saved plan.

Use [Terraform targeting](https://developer.hashicorp.com/terraform/cli/commands/plan#resource-targeting)
for exceptional cases. Terraform can include dependencies and omit other
changes. Check **Additional changes** and the complete plan, then run a
full plan after applying.

## Compare and apply

![Review with only api/dev and api/stage included for one update and one addition.](images/review.png)

1. In Projects or Workspaces, `a`, `d` and `r` reuse matching pending
   plans and prepare missing ones. In Runs, `a` opens the original group
   even when a filter hides some members. Start with nothing included.
2. Use `[` and `]` to move between pending plans. In the comparison table,
   `?` shows the available commands without changing your selection. Press
   `Enter` to inspect the saved plan in the approving terminal. Read warnings,
   outputs, replacements and forgotten bindings. A `state change` can
   have zero resource actions.
3. Press `Space` to include the inspected plan or `Esc` to return without
   including it. `Space` on an inspected row toggles inclusion. For each
   destroy plan or plan that deletes objects or forgets bindings, type
   the displayed phrase and confirm with `Tab` then `Enter`.
4. Press `Tab` to see just the included plans. Check their IDs, full state
   locations, inputs and combined changes. `Esc` returns to comparison.
   **`Enter` submits the selected applies without another Terraform prompt.**

A [saved plan](adr/0005-saved-plan-review.md) lasts up to one hour and
can be used once. Unchecked plans remain pending until discarded, invalidated
or expired. If the batch fails preflight, no apply starts. `Review kept`
means you can return to the original environment and credentials. If inputs
changed, plan again. One edited `.tfvars` can affect other plans in the same
root.

For local backends, preflight also checks each workspace and state file.
If one changed, `Esc` returns to the affected plan with all checks intact.
Verify its ID, then deselect it with `Space` to approve the others. Replan
the changed workspace. Terraform checks remote state at apply. A concurrent
write after preflight can still invalidate a plan. Check each outcome
separately. A failed or canceled apply leaves completed changes in place.

## Runs

![Run 6 applies plan 4 to api/stage. The log records the new replica and final outcome.](images/runs.png)

### Open shared Runs

Use `terrafin --resume` from any directory to follow shared work without
scanning a checkout. You can read a log even when its checkout is missing.
`Ctrl+L` on a run opens its recorded project and reloads workspaces with
this terminal's credentials. Check the path before agreeing. State details
from an earlier inspection are available only to the originating connection.

Each attempt has a run ID such as `#6`. Targets submitted together share a
group such as `G5`. Plans, applies and retries have separate IDs. `<` visits
the parent and `>` follows a retry or approved apply.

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

Within a filter, any selected option matches. Across filters, all must
match. Press `6`, `9`, `x`, `2`, `Enter` to find archived failed applies.
The action follows the displayed row. A destroy plan appears under Destroy
and its approved execution under Apply.

![Quick filters and a text search narrow six runs to the pending api/prod plan.](images/run-filters.png)

Active jobs always count as recent. For others, the window uses completion
or a later review decision or reconciliation. Reading logs and archiving
leave that timestamp alone. OPEN includes recent completions. Archived
runs are read-only and show as `A#6` in ALL. See [retention](architecture.md#archive-and-retention).

Sort by ID, group, target, action or status with `I`, `G`, `T`, `A` or `S`.
Repeat to reverse. `f` finds the next failure or unresolved write in the group.

### Compare timing

Press `t` to open the [timeline](../README.md) for the selected group.
Dots show queue time, a solid line shows execution and a triangle marks a
running job. **Peak** counts the most jobs executing at once among matches.
Use `[` and `]` to move between groups and `*` to include all matching groups.
Press `t` again to return to the table.

### Follow a run graph

Press **`v`** on a plan or apply in the table or timeline. The view follows
that run ID even if a filter hides it. Retained runs replay recorded events
after resume, including when the original checkout is unavailable.

- A plan shows checks and proposed changes. `?` marks a declared block with
  no reported instance yet. It may produce zero or many instances.
- An apply starts from reviewed changes when available. `○` means waiting,
  `▶` running, `✓` complete and `×` failed or incomplete. On a finished
  apply, `?` means Terraform reported no conclusive result for that change.
  Replacements require both creation and deletion. Some runs have only
  event data.
- Lines represent references between configuration blocks. They can omit
  links and cannot predict execution order. For a pending plan's changed
  instances and dependencies, use [`Ctrl+G`](#explore-graphs) from Runs.

`j` or `k` pauses follow and selects an instance. `f` toggles follow.
`Enter` shows timing, changed field names and references. `/` filters
within the graph. `Esc` steps back. `v` returns to Runs and `t` opens
the timeline. Use [review](#compare-and-apply) to inspect actual values.

### Act on one run

- `3` opens the log. `/` filters its entries. Scroll up to pause follow
  and press `End` to resume. `2` returns to the list.
- `Enter` inspects one pending plan or state preview. Use `a` on a plan
  to compare the group and choose which to approve.
- `c` discards one review, removes one queued job or requests cancellation
  of one running job. Confirm the ID and status. Wait for the final result
  and check state before retrying.
- `r` retries a failed, canceled or interrupted attempt after any required
  [reconciliation](#reconcile-an-interrupted-run). Retrying an apply starts
  a fresh plan for review. After an instance edit, `r` reloads State so
  you can select again. If a retry is active, `r` opens it. Start lock
  recovery separately with `:unlock`.

### Change the run limit

The first terminal starts the daemon with [the configured limit](../README.md#configuration),
defaulting to ten jobs. Type `:parallel 6` and press `Enter`. Check the old
and new limits and press `Tab` then `Enter` to confirm for **all terminals**.
The change lasts until the daemon exits.

Raising the limit can start queued work immediately, including approved
applies. Lowering it lets running jobs finish. The limit leaves Terraform's
own resource parallelism alone. Jobs sharing a state must wait. A log entry
saying `Waiting for the shared provider cache` means another initialization
holds the [cache lock](adr/0009-concurrent-provider-init.md).

### Restart an older daemon

At startup, `Enter` keeps the existing daemon. To restart, press `Tab` then
`Enter`. Let queued and active jobs finish, resolve blocking previews and
detach other terminals. The prompt lists blockers and counts recoverable
plans separately. While waiting, `Esc` reconnects and `q` leaves. Compatible
restarts preserve intact plans with their original deadlines. Inspect each
again before approval.

**Forcing a restart disconnects other terminals and can leave Terraform
writing state.** Queued jobs are canceled and in-memory previews expire.
Before or during the wait, `f` shows the impact. `Esc` backs out. For a
forced stop, type `force` and press `Enter`. Changes to blockers clear the
confirmation. [Check interrupted work](#reconcile-an-interrupted-run) before
starting another write.

## Trace a dependency

Open `:modules` or `:providers` for the checkout. On a project or workspace,
`m` or `o` opens the corresponding view for that project. Use `s` to choose
all projects, a directory subtree or one project. Switch with `m` and `o`
to keep the scope. In the demo, the shared labels module covers 12
workspaces across three projects, or four workspaces under `api`.

**EXPLICIT** means a root declaration. **IMPLICIT** means a reference
inside a child module at any depth. A row can have both. Try `/implicit`
or `/module.platform`. Press `Enter` or `3` for consumers, call paths and
available workspace names. Each workspace counts once per source and
declared version, even if a condition disables a call.

![The same VPC module constraint appears at root and through child modules. Its three projects have ten workspaces.](images/modules.png)

**VERSION** shows the declaration or Git ref. **Last init** comes from the
local installation manifest and can be stale. **LATEST** is the highest
stable registry release and can fall outside the constraint. Lookups can
use a [credentials helper](adr/0006-credentials-helpers.md). A `…` means
pending and `!` unavailable.

![Three projects use the same provider constraint with two different locked versions.](images/providers.png)

Providers shows **LOCKED** from each consuming root's `.terraform.lock.hcl`.
`mixed` includes differing versions and missing selections. Search `/mixed`
and inspect the per-project locks and aliases. Sort by type with `Shift+T`
or by lock with `Shift+K`. Use `?` for other columns.

Inspecting consumers can contact backends. `?` in workspace counts means
unknown and `≥4` means at least four known. `Ctrl+L` refreshes names.
[Discovery](adr/0017-transitive-dependencies.md) follows local and installed
modules without installing packages. Press `!` for incomplete scans. After
fixing a missing installation, press `Ctrl+R` to rescan and refresh versions.

## Explore graphs

Press **`Ctrl+G`** on the highlighted target. `Tab` and `Shift+Tab` cycle
through available graphs. Inside this viewer, `v` switches between direct
neighbors and all nodes. For one run's event history, use
[`v` in Runs](#follow-a-run-graph).

| Start on | First graph | Direction |
| --- | --- | --- |
| Workspace | Links | State source → consumer |
| State instance | Resources | Required configuration block → dependent block |
| Project or module | Modules | Parent → child call |
| Pending plan in Runs, comparison or inspection | Plan | Prerequisite → dependent change |

Use `w` to choose a workspace and `j` / `k` to select a neighbor. `Enter`
focuses that node, `i` shows evidence and `/` filters nodes. `Esc` steps
back. `Ctrl+L` reloads and `Ctrl+G` returns to the original selection.

- **Links** traces `terraform_remote_state` and `tfe_outputs` in the loaded
  scope. **Declared** means a possible read. After viewing Plan, return
  here for **Observed** remote state reads from its prior state. Load more
  projects if destinations are external or unresolved.
- **Resources** uses an empty local backend in an isolated copy. It can
  download modules and providers and show inactive blocks. **Modules**
  follows declarations even when a module has no resources.
- **Plan** shows changed instances from a specific pending review. From a
  workspace, check the ID of the newest matching plan. The graph can access
  the original backend. Viewing it neither grants approval nor extends expiry.

## State

Press `s` on one workspace, then `Enter` on an instance. Terraform-marked
sensitive attributes are masked. Unmarked secrets can be visible. Reload
with `s` or `Ctrl+L` after changes. Select instances again if the view changed.
Use `/tainted` to find marked instances by status.

`encrypted locally` means Terrafin saved masked details with a key from
macOS Keychain or Linux Secret Service. `verified cache` means the backend
version, access and rendering inputs matched. `memory only` is expected
in the demo or when key access fails. For permanent loss or rotation, see
[resetting the detail cache](adr/0007-state-cache.md#reset-the-detail-cache).

| Key in State | Effect |
| --- | --- |
| `m` | Move one binding to a new address in the same workspace |
| `:forget` | Remove one binding while leaving the object in place. A later plan may recreate it |
| `p` or `:destroy-plan` | Plan changes or destruction for the selected instances and dependencies |
| `a` or `d` | Review targeted changes or destruction |
| `e` | Force replacement of selected instances in a **full workspace** plan |
| `t` or `:taint` | Mark one managed instance so a future plan proposes replacement |
| `u` or `:untaint` | Clear that mark after verifying that the object is healthy |

For a one-time replacement, prefer `e`. Terraform plans the entire workspace
with `-replace`. Review **Additional changes** carefully. Applying also
executes unrelated changes in the saved plan. Terrafin blocks approval if
any requested address lacks a verified replacement. For a pending address
move, review the move first, then reload State and select the new address.

[Terraform deprecates manual taint](https://developer.hashicorp.com/terraform/cli/commands/taint).
Taint and [untaint](https://developer.hashicorp.com/terraform/cli/commands/untaint)
change state immediately after confirmation. Neither repairs or replaces
infrastructure. Check the address and workspace, type the displayed phrase,
then confirm with `Tab` and `Enter`. The status column updates on reload.

For move and forget, check the dry run and exact addresses. All four
instance edits require a State read from this terminal. If state changed,
reload and select again, even if the address is unchanged. Terrafin checks
the snapshot again and saves a [backup](architecture.md#storage) before
writing. Coordinate with other writers because the checks and the write
use separate lock windows.

In Workspaces, `:delete-workspace` removes one empty workspace after you
type its name. This can erase history. Terrafin checks for resource instances
and root outputs before preview and again before deletion. Zero managed
resources alone is insufficient. Default, current, fixed-name and busy
workspaces are ineligible.

Binding, taint and deletion previews last ten minutes. `Esc` at final
confirmation leaves a preview in Runs. Use `Enter` to reopen it or `c` to
discard it.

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

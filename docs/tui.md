# Terminal guide

[Try the demo](../README.md#try-it-locally) · [Product design](design.md) · [Execution and recovery](architecture.md)

Terrafin borrows panel navigation from [lazygit](https://github.com/jesseduffield/lazygit/blob/master/docs/keybindings/Keybindings_en.md)
and commands and filters from [k9s](https://k9scli.io/topics/commands/).
The header shows the root and short session ID. At 64×19 and above,
the four view commands stay visible while you browse. The footer lists
shortcuts for the focused panel. Press `?` for more.

## Navigate

Press `?` to see commands for the focused panel and your current access.
For example, Runs explains retries and review. Press `3` there and open
`?` again for log filtering and live follow. Use `PgDn`, `PgUp` or the
arrow keys to scroll. `Esc` closes the guide and keeps your place.

With `terrafin -a`, the cursor starts on the project you launched from
or its nearest enclosing project. The scan still covers the whole Git
worktree. On first entry, Workspaces highlights Terraform's current
workspace when available. A saved selection takes precedence on resume.

| View | What you see | Enter on a list row |
| --- | --- | --- |
| `:projects` | Roots, backend, readiness and managed counts for opened projects | Browse workspaces |
| `:workspaces` | Managed instances, state versions, variables and activity | Read state |
| `:runs` | Every attempt in this session, newest first | Inspect a pending plan, open an available state result or focus the log |
| `:sessions` | Recent sessions and activity | Browse history, or attach when launched with `--resume` |

- Press `1` for the explorer, `2` for the list and `3` for details. `Tab` and
  `Shift+Tab` rotate focus. Use arrows or `j/k` to move, `h/l` to collapse
  or expand and `g/G` for the ends of a list.
- Type `:wo`, press `Tab` to complete `:workspaces` and press `Enter`.
  Cycle matches with `Tab` or `Shift+Tab`. From a run, `:workspaces` takes
  you to its project and workspace.
- Press `/` and type a case-insensitive substring. `Enter` keeps the filter.
  `Esc` cancels editing. With the list focused, `Esc` clears marks first,
  then a saved filter. `Ctrl+U` clears input while typing.
- Use `Ctrl+R` to rescan the session scope. `Ctrl+W` reloads workspaces or
  refreshes an open state view. From a run or its log, `Ctrl+W` opens
  the run's project and reloads its workspace list. After changing projects
  on disk, reload before starting more work. If discovery reports a
  blocked project, correct the configuration and press `Ctrl+R` once.
  The Workspaces view reloads the repaired project. If the project has
  disappeared, Terrafin returns to the updated Projects list. Rescanning
  clears marks.

The explorer opens as a drawer on narrow screens, in Projects, in a
single project's workspace list and on the run timeline. It follows the
focused target. Press `1` then `h` from a workspace to select its parent
project. At less than 15 rows, press `3` to give the log the main panel.
Navigation needs 38×9. Review needs at
least 48×14 and may ask for more rows to show a long confirmation.
Set `NO_COLOR=1` to rely on text and symbols alone.

**OLD DAEMON** means another terminal started the background process
before the inventory update. You can still review work and control runs.
To enable counts, finish pending work and reviews, detach every terminal,
wait for 30 idle seconds and reopen Terrafin with `--resume`.

## Read the workspace list

![The Workspaces view separates current state from run results. Stage manages two instances at serial 3 and its last apply succeeded.](images/workspaces.png)

Opening a project starts up to four background checks at once. The list
stays usable. These checks never create runs. `*` marks Terraform's current
workspace. The cursor `›` chooses the target unless you have marked rows
with `Space` or `Ctrl+A`. In that case only `[x]` rows are selected.
Check the count in the title before starting a batch.

For a `remote` backend with the prefix `network-`, the explorer and table
show `prod` for `network-prod`. Filter with either name. Check the backend
location or action confirmation for the full server name.

- **Managed** counts current managed resource instances, including modules,
  `count` and `for_each`. It excludes data sources and deposed instances.
  The title totals the verified rows. In Projects, `≥12` means at least 12
  instances have been verified. The details show the number of workspaces
  checked. Unopened projects keep a dash until you load them. Opening
  a module candidate keeps its `candidate` label until discovery can
  identify it as a root module.
- **Serial** is the state's own revision. A zero serial is valid. A workspace
  without a state file has zero managed instances and no serial.
- **State** shows `checking`, `checked`, `cached`, `empty` or `error`.
  A dash means unknown. `cached` requires a matching version check.
  `busy` warns that the previous observation may change during a write.
  Use `Ctrl+W` after external changes. The list does not poll the backend.
- **Run** and **Result** appear once there is work for a visible workspace.
  Active runs, reviews and unresolved operations take precedence over later
  completed reads. Narrow terminals keep the count and result visible.

Local inventories use the original state path and file metadata to avoid
reopening unchanged state. HCP Terraform and TFE checks use the host and
workspace ID. They compare the current state version ID, serial and available
lineage or checksums. A credentials helper lookup is shared within one
project load. A server denying state access leaves the count unknown.

S3 uses the endpoint and region, bucket and full object key. Each
[`HeadObject`](https://docs.aws.amazon.com/AmazonS3/latest/API/API_HeadObject.html)
checks the ETag, version ID, size, modification time and available checksums.
A changed object triggers a conditional download. Use AWS environment
credentials, a shared profile or a simple `assume_role` with `role_arn` and
optional `session_name`. Custom S3 endpoints require HTTPS except on loopback.
Backend-specific access keys, external IDs, account restrictions and other
unsupported settings leave automatic counts unavailable. Terraform still
handles these projects' workspace listing and explicit state reads.

Terrafin reads up to 64 MiB per state for this
index. An unsupported or unreadable state leaves the count unknown. An
explicit `s` still requests a full state view. See the
[cache design and privacy limits](adr/0007-state-cache.md).

## Choose the scope

The highlighted row is the default target. In the list, `Space` toggles
a mark and `Ctrl+A` selects all visible rows. With marks active, the
Selection panel separates the row you are browsing from the targets of
the next action. A marked workspace always gets a scope check before
planning, even when only one workspace is marked.

Accepting a changed list filter, changing focus or switching views
clears marks. Cancel an edit with `Esc` or `Ctrl+C` to restore the prior
filter, cursor and marks. If a reload removes or changes a marked target,
the batch stops before submission. Press `Esc` to clear it and select
again, or `Ctrl+A` to choose the current visible set.

| Key | On one or more workspace rows | On a project |
| --- | --- | --- |
| `p` | Plan | Plan every workspace |
| `a` | Review normal plans | Compare normal plans across workspaces |
| `P` | Prepare destroy plans | Prepare destroy plans for all |
| `d` | Review destruction | Review destroy plans for all |
| `r` | Review a refresh-only plan | Review refresh-only plans for all |
| `i` / `u` | Use the parent project | Install or upgrade modules and providers with backend initialization disabled |
| `f` / `v` | Use the parent project | Format files in place or validate an isolated copy |
| `s` / `X` / `U` | Inspect state, delete an empty workspace or recover a remote lock | Choose a single workspace first |

**A project action uses the complete workspace list, even under a filter.**
Terrafin fetches the list again before confirmation. A failed lookup stops
the group. Check the full paths, target names, variable files and any blocked
targets before pressing `Tab` and `Enter`. Newly discovered workspaces never
join an existing group. Project maintenance runs once per directory and
can modify `.terraform`, `.terraform.lock.hcl` or source files.

The plan confirmation keeps the scope and counts visible while scrolling.
Each numbered target shows its workspace, optional variable file and
state location. `saved #4` reuses plan run 4. For seven workspaces with
one saved plan, `Start 6 plans` prepares the other six. Press `Tab` to
focus the action. A `›` beside the button means `Enter` will confirm.
Press `Esc` to go back without submitting.

## Compare and apply

![Review for api with the dev and stage plans inspected and included. Default and prod remain unchecked.](images/review.png)

1. Use `a`, `d` or `r` on a target. Terrafin reuses matching pending plans and
   prepares missing ones. On the Runs list, `a` opens the original plan group.
   Use `[` and `]` to move between available plans. Clean, failed and
   blocked rows have no checkbox. A selected pending plan keeps its place.
2. Check **This plan** for the focused row and **Selection** for the
   combined impact of the checked plans. The selection calls out deletions
   and forgotten bindings. Exclude any plans that have become unavailable
   before continuing. Highlight a plan and press `Enter`. Read the saved
   plan, including outputs, replacements and warnings. Scroll with arrows,
   `PgUp/PgDn` or `g/G`.
   A pending plan with no resource actions says `state change`. Inspect
   the saved plan for changes to outputs or refreshed state.
3. Press `Space` in the plan to include it, or `Esc` to go back without
   including it. `Space` on an inspected row toggles inclusion. Each destroy
   plan, deletion or `forget` count requires typing the displayed phrase and
   confirming with `Tab` then `Enter`. Forgetting leaves the object in place.
4. Press `Tab` to see **only the included plans**. Check the names, state
   locations, inputs and counts. Press `Esc` or `Tab` to revise the same
   selection, or `Enter` to apply. A second `Esc` closes the comparison.
   An unchecked plan stays pending until discarded, invalidated or expired.
5. Check each result in [Runs](#runs). One workspace can succeed while
   another fails. An expired or changed plan requires a fresh review.

## Runs

![The dev and stage applies succeeded. Default and prod still have plans in review. The stage log is visible below the table.](images/runs.png)

In the demo above, plan `#4` belongs to group `G1`.
The apply in `G5` has its own ID `#6` and its log header says `apply #4`.
The other two plans in `review` have no apply yet.

**Press `t` to compare parallel runs.** The timeline opens on the selected
group. Rows stay in submission order as work finishes. Each row shares the
same time axis. Dots show queue time, a solid line shows execution and a
triangle marks a running job. `Peak` is the largest number executing at
once across all runs matching the group and filter. When some rows are
off screen, the legend shows the visible range, such as `1–10 of 13`.
A review stops the clock when the plan ends.

![Parallel applies on a shared clock with two active workers. The selected stage run waited for default to finish.](images/timeline.png)

In this six-workspace example, `stage` waited 5.1 seconds for a slot.
The solid segments for `stage` and `test-blue` overlap. Both are running.
Confirming `c` here would send a cancellation request only to run `#10`.

| Key | Timeline action |
| --- | --- |
| `[` or `]` | Previous or next matching group, keeping the same project and workspace when present |
| `*` | Switch between the selected group and the whole session |
| `j` or `k` | Select a run and follow its log below |
| `<` or `>` | Go to the attempt this run retried or follow its latest retry |
| `1` | Open the explorer as a drawer |
| `t` | Return to the table with the same selected run and filter |

The selected view, group and run survive a clean detach and resume.
`Enter` inspects the highlighted plan. `a` opens its plan group so you
can compare and include individual targets. Retry and cancellation act
on a single run in either view.

- `F` jumps to the next failed run or unresolved write in the selected
  group. It wraps within matching rows in either view. Use `/failed` to
  compare failures across the session table. Log entries for common
  input errors give a fixed category and the source filename and line
  when available. Values and raw diagnostics stay out of the log.
- `/review` filters the list to pending work. Use `/` then `Ctrl+U` to
  replace an existing filter. Focus `3` to use `/` on the selected run's
  log. `Esc` clears the log filter first, then returns to the list.
  Scroll up to pause following. `G` resumes.
  The explorer never limits the session's run list.
- `c` discards a pending review, removes a queued job or requests
  cancellation of one running job. Verify the ID and status in the
  prompt. If the status changes, return to Runs and check again. A
  current daemon also verifies the status at execution time. An older
  daemon may interrupt a job that started during confirmation or discard
  a review that just completed. Wait for the final status. Work already
  performed may persist.
- `r` retries a failed or canceled attempt after any necessary reconciliation.
  The original keeps its historical status. Its log title and retry
  prompt show the latest linked attempt and outcome. Use `>` to visit
  that run and `<` to follow its immediate parent. The table and timeline
  clear a filter only if it hides the destination.
  Editing a single `.tfvars` file can invalidate other plans for the same
  project. Review warns when the latest plan used different project
  files. Replan affected workspaces. Apply still checks the live files.
  Retrying an apply prepares a new plan. If a workspace variable file
  appeared or disappeared, `Ctrl+W` or `r` reloads the inputs first. Check
  them and use `p` for a new plan. Unlock always starts again from `U`.
- `q` in navigation mode detaches. Approved work continues in the background.

### Resume or take control

Run `terrafin --resume` and search with `/`. The picker matches any part
of the full path, session ID or status. When root names repeat, it shows
enough of the path to distinguish directories. Sessions in the same
directory have different IDs. Press `3` for the full path and start time.

- **Enter Resume** restores a session when no other terminal controls it.
- **Enter View read-only** opens an observer. Logs and status updates
  continue. Another terminal detaching never makes you a writer automatically.
- When **C Take control** appears, press `C`, check the session, then
  `Tab` and `Enter`. Only one terminal can succeed. Existing jobs continue.
  New jobs use your terminal's environment. Inspect saved plans again
  before approval. With older daemons, detach with `q` and use
  `terrafin --resume` after the controller leaves.
- `:sessions` lets you browse other histories. `Esc` returns to Sessions.
  You can claim only the session you attached to at startup.

### Change the run limit

The `:runs` header shows the limit for the entire session. New sessions
default to 10. Type `:parallel` and press `Enter` to see the current value,
or type `:pa` and press `Tab`. Enter a positive integer and press `Enter`
to save it. `Esc` cancels the edit.

- Raising the limit can immediately start eligible queued runs, including
  approved applies. Plan review and state locks still apply.
- Lowering the limit leaves running jobs alone. For example, after
  `:parallel 2` the next job waits until fewer than two are running.

When runs appear to start one at a time, open a run log with `3`.
`Waiting for the shared provider cache` means another init holds the
[provider cache lock](architecture.md#provider-cache-during-init).
After the first install, independent workspaces can initialize together.
A backend state lock still protects its own workspace.

Only the controlling terminal can change this setting. It survives
`terrafin --resume`, even if the session predates the new default.
Other sessions and your [configuration file](design.md#configuration)
stay unchanged. If an older daemon is connected, finish outstanding runs
and reviews, detach all clients with `q` and allow about 30 seconds for
the idle daemon to exit before resuming.

## State

Select one workspace and press `s`. Press `Enter` on an instance for details.
Terraform-marked sensitive attributes are masked. Values that providers do
not mark sensitive may be visible. Treat the terminal as private.

The title and run result identify how the view was obtained.

| Label | Meaning |
| --- | --- |
| `encrypted locally` | Read through Terraform and saved the masked detail view using a new or existing OS-managed key |
| `verified cache` | Rechecked backend access and version, then authenticated the cached view against the project inputs, Terraform version and environment |
| `memory only` | Live view without a persisted copy. Check the desktop key store or backend support. Expected with the demo or an isolated home |

The first live inspection may prompt for macOS Keychain or Linux Secret
Service. Denying access keeps the view in memory. A locked key store does
not block workspace counts, plans or state edits. Terraform credential
helpers such as tfvault remain separate. For permanent key loss or rotation,
[record the key ID before resetting the cache](adr/0007-state-cache.md#reset-the-detail-cache).

| Key | Action | What to check |
| --- | --- | --- |
| `m` | Move a single binding | Enter the new address in the same state and inspect the dry run |
| `D` | Forget one binding | The object remains. A subsequent plan can recreate it |
| `p` / `P` | Target a plan or destroy plan | Selected addresses and dependencies may give only a partial view |
| `a` / `d` | Review targeted changes | Follow with a full plan to catch omitted changes |
| `R` | Plan replacement | Inspect which objects Terraform will destroy and recreate |

On State, lowercase `d` reviews destruction of the targeted objects.
Uppercase `D` forgets one binding and leaves the object in place. Return
to Workspaces for a full refresh-only plan or project maintenance.

Pressing `Esc` at the final confirmation leaves the preview pending in
Runs. Press `Enter` on it to inspect again or `c` to discard it explicitly.

Move and forget create a [recovery copy](architecture.md#storage) before
writing. Coordinate with other operators. A second writer can intervene
between a preview and the CLI taking its lock. Reload stale state with `s`.

Back on Workspaces, `X` deletes one empty workspace after you type its name.
This can erase workspace history. Terrafin rejects `default`, the current
selection, fixed names, busy targets and workspaces with resource instances
or root outputs. Zero managed resources alone cannot establish emptiness.
Terrafin checks live state both before showing a deletion preview and
immediately before deletion. If an older daemon lacks the output check,
the new terminal disables deletion. Discard old deletion previews with
`c` in Runs and allow the daemon to exit before retrying.
The deletion check includes `TF_WORKSPACE` and the selections recorded in
`.terraform` and any custom `TF_DATA_DIR`, including changes since preview.
Use `d` to review actual infrastructure destruction separately.

## Recover a remote lock

**Stop if the owner could still be writing.** Coordinate with other users
and automation. Confirm the process has exited, compare the latest backend
state with any recovery file and account for unfinished writes. A timeout
alone is insufficient evidence.

1. On **Workspaces**, highlight one remote target and press `U`. Check the
   full location. For S3, enter the exact lock UUID from Terraform's lock
   error. For HCP Terraform or TFE, enter `organization/workspace` using
   the full server name. Alternatively, if a failed S3 run offers
   `U Review lock`, use it to bring its reported UUID into this prompt.
   The previous failure records what held the lock then. Verify the
   current lock independently. Press `Tab` and `Enter` to prepare the check.
2. Read the confirmation. S3 checks the supplied nonce through Terraform at
   unlock time. If both an S3 lockfile and a DynamoDB table are shown,
   confirm **both** have the same ID before proceeding. If they disagree,
   stop and investigate. Terraform can release one lock and fail on the
   other. After an error, verify both stores and [reconcile the failed run](#reconcile-an-interrupted-run).
   Hosted workspaces show the user lock, reason and state version.
   Hosted lock IDs can be reused. Coordinate a pause in all other writes
   through the final request, even after checking the owner.
3. Only when the writer has stopped and the latest state is safe, press
   `Ctrl+Y` and type the displayed `unlock …` phrase. Press `Tab` and `Enter`.
   This confirmation expires after one minute. If the lock changed, inspect
   the new situation before attempting another recovery.
4. Check the result in Runs. Verify state again before starting a **new**
   plan. Releasing a lock never pushes state, resolves an interrupted run
   or retries its work. See [ADR 0004](adr/0004-remote-unlock.md).

## Reconcile an interrupted run

A **check** on one workspace can stop a whole project plan before it
starts. A read-only state inspection interrupted by a daemon restart
stays in history as **interrupted**. You can read state again or start
a new plan. If a **check** remains, investigate it before retrying.

Open the affected session and run. Check the Terraform processes and backend
locks and inspect any reported [recovery path](architecture.md#storage).
Keep failed uploads until you have separately reconciled the correct state
version with the backend. Terrafin never forces a state upload.

Once the outcome is known, press `!` on the run, type the displayed phrase
(for example `checked 42` for run `#42`), then press `Tab` and `Enter`.
This records your acknowledgement, invalidates conflicting reviews and clears
the block on further work. It runs no Terraform command and retains the files.

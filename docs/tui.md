# Terminal guide

[Try the demo](../README.md#try-it-locally) · [Product design](design.md) · [Execution and recovery](architecture.md)

Terrafin borrows panel navigation from [lazygit](https://github.com/jesseduffield/lazygit/blob/master/docs/keybindings/Keybindings_en.md)
and commands and filters from [k9s](https://k9scli.io/topics/commands/).
The top row shows the same build as `terrafin --version` beside the app
name. Press `:` to see commands. The bottom bar starts with the view name
and the discovery directory. Runs shows `All projects`, or `Global` on a small
screen. The counters on the right cover all terminals, even when a filter narrows
the list. The parallel limit applies to that same queue.
The row above it shows the current actions on the left and `? Help` on
the right. Prompts and long notices can use the full row. Each pane has
its own border with an empty row or column between adjacent panes.

## Navigate

Press `?` to see commands for the focused panel and your current access.
For example, Runs explains retries and review. Press `3` there and open
`?` again for log filtering and live follow. Use `PgDn`, `PgUp` or the
arrow keys to scroll. `Esc` closes the guide and keeps your place.

With the Runs, Modules or Providers list focused, `?` shows a **Sort** section even
when the current search has no matches. Press `Esc` to return to the list,
then `Shift` with a column letter. Repeat that combination to reverse the
order. The Runs timeline uses the same sort keys as its table.

With `terrafin -a`, the cursor starts on the project you launched from
or its nearest enclosing project. The scan still covers the whole Git
worktree. On first entry, Workspaces highlights Terraform's current
workspace when available. Live jobs, pending reviews or unresolved writes
open [Runs](#runs) first. Use `:projects` for your own checkout.

If the current directory contains no Terraform files, press `q` and run
`terrafin -a` to search the repository or the directory tree outside Git.
If `--resume` opens an empty history, start `terrafin` in a project or
`terrafin -a` in the checkout. With existing history, choose a run and
press `Ctrl+L` to open its recorded project.

| View | What you see | Enter on a list row |
| --- | --- | --- |
| `:projects` | Roots, backend, readiness and managed counts for opened projects | Browse workspaces |
| `:workspaces` | Managed instances, state versions, variables and activity | Read state |
| [`:modules`](#browse-modules) | Module sources, types, versions, latest releases and consumer counts | Follow call paths to projects and their workspaces |
| [`:providers`](#browse-providers) | Provider requirements, types, locks, latest releases and consumer counts | Inspect paths, per-project locks, aliases and workspaces |
| `:runs` | Shared work across projects, newest first | Inspect a pending plan, open an available state result or focus the log |

- Press `1` for the explorer, `2` for the list and `3` for details. `Tab` and
  `Shift+Tab` rotate focus. Use arrows or `j/k` to move, `h/l` to collapse
  or expand. `g` or `Home` jumps to the start and `End` jumps to the end.
  `Ctrl+D` and `Ctrl+U` move down and up half a page. `PgDn` and `PgUp`
  move a full page. Use the same motions in help, log and review panels.
- Type `:wo`, press `Tab` to complete `:workspaces` and press `Enter`.
  Cycle matches with `Tab` and `Shift+Tab` or the down and up arrows.
  The menu follows the highlighted command. From a run, `:workspaces`
  takes you to its project and workspace. Use `:p` or `:proj` for Projects
  and `:prov` for Providers.
- Press `/` and type a case-insensitive substring. `Enter` keeps the filter.
  `Esc` cancels editing. With the list focused, `Esc` clears marks first,
  then a saved filter.
- Press `Ctrl+G` to [explore graphs](#explore-graphs) for the highlighted
  target. Inside the viewer, `Tab` switches graphs and `v` switches layouts.
- In the command bar, a filter, an address or a confirmation field, use
  `Left`, `Right`, `Home` and `End` to move the cursor. `Backspace` removes
  the previous character. `Delete` removes the next one. `Ctrl+W` deletes
  the previous word and `Ctrl+U` clears the field. Use `PgUp` and `PgDn`
  for the surrounding text while editing a confirmation.
- `Esc` or `Ctrl+C` backs out of the innermost dialog, picker or text field.
  `q` closes an overlay, or enters a literal letter when typing. At the main
  screen, `q` or `Ctrl+C` detaches. Cancel a run explicitly with `c` in Runs.
- Use `Ctrl+R` to rescan this terminal's discovery scope. `Ctrl+L` reloads workspaces or
  refreshes an open state view. From a run or its log, `Ctrl+L` opens
  the run's project and reloads its workspace list. After changing projects
  on disk, reload before starting more work. If discovery reports a
  blocked project, correct the configuration and press `Ctrl+R` once.
  The Workspaces view reloads the repaired project. If the project has
  disappeared, Terrafin returns to the updated Projects list. `Ctrl+W`
  remains a reload alias.

### Commands and shortcut changes

Press `?` in the pane you are using. The guide follows the focus.
Uppercase letters sort columns. Repeat a sort key to change direction.
The [shortcut conventions](adr/0011-terminal-shortcuts.md) apply to
both table and timeline views.

| Previous shortcut | Use now | Where |
| --- | --- | --- |
| `Ctrl+D` | `:destroy-plan` | Projects, Workspaces or State |
| `Ctrl+U` | `:unlock` | One remote workspace or a failed S3 run reporting a lock |
| `x` | `:delete-workspace` | One empty workspace |
| `x` | `:forget` | One state binding |
| `f` | `:fmt` | Projects or Workspaces |

In the explorer, completions follow the highlighted project or workspace.
In the list they follow the marked targets or the cursor without marks. For
example, `:unlock` requires one remote workspace or a reported S3 lock.
An unavailable command explains its requirements. The backend still
checks the current target and state before a write. Type `:for` in
State, then press `Tab` to complete `:forget`. Check the command and
press `Enter` to prepare the preview. On a partial action name, `Enter`
only completes a unique match. The final write requires separate approval.
In Runs, `x` still opens the action filter and `f` finds the next failure.

The explorer opens as a drawer on narrow screens, in Projects, Modules and Providers, in a
single project's workspace list and on the run timeline. It follows the
focused target. Press `1` to act on that node. From a workspace, press
`p` to plan just that workspace or `h` then `p` to plan its entire project.
The project prompt lists every workspace, including any hidden by a filter.
Use `a` to review plans, `d` for destruction plans or `r` for refresh-only
plans. Applying still requires inspection, inclusion and final approval.
Press `s` on a workspace to read its state. Press `Enter` to browse the
node or `2` to return to the list with its previous selection.
On short screens, press `3` to give the log the main panel.
Navigation needs 38×9. Review needs at least 48×14 and may ask for
more rows to show a long confirmation.
With `NO_COLOR=1`, `▶` marks the pane that receives keys. The active row
has a `›` marker. A dot beside a row keeps your place while you read
details. Focused confirmation buttons use reverse video.

### Read the status bar

In small windows `Σ6 ○2 ●1/10` means six retained runs, two pending
reviews and one of ten execution slots in use. `…` counts queued work,
`×` counts failures, `!` flags writes that need checking and `LOG!`
warns of a log error. The `?` guide lists the compact symbols. The
workspace marked `*` is Terraform's current workspace.

For [Nerd Font icons](https://www.nerdfonts.com/cheat-sheet), select a
compatible font in the terminal and start `terrafin --nerd-font`.
This changes the explorer folders, Powerline dividers and counters.
The list, clock, eye, cross, warning and play icons represent total,
queued, review, failed, check and running/limit respectively. The icons
are optional and independent of color. Use `--nerd-font=false` to
override `nerd-font: true` or `TERRAFIN_NERD_FONT=true` for one terminal.

### Restart an older daemon

When the local daemon is older, a startup prompt shows both builds and the
runs delaying shutdown. This also works with `-a` and `--resume`. The list
updates once a second. Check the run number, status, action and target.
Use `↑` / `↓`, `k` / `j` or Page Up / Page Down for longer lists. A review's
remaining time is its expiry countdown. The title shows elapsed wait time.

- **Keep running** is selected initially. Press `Enter` or `Esc` to use the
  existing daemon. Terrafin asks again on the next launch if it is still older.
- Press `Tab` then `Enter` to choose **Restart**. Let queued and running jobs
  finish. Resolve state previews and press `q` in the other terminals.
  Once idle, the daemon exits and this terminal reconnects automatically.
  A **Legacy build** starts counting about 30 idle seconds **after** the
  last terminal detaches and all blockers clear. Waiting never escalates
  into a forced restart.
- While waiting, press `Esc` to reconnect, for example to inspect a plan.
  Press `q` to leave without waiting for a replacement. Neither key interrupts
  Terraform. A confirmed request can still shorten the next idle timeout.

An intact [saved plan](adr/0013-recover-saved-plans.md) keeps its original
one-hour deadline across a compatible restart. Open it again in Runs with
the original inputs and credentials before approving it. Daemons that
predate verification records must finish, discard or expire their reviews
before a graceful restart.

#### Force a restart

Press `f` in the startup prompt or while waiting to see what would be lost.
Press `Esc` to go back. To proceed, type `force` and press `Enter`. A change
in blocking runs clears the confirmation. If the journal cannot be read,
wait for the next check or reconnect.

**Other terminals disconnect.** Queued runs are canceled. State previews
and legacy reviews expire. Intact, recoverable plans keep their deadlines.
The [forced stop](adr/0014-forced-restarts.md) targets the daemon alone.
Terraform can keep writing after the daemon exits. Check running processes,
state and locks before [reconciling an interrupted run](#reconcile-an-interrupted-run).
Terrafin never automatically replays a write or unlocks the backend.

The [build comparison and shutdown rules](adr/0012-daemon-upgrades.md)
preserve shared run history. The starting terminal sets the new run limit.
If you see an incompatible daemon message, follow the
[upgrade procedure](architecture.md#upgrading-from-sessions).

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
  Use `Ctrl+L` after external changes. The list does not poll the backend.
- **Run** and **Result** appear once there is work for a visible workspace.
  A completed state read leaves a pending review visible. A newer plan
  shows its own result, including a failure or a clean plan. If an older
  review remains, its ID appears in workspace details. Type the displayed
  command, for example `:runs #3`, to visit it. Active runs and unresolved
  writes take priority. Narrow terminals keep the count and result visible.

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

## Explore graphs

Highlight a workspace and press **Ctrl+G**. Use **Tab** and **Shift+Tab**
to switch graphs for that same workspace. The viewer opens from the
keyboard only. It follows the cursor even when other rows are marked.

| Start on | First graph | What the arrows mean |
| --- | --- | --- |
| Workspace in the list or explorer | Links | State source → consumer |
| State resource | Resources | Required configuration block → dependent block |
| Project or module | Modules | Parent → child module call |
| Run with a pending saved plan, its comparison or inspection | Plan | Prerequisite → dependent change in the saved operation graph |

On a project, press `w` to choose a workspace and unlock the other tabs.
A grouped module may have several call sites. Choose one, then press
`w` to find its resources in a workspace. Terrafin loads workspace names
on request if needed. A run outside this terminal's scope asks you to
open the recorded project first. A run without a saved plan opens the
current workspace or project graph. It cannot reconstruct a historical plan.

### Follow a connection

- `j/k` or the arrows select a neighbor. `Enter` or `l` moves the focus
  there. `i` or `Enter` on the center shows the full address, neighbors
  and available evidence. Use `h` or `Esc` to step back.
- `v` switches between the neighborhood and all nodes in this graph,
  including isolated resource blocks. `/` filters the list by literal
  text. Press `Enter` to accept the filter and `Enter` again to focus
  a result. `Esc` clears an accepted filter in the list.
- `Tab` or `]` selects the next graph. `Shift+Tab` or `[` goes back.
  Each tab remembers its own focus during this visit. Narrow screens
  show direct neighbors as rows in the same order as the diagram.
- `Ctrl+L` reloads the current graph. `Ctrl+G` returns to the original
  view. `q` dismisses the current overlay. Leaving a graph cancels a
  pending graph read independently of the run queue.

### Read the evidence

**Links** traces `terraform_remote_state` and `tfe_outputs` references in
the connected part of the loaded scope, including local workspace previews.
**Declared** means the code names the source. After viewing **Plan**,
return to Links for **Observed** evidence from that plan's prior state.
This covers built-in remote state readers. A conditional declaration
can be inactive. **External** means the destination is outside the known
set. **Unresolved** means Terrafin could not determine a unique destination.
Load more projects and reopen the graph to expand coverage.

**Resources** shows configuration blocks and can include inactive resources.
Terrafin prepares a private copy with an empty local backend. Initialization
can download modules and providers. A notice identifies CLIs that cannot
pass the workspace variable file to `terraform graph`. **Modules** follows
[declarations](#trace-a-dependency), even for modules with no resources.

**Plan** appears when a matching review is available. Check its run number.
Opening a specific pending run selects that plan. From a workspace, Terrafin
uses the newest matching pending plan. This graph shows changed instances
and can leave out unchanged objects between them. Independent branches
may run together. Opening the graph does not count as inspecting a plan,
change its expiry or include it for apply. Return to the comparison to
[inspect and approve](#compare-and-apply).

## Trace a dependency

Open `:modules` or `:providers` and look at **TYPE**. The label describes
where the reference appears in the selected projects.

| TYPE | Example in Consumers | Meaning |
| --- | --- | --- |
| EXPLICIT | `module.vpc` | A project root calls this module |
| IMPLICIT | `module.platform.module.ingress` | A child module calls this dependency |
| EXPLICIT+IMPLICIT | `provider.aws` and `module.platform.provider.aws` | Both paths occur in this group, possibly in different projects |

Press `Shift+T` to sort by type. Narrow tables use **E**, **I** or **E+I**.
Type `/implicit` and press `Enter` to include every group with a nested
reference. A mixed group also matches `/explicit`. Search for
`/module.platform` to follow one path across the table. Press `Enter` on
a result to see every path under its consuming project. Press `Esc` to
return to the list. Filtering keeps all consumers of a matching group.
Choosing a scope with `s` recomputes the types and totals.

Terrafin follows local modules and packages already installed in
`TF_DATA_DIR` (normally `.terraform`). **!1 partial** means one project
has an incomplete scan. Press `!` to identify the affected paths.
For a missing or stale installation, review the project and use `i` in
Projects to install dependencies in `.terraform`. For a custom data
directory, use your normal Terraform initialization with that directory.
Return and press `Ctrl+R`. Browsing never installs packages. If you see **direct only**,
reopen Terrafin and choose **Restart** at the daemon upgrade prompt.
See [ADR 0017](adr/0017-transitive-dependencies.md) for discovery limits.

## Browse modules

Before upgrading a module, find the projects that declare it. Start
`terrafin -a`, type `:mo`, press `Tab` and then `Enter`. The default scope
covers the discovery root, usually the Git worktree. Starting without
`-a` limits discovery to the current project. From `--resume`, first
press `Ctrl+L` on a run to open its recorded project.

![Modules compares two VPC declarations to the same latest release. The selected constraint covers ten workspaces in three projects.](images/modules.png)

Here, `apps/api` has both `module.vpc` and `module.platform.module.vpc`
with `~> 5.0`. Its four workspaces count once. The other two projects contribute
three each. The row for `4.0.0` has its own consumers. Each project counts
all of its workspaces, including empty ones and those where `count = 0`.

| Key | Action |
| --- | --- |
| `m` in Projects, Workspaces or the explorer | Open Modules for that project |
| `o` in Modules | Open Providers in the same scope |
| `:workspaces` | Open the project named in the command menu. An exact project scope takes priority. Wider scopes return to the previous project if it is in scope, otherwise you choose a project |
| `s`, then `Enter` | Choose all projects, a directory and its descendants, or one exact project |
| `/` | Filter by source, type, version, latest release, last installed version, call path, project path or known workspace name. Use it inside the scope picker too |
| `M`, `T`, `V`, `L`, `P`, `W` | Sort by module, [type](#trace-a-dependency), version, latest release, project count or known workspace count. `D` also sorts by version. Repeat to reverse |
| `Enter` or `3` | Expand consumers and paths, fetch missing workspace names and scroll with the arrows |
| `Ctrl+L` | Reload names for the selected module, including failed lookups |
| `!` | Show projects with an incomplete scan and the reason |
| `Ctrl+R` | Rescan projects and declarations, then refresh registry versions |
| `Esc` | Leave details, clear a filter, cancel the picker or return to the previous view |

A workspace match keeps the complete consumer group and its totals.
Filtering uses names already loaded in this terminal. Press `Enter` to
load missing names before filtering. On a narrow display, `P` or `W`
brings its count column into view. Scrolling Consumers keeps the module,
version and project at the top.

`Ctrl+R` retains the scope, sort and filter. If you move a project or
remove a directory, `Scope missing` keeps the previous relative path
visible. Press `s` to choose its replacement.

**VERSION** shows a registry version or constraint (`any` if omitted),
a Git ref (`HEAD` if omitted), `local` for a local directory or `—` for
other unversioned downloads. **Last init** comes from a local Terraform
manifest and can be stale. Sorting compares numeric version components,
including a leading `v` on a Git tag and the first bound of a constraint.
Each source and constraint has one row. A relative call inside an installed
package uses its package version and subdirectory.

**LATEST** shows the highest stable version published in the registry.
It can fall outside the constraint in VERSION. Opening Modules queries
registries in the background and leaves your files untouched. A `…`
indicates a pending lookup, `—` a non-registry source and `!` an
unavailable release. Select the row to see the reason and press `Ctrl+R`
to retry. Private registries can invoke your [Terraform credentials helper](adr/0006-credentials-helpers.md).
See [ADR 0010](adr/0010-module-inventory.md) for the lookup and grouping rules.

Opening the table follows module calls and reuses known workspace
names. A `?` means a list is missing. A count such as `≥4` means at least
four are known. Focusing details can contact the selected projects'
backends to list names. If an S3 configuration needs Terraform initialization
for discovery, open that project's Workspaces first, then return to Modules.
The module browser never runs init, downloads state or starts a run.

## Browse providers

To check the impact of a provider upgrade, run `terrafin -a` and type
`:providers`. Press `Enter` to open the table. Use `o` on a project or
workspace in the list or explorer to start with just that project.

![The AWS provider has two constraints. Three projects with ten workspaces share the selected constraint and lock two different versions.](images/providers.png)

Here `apps/api` and `apps/workers` lock AWS at `6.70.0`. The observability
project locks `6.63.0`. All three declare `~> 6.0`, so they appear in one
row with **mixed** in the lock column. The `aws.west` alias and the nested
`module.platform.provider.aws` reference on `apps/api` leave its four
workspaces counted once. The older `~> 5.0` requirement has its own row.

| Column | Meaning | Sort |
| --- | --- | --- |
| PROVIDER | Registry address, with the public hostname omitted | `Shift+N` |
| TYPE | [Root, nested or both](#trace-a-dependency). A root resource that implies a provider still counts as EXPLICIT | `Shift+T` |
| VERSION | Declared constraint, `any` if omitted or `built-in` for Terraform itself | `Shift+V` |
| LOCKED | Selection in `.terraform.lock.hcl`. A dash means no selection. `mixed` includes groups where some projects have no selection | `Shift+K` |
| LATEST | Highest stable release, even outside the declared constraint. A dash marks the built-in provider, `…` a pending lookup and `!` a failed lookup | `Shift+L` |
| PROJECTS / WS | Distinct roots and their known workspace counts | `Shift+P` / `Shift+W` |

Repeat a sort key to reverse it. On narrow screens, `Shift+K` brings
LOCKED into view. Use `/mixed` to find differing locks or filter by source,
version, alias, project or a known workspace. Press `Enter` or `3` to inspect
each project and load missing workspace names. `Ctrl+L` reloads names.

Press `s` to select all discovered projects, a directory subtree or one
project. Switch between Modules and Providers with `m` and `o` to keep
that scope. `Ctrl+R` rescans files and refreshes releases. Press `!` to
inspect incomplete scans. If an older daemon cannot serve Providers,
open Terrafin again and choose **Restart** at the upgrade prompt.

The [provider inventory](adr/0016-provider-inventory.md) resolves names
and constraints in each module. Only the root lock file supplies **LOCKED**,
even for nested references. The scan skips lock-only entries and state.
Registry queries may use your credentials helper for private hosts.
No provider is installed or upgraded by browsing.

## Choose the scope

The highlighted row is the default target. In the list, `Space` toggles
a mark and `Ctrl+A` selects all visible rows. With marks active, the
Selection panel separates the row you are browsing from the targets of
the next action. A marked workspace always gets a scope check before
planning, even when only one workspace is marked.

Moving between panels, rescanning and returning to the same list keep
the marked identities. A compact workspace title keeps the project name
visible ahead of inventory totals. [Explorer actions](adr/0015-explorer-actions.md)
use only the highlighted node. Return to the list with `2` to use its marks.

Cancel a filter edit with `Esc` or `Ctrl+C` to restore the prior filter,
cursor and marks. Re-entering the same query also restores the selection.
A changed query warns how many marks `Enter` will clear. Switching to a
different view clears the marks. If a reload removes or changes a marked target,
the batch stops before submission. Press `Esc` to clear it and select
again, or `Ctrl+A` to choose the current visible set.

| Key | On one or more workspace rows | On a project |
| --- | --- | --- |
| `p` | Plan | Plan every workspace |
| `a` | Review normal plans | Compare normal plans across workspaces |
| `:destroy-plan` | Prepare destroy plans | Prepare destroy plans for all |
| `d` | Review destruction | Review destroy plans for all |
| `r` | Review a refresh-only plan | Review refresh-only plans for all |
| `i` / `u` | Use the parent project | Install or upgrade modules and providers with backend initialization disabled |
| `:fmt` / `v` | Use the parent project | Format files in place or validate an isolated copy |
| `s` | Inspect state | Choose one workspace first |
| `:delete-workspace` | Delete one empty workspace | Choose one workspace first |
| `:unlock` | Recover a remote lock | Choose one workspace first |

**A project action uses the complete workspace list, even under a filter.**
Terrafin fetches the list again before confirmation. A failed lookup stops
the group. Check the full paths, target names, variable files and any blocked
targets before pressing `Tab` and `Enter`. Newly discovered workspaces never
join an existing group. Project maintenance runs once per directory and
can modify `.terraform`, `.terraform.lock.hcl` or source files.

The plan confirmation keeps the scope and counts visible while scrolling.
Each numbered target shows its workspace, optional variable file and
state location. `p` requests fresh plans. During review, `saved #4` reuses
plan run 4. For seven workspaces with one saved plan, `Start 6 plans`
prepares the other six. If the scope says `Check inputs`, scroll to the
saved plan to see which run used different project files. Press `Tab` to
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
   `PgUp/PgDn` or `g` and `End`.
   A pending plan with no resource actions says `state change`. Inspect
   the saved plan for changes to outputs or refreshed state.
   If another terminal uses or discards the plan, the inspection or typed
   challenge closes. The comparison keeps the plan ID and any observed
   outcome, including the completed apply. An `unavailable` plan cannot
   be included. Check its history with `4 ALL` in Runs.
3. Press `Space` in the plan to include it, or `Esc` to go back without
   including it. `Space` on an inspected row toggles inclusion. Each destroy
   plan, deletion or `forget` count requires typing the displayed phrase and
   confirming with `Tab` then `Enter`. The target and risk stay above the
   prompt while scrolling. Forgetting leaves the object in place.
4. Press `Tab` to see **only the included plans**. Check the list of IDs
   and targets. Scroll to the directory, state location, inputs and individual
   addresses. A warning compares two recorded snapshots. The files might
   have changed again since then. Verify the current inputs and prepare a
   new plan if they differ from the saved plan. Press `Esc` or `Tab` to
   revise the selection, or `Enter` to apply. If preflight rejects the batch,
   `Esc` returns to the comparison with the selections intact. Inspect the
   highlighted warning, if any, and confirm the revised selection explicitly.
   An unchecked plan stays pending until discarded, invalidated or expired.
5. Check each result in [Runs](#runs). One workspace can succeed while
   another fails. An expired or changed plan requires a fresh review.

## Runs

![The dev and stage applies succeeded. Default and prod still have plans in review. The stage log is visible below the table.](images/runs.png)

In the demo above, plan `#4` belongs to group `G1`.
The apply in `G5` has its own ID `#6` and its log header says `apply #4`.
The other two plans in `review` have no apply yet.

### Find a run

From any main view, type `:runs #6` and press `Enter` to select run 6.
Terrafin also checks history beyond the current archive page. It opens the
matching timeline group, keeps compatible filters and names any filters
cleared. Archived runs stay read-only. If the ID is missing, your selection
stays in place. Use `/` for a substring search such as `/prod`.

The bottom bar counts all retained runs. The remaining counts describe
open work across every project, including rows hidden by your filters.
For example, the two pending plans above remain visible in the bar when
you filter the table to `/stage`. The panel title counts matching rows.

Press `2` to focus the list. The **Quick Filter** row below the header
works in both the table and timeline, even when there are no matches.
It hides while you read a log or browse the explorer. Press `2` to
bring it back with your selections intact. Brackets mark selections.
Each terminal starts with OPEN and no other filters.

| Group | Selection | Keys |
| --- | --- | --- |
| Scope | One | `4` ALL, `5` OPEN, `6` ARCHIVED |
| Status | Any combination | `7` ACTIVE, `8` REVIEW, `9` ISSUES. Press a key again to remove it |
| Recent activity | One interval | `w` then `1` 15m, `2` 30m, `3` 1h, `4` 3h, `5` 12h or `6` 1d. A digit sets it immediately. `w 0` clears it |
| Action | Any combination | `x` then toggle `1` Plan, `2` Apply or `3` Destroy. Press `Enter` to use the selection. `x 0 Enter` clears it |

Use the arrow keys to move in a picker, `Space` to choose an item and
`Esc` to cancel. On the list, `0` resets all four groups. It keeps your
text search, sort order and timeline group. In a timeline limited to
one group, press `*` to see other groups. An empty result shows recovery
keys for the current selection. Active work and pending reviews stay in
OPEN. Press `5` to see them again while keeping the rest of the filters.

In `4 ALL`, an `A` in front of an ID (for example `A#58`) marks an
archived run. The status still shows the original outcome. On narrow
terminals, `Global` in the bottom bar means runs span all projects.

**Combine filters.** Selecting ACTIVE and REVIEW shows either status.
Adding the Plan filter keeps only plans in those statuses. Clearing all
selections in a group removes that restriction. For example, press `6`,
`9`, `x`, `2`, `Enter` to find archived failed applies. Use `4` to include
matching open runs. The action filter follows the ACTION column. A destroy
plan appears under Destroy and its approved execution appears under Apply.

**Recent activity** includes queued, running and canceling jobs. For other
runs, Terrafin uses the finish time or a later review decision or recovery
confirmation. Viewing a log and automatic archiving leave that time alone.
An idle review or unresolved write can leave the interval and still count
in the bottom bar. Clear the interval with `w 0` to see older matches.

![Runs with OPEN, REVIEW, one hour, Plan and Apply selected. The search for prod shows one row while G1 has two pending reviews.](images/run-filters.png)

The table above shows one of six retained runs. Pressing `a` opens the
original group with two pending plans. Filtering the list never selects a
plan for approval.

`/` always filters literal text, ignoring case. It matches a path, workspace,
action, status, run number or group. Try `6`, `/api/stage`, `Enter`, then
`5` to compare the same target in OPEN. Use `Esc` to clear the text.
Typing `/archived` searches for the word “archived”. It never switches scopes.

Use `I` for run ID, `G` for group, `T` for target, `A` for
action or `S` for status. Press the same key again to reverse the order.
Switching quick filters keeps the search and sort. The timeline defaults
to submission order until you choose a sort. The list loads older archive pages as you scroll.

By default a run moves to ARCHIVED [12 hours after it settles](design.md#what-moves-to-the-archive).
A pending review or unresolved write stays open. The log stays on screen
if a run ages out while you read it. Archived entries are read-only.
Open the project to prepare new work. Archiving leaves the retention
deadline and the original result intact.

### Compare timing

**Press `t` to compare parallel runs.** The timeline opens on the selected
group. By default, rows stay in submission order as work finishes. Each row shares the
same time axis. Dots show queue time, a solid line shows execution and a
triangle marks a running job. `Peak` is the largest number executing at
once across all runs matching the group and filter. When some rows are
off screen, the legend shows the visible range, such as `1–10 of 13`.
A review stops the clock when the plan ends.

On short screens, the timeline keeps the available height until a split
can show six lanes or the whole group. Press `3` at any time to read the
selected log. When narrow columns cannot show all actions, the legend
identifies the selected run, group and action together, for example
`#11 G9 apply`. On the smallest screens, look for that label above the
compact table. The `8 Reviews` hint counts pending runs in the current
scope. Press `*` for all matching groups.

![Parallel applies on a shared clock with two active workers. Stage and test are running while west waits.](images/timeline.png)

In this six-workspace example, `stage` waited 4.1 seconds for a slot.
The solid segments for `stage` and `test` overlap. Both are running.
Confirming `c` here would send a cancellation request only to run `#10`.

| Key | Timeline action |
| --- | --- |
| `[` or `]` | Previous or next matching group, keeping the same project and workspace when present |
| `*` | Switch between the selected group and all matching groups |
| `j` or `k` | Select a run and follow its log below |
| `<` or `>` | Visit the parent attempt or follow the latest retry or approved apply |
| `1` | Open the explorer as a drawer |
| `v` | Follow the highlighted plan or apply by resource |
| `t` | Return to the table with the same selected run and filter |

### Follow a run graph

Press `v` on a plan or apply in the table or timeline. The graph stays
on that run ID even if the run leaves the active filter. It also works
on retained runs after `--resume`.

```text
 #4  apply  running  qa/default
 ▶ 1 running  ✓ 2 done  ○ 2 waiting

    RESOURCE                          STATUS       CHANGE
  ╭─✓  terraform_data.worker["east"]   done         ~ update
  ├─▶  terraform_data.worker["west"]   running 1/2  ± replace
  ├─✓  terraform_data.worker["north"]  done         ~ update
  ╰─┬─○  terraform_data.gateway        waiting      ~ update
    ╰─○  terraform_data.endpoint       waiting      ~ update
```

- **Plan** shows checks and proposed changes. Terraform may report a new
  resource only when planning finishes. `?` marks a declared block with
  no reported instance. It may expand to zero or many instances.
- **Apply** starts with the reviewed changes. `○` waits for a start event,
  `▶` marks work in progress and `✓` marks completion. A replacement
  requires both create and delete. `×` flags a failure or incomplete work.
  Check the log and state before retrying an interrupted write.
- **Lines** connect configuration blocks. They can omit references and do
  not predict scheduling or the order of deletes. `Ctrl+G` on a pending
  review opens the [saved operation graph](#explore-graphs).

Use `j` or `k` to pause automatic follow and select an instance. `f` toggles
follow. `Enter` shows its full address, changed or computed field names,
timing and block references. `/` filters by literal text within this graph.
`Esc` backs out one step. `v` returns to Runs and `t` opens the timeline.
Use the normal review flow to inspect the actual values and approve changes.
Older runs may have only log events.

### Act on one run

`Enter` inspects the highlighted plan. `a` opens its plan group so you
can compare and include individual targets. Retry and cancellation act
on a single run in either view.

- `f` jumps to the next failed run or unresolved write in the selected
  group. It wraps within matching rows in either view. Use `/failed` to
  compare failures across projects. Log entries for common
  input errors give a fixed category and the source filename and line
  when available. Values and raw diagnostics stay out of the log.
- Press `0` then `8` to isolate pending reviews in OPEN. Use `/` then `Ctrl+U` to replace an
  existing filter. Focus `3` to use `/` on the selected run's log.
  `Esc` clears the log filter first, then returns to the list. Scroll up
  to pause following. `End` resumes.
- `c` discards a pending review, removes a queued job or requests
  cancellation of one running job. Verify the ID and status in the
  prompt. The daemon checks the run revision when you confirm. If the
  status changes, return to Runs and check again. Wait for the final
  status. Work already performed may persist.
- `r` retries a failed or canceled attempt after any necessary reconciliation.
  For a canceled or failed apply, `Replan` always prepares a fresh plan
  for review. If a retry is in progress, `r` opens it. The original keeps
  its historical status. Its log and retry prompt show the linked outcome.
  For example, `retry #17 → apply #18 succeeded` on `#16` means that `>`
  visits the reviewed plan and another `>` visits its apply. Use `<` to
  go back one step. The table and timeline keep matching filters and
  name any filters cleared to reveal the destination.
- In the original group comparison, `>` opens a pending retry for
  read-only inspection. `Esc` returns to the same selection. Open the
  retry from Runs to include it in its own group.
  Editing a single `.tfvars` file can invalidate other plans for the same
  project. Review warns when the latest plan used different project
  files. Check whether those changes still apply. Approval verifies the
  live files before any job starts.
  If a workspace variable file appeared or disappeared, `Ctrl+L` or `r`
  reloads the inputs first. Check them and use `p` for a new plan.
  Unlock always starts again from `:unlock`.
- `q` in navigation mode detaches. Approved work continues in the background.

### Open shared Runs

Run `terrafin --resume` from any directory. It opens the same queue and
logs without scanning projects. To discover a checkout as well, start
`terrafin` or `terrafin -a` there. Opening a second terminal keeps the
first terminal's explorer, search, selection and pending dialogs untouched.

- Press `3` to follow a log even when the checkout is missing. Only the
  terminal that read state can open its in-memory attributes.
- Press `Ctrl+L` on a run to open its workspace list. Check the full path
  before accepting **Open recorded project**. Loading a checkout can
  contact its backend with the credentials of this terminal.
- Inspect the exact saved plan in the terminal that will approve it.
  Including it may prompt to load the project. A changed source, environment,
  credential or saved plan can invalidate approval. A competing approval
  cannot apply the same plan twice. Recheck any stale confirmation.
- Color and font settings can differ between terminals. If the execution
  environment or credentials changed, `Review kept` means the batch did
  not start. Return to the original environment and inspect the pending
  plan before it expires. To change inputs, discard it and plan again.
- Press `q` to leave. Other terminals stay connected. Starting again
  resets your local cursor and filters to the defaults. The old `:sessions`
  command redirects to `:runs`.

### Change the run limit

The bottom bar shows the shared limit as `:parallel 10` or, on smaller
screens, the running count and limit as `2/10`. The first terminal to start
the daemon supplies the limit. A new terminal joining a daemon with a
different limit shows both values.

Type `:parallel 6` and press `Enter`. Verify the old and new limits,
then press `Tab` and `Enter` to confirm for **all terminals**. `Esc`
cancels the change. If someone changed the limit first, check it again.

- Raising the limit can immediately start eligible queued runs, including
  approved applies. Plan review and state locks still apply.
- Lowering the limit leaves running jobs alone. For example, after
  `:parallel 2` the next job waits until fewer than two are running.

When runs appear to start one at a time, open a run log with `3`.
`Waiting for the shared provider cache` means another init holds the
[provider cache lock](architecture.md#provider-cache-during-init).
After the first install, independent workspaces can initialize together.
A backend state lock still protects its own workspace.

The new limit lasts until the daemon exits. To change the default for
future starts, update your [configuration file](design.md#configuration).

## State

Select one workspace and press `s`. Press `Enter` on an instance for details.
Terraform-marked sensitive attributes are masked. Values that providers do
not mark sensitive may be visible. Treat the terminal as private.

Use `s` on the State list or `Ctrl+L` in either State pane to read it
again. The filter stays in place. Marks survive when the returned instance
list and visible details match. If a writer invalidated the read or the
results differ, acknowledge the message and select the instances again.
A failed reload hides the previous read until the next successful one.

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
| `:forget` | Forget one binding | The object remains. A subsequent plan can recreate it |
| `p` / `:destroy-plan` | Target a plan or destroy plan | Selected addresses and dependencies may give only a partial view |
| `a` / `d` | Review targeted changes | Follow with a full plan to catch omitted changes |
| `e` | Plan replacement | Inspect which objects Terraform will destroy and recreate |

On State, `d` reviews destruction of the targeted objects.
`:forget` forgets one binding and leaves the object in place. Return
to Workspaces for a full refresh-only plan or project maintenance.

The source address stays above the destination prompt. Check both addresses
in the move confirmation. Long addresses show their final index there.
Scroll the preview for the full text. The preview and commit logs both
record the source and destination.

Pressing `Esc` at the final confirmation leaves the preview pending in
Runs. Press `Enter` on it to inspect again or `c` to discard it explicitly.

Move and forget create a [recovery copy](architecture.md#storage) before
writing. Coordinate with other operators. A second writer can intervene
between a preview and the CLI taking its lock. Reload stale state with `s`.

Back on Workspaces, `:delete-workspace` deletes one empty workspace after you type its name.
This can erase workspace history. Terrafin rejects `default`, the current
selection, fixed names, busy targets and workspaces with resource instances
or root outputs. Zero managed resources alone cannot establish emptiness.
Terrafin checks live state both before showing a deletion preview and
immediately before deletion.
The deletion check includes `TF_WORKSPACE` and the selections recorded in
`.terraform` and any custom `TF_DATA_DIR`, including changes since preview.
Use `d` to review actual infrastructure destruction separately.

## Recover a remote lock

**Stop if the owner could still be writing.** Coordinate with other users
and automation. Confirm the process has exited, compare the latest backend
state with any recovery file and account for unfinished writes. A timeout
alone is insufficient evidence.

1. On **Workspaces**, highlight one remote target and enter `:unlock`. Check the
   full location. For S3, enter the exact lock UUID from Terraform's lock
   error. For HCP Terraform or TFE, enter `organization/workspace` using
   the full server name. Alternatively, if a failed S3 run offers
   `:unlock Review lock`, use it to bring its reported UUID into this prompt.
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

Press `Enter` on the block notice to jump to the run, or press `9` in
`:runs` and find its ID. Check the Terraform processes and backend
locks and inspect any reported [recovery path](architecture.md#storage).
Keep failed uploads until you have separately reconciled the correct state
version with the backend. Terrafin never forces a state upload.

Once the outcome is known, press `!` on the run, type the displayed phrase
(for example `checked 42` for run `#42`), then press `Tab` and `Enter`.
This records your acknowledgement, invalidates conflicting reviews and clears
the block on further work. It runs no Terraform command and retains the files.

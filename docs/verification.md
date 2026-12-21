# Verification

[Product design](design.md) · [Terminal guide](tui.md) · [Architecture](architecture.md)

## Reproduce the checks

Use Go 1.26 or newer, Git and Terraform CLI 1.16.3. Have tmux on the same
PATH for the interactive test. Some Go tests skip when Terraform is absent,
so check the CLI version before qualifying a build.

```sh
go version
terraform version
make check
make smoke
```

`make check` checks formatting, runs `go vet` and executes all packages with
the race detector. The Terraform tests use temporary homes, built-in
[terraform_data](https://developer.hashicorp.com/terraform/language/resources/terraform-data)
resources and loopback services with test credentials. Go may download module
dependencies before the tests start.

`make smoke` builds the executable and drives it through a private tmux socket.
It starts inside a nested Git directory at 80×24, compares the header to
`--version`, checks the view and scope in the footer, opens the command menu,
completes `:modules`, checks an offline registry response, two calls grouped
into one row and their nested module. It opens the scope picker and presses
`o` to check the built-in provider and a registry requirement, alias and lock.
Filtering by `/implicit` reveals a provider used through two paths. The test
checks both paths and returns through Modules to Projects. On a workspace
it uses `Ctrl+G`, `Tab`, `v` and `Shift+Tab` to check Links, Resources,
Modules and the remembered list layout. It closes the viewer, checks
the empty inventory, marks `dev`, moves to `prod`,
visits details, edits an empty filter, returns to `:workspaces`, rescans
and verifies that the plan prompt still names only `dev`.
It backs out with `Ctrl+C`, checks the full scope with `1 h p`, cancels,
returns to the original mark with `2` and plans all three from Projects.
It opens the run graph with `v` and checks planned changes and field
names. After detach and resume, it opens a completed apply graph and
inspects an individual instance.
It checks the default run limit of 10, edits 20 to 2 with Left and Delete,
confirms a shared limit of two and opens the Runs comparison. From there
it opens Plan and Links for the saved run and returns to zero included
plans. It uses `1 h a` to inspect the project and include one plan. It
verifies the selected and untouched state paths. It detaches, opens
`--resume` from another directory at 118×29, checks OPEN, the shared limit,
the parent plan and the log filter. It discards both remaining reviews
through `8`, checks the empty result and resets the filters with `0`.
It chooses one hour via `w 3`, toggles Plan and Apply with `x`, narrows
to the single apply, cancels a draft with `q` and resets the quick filters.
After navigating the timeline it opens the recorded project, verifies
a warm count, follows the workspace into the explorer and presses `s` to inspect its
state without a desktop key store. It verifies that the State guide
explains `:forget`, that `r` stays in State and that completing `:for` with
`Tab`, then opening and discarding a removal preview
leaves state byte-for-byte unchanged. Finally it waits for daemon shutdown.
Allow about a minute.
If a run fails with a live daemon, inspect the temporary path
in the failure message before removing any files.

### Terraform CLI selection

`TestTerraformSelectionPerProject` stages two roots in parallel and checks
the original working directory, the isolated `-chdir` argument and the
order of two test executables on PATH. It runs without mise.

In a separate local check, two temporary projects used `terraform_data`
and pinned Terraform 1.16.3 and 1.17.0 in their respective `mise.toml`
files. With the mise shim first, one `terrafin -a` batch logged 1.16.3
and 1.17.0. With the 1.16.3 binary first, both logged 1.16.3. A wrapper
that restored a shim-first PATH also selected each project's own version.

Two further checks changed the version after inspecting a saved plan.
Editing the project's own `mise.toml` stopped approval at the input
check. Editing an inherited `mise.toml` outside the staged project made
the runner detect a different Terraform version before invoking apply.
Neither case wrote local state. See [CLI selection](architecture.md#terraform-cli-selection).

### Daemon upgrades

Run the [upgrade](adr/0012-daemon-upgrades.md) checks with a local Terraform
CLI and disposable homes.

```sh
go test -race -count=1 -run 'Test(OlderDaemon|Upgrade|RejectUntrusted|DaemonLoss|Reopen|RecoverOnly|ForceStop|ReadRestart)' ./internal/...
```

The tests cover version ordering, confirmation keys, an older client, a
pending plan handed to a fresh daemon, a mandatory new inspection and one
successful apply. They also cover destructive confirmation, changed inputs,
version and environment checks, expired plans and missing or modified files.

On 2026-12-21, isolated tmux checks on macOS also covered these cases.

| Scenario | Observed outcome |
| --- | --- |
| Start a build without version reporting, then a newer client | Keeping the daemon preserved its PID. Restart waited about 31 seconds after the last terminal detached. Four pending reviews kept the old daemon alive beyond the idle timeout in a separate test. |
| Request an upgrade from six terminals while a seventh is attached | All six connected to the same replacement after the seventh detached. The starting terminal's configured limit took effect. |
| Request restart during one local apply with three queued | All four applies succeeded exactly once. The new daemon reopened eight runs and 68 events. Each workspace contained its own expected value. |
| Give the later development build a lower lexical hash | The later client offered an upgrade. Older and equal clients opened Runs without a prompt. |
| Watch a legacy daemon with no blockers | Read-only polling allowed the original daemon to exit about 31 seconds after the last terminal detached. |
| Inspect nine legacy reviews at 38 × 9 | The popup paged through blockers. Escape backed out of force confirmation. A typed force restart expired legacy reviews and retained their run histories. |
| Inspect a queued batch while typing a force confirmation | The popup listed one running and three queued applies. A change cleared the confirmation. Graceful restart allowed four local applies to complete exactly once. |
| Replace a compatible daemon twice | Four saved plans remained in review after a graceful restart followed by a forced restart. The selected plan opened with its original deadline. |

### Workspace init concurrency

`make check` uses a loopback remote backend and a mock tfvault helper.
Both workspaces must enter init before either can finish. A second test
uses a local provider mirror and an empty plugin cache. One of ten
initializations populates the cache and the other nine must overlap.
A checksum mismatch must leave the shared package untouched. Run these
tests alone with the following command.

```sh
go test -race -count=1 -run 'Test(ConcurrentWorkspaceInit|SharedProviderInit|ProviderCacheSettings|CancelProviderCacheWait)$' ./internal/terraform
```

### Optional provider check

The following test downloads `hashicorp/random` 3.9.1 from the public Terraform
Registry. It requires network access and uses a private plugin cache.
It creates synthetic passwords in temporary local state. No cloud account
is required.

```sh
TERRAFIN_TEST_RANDOM=1 go test -race -count=1 -run '^TestRegistryProvider$' ./internal/terraform
```

The test installs dependencies, plans and applies three workspaces concurrently,
checks each input, and compares the generated password and bcrypt hash against
both the displayed resource and the run log. It also checks that the source
directory retains its selected workspace.

### Build checks

```sh
make build
bin/terrafin --version
bin/terrafin --help
make dist
(cd dist && shasum -a 256 -c SHA256SUMS)
```

Use `sha256sum -c SHA256SUMS` where `shasum` is unavailable. Extract into
an empty directory. Check that each archive contains one executable named
`terrafin`, that its CPU and OS match the filename, and that the native
binary reports the expected version. Repeat `make dist` with the same
toolchain and checkout and compare manifests.

## Dependency graphs on 2026-12-21

Run the focused checks with Terraform on PATH.

```sh
go test -count=1 -run 'Graph|References|WorkspaceRemoteIdentity' ./internal/...
```

- A private tmux session used four local projects and two nested module
  calls. A plan for `web/dev` produced nine changes. Its Resources view
  had nine blocks and seven edges. The Plan view had nine instances and
  thirteen edges, including separate worker keys. Links showed two
  observed sources and one declared consumer. The 38×9 layout kept the
  same focused node and both directions visible.
- A separate local fixture used six `for_each` keys containing dots, quotes,
  brackets, backslashes, an arrow and Korean text. Create, replace and
  destroy plans each retained eight addresses and twelve edges. The
  destroy plan reversed the prerequisite direction. Only the local
  `terraform_data` fixture was applied.
- Simulation tests cover wide characters, forty consumers, disconnected
  resources, literal filtering, call selection, cancellation, late replies,
  external discard and preserving the caller's marks and review choices.
  The RPC test verifies that graph access alone cannot authorize apply.
- The isolated Terraform graph checks ran against 1.9.8, 1.12.2, 1.13.3,
  1.14.3, 1.15.6, 1.16.3, 1.16.5 and 1.17.2. These checks cover a subset
  of the CLI behavior. The supported runner policy is unchanged.
- Synthetic destinations exercise custom S3 endpoints, named keys and
  hosted aliases. Two hosts use the same organization and workspace name.
  The graph test checks the exact reader address on each edge. A nested
  HCL and JSON fixture checks alias remapping and an unknown hostname.
  No live S3, HCP Terraform or TFE account was used.
  Check [graph semantics](adr/0018-dependency-graphs.md) before interpreting
  missing or unresolved edges.

## Nested dependencies on 2026-12-21

In an isolated demo, adding a local child under `labels` and pressing
`Ctrl+R` changed the built-in provider to **EXPLICIT+IMPLICIT** across
the same 12 workspaces. Scoping Modules to `api` and filtering by
`/implicit` showed `module.labels.module.inner` with four workspaces.
A missing sibling produced a partial scan and `!` identified the path.

In a separate local Git fixture with a custom `TF_DATA_DIR`, Terraform
1.16.3 and Terrafin reported the same four module calls and two paths to
the built-in provider. A local Git rewrite also exercised GitHub shorthand
and subdirectories without contacting GitHub. No runs were created.
An earlier daemon served both views with a **direct only** notice. A
graceful restart enabled the full tree. An older client still received
only root references from the new daemon. Resizing from 38 to 124
columns preserved the selected provider sort and source column.

Tests cover repeated calls, stale Git refs and registry selections,
orphan manifest entries, package escapes, symlinks, cycles and root locks.

## Provider consumers on 2026-12-21

In a fresh demo, `:providers` showed the built-in provider across three
projects and 12 workspaces. Selecting `api` with `s` in Modules and pressing
`o` showed just its four workspaces. In a separate Git fixture, the
[Providers capture](images/providers.png) shows synthetic lock selections
and public registry metadata. Two versions of AWS share the same constraint.
The TUI counted ten workspaces in the selected group, including four in
a project with an alias. A loopback proxy failure left the table usable.
Connecting to an older daemon offered a restart and kept Modules available.

Tests cover HCL and JSON, overrides, implicit providers, missing and invalid
locks, stale lock entries, private registry endpoints, deduplicated requests,
scope transitions and sorting help at 38, 80 and 118 columns.

## Module consumers on 2026-12-21

A new `make demo` sandbox showed one shared local module across three
projects and 12 workspaces. Scoping to `api` left four. The project plan
and selective apply still completed. In a separate Git fixture, the
[Modules capture](images/modules.png) shows a constraint shared by three
projects with ten workspaces. The manifest versions in that fixture are
synthetic. The latest versions in the capture came from public registry
metadata. No module packages were downloaded.

The terminal smoke test routes registry requests to a failing loopback
proxy. A failed lookup keeps consumers visible. Transport tests cover
unsorted releases, prereleases, unavailable metadata, cancellation, private
service discovery, host isolation and one credential helper call per host
per batch.

Rendering and key tests cover 38×9 through 124×32, sibling directories
with a common prefix, incomplete scans, retry, literal filters and delayed
responses after navigation. Parser tests cover HCL, JSON, overrides,
aliases, SSH and HTTPS refs, local paths, URL credentials and stale
manifests. A dynamic source leaves other consumers available. Loopback tests
check hosted workspace labels and verify that S3 listing neither reads
state objects nor writes to the bucket. A bucket without configured
locking permits a name lookup and still blocks executable targets.
Unsupported S3 options trigger a prompt to open Workspaces.

In a `NO_COLOR` terminal with two local workspaces and a loopback S3
backend, opening Modules showed `≥2` with no HTTP requests. Opening
Consumers listed five workspaces. Adding a workspace to the fixture and
pressing `Ctrl+W` showed six. The server observed exactly two bucket list
requests. The run history remained empty.

## Shared Runs and status bar on 2026-12-21

These checks cover [ADR 0008](adr/0008-shared-runs.md). The dated records
below describe earlier builds with sessions and their original shortcuts.

| Area | Verification |
| --- | --- |
| Terminal isolation | Open separate project roots and `--resume` against one daemon. Compare IDs and logs, deny another connection's state details and reject approval before inspection. Change credentials and try again. |
| Competing actions | Race two approvals. Expect a single apply. Recheck a queued cancellation after dispatch and a shared limit change against an obsolete value. Both must fail without changing work. |
| Upgrade | Import overlapping IDs and linked attempts. Check the private backup, event sequence, group membership, original paths and restart. Break a reference after table replacement and verify rollback to the readable old schema. |
| Archive | Advance the clock to just before and exactly at the deadline. Check disabled archiving, delayed settlement, restart catch-up, sparse IDs, archive paging and retention of linked groups. |
| UI | Render the main views from 38 to 172 columns with and without color. Check the fixed last row in dialogs and filters, four quick filter groups, literal search, column sorting, pasted input and a log pinned across its archive deadline. |

To repeat the targeted checks, run

```sh
go test -race -count=1 ./internal/core ./internal/daemon ./internal/tui
```

In a separate test, 420 archived and three open synthetic runs spanned
multiple pages. Following the previous attempt from #422 opened #2.
Switching groups selected #5 in the same workspace and going back selected
#2 again. With two checkouts named `api`, the table, comparison and explorer
kept the distinguishing path. Two terminals could inspect the same plan.
The other terminal saw the consuming apply ID after one approval.

Two tmux terminals opened the same synthetic history with 420 archived
and three open runs. In the first terminal, ARCHIVED, ISSUES, Apply, 15m
and `/dev` found #2 and #4 beyond the first 200 archived runs.
The timeline followed G4, G2 and G4 again. Switching to ALL exposed
two more matching runs. One open and one archived row then aged out at
the 15-minute mark without a new event. The second terminal stayed on
its three OPEN rows throughout.

The [workspace](images/workspaces.png), [review](images/review.png),
[run table](images/runs.png) and [filtered table](images/run-filters.png)
captures use a fresh `make demo` sandbox.
Approving `dev` and `stage` raised the managed count to five while two
reviews stayed open. The [timeline](images/timeline.png) uses six local
`terraform_data` applies with short provisioner delays and a shared limit
of two. At capture time three had succeeded, two were running and one
was queued. All six finished.

## Terminal reviews on 2026-12-21

A Terraform reviewer and a terminal UX reviewer each operated the listed
build through tmux in separate temporary homes. Fixtures used local state,
fictional projects and Terraform's built-in `terraform_data` resource.
Each row pairs the observed issue with the follow-up test on the fix.

| Round and input build | What the reviewers found | What changed and how we checked it |
| --- | --- | --- |
| 1 · `0f31656` | Re-entering a filter, rescanning or reopening the list could silently retarget a plan. Small screens hid the project. Explorer advertised an inactive plan key. | Marked dev, moved to prod, edited the empty query, reopened the list and rescanned. Only `dev.tfvars` appeared in the plan prompt. At 38 and 48 columns the project and selection still fit. Empty timelines show `t Table`. |
| 2 · `78d0229` | Compact challenges hid destructive counts and batch details lost the project. A mixed-input warning vanished before approval and rejection dismissed the comparison. | Verified two distinct dev targets and scroll context at 48×14. Checked `Destroy 2` at 48, 64 and 120 columns. A modified `stage.tfvars` blocked the whole approval. The comparison retained both checks, selected the warned plan and left local state byte-for-byte unchanged. |
| 3 · `e9a1d1e` | Command matches scrolled off screen and offered impossible state operations. Arrows left the cursor at the end of filters, addresses and challenges. | At 38×9 the last match showed its full name, selected workspace and review key. Local, default and multiple targets explained disabled actions. Verified Korean cursor placement, a corrected address and editing `:parallel` before submission. |
| 4 · `3cfab98` | Reloading State dropped marks or refused to read after another terminal moved a binding. Narrow reviews hid indices and logs omitted destinations. | Read the same local state from two terminals. The unchanged reload kept the marked east instance while browsing west. Moving east to central invalidated the second view. `s` reloaded it and required reselection. Checked both addresses at 48×14, the index at 38×9, refusal reasons and both run events. |
| 5 · `bf6b658` | An extra terminal line reduced seven visible lanes to three. Compact logs lost long targets, mixed groups hid actions and the review hint counted other groups. | Ran eight local applies with two workers. A 72×18 terminal showed all eight lanes. Verified `#11 G9 apply` across 38–72 columns and the distinguishing workspace suffix in a 38×9 log. Checked the review count against `8` in one group and across groups. |
| 6 · `6654866` | Another terminal could finish a review while a stale inspector still offered Include. After archival the comparison labeled known plans queued. A reset could leave an empty timeline group. | Approved stage from a resumed terminal. The first client withdrew the inspector, kept `#1 used` and showed `Apply #2 · succeeded` after both archived. Verified the 38×9 recovery keys, combined search and filters, and read-only `A#` markers in ALL. |
| 7 · `34c4983` | A rescan lost search and sort, a moved project looked empty and Git tags sorted lexically. Long consumer names broke into fragments. | Six projects contributed 33 workspaces, with 25 and 8 in the two registry groups. Verified numeric tag and constraint order, workspace matches, 38×9 consumer scrolling and count columns. Renamed a project, retained its original path and selected the new scope. |
| 8 · `76a7a26` | A canceled apply looked like a failed plan at retry time. A second retry could obscure the approved outcome. Following a link dropped matching filters. | Canceled `#16` during eight local applies. Retrying twice led to one review, `#17`. Followed `#16` to `#17` to `#18 succeeded` and back. At 48×14 inspected a corrected plan from the failed group, kept `/stage` and cleared only ISSUES. Covered duplicate submissions from two clients and links to archived applies. |
| 9 · `bfbbee3` | Display settings blocked approval in another terminal. A compact project prompt hid whose credentials it used. In monochrome a focused log advertised inactive filters and icon explanations split across pages. | Approved from three resumed terminals differing in `NO_COLOR`, `COLORTERM` or `TERRAFIN_NERD_FONT` in separate trials. A `TF_VAR_service` change blocked approval and the original client applied the same saved plan. Verified the credential notice at 48×14, the log and status legend at 38×9 and focus markers at 80×24. |
| 10 · `984e537` | The Modules command silently opened the launch project. First-run prompts offered unreachable reloads. An older review hid a newer clean plan and a later failure. Following the review via a filter could miss its group. | From `workers`, opened `gateway` modules and confirmed `gateway/prod` without submitting. Verified empty startup views at 38×9. Applied dev and stage, then showed `#7 clean` and `#8 failed` above pending `#3`. Jumped from G8 to G1 with `:runs #3`. After restoring the original inputs the saved default plan applied. Checked missing IDs, an archived ID and a canceled lookup. |

## Ten terminal test rounds on 2026-12-20

Two agents independently used each build. One focused on Terraform
operations and the other on interaction design. Each round started with
the previous build and used real terminal input through tmux. The tests
used Terraform CLI 1.16.3, disposable homes, local backends and synthetic
data. The next build addressed the observed problems. The evidence below
includes follow-up checks on the fixes. These exercises did not touch live
cloud infrastructure.

| Round | What got in the way | What the follow-up verified |
| --- | --- | --- |
| [1 · Startup](https://github.com/tedilabs/terrafin/pull/66) | A nested launch focused an unrelated module, and the cursor disagreed with Terraform's current workspace. | `-a` kept the full catalog, opened on the enclosing project and highlighted `stage`. Reload and resume kept an explicit selection. |
| [2 · Recovery](https://github.com/tedilabs/terrafin/pull/67) | Fixing invalid HCL left the old error on screen. | One `Ctrl+R` loaded four workspaces. Removing the root returned to the remaining projects. |
| [3 · Selection](https://github.com/tedilabs/terrafin/pull/68) | Canceling a filter lost marks. Removing a marked workspace could submit only the surviving subset. | Canceling `/prod` kept `dev` marked. Reloading after a marked target disappeared and pressing `p` created zero runs. |
| [4 · Plan scope](https://github.com/tedilabs/terrafin/pull/69) | A long confirmation lost its project and made button focus hard to see without color. | A two-project, 26-workspace confirmation at 80×24 kept scope, counts and a visible action pointer through the last page. |
| [5 · Review](https://github.com/tedilabs/terrafin/pull/70) | Clean rows looked actionable and an output-only plan looked empty. Backing out lost included plans. | The comparison skipped non-pending rows. A plan with zero resource actions showed `state change`. Returning from confirmation kept the inclusion. |
| [6 · Deletion](https://github.com/tedilabs/terrafin/pull/71) | Zero managed instances could still leave live outputs in a workspace. | Outputs blocked deletion both at preview and when added after preview. The state file stayed byte-identical. A client connected to an older daemon submitted no delete. |
| [7 · Failures](https://github.com/tedilabs/terrafin/pull/72) | Distinct projects, input errors and filtered logs were hard to tell apart. | `F` stayed in the selected group. A malformed expression and a type mismatch gave distinct categories with a basename and line. The log filter stayed visible. |
| [8 · Parallel work](https://github.com/tedilabs/terrafin/pull/73) | A queued cancellation could turn into an interrupt. A clean retry was invisible from the original failure. | A stale removal request was refused after the job started. All four applies finished. A separate queued cancellation left the canceled workspace untouched. `<` and `>` followed retry links across groups. |
| [9 · Sessions](https://github.com/tedilabs/terrafin/pull/74) | Three roots shared one basename. A viewer could not tell when control became available. | Full-path search located the right session. Two observers requested control after the controller left. Exactly one succeeded and had to inspect pending plans again. |
| [10 · Keyboard guide](tui.md#navigate) | Help mixed up `r` on Runs and Workspaces and buried the distinction between `d` and `D` on State. | At 68×20 both state actions appeared together. `r` on a state row started no run. A viewer saw navigation and permitted actions. Closing help restored the filter, cursor and focused panel. |

### Repeat the end-to-end check

Follow the [demo walkthrough](../README.md#try-it-locally). Open `?` on
the timeline, then again after focusing the log with `3`. The first guide
describes group navigation. The second describes log filtering and follow.
At 64×18 filter Workspaces to a nonexistent target. Help should start with
`Esc` to clear the filter. The first `Esc` closes help without changing the
query. The second restores the list.

In the seeded demo, applying only `dev` and `stage` raised the managed count
from four to five. Resuming at 118×32 and discarding the remaining two
reviews left the three local state files byte-for-byte unchanged.

## Results on 2026-12-19

The development host ran macOS arm64. The full Go suite passed with Go
1.26.5 and the race suite with Go 1.27.5. Both macOS and the Linux arm64
guest used Terraform CLI 1.16.3 in isolated test environments.

| Area | Evidence |
| --- | --- |
| Startup | CLI process tests covered help, version, invalid arguments and missing terminals without creating session files. Discovery tests covered Git roots with a `.git` file, non-Git scope, nested roots, JSON and symlinks. |
| Parallel runs | Four plans overlapped, followed by four overlapping applies in an isolated run. In the seeded demo only `dev` and `stage` were approved. The count rose from four to five. Only the two selected state files changed. Resuming the sandbox left all state files byte-for-byte unchanged. |
| Timeline | Six local workspaces used `terraform_data` and short local sleeps with two workers. A live capture showed three completed, two running, one queued and a peak of two. All six finished. Resume restored `stage` apply #10. Group navigation followed `stage` to plan #4 and back. |
| Session limit | With 13 approved local applies paused in `local-exec`, 10 ran and three queued. Raising the limit to 12 started two. Lowering it to two left all 12 running. The last apply started only when one remained. All 13 succeeded, and resume restored the limit of two. At 80×24 the timeline showed `1–10 of 13`. |
| Inventory | Local state with the same serial and different file identity triggered a fresh read. A real CLI session checked eleven workspaces with eighteen managed instances. An older daemon showed upgrade guidance until idle exit. The new client resumed with counts. |
| Encrypted details | A test key store and real local state exercised cold, warm, locked, unlocked, changed-context and same-serial replacement reads. A denied read asked for the key once. Tests checked the SQLite files for sentinel values and rejected swapped or damaged ciphertext. |
| External provider | A manual four-workspace run installed Random 3.9.1 through `i`. All four plans and all four applies overlapped. None of the four generated passwords or hashes occurred in the captured terminal output, history database or write-ahead log. |
| Review | A refresh-only output change had zero resource changes. A `removed` block with `destroy = false` produced a separate `forget 1` and required confirmation. Changed inputs, changed approvals and malformed summaries were rejected. |
| State | Address move, forget and deletion of an empty workspace were exercised with real local state. Before-images stayed private. Inspection preserved large numbers and masked nested sensitive attributes. |
| Sessions | Eight concurrent startup requests shared one daemon. After two terminals detached during apply, a later terminal observed the completed run. Logs survived a daemon restart. |
| Recovery | Tests covered cancellation while a provisioner ran, blocked conflicting work, interrupted journal entries, expiry and a failed history writer with queued jobs. |
| Daemon loss | A test stopped a disposable daemon after three real plans and the start of a simulated write. On reconnect the active apply was interrupted, its copy remained, the queued apply was canceled and the unselected plan could be inspected again. The write marker appeared once. |
| Terminal | Manual checks covered 80×24, 94×25, 118×29 and 124×33, with and without color. Simulation tests covered smaller sizes, Unicode, key handling, filters, focus and destructive confirmations. |
| Packaging | Two builds produced the same four SHA-256 digests. Both ELF and Mach-O pairs matched the expected architectures. The extracted macOS arm64 binary ran locally. |

### Large local workspace list

The installed `dev-e1be1fc` executable opened 1,000 local workspaces in an
88×25 tmux window on macOS arm64. Seven were empty. The other 993 contained
small fixture states totaling 1,996 managed instances. From launch to the
complete count, the first observation took 0.69 s and the next took 0.40 s
with the same daemon. Filtering to the last numbered fixture took about
0.03 s on both passes. The key table stayed empty. These are two local
observations with terminal polling overhead. They do not predict latency
for network backends or large state files.

### Linux arm64

An Alpine Linux 3.25.1 VM ran with loopback only, no shared directories
and a temporary in-memory filesystem. It received the extracted Linux
arm64 executable, the demo configuration and the seven package test
binaries built with `GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go test -c`.
Each test ran from its package directory. The registry check ran separately
on macOS because the guest had no external network.

All seven packages passed as an unprivileged user. The 130 passing top-level
tests included the S3 and hosted backend fixtures and `TestTerminalWorkflow`.
The latter used tmux 3.8a to drive the packaged executable through the
same selective apply, resume and state preview checks as `make smoke`.
The credential helper tests covered a broken pipe after the 64 KiB output
limit. Directory checks accepted inherited setgid on a private directory
and rejected group access.

### Linux Secret Service

Separate offline guests ran GNOME Keyring on a private D-Bus session under
a disposable account. A local project had two `terraform_data` instances,
one with sensitive input. Listing both instances left the key table empty.
The first `s` showed `encrypted locally`. Reopening the view showed
`verified cache`, even after the daemon exited and restarted. Appending a
newline to the state file kept the serial unchanged. A fresh inspection
increased the encryption count from one to two and retained one detail row.
Neither input marker appeared in the SQLite files or their journals.

Locking the collection in a guest without a graphical prompt changed the
next inspection to `memory only`. The key ID and encryption count stayed
unchanged. Removing the exact test key in a separate guest also left the
view usable without creating a replacement. After the daemon exited, we
removed just the disposable inventory and its SQLite sidecars. Listing
workspaces still created no key. Inspecting state generated a new ID,
encrypted the details and served a verified hit on the next inspection.

A separate [rotation drill](adr/0007-state-cache.md#reset-the-detail-cache)
started with an accessible key. The read-only query identified the exact
Secret Service item before removal. The session database, a test recovery
copy and the original Terraform state had identical SHA-256 digests before
and after the reset. `--resume` restored the same session ID. The new key
had a different fingerprint and the second inspection used the new cache.

### Remote backend tests

These tests run the Terraform CLI against local HTTP fixtures. For hosted
preflight, the test transport routes the API to the fixture as well.

| Fixture | What was observed |
| --- | --- |
| S3 with native lockfiles | Parallel plans and applies wrote separate workspace keys. Listing did not create state. Stale workspaces and changed lock nonces were rejected. Unlock left unrelated locks intact. |
| Terminal unlock | Through the packaged binary at 80×24, missing acknowledgement, a wrong target phrase and a changed ID issued no DELETE requests. Confirming the new ID deleted only the dev lock. A failed prod run offered its own nonce for review. Discarding that review left prod locked. |
| S3 inventory | A loopback server observed three state body downloads on the first load, zero on the second and one after a same-serial change to dev. Tests covered paginated workspace listing, conditional reads and ambiguous permissions. |
| S3 with DynamoDB | Terraform released a matching table lock and also a matching pair with native S3 locking. Mismatched IDs left the changed lock intact but could release its counterpart. Terrafin marked a failed dual unlock for reconciliation. The state and an unrelated lock were unchanged. |
| Rejected S3 uploads | Independent failed writes produced separate private `errored.tfstate` files. If moving a file failed, its original directory survived. |
| HCP Terraform and Terraform Enterprise | Cloud tags, remote prefixes and both fixed-name forms resolved their expected targets. The service received no remote run requests. Checks exercised pagination, permissions, Local mode, identity, changed credentials, lock holder and state version. |
| Credentials helper | A test helper supplied both the preflight and Terraform CLI for list, plan and apply. Changing its token blocked a pending unlock. In two terminals on one daemon, tfvault 0.6.0 with synthetic profiles contacted a loopback listener only for the configured profile, including after `Ctrl+W`. The test token appeared in neither the terminal nor the session files. |

## Outstanding release checks

- Verify macOS Keychain consent, denial, locking and rotation with a
  disposable account. Check interactive Linux desktop prompts as well.
  The regular Go suite uses a test key store.
- Verify native execution on Linux amd64 and macOS amd64. These two
  archives have only been cross-compiled and inspected.
- Run the backend matrix against disposable live AWS and hosted Terraform
  environments before claiming production interoperability. Test native S3
  locking and legacy DynamoDB locking separately. Check the server audit
  trail for remote runs, state versions and lock ownership.
- For an unlock drill use a known abandoned test lock. Record the holder,
  state version and nonce, verify the holder has stopped and check that
  changing the lock blocks the stale approval. Never test with a live writer.
- Review artifact signing, macOS notarization and distribution permissions
  before publishing. Local packaging does not create a tag or upload files.

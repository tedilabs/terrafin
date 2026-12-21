# Architecture and recovery

[Product](design.md) · [Terminal](tui.md) · [Decisions](adr/README.md) · [Verification](verification.md)

One daemon owns every run for a local OS user and state directory. It keeps
working when terminals disconnect. Two jobs addressing the same state must
wait their turn even when submitted from different checkouts.

```text
 Terminal A  /  infra/apps   ─┐
                              ├─ Unix socket ─ Go core
 Terminal B  /  --resume     ─┘                   │
                                   ┌──────────────┼───────────────┐
                                SQLite        Scheduler     Private files
                              runs, events        │         plans, recovery
                                     ┌────────────┴────────────┐
                               terraform (dev)          terraform (prod)
                                     │                         │
                                state A + lock            state B + lock
```

## Responsibilities

| Component | Owns |
| --- | --- |
| CLI and TUI | Options, focus, filters, target inspection and confirmation |
| Core | Per-connection discovery, request deduplication, shared history and event delivery |
| Scheduler | Group expansion, daemon-wide capacity, project and state exclusion, cancellation |
| Terraform runner | Backend preflight, isolated input, CLI invocation, output parsing and recovery files |

One Go executable runs the TUI and core as separate processes.
[ADR 0003](adr/0003-session-daemon.md) describes the local process boundary.
[ADR 0008](adr/0008-shared-runs.md) defines the shared queue and version 2
protocol. The daemon deduplicates submissions by request ID and intent.
It resolves run IDs to private plan files. A client cannot supply a plan
path or arbitrary shell command.

The [module](adr/0010-module-inventory.md) and
[provider](adr/0016-provider-inventory.md) inventories belong to one
terminal. The core reads declarations on demand for that connection's
catalog and accepts workspace lookups only for roots in it. These lookups
share the bounded metadata request pool. They neither authorize execution
nor add entries to the run journal or periodic snapshots.
Each inventory request can opt into [recursive discovery](adr/0017-transitive-dependencies.md).
The core uses the terminal's `TF_DATA_DIR` to resolve installed packages,
parses shared directories once per root and returns the declaring module
address with each reference. An empty address represents the project root.
Provider lock selections always come from the consuming root. Protocol 2
clients that omit the option still receive direct declarations. If the
daemon does not echo the option, the terminal labels the result **direct only**.
The terminal queries registry versions independently of core discovery.
Changing views cancels outstanding lookups.

## Terminal and daemon lifetime

1. The first terminal sets the initial run limit, defaulting to 10 across
   all projects. Other terminals adopt the effective limit. A confirmed
   `:parallel N` compares the previous value before changing it for everyone.
2. Each connection gets its own catalog, workspace discovery, inspection
   records and environment. `--resume` starts with an empty catalog. Opening
   a log never loads a checkout. Explicitly opening a recorded target reads
   the checkout and reloads its workspaces for the acting connection.
3. Submit jobs with the caller's execution inputs. Keep the raw environment
   and `TF_VAR_*` values out of SQLite and logs. On detach discard local
   navigation, inspection rights and unfinished confirmations. Queued and
   running work retains the inputs it needs to finish.
4. A snapshot includes all open work, the retained total and any requested
   archive page. Filter and sort archived results before paging. The TUI
   requests 200 more at a time and can pin the run being read. Poll with
   the current generation and query to skip unchanged snapshots. Request
   up to 500 log events after the last sequence number independently.
   Each snapshot resolves retry and apply links before paging. It includes
   the linked apply ID and status for the returned attempts, so the client
   can show an outcome even when the apply is on another archive page.
5. After 30 idle seconds with no clients, jobs or pending reviews, the
   daemon exits. The next invocation reopens history, reconciles interrupted
   work and applies overdue archive transitions before the first snapshot.
   A [confirmed upgrade](adr/0012-daemon-upgrades.md) skips those 30
   seconds and can hand off [saved plans](adr/0013-recover-saved-plans.md).
   Other clients, active tasks and in-memory previews still delay the exit.
   Keep the ownership lock through the final inventory and history writes.

An upgrading terminal reads the committed journal in read-only mode once
a second. This keeps the list of blocking runs current without attaching
another client or resetting a legacy idle timer. A [forced restart](adr/0014-forced-restarts.md)
checks the original socket and its kernel-reported peer, rechecks the
displayed work and waits for the ownership lock before normal startup.
An abandoned socket can remain after abrupt exit.

Under the scheduler lock, retry submission checks for an active attempt,
pending review or unresolved write descended from the requested run. A
second terminal receives the existing run ID. A retry of an apply always
creates a new plan that requires separate inspection and approval.

## Terraform CLI selection

Terrafin ships without Terraform. For each CLI invocation, the runner uses
the first executable named `terraform` in an absolute directory on the
submitting terminal's PATH. The daemon keeps that terminal's environment
with its queued work. Shell aliases, functions and directory-change hooks
do not participate. Relaunch the TUI to pick up a changed PATH.

The child process starts in the original project root with `PWD` set to
that root. A wrapper or [mise shim](https://mise.jdx.dev/dev-tools/shims.html)
can therefore select a tool for that specific directory. For an isolated
plan Terraform then follows [`-chdir`](https://developer.hashicorp.com/terraform/cli/commands#switching-working-directory-with-chdir)
to the staged copy. Explicit in-place maintenance uses the original root.

| First executable on PATH | Effect with `terrafin -a` |
| --- | --- |
| Version-specific Terraform binary | Every root uses that binary |
| mise shim | mise resolves the version from each root's configuration and environment |
| Repository wrapper | The wrapper decides which binary to invoke and must preserve Terrafin's arguments |

In the launch shell, inspect `type -a terraform`. In each project, compare
`mise which terraform` and `terraform version`. For an existing run, open
`:runs`, select its plan, press `3` and search the log with `/Terraform `.
The version logged before initialization identifies the CLI for that plan.

For a checkout that uses mise directly, this one-shot command gives
the default shim directory priority without editing a shell profile.

```sh
PATH="$HOME/.local/share/mise/shims:$PATH" terrafin -a
```

If the repository needs a wrapper, keep it first. Check the PATH that
the wrapper passes to Terraform and make sure it can reach the shim
without re-entering the wrapper. Avoid adding a second `-chdir` argument.

Terraform enforces [`required_version`](https://developer.hashicorp.com/terraform/language/terraform#required_version)
after selection. The [provider lock file](adr/0016-provider-inventory.md)
selects plugins separately. Terrafin requires Terraform 1.16.3 for HCP
Terraform and Terraform Enterprise Local plans. Before applying a saved
plan, the runner checks the environment and queries the CLI version again.
A changed version requires a fresh plan.

## Scheduling example

`network/prod` maps to the same object in terminals A and B. `network/dev`
maps to a different object.

| Step | Terminal A | Terminal B |
| --- | --- | --- |
| 1 | Start `dev` and `prod` plans together | Queue a second `prod` plan |
| 2 | Release the `prod` slot for review | Start the waiting plan |
| 3 | Apply the reviewed `dev` plan | Apply the reviewed `prod` plan concurrently |
| 4 | Old `prod` plan is invalid | Record completion |

Resolve [CLI and server identities](adr/0001-local-execution.md), then derive
[physical state keys and working directories](adr/0002-isolated-workspaces.md).
Record the confirmed targets and preflight results before dispatch. Never
add new workspaces to an existing group. Reject a changed or missing target.

Local projects read workspace directories directly. For supported S3
profiles the list uses [`ListObjectsV2`](https://docs.aws.amazon.com/AmazonS3/latest/API/API_ListObjectsV2.html)
with Terraform's workspace prefix and exact state key. This avoids the
default state download during initialization. The AWS SDK runs in a
short-lived copy of Terrafin with the caller's environment. Before a run,
or when discovery requires Terraform-specific credentials, use
[`workspace list -json`](https://developer.hashicorp.com/terraform/cli/commands/workspace/list)
after initialization without a selected `TF_WORKSPACE`. This avoids
creating an empty state when a named workspace disappears. Hosted
projects query existing workspaces through the API. A fixed name yields
one row. Ambiguous or incomplete listings fail the operation.

On a hosted inventory cache miss, the
[state version](https://developer.hashicorp.com/terraform/cloud-docs/api-docs/state-versions)
can point to an authenticated
[download endpoint](https://www.ibm.com/support/pages/download-terraform-state-file-locally-workspace-using-hcp-terraform-api)
or directly to storage. Send the API token only to the configured HTTPS
host and port at `/api/state-versions/<version-id>/hosted_state` for the
requested version. Strip `Authorization` and `Referer` on every redirect.

### Provider cache during init

[ADR 0009](adr/0009-concurrent-provider-init.md) defines when workspace
initializations can overlap. Each uses its own `TF_DATA_DIR`. A CLI configuration
with only credentials or a helper such as tfvault needs no installation
lock. For a [shared plugin cache](https://developer.hashicorp.com/terraform/cli/config/config-file#provider-plugin-cache),
Terrafin checks the exact provider versions and platform directories
selected by the staged `.terraform.lock.hcl`.

- If all packages are present, link each package into the run's data
  directory. Release the cache lock before starting `terraform init`.
  Terraform checks the hashes with `-lockfile=readonly`. A private
  `TF_PLUGIN_CACHE_DIR` receives new installs, including replacements
  for packages that fail verification.
- On a miss, one init populates the shared cache. Waiting runs check
  again after the writer finishes. An ambiguous cache location, an
  unreadable lock file and explicit project init or upgrade also keep
  exclusive access when a shared cache may be in use.

This lock coordinates Terrafin jobs in one daemon. It cannot protect
against another program writing the same cache. State locks and the
shared run limit apply independently.

## Plans and approvals

| Phase | Contract |
| --- | --- |
| Prepare | Verify target, mode, locking, CLI, source, modules, dependencies and inputs |
| Plan | `terraform plan -input=false -json -detailed-exitcode -out=<private-file>` with a lock timeout. Use `-destroy` or `-refresh-only` as appropriate |
| Interpret | [Exit code](https://developer.hashicorp.com/terraform/cli/commands/plan) 0 means clean, 2 means changed, 1 means error. Output-only changes can have zero resource counts |
| Inspect | Display the saved plan, warnings, action, inputs, addresses, counts and plan identity |
| Approve | Bind the selected plan IDs and digests to new apply runs. Consume each approval once |
| Execute | Recheck conditions and [apply the saved plan](https://developer.hashicorp.com/terraform/cli/commands/apply) with the lock timeout. Terraform will not prompt again |

Keep Terraform's standard variable loading. Add `-var-file=<CLI-name>.tfvars`
once when present, rejecting paths outside the project. Never wait on stdin.
Build [an argument vector](https://pkg.go.dev/os/exec), isolating externally
injected CLI arguments, workspace and data directory settings and debugging
flags. Supply validated `-target` or `-replace` only at planning time.

Strip `TERRAFIN_NERD_FONT`, `NO_COLOR` and `COLORTERM` from the normalized
environment used by Terraform and its helpers before computing the review
fingerprint. Changing these client preferences leaves the child inputs
identical. Variable values, cloud profiles, credential helper settings and
Terraform CLI configuration still participate in the checks.

[Approval](adr/0005-saved-plan-review.md) requires inspection of the same run
revision by this connection. Before enqueueing the group, validate the
acting terminal's credentials and execution inputs, the source and the
saved plans. Recheck the selection under the scheduler lock. One stale
member rejects the whole group. Consume reviews and record all accepted
jobs in one transaction. Repeat execution checks as each job starts.
These checks do not pin executable contents or guarantee that external
resources remain unchanged. Terraform can reject a stale plan. Terrafin
never substitutes a new plan during apply.

Store the file digest, CLI version and a combined verification digest in
the private pending run record. Omit these fields from RPC snapshots. On
restart, check the private run directory, file digest and original deadline.
The first inspection rebuilds the staged path from the source layout and
checks the checkout, terminal, credentials, version and target before
rendering the same file. Run these checks outside the scheduler lock.
Recheck the review identity and deadline before granting inspection rights.

## Cancellation and interrupted work

```text
 queued ────> running ──────────> succeeded / failed
    │            │
    └─> canceled └─> canceling ─> canceled / succeeded / failed

 lost owner or uncertain result ─> interrupted
 state write failure ────────────> recovery required
```

A plan releases its slot when it is clean, ends in an error or enters
`review`. Approval consumes it (`used`) and creates a separate queued run.
A review can instead end as `stale`, `expired` or `canceled`.

- Bind cancellation to run ID, revision and expected status. A queued job
  that started during confirmation requires another decision. Remove queued
  jobs before spawning. Canceling an unapproved plan discards it.
- Send one `SIGINT` to the selected Terraform process. Drain output and wait
  for exit before releasing capacity. A repeated key must not force a second signal.
  Preserve success if the process already finished.
- Cancellation does not roll changes back. Recheck state and reconcile an
  ambiguous result before further writes.
- On daemon restart, in-flight work becomes `interrupted`. A child process
  can outlive its owner. The core leaves uncertain directories in place
  and blocks conflicting work except state reads and manual unlock until
  [reconciliation](tui.md#reconcile-an-interrupted-run). An interrupted
  read-only state inspection stays in history but does not block a later
  project plan. The daemon also corrects older inspection records once,
  preserving work directories and timestamps. A backup, an unexpected
  recovery path, an unreadable tree or a staged `errored.tfstate` keeps
  the block in place. Queued work loses its environment and is canceled.
  Unused, intact saved plans stay in review until their original deadline.
  State previews and plans without verification records expire.

## State and recovery

- List instance addresses and redact sensitive fields in memory. Never persist
  raw [`show -json`](https://developer.hashicorp.com/terraform/cli/commands/show)
  or state output as logs.
- Limit [move](https://developer.hashicorp.com/terraform/cli/commands/state/mv) and
  [forget](https://developer.hashicorp.com/terraform/cli/commands/state/rm)
  to exact instances in the same workspace. Preview with `-dry-run`.
  Recheck lineage, serial and targets, and protect a [state backup](https://developer.hashicorp.com/terraform/cli/commands/state/pull).
  Stop on mismatch or failure. A CLI preview and mutation have separate lock
  windows, so external writers still require coordination.
- [Workspace deletion](https://developer.hashicorp.com/terraform/cli/commands/workspace/delete)
  checks emptiness and active jobs. At preview and commit, read live state
  and require no instances or root outputs. A missing state is eligible.
  Reject an unreadable or unrecognized state. Keep output names and values
  out of the review and journal. For local and S3 use an isolated management
  context on another workspace. For HCP and TFE recheck Local mode, permissions
  and ID and use [safe delete](https://developer.hashicorp.com/terraform/cloud-docs/api-docs/workspaces).
  Never fall back to forced deletion.
- [Remote unlock](adr/0004-remote-unlock.md) is a separate, audited, manual action.
  Keep state upload recovery open even after releasing a stale lock.

## Archive and retention

A run settles when execution and any required operator decision have ended.
Record the finish and settlement times separately. A review settles when
consumed, discarded, invalidated or expired. An uncertain write waits for
explicit reconciliation. The daemon archives each eligible run once at its
scheduled time, even if it discovers that deadline after a restart. The
original result stays searchable. A client cannot act on a run past its
deadline, including between daemon ticks.

Archive delay and log retention come from the submitting terminal. An
archive delay of `0s` disables automatic archiving. Retention still applies.
The daemon removes a group and its linked retries, plans and applies only
after **every** linked run has settled and passed its own retention period.
IDs survive gaps in history. Recovery files have an independent lifetime.

## Storage

| Path under `~/.local/state/terrafin/` | Contents | Lifetime |
| --- | --- | --- |
| `terrafin.db` | Shared runs, groups, targets, links, sanitized events and run graphs | 30 days after settlement by default, subject to the linked history rule |
| `terrafin-v1-*.db` | Private backup made when upgrading a session database | Outside automatic retention. Protect it until rollback is no longer needed |
| `inventory.db` | [Workspace inventories and encrypted details](adr/0007-state-cache.md), key fingerprint and encryption counter | Disposable, one revision per physical state |
| `work/run-<run-id>/` | `source/`, `data/`, optional `plugin-cache/` and saved `plan.tfplan` when present | Uses the original review run ID through apply. Disposed after use or expiry unless recovery needs it |
| `work/run-*/` | Temporary copies for discovery | Removed after lookup |
| `recovery/backup-*/before.tfstate` | State before a move or forget, plus a CLI backup where applicable | Retained separately from run history |
| `recovery/upload-*/errored.tfstate` | State rescued after a failed upload | Retained until the operator verifies recovery and removes the file |

The state directory requires owner-only access (`0700`). An
[inherited setgid bit](https://man7.org/linux/man-pages/man2/mkdir.2.html)
on the directory is allowed. Group and other access remain forbidden.
The databases and rescued state are `0600`. Executable inputs retain
owner execute permission in the copy.
[Plans and state](https://developer.hashicorp.com/terraform/language/manage-sensitive-data)
can contain cleartext secrets. Expire invalid plans and check for interrupted
work and recovery files before cleaning temporary directories on restart.

Logs include the sequence, run ID, time and selected information from
[Terraform events](https://developer.hashicorp.com/terraform/internals/machine-readable-ui).
The event formatter omits output values, provider payloads and provisioner
output. Paths, workspace names, resource addresses, lock IDs and recovery
locations can still identify infrastructure. Restrict access to the whole
directory. If the journal fails, the scheduler refuses new work, cancels
queued jobs and continues draining running processes. History may be incomplete.

The [run graph](adr/0019-run-graphs.md) reads a per-run summary separately
from the shared snapshot. The client replays resource events by sequence
and follows the selected run ID across filter changes. An apply receives
its own copy of the reviewed change summary in the enqueue transaction.

On a failed upload, rescue the recovery file before removing its directory.
Preserve that directory if rescue fails. Show the location, result and target.
Never push state or release a lock as an automatic recovery step.

## Upgrading from sessions

1. Finish pending reviews and jobs in the old version. Detach each terminal
   with `q` and allow about 30 idle seconds for the old daemon to exit.
   An incompatible client refuses to attach. Leave the socket and running
   daemon in place while work is active.
2. Start the new binary with `terrafin --resume` to check history without
   scanning projects. Under the exclusive daemon lock, Terrafin creates a
   private [SQLite backup](https://www.sqlite.org/lang_vacuum.html#vacuum_with_an_into_clause)
   at `~/.local/state/terrafin/terrafin-v1-*.db` including committed WAL
   changes. Allow disk space for a second copy and the migration transaction.
3. The migration assigns unique IDs in submission order, remaps groups,
   retries, applies and event ownership, and verifies references and row
   counts before committing schema version 2. Old IDs in log text remain
   unchanged. Imported runs retain their origin IDs and any existing
   `work/<session-id>-<run-id>/` paths. Finished history keeps its original
   retention clock. The first new daemon supplies the archive delay.
4. Check OPEN and ARCHIVED with `5` and `6`. If a conversion fails, the
   transaction rolls back and the daemon refuses new work. Preserve the
   database, sidecars, backup and recovery files for diagnosis. The old
   binary cannot read version 2. Restoring an older copy loses later
   history. Reconcile any activity since conversion before considering a
   rollback, with both versions stopped.

# Architecture and recovery

[Terminal guide](tui.md) · [Configuration](../README.md#configuration) · [Decision records](adr/README.md)

One executable runs as a terminal client and a local daemon. Each daemon
owns one state directory for one OS user. Its clients share a queue, run
history and pending reviews across checkouts.

| Component | Responsibility |
| --- | --- |
| [CLI](../cmd/terrafin/main.go) and [TUI](../internal/tui) | Resolve startup scope, present targets, collect confirmations and follow events |
| [Daemon](../internal/daemon) | Serve clients over a private Unix socket and coordinate startup and shutdown |
| [Core](../internal/core) | Own per-connection catalogs and inspection records, schedule work and persist history |
| [Project](../internal/project) | Discover roots and parse backend configuration, module calls and provider requirements |
| [Terraform runner](../internal/terraform) | Resolve targets, stage inputs, invoke Terraform and preserve recovery files |

## Discovery and credentials

`terrafin -a` scans the Git worktree or the current directory outside Git.
It descends into nested projects and skips `.git`, `.terraform`,
`terraform.tfstate.d` and directory symlinks. A directory with a direct
`.tf` or `.tf.json` file and no explicit backend or `cloud` block is a
**candidate**. Check whether it is a reusable module before running it as
a root. The initial scan reads local files only.

Opening a project resolves [workspace identities](adr/0001-local-execution.md)
with the acting terminal's environment. Local projects list directories.
For S3, Terrafin lists objects where supported and otherwise initializes
an isolated backend to ask Terraform. Hosted projects use the workspace
API and [Terraform credentials](adr/0006-credentials-helpers.md). Listing
and loading state can prompt a helper or contact a backend.

Up to four background probes run concurrently across the daemon, separate
from job slots. [Inventory checks](adr/0007-state-cache.md), workspace
lookups for [dependencies](adr/0017-transitive-dependencies.md) and
[graph reads](adr/0018-dependency-graphs.md) share that capacity.

## Terraform CLI selection

The runner searches absolute directories on the submitting terminal's
`PATH` for the first executable named `terraform`. It starts in the original
project with `PWD` set there. A mise shim or wrapper can therefore select
a version per project. A version-specific binary first on `PATH` serves all
projects. Shell aliases and directory-change hooks have no effect.

Use `type -a terraform` in the launch shell and `terraform version` in each
root. For mise, compare `mise which terraform`. To check an actual plan,
focus its log with `3` and search for `/Terraform`. Relaunch Terrafin
after changing `PATH`. A different CLI version requires a fresh plan.

Terrafin passes `-chdir` for [isolated work](adr/0002-isolated-workspaces.md).
Wrappers must preserve arguments. The runner removes `TF_CLI_ARGS*` and
`TF_LOG*` and controls workspace, data directory and noninteractive mode.
Terraform still reads its normal variable files and `TF_VAR_*`. Terrafin
adds the regular file `<CLI-workspace>.tfvars` when present. After adding
or removing one, reload workspaces before planning.

## From plan to apply

1. The [shared queue](adr/0008-shared-runs.md) records one run per target.
   A group contains the targets confirmed together. A retry or apply gets
   its own ID and a link to its parent. The daemon checks repeated requests
   against the original intent.
2. The scheduler orders conflicting jobs by submission. Independent states
   can [initialize, plan and apply concurrently](adr/0009-concurrent-provider-init.md).
   A running process waiting for a lock uses one slot. A queued job or
   pending review uses none.
3. The runner saves a plan with
   [`-detailed-exitcode`](https://developer.hashicorp.com/terraform/cli/commands/plan).
   Exit 0 means clean, 2 means changed and 1 means error. A changed plan
   can affect only outputs or refreshed state. The
   [review](adr/0005-saved-plan-review.md) binds the exact file to its target
   and inputs.
4. The core checks the entire approval before enqueueing any apply. Each
   worker then verifies its own inputs and runs the saved plan. The
   [run graph](adr/0019-run-graphs.md) uses resource events and a summary
   copied to the apply. Execution can succeed on one target and fail on another.

## Cancellation and interrupted work

Cancellation checks the run ID, status and revision. It removes a queued job,
discards a pending review or sends one `SIGINT` to the running Terraform
process and waits for exit. Already completed changes remain. If the journal
fails, the scheduler stops accepting work, cancels queued jobs and drains
running processes.

On daemon loss, queued jobs lose their environment and are canceled. The
next daemon marks running and canceling jobs interrupted. A Terraform child
can survive the daemon. The core preserves uncertain work directories and
blocks conflicting jobs until [reconciliation](tui.md#reconcile-an-interrupted-run).
State reads and [manual unlock](adr/0004-remote-unlock.md) remain available.
An interrupted state read with no evidence of a write needs no acknowledgement.

## Archive and retention

A run settles when execution and any review or reconciliation have ended.
After 12 hours by default, settled runs become read-only in ARCHIVED.
Archiving preserves the result and the original retention deadline.
Setting `archive-after: 0s` disables archiving while retention still applies.

The default retention is 30 days from settlement. Terrafin removes a group
and its linked retries and applies only after each has passed its own
retention period. Backup and recovery files have a separate lifetime.

## Storage

Protect the entire `~/.local/state/terrafin/` directory, including SQLite
sidecars and backups. The directory requires owner-only access (`0700`).
Databases and recovered state use `0600`.

| Path | Contents |
| --- | --- |
| `terrafin.db` | Run records, targets, links, selected log events, graph summaries and verification data for pending plans |
| `inventory.db` | [Plaintext inventory and encrypted state details](adr/0007-state-cache.md) |
| `work/run-<id>/` | Private source, data, optional plugin cache and saved plan. An apply uses its plan's directory |
| `recovery/backup-*/before.tfstate` | State saved before a move, forget, taint or untaint |
| `recovery/upload-*/errored.tfstate` | State rescued after a failed upload. If rescue fails, keep the reported working directory |

Saved plans, copied inputs and state files can contain
[**plaintext secrets**](https://developer.hashicorp.com/terraform/language/manage-sensitive-data).
The journal omits raw environment values, plan bodies, state and provisioner
output. Paths, lock IDs, field names and addresses can still identify
infrastructure or reveal sensitive keys. Keep recovery files until the
backend and local copies have been reconciled. Terrafin never pushes rescued
state or releases a backend lock automatically.

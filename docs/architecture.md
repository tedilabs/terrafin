# Architecture and recovery

[Terminal guide](tui.md) · [Configuration](../README.md#configuration) · [Decision records](adr/README.md)

One executable runs both the terminal client and the daemon. One daemon
per OS user and state directory [schedules runs](adr/0008-run-history.md)
across checkouts. Each connection has its own catalog, environment and
inspection records.

| Component | Responsibility |
| --- | --- |
| [CLI](../cmd/terrafin/main.go) and [TUI](../internal/tui) | Resolve startup scope, present targets, collect confirmations and follow events |
| [Daemon](../internal/daemon) | Serve clients over a private Unix socket and coordinate startup and shutdown |
| [Core](../internal/core) | Check targets and approvals, schedule work and persist history |
| [Project](../internal/project) | Discover roots and parse backend configuration, module calls and provider requirements |
| [Terraform runner](../internal/terraform) | Resolve targets, stage inputs, invoke Terraform and preserve recovery files |

## Discovery and credentials

`terrafin -a` scans the Git worktree or the current directory outside Git.
It reads only local files, skips `.git`, `.terraform`, `terraform.tfstate.d`
and directory symlinks, and includes nested projects. A directory containing
`.tf` or `.tf.json` files without a backend or `cloud` block is a **candidate**.
Confirm it is a root before running it.

Opening a project resolves [workspace identities](adr/0001-local-execution.md)
using the terminal's credentials. Local backends list directories. S3 lists
objects where supported and otherwise initializes an isolated backend to
ask Terraform. Hosted projects use the workspace API and may invoke a
[credentials helper](adr/0006-credentials-helpers.md). Approve only expected
password manager prompts. Retry with `Ctrl+L` after restoring access.

[Inventory checks](adr/0007-state-cache.md), workspace lookups for
[dependencies](adr/0017-transitive-dependencies.md) and [graph reads](adr/0018-dependency-graphs.md)
share four background slots, separate from the run limit.

## Terraform CLI selection

The runner takes the first executable `terraform` in an absolute directory
on the submitting terminal's `PATH`. It starts in the original root with
`PWD` set there. A mise shim can select a version per project. A specific
binary first on `PATH` serves every root. Shell aliases and directory-change
hooks have no effect.

Check `type -a terraform` in the launch shell and `terraform version` in each
root. For mise, compare `mise which terraform`. To verify a run, focus its
log with `3` and search for `/Terraform`. Relaunch after changing `PATH`.
A different version requires a fresh plan.

Wrappers must preserve `-chdir` and other arguments. The runner removes
`TF_CLI_ARGS*` and `TF_LOG*`, controls workspace, data directory and
noninteractive mode, and preserves `TF_VAR_*`. Terraform reads its normal
variable files. Terrafin also passes a regular `<CLI-workspace>.tfvars`
file when present. Reload workspaces after adding or removing one.

## Terraform output

The daemon keeps separate [command output](tui.md#read-terraform-output)
for each run. It captures plan and apply streams, initialization, validation,
formatting and state maintenance commands. The text view uses Terraform's
`@message` and diagnostics, plus the existing `terraform show -no-color`
rendering of a saved plan. State pulls, `show -json`, credentials helpers
and discovery are excluded.

Each run has one private file. Terrafin compresses blocks of about 64 KiB
with gzip, then seals each block with AES-256-GCM. The authenticated context
binds the format, key ID, run ID and byte offset. A final block marks a
complete file. After an interruption, only authenticated blocks that reached
disk can be recovered. The viewer starts at the last 256 KiB and reads adjacent
blocks on demand. Pages can grow to fit a whole block or line. Individual
lines are clipped at 1 MiB and terminal control characters are neutralized.

The output key is separate from the [state key](adr/0007-state-cache.md).
Terrafin requests it on first use from macOS Keychain or Linux Secret Service
under `io.tedilabs.terrafin.output`. The daemon can reuse the unlocked key
until exit. SQLite holds its fingerprint and usage counter. A missing or
unverified key never triggers replacement of an existing key.

When the keyring or storage is unavailable, the daemon keeps a tail of
about 256 KiB per run in memory, allowing one longer line. All run buffers
share a 4 MiB budget including line overhead. Temporary homes use this mode
without contacting the desktop keyring.

Output expires 24 hours after execution ends or when its run is deleted.
Cleanup runs at startup and while the daemon is running. At 256 MiB of
files, Terrafin evicts the oldest completed outputs first. If active runs
leave no room, the affected writer falls back to memory. These limits are
independent of [journal retention](#archive-and-retention).

## From plan to apply

1. The core records one run per target and groups jobs submitted together.
   Applies and retries link back to their parent. Resending a request ID
   with different inputs fails.
2. The scheduler orders [conflicting jobs](adr/0002-isolated-workspaces.md)
   by submission. Independent states can [run in parallel](adr/0009-concurrent-provider-init.md).
   Waiting for a lock uses a slot. Queued jobs and pending reviews use none.
3. The runner saves a plan with [`-detailed-exitcode`](https://developer.hashicorp.com/terraform/cli/commands/plan).
   Exit 0 means clean, 1 means error and 2 means changed. Even an
   output-only change needs [approval](adr/0005-saved-plan-review.md).
4. The core checks all selected plans before queuing any apply. Workers
   recheck their own inputs and execute each saved plan independently.
   The [run graph](adr/0019-run-graphs.md) combines the plan summary with
   resource events.

## Cancellation and interrupted work

Cancellation checks the run ID, status and revision. It removes a queued
job, discards a pending review or sends one `SIGINT` to Terraform and waits
for exit. Completed changes remain. If the journal fails, the scheduler
stops dispatching jobs, cancels queued work and drains running processes.

After daemon loss, queued jobs lose their environment and are canceled.
The next daemon marks running and canceling jobs interrupted. Terraform
children can survive. Preserve uncertain work directories and
[reconcile the result](tui.md#reconcile-an-interrupted-run) to unblock
conflicting jobs. State reads and [manual unlock](adr/0004-remote-unlock.md)
remain available. An interrupted state read with no evidence of a write
needs no acknowledgement.

## Archive and retention

A run settles when execution and any review or reconciliation have ended.
Settled runs become read-only in ARCHIVED after 12 hours by default.
Set [`archive-after`](../README.md#configuration) to `0s` to disable archiving.
Retention still runs from settlement and defaults to 30 days.

Terrafin removes a group and linked retries and applies only after every
member passes its own retention deadline. Backup and recovery files have
a separate lifetime.

## Storage

Protect the entire `~/.local/state/terrafin/` directory, including SQLite
sidecars and backups. The directory requires owner-only access (`0700`).
Databases and recovered state use `0600`.

| Path | Contents |
| --- | --- |
| `terrafin.db` | Runs, links, selected events, graph summaries, plan verification data and output key metadata |
| `inventory.db` | [Plaintext inventory and encrypted state details](adr/0007-state-cache.md) |
| `output/run-<id>.tfo` | [Compressed and encrypted command output](#terraform-output), mode `0600` |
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

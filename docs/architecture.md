# Architecture and recovery

[Product](design.md) · [Terminal](tui.md) · [Decisions](adr/README.md) · [Verification](verification.md)

The core keeps working after a terminal closes. Two sessions addressing the
same state must wait their turn even when they use different checkouts.

```text
 Terminal A  /  Session 7f21 ─┐
                              ├─ Unix socket ─ Go core
 Terminal B  /  Session b034 ─┘                   │
                                   ┌──────────────┼───────────────┐
                                SQLite        Scheduler     Private files
                            sessions, logs        │         plans, recovery
                                     ┌────────────┴────────────┐
                               terraform (dev)          terraform (prod)
                                     │                         │
                                state A + lock            state B + lock
```

## Responsibilities

| Component | Owns |
| --- | --- |
| CLI and TUI | Options, session selection, focus, filters, target inspection and confirmation |
| Core | Project discovery, session control, deduplication, history and event delivery |
| Scheduler | Group expansion, per-session capacity, project and state exclusion, cancellation |
| Terraform runner | Backend preflight, isolated input, CLI invocation, output parsing and recovery files |

One Go executable runs the TUI and core as separate processes.
[ADR 0003](adr/0003-session-daemon.md) describes the transport. Version
the protocol. Scope requests by session, request ID and target. Enforce
control ownership in the daemon. An accidental duplicate submission should
return its existing result. Accept neither arbitrary shell strings nor
client-supplied plan paths.

## Session lifetime

1. Save the root, non-secret settings and session ID on startup. Two clients
   in the same folder still get independent sessions.
2. Use the submitting terminal's environment only for its jobs. Never give
   one session another's credentials. Keep raw environment and `TF_VAR_*`
   out of SQLite and logs. Reauthenticate and review after credential failure.
3. On detach keep navigation context, discard unsubmitted confirmation input,
   and continue approved and queued work.
4. Resume from a snapshot and read subsequent events by sequence. Show history
   if the original root is missing. Use current credentials for new requests.
   Replan when the execution environment no longer matches.

## Scheduling example

`network/prod` maps to the same object in sessions A and B. `network/dev`
maps to a different object.

| Step | Session A | Session B |
| --- | --- | --- |
| 1 | Start `dev` and `prod` plans together | Queue a second `prod` plan |
| 2 | Release the `prod` slot for review | Start the waiting plan |
| 3 | Apply the reviewed `dev` plan | Apply the reviewed `prod` plan concurrently |
| 4 | Old `prod` plan is invalid | Record completion |

Resolve [CLI and server identities](adr/0001-local-execution.md), then derive
[physical state keys and working directories](adr/0002-isolated-workspaces.md).
Record the confirmed targets and preflight results before dispatch. Never
add new workspaces to an existing group. Reject a changed or missing target.

Use [`workspace list -json`](https://developer.hashicorp.com/terraform/cli/commands/workspace/list)
where available, without an inherited `TF_WORKSPACE`. For HCP and TFE query
existing targets and render a fixed name as one row. Treat unrecognized
output as an error.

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

Bind approvals to the session, physical state, saved plan digest, source,
inputs, CLI, action and targets. Invalidate on changes, expiration or a write
to the same state. Respect Terraform's stale plan rejection. Never replace
a missing or failed plan with an automatically applied new plan.

## Cancellation and interrupted work

```text
 queued ────> running ──────────> succeeded / failed
    │            │
    └─> canceled └─> canceling ─> canceled / succeeded / failed

 lost owner or uncertain result ─> interrupted
 state write failure ────────────> recovery required
```

A plan run finishes before approval. Review belongs to the target. A group
keeps separate counts for failures, completed, canceled, clean and pending work.

- Remove queued jobs before spawning. Canceling an unapproved plan discards it.
- Send one `SIGINT` to the selected Terraform process. Drain output and wait
  for exit before releasing capacity. A repeated key must not force a second signal.
  Preserve success if the process already finished.
- Cancellation does not roll changes back. Recheck state and reconcile an
  ambiguous result before further writes.
- On daemon failure mark in-flight work interrupted. Never kill a process
  from a stale PID alone. Inspect children and locks before allowing writes.
  Queued work loses its environment and must not replay on restart.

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
  checks emptiness and active jobs. For local and S3 use an isolated management
  context on another workspace. For HCP and TFE recheck Local mode, permissions
  and ID and use [safe delete](https://developer.hashicorp.com/terraform/cloud-docs/api-docs/workspaces).
  Never fall back to forced deletion.
- [Remote unlock](adr/0004-remote-unlock.md) is a separate, audited, manual action.
  Keep state upload recovery open even after releasing a stale lock.

## Storage

| Path under `~/.local/state/terrafin/` | Contents | Lifetime |
| --- | --- | --- |
| `terrafin.db` | Sessions, targets, groups, attempts and sanitized events | 30 days since last activity by default. Protect attached, busy and unresolved sessions |
| `work/<run-id>/` | Private source, initialized data and saved plan | Dispose after use. Start approved changes within one hour of planning. Retain through apply |
| `recovery/<session-id>/<run-id>/` | Pre-mutation backup or `errored.tfstate` | Independent of logs. Preserve until recovery is verified |

Use owner-only directories (`0700`) and files (`0600`).
[Plans and state](https://developer.hashicorp.com/terraform/language/manage-sensitive-data)
can contain cleartext secrets. Expire invalid plans and check for interrupted
work and recovery files before cleaning temporary directories on restart.

Log sequence, run ID, time, phase and allowlisted information from
[Terraform events](https://developer.hashicorp.com/terraform/internals/machine-readable-ui).
Avoid raw output values, provider payloads, provisioner output, secrets and
terminal escape sequences. State explicitly when output is withheld.
Persist before delivery and resume by sequence. If writes fail, stop accepting
new work, keep draining children and report incomplete history.

On a failed upload, rescue the recovery file before removing its directory.
Preserve that directory if rescue fails. Show the location, result and target.
Never push state or release a lock as an automatic recovery step.

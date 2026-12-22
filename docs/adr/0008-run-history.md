# ADR 0008 · Run scheduling and history across terminals

2026-12-21 · Accepted · [Index](README.md) · [Terminal guide](../tui.md#open-runs)

Jobs can outlive a terminal. Per-client queues would miss conflicts across
checkouts. One daemon per OS user and state directory owns the queue,
history and [run limit](../tui.md#change-the-run-limit).

- Give each run a stable ID. The first ID identifies the group. Link retries
  and applies to their parent. Reject duplicate retries while a descendant
  is active, pending review or unresolved.
- Keep each client's catalog, credentials, inspection rights and state
  results separate. Jobs retain the submitting environment after detach.
  [Approval](0005-saved-plan-review.md) requires inspection by the acting
  connection.
- Record jobs before dispatch and selected events in SQLite. Resolve links
  before paging the archive. [Archive and retention](../architecture.md#archive-and-retention)
  begin at settlement so pending work stays visible.
- Store [command output](../architecture.md#terraform-output) in short-lived
  per-run files. Diagnostics and provisioners can expose secrets. Compress
  and authenticate each encrypted block independently so a terminal can
  reopen the tail after a restart without loading the full log. Use a
  dedicated OS keyring key and fall back to bounded memory if unavailable.
  Keep the output separate from snapshots, journal events and approvals.

## Daemon lifetime

Exit after 30 idle seconds without clients, tasks or reviews. A requested
[restart](../tui.md#restart-an-older-daemon) waits for other terminals,
active and queued jobs and in-memory previews. It can hand off intact plans
and skip the delay. Read the journal without holding a connection open.

A forced restart needs typed confirmation. Under the launch lock, verify
the socket, same-user peer process, ownership and displayed blockers. Stop
only that daemon and wait for its ownership lock to release. A surviving
Terraform child can still write, so [reconcile uncertain work](../tui.md#reconcile-an-interrupted-run).
